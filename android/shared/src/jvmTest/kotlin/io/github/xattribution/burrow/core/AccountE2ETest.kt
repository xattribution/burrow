package io.github.xattribution.burrow.core

import io.github.xattribution.burrow.testing.ConnectWorld
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withTimeout
import org.junit.AfterClass
import org.junit.BeforeClass
import java.io.File
import java.util.concurrent.ConcurrentHashMap
import kotlin.test.Test
import kotlin.test.assertContentEquals
import kotlin.test.assertEquals
import kotlin.test.assertFailsWith
import kotlin.test.assertNotEquals
import kotlin.test.assertNotNull
import kotlin.test.assertNull
import kotlin.test.assertTrue

/** A phone's side of an account against a real Connect server and real `burrow app` nodes. */
class AccountE2ETest {
    companion object {
        lateinit var world: ConnectWorld

        @BeforeClass @JvmStatic
        fun up() {
            world = ConnectWorld()
        }

        @AfterClass @JvmStatic
        fun down() = world.close()
    }

    private class Memory : AccountStore {
        val files = ConcurrentHashMap<String, ByteArray>()
        override fun read(name: String) = files[name]
        override fun write(name: String, data: ByteArray?) {
            if (data == null) files.remove(name) else files[name] = data
        }
    }

    private class Phone(val store: Memory = Memory(), name: String = "Ann's phone", server: String = world.url) : AutoCloseable {
        val scope = CoroutineScope(SupervisorJob() + Dispatchers.Default)
        val client = AccountClient(store, OkHttpConnect(), server, "android", name, "Test phone", "1.0", scope).also { it.setActive(true) }
        fun reach(id: String, nearby: Boolean = true) = DeviceReach(client, id, scope, { nearby })
        override fun close() = scope.cancel()

        fun until(what: String, ms: Long = 30_000, ok: (AccountState) -> Boolean): AccountState = runBlocking {
            try {
                withTimeout(ms) { client.state.first(ok) }
            } catch (e: kotlinx.coroutines.TimeoutCancellationException) {
                throw AssertionError("still waiting for $what: ${client.state.value}")
            }
        }

        fun signIn(email: String) = runBlocking {
            val back = world.signIn(client.startSignin(null), email)
            assertTrue(back.startsWith("burrow://signin?"), back)
            assertTrue(client.finishSignin(back))
        }

        fun ready() = until("ready") { it.phase == AccountPhase.READY && it.online }
    }

    private fun phone(store: Memory = Memory(), f: (Phone) -> Unit) = Phone(store).use(f)

