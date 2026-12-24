package io.github.xattribution.burrow.core

import io.github.xattribution.burrow.testing.ConnectWorld
import kotlinx.serialization.Serializable
import org.junit.AfterClass
import java.io.BufferedReader
import kotlin.io.encoding.Base64
import kotlin.test.Test
import kotlin.test.assertContentEquals
import kotlin.test.assertEquals
import kotlin.test.assertFailsWith
import kotlin.test.assertTrue

/** The Kotlin trust core against internal/account itself: the two must agree byte for byte. */
class AccountInteropTest {
    @Serializable
    private data class Msg(
        val op: String = "", val account: String = "",
        @Serializable(Bytes::class) val seed: ByteArray? = null,
        val public: PublicKeys? = null, val entries: List<RosterEntry>? = null, val kind: String = "", val manager: Boolean = false,
        val ids: List<String> = emptyList(), val epoch: Int = 0,
        @Serializable(Bytes::class) val data: ByteArray? = null,
        @Serializable(Bytes::class) val context: ByteArray? = null,
        val label: String = "", val root: String = "",
        @Serializable(Bytes::class) val rn: ByteArray? = null,
        @Serializable(Bytes::class) val rm: ByteArray? = null,
        val text: String = "", val url: String = "", val seq: Int = 0, val head: String = "", val error: String = "",
    )

    companion object {
        private val proc: Process by lazy { ProcessBuilder(ConnectWorld.interop.absolutePath).redirectError(ProcessBuilder.Redirect.INHERIT).start() }
        private val out: BufferedReader by lazy { proc.inputStream.bufferedReader() }

        private fun go(q: Msg): Msg = synchronized(this) {
            proc.outputStream.write((json.encodeToString(Msg.serializer(), q) + "\n").encodeToByteArray())
            proc.outputStream.flush()
            json.decodeFromString(Msg.serializer(), out.readLine())
        }

        private fun ok(q: Msg): Msg = go(q).also { check(it.error.isEmpty()) { "${q.op}: ${it.error}" } }

        @AfterClass @JvmStatic
        fun down() {
            proc.destroy()
        }

        const val ACCT = "0123456789abcdef0123"
    }

    private fun same(k: Roster, g: Msg) {
        assertEquals(g.seq, k.seq)
        assertEquals(g.head, k.head)
        assertEquals(g.root, k.entries.first().hash)
        assertEquals(g.text, k.recoveryBy)
        assertEquals(g.epoch, k.epoch)
        assertEquals(g.ids, k.devices.keys.sorted())
    }

    @Test
    fun identitiesAndSealing() {
        repeat(5) {
            val me = Identity.random()
            val g = ok(Msg("identity", seed = me.seed()))
            assertEquals(g.root, me.id)
            assertContentEquals(g.public!!.bytes, me.public.bytes)
            val plain = ByteArray(100 * it) { i -> i.toByte() }
            val ctx = "context $it".encodeToByteArray()
            assertContentEquals(plain, me.open(ok(Msg("seal", public = me.public, data = plain, context = ctx)).data ?: ByteArray(0), ctx))
            val sealed = me.public.sealTo(plain, ctx)
            assertContentEquals(plain, ok(Msg("open", seed = me.seed(), data = sealed, context = ctx)).data ?: ByteArray(0))
            assertFailsWith<ChannelException> { me.open(sealed, "other".encodeToByteArray()) }
            sealed[sealed.size - 1] = (sealed.last() + 1).toByte()
            assertFailsWith<ChannelException> { me.open(sealed, ctx) }
            assertTrue(go(Msg("open", seed = me.seed(), data = sealed, context = ctx)).error.isNotEmpty())

            val key = Crypto.random(32)
            assertContentEquals(plain, openWith(key, ok(Msg("sealwith", context = key, data = plain, label = "presence")).data!!, "presence"))
            assertContentEquals(plain, ok(Msg("openwith", context = key, data = sealWith(key, plain, "presence"), label = "presence")).data ?: ByteArray(0))
            assertTrue(go(Msg("openwith", context = key, data = sealWith(key, plain, "presence"), label = "other")).error.isNotEmpty())
        }
        // keys no honest device has
        assertTrue(!PublicKeys(ByteArray(32), ByteArray(Wire.EK) { -1 }, ByteArray(32)).valid)
        assertTrue(!PublicKeys(ByteArray(31), Identity.random().public.kem, ByteArray(32)).valid)
    }

