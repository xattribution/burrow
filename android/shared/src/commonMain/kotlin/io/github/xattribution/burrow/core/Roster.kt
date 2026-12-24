package io.github.xattribution.burrow.core

import kotlinx.serialization.Serializable
import kotlin.io.encoding.Base64

// The account's device list: internal/account/roster.go in Kotlin, rule for rule.
// An append-only chain of signed entries, each naming the hash of the one before.
// Every device checks the whole chain itself, so the Connect server that stores it
// can't add a device, drop one, or show an older list.

/** An entry as stored and sent: the exact bytes that were signed. */
@Serializable
class RosterEntry(
    @Serializable(Bytes::class) val body: ByteArray,
    @Serializable(Bytes::class) val sig: ByteArray,
) {
    val hash: String by lazy { Crypto.sha256(tagged("entry", ByteArray(0)), body, sig).hex() }
}

class Member(val keys: PublicKeys, val kind: String, val manager: Boolean) {
    val id: String get() = keys.id
}

class Invite(val keys: PublicKeys, val manager: Boolean, val expires: Long)

/** The device list the server sent doesn't check out. */
class RosterException(seq: Int, why: String) : AccountException("The device list doesn't check out: entry $seq: $why")

/** The server sent a different or older list than this device has seen. */
class RollbackException : AccountException("Burrow Connect sent a different or older device list than this phone has seen.")

class NotManagerException : AccountException("This device isn't allowed to manage devices.")

/** A change to the list: the longer list and the entry that makes it so. */
class Change(val roster: Roster, val entry: RosterEntry, val made: Identity? = null)

/** A verified chain. It can only be had from [verify], [extend], [update] or [start], and never changes. */
class Roster private constructor(val account: String) {
    private val list = ArrayList<RosterEntry>()
    private val members = LinkedHashMap<String, Member>()
    private val open = LinkedHashMap<String, Invite>()
    private val gone = HashSet<String>()
    private val keys = HashMap<Int, HashMap<String, ByteArray>>()
    private var anchor = "" // id of the first device
    private var ts = 0L // of the last entry

    val entries: List<RosterEntry> get() = list
    val devices: Map<String, Member> get() = members
    val invites: Map<String, Invite> get() = open

    /** The recovery key; null when there is none, because the device that made it was removed. */
    var recovery: PublicKeys? = null
        private set

    /** The device that made the recovery key. */
    var recoveryBy = ""
        private set
    var epoch = 0
        private set
    var head = ""
        private set

    private var recoveryShown = false

    /** Someone was given a recovery code for this list. The key a list starts with is never shown to anyone. */
    val hasCode: Boolean get() = recovery != null && recoveryShown

    val seq: Int get() = list.size

    /** Whether entry [seq] of the list has this hash. */
    fun contains(seq: Int, hash: String) = seq in 1..list.size && list[seq - 1].hash == hash

    operator fun contains(id: String) = id in members
    fun removed(id: String) = id in gone

    /** Verifies more entries on top of this list and returns the longer one. */
    fun extend(more: List<RosterEntry>): Roster = copy().apply { more.forEach(::apply) }

    /** Takes a whole chain and accepts it only as a continuation of this one. */
    fun update(all: List<RosterEntry>): Roster {
        if (all.size < list.size || list.indices.any { list[it].hash != all[it].hash }) throw RollbackException()
        return extend(all.drop(list.size))
    }

    private fun copy() = Roster(account).also { n ->
        n.list += list
        n.members += members
        n.open += open
        n.gone += gone
        keys.forEach { (e, m) -> n.keys[e] = HashMap(m) }
        n.anchor = anchor
        n.ts = ts
        n.epoch = epoch
        n.head = head
        n.recovery = recovery
        n.recoveryBy = recoveryBy
        n.recoveryShown = recoveryShown
    }

    /** Opens the account key of an epoch (0: the current one) as a member, a join code or the recovery key. */
    fun key(by: Identity, epoch: Int = 0): ByteArray {
        val e = if (epoch == 0) this.epoch else epoch
        val sealed = keys[e]?.get(by.id) ?: throw AccountException("This device isn't on the account's device list.")
        val k = by.open(sealed, keyContext(account, e))
        if (k.size != 32) throw ChannelException("Couldn't decrypt: wrong key or damaged data.")
        return k
    }

    // ---- checking ----

