package io.github.xattribution.burrow.core

import kotlinx.serialization.KSerializer
import kotlinx.serialization.Serializable
import kotlinx.serialization.descriptors.PrimitiveKind
import kotlinx.serialization.descriptors.PrimitiveSerialDescriptor
import kotlinx.serialization.descriptors.SerialDescriptor
import kotlinx.serialization.encoding.Decoder
import kotlinx.serialization.encoding.Encoder
import kotlin.io.encoding.Base64

// Device identities, sealing and the codes people carry: internal/account/identity.go
// and join.go in Kotlin. Labels and layouts have to match those files byte for byte;
// AccountInteropTest checks that against the Go code.

/** Something about the account doesn't check out. The message is meant for the person. */
open class AccountException(message: String) : Exception(message)

class BadCodeException : AccountException("That code isn't complete or has a typo.")

/** Go's []byte in JSON: standard base64 with padding. */
internal object Bytes : KSerializer<ByteArray> {
    override val descriptor: SerialDescriptor = PrimitiveSerialDescriptor("Bytes", PrimitiveKind.STRING)
    override fun serialize(encoder: Encoder, value: ByteArray) = encoder.encodeString(Base64.encode(value))
    override fun deserialize(decoder: Decoder): ByteArray = Base64.decode(decoder.decodeString())
}

private const val PREFIX = "burrow-account-v1 "

internal fun tagged(label: String, msg: ByteArray) = concat((PREFIX + label + "\u0000").encodeToByteArray(), msg)

internal fun derive(secret: ByteArray, salt: ByteArray?, label: String, n: Int) = hkdf(secret, salt, (PREFIX + label).encodeToByteArray(), n)

/** The public half of an identity. Its id is a hash of the keys, so an id can't be pointed at different keys. */
@Serializable
class PublicKeys(
    /** Ed25519 */
    @Serializable(Bytes::class) val sign: ByteArray = ByteArray(0),
    /** ML-KEM-768 encapsulation key */
    @Serializable(Bytes::class) val kem: ByteArray = ByteArray(0),
    /** X25519 */
    @Serializable(Bytes::class) val x: ByteArray = ByteArray(0),
) {
    internal val bytes: ByteArray get() = concat(sign, kem, x)

    val id: String by lazy { Crypto.sha256(tagged("id", bytes)).copyOf(ID_LEN).hex() }

    /**
     * Refuses keys no honest device has, the same ones Go does. Libraries disagree about
     * odd keys (points of small order, points written two ways), and a key one device
     * takes and another doesn't would split the account.
     */
    val valid: Boolean by lazy { sign.size == 32 && x.size == 32 && validKem(kem) && Crypto.x25519Usable(x) && Crypto.ed25519Prime(sign) }

    fun verify(label: String, msg: ByteArray, sig: ByteArray): Boolean =
        sign.size == 32 && sig.size == 64 && Crypto.ed25519Prime(sign) && Crypto.ed25519Prime(sig.copyOf(32)) && Crypto.ed25519Verify(sign, tagged(label, msg), sig)

    /**
     * Encrypts to these keys with ML-KEM-768 and X25519 together, so both would have
     * to be broken: ciphertext, ephemeral X25519 key, AES-256-GCM. [context] is
     * authenticated, not sent.
     */
    fun sealTo(plain: ByteArray, context: ByteArray): ByteArray {
        if (!valid) throw AccountException("That isn't a valid device key.")
        val eph = Crypto.random(32)
        val s2 = Crypto.x25519(eph, x)
        val (s1, ct) = Crypto.mlkemEncapsulate(kem)
        val head = concat(ct, Crypto.x25519Public(eph))
        return concat(head, Crypto.aesGcm(sealKey(s1, s2, head, this)).seal(ByteArray(12), plain, context))
    }

    companion object {
        const val ID_LEN = 16

        /** FIPS 203's check on an encapsulation key: every 12-bit coefficient is below q. */
        private fun validKem(k: ByteArray): Boolean {
            if (k.size != Wire.EK) return false
            for (i in 0 until Wire.EK - 32 step 3) {
                val a = k[i].toInt() and 0xff
                val b = k[i + 1].toInt() and 0xff
                val c = k[i + 2].toInt() and 0xff
                if ((a or ((b and 15) shl 8)) >= 3329 || ((b shr 4) or (c shl 4)) >= 3329) return false
            }
            return true
        }
    }
}

private fun sealKey(s1: ByteArray, s2: ByteArray, head: ByteArray, p: PublicKeys) =
    derive(concat(s1, s2), Crypto.sha256(head, p.bytes), "seal", 32)

/** A device (or a join code, or a recovery code): one 32-byte seed every key derives from. */
class Identity(seed: ByteArray) {
    private val secret = seed.copyOf().also { require(it.size == SEED_LEN) { "a seed is 32 bytes" } }
    private val signSeed = derive(secret, null, "sign", 32)
    private val kemSeed = derive(secret, null, "kem", 64)
    private val xKey = derive(secret, null, "x25519", 32)

