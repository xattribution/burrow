package io.github.xattribution.burrow.core

import kotlinx.coroutines.awaitCancellation
import kotlinx.coroutines.delay
import kotlinx.coroutines.runBlocking
import okio.Buffer
import okio.IOException
import okio.Source
import okio.Timeout
import okio.buffer
import kotlin.test.Test
import kotlin.test.assertContentEquals
import kotlin.test.assertEquals
import kotlin.test.assertFailsWith
import kotlin.test.assertFalse
import kotlin.test.assertNull
import kotlin.test.assertTrue
import kotlin.time.Duration.Companion.milliseconds
import kotlin.time.Duration.Companion.seconds
import kotlin.time.measureTimedValue

class WaysTest {
    @Test
    fun whatAConnectionRunsOver() {
        for ((remote, local, tunnel, want) in listOf(
            listOf("192.168.1.10", "192.168.1.5", false, Way.HOME), listOf("fd12:3456:0:0:0:0:0:10", "fd12:3456:0:0:0:0:0:5", false, Way.HOME),
            listOf("100.64.0.2", "100.101.1.2", true, Way.TAILSCALE),
            listOf("192.168.1.10", "100.101.1.2", true, Way.TAILSCALE), // a subnet router: it looks like home and isn't
            listOf("fd7a:115c:a1e0:0:0:0:0:9", "fd7a:115c:a1e0:0:0:0:0:5", true, Way.TAILSCALE),
            listOf("192.168.1.10", "10.8.0.2", true, Way.VPN), listOf("203.0.113.7", "192.168.1.5", false, Way.DIRECT), listOf("172.32.0.1", "192.168.1.5", false, Way.DIRECT),
        )) assertEquals(want, Ways.of(remote as String, local as String, tunnel as Boolean), "$local to $remote")
        assertEquals("fd12::1", Ways.hostOf("https://[fd12::1]:47823"))
        assertEquals("nas.home", Ways.hostOf("https://nas.home:47823/"))
    }

    private fun best(vararg after: Triple<String, Long, Way?>, limit: Long = 1500) = runBlocking {
        measureTimedValue { Ways.best(after.map { it.first }, limit.milliseconds) { a -> after.first { it.first == a }.let { if (it.second < 0) awaitCancellation() else delay(it.second); it.third } } }
    }

    @Test
    fun homeWinsAlsoWhenItAnswersALittleLater() {
        val vpn = Triple("https://100.64.0.2:1", 20L, Way.TAILSCALE)
        assertEquals(Way.HOME, best(vpn, Triple("https://192.168.1.10:1", 250L, Way.HOME)).value?.way)
        // but nobody waits for long, or for an address that can't be the home network's
        best(vpn, Triple("https://192.168.1.10:1", -1L, null)).let { assertEquals(Way.TAILSCALE, it.value?.way); assertTrue(it.duration in 400.milliseconds..1.seconds, "${it.duration}") }
        best(vpn, Triple("https://100.64.0.3:1", -1L, null)).let { assertEquals(vpn.first, it.value?.address); assertTrue(it.duration < 350.milliseconds, "${it.duration}") }
        assertNull(best(Triple("https://192.168.1.10:1", 5L, null)).value)
        assertNull(best(Triple("https://192.168.1.10:1", -1L, null), limit = 200).value)
        assertNull(best().value)
    }

    private fun m(ms: Int, mb: Double = 0.0, n: Int = 0) = Measure().also { it.rtt = ms.milliseconds; it.rate = mb * 1e6; it.n = n }

    @Test
    fun aSlowerWayLosesOnlyClearly() {
        assertFalse(Ways.beats(Measure(), Measure(), 1.5, false))
        assertTrue(Ways.beats(m(40), m(200), 1.5, false))
        assertFalse(Ways.beats(m(40), m(200), 1.5, loaded = true))
        assertFalse(Ways.beats(m(40), m(50), 1.5, false))
        assertTrue(Ways.beats(m(80, 8.0, 9), m(30, .5, 9), 1.5, false))
        assertFalse(Ways.beats(m(80, 8.0, 1), m(80, .5, 9), 1.5, true))
    }

    private val file = ByteArray(9 shl 20) { (it * 31).toByte() }

    /** The file from [from] on, which breaks after [breaks] bytes. */
    private fun part(from: Long, breaks: Long = Long.MAX_VALUE) = object : Source {
        val b = Buffer().write(file, from.toInt(), file.size - from.toInt())
        var n = 0L
        override fun read(sink: Buffer, byteCount: Long): Long {
            if (n >= breaks) throw IOException("the line broke")
            return b.read(sink, minOf(byteCount, 8192, breaks - n)).also { if (it > 0) n += it }
        }
        override fun timeout() = Timeout.NONE
        override fun close() {}
    }

    @Test
    fun aFileGoesOnWhereItBroke() {
        val asked = mutableListOf<Long>()
        val s = SteadySource(part(0, 3_000_000), file.size.toLong(), moved = { false }) { asked += it; part(it, 4_000_000) }
        assertContentEquals(file, s.buffer().readByteArray())
        assertEquals(listOf(3_000_000L, 7_000_000L), asked)
    }

    @Test
    fun aFileMovesToABetterWay() {
        var better = false
        val asked = mutableListOf<Long>()
        val s = SteadySource(part(0), file.size.toLong(), moved = { better }) { asked += it; better = false; part(it) }.buffer()
        val head = s.readByteArray(1_000_000)
        better = true
        assertContentEquals(file, head + s.readByteArray())
        assertEquals(1, asked.size)
        assertTrue(asked[0] in 1_000_000L..1_100_000L)
        // near the end it isn't worth it
        better = true
        assertContentEquals(file.copyOfRange(6 shl 20, file.size), SteadySource(part(6L shl 20), file.size.toLong(), 6L shl 20, { better }) { throw AssertionError("opened again") }.buffer().readByteArray())
    }

    @Test
    fun aChangedFileIsNotMixed() {
        assertFailsWith<FileChangedException> { SteadySource(part(0, 100), file.size.toLong(), moved = { false }) { throw FileChangedException() }.buffer().readByteArray() }
        var tries = 0
        assertFailsWith<UnreachableException> { SteadySource(part(0, 100), file.size.toLong(), moved = { false }) { tries++; throw UnreachableException("off") }.buffer().readByteArray() }
        assertTrue(tries in 3..5, "$tries")
    }
}