    @Test
    fun codesAndDigitsAndRequests() {
        repeat(20) {
            val seed = Crypto.random(32)
            for (p in listOf(Codes.RECOVERY, Codes.JOIN)) {
                val code = Codes.encode(p, seed)
                assertEquals(ok(Msg("code", label = p, data = seed)).text, code)
                val typed = code.lowercase().replace('1', 'l').replace('0', 'o').replace("-", " ")
                assertContentEquals(seed, Codes.decode(p, typed))
                assertContentEquals(seed, ok(Msg("decode", label = p, text = typed)).data)
                val typo = code.dropLast(3) + (if (code[code.length - 3] == 'A') 'B' else 'A') + code.takeLast(2)
                assertFailsWith<BadCodeException> { Codes.decode(p, typo) }
                assertTrue(go(Msg("decode", label = p, text = typo)).error.isNotEmpty())
            }
            val n = Identity.random().public
            val rN = Approval.nonce()
            val rM = Approval.nonce()
            val g = ok(Msg("sas", account = ACCT, root = "aa".repeat(32), public = n, rn = rN, rm = rM))
            assertContentEquals(g.data, Approval.commit(n, rN))
            assertEquals(g.text, Approval.digits(ACCT, "aa".repeat(32), n, rN, rM))
        }
        val me = Identity.random()
        val body = """{"x":1}""".encodeToByteArray()
        val url = "http://Connect.Example.test:8443/v1/roster?after=3"
        val auth = me.authorization("POST", "Connect.Example.test:8443", "/v1/roster?after=3", body)
        assertEquals(me.id, ok(Msg("auth", public = me.public, url = url, kind = "POST", data = body, text = auth)).text)
        assertTrue(go(Msg("auth", public = me.public, url = url, kind = "PUT", data = body, text = auth)).error.isNotEmpty())
        val stream = me.authorization("POST", "a.test", "/r/x/api/d", null)
        assertEquals(me.id, ok(Msg("auth", public = me.public, url = "http://a.test/r/x/api/d", kind = "POST", manager = true, text = stream)).text)

        val j = JoinCode.parse("netspline://join?code=" + percentEncode(Codes.encode("BJ", ByteArray(32)) + "@$ACCT#connect.example.org"))
        assertEquals(ACCT, j.account)
        assertEquals("https://connect.example.org", j.server)
        assertEquals("https://a.test", serverUrl("a.test:443"))
        for ((typed, url) in mapOf(
            "https://a.test/" to "https://a.test", "HTTPS://A.Test:08443/" to "https://a.test:8443", "a.test:0443" to "https://a.test", "192.168.1.5:8443" to "https://192.168.1.5:8443",
            "http://127.0.0.1:8080" to "http://127.0.0.1:8080", "http://localhost:80/" to "http://localhost", "http://[::1]:81" to "http://[::1]:81", " a.test\n" to "https://a.test", "[fd00::5]" to "https://[fd00::5]",
            // spelled as it goes over the wire, or no signature would fit
            "http://[0:0:0:0:0:0:0:1]:81" to "http://[::1]:81", "[FD00:0:0:1:0:0:0:05]" to "https://[fd00:0:0:1::5]", "[1:0:2:3:4:5:6:7]" to "https://[1:0:2:3:4:5:6:7]", "[::]" to "https://[::]",
        )) assertEquals(url, serverUrl(typed), typed)
        for (bad in listOf(
            "http://evil.test", "http://192.168.1.5", "http://localhost.evil.test", "http://127.0.0.1.evil.test", "http://127.0.0.1@evil.test", "ftp://x", "a b", "a.test/path", "a.test?x", "a.test#x",
            "me@a.test", "me:pw@a.test", "a.test:", "a.test:0", "a.test:65536", "a..test", ".", "https://", "https:a.test", "a.\ntest", "a.test.", "[::::]", "[1:2]", "[1::2::3]", "[12345::]", "[1:2:3:4:5:6:7:8:9]", "[]", "[fe80::1%25eth0]", "b\u00fccher.test", "a\uff0etest", "",
        )) assertEquals(null, serverUrl(bad), bad)
    }

