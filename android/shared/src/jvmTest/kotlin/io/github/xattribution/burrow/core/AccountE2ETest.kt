package io.github.xattribution.burrow.core

import io.github.xattribution.burrow.testing.ConnectWorld
import io.github.xattribution.burrow.testing.NasWorld
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.async
import kotlinx.coroutines.cancel
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withTimeout
import org.junit.After
import org.junit.Before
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
    }

    // one server each: together the tests sign in more often than a server allows from one address
    @Before
    fun up() {
        world = ConnectWorld()
    }

    @After
    fun down() = world.close()

    private open class Memory : AccountStore {
        val files = ConcurrentHashMap<String, ByteArray>()
        override fun read(name: String) = files[name]
        override fun write(name: String, data: ByteArray?) {
            if (data == null) files.remove(name) else files[name] = data
        }
    }

    private class Phone(val store: Memory = Memory(), name: String = "Ann's phone", server: String = world.url, kind: String = "android", http: ConnectHttp = OkHttpConnect()) : AutoCloseable {
        val scope = CoroutineScope(SupervisorJob() + Dispatchers.Default)
        val client = AccountClient(store, http, server, kind, name, "Test phone", "1.0", scope, "netspline").also { it.setActive(true) }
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
            assertTrue(back.startsWith("netspline://signin?"), back)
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

        override suspend fun peek(url: String) = real.peek(url)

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

    /** A NAS that [a] let in. */
    private fun nasOf(a: Phone, email: String) = Phone(name = "Shelf", kind = "nas").also { nas ->
        nas.signIn(email)
        letIn(a, nas)
        nas.until("asked") { it.confirm }
        runBlocking { nas.client.confirmApproval() }
        assertTrue(!nas.ready().manager)
    }

    /** The app is killed right before or right after writing [name] with [text] in it for the first time. */
    private class Dying(val name: String, val text: String, val after: Boolean) : Memory() {
        @Volatile var dead = false
        override fun write(name: String, data: ByteArray?) {
            val now = !dead && name == this.name && data != null && text in data.decodeToString()
            if (now && !after) dead = true
            if (!dead) super.write(name, data)
            if (now) dead = true
        }

        fun left() = Memory().also { it.files.putAll(files) }
    }

    /** A home network that can go silent, as when the phone leaves it: nothing is refused, and nothing arrives. */
    private class HomeLine(private val to: Int) : AutoCloseable {
        private val ln = java.net.ServerSocket(0, 50, java.net.InetAddress.getLoopbackAddress())
        val port = ln.localPort
        @Volatile var silent = false
        val passed = java.util.concurrent.atomic.AtomicLong()

        init {
            kotlin.concurrent.thread(isDaemon = true) {
                while (true) {
                    val a = try { ln.accept() } catch (e: java.io.IOException) { return@thread }
                    val b = java.net.Socket("127.0.0.1", to)
                    for ((x, y) in listOf(a to b, b to a)) kotlin.concurrent.thread(isDaemon = true) {
                        runCatching {
                            val buf = ByteArray(32 * 1024)
                            while (true) {
                                val n = x.getInputStream().read(buf)
                                while (silent) Thread.sleep(20)
                                if (n < 0) break
                                y.getOutputStream().write(buf, 0, n)
                                if (passed.addAndGet(n.toLong()) % 7 == 0L || n > 8000) Thread.sleep(1) // about 30 MB/s
                            }
                        }
                        runCatching { x.close(); y.close() }
                    }
                }
            }
        }

        override fun close() = ln.close()
    }

    @Test
    fun leavingHomeInTheMiddleOfAFile() {
        val pc = world.node("Study PC")
        pc.file("Photos/a.txt", "a")
        HomeLine(pc.lanPort).use { line ->
            pc.homeAt("https://127.0.0.1:${line.port}")
            pc.first("ann@example.test", "Photos")
            phone { p ->
                p.signIn("ann@example.test")
                pc.until("a request") { pc.joins().size == 1 }
                pc.api("POST", "/api/app/joins/${pc.joins()[0]}/open")
                pc.api("POST", "/api/app/joins/${pc.joins()[0]}/approve", """{"code":"${p.until("digits") { it.digits != null }.digits!!}"}""")
                p.until("asked") { it.confirm }
                runBlocking { p.client.confirmApproval() }
                val id = p.until("the PC") { s -> s.devices.any { it.hasFiles && it.online } }.devices.single { it.hasFiles }.id
                val big = ByteArray(80 shl 20) { (it * 7).toByte() }
                val reach = p.reach(id)
                runBlocking {
                    reach.peek()
                    assertEquals(Way.HOME, reach.path.value, "known before anything is opened")
                    kotlin.concurrent.thread(isDaemon = true) {
                        while (line.passed.get() < 20 shl 20) Thread.sleep(5)
                        line.silent = true
                    }
                    val took = kotlin.time.measureTime { reach.use { Uploader(it).upload("Photos", "big.bin", big.size.toLong(), 1_700_000_000_000, { okio.Buffer().write(big) }) } }
                    assertTrue(line.silent)
                    assertTrue(took.inWholeSeconds < 30, "it took $took")
                    println("left home in the middle: 80 MB in $took")
                    assertContentEquals(big, File(pc.files, "Photos/big.bin").readBytes())
                    assertEquals(Way.RELAY, reach.path.value)
                }
            }
        }
    }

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
            // nothing under way: a page that opens netspline://signin does nothing
            assertTrue(!p.client.finishSignin("netspline://signin?code=x&state=y"))
            val url = p.client.startSignin(null)
            assertTrue(!p.client.finishSignin("netspline://signin?code=x&state=wrong"))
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
                    assertTrue(q.client.finishSignin("netspline://signin?error=access_denied&state=$st"))
                    assertEquals("Signing in was canceled.", q.client.state.value.error)
                    q.client.join("netspline://join?code=" + percentEncode(code))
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
            runBlocking { b.client.confirmApproval() }
            b.ready()
            // nobody has the first key any more, so this phone took it off
            val s = a.until("two devices") { it.devices.size == 2 }
            assertTrue(s.devices.none { it.id == old })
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

    /** The other one that could approve left, and this phone hasn't heard: the list fetched while signing out says so. */
    @Test
    fun theLastManagerIsToldOnTheNewestList() {
        val http = Trouble()
        Phone(http = http).use { a ->
            a.signIn("pia@example.test")
            a.ready()
            nasOf(a, "pia@example.test").use { nas ->
                Phone(name = "Laptop", kind = "mac").use { b ->
                    runBlocking { b.client.join(a.client.invite(1).first) }
                    b.ready()
                    a.until("three devices") { it.devices.size == 3 }
                    a.client.setActive(false)
                    a.until("offline") { !it.online }
                    http.on = { c, go -> if ("events" in c) throw ConnectDownException() else go() }
                    a.client.setActive(true)
                    runBlocking { b.client.signOut() }
                }
                nas.until("two devices") { it.devices.size == 2 }
                assertTrue(!a.client.state.value.lastManager)
                assertFailsWith<LastManagerException> { runBlocking { a.client.signOut() } }
                val s = a.client.state.value
                assertEquals(AccountPhase.READY, s.phase)
                assertTrue(s.lastManager, "what the person is told next")
                runBlocking { a.client.signOut(last = true) }
                assertEquals(AccountPhase.WELCOME, a.client.state.value.phase)
                nas.until("alone") { it.devices.size == 1 }
            }
        }
    }

    /** The server can't take the removal: the key is kept for that, so the only device isn't locked out by itself. */
    @Test
    fun theOnlyDeviceSignsOutWithoutTheServer() {
        val http = Trouble()
        for ((email, trouble) in listOf<Pair<String, suspend () -> ConnectReply>>("quin@example.test" to { ConnectReply(503, ByteArray(0)) }, "ray@example.test" to { throw ConnectDownException() })) {
            val store = Memory()
            Phone(store, http = http).use { p ->
                p.signIn(email)
                p.ready()
                http.on = { _, _ -> trouble() }
                runBlocking { p.client.signOut() }
                assertEquals(AccountPhase.WELCOME, p.client.state.value.phase)
                // nor does leaving again from the first screen, or calling off a sign-in, lose it
                runBlocking { p.client.signOut(); p.client.cancelSignin() }
            }
            Phone(store, http = http).use { p ->
                assertEquals(AccountPhase.WELCOME, p.until("loaded") { !it.loading }.phase)
                http.on = null
                p.signIn(email)
                assertEquals(1, p.ready().devices.size)
                p.until("nothing kept") { "\"left\"" !in store.files[AccountStore.SECRETS]!!.decodeToString() }
            }
        }
    }

    /** Killed around the writes that finish getting in: the next start is on the account. */
    @Test
    fun killedWhileGettingIn() {
        for ((email, after) in listOf("sue@example.test" to false, "tim@example.test" to true)) {
            val dying = Dying(AccountStore.STATE, "\"entries\"", after)
            Phone(dying).use { p -> p.signIn(email); p.ready() }
            assertTrue(dying.dead)
            phone(dying.left()) { p -> assertEquals(1, p.ready().devices.size) }
        }
    }

    /** The same with a join code, which brings a new key along. */
    @Test
    fun killedWhileJoining() = phone { a ->
        a.signIn("uma@example.test")
        a.ready()
        // the list was written, the keys not yet
        val late = Dying(AccountStore.STATE, "\"entries\"", after = true)
        val first = Phone(late).use { p -> runBlocking { p.client.join(a.client.invite(1).first) }; p.client.state.value.id }
        phone(late.left()) { p ->
            assertEquals(first, p.ready().id)
            Thread.sleep(1500)
            assertEquals(AccountPhase.READY, p.client.state.value.phase, "it took itself off")
            runBlocking { p.client.signOut() }
        }
        a.until("alone") { it.devices.size == 1 }
        // neither was: the key nobody uses goes off the list again
        val early = Dying(AccountStore.STATE, "\"entries\"", after = false)
        Phone(early).use { p -> runBlocking { p.client.join(a.client.invite(1).first) } }
        a.until("two devices") { it.devices.size == 2 }
        phone(early.left()) { p ->
            a.until("alone again") { it.devices.size == 1 }
            assertEquals(AccountPhase.WELCOME, p.client.state.value.phase)
        }
    }

    /** Called off with the digits up, just when the other device approved them. */
    @Test
    fun cancelingWithTheDigitsUp() = phone { a ->
        a.signIn("vic@example.test")
        a.ready()
        val store = Memory()
        phone(store) { b ->
            b.signIn("vic@example.test")
            letIn(a, b)
            runBlocking { b.client.cancelSignin() }
            assertEquals(AccountPhase.WELCOME, b.client.state.value.phase)
            assertTrue(b.client.state.value.brokeOff)
            a.until("alone") { it.devices.size == 1 }

            // the other way round: called off first, approved after
            b.signIn("vic@example.test")
            val j = a.until("a request") { it.joins.isNotEmpty() }.joins.last()
            runBlocking { a.client.openJoin(j.id) }
            val d = b.until("digits") { it.digits != null }.digits!!
            runBlocking { b.client.cancelSignin(); a.client.approve(j.id, d) }
            assertEquals(2, a.client.state.value.devices.size)
        }
        phone(store) { b ->
            assertTrue(b.until("loaded") { !it.loading }.brokeOff, "a restart doesn't forget where to look")
            a.until("alone again") { it.devices.size == 1 }
            assertTrue(a.client.state.value.lastManager.not())
            b.signIn("vic@example.test")
            assertTrue(!b.client.state.value.brokeOff)
            letIn(a, b)
            b.until("asked") { it.confirm }
            runBlocking { b.client.confirmApproval() }
            assertEquals(2, b.ready().devices.size)
        }
    }

    /** What is said about the code while the list is looked at is true, and the offer of a new one waits until it was answered. */
    @Test
    fun theCodeDuringTheCheck() = phone { a ->
        a.signIn("wes@example.test")
        a.ready()
        nasOf(a, "wes@example.test").use { nas ->
            val code = runBlocking { a.client.newRecoveryCode() }
            val store = Memory()
            phone(store) { b ->
                b.signIn("wes@example.test")
                b.until("asking") { it.phase == AccountPhase.APPROVE }
                runBlocking { b.client.recover(code) }
                val s = b.client.state.value
                assertEquals(listOf(a.client.state.value.id), s.devices.filter { it.endsCode }.map { it.id })
                assertEquals(Recovery.REPLACE, s.recovery)
                runBlocking { b.client.removeDevice(a.client.state.value.id) }
                assertEquals(Recovery.NONE, b.client.state.value.recovery)
                assertEquals(AccountPhase.CHECK, b.client.state.value.phase)
                assertTrue(!b.client.state.value.offerCode)
            }
            phone(store) { b ->
                b.until("the question") { it.phase == AccountPhase.CHECK && it.online }
                runBlocking { b.client.confirmDevices(setOf(nas.client.state.value.id)) }
                assertTrue(b.ready().offerCode)
            }
            phone(store) { b ->
                assertTrue(b.ready().offerCode, "still not answered")
                b.client.closeOffer()
                b.until("closed") { !it.offerCode && "offer_code" !in store.files[AccountStore.STATE]!!.decodeToString() }
            }
        }
    }

    /** The server stores the approval, and something in front of it answers with an error: the same digits work again. */
    @Test
    fun anApprovalAnsweredWithAnError() {
        val http = Trouble()
        Phone(http = http).use { a ->
            a.signIn("xia@example.test")
            a.ready()
            phone { b ->
                b.signIn("xia@example.test")
                val j = a.until("a request") { it.joins.isNotEmpty() }.joins.last()
                runBlocking { a.client.openJoin(j.id) }
                val d = b.until("digits") { it.digits != null }.digits!!
                val stored = java.util.concurrent.atomic.AtomicBoolean()
                http.on = { c, go ->
                    if (c == "POST /v1/roster") { go(); stored.set(true) }
                    if (stored.get()) ConnectReply(502, ByteArray(0)) else go()
                }
                val e = assertFailsWith<ConnectException> { runBlocking { a.client.approve(j.id, d) } }
                assertTrue(transient(e))
                http.on = null
                runBlocking { a.client.approve(j.id, d) }
                assertEquals(d, a.client.state.value.approved?.digits)
                assertEquals(d, b.until("asked") { it.confirm }.digits)
            }
        }
    }

    /** The other device's list grows while the two are compared: one more round, and if it never rests, a device that can't be reached. */
    @Test
    fun aListThatGrowsWhileComparing() = ConnectWorld().use { w ->
        val pc = w.node("PC")
        pc.file("Docs/a.txt", "a")
        pc.first("yan@example.test", "Docs")
        Phone(server = w.url).use { p ->
            runBlocking { p.client.join(pc.invite()) }
            p.ready()
            val id = p.until("the PC") { st -> st.devices.any { it.hasFiles } }.devices.single { it.hasFiles }.id
            runBlocking { p.reach(id).use { it.ls("") } }
            p.client.setActive(false)
            p.until("offline") { !it.online }
            var hours = 0
            fun grow() = pc.api("POST", "/api/app/invites", """{"hours":${++hours}}""")
            fun growing(at: (Int) -> Boolean): DeviceReach {
                val n = java.util.concurrent.atomic.AtomicInteger()
                return p.reach(id, base = OkHttpClient.Builder().addInterceptor { c ->
                    if (c.request().url.encodedPath == "/api/d/hello" && at(n.incrementAndGet())) grow()
                    c.proceed(c.request())
                }.build())
            }
            grow()
            assertEquals(listOf("Docs"), runBlocking { growing { it == 2 }.use { it.ls("") } }.entries.map { it.name })
            grow()
            assertFailsWith<DeviceAsleepException> { runBlocking { growing { true }.use { it.ls("") } } }
            assertNull(p.client.state.value.alert)
        }
    }

    // ---- a server of one's own ----

    /** A build whose own server isn't there: whatever works goes to the chosen one. */
    private val nowhere = "https://127.0.0.1:1"

    private fun Memory.text(name: String) = files[name]?.decodeToString().orEmpty()

    @Test
    fun aUsernameAndAPassword() = ConnectWorld(passwords = true).use { w ->
        w.addLogin("Ann", "correct horse battery")
        Phone(server = nowhere).use { p ->
            runBlocking { p.client.useServer(w.url) }
            assertEquals(listOf("password"), p.client.state.value.providers)
            val url = runBlocking { p.client.startSignin("password") }
            assertTrue(url.startsWith(w.url + "/signin/password?"), url)
            runBlocking { assertTrue(p.client.finishSignin(w.signInAs(url, "ann", "correct horse battery"))) }
            p.ready().let { assertEquals("Ann" to "password", it.email to it.provider) }
        }
    }

    @Test
    fun aServerOfOnesOwnOutlastsTheAccount() {
        val store = Memory()
        Phone(store, server = nowhere).use { p ->
            assertEquals(nowhere, p.client.state.value.server)
            assertNull(p.client.state.value.providers)
            runBlocking { p.client.useServer(" ${world.url}/ ") }
            assertEquals(world.url, p.client.state.value.server)
            assertEquals(listOf("dev"), p.client.state.value.providers)
            runBlocking {
                assertEquals(listOf("dev"), p.client.config().providers)
                assertTrue(p.client.startSignin(null).startsWith(world.url + "/signin?"))
                // not in the middle of signing in: the answer has to go where the question went
                assertFailsWith<AccountException> { p.client.useDefaultServer() }
                p.client.cancelSignin()
            }
            assertEquals(world.url, p.client.state.value.server)
        }
        Phone(store, server = nowhere).use { p ->
            assertEquals(world.url, p.client.state.value.server, "forgotten when the app was closed")
            assertEquals(listOf("dev"), p.client.state.value.providers)
            p.signIn("own@example.test")
            p.ready()
            runBlocking {
                assertFailsWith<AccountException> { p.client.useDefaultServer() }
                assertFailsWith<AccountException> { p.client.useServer(world.url) }
                // another phone knows only the server its build has
                assertTrue(p.client.invite(1).first.endsWith("#" + world.url))
            }
            assertEquals(world.url, p.ready().server)
        }
        Phone(store, server = nowhere).use { p ->
            p.ready()
            runBlocking { p.client.signOut() }
            assertEquals(world.url, p.client.state.value.server)
            assertEquals(setOf(AccountStore.SERVER), store.files.keys)
        }
        Phone(store, server = nowhere).use { p ->
            assertEquals(world.url, p.client.state.value.server)
            runBlocking { p.client.useDefaultServer() }
            assertEquals(nowhere, p.client.state.value.server)
            assertNull(p.client.state.value.providers)
            assertTrue(store.files.isEmpty())
        }
        // the build's own server isn't a choice, however it is written
        phone(store) { p ->
            runBlocking { p.client.useServer(world.url.uppercase() + "/") }
            assertTrue(store.files.isEmpty())
        }
    }

    /** A code decides by itself where it goes, and the next sign-in still goes to the chosen server. */
    @Test
    fun aCodeDecidesForItself() = ConnectWorld().use { w ->
        Phone(server = nowhere).use { a ->
            runBlocking { a.client.useServer(w.url) }
            runBlocking { assertTrue(a.client.finishSignin(w.signIn(a.client.startSignin(null), "far@example.test"))) }
            a.ready()
            phone { b -> // its usual server is the other one
                b.signIn("near@example.test")
                b.ready()
                val (far, near) = runBlocking { a.client.invite(1).first to b.client.invite(1).first }
                assertTrue("#" !in near, near)

                // it chose [w], and the code without a server means the usual one
                val store = Memory()
                phone(store) { c ->
                    runBlocking {
                        c.client.useServer(w.url)
                        c.client.join(near)
                        assertEquals(world.url, c.ready().server)
                        c.client.signOut()
                    }
                    assertEquals(w.url, c.client.state.value.server)
                }
                // it chose nothing, and the code names [w]
                phone { d ->
                    runBlocking {
                        d.client.join(far)
                        assertEquals(w.url, d.ready().server)
                        d.client.signOut()
                    }
                    assertEquals(world.url, d.client.state.value.server)
                }
            }
        }
    }

    /** A key still on a list is taken off on the server that has the list, and no other hears of it. */
    @Test
    fun aKeptKeyStaysWithItsServer() = ConnectWorld().use { w ->
        val asked = java.util.concurrent.CopyOnWriteArrayList<String>()
        val real = OkHttpConnect()
        val http = object : ConnectHttp by real {
            override suspend fun send(method: String, url: String, headers: Map<String, String>, body: ByteArray?): ConnectReply {
                asked += "$method $url"
                return real.send(method, url, headers, body)
            }
        }
        val store = Memory()
        phone { stays ->
            stays.signIn("kit@example.test")
            stays.ready()
            Phone(store, server = nowhere, http = http).use { p ->
                runBlocking { p.client.useServer(world.url) }
                p.signIn("kit@example.test")
                letIn(stays, p)
                p.until("asked") { it.confirm }
                runBlocking { p.client.confirmApproval() }
                p.ready()
                world.stopServer()
                runBlocking { p.client.signOut() }
                assertTrue("\"server\":\"${world.url}\"" in store.text(AccountStore.SECRETS), "the key wasn't kept")

                asked.clear()
                runBlocking {
                    p.client.useServer(w.url)
                    p.client.startSignin(null)
                    p.client.cancelSignin()
                }
                assertTrue(asked.none { it.startsWith("POST ${w.url}") || it.startsWith("GET ${w.url}/v1/roster") }, "$asked")
                assertTrue("\"server\":\"${world.url}\"" in store.text(AccountStore.SECRETS), "the key was dropped")

                world.startServer()
                runBlocking {
                    p.client.useServer(world.url)
                    p.client.startSignin(null)
                }
                stays.until("it's gone") { it.devices.size == 1 }
                assertTrue("\"left\"" !in store.text(AccountStore.SECRETS))
            }
        }
    }

    /** What answers at an address someone typed can be anything. */
    @Test
    fun onlyAConnectServerCanBeChosen() {
        val good = """{"name":"x","version":"1","providers":["google"],"self_hosted":true}"""
        val heads = java.util.concurrent.CopyOnWriteArrayList<String>()
        var answer: (com.sun.net.httpserver.HttpExchange) -> Unit = {}
        val web = com.sun.net.httpserver.HttpServer.create(java.net.InetSocketAddress("127.0.0.1", 0), 0)
        web.executor = java.util.concurrent.Executors.newCachedThreadPool()
        web.createContext("/") { x ->
            heads += x.requestURI.toString()
            heads += x.requestHeaders.keys
            runCatching { answer(x) }
            x.close()
        }
        web.start()
        fun say(status: Int, body: String) = { x: com.sun.net.httpserver.HttpExchange ->
            x.sendResponseHeaders(status, 0)
            x.responseBody.use { it.write(body.encodeToByteArray()) }
        }
        val at = "127.0.0.1:${web.address.port}"
        val store = Memory()
        try {
            Phone(store, server = nowhere).use { p ->
                fun refused(address: String, why: String) {
                    val e = assertFailsWith<AccountException>(address) { runBlocking { p.client.useServer(address) } }
                    assertTrue(why in e.message!!, "$address: ${e.message}")
                    assertEquals(nowhere, p.client.state.value.server)
                    assertTrue(store.files.isEmpty())
                }
                for (body in listOf("<html>hello</html>", "{}", "[]", "", """{"version":"1"}""", good.dropLast(1) + ",\"x\":\"" + "a".repeat(100_000) + "\"}")) {
                    answer = say(200, body)
                    refused("http://$at", "No Connect server found")
                }
                answer = say(404, good)
                refused("http://$at", "No Connect server found")
                answer = { x -> x.responseHeaders.add("Location", world.url + "/v1/config"); x.sendResponseHeaders(302, -1) }
                refused("http://$at", "No Connect server found")
                answer = say(503, "")
                refused("http://$at", "error 503")
                refused("https://$at", "No Connect server found") // nothing there speaks https
                refused("http://127.0.0.1:1", "No server found at http://127.0.0.1:1")
                refused("https://127.0.0.1:${world.node("Own certificate").lanPort}", "isn't trusted")
                // not for the web at all, and one that never says a word
                java.net.ServerSocket(0, 5, java.net.InetAddress.getByName("127.0.0.1")).use { mail ->
                    val t = kotlin.concurrent.thread { runCatching { mail.accept().use { it.getOutputStream().write("* OK IMAP4 ready\r\n".encodeToByteArray()); it.getInputStream().read(); Thread.sleep(200) } } }
                    refused("http://127.0.0.1:${mail.localPort}", "No Connect server found")
                    t.join()
                    val began = System.currentTimeMillis()
                    refused("http://127.0.0.1:${mail.localPort}", "No server found")
                    assertTrue(System.currentTimeMillis() - began < 15_000)
                }
                refused("http://connect.example.com", "starts with https")
                refused("connect.example.com/path", "isn't a server address")
                refused("a server", "isn't a server address")
                // a drip feed doesn't keep anyone waiting
                answer = { x -> x.sendResponseHeaders(200, 0); while (true) { x.responseBody.write(32); x.responseBody.flush(); Thread.sleep(200) } }
                val t = System.currentTimeMillis()
                refused("http://$at", "No server found")
                assertTrue(System.currentTimeMillis() - t < 15_000)

                heads.clear()
                answer = say(200, good)
                runBlocking { p.client.useServer("http://$at") }
                assertEquals(listOf("google"), p.client.state.value.providers)
                assertEquals("/v1/config", heads[0])
                assertTrue(heads.none { it.equals("Authorization", true) || it.equals("Cookie", true) }, "$heads")
            }
        } finally {
            web.stop(0)
        }
        // a damaged note is no choice
        for (bad in listOf("", "x", """{"url":"http://evil.test"}""", """{"url":"https://a.test/x"}""")) {
            store.files[AccountStore.SERVER] = bad.encodeToByteArray()
            Phone(store, server = nowhere).use { assertEquals(nowhere, it.client.state.value.server) }
        }
    }

    /** Holds the answer to one call, as a slow server would, until it is let go. */
    private class Slow : ConnectHttp {
        private val real = OkHttpConnect()
        val asked = java.util.concurrent.CopyOnWriteArrayList<Pair<String, String>>()
        @Volatile var hold: String? = null
        val held = kotlinx.coroutines.CompletableDeferred<Unit>()
        val go = kotlinx.coroutines.CompletableDeferred<Unit>()

        override suspend fun send(method: String, url: String, headers: Map<String, String>, body: ByteArray?): ConnectReply {
            asked += url to headers["Authorization"].orEmpty()
            val mine = hold?.let { url.startsWith(it) } == true
            if (mine) hold = null
            val r = real.send(method, url, headers, body)
            if (mine) {
                held.complete(Unit)
                go.await()
            }
            return r
        }

        override suspend fun lines(url: String, headers: Map<String, String>, quietMs: Long, onOpen: suspend () -> Unit, onLine: suspend (String) -> Unit) = real.lines(url, headers, quietMs, onOpen, onLine)
        override suspend fun peek(url: String) = real.peek(url)
    }

    /** Signs out while [call] is under way, signs in on another server, and only then lets the answer come. */
    private fun lateAnswer(call: String) = ConnectWorld().use { w ->
        val http = Slow()
        Phone(server = nowhere, http = http).use { p ->
            runBlocking { p.client.useServer(world.url) }
            p.signIn("old@example.test")
            p.ready()
            p.until("the old account's address") { it.email == "old@example.test" }
            val old = p.client.membership()!!.second
            // the list grows while this phone isn't listening, so the held answer has news
            p.client.setActive(false)
            p.until("not listening") { !it.online }
            Phone(name = "Tablet").use { b ->
                runBlocking { b.client.join(p.client.invite(1).first) }
                b.ready()
                runBlocking { b.client.invite(2) }
            }
            http.hold = world.url + call
            val late = p.scope.async { runCatching { p.client.reload() } }
            runBlocking {
                withTimeout(10_000) { http.held.await() }
                p.client.signOut(last = true)
                p.client.setActive(true)
                p.client.useServer(w.url)
                assertTrue(p.client.finishSignin(w.signIn(p.client.startSignin(null), "new@example.test")))
            }
            val now = p.ready()
            http.go.complete(Unit)
            runBlocking { withTimeout(30_000) { late.await() } }
            // and the new account goes on as if nothing had been
            runBlocking { p.client.refresh() }
            val s = p.client.state.value
            assertEquals(AccountPhase.READY, s.phase)
            assertEquals(now.id, s.id)
            assertEquals("new@example.test", s.email)
            assertEquals(listOf(now.id), s.devices.map { it.id })
            assertNull(s.alert)
            assertTrue(http.asked.none { (url, by) -> url.startsWith(w.url) && old.id in by }, "the new server heard of the old account")
        }
    }

    @Test
    fun aLateListStaysWithItsAccount() = lateAnswer("/v1/roster")

    @Test
    fun aLatePlanStaysWithItsAccount() = lateAnswer("/v1/me")

    /** A key kept for a server that hangs holds nobody up who signs in elsewhere. */
    @Test
    fun aHangingServerHoldsUpNoOther() = java.net.ServerSocket(0, 50, java.net.InetAddress.getByName("127.0.0.1")).use { dead ->
        val store = Memory()
        val seed = java.util.Base64.getEncoder().encodeToString(Identity.random().seed())
        store.files[AccountStore.SECRETS] = """{"left":[{"seed":"$seed","server":"http://127.0.0.1:${dead.localPort}","account":"0123456789abcdef"}]}""".encodeToByteArray()
        phone(store) { p ->
            runBlocking { p.client.startSignin(null) }
            val t = System.currentTimeMillis()
            runBlocking { p.client.cancelSignin() }
            assertTrue(System.currentTimeMillis() - t < 4_000, "waited for a server that has nothing to do with this")
            assertTrue(dead.localPort.toString() in store.text(AccountStore.SECRETS), "the key was dropped")
        }
    }

    /** Removed on a server a code named: the choice still stands, can be changed, and the next sign-in goes there. */
    @Test
    fun removedThenElsewhere() = ConnectWorld().use { w ->
        val store = Memory()
        phone { a ->
            a.signIn("rae@example.test")
            a.ready()
            Phone(store, server = nowhere).use { p ->
                runBlocking {
                    p.client.useServer(w.url)
                    p.client.join(a.client.invite(1).first + "#" + world.url)
                    assertEquals(world.url, p.ready().server)
                    a.client.removeDevice(p.client.state.value.id)
                }
                p.until("removed") { it.phase == AccountPhase.REMOVED }
                assertEquals(w.url, p.client.state.value.server)
            }
        }
        Phone(store, server = nowhere).use { p ->
            assertEquals(AccountPhase.REMOVED, p.until("read") { !it.loading }.phase)
            assertEquals(w.url, p.client.state.value.server)
            runBlocking { p.client.useDefaultServer() }
            assertEquals(nowhere, p.client.state.value.server)
        }
        Phone(store, server = nowhere).use { p ->
            assertEquals(nowhere, p.until("read") { !it.loading }.server)
            runBlocking {
                p.client.useServer(w.url)
                assertTrue(p.client.finishSignin(w.signIn(p.client.startSignin(null), "rae@example.test")))
            }
            assertEquals(w.url, p.ready().server)
        }
    }

    /** Whoever runs a server may add a way in after choosing it here. Something else in its place changes nothing. */
    @Test
    fun theWaysInAreAskedAgain() {
        var body = ""
        val web = com.sun.net.httpserver.HttpServer.create(java.net.InetSocketAddress("127.0.0.1", 0), 0)
        web.createContext("/") { x ->
            x.sendResponseHeaders(200, 0)
            x.responseBody.use { it.write(body.encodeToByteArray()) }
        }
        web.start()
        fun says(ways: String) { body = """{"name":"x","version":"1","providers":[$ways],"self_hosted":true}""" }
        val store = Memory()
        try {
            Phone(store, server = nowhere).use { p ->
                says("")
                runBlocking { p.client.useServer("http://127.0.0.1:${web.address.port}") }
                assertEquals(emptyList(), p.client.state.value.providers)
                says("\"google\"")
                runBlocking { p.client.ways() }
                assertEquals(listOf("google"), p.client.state.value.providers)
                body = "{}"
                runBlocking { assertFailsWith<AccountException> { p.client.ways() } }
                assertEquals(listOf("google"), p.client.state.value.providers)
            }
        } finally {
            web.stop(0)
        }
        Phone(store, server = nowhere).use { assertEquals(listOf("google"), it.client.state.value.providers) }
    }

    /** The Connect server is the person's own NAS: any browser approves, and the NAS stays on the account. */
    @Test
    fun aNasThatRunsTheAccount() = NasWorld().use { w ->
        File(w.files, "beach.txt").writeText("sand and sea")
        fun phone(name: String) = Phone(name = name, server = w.url, http = OkHttpConnect(NasWorld.trusting()))
        fun signIn(p: Phone, who: String, password: String = NasWorld.PASSWORD) = runBlocking { assertTrue(p.client.finishSignin(w.signIn(p.client.startSignin(null), who, password))) }
        fun approve(p: Phone, by: OkHttpClient) {
            ConnectWorld.waitFor("the request in the web UI", File("")) { w.joins(by).isNotEmpty() }
            val id = w.joins(by)[0]
            w.web("POST", "/api/app/joins/$id/open", by = by)
            val d = p.until("digits") { it.digits != null }.digits
            w.web("POST", "/api/app/joins/$id/approve", """{"code":"$d"}""", by)
            p.until("asked") { it.confirm }
            runBlocking { p.client.confirmApproval() }
        }
        phone("Ann's phone").use { p ->
            assertEquals(listOf("password"), runBlocking { p.client.ways() })
            signIn(p, "ann")
            val waiting = p.until("waiting") { it.phase == AccountPhase.APPROVE }
            assertEquals(w.url + "/?view=devices", waiting.approveAt)
            assertTrue("NAS" in runBlocking { assertFailsWith<ConnectException> { p.client.startOver() } }.message!!)
            approve(p, w.person("ann"))
            val s = p.ready()
            assertTrue(s.onNas && s.approveAt.isEmpty())
            val nas = p.until("the NAS on") { it.devices.any { d -> d.runsAccount && d.online } }.devices.single { it.runsAccount }
            assertEquals("Your account runs on this NAS, so it can't be removed.", runBlocking { assertFailsWith<ConnectException> { p.client.removeDevice(nas.id) } }.message)
            runBlocking { assertEquals("sand and sea", p.reach(nas.id, nearby = false, NasWorld.trusting()).use { it.raw("Photos/beach.txt") }.text()) }
        }
        // someone else on the NAS: turned off, on again, and a reset password
        w.web("POST", "/api/users", """{"username":"ben","password":"${NasWorld.PASSWORD}"}""")
        val ben = w.userId("ben")
        Phone(name = "Ben's phone", server = "https://connect.example.test", http = OkHttpConnect(NasWorld.trusting())).use { p ->
            runBlocking { p.client.useServer(w.url) }
            // signing in and one button on the page: nobody approves it once more
            runBlocking { assertTrue(p.client.finishSignin(w.signIn(p.client.startSignin(null), "ben"))) }
            p.ready()
            assertTrue(w.joins(w.person("ben")).isEmpty())
            w.web("PATCH", "/api/users/$ben", """{"disabled":true}""")
            p.until("told that it is off") { "username is turned off on the NAS" in it.alert.orEmpty() && it.phase == AccountPhase.READY }
            w.web("PATCH", "/api/users/$ben", """{"disabled":false}""")
            p.until("back") { p.client.nudge(); it.online && it.alert == null }
            w.web("PATCH", "/api/users/$ben", """{"password":"another horse battery"}""")
            assertTrue(p.until("off the account") { p.client.nudge(); it.phase == AccountPhase.REMOVED }.onNas)
        }
    }

    /** A server says where to approve; a page anywhere else isn't shown. */
    @Test
    fun approvingOnlyOnTheServerItself() = phone { a ->
        a.signIn("ivy@example.test")
        a.ready()
        val away = object : ConnectHttp by OkHttpConnect() {
            var at = "https://evil.example/?view=devices"
            override suspend fun send(method: String, url: String, headers: Map<String, String>, body: ByteArray?): ConnectReply = OkHttpConnect().send(method, url, headers, body).let {
                if (!url.endsWith("/redeem")) it else ConnectReply(it.status, it.body.decodeToString().replaceFirst("{", "{\"approve_at\":\"$at\",").encodeToByteArray())
            }
        }
        for ((at, shown) in listOf(away.at to "", world.url + ".evil.example/x" to "", world.url + "/?view=devices" to world.url + "/?view=devices")) {
            away.at = at
            Phone(http = away).use { p ->
                p.signIn("ivy@example.test")
                assertEquals(shown, p.until("waiting") { it.phase == AccountPhase.APPROVE }.approveAt)
                runBlocking { p.client.cancelSignin() }
            }
        }
    }
}