    val public = PublicKeys(Crypto.ed25519Public(signSeed), Crypto.mlkemPublic(kemSeed), Crypto.x25519Public(xKey))
    val id: String get() = public.id

    /** The secret everything derives from. Store it like a private key. */
    fun seed(): ByteArray = secret.copyOf()

    /** Signs [msg] for one purpose: a signature made under one [label] is worth nothing under another. */
    fun sign(label: String, msg: ByteArray): ByteArray = Crypto.ed25519Sign(signSeed, tagged(label, msg))

    fun open(sealed: ByteArray, context: ByteArray): ByteArray {
        val h = Wire.CT + Wire.X
        if (sealed.size < h + Wire.TAG) throw ChannelException("Couldn't decrypt: wrong key or damaged data.")
        val head = sealed.copyOf(h)
        val s1 = Crypto.mlkemDecapsulate(kemSeed, head.copyOf(Wire.CT))
        val s2 = Crypto.x25519(xKey, head.copyOfRange(Wire.CT, h))
        return Crypto.aesGcm(sealKey(s1, s2, head, public)).open(ByteArray(12), sealed.copyOfRange(h, sealed.size), context)
    }

    /** The Authorization header for one request to the Connect server; [body] null marks a streamed one. */
    fun authorization(method: String, host: String, uri: String, body: ByteArray?, now: Long = nowSeconds()): String {
        val nonce = Crypto.random(12).hex()
        val hash = if (body == null) "stream" else Crypto.sha256(body).hex()
        val msg = listOf(method, host.lowercase(), uri, now.toString(), nonce, hash).joinToString("\n")
        return "Burrow $id $now $nonce ${b64url.encode(sign("request", msg.encodeToByteArray()))}"
    }

    companion object {
        const val SEED_LEN = 32
        fun random() = Identity(Crypto.random(SEED_LEN))
    }
}

// ---- encryption under the account key ----

/** A random salt picks a fresh key each time: salt, AES-256-GCM. */
internal fun sealWith(key: ByteArray, plain: ByteArray, label: String): ByteArray {
    val salt = Crypto.random(32)
    return concat(salt, Crypto.aesGcm(derive(key, salt, "with $label", 32)).seal(ByteArray(12), plain, ByteArray(0)))
}

internal fun openWith(key: ByteArray, sealed: ByteArray, label: String): ByteArray {
    if (sealed.size < 48) throw ChannelException("Couldn't decrypt: wrong key or damaged data.")
    return Crypto.aesGcm(derive(key, sealed.copyOf(32), "with $label", 32)).open(ByteArray(12), sealed.copyOfRange(32, sealed.size), ByteArray(0))
}

// ---- codes people carry ----

/** Recovery codes (BR) and join codes (BJ): a seed in Crockford's base32, in groups of five, with a checksum. */
object Codes {
    const val RECOVERY = "BR"
    const val JOIN = "BJ"
    private const val ALPHABET = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

    fun encode(prefix: String, seed: ByteArray): String {
        val sum = Crypto.sha256("${PREFIX}code $prefix".encodeToByteArray(), seed)
        return prefix + base32(concat(seed, sum.copyOf(2))).chunked(5).joinToString("") { "-$it" }
    }

    fun decode(prefix: String, code: String): ByteArray {
        val s = buildString {
            for (c in code.uppercase()) when (c) {
                '-', ' ', '\n', '\r', '\t' -> {}
                'I', 'L' -> append('1')
                'O' -> append('0')
                else -> append(c)
            }
        }
        if (!s.startsWith(prefix)) throw BadCodeException()
        val b = unbase32(s.substring(prefix.length)) ?: throw BadCodeException()
        if (b.size != Identity.SEED_LEN + 2) throw BadCodeException()
        val seed = b.copyOf(Identity.SEED_LEN)
        // also refuses a last character with stray bits
        if (encode(prefix, seed).replace("-", "") != s) throw BadCodeException()
        return seed
    }

    /** Which kind of code [text] starts like, or null. */
    fun kindOf(text: String): String? = text.trim().uppercase().let { t -> listOf(RECOVERY, JOIN).firstOrNull { t.startsWith(it) } }

    private fun base32(b: ByteArray): String = buildString {
        var acc = 0
        var bits = 0
        for (x in b) {
            acc = (acc shl 8) or (x.toInt() and 0xff)
            bits += 8
            while (bits >= 5) {
                bits -= 5
                append(ALPHABET[(acc shr bits) and 31])
            }
            acc = acc and ((1 shl bits) - 1)
        }
        if (bits > 0) append(ALPHABET[(acc shl (5 - bits)) and 31])
    }