    /** Every kind of entry, made in turn by one side and then the other, on one chain. */
    @Test
    fun oneChainFromBothSides() {
        val a = Identity.random()
        val b = Identity.random()
        val c = Identity.random()
        val nas = Identity.random()
        for (goFirst in listOf(true, false)) {
            var turn = goFirst
            var r: Roster
            var rec: Identity
            if (goFirst) {
                val g = ok(Msg("start", account = ACCT, seed = a.seed(), kind = "windows"))
                r = Roster.verify(ACCT, g.entries!!)
                rec = Identity(g.seed!!)
                same(r, g)
            } else {
                val k = Roster.start(ACCT, a, "windows")
                r = k.roster
                rec = k.made!!
                same(r, ok(Msg("verify", account = ACCT, entries = r.entries)))
            }

            fun step(q: Msg, kotlin: (Roster) -> Change): Identity? {
                turn = !turn
                if (turn) {
                    val g = ok(q.copy(account = ACCT, entries = r.entries))
                    r = r.update(g.entries!!)
                    same(r, g)
                    return g.seed?.let(::Identity)
                }
                val k = kotlin(r)
                r = k.roster
                same(r, ok(Msg("verify", account = ACCT, entries = r.entries)))
                return k.made
            }

            fun keyAgrees(who: Identity) = assertContentEquals(ok(Msg("key", account = ACCT, entries = r.entries, seed = who.seed())).data, r.key(who))

            step(Msg("add", seed = a.seed(), public = b.public, kind = "android", manager = true)) { it.add(a, b.public, "android", true) }
            keyAgrees(b)
            var inv = step(Msg("invite", seed = b.seed())) { it.invite(b, false, 3600) }!!
            keyAgrees(inv)
            step(Msg("add", seed = inv.seed(), public = nas.public, kind = "nas")) { it.add(inv, nas.public, "nas", false) }
            val key1 = r.key(nas)
            rec = step(Msg("recover", seed = a.seed())) { it.newRecovery(a) }!!
            step(Msg("add", seed = rec.seed(), public = c.public, kind = "mac", manager = true)) { it.add(rec, c.public, "mac", true) }
            inv = step(Msg("invite", seed = c.seed(), manager = true)) { it.invite(c, true, 3600) }!!
            val spare = step(Msg("invite", seed = c.seed())) { it.invite(c, true, 3600) }!!
            assertEquals(listOf(inv.id, spare.id).sorted(), r.expired(System.currentTimeMillis() / 1000 + 3700))
            assertEquals(emptyList(), r.expired())
            step(Msg("void", seed = c.seed(), ids = listOf(spare.id))) { it.void(c, listOf(spare.id)) }
            assertTrue(spare.id !in r.invites && r.removed(spare.id))
            assertEquals(a.id, r.recoveryBy)
            step(Msg("remove", seed = c.seed(), ids = listOf(a.id, b.id))) { it.remove(c, a.id, b.id) }
            assertEquals(2, r.epoch)
            // the recovery code of the removed device goes with it
            assertEquals(null, r.recovery)
            assertFailsWith<AccountException> { r.add(rec, Identity.random().public, "mac", true) }
            assertTrue(go(Msg("add", account = ACCT, entries = r.entries, seed = rec.seed(), public = Identity.random().public, kind = "mac", manager = true)).error.isNotEmpty())
            rec = step(Msg("recover", seed = c.seed())) { it.newRecovery(c) }!!
            assertTrue(!r.key(nas).contentEquals(key1))
            keyAgrees(nas)
            keyAgrees(c)
            keyAgrees(rec)
            assertContentEquals(key1, r.key(nas, 1))
            assertTrue(a.id !in r && r.removed(a.id) && inv.id !in r.invites)
            assertFailsWith<AccountException> { r.key(a) }
            step(Msg("remove", seed = nas.seed(), ids = listOf(nas.id))) { it.remove(nas, nas.id) } // itself
            assertEquals(listOf(c.id), r.devices.keys.toList())

            // what neither side allows
            for (q in listOf(
                Msg("add", seed = c.seed(), public = a.public, kind = "mac"), // came back with a removed key
                Msg("add", seed = a.seed(), public = Identity.random().public, kind = "mac"), // signed by a removed device
                Msg("add", seed = c.seed(), public = Identity.random().public, kind = "fridge"),
                Msg("add", seed = c.seed(), public = c.public, kind = "mac"),
            )) {
                assertTrue(go(q.copy(account = ACCT, entries = r.entries)).error.isNotEmpty())
                assertFailsWith<AccountException> { r.add(Identity(q.seed!!), q.public!!, q.kind, false) }
            }
        }
    }