    private class Body(
        val v: Long, val account: String, val seq: Long, val prev: String, val ts: Long, val op: String, val by: String,
        val device: Member?, val targets: List<String>, val invite: Invite?, val recovery: PublicKeys?, val proof: ByteArray,
        val epoch: Long, val keys: Map<String, ByteArray>,
    )

    private fun apply(e: RosterEntry) {
        val seq = list.size + 1
        fun bad(why: String): Nothing = throw RosterException(seq, why)
        if (seq > MAX_ENTRIES || e.body.size > MAX_ENTRY) bad("too large")
        val b = try {
            read(StrictJson.parse(e.body))
        } catch (x: StrictJson.Bad) {
            bad("unreadable")
        }
        if (b.v != 1L || b.account != account || b.seq != seq.toLong() || b.prev != head) bad("doesn't follow the one before")
        if (b.ts < ts) bad("dated before the one it follows") // so an expired join code can't be used by dating the entry back
        if (b.device != null && (!b.device.keys.valid || b.device.kind !in KINDS)) bad("bad device")

        // who signed it, and may they do this
        val signer: PublicKeys
        var isManager = false
        var viaInvite = false
        var viaRecovery = false
        val m = members[b.by]
        val inv = open[b.by]
        when {
            b.op == "start" -> {
                val d = b.device
                val r = b.recovery
                if (seq != 1 || d == null || b.by != d.id || !d.manager || r == null || !r.valid || b.epoch != 1L || !r.verify(ANCHOR, anchorMsg(b.by, 1, ""), b.proof)) bad("bad start")
                signer = d.keys
            }
            m != null -> { signer = m.keys; isManager = m.manager }
            inv != null -> { signer = inv.keys; viaInvite = true }
            b.by == recovery?.id -> { signer = recovery!!; viaRecovery = true }
            else -> bad("signed by nobody on the list")
        }
        if (!signer.verify(SIGN, e.body, e.sig)) bad("bad signature")

        fun newKeys() { // the entry must carry the account key for everyone who stays
            val need = members.keys + listOfNotNull(recovery?.id)
            if (b.keys.size != need.size || need.any { b.keys[it]?.isNotEmpty() != true }) bad("account key not shared with everyone")
            epoch = b.epoch.toInt()
            keys[epoch] = HashMap(b.keys)
        }

        val sameEpoch = b.epoch == epoch.toLong()
        fun keyFor(id: String) = b.keys[id]?.takeIf { it.isNotEmpty() && b.keys.size == 1 }

        when (b.op) {
            "start" -> {
                anchor = b.by
                recovery = b.recovery!!
                recoveryBy = b.by
                members[b.by] = b.device!!
                newKeys()
            }
            "add" -> {
                val d = b.device
                if (d == null || !sameEpoch) bad("bad add")
                if (d.id in members || d.id in gone || members.size >= MAX_DEVICES) bad("device can't be added")
                if (viaInvite) {
                    if (b.ts > inv!!.expires || (d.manager && !inv.manager)) bad("join code expired or not allowed")
                    open.remove(b.by) // one device each
                } else if (!viaRecovery && !isManager) bad("not a manager")
                val k = keyFor(d.id) ?: bad("account key missing")
                members[d.id] = d
                keys.getValue(epoch)[d.id] = k
            }
            "invite" -> {
                val n = b.invite
                if (!isManager || n == null || !n.keys.valid || !sameEpoch) bad("bad invite")
                val id = n.keys.id
                val k = keyFor(id)
                if (id in open || id in members || id in gone || n.expires > b.ts + INVITE_MAX || k == null || !n.keys.verify(ANCHOR, anchorMsg(anchor, seq, b.prev), b.proof)) bad("bad invite")
                open[id] = n
                keys.getValue(epoch)[id] = k
            }
            "remove" -> {
                val self = b.targets.size == 1 && b.targets[0] == b.by && !viaInvite
                if (!(isManager || viaRecovery || self) || b.targets.isEmpty() || b.epoch != epoch + 1L) bad("bad remove")
                for (t in b.targets) {
                    if (members.remove(t) == null) bad("no such device")
                    gone += t
                }
                gone += open.keys // the removed device may know open join codes
                open.clear()
                if (recoveryBy in gone) { // whoever has the removed device may know its recovery code
                    recovery = null
                    recoveryBy = ""
                }
                newKeys()
            }
            "recover" -> {
                val r = b.recovery
                if (!isManager || r == null || !r.valid || !sameEpoch) bad("bad recovery key")
                val k = keyFor(r.id)
                if (k == null || !r.verify(ANCHOR, anchorMsg(anchor, seq, b.prev), b.proof)) bad("bad recovery key")
                recovery = r
                recoveryBy = b.by
                recoveryShown = true
                keys.getValue(epoch)[r.id] = k
            }
            "void" -> {
                if (!isManager || b.targets.isEmpty() || !sameEpoch) bad("bad cancellation")
                for (t in b.targets) {
                    if (open.remove(t) == null) bad("no such join code")
                    gone += t
                }
            }
            else -> bad("unknown kind")
        }
        ts = b.ts
        list += e
        head = e.hash
    }

