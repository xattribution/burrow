package io.github.xattribution.burrow

import android.database.Cursor
import android.os.ParcelFileDescriptor
import android.provider.DocumentsContract
import android.provider.DocumentsContract.Document
import android.provider.DocumentsContract.Root
import androidx.test.core.app.ApplicationProvider
import androidx.work.testing.TestListenableWorkerBuilder
import io.github.xattribution.burrow.core.AccountPhase
import io.github.xattribution.burrow.core.SyncMode
import io.github.xattribution.burrow.data.BurrowDocuments
import io.github.xattribution.burrow.data.Place
import io.github.xattribution.burrow.data.RemoteFileProvider
import io.github.xattribution.burrow.testing.ConnectWorld
import io.github.xattribution.burrow.work.SyncWorker
import io.github.xattribution.burrow.work.TransferWorker
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withTimeout
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Robolectric
import org.robolectric.RobolectricTestRunner
import org.robolectric.Shadows.shadowOf
import java.io.File
import java.io.FileNotFoundException
import java.util.concurrent.Callable
import java.util.concurrent.Executors
import java.util.concurrent.TimeUnit

/** Burrow in Android's Files app and in "open file" pickers, against a real computer behind a real Connect server. */
@RunWith(RobolectricTestRunner::class)
class DocumentsTest {
    private val app get() = ApplicationProvider.getApplicationContext<TestApp>()
    private val pool = Executors.newCachedThreadPool()

    /** Questions come in on other threads, as they do from other apps. */
    private fun <T> ask(block: () -> T): T {
        val f = pool.submit(Callable { block() })
        val end = System.currentTimeMillis() + 60_000
        while (!f.isDone && System.currentTimeMillis() < end) {
            shadowOf(android.os.Looper.getMainLooper()).idle()
            Thread.sleep(5)
        }
        return try {
            f.get(1, TimeUnit.SECONDS)
        } catch (e: java.util.concurrent.ExecutionException) {
            throw e.cause!!
        }
    }

    private class Row(c: Cursor) {
        val id: String = c.getString(c.getColumnIndexOrThrow(Document.COLUMN_DOCUMENT_ID))
        val name: String = c.getString(c.getColumnIndexOrThrow(Document.COLUMN_DISPLAY_NAME))
        val mime: String = c.getString(c.getColumnIndexOrThrow(Document.COLUMN_MIME_TYPE))
        val flags = c.getInt(c.getColumnIndexOrThrow(Document.COLUMN_FLAGS))
        val summary: String? = c.getString(c.getColumnIndexOrThrow(Document.COLUMN_SUMMARY))
        fun can(f: Int) = flags and f != 0
    }

    private fun rows(c: Cursor) = c.use { generateSequence { if (it.moveToNext()) Row(it) else null }.toList() }

    /** Asks until it has loaded, as the Files app does when it is told of a change. */
    private fun BurrowDocuments.list(id: String): List<Row> {
        val end = System.currentTimeMillis() + 30_000
        while (true) {
            val c = ask { queryChildDocuments(id, null, null as String?) }
            if (!c.extras.getBoolean(DocumentsContract.EXTRA_LOADING)) {
                assertEquals(null, c.extras.getString(DocumentsContract.EXTRA_ERROR))
                return rows(c)
            }
            check(System.currentTimeMillis() < end) { "still loading $id" }
            Thread.sleep(50)
        }
    }

    private fun drain() = runBlocking { TestListenableWorkerBuilder<TransferWorker>(app).build().doWork() }

