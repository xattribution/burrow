@file:OptIn(ExperimentalTime::class)

package io.github.xattribution.burrow.core

import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import okio.Buffer
import okio.IOException
import okio.Source
import okio.Timeout
import kotlin.concurrent.Volatile
import kotlin.time.Duration
import kotlin.time.Duration.Companion.milliseconds
import kotlin.time.Duration.Companion.minutes
import kotlin.time.Duration.Companion.seconds
import kotlin.time.ExperimentalTime
import kotlin.time.TimeMark
import kotlin.time.TimeSource

// Which way to a device is the best one, and when to look again, as ways.go has it for
// computers: the home network, then Tailscale or another VPN, then a direct connection,
// then through the Connect server.

enum class Way { HOME, TAILSCALE, VPN, DIRECT, RELAY }

/** One of a device's addresses that answered with its certificate, and what the connection runs over. */
data class Answer(val address: String, val way: Way)

object Ways {
    /** How much later the home network may answer and still be taken. */
    val HEAD_START = 400.milliseconds

    /** While not at home and in use, how often to look for something better. */
    val LOOK_EVERY = 1.minutes

    /** The first look after a VPN was taken: it may be a slow one. */
    val FIRST_LOOK = 5.seconds
    val STALL = 3.seconds
    val RETRY_OTHER = 10.minutes

    /** Bytes a second no other way is tried for. */
    const val ENOUGH = 12.0 * (1 shl 20)
    private const val SPAN = 4.0 * (1 shl 20)

    private fun v4(ip: String): List<Int>? = ip.removePrefix("::ffff:").split('.').map { it.toIntOrNull() ?: return null }.takeIf { it.size == 4 && it.all { n -> n in 0..255 } }

    fun inTailnet(ip: String): Boolean = v4(ip)?.let { it[0] == 100 && it[1] in 64..127 } ?: ip.lowercase().startsWith("fd7a:115c:a1e0:")

    private fun atHome(ip: String): Boolean = v4(ip)?.let { it[0] == 10 || it[0] == 192 && it[1] == 168 || it[0] == 172 && it[1] in 16..31 || it[0] == 169 && it[1] == 254 || it[0] == 127 }
        ?: ip.lowercase().substringBefore('%').let { it == "::1" || it == "0:0:0:0:0:0:0:1" || it.startsWith("fc") || it.startsWith("fd") || it.startsWith("fe80") }

    /**
     * What a connection from [local] to [remote] runs over. The own end counts too: through
     * a VPN one also reaches private addresses that look like those of the home network.
     */
    fun of(remote: String, local: String, tunnel: Boolean): Way = when {
        inTailnet(remote) || inTailnet(local) && (tunnel || atHome(remote)) -> Way.TAILSCALE // some mobile networks use that range too
        tunnel -> Way.VPN
        atHome(remote) -> Way.HOME
        else -> Way.DIRECT
    }

    /** The host in "https://host:port". */
    fun hostOf(address: String): String = address.substringAfter("://").substringBefore('/').let { if (it.startsWith("[")) it.substring(1).substringBefore(']') else it.substringBefore(':') }

    /**
     * Tries every address at once with [knock] and returns the best that answered. One on
     * the home network wins over another that answered a little sooner.
     */
    suspend fun best(addresses: List<String>, limit: Duration, knock: suspend (String) -> Way?): Answer? = coroutineScope {
        val got = Channel<Any?>(Channel.UNLIMITED)
        val tries = addresses.map { a -> launch { got.trySend(a to knock(a)) } }
        val over = launch { delay(limit); got.trySend(null) }
        var enough: kotlinx.coroutines.Job? = null
        var left = addresses.toSet()
        var best: Answer? = null
        while (left.isNotEmpty()) {
            val (a, way) = got.receive() as? Pair<*, *> ?: break
            left = left - (a as String)
            val b = best
            if (way is Way && (b == null || way < b.way)) best = Answer(a.trimEnd('/'), way)
            if (best != null && (best.way == Way.HOME || left.all { inTailnet(hostOf(it)) })) break
            if (best != null && enough == null) enough = launch { delay(HEAD_START); got.trySend(null) }
        }
        (tries + over + listOfNotNull(enough)).forEach { it.cancel() }
        best
    }

