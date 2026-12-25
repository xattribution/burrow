package io.github.xattribution.burrow.core

/**
 * The primitives the channel needs, supplied per platform (BouncyCastle and the
 * JCA on Android and the JVM; CryptoKit would back an iPhone build).
 */
internal expect object Crypto {
    fun random(n: Int): ByteArray
    fun sha256(vararg parts: ByteArray): ByteArray
    fun hmacSha256(key: ByteArray, vararg parts: ByteArray): ByteArray

    /** A fresh ML-KEM-768 and X25519 key pair for one key exchange. */
    fun kemOffer(): KemOffer

    /** AES-256-GCM with a 16-byte tag. */
    fun aesGcm(key: ByteArray): Aead

    // ---- long-lived identities (an account's devices, join codes and recovery codes) ----

    /** The Ed25519 public key of a 32-byte seed. */
    fun ed25519Public(seed: ByteArray): ByteArray
    fun ed25519Sign(seed: ByteArray, message: ByteArray): ByteArray
    fun ed25519Verify(publicKey: ByteArray, message: ByteArray, signature: ByteArray): Boolean

    /** Whether these 32 bytes are the one spelling of a point of the curve's main group, other than the neutral one. */
    fun ed25519Prime(point: ByteArray): Boolean

    /** Whether a key exchange with this key gives a secret (some keys give everyone the same one). */
    fun x25519Usable(publicKey: ByteArray): Boolean

    /** The ML-KEM-768 encapsulation key of a 64-byte seed (d then z, FIPS 203). */
    fun mlkemPublic(seed: ByteArray): ByteArray

    /** A fresh shared secret for [publicKey] and the ciphertext that carries it. Throws [ChannelException] for a bad key. */
    fun mlkemEncapsulate(publicKey: ByteArray): Pair<ByteArray, ByteArray>
    fun mlkemDecapsulate(seed: ByteArray, ciphertext: ByteArray): ByteArray
    fun x25519Public(secret: ByteArray): ByteArray

    /** Throws [ChannelException] for a point that would give an all-zero secret. */
    fun x25519(secret: ByteArray, publicKey: ByteArray): ByteArray
}

internal interface KemOffer {
    /** ML-KEM-768 encapsulation key, 1184 bytes. */
    val mlkemPublic: ByteArray

    /** X25519 public key, 32 bytes. */
    val x25519Public: ByteArray

    /** Decapsulates the server's ciphertext and agrees on X25519: both shared secrets, concatenated. */
    fun finish(ciphertext: ByteArray, serverX25519: ByteArray): ByteArray
}

internal interface Aead {
    fun seal(nonce: ByteArray, plain: ByteArray, aad: ByteArray): ByteArray

    /** Throws [ChannelException] when authentication fails. */
    fun open(nonce: ByteArray, sealed: ByteArray, aad: ByteArray): ByteArray
}

// HKDF-SHA-256 (RFC 5869). Every key Burrow derives is 32 bytes, one block.

internal fun hkdfExtract(salt: ByteArray?, ikm: ByteArray): ByteArray =
    Crypto.hmacSha256(salt ?: ByteArray(32), ikm)

internal fun hkdfExpand(prk: ByteArray, info: ByteArray): ByteArray =
    Crypto.hmacSha256(prk, info, byteArrayOf(1))

internal fun hkdfExpand(prk: ByteArray, label: String): ByteArray = hkdfExpand(prk, label.encodeToByteArray())

/** HKDF with a salt and any output length, as Go's hkdf.Key(sha256.New, secret, salt, info, n). */
internal fun hkdf(secret: ByteArray, salt: ByteArray?, info: ByteArray, n: Int): ByteArray {
    val prk = hkdfExtract(salt, secret)
    var block = ByteArray(0)
    var out = ByteArray(0)
    var i = 1
    while (out.size < n) {
        block = Crypto.hmacSha256(prk, block, info, byteArrayOf(i++.toByte()))
        out += block
    }
    return out.copyOf(n)
}

/** HKDF with no salt, as Go's hkdf.Key(sha256.New, secret, nil, label, 32). */
internal fun hkdfKey(secret: ByteArray, label: String): ByteArray = hkdfExpand(hkdfExtract(null, secret), label)

internal fun constantTimeEquals(a: ByteArray, b: ByteArray): Boolean {
    if (a.size != b.size) return false
    var d = 0
    for (i in a.indices) d = d or (a[i].toInt() xor b[i].toInt())
    return d == 0
}

internal fun concat(vararg parts: ByteArray): ByteArray {
    val out = ByteArray(parts.sumOf { it.size })
    var off = 0
    for (p in parts) {
        p.copyInto(out, off)
        off += p.size
    }
    return out
}