    /** Bodies written by hand and signed for real: both sides must refuse the same ones. */
    @Test
    fun tamperedListsAreRefusedByBoth() {
        val a = Identity.random()
        val b = Identity.random()
        val other = Identity.random()
        val s = Roster.start(ACCT, a, "windows").roster
        val add = s.add(a, b.public, "mac", false)
        val r = add.roster

        fun refused(what: String, entries: List<RosterEntry>, account: String = ACCT) {
            assertTrue(go(Msg("verify", account = account, entries = entries)).error.isNotEmpty(), "Go took: $what")
            assertFailsWith<AccountException>(what) { Roster.verify(account, entries) }
        }

        fun signed(by: Identity, body: String) = body.encodeToByteArray().let { RosterEntry(it, by.sign("roster", it)) }
        val e = add.entry
        val text = e.body.decodeToString()

        // the body as it is, signed again, still works on both sides
        ok(Msg("verify", account = ACCT, entries = listOf(s.entries[0], signed(a, text))))
        Roster.verify(ACCT, listOf(s.entries[0], signed(a, text)))

        refused("a changed byte", listOf(s.entries[0], RosterEntry(text.replace("\"manager\":false", "\"manager\":true ").encodeToByteArray(), e.sig)))
        refused("a changed signature", listOf(s.entries[0], RosterEntry(e.body, e.sig.copyOf().also { it[5] = (it[5] + 1).toByte() })))
        refused("the wrong label", listOf(s.entries[0], RosterEntry(e.body, a.sign("request", e.body))))
        refused("another account", r.entries, "ffff456789abcdef0123")
        refused("no start", listOf(e))
        refused("twice", listOf(s.entries[0], e, e))
        refused("a stranger's signature", listOf(s.entries[0], signed(other, text)))
        refused("a stranger named", listOf(s.entries[0], signed(other, text.replace("\"by\":\"${a.id}\"", "\"by\":\"${other.id}\""))))
        refused("a field from the future", listOf(s.entries[0], signed(a, text.dropLast(1) + ",\"rule\":1}")))
        refused("an unknown field in the device", listOf(s.entries[0], signed(a, text.replace("\"kind\":\"mac\"", "\"kind\":\"mac\",\"x2\":1"))))
        refused("a later version", listOf(s.entries[0], signed(a, text.replace("\"v\":1", "\"v\":2"))))
        refused("a wrong number", listOf(s.entries[0], signed(a, text.replace("\"seq\":2", "\"seq\":3"))))
        refused("another predecessor", listOf(s.entries[0], signed(a, text.replace(s.head, "00".repeat(32)))))
        refused("another epoch", listOf(s.entries[0], signed(a, text.replace("\"epoch\":1", "\"epoch\":2"))))
        refused("an unknown kind of entry", listOf(s.entries[0], signed(a, text.replace("\"op\":\"add\"", "\"op\":\"merge\""))))
        refused("text after the end", listOf(s.entries[0], signed(a, "$text{}")))
        refused("no account key", listOf(s.entries[0], signed(a, text.replace("\"${b.id}\":", "\"${other.id}\":"))))
        val byManager = r.remove(a, b.id).entry.body.decodeToString()
        refused("not a manager", r.entries + signed(b, byManager.replace("\"by\":\"${a.id}\"", "\"by\":\"${b.id}\"").replace("\"targets\":[\"${b.id}\"]", "\"targets\":[\"${a.id}\"]").replace("\"${a.id}\":\"", "\"${b.id}\":\"")))
        assertFailsWith<AccountException> { r.remove(b, a.id) }

        // one spelling, and only the parts an op uses
        val t = ",\"epoch\""
        for ((what, body) in listOf(
            "a name twice" to text.replace("\"kind\":\"mac\"", "\"kind\":\"nas\",\"kind\":\"mac\""), "other capitals" to text.replace("\"op\":", "\"OP\":"),
            "half a surrogate" to text.replace(t, ",\"targets\":[\"\\ud800\"]$t"), "null" to text.replace(t, ",\"invite\":null$t"), "an empty list" to text.replace(t, ",\"targets\":[]$t"),
            "an empty proof" to text.replace(t, ",\"proof\":\"\"$t"), "a part it doesn't use" to text.replace(t, ",\"targets\":[\"${a.id}\"]$t"),
            "manager left out" to text.replace(",\"manager\":false", ""), "a space" to text.replace("\"op\":", "\"op\": "), "an escape" to text.replace("\"add\"", "\"\\u0061dd\""),
        )) {
            assertTrue(body != text, what)
            refused(what, listOf(s.entries[0], signed(a, body)))
        }
        val broken = text.replace(t, ",\"targets\":[\"#\"]$t").encodeToByteArray().also { it[it.indexOf('#'.code.toByte())] = -1 }
        refused("broken UTF-8", listOf(s.entries[0], RosterEntry(broken, a.sign("roster", broken))))

        // keys and signatures libraries judge differently: the neutral point, order 8, off the curve
        val fixed = ByteArray(64).also { it[0] = 1 } // anyone's signature for the neutral key
        for (k in listOf("01" + "00".repeat(31), "00".repeat(32), "c7176a703d4dd84fba3c0b760d10670f2a2053fa2c39ccc64ec7fd7792ac037a", "02" + "00".repeat(31), "ee" + "ff".repeat(30) + "7f")) {
            val odd = PublicKeys(unhex(k), b.public.kem, b.public.x)
            assertTrue(!odd.valid && !odd.verify("roster", ByteArray(1), fixed), k)
            val swapped = text.replace(Base64.encode(b.public.sign), Base64.encode(odd.sign)).replace(b.id, odd.id)
            refused("signing key $k", listOf(s.entries[0], signed(a, swapped)))
        }
        val flat = PublicKeys(b.public.sign, b.public.kem, ByteArray(32))
        refused("a flat exchange key", listOf(s.entries[0], signed(a, text.replace("\"x\":\"${Base64.encode(b.public.x)}\"", "\"x\":\"${Base64.encode(flat.x)}\"").replace(b.id, flat.id))))

        // a list the server made up for someone who holds only a code: the code's anchor gives it away
        val fake = Roster.start(ACCT, other, "windows")
        val real = s.entries[0].body.decodeToString()
        val realRecovery = Regex("\"recovery\":\\{[^}]*},\"proof\":\"[^\"]*\"").find(real)!!.value
        val fakeText = fake.entry.body.decodeToString()
        val fakeRecovery = Regex("\"recovery\":\\{[^}]*},\"proof\":\"[^\"]*\"").find(fakeText)!!.value
        val swapped = fakeText.replace(fakeRecovery, realRecovery).replace(fake.made!!.id, s.recovery!!.id)
        refused("a made-up list with the real recovery key", listOf(signed(other, swapped)))

        // a removed device copies a code made after its removal onto a list that leaves the removal out
        val withoutB = r.remove(a, b.id).roster
        val invited = withoutB.invite(a, false, 3600)
        val copied = r.invite(a, false, 3600).entry.body.decodeToString()
        fun part(body: String, re: String) = Regex(re).find(body)!!.value
        val fields = "\"invite\":\\{[^}]*},\"proof\":\"[^\"]*\""
        val moved = copied.replace(part(copied, fields), part(invited.entry.body.decodeToString(), fields))
            .replace(Regex("\"keys\":\\{\"[0-9a-f]{32}\""), "\"keys\":{\"${invited.made!!.id}\"")
        refused("a join code's proof on another list", r.entries + signed(a, moved))

        // dated back
        val dated = r.add(a, other.public, "mac", false).entry.body.decodeToString()
        refused("a date before the last entry", r.entries + signed(a, dated.replace(Regex("\"ts\":\\d+"), "\"ts\":1000")))

        // rollback and swaps against what this device has seen
        assertFailsWith<RollbackException> { r.update(s.entries) }
        assertFailsWith<RollbackException> { r.update(Roster.start(ACCT, a, "windows").roster.add(a, b.public, "mac", false).roster.entries) }
        assertEquals(r.head, r.update(r.entries).head)
    }

