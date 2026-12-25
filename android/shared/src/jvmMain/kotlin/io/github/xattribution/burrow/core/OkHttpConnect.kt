package io.github.xattribution.burrow.core

import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.launch
import kotlinx.coroutines.suspendCancellableCoroutine
import kotlinx.coroutines.withContext
import kotlinx.coroutines.withTimeoutOrNull
import okhttp3.Call
import okhttp3.Callback
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Protocol
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody
import okio.Buffer
import okio.ForwardingSink
import okio.ForwardingSource
import okio.buffer
import java.io.IOException
import java.net.InetSocketAddress
import java.net.NetworkInterface
import java.net.ProtocolException
import java.net.Socket
import java.net.URI
import java.security.SecureRandom
import java.security.cert.CertificateException
import java.security.cert.X509Certificate
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicInteger
import javax.net.ssl.SSLContext
import javax.net.ssl.SSLException
import javax.net.ssl.SSLPeerUnverifiedException
import javax.net.ssl.SSLSocket
import javax.net.ssl.X509TrustManager
import kotlin.coroutines.resume
import kotlin.coroutines.resumeWithException
import kotlin.time.Duration.Companion.milliseconds
import kotlin.time.TimeMark
import kotlin.time.TimeSource

/** The Connect server over OkHttp: public certificates only, no redirects, bounded waits. */
class OkHttpConnect(base: OkHttpClient = OkHttpClient()) : ConnectHttp {
    private val client = base.newBuilder().followRedirects(false).followSslRedirects(false)
        .connectTimeout(10, TimeUnit.SECONDS).readTimeout(30, TimeUnit.SECONDS).writeTimeout(30, TimeUnit.SECONDS).callTimeout(45, TimeUnit.SECONDS).build()

    private fun request(method: String, url: String, headers: Map<String, String>, body: ByteArray?): Request {
        val rb = body?.toRequestBody((headers["Content-Type"] ?: "application/json").toMediaType()) ?: if (method == "POST" || method == "PUT") ByteArray(0).toRequestBody() else null
        return Request.Builder().url(url).method(method, rb).apply { headers.forEach { (k, v) -> if (k != "Content-Type") header(k, v) } }.build()
    }

    override suspend fun send(method: String, url: String, headers: Map<String, String>, body: ByteArray?): ConnectReply =
        reply(client, request(method, url, headers, body), 32L shl 20)

    override suspend fun peek(url: String): ConnectReply = try {
        reply(client.newBuilder().callTimeout(10, TimeUnit.SECONDS).build(), request("GET", url, emptyMap(), null), 64L shl 10)
    } catch (e: ConnectDownException) {
        // a long page, a server without https on that port, or one that isn't for the web, like a mail server: something is there, and it isn't what was asked for
        if (e !is ConnectUntrustedException && (e.cause is TooLongException || e.cause is SSLException || e.cause is ProtocolException)) ConnectReply(0, ByteArray(0)) else throw e
    }

    private suspend fun reply(c: OkHttpClient, r: Request, most: Long): ConnectReply = try {
        c.newCall(r).await().use { withContext(Dispatchers.IO) { ConnectReply(it.code, it.body.source().readAtMost(most)) } }
    } catch (e: IOException) {
        throw down(e)
    }

    private fun down(e: IOException) =
        if (e is SSLPeerUnverifiedException || generateSequence<Throwable>(e) { it.cause }.take(10).any { it is CertificateException }) ConnectUntrustedException(e) else ConnectDownException(e)

    override suspend fun lines(url: String, headers: Map<String, String>, quietMs: Long, onOpen: suspend () -> Unit, onLine: suspend (String) -> Unit): ConnectReply {
        val c = client.newBuilder().callTimeout(0, TimeUnit.SECONDS).readTimeout(quietMs, TimeUnit.MILLISECONDS).build()
        val call = c.newCall(request("GET", url, headers, null))
        try {
            call.await().use { r ->
                if (r.code != 200) return ConnectReply(r.code, withContext(Dispatchers.IO) { r.body.source().readAtMost(64L shl 10) })
                coroutineScope {
                    // read on the side, so an event that takes a while to handle doesn't stop the reading
                    val lines = Channel<String>(Channel.UNLIMITED)
                    val reader = launch(Dispatchers.IO) {
                        try {
                            while (true) lines.send(r.body.source().readUtf8Line() ?: break)
                        } catch (e: IOException) {
                            // ended or went quiet: the caller connects again
                        } finally {
                            lines.close()
                        }
                    }
                    try {
                        onOpen()
                        for (l in lines) onLine(l)
                    } finally {
                        call.cancel() // unblocks the reader
                        reader.cancel()
                    }
                }
                return ConnectReply(200, ByteArray(0))
            }
        } catch (e: IOException) {
            currentCoroutineContext().ensureActive()
            throw down(e)
        }
    }
}

