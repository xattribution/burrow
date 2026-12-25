package io.github.xattribution.burrow

import android.os.Environment
import androidx.test.core.app.ApplicationProvider
import androidx.work.testing.TestListenableWorkerBuilder
import io.github.xattribution.burrow.core.Entry
import io.github.xattribution.burrow.core.PairingLink
import io.github.xattribution.burrow.data.Place
import io.github.xattribution.burrow.work.TransferWorker
import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import java.io.File
import java.io.RandomAccessFile
import kotlin.concurrent.thread

/** A folder on its way to a Burrow that goes away in the middle of it. */
@RunWith(RobolectricTestRunner::class)
class CopyAgainTest {
    private val app = ApplicationProvider.getApplicationContext<TestApp>()
    private val g get() = app.graph
    private val trip = File(Environment.getExternalStorageDirectory(), "Trip")

    private fun work() = runBlocking { TestListenableWorkerBuilder<TransferWorker>(app).build().doWork() }
    private fun row() = g.db.transferQueries.recent(1).executeAsOne()

    @Test
    fun whatArrivedIsntSentTwice() {
        app.allFiles = true
        TestServer().use { server ->
            runBlocking { g.connection.pair(PairingLink.parse(server.pairingLink()), "Test phone") }
            for (move in listOf(false, true)) {
                val there = File(server.lib, "DOCS/Trip")
                trip.mkdirs()
                for (n in listOf("a.txt", "b.txt", "gone.txt")) File(trip, n).writeText("my $n")
                RandomAccessFile(File(trip, "z.bin"), "rw").use { it.setLength(200L shl 20) }
                // someone else's file, which only happens to be as long
                File(there, "b.txt").apply { parentFile!!.mkdirs(); writeText("a b.text") }
                Thread.sleep(300)

                g.transfers.copy(Place.PHONE, Entry("Trip", "Trip", dir = true), Place.HOME, "DOCS", move)
                val cut = thread {
                    val end = System.currentTimeMillis() + 30_000
                    while (!File(there, "gone.txt").exists() && System.currentTimeMillis() < end) Thread.sleep(2)
                    server.stop(cut = true)
                }
                work()
                cut.join()
                assertEquals(row().result, "queued", row().state)
                assertTrue(File(there, "a.txt").exists() && !File(there, "z.bin").exists())
                File(there, "gone.txt").delete() // and one that isn't there any more is sent again

                server.start()
                g.db.transferQueries.due(0, row().id)
                work()
                assertEquals(row().result, "done", row().state)
                assertEquals(setOf("a.txt", "b.txt", "b (2).txt", "gone.txt", "z.bin"), there.list()!!.filter { !it.startsWith(".burrow-") }.toSet())
                assertEquals(listOf("a b.text", "my b.txt"), listOf("b.txt", "b (2).txt").map { File(there, it).readText() })
                assertEquals("my gone.txt", File(there, "gone.txt").readText())
                assertEquals(!move, trip.exists())
                there.deleteRecursively()
            }
            // nothing is kept about copies that are over
            work()
            assertFalse(File(app.filesDir, "copies").list().orEmpty().any())
        }
    }
}