    /** The last manager leaves a NAS behind: the recovery code is the only way back in, on both sides. */
    @Test
    fun codeOutlivesTheLastManager() {
        val (a, nas, c) = List(3) { Identity.random() }
        val made = Roster.start(ACCT, a, "windows").roster.add(a, nas.public, "nas", false).roster.newRecovery(a)
        val rec = made.made!!
        val alone = made.roster.remove(a, a.id).roster
        assertTrue(alone.hasCode && !alone.hasManager)
        assertEquals(alone.head, ok(Msg("remove", account = ACCT, entries = alone.entries, seed = nas.seed(), ids = listOf(nas.id))).entries!!.let { Roster.verify(ACCT, it.dropLast(1)).head })
        val back = Roster.verify(ACCT, ok(Msg("add", account = ACCT, entries = alone.entries, seed = rec.seed(), public = c.public, kind = "mac", manager = true)).entries!!)
        val next = back.remove(c, nas.id).roster
        assertEquals(null, next.recovery)
        same(next, ok(Msg("verify", account = ACCT, entries = next.entries)))
        // a key keeps to one role
        assertFailsWith<AccountException> { made.roster.add(a, rec.public, "mac", true) }
        assertTrue(go(Msg("add", account = ACCT, entries = made.roster.entries, seed = a.seed(), public = rec.public, kind = "mac", manager = true)).error.isNotEmpty())
        // the only device signs itself off
        val one = Roster.start(ACCT, a, "windows").roster.remove(a, a.id).roster
        same(one, ok(Msg("verify", account = ACCT, entries = one.entries)))
    }