    @Test
    fun approvedByAComputerThenReadsItsFiles() {
        val pc = world.node("Study PC")
        pc.file("Photos/beach.txt", "sand and sea")
        pc.file("Private/diary.txt", "secret")
        pc.first("ann@example.test", "Photos")
        val away = world.node("Attic", lan = false)
        away.file("Media/song.txt", "la la")
        away.api("POST", "/api/app/join", """{"code":"${pc.invite()}"}""")
        away.until("ready") { "\"phase\":\"ready\"" in it && "\"online\":true" in it }
        away.share("Media")

        val store = Memory()
        phone(store) { p ->
            p.signIn("ann@example.test")
            p.until("asking") { it.phase == AccountPhase.APPROVE }
            pc.until("a request") { pc.joins().size == 1 }
            assertNull(p.client.state.value.digits, "digits before anyone opened the request")
            pc.api("POST", "/api/app/joins/${pc.joins()[0]}/open")
            val digits = p.until("digits") { it.digits != null }.digits!!
            pc.api("POST", "/api/app/joins/${pc.joins()[0]}/approve", """{"code":"$digits"}""")
            // the server's list has this phone now, but only the person can say who put it there
            p.until("asked") { it.confirm }
            assertNull(p.client.membership())
            assertTrue("\"entries\"" !in p.store.files[AccountStore.STATE]!!.decodeToString(), "a list was saved before the person confirmed it")
            runBlocking { p.client.confirmApproval() }
            val s = p.ready()
            assertTrue(s.manager)
            assertEquals(Recovery.NONE, s.recovery, "the key a list starts with isn't a code anyone has")
            assertEquals("ann@example.test", s.email)
            pc.until("the phone's name") { "Ann's phone" in it }

            val d = p.until("three devices with folders") { st -> st.devices.count { it.hasFiles && it.online } == 2 }.devices
            assertEquals(listOf(true, false, false), d.map { it.isThis })
            val pcId = d.single { it.name == "Study PC" }.id
            val atticId = d.single { it.name == "Attic" }.id

            runBlocking {
                // on the same network it goes straight there
                val home = p.reach(pcId)
                assertEquals(listOf("Photos"), home.use { it.ls("") }.entries.map { it.name })
                assertEquals("sand and sea", home.use { it.raw("Photos/beach.txt") }.text())
                assertEquals(DeviceReach.Path.HOME, home.path.value)
                assertFailsWith<ApiException> { home.use { it.raw("Private/diary.txt") } }

                // its home address answers nobody: through the server, sealed
                val far = p.reach(atticId)
                assertEquals("la la", far.use { it.raw("Media/song.txt") }.text())
                assertEquals(DeviceReach.Path.RELAY, far.path.value)
                val big = ByteArray(3_000_000) { (it * 7).toByte() }
                far.use { Uploader(it).upload("Media", "big.bin", big.size.toLong(), 1_700_000_000_000, { okio.Buffer().write(big) }) }
                assertContentEquals(big, File(away.files, "Media/big.bin").readBytes())
                // on mobile data the home address isn't tried
                val mobile = p.reach(pcId, nearby = false)
                assertEquals("sand and sea", mobile.use { it.raw("Photos/beach.txt") }.text())
                assertEquals(DeviceReach.Path.RELAY, mobile.path.value)

                // a device that forgot the key gets a new one without anyone noticing
                val old = p.client.deviceKeys(pcId)!!
                p.client.saveDeviceKeys(pcId, DeviceKeys(ByteArray(16) { 9 }, old.deviceKey))
                assertEquals("sand and sea", home.use { it.raw("Photos/beach.txt") }.text())
                assertNotEquals(old.deviceId.toList(), p.client.deviceKeys(pcId)!!.deviceId.toList())

                // asleep: said at once and by name
                away.stop()
                p.until("Attic asleep") { st -> !st.devices.single { it.id == atticId }.online }
                val e = assertFailsWith<DeviceAsleepException> { p.reach(atticId).use { it.ls("") } }
                assertEquals("Attic is asleep or off.", e.message)
                assertTrue(p.client.state.value.devices.single { it.id == atticId }.lastSeen > 0)
                away.start()
                p.until("Attic back") { st -> st.devices.single { it.id == atticId }.online }
                assertEquals("la la", p.reach(atticId).use { it.raw("Media/song.txt") }.text())
            }
        }

        // closed and opened again: still on the account, with the list it had
        phone(store) { p ->
            val s = p.ready()
            assertEquals(3, s.devices.size)
            // the server may not show it an older list
            val entries = p.client.membership()!!.first.entries
            assertFailsWith<RollbackException> { p.client.membership()!!.first.update(entries.dropLast(1)) }

            // the PC takes it off
            val me = s.id
            pc.api("DELETE", "/api/app/devices/$me")
            p.until("removed") { it.phase == AccountPhase.REMOVED }
            assertNull(p.client.membership())
        }
        phone(store) { p -> assertEquals(AccountPhase.REMOVED, p.until("loaded") { !it.loading }.phase) }
    }

