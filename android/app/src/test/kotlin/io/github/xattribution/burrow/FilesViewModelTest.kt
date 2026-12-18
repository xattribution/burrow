package io.github.xattribution.burrow

import io.github.xattribution.burrow.core.Entry
import io.github.xattribution.burrow.core.Listing
import io.github.xattribution.burrow.data.Opened
import io.github.xattribution.burrow.data.PlaceFs
import io.github.xattribution.burrow.ui.files.FilesViewModel
import io.github.xattribution.burrow.work.TransferWorker
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.test.UnconfinedTestDispatcher
import kotlinx.coroutines.test.resetMain
import kotlinx.coroutines.test.runTest
import kotlinx.coroutines.test.setMain
import okio.Source
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test
import java.io.IOException

/** Opening folders never blanks the pane, and a copy that can't work fails at once. */
@OptIn(ExperimentalCoroutinesApi::class)
class FilesViewModelTest {
    /** A place whose answers the test hands out one by one, to stand in for a slow connection. */
    private class SlowFs : PlaceFs {
        override val id = "test"
        override val isBurrow = false
        val asked = mutableListOf<String>()
        private val waiting = mutableMapOf<String, CompletableDeferred<Listing>>()

        override suspend fun ls(path: String): Listing {
            asked += path
            return CompletableDeferred<Listing>().also { waiting[path] = it }.await()
        }

        fun answer(path: String, vararg names: String) {
            waiting.remove(path)!!.complete(Listing(path, names.map { Entry(path = if (path.isEmpty()) it else "$path/$it", name = it, dir = !it.contains('.')) }, canWrite = true))
        }

        fun fail(path: String, why: String) {
            waiting.remove(path)!!.completeExceptionally(IOException(why))
        }

        override suspend fun stat(path: String) = throw UnsupportedOperationException()
        override suspend fun open(path: String, from: Long): Opened = throw UnsupportedOperationException()
        override suspend fun put(dir: String, name: String, size: Long, mtimeMs: Long, open: () -> Source, progress: (Long) -> Unit) = throw UnsupportedOperationException()
        override suspend fun mkdir(path: String) = Unit
        override suspend fun move(from: String, to: String) = to
        override suspend fun delete(path: String) = Unit
    }

    @Before
    fun main() = Dispatchers.setMain(UnconfinedTestDispatcher())

    @After
    fun reset() = Dispatchers.resetMain()

    private fun names(vm: FilesViewModel) = vm.shown.value.listing?.entries?.map { it.name }

    @Test
    fun theFolderOnScreenStaysUntilTheNextOneLoads() = runTest {
        val fs = SlowFs()
        val vm = FilesViewModel(fs)
        assertNull("nothing to show before the first answer", vm.shown.value.listing)
        fs.answer("", "DOCS", "PHOTOS")
        assertEquals(listOf("DOCS", "PHOTOS"), names(vm))
        assertNull(vm.loading.value)

        // tapped, still loading: the top level is still what's on screen
        vm.open("DOCS")
        assertEquals("", vm.shown.value.path)
        assertEquals(listOf("DOCS", "PHOTOS"), names(vm))
        assertEquals("DOCS", vm.loading.value)
        fs.answer("DOCS", "Manuals", "notes.txt")
        assertEquals("DOCS", vm.shown.value.path)
        assertEquals("DOCS", vm.path.value)
        assertEquals(listOf("Manuals", "notes.txt"), names(vm))
        assertTrue("into a folder", vm.forward)

        // back up: on screen at once from memory, and checked again behind it
        vm.keepScroll("", 7, 12)
        vm.up()
        assertEquals("", vm.shown.value.path)
        assertEquals(listOf("DOCS", "PHOTOS"), names(vm))
        assertFalse(vm.forward)
        assertEquals(7 to 12, vm.scrollOf(""))
        fs.answer("", "DOCS", "PHOTOS", "NEW")
        assertEquals(listOf("DOCS", "PHOTOS", "NEW"), names(vm))

        // a folder opened afresh starts at its top
        vm.keepScroll("DOCS", 3, 0)
        vm.open("DOCS")
        assertEquals(0 to 0, vm.scrollOf("DOCS"))
        fs.answer("DOCS", "Manuals", "notes.txt")
    }

    @Test
    fun aFolderThatWontOpenLeavesTheListAlone() = runTest {
        val fs = SlowFs()
        val vm = FilesViewModel(fs)
        fs.answer("", "DOCS")
        vm.open("DOCS")
        fs.fail("DOCS", "The NAS says this account can't do that.")
        assertEquals("", vm.shown.value.path)
        assertEquals(listOf("DOCS"), names(vm))
        assertEquals("Can't open DOCS: The NAS says this account can't do that.", vm.message.value)
        assertNull(vm.loading.value)

        // Back while a folder is still opening just stops waiting for it
        vm.open("DOCS")
        assertTrue(vm.up())
        assertEquals("", vm.shown.value.path)
        assertNull(vm.loading.value)
    }

    @Test
    fun aCopyThatLandsHereReloadsThePane() = runTest {
        val fs = SlowFs()
        val vm = FilesViewModel(fs)
        fs.answer("", "DOCS")
        vm.open("DOCS")
        fs.answer("DOCS", "a.txt")
        vm.changed("PHOTOS") // somewhere else: nothing to do
        assertEquals(listOf("", "DOCS"), fs.asked)
        vm.changed("DOCS")
        assertEquals(listOf("a.txt"), names(vm)) // still on screen while it reloads
        fs.answer("DOCS", "a.txt", "b.txt")
        assertEquals(listOf("a.txt", "b.txt"), names(vm))
    }

    @Test
    fun onlyALostConnectionIsRetried() {
        assertTrue(TransferWorker.retryable(java.net.SocketTimeoutException("timeout")))
        assertTrue(TransferWorker.retryable(IOException("wrapped", java.net.ConnectException("refused"))))
        assertTrue(TransferWorker.retryable(io.github.xattribution.burrow.core.UnreachableException("no route")))
        // answers of "no" fail the same way every time: retrying them held up the whole queue
        assertFalse(TransferWorker.retryable(IOException("The NAS says this account can't do that.")))
        assertFalse(TransferWorker.retryable(IOException("The app that holds this folder didn't make the file.")))
        assertFalse(TransferWorker.retryable(SecurityException("no")))
    }
}