    /** Thousands of small changes to real entries, signed for real: whatever one side takes, the other takes too. */
    @Test
    fun bothSidesJudgeAlike() {
        val seed = System.nanoTime()
        val rnd = kotlin.random.Random(seed)
        val a = Identity.random()
        val b = Identity.random()
        val s = Roster.start(ACCT, a, "windows").roster.add(a, b.public, "mac", true).roster.newRecovery(b).roster.invite(a, true, 3600).roster
        val open = s.invites.keys.toList()
        val real = listOf(s.add(a, Identity.random().public, "nas", false), s.invite(b, false, 60), s.remove(a, b.id), s.remove(b, b.id), s.newRecovery(a), s.void(a, open)).map { it.entry.body.decodeToString() }
        val field = Regex("\"(\\w+)\":(\\[[^]]*]|\\{[^}]*}|\"[^\"]*\"|\\w+)")
        val odd = listOf("null", "\"\"", "[]", "{}", "0", "-0", "1", "2", "3", "true", "false", "\"${a.id}\"", "[\"${a.id}\"]", "[\"${a.id}\",\"${b.id}\"]", "[\"${open[0]}\"]", "\"\\ud800\"", "1e0", "9223372036854775808", "\"add\"", "\"remove\"", "\"void\"", "\"invite\"")
        var taken = 0
        repeat(1500) {
            var t = real.random(rnd)
            repeat(rnd.nextInt(3)) {
                val fs = (real.flatMap { field.findAll(it) } + field.findAll(t)).toList()
                val mine = field.findAll(t).toList()
                val f = if (mine.isEmpty()) return@repeat else mine.random(rnd)
                t = when (rnd.nextInt(6)) {
                    0 -> t.replaceRange(f.range, "\"${f.groupValues[1]}\":${odd.random(rnd)}")
                    1 -> t.removeRange(f.range).replace(",,", ",").replace("{,", "{").replace(",}", "}")
                    2 -> t.replaceRange(f.range, f.value + "," + fs.random(rnd).value)
                    3 -> t.replaceRange(f.range, fs.random(rnd).value)
                    4 -> rnd.nextInt(t.length).let { i -> t.replaceRange(i, i + 1, " {}[],:\"\\\u00e9<&0Aa=".random(rnd).toString()) }
                    else -> t.replaceRange(f.range, "\"${f.groupValues[1]}\":${fs.random(rnd).groupValues[2]}")
                }
            }
            val by = listOf(a, b).random(rnd)
            val body = t.encodeToByteArray()
            val all = s.entries + RosterEntry(body, by.sign("roster", body))
            val g = go(Msg("verify", account = ACCT, entries = all))
            val k = runCatching { Roster.verify(ACCT, all) }
            assertEquals(g.error.isEmpty(), k.isSuccess, "seed $seed: Go says '${g.error}', Kotlin '${k.exceptionOrNull()}' about $t")
            k.onSuccess { taken++; same(it, g) }
        }
        assertTrue(taken in 200..1400, "$taken of 1500 taken: the changes don't test much")
    }

    @Test
    fun strictJson() {
        fun p(s: String) = StrictJson.parse(s.encodeToByteArray())
        assertEquals(mapOf("a" to 1L, "b" to listOf("x\né", null, true, -5L)), p(""" { "a" : 1, "b":["x\n\u00e9",null,true,-5] } """))
        for (bad in listOf("", "{", "{\"a\":1,}", "[1 2]", "01", "1.0", "1e3", "\"\\ud800\"", "\"\t\"", "{\"a\":1,\"a\":1}", "nul", "{}x", "99999999999999999999", "[".repeat(50)))
            assertFailsWith<StrictJson.Bad>(bad) { p(bad) }
        assertFailsWith<StrictJson.Bad> { StrictJson.parse(byteArrayOf('"'.code.toByte(), -1, '"'.code.toByte())) }
        assertEquals("YQ==", Base64.encode("a".encodeToByteArray()))
    }
}