private fun okio.BufferedSource.readAtMost(n: Long): ByteArray {
    val b = Buffer()
    while (b.size <= n) if (read(b, 64 * 1024) < 0) return b.readByteArray()
    throw TooLongException()
}

private class TooLongException : IOException("the reply is too long")

private suspend fun Call.await(): okhttp3.Response = suspendCancellableCoroutine { cont ->
    cont.invokeOnCancellation { cancel() }
    enqueue(object : Callback {
        override fun onFailure(call: Call, e: IOException) = cont.resumeWithException(e)
        override fun onResponse(call: Call, response: okhttp3.Response) = cont.resume(response) { _, r, _ -> r.close() }
    })
}

/** The way through the Connect server said something itself, instead of the device behind it. */
class RelayException(val status: Int, val code: String, message: String) : ChannelException(message)

/** That device isn't connected right now. */
class DeviceAsleepException(message: String) : UnreachableException(message)

/**
 * Carries channel messages to another device of the account: straight to an address
 * whose certificate the device published in its sealed note, or through the Connect
 * server's relay with a signed header. What is inside is sealed between the two devices.
 */
class DeviceTransport(
    pins: () -> Set<String>,
    /** Prefix of relay addresses ("https://server/r/"). */
    private val relayPrefix: String,
    relayHeaders: (String) -> Map<String, String>,
    base: OkHttpClient = OkHttpClient(),
    /** The rate of what is under way at an address, about each second once it is enough to go by. */
    private val rate: (String, Double) -> Unit = { _, _ -> },
) : Transport {
    /** Requests straight to the device that are under way, and when one of them last moved. */
    @Volatile var moved = 0L
        private set
    private val busy = AtomicInteger()
    private val busyAll = AtomicInteger()
    @Volatile private var movedAny = 0L
    // one that nobody closed must not keep the phone awake for good
    val busyThere: Boolean get() = busy.get() > 0 && System.currentTimeMillis() - moved < BUSY_MS
    val busyAnywhere: Boolean get() = busyAll.get() > 0 && System.currentTimeMillis() - movedAny < BUSY_MS

    /** Gives up what goes straight to the device: nothing gets through there any more. */
    fun cut() = direct.cancelAll()

    private suspend fun counted(url: String, body: OutgoingBody, by: OkHttpTransport): IncomingResponse {
        val near = by === direct
        val at = url.substringBefore("/api/")
        val flow = Flow { rate(at, it) }
        fun saw(n: Long, since: TimeMark) {
            movedAny = System.currentTimeMillis()
            if (near) moved = movedAny
            synchronized(flow) { flow.add(n, since.elapsedNow()) }
        }
        val over = AtomicBoolean()
        fun end() {
            if (!over.compareAndSet(false, true)) return
            busyAll.decrementAndGet()
            if (near) busy.decrementAndGet()
        }
        busyAll.incrementAndGet()
        movedAny = System.currentTimeMillis()
        if (near) {
            moved = movedAny
            busy.incrementAndGet()
        }
        try {
            val r = by.post(url, OutgoingBody(body.length) { sink ->
                val counting = object : ForwardingSink(sink) {
                    override fun write(source: Buffer, byteCount: Long) {
                        val began = TimeSource.Monotonic.markNow()
                        super.write(source, byteCount)
                        saw(byteCount, began)
                    }
                }.buffer()
                body.write(counting)
                counting.emit()
            })
            val source = object : ForwardingSource(r.body) {
                override fun read(sink: Buffer, byteCount: Long): Long {
                    val began = TimeSource.Monotonic.markNow()
                    return super.read(sink, byteCount).also { if (it > 0) saw(it, began) }
                }
            }
            return IncomingResponse(r.code, source.buffer()) { end(); r.close() }
        } catch (e: Throwable) {
            end()
            throw e
        }
    }

    private val direct = OkHttpTransport(directClient(pins, base))
    private val relay = OkHttpTransport(
        // one request per connection at a time: full speed, no shared window
        base.newBuilder().protocols(listOf(Protocol.HTTP_1_1)).followRedirects(false).followSslRedirects(false)
            .connectTimeout(10, TimeUnit.SECONDS).readTimeout(2, TimeUnit.MINUTES).writeTimeout(2, TimeUnit.MINUTES).build(),
        relayHeaders,
    )

    override suspend fun post(url: String, body: OutgoingBody): IncomingResponse {
        if (!url.startsWith(relayPrefix)) return counted(url, body, direct)
        val r = counted(url, body, relay)
        if (r.code == 200) return r
        val bytes = r.use { withContext(Dispatchers.IO) { it.body.readAtMost(64L shl 10) } }
        // the device's own answers have no "code"; the server's always do
        val e = runCatching { json.decodeFromString(RelayError.serializer(), bytes.decodeToString()) }.getOrNull()
        if (e == null || e.code.isEmpty()) return IncomingResponse(r.code, Buffer().write(bytes)) {}
        throw when (e.code) {
            "offline" -> DeviceAsleepException("That device is asleep or off.")
            "busy", "slow_down" -> UnreachableException(e.error)
            "unreachable" -> java.net.SocketException(e.error) // it broke on the way: worth trying again
            "plan_ended" -> RelayException(r.code, e.code, "Your plan has ended. Devices still reach each other on the same network.")
            else -> RelayException(r.code, e.code, e.error)
        }
    }

    companion object {
        private const val KNOCK_MS = 1500L
        private const val BUSY_MS = 180_000L // longer than any answer takes to begin

        /** Accepts exactly the certificates in [pins], whoever signed them and whatever name they carry. */
        private fun pinnedOnly(pins: () -> Set<String>) = object : X509TrustManager {
            override fun checkClientTrusted(chain: Array<X509Certificate>, authType: String) = throw CertificateException()
            override fun getAcceptedIssuers(): Array<X509Certificate> = emptyArray()
            override fun checkServerTrusted(chain: Array<X509Certificate>, authType: String) {
                if (chain.isEmpty() || BurrowTls.fingerprint(chain[0]) !in pins()) throw CertificateException("not the device we're looking for")
            }
        }

        private fun directClient(pins: () -> Set<String>, base: OkHttpClient): OkHttpClient {
            val tm = pinnedOnly(pins)
            val ctx = SSLContext.getInstance("TLS").apply { init(null, arrayOf(tm), SecureRandom()) }
            return base.newBuilder().sslSocketFactory(ctx.socketFactory, tm).hostnameVerifier { _, _ -> true } // the pin names the device, not the host
                .proxy(java.net.Proxy.NO_PROXY).followRedirects(false).followSslRedirects(false)
                .connectTimeout(3, TimeUnit.SECONDS).readTimeout(2, TimeUnit.MINUTES).writeTimeout(2, TimeUnit.MINUTES).build()
        }

        /**
         * The best of the addresses that show the device's own certificate, or null. Nothing
         * is sent, so trying a home address on someone else's network gives nothing away.
         */
        suspend fun knock(addresses: List<String>, pins: Set<String>): Answer? {
            if (addresses.isEmpty() || pins.isEmpty()) return null
            val ctx = SSLContext.getInstance("TLS").apply { init(null, arrayOf(pinnedOnly { pins }), SecureRandom()) }
            return Ways.best(addresses, (KNOCK_MS + 500).milliseconds) { a -> withContext(Dispatchers.IO) { answers(a, ctx) } }
        }

        private suspend fun answers(address: String, ctx: SSLContext): Way? {
            val u = runCatching { URI(address) }.getOrNull() ?: return null
            if (u.scheme != "https" || u.host == null) return null
            val raw = Socket()
            return suspendCancellableCoroutine { cont ->
                cont.invokeOnCancellation { runCatching { raw.close() } }
                val ok = try {
                    raw.connect(InetSocketAddress(u.host.trim('[', ']'), if (u.port > 0) u.port else 443), KNOCK_MS.toInt())
                    raw.soTimeout = KNOCK_MS.toInt()
                    (ctx.socketFactory.createSocket(raw, u.host, raw.port, true) as SSLSocket).use { it.startHandshake(); wayOf(it) }
                } catch (e: IOException) {
                    null
                } catch (e: RuntimeException) {
                    null
                } finally {
                    runCatching { raw.close() }
                }
                if (cont.isActive) cont.resume(ok)
            }
        }

        private fun wayOf(s: Socket): Way = Ways.of(s.inetAddress.hostAddress.orEmpty(), s.localAddress.hostAddress.orEmpty(),
            runCatching { NetworkInterface.getByInetAddress(s.localAddress)?.let { it.isPointToPoint && !it.isLoopback } }.getOrNull() ?: false)
    }
}

@kotlinx.serialization.Serializable
private class RelayError(val error: String = "", val code: String = "")