    @Test
    fun firstOnTheAccountThenApprovesOthers() = phone { p ->
        p.signIn("bo@example.test")
        assertEquals(1, p.ready().devices.size)

        // a computer signs in; the phone types the digits it shows
        val pc = world.node("Bo's PC")
        pc.signIn("bo@example.test")
        val j = p.until("a request") { it.joins.size == 1 }.joins[0]
        assertEquals("linux", j.kind)
        runBlocking {
            p.client.openJoin(j.id)
            var digits = ""
            pc.until("digits") { s -> Regex("\"code\":\"(\\d{6})\"").find(s)?.let { digits = it.groupValues[1] } != null }
            assertFailsWith<WrongDigitsException> { p.client.approve(j.id, if (digits == "000000") "000001" else "000000") }
            p.client.approve(j.id, digits.take(3) + " " + digits.drop(3))
        }
        pc.until("the question") { "\"ask\":\"confirm\"" in it }
        pc.api("POST", "/api/app/approval", """{"answer":"yes"}""")
        pc.until("ready") { "\"phase\":\"ready\"" in it }
        p.until("two devices") { it.devices.size == 2 && it.devices.any { d -> d.name == "Bo's PC" } }

        // a NAS with a code from the phone
        val (code, expires) = runBlocking { p.client.invite(1) }
        assertTrue(expires > System.currentTimeMillis() / 1000 + 3000)
        val nas = world.node("Shelf")
        nas.api("POST", "/api/app/join", """{"code":"$code"}""")
        p.until("three devices") { it.devices.size == 3 }

        // turned down after three wrong tries
        val thief = world.node("Thief")
        thief.signIn("bo@example.test")
        val t = p.until("another request") { it.joins.size == 1 }.joins[0]
        runBlocking {
            p.client.openJoin(t.id)
            thief.until("digits") { Regex("\"code\":\"\\d{6}\"").containsMatchIn(it) }
            var last = ""
            for (i in 0 until 4) last = runCatching { p.client.approve(t.id, "00000$i") }.exceptionOrNull()!!.message!!
            assertTrue("gone" in last, last)
            p.client.rename("Bo's Fold")
        }
        pc.until("the new name") { "Bo's Fold" in it }
        // the thief's number was revealed: it doesn't ask again by itself
        assertTrue(p.client.state.value.joins.isEmpty())
        val shelf = p.client.state.value.devices.single { it.name == "Shelf" || it.name.startsWith("New") }
        runBlocking { p.client.removeDevice(shelf.id) }
        p.until("two devices") { it.devices.size == 2 }
        nas.until("removed") { "\"phase\":\"removed\"" in it }

        // recovery: the phone is lost, another one gets in with the code
        val rec = runBlocking { p.client.newRecoveryCode() }
        assertEquals(Recovery.UNSAVED, p.client.state.value.recovery)
        runBlocking { p.client.recoverySaved() }
        assertEquals(Recovery.SAVED, p.client.state.value.recovery)
        phone { q ->
            q.signIn("bo@example.test")
            q.until("asking") { it.phase == AccountPhase.APPROVE }
            runBlocking {
                assertFailsWith<BadCodeException> { q.client.recover(rec.dropLast(1)) }
                assertFailsWith<AccountException> { q.client.recover(Codes.encode(Codes.RECOVERY, ByteArray(32))) }
                q.client.recover(rec.lowercase())
            }
            assertEquals(3, q.ready().devices.size)
            // a new code made elsewhere: this phone's no longer counts, and it says so
            runBlocking { q.client.newRecoveryCode() }
            val told = p.until("told") { it.notice != null }
            assertEquals(Recovery.ELSEWHERE, told.recovery)
            assertTrue("no longer works" in told.notice!!, told.notice)
            assertFailsWith<AccountException> { runBlocking { q.client.startSignin(null) } }
            // signing out takes it off everyone's list and forgets the key
            val key = q.store.files[AccountStore.SECRETS]
            assertNotNull(key)
            runBlocking { q.client.signOut() }
            assertEquals(AccountPhase.WELCOME, q.client.state.value.phase)
            assertTrue(q.store.files.isEmpty())
            // and with the phone that made it goes the recovery code
            val left = p.until("it's gone") { it.devices.size == 2 && it.recovery == Recovery.NONE }
            assertTrue("Make a new one" in left.notice!!, left.notice)
        }
    }

    @Test
    fun codesAndCallbacks() = phone { p ->
        val pc = world.node("Cy's PC")
        pc.first("cy@example.test")
        val code = pc.invite()
        runBlocking {
            // nothing under way: a page that opens burrow://signin does nothing
            assertTrue(!p.client.finishSignin("burrow://signin?code=x&state=y"))
            val url = p.client.startSignin(null)
            assertTrue(!p.client.finishSignin("burrow://signin?code=x&state=wrong"))
            assertTrue(!p.client.finishSignin("https://evil.test/?code=x&state=y"))
            assertEquals(AccountPhase.SIGNIN, p.client.state.value.phase)
            // the app was closed while the browser was open
            val again = Phone(p.store)
            val back = world.signIn(url, "cy@example.test")
            assertTrue(again.client.finishSignin(back))
            assertTrue(!again.client.finishSignin(back), "once")
            again.until("asking") { it.phase == AccountPhase.APPROVE }
            // and closed again while waiting for the digits
            again.close()
            val third = Phone(p.store)
            third.until("asking again") { it.phase == AccountPhase.APPROVE }
            third.client.cancelSignin()
            assertEquals(AccountPhase.WELCOME, third.client.state.value.phase)
            third.close()

            phone { q ->
                runBlocking {
                    q.client.startSignin(null)
                    val st = Regex("state=([^&]+)").find(q.client.startSignin(null))!!.groupValues[1]
                    assertTrue(q.client.finishSignin("burrow://signin?error=access_denied&state=$st"))
                    assertEquals("Signing in was canceled.", q.client.state.value.error)
                    q.client.join("burrow://join?code=" + percentEncode(code))
                }
                assertEquals(2, q.ready().devices.size)
                assertTrue(q.client.state.value.manager)
                val e = runCatching { runBlocking { Phone().use { it.client.join(code) } } }.exceptionOrNull()
                assertTrue("already used" in e!!.message.orEmpty(), e.message)
            }
        }
    }

