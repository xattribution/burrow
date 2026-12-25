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
class RollbackException : AccountException("The Connect server sent a different or older device list than this phone has seen.")

class NotManagerException : AccountException("This device isn't allowed to manage devices.")

/** A change to the list: the longer list and the entry that makes it so. */
class Change(val roster: Roster, val entry: RosterEntry, val made: Identity? = null)

/** A verified chain. It can only be had from [verify], [extend], [update] or [start], and never changes. */
class Roster private constructor(val account: String) {
    private val list = ArrayList<RosterEntry>()
    private val members = LinkedHashMap<String, Member>()
    private val open = LinkedHashMap<String, Invite>()
    private val gone = HashSet<String>() // ids that had a role and lost it: devices, used and ended codes
    private val keys = HashMap<Int, HashMap<String, ByteArray>>()
    private val added = HashMap<String, String>() // device to the key that signed it on
    private var anchor = "" // id of the first device
    private var ts = 0L // of the last entry

    val entries: List<RosterEntry> get() = list
    val devices: Map<String, Member> get() = members
    val invites: Map<String, Invite> get() = open

    /** The recovery key; null when there is none, because it ended with the device that made it. */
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
        n.added += added
        keys.forEach { (e, m) -> n.keys[e] = HashMap(m) }
        n.anchor = anchor
        n.ts = ts
        n.epoch = epoch
        n.head = head
        n.recovery = recovery
        n.recoveryBy = recoveryBy
        n.recoveryShown = recoveryShown
    }

    /** The device whose entry added [id], or "". */
    fun addedBy(id: String): String = added[id].orEmpty()

    /** Opens the account key of an epoch (0: the current one) as a member, a join code or the recovery key. */
    fun key(by: Identity, epoch: Int = 0): ByteArray {
        val e = if (epoch == 0) this.epoch else epoch
        val sealed = keys[e]?.get(by.id) ?: throw AccountException("This device isn't on the account's device list.")
        val k = by.open(sealed, keyContext(account, e))
        if (k.size != 32) throw ChannelException("Couldn't decrypt: wrong key or damaged data.")
        return k
    }

    // ---- checking ----

    /** A key may only ever have one role on a list: one in two roles would be counted once by some and twice by others. */
    private fun fresh(id: String) = id !in members && id !in open && id !in gone && id != recovery?.id

    /**
     * Whether the recovery key outlives the removal of [ids]. Whoever has a removed
     * device may know the code it made, so that code ends with it, unless no manager is
     * left: then the code is the only way back in, and nobody who could be protected
     * from it remains.
     */
    private fun recoveryStays(ids: List<String>): Boolean {
        if (recovery == null) return false
        if (members.values.none { it.manager && it.id !in ids }) return true
        return recoveryBy in members && recoveryBy !in ids
    }

    /** Some device can approve, invite and remove others. */
    val hasManager: Boolean get() = members.values.any { it.manager }

    private fun apply(e: RosterEntry) {
        val seq = list.size + 1
        fun bad(why: String): Nothing = throw RosterException(seq, why)
        if (seq > MAX_ENTRIES || e.body.size > MAX_ENTRY) bad("too large")
        val b = try {
            Body.read(e.body)
        } catch (x: StrictJson.Bad) {
            bad("unreadable")
        }
        if (b.v != 1L || b.account != account || b.seq != seq.toLong() || b.prev != head) bad("doesn't follow the one before")
        if (b.ts < ts) bad("dated before the one it follows") // so an expired join code can't be used by dating the entry back
        if (b.epoch < 1 || !b.only()) bad("not what this kind of entry says")
        if (b.device != null && !b.device.keys.valid) bad("bad device")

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
                if (seq != 1 || d == null || b.by != d.id || !d.manager || r == null || !r.valid || r.id == b.by || b.epoch != 1L || !r.verify(ANCHOR, anchorMsg(b.by, 1, ""), b.proof)) bad("bad start")
                signer = d.keys
            }
            m != null -> { signer = m.keys; isManager = m.manager }
            inv != null -> { signer = inv.keys; viaInvite = true }
            b.by == recovery?.id -> { signer = recovery!!; viaRecovery = true }
            else -> bad("signed by nobody on the list")
        }
        if (!signer.verify(SIGN, e.body, e.sig)) bad("bad signature")

        fun newKeys() { // the entry must carry the account key for everyone who stays
            val need = members.keys + listOfNotNull(recovery?.id) // never the same id twice: see fresh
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
                if (!fresh(d.id) || members.size >= MAX_DEVICES) bad("device can't be added")
                if (viaInvite) {
                    if (b.ts > inv!!.expires || (d.manager && !inv.manager)) bad("join code expired or not allowed")
                    open.remove(b.by) // one device each
                    gone += b.by
                } else if (!viaRecovery && !isManager) bad("not a manager")
                val k = keyFor(d.id) ?: bad("account key missing")
                members[d.id] = d
                added[d.id] = b.by
                keys.getValue(epoch)[d.id] = k
            }
            "invite" -> {
                val n = b.invite
                if (!isManager || n == null || !n.keys.valid || !sameEpoch) bad("bad invite")
                val id = n.keys.id
                val k = keyFor(id)
                if (!fresh(id) || n.expires > b.ts + INVITE_MAX || k == null || !n.keys.verify(ANCHOR, anchorMsg(anchor, seq, b.prev), b.proof)) bad("bad invite")
                open[id] = n
                keys.getValue(epoch)[id] = k
            }
            "remove" -> {
                val self = b.targets.size == 1 && b.targets[0] == b.by && !viaInvite
                if (!(isManager || viaRecovery || self) || b.targets.isEmpty() || b.epoch != epoch + 1L) bad("bad remove")
                val stays = recoveryStays(b.targets)
                for (t in b.targets) {
                    if (members.remove(t) == null) bad("no such device")
                    gone += t
                }
                gone += open.keys // the removed device may know open join codes
                open.clear()
                recovery?.takeIf { !stays }?.let {
                    gone += it.id
                    recovery = null
                    recoveryBy = ""
                }
                newKeys()
            }
            "recover" -> {
                val r = b.recovery
                if (!isManager || r == null || !r.valid || !fresh(r.id) || !sameEpoch) bad("bad recovery key")
                val k = keyFor(r.id)
                if (k == null || !r.verify(ANCHOR, anchorMsg(anchor, seq, b.prev), b.proof)) bad("bad recovery key")
                recovery?.let { gone += it.id }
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

    private fun sign(by: Identity, b: Body, made: Identity? = null): Change {
        val body = b.copy(account = account, seq = seq + 1L, prev = head, by = by.id).write()
        val e = RosterEntry(body, by.sign(SIGN, body))
        return Change(extend(listOf(e)), e, made)
    }

    private fun proof(by: Identity, first: String) = by.sign(ANCHOR, anchorMsg(first, seq + 1, head))
    private fun body(op: String, epoch: Int = this.epoch) = Body(op = op, epoch = epoch.toLong(), ts = stamp())

    /** Signs a device onto the list. [by] is a manager, a join code's identity or the recovery identity. */
    fun add(by: Identity, dev: PublicKeys, kind: String, manager: Boolean): Change {
        val sealed = dev.sealTo(key(by), keyContext(account, epoch))
        return sign(by, body("add").copy(device = Member(dev, kind, manager), keys = mapOf(dev.id to sealed)))
    }

    /** Makes a join code that adds one device without anyone approving it again. */
    fun invite(by: Identity, manager: Boolean, ttlSeconds: Long): Change {
        if (members[by.id]?.manager != true) throw NotManagerException()
        val inv = Identity.random()
        val sealed = inv.public.sealTo(key(by), keyContext(account, epoch))
        val b = body("invite")
        return sign(by, b.copy(invite = Invite(inv.public, manager, b.ts + minOf(ttlSeconds, INVITE_MAX)), proof = proof(inv, anchor), keys = mapOf(inv.id to sealed)), inv)
    }

    /** Takes devices off the list and gives everyone who stays a new account key. */
    fun remove(by: Identity, vararg ids: String): Change {
        val key = Crypto.random(32)
        val to = members.values.filter { it.id !in ids }.map { it.keys } + listOfNotNull(recovery.takeIf { recoveryStays(ids.asList()) })
        val next = epoch + 1
        return sign(by, body("remove", next).copy(targets = ids.asList(), keys = to.associate { it.id to it.sealTo(key, keyContext(account, next)) }))
    }

    /** Cancels open join codes. */
    fun void(by: Identity, ids: List<String>): Change = sign(by, body("void").copy(targets = ids))

    /** Replaces the recovery key; the old code stops working. */
    fun newRecovery(by: Identity): Change {
        val rec = Identity.random()
        val sealed = rec.public.sealTo(key(by), keyContext(account, epoch))
        return sign(by, body("recover").copy(recovery = rec.public, proof = proof(rec, anchor), keys = mapOf(rec.id to sealed)), rec)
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
            return r.sign(first, r.body("start", 1).copy(
                device = Member(first.public, kind, true), recovery = rec.public, proof = r.proof(rec, first.id),
                keys = listOf(first.public, rec.public).associate { it.id to it.sealTo(key, keyContext(account, 1)) },
            ), rec)
        }
    }

    /**
     * What an entry says. It has exactly one spelling, the one [write] and Go's
     * json.Marshal make: only ids, hex, base64 and known words as text, so nothing ever
     * needs escaping. [read] takes nothing else. An entry one side accepts and the other
     * refuses would split an account, and hide every removal after it.
     */
    private data class Body(
        val op: String, val epoch: Long, val ts: Long,
        val v: Long = 1, val account: String = "", val seq: Long = 0, val prev: String = "", val by: String = "",
        val device: Member? = null, val targets: List<String> = emptyList(), val invite: Invite? = null, val recovery: PublicKeys? = null,
        val proof: ByteArray = ByteArray(0), val keys: Map<String, ByteArray> = emptyMap(),
    ) {
        /**
         * Whether this has just the parts its op uses. What an op ignores, nobody
         * checks, and that is where two versions start to disagree.
         */
        fun only(): Boolean {
            val has = buildSet {
                if (device != null) add("device")
                if (targets.isNotEmpty()) add("targets")
                if (invite != null) add("invite")
                if (recovery != null) add("recovery")
                if (proof.isNotEmpty()) add("proof")
                if (keys.isNotEmpty()) add("keys")
            }
            return when (op) {
                "start" -> has == setOf("device", "recovery", "proof", "keys")
                "add" -> has == setOf("device", "keys")
                "remove" -> has - "keys" == setOf("targets") // maybe nobody stays
                "invite" -> has == setOf("invite", "proof", "keys")
                "recover" -> has == setOf("recovery", "proof", "keys")
                "void" -> has == setOf("targets")
                else -> false
            }
        }

        fun write(): ByteArray = buildString {
            fun PublicKeys.put() = append(""""sign":"${Base64.encode(sign)}","kem":"${Base64.encode(kem)}","x":"${Base64.encode(x)}"""")
            append("""{"v":$v,"account":"$account","seq":$seq,"prev":"$prev","ts":$ts,"op":"$op","by":"$by"""")
            device?.let {
                append(""","device":{""")
                it.keys.put()
                append(""","kind":"${it.kind}","manager":${it.manager}}""")
            }
            if (targets.isNotEmpty()) append(targets.joinToString(",", ""","targets":[""", "]") { "\"$it\"" })
            invite?.let {
                append(""","invite":{""")
                it.keys.put()
                append(""","manager":${it.manager},"expires":${it.expires}}""")
            }
            recovery?.let {
                append(""","recovery":{""")
                it.put()
                append("}")
            }
            if (proof.isNotEmpty()) append(""","proof":"${Base64.encode(proof)}"""")
            if (epoch != 0L) append(""","epoch":$epoch""")
            if (keys.isNotEmpty()) append(keys.entries.sortedBy { it.key }.joinToString(",", ""","keys":{""", "}") { (id, k) -> "\"$id\":\"${Base64.encode(k)}\"" })
            append("}")
        }.encodeToByteArray()

        /** Every text is an id, a hash or a known word. */
        private fun words() = accountId.matches(account) && (prev.isEmpty() || hash.matches(prev)) && ID.matches(by) && targets.all(ID::matches) &&
            keys.keys.all(ID::matches) && (device == null || device.kind in KINDS)

        companion object {
            private val hash = Regex("[0-9a-f]{64}")
            private val ID = Regex("[0-9a-f]{32}")

            fun read(raw: ByteArray): Body {
                val b = read(StrictJson.parse(raw))
                if (!b.words() || !b.write().contentEquals(raw)) throw StrictJson.Bad()
                return b
            }

            private fun decode(s: String): ByteArray = try {
                Base64.decode(s)
            } catch (e: IllegalArgumentException) {
                throw StrictJson.Bad()
            }

            private class Fields(v: Any?) {
                @Suppress("UNCHECKED_CAST")
                private val m = (v as? Map<String, Any?>) ?: throw StrictJson.Bad()

                operator fun get(k: String): Any? = m[k]
                fun long(k: String): Long = if (k in m) m[k] as? Long ?: throw StrictJson.Bad() else 0
                fun text(k: String): String = if (k in m) m[k] as? String ?: throw StrictJson.Bad() else ""
                fun flag(k: String): Boolean = if (k in m) m[k] as? Boolean ?: throw StrictJson.Bad() else false
                fun bytes(k: String): ByteArray = decode(text(k))
                fun keys() = PublicKeys(bytes("sign"), bytes("kem"), bytes("x"))
            }

            // lenient about what's missing or unknown: the comparison in read(raw) isn't
            private fun read(v: Any?): Body {
                val f = Fields(v)
                return Body(
                    v = f.long("v"), account = f.text("account"), seq = f.long("seq"), prev = f.text("prev"), ts = f.long("ts"), op = f.text("op"), by = f.text("by"),
                    device = f["device"]?.let { d -> Fields(d).run { Member(keys(), text("kind"), flag("manager")) } },
                    targets = f["targets"]?.let { l -> (l as? List<*> ?: throw StrictJson.Bad()).map { it as? String ?: throw StrictJson.Bad() } }.orEmpty(),
                    invite = f["invite"]?.let { d -> Fields(d).run { Invite(keys(), flag("manager"), long("expires")) } },
                    recovery = f["recovery"]?.let { d -> Fields(d).keys() },
                    proof = f.bytes("proof"), epoch = f.long("epoch"),
                    keys = f["keys"]?.let { d -> (d as? Map<*, *> ?: throw StrictJson.Bad()).entries.associate { (id, k) -> id as String to decode(k as? String ?: throw StrictJson.Bad()) } }.orEmpty(),
                )
            }
        }
    }
}
