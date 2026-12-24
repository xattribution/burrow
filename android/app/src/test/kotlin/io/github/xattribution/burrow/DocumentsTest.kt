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
import io.github.xattribution.burrow.work.DocAt
import io.github.xattribution.burrow.work.Dropped
import io.github.xattribution.burrow.work.SyncWorker
import io.github.xattribution.burrow.work.TransferWorker
import io.github.xattribution.burrow.work.base
import io.github.xattribution.burrow.work.saveToPhone
import io.github.xattribution.burrow.work.stamp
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

    private fun provider(): BurrowDocuments = Robolectric.buildContentProvider(BurrowDocuments::class.java).create(android.content.pm.ProviderInfo().apply {
        // as the manifest declares it
        authority = app.packageName + ".documents"
        exported = true
        grantUriPermissions = true
        readPermission = android.Manifest.permission.MANAGE_DOCUMENTS
        writePermission = android.Manifest.permission.MANAGE_DOCUMENTS
    }).get()

    private val q get() = app.graph.db.transferQueries

    /** Lets the provider hear that the other app closed its file. */
    private fun closed() {
        val end = System.currentTimeMillis() + 10_000
        while (q.edits().executeAsList().any { it.state == "writing" } && System.currentTimeMillis() < end) { shadowOf(app.graph.documents.closes.looper).idle(); Thread.sleep(20) }
    }

    private fun BurrowDocuments.write(id: String, mode: String, text: String, meanwhile: () -> Unit = {}) {
        val fd = ask { openDocument(id, mode, null) }
        meanwhile()
        ParcelFileDescriptor.AutoCloseOutputStream(fd).use { it.write(text.toByteArray()) }
        closed()
    }

    private fun BurrowDocuments.read(id: String, mode: String = "r") =
        ParcelFileDescriptor.AutoCloseInputStream(ask { openDocument(id, mode, null) }).use { String(it.readBytes()) }.also { closed() }

    /** This phone and [pc] on one account; returns the pc's place. */
    private fun together(pc: ConnectWorld.Node, vararg folders: String): String {
        pc.first("ann@example.test", *folders)
        app.graph.account.setActive(true)
        runBlocking { app.graph.account.join(pc.invite()) }
        online(true)
        return app.graph.places.list.value.filterIsInstance<Place.Device>().single().id
    }

    private fun online(on: Boolean) = runBlocking {
        withTimeout(40_000) { app.graph.account.state.first { s -> s.phase == AccountPhase.READY && s.devices.any { it.hasFiles && if (on) it.online else it.asleep } } }
        app.graph.places.ready()
    }

    private fun waitUntil(ok: () -> Boolean) {
        val end = System.currentTimeMillis() + 20_000
        while (!ok()) { check(System.currentTimeMillis() < end); Thread.sleep(50) }
    }

    @Test
    fun aNameFromAnotherDeviceNeverReachesTheAppsOwnFiles() = ConnectWorld().use { world ->
        TestApp.connect = world.url
        try {
            val docs = provider()
            val mine = File(app.filesDir, "precious").apply { mkdirs() }
            val keep = File(mine, "keep.txt").apply { writeText("private data of the app") }
            val pc = world.hostile("Study PC", "../precious/keep.txt")
            pc.file("Photos/evil.txt", "from the hostile device")
            pc.file("Photos/precious/keep.txt", "from the hostile device")
            pc.file("Photos/sub/ok.txt", "fine")
            val place = together(pc, "Photos")
            for (mode in listOf("rw", "wt", "r")) runCatching { docs.write("$place:Photos/evil.txt", mode, "x") }
            drain()
            assertEquals("private data of the app", keep.readText())

            // a queue from before the fix may still hold such a path: it is neither sent nor deleted
            val climbing = "file://${app.cacheDir}/outbox/1/../../../files/precious/keep.txt"
            q.queue("put", climbing, "$place\u0000Photos", "stolen.txt", keep.length(), 1, 1, 1)
            q.queue("up", climbing, "$place\u0000Photos", "stolen.txt", keep.length(), 1, 1, 1)
            drain()
            assertFalse(File(pc.files, "Photos/stolen.txt").exists())
            assertEquals("private data of the app", keep.readText())

            // the same through a synced folder
            val local = File(app.filesDir, "Synced").apply { mkdirs() }
            app.allFiles = true
            q.clearDone()
            app.graph.db.pairQueries.insertAt("Sub", android.net.Uri.fromFile(local).toString(), "Sub", "Photos/sub", SyncMode.TWO_WAY.id, 0, 0, 1, place)
            runBlocking { TestListenableWorkerBuilder<SyncWorker>(app).build().doWork() }
            assertEquals("fine", File(local, "ok.txt").readText())
            assertEquals("private data of the app", keep.readText())

            // and through a copy to the phone's own storage, whatever a place calls its files
            val phone = io.github.xattribution.burrow.data.PhoneFs("p", local) { true }
            assertTrue(runCatching { runBlocking { phone.put("", "../precious/new.txt", 1, 0, { okio.Buffer().writeUtf8("x") }) } }.isFailure)
            assertEquals(listOf("keep.txt"), mine.list()!!.toList())

            // another app can't have Burrow send Burrow's own files
            assertTrue(runCatching { app.graph.outbox.stage(android.net.Uri.fromFile(keep)) }.exceptionOrNull() is SecurityException)
        } finally {
            TestApp.connect = ""
            app.allFiles = false
            pool.shutdownNow()
        }
    }

    @Test
    fun editsWaitForTheirDeviceAndNeverReplaceNewerOnes() = ConnectWorld().use { world ->
        TestApp.connect = world.url
        try {
            val docs = provider()
            val pc = world.node("Study PC")
            pc.file("Photos/notes.txt", "first version")
            pc.file("Photos/log.txt", "one")
            pc.file("Photos/plan.txt", "plan")
            val place = together(pc, "Photos")
            val (notes, log, plan) = listOf("notes", "log", "plan").map { "$place:Photos/$it.txt" }
            fun there(n: String) = File(pc.files, "Photos/$n").readText()
            val me = app.graph.nameAt(place)

            // changed on the computer while it was open here: both stay
            docs.write(notes, "rw", "PHONE") { pc.file("Photos/notes.txt", "an hour of work on the computer") }
            drain()
            assertEquals("an hour of work on the computer", there("notes.txt"))
            assertEquals("PHONE version", there("notes (from $me).txt"))
            // saving once more from there goes on in the copy, not in yet another one
            docs.write(notes, "wt", "PHONE again")
            drain()
            assertEquals("an hour of work on the computer", there("notes.txt"))
            assertEquals("PHONE again", there("notes (from $me).txt"))
            assertEquals(2, File(pc.files, "Photos").list()!!.count { it.startsWith("notes") })

            // an editor reads first and writes all of it later; the computer was faster
            runCatching { docs.read(plan) } // Robolectric has no proxy descriptors, but it was asked for
            pc.file("Photos/plan.txt", "a better plan")
            docs.write(plan, "wt", "my plan")
            drain()
            assertEquals("a better plan", there("plan.txt"))
            assertEquals("my plan", there("plan (from $me).txt"))

            // opened again before it was sent: it goes on from the edit, and looking changes nothing
            docs.write(log, "wt", "one two")
            assertEquals("one two", docs.read(log))
            assertEquals("one two", docs.read(log, "rw"))
            assertEquals(1, q.kept().executeAsList().size)
            docs.write(log, "wa", " three")
            assertEquals("one two three", docs.read(log))
            assertEquals(1, q.kept().executeAsList().size)
            // two apps at once write into the same file, as they would on the computer
            val a = ask { docs.openDocument(log, "rw", null) }
            docs.write(log, "wa", " four")
            ParcelFileDescriptor.AutoCloseOutputStream(a).use { it.write("ONE".toByteArray()) }
            closed()
            drain()
            assertEquals("ONE two three four", there("log.txt"))
            docs.write(log, "wt", "saved again") // the app knows what it wrote; nobody else changed it
            drain()
            assertEquals("saved again", there("log.txt"))
            assertEquals("no copies of a file nobody else changed", listOf("log.txt"), File(pc.files, "Photos").list()!!.filter { it.startsWith("log") })

            // the computer sleeps before the edit is sent, for as long as it likes
            docs.write(log, "wt", "the only copy") { pc.stop(); online(false) }
            repeat(12) { drain(); q.waiting().executeAsList().forEach { q.due(0, it.id) } }
            val t = q.kept().executeAsList().single()
            assertEquals("queued", t.state)
            assertTrue(t.result, t.result.contains("asleep"))
            assertEquals("asleep or not, it reads as it was left", "the only copy", docs.read(log))
            val f = app.graph.outbox.own(t.local_uri)!!
            assertTrue("not in the cache, which Android may empty", f.startsWith(app.filesDir))
            f.parentFile!!.setLastModified(1)
            f.setLastModified(f.lastModified()) // unchanged; the folder looks a lifetime old
            // the app starts anew: nothing is tidied away, and what was being written isn't lost either
            val half = ask { docs.openDocument(log, "rw", null) }
            ParcelFileDescriptor.AutoCloseOutputStream(half.dup()).use { it.write("HALF".toByteArray()) }
            val again = io.github.xattribution.burrow.work.Outbox(app, { app.graph.db }) {}
            again.start()
            assertEquals("the only copy", f.readText())
            val broken = q.kept().executeAsList().single { it.id != t.id }
            assertEquals("failed", broken.state)
            assertEquals("HALFonly copy", again.own(broken.local_uri)!!.readText())
            again.discard(broken.id)
            half.close()
            closed()

            q.due(System.currentTimeMillis() / 1000 + 600, t.id)
            pc.start()
            online(true)
            waitUntil { q.byId(t.id).executeAsOne().due == 0L } // seen again: it doesn't wait for its next turn
            drain()
            assertEquals("the only copy", there("log.txt"))
            assertEquals(0, q.kept().executeAsList().size)
            assertEquals(0, File(app.filesDir, "outbox").list()!!.size)

            // refused for good: it is kept until the person decides
            runCatching { docs.read(notes) }
            docs.write(notes, "wt", "nowhere to go")
            File(pc.files, "Photos").renameTo(File(pc.files, "Elsewhere"))
            drain()
            val bad = q.kept().executeAsList().single()
            assertEquals("failed", bad.state)
            q.clearDone()
            assertEquals("nowhere to go", app.graph.outbox.own(bad.local_uri)!!.readText())
            File(pc.files, "Elsewhere").renameTo(File(pc.files, "Photos"))
            app.graph.outbox.retry(bad.id)
            drain()
            assertEquals("nowhere to go", there("notes.txt"))

            // renamed, then deleted, before the edit was sent
            docs.write(notes, "wt", "renamed along")
            val renamed = ask { docs.renameDocument(notes, "letter.txt") }
            assertEquals("renamed along", docs.read(renamed))
            drain()
            assertEquals("renamed along", there("letter.txt"))
            assertFalse(File(pc.files, "Photos/notes.txt").exists())
            docs.write(renamed, "wt", "never mind")
            ask { docs.deleteDocument(renamed) }
            drain()
            assertFalse(File(pc.files, "Photos/letter.txt").exists())
            assertEquals(0, q.kept().executeAsList().size)

            // or kept on the phone instead
            docs.write(log, "wt", "for me only")
            val out = java.io.ByteArrayOutputStream()
            shadowOf(app.contentResolver).registerOutputStream(android.net.Uri.parse("${android.provider.MediaStore.Downloads.EXTERNAL_CONTENT_URI}/1"), out)
            runBlocking { app.graph.saveToPhone(q.kept().executeAsList().single()) }
            assertEquals("for me only", out.toString())
            assertEquals(0, q.kept().executeAsList().size)
            drain()
            assertEquals("the only copy", there("log.txt"))
        } finally {
            TestApp.connect = ""
            pool.shutdownNow()
        }
    }

    @Test
    fun anEditChangedWhileItIsSentIsSentAgain() = ConnectWorld().use { world ->
        TestApp.connect = world.url
        try {
            val docs = provider()
            val pc = world.node("Study PC")
            pc.file("Photos/log.txt", "one")
            val place = together(pc, "Photos")
            val log = "$place:Photos/log.txt"
            docs.write(log, "wt", "two")
            val box = app.graph.outbox
            val sent = box.begin(q.waiting().executeAsList().single().id)!!
            docs.write(log, "wt", "three") // meanwhile
            // the first one arrives
            val done = runBlocking { app.graph.places.conn(place)!!.use { api -> io.github.xattribution.burrow.core.Uploader(api).upload("Photos", "log.txt", sent.size, sent.mtime, { okio.Buffer().writeUtf8("two") }, "overwrite") } }
            box.arrived(sent, done)
            box.end(sent)
            assertEquals("two", File(pc.files, "Photos/log.txt").readText())
            drain()
            assertEquals("three", File(pc.files, "Photos/log.txt").readText())
            assertEquals(listOf("log.txt"), File(pc.files, "Photos").list()!!.filter { it != ".burrow-trash" })
            assertEquals(0, File(app.filesDir, "outbox").list()!!.size)
        } finally {
            TestApp.connect = ""
            pool.shutdownNow()
        }
    }

    private val box get() = app.graph.outbox

    /** A phone and a computer that shares Photos/log.txt. */
    private fun withLog(block: (pc: ConnectWorld.Node, place: String, docs: BurrowDocuments) -> Unit) = ConnectWorld().use { world ->
        TestApp.connect = world.url
        try {
            val docs = provider()
            val pc = world.node("Study PC")
            pc.file("Photos/log.txt", "the good version")
            block(pc, together(pc, "Photos"), docs)
        } finally {
            TestApp.connect = ""
            pool.shutdownNow()
        }
    }

    private fun ConnectWorld.Node.photos() = File(files, "Photos").listFiles()!!.filter { it.isFile && !it.name.startsWith(".burrow-") }.associate { it.name to it.readText() }

    private fun stamp(f: File) = io.github.xattribution.burrow.core.Stamp(f.length(), f.lastModified())

    @Test
    fun anAppThatKeepsTheBareDescriptorIsWaitedFor() = withLog { pc, place, _ ->
        val at = DocAt(place, "Photos/log.txt")
        val there = File(pc.files, "Photos/log.txt")
        val d = box.open(at, empty = true, who = 1, current = { stamp(there) }) { error("not asked for") }
        val app1 = java.io.FileOutputStream(d.file)
        box.close(d, 1, ParcelFileDescriptor.FileDescriptorDetachedException()) // detachFd() right after opening
        // someone else opens and closes it meanwhile: the first app still isn't done
        val same = box.open(at, empty = false, who = 2, current = { error("open already") }) { error("open already") }
        box.close(same, 2, null)
        box.closedFor(d, 1)
        assertEquals("writing", q.edits().executeAsList().single().state)
        app1.use { it.write("everything the person typed".toByteArray()) }
        box.closedFor(d, 1)
        drain()
        assertEquals(mapOf("log.txt" to "everything the person typed"), pc.photos())
        assertEquals(0, q.kept().executeAsList().size)
    }

    @Test
    fun aHalfWrittenFileNeverTakesThePlaceOfTheGoodOne() = withLog { pc, place, docs ->
        val at = DocAt(place, "Photos/log.txt")
        val me = app.graph.nameAt(place)
        val d = box.open(at, empty = false, who = 1, current = { error("not asked for") }) { f -> f.writeText("the good version"); stamp(File(pc.files, "Photos/log.txt")) }
        val dying = java.io.FileOutputStream(d.file) // empties it
        dying.write("head".toByteArray())
        box.close(d, 1, java.io.IOException("Remote side is dead"))
        val half = q.kept().executeAsList().single()
        assertEquals("failed", half.state)
        assertEquals("the device has the good one", null, box.pending(at))
        docs.write("$place:Photos/log.txt", "wa", "+line")
        drain()
        assertEquals(mapOf("log.txt" to "the good version+line"), pc.photos())
        // sent only when asked to, whole as it is now, and next to the good one
        dying.use { it.write(" and the rest".toByteArray()) }
        box.retry(half.id)
        drain()
        assertEquals(mapOf("log.txt" to "the good version+line", "log (from $me).txt" to "head and the rest"), pc.photos())
        assertEquals(0, q.kept().executeAsList().size)
    }

    @Test
    fun whatAnAppReadIsKnownAfterBurrowWasStopped() = withLog { pc, place, docs ->
        val log = "$place:Photos/log.txt"
        runCatching { docs.read(log) } // Robolectric has no proxy descriptors, but it was asked for
        val there = pc.file("Photos/log.txt", "an hour of work on the computer")
        // the app starts anew for the save
        val again = io.github.xattribution.burrow.work.Outbox(app, { app.graph.db }) {}
        val me = android.os.Process.myUid()
        val d = again.open(DocAt(place, "Photos/log.txt"), empty = true, who = me, current = { stamp(there) }) { error("not asked for") }
        d.file.writeText("my older text")
        again.close(d, me, null)
        drain()
        assertEquals(mapOf("log.txt" to "an hour of work on the computer", "log (from ${app.graph.nameAt(place)}).txt" to "my older text"), pc.photos())
    }

    @Test
    fun aFileRenamedWhileItsEditIsSentKeepsItsNewName() = withLog { pc, place, docs ->
        val log = "$place:Photos/log.txt"
        docs.write(log, "wt", "the edit")
        val t = box.begin(q.waiting().executeAsList().single().id)!!
        val bytes = box.own(t.local_uri)!!.readBytes()
        var renamed = false
        val r = runCatching {
            runBlocking {
                app.graph.places.conn(place)!!.use { api ->
                    io.github.xattribution.burrow.core.Uploader(api).deliver("Photos", t.name, t.stamp, t.base, null, "Phone", { okio.Buffer().write(bytes) }, over = { box.sendingOver(t, it) }, progress = {
                        if (!renamed) {
                            renamed = true
                            pool.submit(Callable { docs.renameDocument(log, "letter.txt") }).get(20, TimeUnit.SECONDS)
                        }
                        box.progress(t, it, "")
                    })
                }
            }
        }
        assertTrue("$r", r.exceptionOrNull() is Dropped)
        box.dropped(t)
        box.end(t)
        drain()
        assertEquals(mapOf("letter.txt" to "the edit"), pc.photos())
        assertEquals(0, q.kept().executeAsList().size)

        // while a rename is under way nothing is sent under the old name either
        docs.write("$place:Photos/letter.txt", "wt", "another edit")
        runBlocking { box.changing(place, "Photos/letter.txt") { TestListenableWorkerBuilder<TransferWorker>(app).build().doWork() } }
        assertEquals(mapOf("letter.txt" to "the edit"), pc.photos())
        q.waiting().executeAsList().forEach { q.due(0, it.id) }
        drain()
        assertEquals(mapOf("letter.txt" to "another edit"), pc.photos())
    }

    @Test
    fun anEditWaitsWhileItsDeviceSharesNothing() = withLog { pc, place, docs ->
        docs.write("$place:Photos/log.txt", "wt", "edit")
        pc.api("DELETE", "/api/app/folders/Photos")
        waitUntil { app.graph.places.get(place) == null }
        drain()
        val t = q.kept().executeAsList().single()
        assertEquals("That device isn't sharing any folder right now.", t.result)
        assertEquals("queued", t.state)
        pc.share("Photos")
        waitUntil { q.byId(t.id).executeAsOne().due == 0L }
        drain()
        assertEquals(mapOf("log.txt" to "edit"), pc.photos())
    }

    @Test
    fun aBackupStaysWithItsBurrow() {
        val g = app.graph
        val db = g.db.pairQueries
        fun pair(s: TestServer) = runBlocking { g.connection.pair(io.github.xattribution.burrow.core.PairingLink.parse(s.pairingLink()), "Phone"); g.connection.use { it.ls("") } }
        fun sync() = runBlocking { TestListenableWorkerBuilder<SyncWorker>(app).build().doWork() }
        try {
            TestServer().use { a ->
                TestServer().use { b ->
                    val local = File(app.filesDir, "Camera").apply { mkdirs() }
                    File(local, "one.txt").writeText("private")
                    app.allFiles = true
                    pair(a)
                    // one that already synced, and one from an app that didn't note the Burrow yet
                    for (n in listOf("New", "Old")) db.insert("Camera", android.net.Uri.fromFile(local).toString(), "Camera", "DOCS/$n", SyncMode.BACKUP.id, 0, 0, 1)
                    val old = db.all().executeAsList().last()
                    db.update(old.name, old.mode, 0, 0, 0, old.id)
                    sync()
                    assertEquals("private", File(a.lib, "DOCS/New/one.txt").readText())
                    db.update(old.name, old.mode, 0, 0, 1, old.id)
                    runBlocking { g.connection.unpair() }
                    pair(b)
                    sync()
                    assertEquals(listOf(SyncWorker.OTHER, SyncWorker.OTHER), db.all().executeAsList().map { it.last_error })
                    assertFalse(File(b.lib, "DOCS/New").exists() || File(b.lib, "DOCS/Old").exists())
                    // paired with the first one again, they go on
                    File(local, "two.txt").writeText("later")
                    runBlocking { g.connection.unpair() }
                    pair(a)
                    sync()
                    assertEquals(listOf("", ""), db.all().executeAsList().map { it.last_error })
                    for (n in listOf("New", "Old")) assertEquals("later", File(a.lib, "DOCS/$n/two.txt").readText())
                }
            }
        } finally {
            pool.shutdownNow()
        }
    }

    @Test
    fun whatWaitsForOneBurrowIsNeverSentToAnother() {
        val docs = provider()
        val g = app.graph
        fun pair(s: TestServer) = runBlocking { g.connection.pair(io.github.xattribution.burrow.core.PairingLink.parse(s.pairingLink()), "Phone"); g.connection.use { it.ls("") } }
        try {
            TestServer().use { a ->
                TestServer().use { b ->
                    File(a.lib, "DOCS/salary.txt").writeText("v1")
                    pair(a)
                    docs.write("home:DOCS/salary.txt", "wt", "private to Burrow A") { a.stop() }
                    g.transfers.upload(box.stage("shared.txt") { it.write("private too".toByteArray()) }, "DOCS")
                    drain()
                    runBlocking { g.connection.unpair() }
                    pair(b)
                    assertEquals("B's file isn't shown as A's edit", null, box.pending(DocAt(Place.HOME, "DOCS/salary.txt")))
                    g.transfers.wake(setOf(Place.HOME))
                    drain()
                    q.kept().executeAsList().forEach { box.retry(it.id) }
                    drain()
                    assertEquals(listOf("failed", "failed"), q.kept().executeAsList().map { it.state })
                    assertFalse(File(b.lib, "DOCS/salary.txt").exists() || File(b.lib, "DOCS/shared.txt").exists())
                    // paired with the first one again, under another id: now they may go
                    a.start()
                    runBlocking { g.connection.unpair() }
                    pair(a)
                    q.kept().executeAsList().forEach { box.retry(it.id) }
                    drain()
                    assertEquals("private to Burrow A", File(a.lib, "DOCS/salary.txt").readText())
                    assertEquals("private too", File(a.lib, "DOCS/shared.txt").readText())
                }
            }
        } finally {
            pool.shutdownNow()
        }
    }

    @Test
    fun movingAFolderNeverDeletesWhatItDidntCopy() {
        val g = app.graph
        val phone = File(android.os.Environment.getExternalStorageDirectory(), "Download").apply { mkdirs() }
        app.allFiles = true
        try {
            TestServer().use { a ->
                val music = File(a.lib, "DOCS/Music").apply { mkdirs() }
                File(music, "AC\\DC.txt").writeText("live")
                File(music, "b.txt").writeText("b")
                runBlocking {
                    g.connection.pair(io.github.xattribution.burrow.core.PairingLink.parse(a.pairingLink()), "Phone")
                    val l = g.places.fs(Place.HOME).ls("DOCS/Music")
                    assertEquals(listOf("b.txt"), l.entries.map { it.name })
                    assertEquals("1 item here has a name this phone can't use.", l.note)
                    g.transfers.copy(Place.HOME, g.places.fs(Place.HOME).stat("DOCS/Music").copy(path = "DOCS/Music"), Place.PHONE, "Download", move = true)
                }
                drain()
                val t = q.recent(1).executeAsOne()
                assertEquals("failed", t.state)
                assertEquals("1 item has a name that can't be used here. Everything else was copied, and nothing was deleted", t.result)
                assertEquals(setOf("AC\\DC.txt", "b.txt"), music.list()!!.toSet())

                // hidden files on the phone aren't shown, but they are in the folder that goes
                File(phone, "Site/.git").mkdirs()
                File(phone, "Site/.git/HEAD").writeText("ref")
                File(phone, "Site/index.html").writeText("hi")
                g.transfers.copy(Place.PHONE, runBlocking { g.places.fs(Place.PHONE).stat("Download/Site") }, Place.HOME, "DOCS", move = true)
                drain()
                assertEquals(q.recent(1).executeAsOne().result, "done", q.recent(1).executeAsOne().state)
                assertEquals("ref", File(a.lib, "DOCS/Site/.git/HEAD").readText())
                assertFalse(File(phone, "Site").exists())
            }
        } finally {
            phone.deleteRecursively()
            app.allFiles = false
            pool.shutdownNow()
        }
    }

    @Test
    fun onlyFilesInSharedStorageAreTakenByTheirPath() {
        val alias = java.nio.file.Files.createTempDirectory("another-way-to-the-apps-data").toFile()
        val shared = android.os.Environment.getExternalStorageDirectory()
        try {
            val mine = File(alias, "burrow.db").apply { writeText("private data of the app") }
            assertTrue(runCatching { box.stage(android.net.Uri.fromFile(mine)) }.exceptionOrNull() is SecurityException)
            val corner = File(shared, "Android/data/${app.packageName}/files/x").apply { parentFile!!.mkdirs(); writeText("x") }
            assertTrue(runCatching { box.stage(android.net.Uri.fromFile(corner)) }.exceptionOrNull() is SecurityException)
            val ok = box.stage(android.net.Uri.fromFile(File(shared, "note.txt").apply { writeText("for everyone") }))
            assertEquals("note.txt" to "for everyone", ok.name to box.own(ok.uri.toString())!!.readText())
        } finally {
            alias.deleteRecursively()
        }
    }

    @Test
    fun aDeviceInTheSystemPicker() = ConnectWorld().use { world ->
        TestApp.connect = world.url
        try {
            val docs = provider()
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
            assertEquals(BuildConfig.APP_NAME, roots.getString(roots.getColumnIndexOrThrow(Root.COLUMN_TITLE)))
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
                docs.write(id, "wt", text)
                drain()
            }
            assertEquals("Dear Ann", File(pc.files, "Photos/letter.txt").readText())
            assertEquals("second version", File(pc.files, "Photos/notes.txt").readText())
            assertEquals("nothing is left waiting on the phone", 0, File(app.filesDir, "outbox").list().orEmpty().size)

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
