package io.github.xattribution.burrow.core

import io.github.xattribution.burrow.testing.ConnectWorld
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.async
import kotlinx.coroutines.cancel
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withTimeout
import org.junit.AfterClass
import org.junit.BeforeClass
import okhttp3.OkHttpClient
import okhttp3.ResponseBody.Companion.toResponseBody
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

    private class Phone(val store: Memory = Memory(), name: String = "Ann's phone", server: String = world.url, kind: String = "android", http: ConnectHttp = OkHttpConnect()) : AutoCloseable {
        val scope = CoroutineScope(SupervisorJob() + Dispatchers.Default)
        val client = AccountClient(store, http, server, kind, name, "Test phone", "1.0", scope).also { it.setActive(true) }
        fun reach(id: String, nearby: Boolean = true, base: OkHttpClient = OkHttpClient()) = DeviceReach(client, id, scope, { nearby }, base)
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

    /** The way to the Connect server with trouble on it, or a server that lies. */
    private class Trouble : ConnectHttp {
        private val real = OkHttpConnect()

        /** Null: as it is. Gets the call and what makes it. */
        @Volatile var on: (suspend (call: String, go: suspend () -> ConnectReply) -> ConnectReply)? = null

        override suspend fun send(method: String, url: String, headers: Map<String, String>, body: ByteArray?): ConnectReply {
            val go: suspend () -> ConnectReply = { real.send(method, url, headers, body) }
            return on?.invoke("$method /" + url.substringAfter("://").substringAfter('/'), go) ?: go()
        }

        override suspend fun lines(url: String, headers: Map<String, String>, quietMs: Long, onOpen: suspend () -> Unit, onLine: suspend (String) -> Unit): ConnectReply {
            on?.invoke("GET /v1/events") { ConnectReply(200, ByteArray(0)) }
            return real.lines(url, headers, quietMs, onOpen, onLine)
        }

        /** The first [call] arrives, but its answer doesn't, and from then on nothing gets through. */
        fun loseAnswerTo(call: String) {
            val lost = java.util.concurrent.atomic.AtomicBoolean()
            on = { c, go ->
                if (!lost.get() && c == call) {
                    go().also { assertEquals(200, it.status) }
                    lost.set(true)
                }
                if (lost.get()) throw ConnectDownException()
                go()
            }
        }
    }

    /** [b] asks, [a] opens the request and types what [b] shows. */
    private fun letIn(a: Phone, b: Phone): String {
        val j = a.until("a request") { it.joins.isNotEmpty() }.joins.last()
        runBlocking { a.client.openJoin(j.id) }
        val d = b.until("digits") { it.digits != null && !it.confirm }.digits!!
        runBlocking { a.client.approve(j.id, d) }
        return d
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
                assertEquals(AccountPhase.CHECK, q.client.state.value.phase)
                q.client.confirmDevices(q.client.state.value.devices.map { it.id }.toSet())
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
            val first = b.client.state.value.id
            val s = b.until("told") { it.brokeOff }
            assertNotNull(s.error)
            assertEquals(AccountPhase.WELCOME, s.phase)
            Thread.sleep(3000)
            assertTrue(a.client.state.value.joins.isEmpty(), "it asked again by itself")
            // the next try has a new key: the old one may be on the list
            b.signIn("ed@example.test")
            assertNotEquals(first, b.client.state.value.id)
            val k = a.until("another request") { it.joins.size == 1 }.joins[0]
            runBlocking { a.client.openJoin(k.id) }
            b.until("new digits") { it.digits != null }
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
            assertTrue(b.client.state.value.brokeOff)
            b.signIn("ed@example.test")
            assertNotEquals(before, b.client.state.value.id)
        }
    }

    /** "Approved" on the other device only counts with the digits of this attempt; a try cut short after them never blocks the next. */
    @Test
    fun approvedMeansTheseDigits() = phone { a ->
        a.signIn("gia@example.test")
        a.ready()
        val http = Trouble()
        Phone(http = http).use { b ->
            b.signIn("gia@example.test")
            a.until("a request") { it.joins.isNotEmpty() }
            // the server keeps the approval to itself: no list with b on it, and no request any more
            var held: ConnectReply? = null
            var hide = false
            http.on = { c, go ->
                when {
                    c.startsWith("GET /v1/roster") -> held?.takeIf { hide } ?: go().also { if (!hide) held = it }
                    c.startsWith("GET /v1/joins/") && hide -> ConnectReply(404, ByteArray(0))
                    else -> go()
                }
            }
            val j = a.client.state.value.joins[0]
            runBlocking { a.client.openJoin(j.id) }
            val d = b.until("digits") { it.digits != null }.digits!!
            hide = true
            runBlocking { a.client.approve(j.id, d) }
            assertEquals(d, a.client.state.value.approved?.digits, "the approving side keeps showing what it accepted")
            val old = b.client.state.value.id
            assertTrue(b.until("broke off") { it.phase == AccountPhase.WELCOME }.brokeOff)
            http.on = null

            // b's first key is on the list. Signing in again works all the same, with other digits on both sides
            b.signIn("gia@example.test")
            val again = letIn(a, b)
            assertEquals(again, b.until("asked") { it.confirm }.digits, "the question has the digits")
            assertEquals(again, a.client.state.value.approved?.digits)
            a.client.closeApproved()
            assertNull(a.client.state.value.approved)
            runBlocking { b.client.confirmApproval(); a.client.removeDevice(old) }
            b.ready()
            a.until("two devices") { it.devices.size == 2 }
        }
    }

    /** A busy server or a dropped connection in the middle of an approval doesn't use it up. */
    @Test
    fun anApprovalSurvivesHiccups() = phone { a ->
        a.signIn("hal@example.test")
        a.ready()
        val http = Trouble()
        Phone(http = http).use { b ->
            b.signIn("hal@example.test")
            val n = java.util.concurrent.atomic.AtomicInteger()
            http.on = { c, go ->
                val k = n.incrementAndGet()
                when {
                    c.endsWith("/reveal") && k % 2 == 0 -> { go(); throw ConnectDownException() } // it arrived, the answer didn't
                    k % 3 == 0 -> ConnectReply(503, ByteArray(0))
                    k % 5 == 0 -> throw ConnectDownException()
                    else -> go()
                }
            }
            val d = letIn(a, b)
            assertEquals(d, b.until("asked") { it.confirm }.digits)
            http.on = null
            runBlocking { b.client.confirmApproval() }
            assertEquals(2, b.ready().devices.size)
        }
    }

    @Test
    fun theFirstAnswerGetsLost() {
        // the connection comes back: what was stored counts
        val http = Trouble()
        Phone(http = http).use { p ->
            http.loseAnswerTo("POST /v1/roster")
            p.signIn("ivy@example.test")
            p.until("no connection") { it.error != null }
            http.on = null
            p.client.nudge()
            assertEquals(1, p.ready().devices.size)
        }
        // the app is closed instead, and opened again
        val store = Memory()
        Phone(store, http = http).use { p ->
            http.loseAnswerTo("POST /v1/roster")
            p.signIn("jo@example.test")
            p.until("no connection") { it.error != null }
        }
        http.on = null
        Phone(store, http = http).use { p -> assertEquals(1, p.ready().devices.size) }
        // the person calls it off: the next sign-in is still the first device, not one nobody can approve
        Phone(http = http).use { p ->
            http.loseAnswerTo("POST /v1/roster")
            p.signIn("kay@example.test")
            p.until("no connection") { it.error != null }
            runBlocking { p.client.cancelSignin() }
            assertEquals(AccountPhase.WELCOME, p.client.state.value.phase)
            assertFailsWith<ConnectDownException> { runBlocking { p.client.startSignin(null) } }
            http.on = null
            p.signIn("kay@example.test")
            assertEquals(1, p.ready().devices.size)
            runBlocking { p.client.signOut() }
            assertTrue(p.store.files.isEmpty())
        }
    }

    @Test
    fun theOnlyDeviceSignsOutAndIn() = phone { p ->
        p.signIn("lee@example.test")
        p.ready()
        runBlocking { p.client.newRecoveryCode(); p.client.signOut() }
        assertEquals(AccountPhase.WELCOME, p.client.state.value.phase)
        p.signIn("lee@example.test")
        val s = p.ready()
        assertEquals(1, s.devices.size)
        assertEquals(Recovery.NONE, s.recovery)
    }

    /** Only a NAS stays: it can't let anyone in. The code is the way back, and what it leads to is looked at first. */
    @Test
    fun theLastManagerLeavesAndComesBackWithTheCode() = phone { a ->
        a.signIn("mo@example.test")
        a.ready()
        val nas = Phone(name = "Shelf", kind = "nas")
        nas.signIn("mo@example.test")
        letIn(a, nas)
        nas.until("asked") { it.confirm }
        runBlocking { nas.client.confirmApproval() }
        assertTrue(!nas.ready().manager)
        val nasId = nas.client.state.value.id
        a.until("last manager") { it.lastManager }
        assertFailsWith<LastManagerException> { runBlocking { a.client.signOut() } }
        assertEquals(AccountPhase.READY, a.client.state.value.phase)
        val code = runBlocking { a.client.newRecoveryCode() }
        runBlocking { a.client.signOut(last = true) }

        val store = Memory()
        val http = Trouble()
        Phone(store, "Mo's Fold", http = http).use { b ->
            b.signIn("mo@example.test")
            b.until("nobody can approve") { it.nobody && it.phase == AccountPhase.APPROVE }
            assertTrue(nas.client.state.value.joins.isEmpty())
            // the network goes away while the code is used: nothing changes, and the code still works
            http.on = { _, _ -> throw ConnectDownException() }
            assertFailsWith<ConnectDownException> { runBlocking { b.client.recover(code) } }
            assertEquals(AccountPhase.APPROVE, b.client.state.value.phase)
            // it arrives, but the answer doesn't
            http.loseAnswerTo("POST /v1/roster")
            assertFailsWith<ConnectDownException> { runBlocking { b.client.recover(code) } }
            http.on = null
            b.client.nudge()
            val s = b.until("the question") { it.phase == AccountPhase.CHECK && it.online && it.devices.any { d -> d.name == "Shelf" } }
            assertEquals(setOf(nasId, s.id), s.devices.map { it.id }.toSet())
            assertNull(b.client.membership())
            assertFailsWith<AccountException> { runBlocking { b.reach(nasId).use { it.ls("") } } }
            assertFailsWith<AccountException> { runBlocking { b.client.invite(1) } }
            assertFailsWith<AccountException> { runBlocking { b.client.newRecoveryCode() } }
            assertFailsWith<AccountException> { runBlocking { b.client.startSignin(null) } }
        }
        Phone(store, "Mo's Fold").use { b ->
            assertEquals(AccountPhase.CHECK, b.until("loaded") { !it.loading }.phase, "closing the app doesn't answer the question")
            assertFailsWith<AccountException>("a device nobody was shown") { runBlocking { b.client.confirmDevices(emptySet()) } }
            assertEquals(AccountPhase.CHECK, b.client.state.value.phase)
            assertTrue(nas.client.state.value.devices.none { it.name == "Mo's Fold" }, "it told the others its name")
            runBlocking { b.client.confirmDevices(setOf(nasId)) }
            assertEquals(Recovery.REPLACE, b.ready().recovery, "a used code is replaced")
            nas.until("the name") { st -> st.devices.any { it.name == "Mo's Fold" } }
            runBlocking { b.client.newRecoveryCode() }
            assertEquals(Recovery.UNSAVED, b.client.state.value.recovery)
        }
        nas.close()
    }

    /** Not theirs any more: it can go right there, and with nobody left there is nothing to ask. */
    @Test
    fun aDeviceIsRemovedWhileLookingAtTheList() = phone { a ->
        a.signIn("nia@example.test")
        a.ready()
        val code = runBlocking { a.client.newRecoveryCode() }
        phone { b ->
            b.signIn("nia@example.test")
            b.until("asking") { it.phase == AccountPhase.APPROVE }
            runBlocking { b.client.recover(code) }
            assertEquals(AccountPhase.CHECK, b.client.state.value.phase)
            runBlocking { b.client.removeDevice(a.client.state.value.id) }
            val s = b.ready()
            assertEquals(1, s.devices.size)
            assertTrue(s.offerCode)
            a.until("removed") { it.phase == AccountPhase.REMOVED }
        }
    }

    /** A code tried while waiting for approval: only one that works ends the waiting. */
    @Test
    fun aCodeThatFailsLeavesTheApprovalRunning() = phone { a ->
        a.signIn("oz@example.test")
        a.ready()
        val used = runBlocking { a.client.invite(1) }.first
        phone { q -> runBlocking { q.client.join(used) } }
        phone { b ->
            b.signIn("oz@example.test")
            b.until("asking") { it.phase == AccountPhase.APPROVE }
            val id = b.client.state.value.id
            assertFailsWith<AccountException> { runBlocking { b.client.join(used) } }
            assertFailsWith<AccountException> { runBlocking { b.client.recover(Codes.encode(Codes.RECOVERY, ByteArray(32))) } }
            assertFailsWith<ConnectException> { runBlocking { b.client.startOver() } }
            assertEquals(id, b.client.state.value.id)
            val d = letIn(a, b)
            assertEquals(d, b.until("asked") { it.confirm }.digits)
            // and one that works does, wherever the approval was
            val good = runBlocking { a.client.invite(1) }.first
            runBlocking { b.client.join(good) }
            assertNotEquals(id, b.ready().id)
            Thread.sleep(3000)
            assertEquals(AccountPhase.READY, b.client.state.value.phase)
            assertTrue(!b.client.state.value.confirm)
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
                    // the PC stumbles while it is asked for its list: that is no false list, and nothing goes on without it
                    val fail = java.util.concurrent.atomic.AtomicInteger(1)
                    val bumpy = p.reach(id, base = OkHttpClient.Builder().addInterceptor { c ->
                        if (c.request().url.encodedPath == "/api/d" && fail.getAndDecrement() > 0)
                            okhttp3.Response.Builder().request(c.request()).protocol(okhttp3.Protocol.HTTP_1_1).code(503).message("busy").body("{}".toResponseBody()).build()
                        else c.proceed(c.request())
                    }.build())
                    assertFailsWith<DeviceAsleepException> { runBlocking { bumpy.use { it.raw("Docs/a.txt") } } }
                    assertNull(p.client.state.value.alert)
                    assertTrue(longer.seq > p.client.membership()!!.first.seq)
                    // several requests at once wait for one exchange
                    runBlocking { List(4) { async(Dispatchers.Default) { bumpy.use { it.raw("Docs/a.txt") }.text() } }.forEach { assertEquals("a", it.await()) } }
                    assertEquals(longer.head, p.client.membership()!!.first.head)

                    // a list that contradicts this one is an alarm that stays until the two agree
                    val api = BurrowApi(BurrowChannel(OkHttpTransport(OkHttpClient()), StaticRoutes(emptyList()), p.client.deviceKeys(id)!!))
                    assertFailsWith<ForkException> { runBlocking { p.client.reconcile(id, RosterHead(longer.seq, "00".repeat(32)), api) } }
                    assertNotNull(p.client.state.value.alert)
                    assertFailsWith<ForkException> { runBlocking { p.client.reconcile(id, RosterHead(2, "00".repeat(32)), api) } }
                    runBlocking { assertEquals("a", p.reach(id).use { it.raw("Docs/a.txt") }.text()) }
                    assertNull(p.client.state.value.alert)
                }
            }
        }
    }
}