    private fun unbase32(s: String): ByteArray? {
        val out = ByteArray(s.length * 5 / 8)
        var acc = 0
        var bits = 0
        var n = 0
        for (c in s) {
            val v = ALPHABET.indexOf(c)
            if (v < 0) return null
            acc = (acc shl 5) or v
            bits += 5
            if (bits >= 8) {
                bits -= 8
                out[n++] = (acc shr bits).toByte()
                acc = acc and ((1 shl bits) - 1)
            }
        }
        return out
    }
}

/** What a join code says: the one-use invite, the account it belongs to, and the server when it isn't the usual one. */
class JoinCode(val seed: ByteArray, val account: String, val server: String?) {
    companion object {
        private val hexId = Regex("[0-9a-f]{8,64}")
        private val joinLink = Regex("[a-z][a-z0-9]*://join\\?.*")

        /** A join link, whichever edition of the app made it. */
        fun isLink(text: String) = joinLink.matches(text.trim())

        fun parse(text: String): JoinCode {
            var t = text.trim()
            if (isLink(t)) t = parseQuery(t.substringAfter('?'))["code"].orEmpty()
            val rest = t.substringBefore('#')
            val at = rest.indexOf('@')
            if (at < 0) throw BadCodeException()
            val seed = Codes.decode(Codes.JOIN, rest.substring(0, at))
            val account = rest.substring(at + 1).trim()
            if (!hexId.matches(account)) throw BadCodeException()
            val server = if ('#' in t) serverUrl(t.substringAfter('#').trim()) ?: throw BadCodeException() else null
            return JoinCode(seed, account, server)
        }

        fun link(scheme: String, code: String) = "$scheme://join?code=" + percentEncode(code)
    }
}

/**
 * A Connect server's address without a path, or null, from what a person typed or a join
 * code says; the same rule as serverURL on a computer. Plain http only on this machine (for tests and development).
 */
fun serverUrl(s: String): String? {
    val t = s.trim()
    val full = (if ("://" in t) t else "https://$t").trimEnd('/').lowercase()
    val m = Regex("(https?)://([a-z0-9-]+(?:\\.[a-z0-9-]+)*|\\[[0-9a-f:]+])(?::([0-9]{1,5}))?").matchEntire(full) ?: return null
    val (scheme, typed, port) = m.destructured
    val host = if (typed.startsWith('[')) "[" + (ipv6(typed.trim('[', ']')) ?: return null) + "]" else typed
    if (scheme == "http" && host != "127.0.0.1" && host != "localhost" && host != "[::1]") return null
    val usual = if (scheme == "https") 443 else 80
    val p = if (port.isEmpty()) usual else port.toInt()
    if (p !in 1..65535) return null
    // the default port isn't part of the Host a signature covers
    return "$scheme://$host" + if (p == usual) "" else ":$p"
}

/** An IPv6 address in its one short spelling, which is what goes out as the Host a signature covers; null if it isn't one. */
private fun ipv6(s: String): String? {
    val halves = s.split("::")
    val parts = halves.map { h -> if (h.isEmpty()) emptyList() else h.split(':').map { if (it.length in 1..4) it.toInt(16) else return null } }
    val zeros = 8 - parts.sumOf { it.size }
    if (halves.size > 2 || (if (halves.size == 1) zeros != 0 else zeros < 1)) return null
    val g = parts[0] + List(zeros) { 0 } + parts.getOrElse(1) { emptyList() }
    fun run(at: Int) = g.drop(at).takeWhile { it == 0 }.size
    val at = g.indices.maxBy(::run) // the first of the longest
    fun hex(l: List<Int>) = l.joinToString(":") { it.toString(16) }
    return if (run(at) < 2) hex(g) else hex(g.take(at)) + "::" + hex(g.drop(at + run(at)))
}

/** A server's address the way people write it: without the https that goes without saying. */
fun serverName(url: String): String = url.removePrefix("https://")

// ---- approving a new device by six digits (join.go explains the exchange) ----

object Approval {
    const val NONCE = 32

    fun nonce(): ByteArray = Crypto.random(NONCE)

    fun commit(p: PublicKeys, rN: ByteArray): ByteArray = Crypto.sha256(tagged("commit", ByteArray(0)), p.bytes, rN)

    fun checkCommit(commit: ByteArray, p: PublicKeys, rN: ByteArray): Boolean = rN.size == NONCE && constantTimeEquals(commit, commit(p, rN))

    /** The six digits both devices show. [head] is the hash of the last entry each sees, so equal digits also mean the same device list. */
    fun digits(account: String, head: String, p: PublicKeys, rN: ByteArray, rM: ByteArray): String {
        val h = Crypto.sha256(tagged("sas", "$account\u0000$head\u0000".encodeToByteArray()), p.bytes, rN, rM)
        var v = 0uL
        for (i in 0 until 8) v = (v shl 8) or (h[i].toULong() and 0xffuL)
        return (v % 1_000_000uL).toString().padStart(6, '0')
    }

    fun same(a: String, b: String): Boolean = a.length == 6 && constantTimeEquals(a.encodeToByteArray(), b.encodeToByteArray())
}
