package io.github.xattribution.burrow.core

import kotlinx.serialization.SerializationException

/**
 * Setting up the channel with another device of the same account, with signatures in
 * place of a QR code (enroll.go; docs/CONNECT.md section 5). The other device's keys
 * come from the verified device list, so nobody in between can pose as either end.
 */
internal object Enrollment {
    fun request(me: Identity, to: String, timeMs: Long): Handshake {
        val offer = Crypto.kemOffer()
        val body = concat(byteArrayOf(Wire.VERSION), unhex(me.id), unhex(to), msgBytes(timeMs), Crypto.random(Wire.NONCE), offer.mlkemPublic, offer.x25519Public)
        return Handshake(concat(body, me.sign("enroll", body)), offer)
    }

    fun finish(peer: PublicKeys, hs: Handshake, reply: ByteArray): PairResult {
        val rh = 1 + Wire.ID + Wire.NONCE + Wire.CT + Wire.X
        val head = rh + SIG
        if (reply.size < head + Wire.TAG || reply[0] != Wire.VERSION) throw ChannelException("That device sent a reply the app doesn't understand.")
        if (!peer.verify("enrolled", Crypto.sha256(hs.request, reply.copyOf(rh)), reply.copyOfRange(rh, head)))
            throw ChannelException("What answered isn't that device, so nothing was sent.")
        val ss = hs.offer.finish(reply.copyOfRange(1 + Wire.ID + Wire.NONCE, rh - Wire.X), reply.copyOfRange(rh - Wire.X, rh))
        val th = Crypto.sha256(hs.request, reply.copyOf(head))
        val prk = hkdfExtract(th, ss)
        val payload = Crypto.aesGcm(hkdfExpand(prk, "burrow-v1 pair payload")).open(ByteArray(12), reply.copyOfRange(head, reply.size), th)
        val info = try {
            json.decodeFromString(ServerInfo.serializer(), payload.decodeToString())
        } catch (e: SerializationException) {
            throw ChannelException("That device sent a reply the app doesn't understand.")
        }
        return PairResult(DeviceKeys(reply.copyOfRange(1, 1 + Wire.ID), hkdfExpand(prk, "burrow-v1 device key")), info)
    }

    private const val SIG = 64
}

internal fun unhex(s: String): ByteArray = ByteArray(s.length / 2) { s.substring(2 * it, 2 * it + 2).toInt(16).toByte() }

/** Thrown by [enroll] when the other device refused; [status] is its HTTP status. */
class EnrollRefusedException(val status: Int, message: String) : ChannelException(message)

/** Sets up a device key with [peer] at [base], both on the same verified device list. */
suspend fun enroll(transport: Transport, base: String, me: Identity, peer: PublicKeys, timeMs: Long): PairResult {
    val hs = Enrollment.request(me, peer.id, timeMs)
    val resp = transport.post(base.trimEnd('/') + "/api/d/enroll", OutgoingBody(hs.request.size.toLong()) { it.write(hs.request) })
    val bytes = resp.use { it.body.readByteArray() }
    if (resp.code != 200) throw EnrollRefusedException(resp.code, errorText(bytes, "That device answered with error ${resp.code}."))
    return Enrollment.finish(peer, hs, bytes)
}