    /**
     * [a] is quicker than [b] by more than [times], not just by chance. While a transfer runs
     * the answers wait behind it, so then ([loaded]) only the amounts say something.
     */
    fun beats(a: Measure, b: Measure, times: Double, loaded: Boolean): Boolean {
        val rates = a.known && b.known && a.rate > 0 && b.rate > 0
        val delays = !loaded && a.rtt != null && b.rtt != null
        if (!rates && !delays) return false
        fun cost(m: Measure) = (if (delays) 2 * m.rtt!!.inWholeMicroseconds / 1e6 else 0.0) + (if (rates) SPAN / m.rate else 0.0)
        return cost(a) * times + 0.02 < cost(b)
    }
}

/** What is known of the ways of one kind, from what went over them anyway and a few small requests. */
class Measure {
    @Volatile var rtt: Duration? = null
    @Volatile var rate = 0.0 // bytes a second, of transfers that had enough to send
    @Volatile var n = 0
    private var at: TimeMark? = null // the last time the rate was seen
    private var then: Duration? = null // the delay around that time
    val known: Boolean get() = n >= 4

    fun saw(bytesPerSecond: Double, clock: TimeSource = TimeSource.Monotonic) {
        rate = if (rate == 0.0) bytesPerSecond else (rate + bytesPerSecond) / 2
        n++
        at = clock.markNow()
    }

    /** It takes [took] now. Much less than before is a VPN that found a straight way: it isn't the same one any more. */
    fun pinged(took: Duration) {
        rtt = took
        if (n == 0) return
        val t = then
        if (t == null) then = took else if (took < t / 2) forget()
    }

    /** What was seen a while ago may have changed since. */
    fun fresh() {
        if (at?.let { it.elapsedNow() > Ways.RETRY_OTHER } == true) forget()
    }

    private fun forget() {
        rate = 0.0
        n = 0
        then = null
    }
}

/**
 * Counts what one request and its answer carry, for [Measure] and to notice that nothing
 * moves any more. [seen] gets the rate about each second once there is enough to go by. When
 * whoever reads or writes was the slow one, like a video that is paused, that says nothing.
 */
class Flow(private val clock: TimeSource = TimeSource.Monotonic, private val seen: (Double) -> Unit) {
    private var all = 0L
    private var part = 0L
    private var busy = Duration.ZERO
    private var windows = 0
    private var since: TimeMark = clock.markNow()

    /** [bytes] moved, and the way took [spent] for that. */
    fun add(bytes: Long, spent: Duration) {
        all += bytes
        part += bytes
        busy += spent
        if (all < 256 * 1024) return
        val took = since.elapsedNow()
        if (took < 1.seconds) return
        if (++windows > 2 && busy * 2 >= took) seen(part / (took.inWholeMilliseconds / 1000.0)) // the first seconds only fill buffers
        part = 0
        busy = Duration.ZERO
        since = clock.markNow()
    }
}

/**
 * A file from another device. When the way it comes by breaks, or requests take another one
 * by now ([moved]), the rest is opened again from where it is. [again] throws when the file
 * isn't the same any more.
 */
class SteadySource(first: Source, private val size: Long, from: Long = 0, private val moved: () -> Boolean, private val again: (Long) -> Source) : Source {
    private var src: Source? = first
    private var off = from
    private var tries = 0

    override fun read(sink: Buffer, byteCount: Long): Long {
        while (true) {
            try {
                val s = src
                if (s == null || size - off > (4 shl 20) && moved()) {
                    val next = again(off)
                    runCatching { s?.close() }
                    src = next
                }
                val n = src!!.read(sink, byteCount)
                if (n > 0) {
                    off += n
                    tries = 0
                    return n
                }
                if (off >= size) return n
                throw IOException("the file ended too early")
            } catch (e: FileChangedException) {
                throw e
            } catch (e: Exception) {
                if (e !is IOException && e !is UnreachableException || off >= size || ++tries > 4) throw e
                runCatching { src?.close() }
                src = null
            }
        }
    }

    override fun timeout(): Timeout = src?.timeout() ?: Timeout.NONE
    override fun close() { src?.close() }
}

class FileChangedException : IOException("The file changed while it was being read.")