    @Test
    fun aDeviceInTheSystemPicker() = ConnectWorld().use { world ->
        TestApp.connect = world.url
        try {
            val docs = Robolectric.buildContentProvider(BurrowDocuments::class.java).create(android.content.pm.ProviderInfo().apply {
                // as the manifest declares it
                authority = app.packageName + ".documents"
                exported = true
                grantUriPermissions = true
                readPermission = android.Manifest.permission.MANAGE_DOCUMENTS
                writePermission = android.Manifest.permission.MANAGE_DOCUMENTS
            }).get()
            assertEquals("signed out: nothing is listed", 0, ask { docs.queryRoots(null) }.count)

            val pc = world.node("Study PC")
            pc.file("Photos/2026/beach.txt", "sand and sea")
            pc.file("Photos/notes.txt", "first version")
            pc.first("ann@example.test", "Photos")
            val account = app.graph.account
            account.setActive(true)
            runBlocking {
                account.join(pc.invite())
                withTimeout(30_000) { account.state.first { s -> s.phase == AccountPhase.READY && s.devices.any { it.hasFiles && it.online } } }
                app.graph.places.ready()
            }

            val roots = ask { docs.queryRoots(null) }
            assertEquals(1, roots.count)
            roots.moveToFirst()
            assertEquals("Burrow", roots.getString(roots.getColumnIndexOrThrow(Root.COLUMN_TITLE)))
            val top = roots.getString(roots.getColumnIndexOrThrow(Root.COLUMN_DOCUMENT_ID))
            val device = docs.list(top).single()
            assertEquals("Study PC", device.name)
            assertEquals(Document.MIME_TYPE_DIR, device.mime)

            val photos = docs.list(device.id).single()
            assertFalse("a shared folder can't be deleted from afar", photos.can(Document.FLAG_SUPPORTS_DELETE))
            val inside = docs.list(photos.id)
            assertEquals(listOf("2026", "notes.txt"), inside.map { it.name })
            val notes = inside.last()
            assertTrue(notes.can(Document.FLAG_SUPPORTS_WRITE) && notes.can(Document.FLAG_SUPPORTS_RENAME))
            assertEquals("text/plain", notes.mime)
            assertTrue("once read, it is known that files can be put there", docs.list(device.id).single().can(Document.FLAG_DIR_SUPPORTS_CREATE))
            assertTrue(docs.isChildDocument(photos.id, notes.id) && !docs.isChildDocument(notes.id, photos.id))
            assertEquals("beach.txt", rows(ask { docs.querySearchDocuments("burrow", "beach", null) }).single().name)

            // the reader another app gets: any offset, in any order (Robolectric has no proxy descriptors)
            val place = device.id.removeSuffix(":")
            val r = RemoteFileProvider.Reader(app.graph.places.fs(place), RemoteFileProvider.Remote(place, "Photos/notes.txt", 13))
            val buf = ByteArray(7)
            assertEquals(7, ask { r.onRead(6, 7, buf) })
            assertEquals("version", String(buf))
            assertEquals(5, ask { r.onRead(0, 5, buf) })
            assertEquals("first", String(buf, 0, 5))
            r.onRelease()

            // another app saves a new file and changes an old one
            val made = ask { docs.createDocument(photos.id, "text/plain", "letter") }
            assertTrue(made, made.endsWith("Photos/letter.txt"))
            for ((id, text) in listOf(made to "Dear Ann", notes.id to "second version")) {
                val fd = ask { docs.openDocument(id, "wt", null) }
                ParcelFileDescriptor.AutoCloseOutputStream(fd).use { it.write(text.toByteArray()) }
                val q = app.graph.db.transferQueries
                val end = System.currentTimeMillis() + 10_000
                while (q.next().executeAsOneOrNull() == null && System.currentTimeMillis() < end) { shadowOf(app.graph.documents.closes.looper).idle(); Thread.sleep(20) }
                drain()
            }
            assertEquals("Dear Ann", File(pc.files, "Photos/letter.txt").readText())
            assertEquals("second version", File(pc.files, "Photos/notes.txt").readText())
            assertEquals("nothing is left waiting on the phone", 0, File(app.cacheDir, "outbox").list().orEmpty().size)

            val folder = ask { docs.createDocument(photos.id, Document.MIME_TYPE_DIR, "New") }
            assertTrue(File(pc.files, "Photos/New").isDirectory)
            val moved = ask { docs.moveDocument(made, photos.id, folder) }
            assertEquals("Dear Ann", File(pc.files, "Photos/New/letter.txt").readText())
            val renamed = ask { docs.renameDocument(moved, "to Ann.txt") }
            assertTrue(File(pc.files, "Photos/New/to Ann.txt").exists())
            ask { docs.deleteDocument(renamed) }
            assertFalse(File(pc.files, "Photos/New/to Ann.txt").exists())
            assertEquals(listOf("2026", "New", "notes.txt"), docs.list(photos.id).map { it.name })

            for (bad in listOf("$place:Photos/../../etc/passwd", "$place:/etc", "nobody:Photos/notes.txt", "home:DOCS")) {
                try {
                    ask { docs.openDocument(bad, "r", null) }
                    fail(bad)
                } catch (e: FileNotFoundException) {
                    // refused
                }
            }

            // a folder of the phone kept the same as one on that device
            val local = File(app.filesDir, "Camera").apply { mkdirs() }
            File(local, "one.txt").writeText("one")
            app.allFiles = true
            app.graph.db.pairQueries.insertAt("Camera", android.net.Uri.fromFile(local).toString(), "Camera", "Photos/New", SyncMode.BACKUP.id, 0, 0, 1, place)
            runBlocking { TestListenableWorkerBuilder<SyncWorker>(app).build().doWork() }
            assertEquals(app.graph.db.pairQueries.all().executeAsList().single().last_error, "one", File(pc.files, "Photos/New/one.txt").readText())

            // asleep: what was seen stays, with a line that says why it may be old
            pc.stop()
            runBlocking { withTimeout(30_000) { account.state.first { s -> s.devices.any { it.asleep } } }; app.graph.places.ready() }
            assertTrue(docs.list(top).single().summary!!.startsWith("Asleep"))
            app.graph.documents.changed(io.github.xattribution.burrow.data.DocId(place, "Photos"))
            val end = System.currentTimeMillis() + 30_000
            var c = ask { docs.queryChildDocuments(photos.id, null, null as String?) }
            assertEquals("rows at once, while it is asked again", 3, c.count)
            while (c.extras.getBoolean(DocumentsContract.EXTRA_LOADING) && System.currentTimeMillis() < end) {
                Thread.sleep(50)
                c = ask { docs.queryChildDocuments(photos.id, null, null as String?) }
            }
            assertEquals("Study PC is asleep or off.", c.extras.getString(DocumentsContract.EXTRA_ERROR))
            assertEquals(3, c.count)
            // the pair waits and says why; nothing on the phone is touched
            runBlocking { TestListenableWorkerBuilder<SyncWorker>(app).build().doWork() }
            assertEquals("Study PC is asleep or off.", app.graph.db.pairQueries.all().executeAsList().single().last_error)
            assertEquals("one", File(local, "one.txt").readText())

            runBlocking { io.github.xattribution.burrow.ui.account.signOut(app.graph); app.graph.places.ready() }
            assertEquals(0, ask { docs.queryRoots(null) }.count)
            assertTrue(app.graph.db.pairQueries.all().executeAsList().isEmpty())
            assertTrue(app.graph.places.get(Place.All.id) == null)
        } finally {
            TestApp.connect = ""
            app.allFiles = false
            pool.shutdownNow()
        }
    }
}