    @Test
    fun startingOverLeavesTheOthersToldNotRemoved() = ConnectWorld().use { w ->
        fun signIn(p: Phone) = runBlocking { assertTrue(p.client.finishSignin(w.signIn(p.client.startSignin(null), "di@example.test"))) }
        Phone(server = w.url).use { a ->
            signIn(a)
            a.ready()
            Phone(server = w.url).use { b ->
                signIn(b)
                b.until("asking") { it.phase == AccountPhase.APPROVE }
                // not while the other one is around
                val e = assertFailsWith<ConnectException> { runBlocking { b.client.startOver() } }
                assertEquals("still_used", e.code)
                assertEquals(AccountPhase.APPROVE, b.client.state.value.phase)
                a.client.setActive(false)
                a.until("offline") { !it.online }
                w.stopServer()
                w.serverDb("UPDATE devices SET last_seen=1000 WHERE id='${a.client.state.value.id}'")
                w.startServer()
                runBlocking { b.client.startOver() }
                assertEquals(1, b.ready().devices.size)
                a.client.setActive(true)
                val s = a.until("told") { it.alert != null }
                assertEquals(AccountPhase.READY, s.phase, "the server's word alone removed a device")
                assertTrue("started over" in s.alert!!, s.alert)
            }
        }
    }

    /** Two phones, so both ends are this code: the approval step by step, and what ends it. */
    @Test
    fun anApprovalIsUsedOnce() = phone { a ->
        a.signIn("ed@example.test")
        a.ready()
        val store = Memory()
        phone(store) { b ->
            b.signIn("ed@example.test")
            val j = a.until("a request") { it.joins.size == 1 }.joins[0]
            runBlocking { a.client.openJoin(j.id) }
            b.until("digits") { it.digits != null }
            runBlocking { a.client.deny(j.id) }
            val s = b.until("told") { it.retry }
            assertNotNull(s.error)
            Thread.sleep(3000)
            assertTrue(a.client.state.value.joins.isEmpty(), "it asked again by itself")
            b.client.tryAgain()
            val k = a.until("another request") { it.joins.size == 1 }.joins[0]
            runBlocking { a.client.openJoin(k.id) }
            b.until("new digits") { it.digits != null && !it.retry }
        }
        // the app was closed with the digits up: they still count
        phone(store) { b ->
            val d = b.until("the digits again") { it.digits != null }.digits!!
            runBlocking { a.client.approve(a.client.state.value.joins[0].id, d) }
            b.until("asked") { it.confirm }
        }
        phone(store) { b ->
            b.until("asked again") { it.confirm }
            val before = b.client.state.value.id
            runBlocking { b.client.rejectApproval() }
            assertEquals(AccountPhase.WELCOME, b.client.state.value.phase)
            assertTrue("interfering" in b.client.state.value.error!!)
            b.signIn("ed@example.test")
            assertNotEquals(before, b.client.state.value.id)
        }
    }

    /** The Connect server goes away: devices still bring each other's lists up to date. */
    @Test
    fun devicesCompareTheirLists() {
        ConnectWorld().use { w ->
            val pc = w.node("PC")
            pc.file("Docs/a.txt", "a")
            pc.first("fay@example.test", "Docs")
            val store = Memory()
            fun join(st: Memory) = Phone(st, server = w.url).also { p -> runBlocking { p.client.join(pc.invite()) }; p.ready() }
            join(store).use { p ->
                val id = p.until("the PC") { st -> st.devices.any { it.hasFiles } }.devices.single { it.hasFiles }.id
                runBlocking { assertEquals("a", p.reach(id).use { it.raw("Docs/a.txt") }.text()) }
                p.client.setActive(false)
                p.until("offline") { !it.online }
                // the PC learns of another device; this phone doesn't hear about it from the server
                Phone(Memory(), "Second phone", w.url).use { q ->
                    runBlocking { q.client.join(pc.invite()) }
                    q.ready()
                    val longer = q.client.membership()!!.first
                    pc.until("three devices") { "Second phone" in it }
                    w.stopServer()
                    assertTrue(longer.seq > p.client.membership()!!.first.seq)
                    runBlocking { assertEquals("a", p.reach(id).use { it.raw("Docs/a.txt") }.text()) }
                    assertEquals(longer.head, p.client.membership()!!.first.head)
                }
            }
        }
    }
}