    /**
     * What a recovery key and a join code sign when they are made: the account and the
     * exact place on its list. Whoever holds only a code can so tell the real list from
     * one the server made up, or one that leaves out a removed device's removal.
     */
    private fun anchorMsg(first: String, seq: Int, prev: String) = "$account $first $seq $prev".encodeToByteArray()

    /** Open join codes whose time has passed. Someone could still try one with a dishonest server's help, so a manager voids them. */
    fun expired(now: Long = nowSeconds()): List<String> = open.values.filter { now > it.expires }.map { it.keys.id }.sorted()

    // ---- making entries ----

    /** Now, or the last entry's time if that device's clock was ahead. */
    private fun stamp() = maxOf(nowSeconds(), ts)

    private fun sign(by: Identity, op: String, epoch: Int, keys: Map<String, ByteArray>, ts: Long = stamp(), made: Identity? = null, fields: StringBuilder.() -> Unit): Change {
        // in the order Go writes them; readers don't depend on it
        val text = buildString {
            append("""{"v":1,"account":"$account","seq":${seq + 1},"prev":"$head","ts":$ts,"op":"$op","by":"${by.id}"""")
            fields()
            append(""","epoch":$epoch""")
            if (keys.isNotEmpty()) append(keys.entries.sortedBy { it.key }.joinToString(",", ""","keys":{""", "}") { (id, k) -> "\"$id\":\"${Base64.encode(k)}\"" })
            append("}")
        }
        val body = text.encodeToByteArray()
        val e = RosterEntry(body, by.sign(SIGN, body))
        return Change(extend(listOf(e)), e, made)
    }

    private fun json(p: PublicKeys) = """"sign":"${Base64.encode(p.sign)}","kem":"${Base64.encode(p.kem)}","x":"${Base64.encode(p.x)}""""
    private fun proof(by: Identity, first: String) = ""","proof":"${Base64.encode(by.sign(ANCHOR, anchorMsg(first, seq + 1, head)))}""""
    private fun targets(ids: List<String>) = ids.joinToString(",", ""","targets":[""", "]") { "\"$it\"" }

    /** Signs a device onto the list. [by] is a manager, a join code's identity or the recovery identity. */
    fun add(by: Identity, dev: PublicKeys, kind: String, manager: Boolean): Change {
        val sealed = dev.sealTo(key(by), keyContext(account, epoch))
        return sign(by, "add", epoch, mapOf(dev.id to sealed)) {
            append(""","device":{${json(dev)},"kind":"$kind","manager":$manager}""")
        }
    }

    /** Makes a join code that adds one device without anyone approving it again. */
    fun invite(by: Identity, manager: Boolean, ttlSeconds: Long): Change {
        if (members[by.id]?.manager != true) throw NotManagerException()
        val inv = Identity.random()
        val sealed = inv.public.sealTo(key(by), keyContext(account, epoch))
        val ts = stamp()
        return sign(by, "invite", epoch, mapOf(inv.id to sealed), ts, inv) {
            append(""","invite":{${json(inv.public)},"manager":$manager,"expires":${ts + minOf(ttlSeconds, INVITE_MAX)}}""")
            append(proof(inv, anchor))
        }
    }

    /** Takes devices off the list and gives everyone who stays a new account key. */
    fun remove(by: Identity, vararg ids: String): Change {
        val key = Crypto.random(32)
        val to = members.values.filter { it.id !in ids }.map { it.keys } + listOfNotNull(recovery.takeIf { recoveryBy !in ids })
        val next = epoch + 1
        return sign(by, "remove", next, to.associate { it.id to it.sealTo(key, keyContext(account, next)) }) {
            append(targets(ids.asList()))
        }
    }

    /** Cancels open join codes. */
    fun void(by: Identity, ids: List<String>): Change = sign(by, "void", epoch, emptyMap()) { append(targets(ids)) }

    /** Replaces the recovery key; the old code stops working. */
    fun newRecovery(by: Identity): Change {
        val rec = Identity.random()
        val sealed = rec.public.sealTo(key(by), keyContext(account, epoch))
        return sign(by, "recover", epoch, mapOf(rec.id to sealed), made = rec) {
            append(""","recovery":{${json(rec.public)}}""")
            append(proof(rec, anchor))
        }
    }

    companion object {
        const val MAX_DEVICES = 100
        const val MAX_ENTRIES = 5000
        const val MAX_ENTRY = 256 shl 10
        const val INVITE_MAX = 7 * 24 * 3600L
        val KINDS = setOf("windows", "mac", "linux", "nas", "android", "ios", "web")
        private const val SIGN = "roster"
        private const val ANCHOR = "anchor"
        private val accountId = Regex("[0-9A-Za-z_-]{1,128}")

        private fun keyContext(account: String, epoch: Int) = "account key $account $epoch".encodeToByteArray()

        /** Checks a whole chain from its first entry. */
        fun verify(account: String, entries: List<RosterEntry>): Roster {
            if (entries.isEmpty()) throw RosterException(0, "empty")
            return Roster(account).apply { entries.forEach(::apply) }
        }

        /** Begins an account with its first device. [Change.made] is the recovery identity. */
        fun start(account: String, first: Identity, kind: String): Change {
            require(accountId.matches(account))
            val rec = Identity.random()
            val key = Crypto.random(32)
            val r = Roster(account)
            return r.sign(first, "start", 1, listOf(first.public, rec.public).associate { it.id to it.sealTo(key, keyContext(account, 1)) }, made = rec) {
                append(""","device":{${r.json(first.public)},"kind":"$kind","manager":true}""")
                append(""","recovery":{${r.json(rec.public)}}""")
                append(r.proof(rec, first.id))
            }
        }

        // ---- reading a body: every field known, each of its own type ----

        private class Fields(v: Any?, vararg known: String) {
            @Suppress("UNCHECKED_CAST")
            private val m = (v as? Map<String, Any?>) ?: throw StrictJson.Bad()

            init {
                // a rule this version doesn't know can't be skipped silently
                if (m.keys.any { it !in known }) throw StrictJson.Bad()
            }

            operator fun get(k: String): Any? = m[k]
            fun long(k: String): Long = if (k in m) m[k] as? Long ?: throw StrictJson.Bad() else 0
            fun text(k: String): String = if (k in m) m[k] as? String ?: throw StrictJson.Bad() else ""
            fun flag(k: String): Boolean = if (k in m) m[k] as? Boolean ?: throw StrictJson.Bad() else false
            fun bytes(k: String): ByteArray = decode(text(k))
            fun keys() = PublicKeys(bytes("sign"), bytes("kem"), bytes("x"))
        }

        private fun decode(s: String): ByteArray = try {
            Base64.decode(s)
        } catch (e: IllegalArgumentException) {
            throw StrictJson.Bad()
        }

        private fun read(v: Any?): Body {
            val f = Fields(v, "v", "account", "seq", "prev", "ts", "op", "by", "device", "targets", "invite", "recovery", "proof", "epoch", "keys")
            return Body(
                v = f.long("v"), account = f.text("account"), seq = f.long("seq"), prev = f.text("prev"), ts = f.long("ts"), op = f.text("op"), by = f.text("by"),
                device = f["device"]?.let { d -> Fields(d, "sign", "kem", "x", "kind", "manager").run { Member(keys(), text("kind"), flag("manager")) } },
                targets = f["targets"]?.let { l -> (l as? List<*> ?: throw StrictJson.Bad()).map { it as? String ?: throw StrictJson.Bad() } }.orEmpty(),
                invite = f["invite"]?.let { d -> Fields(d, "sign", "kem", "x", "manager", "expires").run { Invite(keys(), flag("manager"), long("expires")) } },
                recovery = f["recovery"]?.let { d -> Fields(d, "sign", "kem", "x").keys() },
                proof = f.bytes("proof"), epoch = f.long("epoch"),
                keys = f["keys"]?.let { d -> (d as? Map<*, *> ?: throw StrictJson.Bad()).entries.associate { (id, k) -> id as String to decode(k as? String ?: throw StrictJson.Bad()) } }.orEmpty(),
            )
        }
    }
}
