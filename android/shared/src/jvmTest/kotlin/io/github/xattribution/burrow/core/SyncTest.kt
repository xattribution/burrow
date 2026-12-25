package io.github.xattribution.burrow.core

import app.cash.sqldelight.driver.jdbc.sqlite.JdbcSqliteDriver
import io.github.xattribution.burrow.core.db.BurrowDb
import kotlinx.coroutines.async
import kotlinx.coroutines.awaitAll
import kotlinx.coroutines.runBlocking
import org.junit.AfterClass
import org.junit.Assume.assumeTrue
import org.junit.BeforeClass
import java.io.File
import java.nio.file.Files
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFailsWith
import kotlin.test.assertFalse
import kotlin.test.assertTrue

/** The sync engine against the real server, on temporary folders. */
class SyncTest {
    companion object {
        lateinit var server: TestServer
        lateinit var api: BurrowApi

        @BeforeClass @JvmStatic
        fun up() = runBlocking {
            server = TestServer(listOf("DOCS", "PHOTOS", "SYNC"))
            val link = PairingLink.parse(server.pairingLink())
            val tr = OkHttpTransport(BurrowTls.client({ setOfNotNull(link.pin) }))
            val res = BurrowChannel.pair(tr, link, DeviceInfo("Sync Test", "android"))
            api = BurrowApi(BurrowChannel(tr, StaticRoutes(listOf(server.lan)), res.keys))
        }

        @AfterClass @JvmStatic
        fun down() = server.close()
    }

    private var clock = 1_800_000_000L

    private class Fixture(val db: BurrowDb, val engine: SyncEngine, val dir: File, val tree: FileTree, val pairId: Long, val remote: File)

    private fun fixture(mode: SyncMode, remote: String, create: Boolean = true): Fixture {
        val driver = JdbcSqliteDriver(JdbcSqliteDriver.IN_MEMORY)
        BurrowDb.Schema.create(driver)
        val db = BurrowDb(driver)
        val dir = Files.createTempDirectory("phone").toFile()
        if (create) File(server.lib, remote).mkdirs()
        db.pairQueries.insert("t", dir.path, "phone", remote, mode.id, 0, 0, 1)
        val id = db.pairQueries.all().executeAsList().last().id
        return Fixture(db, SyncEngine(api, db, now = { clock++ }, conflictTag = { "conflict Sync Test" }), dir, FileTree(dir), id, File(server.lib, remote))
    }

    private fun Fixture.sync(): SyncReport = runBlocking {
        engine.sync(db.pairQueries.byId(pairId).executeAsOne(), tree).also { assertEquals(emptyList(), it.errors, "sync errors") }
    }

    /** Burrow notices changes made straight on disk within a couple of seconds (inotify, then a short rescan). */
    private fun settle() = Thread.sleep(2600)

    private fun write(f: File, text: String, mtime: Long? = null) {
        f.parentFile.mkdirs()
        f.writeText(text)
        if (mtime != null) f.setLastModified(mtime)
    }

    private fun names(d: File): Set<String> = d.walkTopDown().filter { it != d && !it.name.startsWith(".burrow") && it.path.split(File.separator).none { s -> s.startsWith(".burrow") } }
        .map { it.relativeTo(d).invariantSeparatorsPath + if (it.isDirectory) "/" else "" }.toSet()

    @Test
    fun twoWay() {
        val fx = fixture(SyncMode.TWO_WAY, "SYNC/both")
        write(File(fx.dir, "phone.txt"), "from phone")
        write(File(fx.dir, "trip/day1.txt"), "beach")
        File(fx.dir, "empty-on-phone").mkdirs()
        write(File(fx.remote, "nas.txt"), "from nas")
        File(fx.remote, "empty-on-nas").mkdirs()
        val r1 = fx.sync()
        assertEquals(2, r1.uploaded)
        assertEquals(1, r1.downloaded)
        assertEquals(names(fx.dir), names(fx.remote))
        assertEquals("from nas", File(fx.dir, "nas.txt").readText())
        assertEquals("beach", File(fx.remote, "trip/day1.txt").readText())
        assertEquals(File(fx.dir, "trip/day1.txt").lastModified(), File(fx.remote, "trip/day1.txt").lastModified())

        // nothing changed: nothing moves; once Burrow's change log has nothing new, its side isn't even listed
        assertEquals(0, fx.sync().changes)
        // (what was written straight to its disk above can reach that log late, on a busy machine)
        val quiet = generateSequence { fx.sync().also { assertEquals(0, it.changes); if (it.listed) settle() } }.take(4).any { !it.listed }
        assertTrue(quiet, "Burrow's side is listed again and again")

        // an edit on each side travels to the other
        write(File(fx.dir, "phone.txt"), "phone v2")
        Thread.sleep(1100)
        write(File(fx.remote, "nas.txt"), "nas v2")
        settle()
        val r3 = fx.sync()
        assertEquals(1, r3.uploaded, r3.toString())
        assertEquals(1, r3.downloaded, r3.toString())
        assertEquals("phone v2", File(fx.remote, "phone.txt").readText())
        assertEquals("nas v2", File(fx.dir, "nas.txt").readText())
        // the replaced version waits in Burrow's trash
        assertTrue(runBlocking { api.trash() }.any { it.path == "SYNC/both/phone.txt" })

        // the same file changed on both sides: both versions are kept, everywhere
        write(File(fx.dir, "nas.txt"), "phone edit")
        write(File(fx.remote, "nas.txt"), "nas edit!")
        settle()
        val r4 = fx.sync()
        assertEquals(1, r4.conflicts, r4.toString())
        assertEquals("nas edit!", File(fx.dir, "nas.txt").readText())
        assertEquals("phone edit", File(fx.dir, "nas (conflict Sync Test).txt").readText())
        assertEquals("phone edit", File(fx.remote, "nas (conflict Sync Test).txt").readText())

        // deletes travel both ways (Burrow keeps its copy in the trash)
        File(fx.dir, "phone.txt").delete()
        File(fx.remote, "trip/day1.txt").delete()
        settle()
        val r5 = fx.sync()
        assertEquals(1, r5.deletedRemote, r5.toString())
        assertTrue(r5.deletedLocal >= 1, r5.toString())
        assertFalse(File(fx.remote, "phone.txt").exists())
        assertFalse(File(fx.dir, "trip/day1.txt").exists())
        assertEquals(names(fx.dir), names(fx.remote))

        // a move on the phone is a move on Burrow, not a second upload
        write(File(fx.dir, "a/big.bin"), "x".repeat(50_000))
        fx.sync()
        val before = runBlocking { api.trash() }.size
        File(fx.dir, "b").mkdirs()
        File(fx.dir, "a/big.bin").renameTo(File(fx.dir, "b/big.bin"))
        val r6 = fx.sync()
        assertEquals(1, r6.moved, r6.toString())
        assertEquals(0, r6.uploaded, r6.toString())
        assertTrue(File(fx.remote, "b/big.bin").exists())
        assertFalse(File(fx.remote, "a/big.bin").exists())
        assertEquals(before, runBlocking { api.trash() }.size)
    }

    @Test
    fun backup() {
        val fx = fixture(SyncMode.BACKUP, "PHOTOS/phone")
        write(File(fx.dir, "DCIM/Camera/IMG_1.jpg"), "one")
        write(File(fx.dir, "DCIM/Camera/IMG_2.jpg"), "two")
        write(File(fx.dir, "Thumbs.db"), "hidden by Burrow")
        write(File(fx.remote, "only-on-nas.txt"), "stays")
        assertEquals(2, fx.sync().uploaded)
        assertTrue(File(fx.remote, "DCIM/Camera/IMG_2.jpg").exists())
        assertFalse(File(fx.remote, "Thumbs.db").exists())
        assertFalse(File(fx.dir, "only-on-nas.txt").exists()) // nothing comes down
        // deleting on the phone deletes nothing on Burrow
        File(fx.dir, "DCIM/Camera/IMG_1.jpg").delete()
        assertEquals(0, fx.sync().changes)
        assertTrue(File(fx.remote, "DCIM/Camera/IMG_1.jpg").exists())
        // what is still on the phone but gone from Burrow goes up again
        File(fx.remote, "DCIM/Camera/IMG_2.jpg").delete()
        settle()
        assertEquals(1, fx.sync().uploaded)
        assertTrue(File(fx.remote, "DCIM/Camera/IMG_2.jpg").exists())
        // a file already on Burrow with the same contents isn't sent again
        write(File(fx.remote, "DCIM/Camera/IMG_3.jpg"), "three", 1_600_000_000_000)
        write(File(fx.dir, "DCIM/Camera/IMG_3.jpg"), "three", 1_700_000_000_000)
        settle()
        assertEquals(0, fx.sync().uploaded)
        // a different file of the same name: Burrow keeps its own, the phone's goes next to it
        write(File(fx.remote, "DCIM/Camera/IMG_4.jpg"), "nas four", 1_600_000_000_000)
        write(File(fx.dir, "DCIM/Camera/IMG_4.jpg"), "phone 4!", 1_700_000_000_000)
        settle()
        assertEquals(1, fx.sync().conflicts)
        assertEquals("nas four", File(fx.remote, "DCIM/Camera/IMG_4.jpg").readText())
        assertEquals("phone 4!", File(fx.remote, "DCIM/Camera/IMG_4 (conflict Sync Test).jpg").readText())
    }

    @Test
    fun aMissingFolderOnBurrow() {
        // the first sync makes it
        val fx = fixture(SyncMode.TWO_WAY, "SYNC/new/deep", create = false)
        write(File(fx.dir, "a.txt"), "a")
        assertEquals(1, fx.sync().uploaded)
        assertEquals("a", File(fx.remote, "a.txt").readText())
        // once synced, a folder that disappears is not "delete everything on the phone"
        fx.remote.deleteRecursively()
        settle()
        val e = assertFailsWith<ApiException> { runBlocking { fx.engine.sync(fx.db.pairQueries.byId(fx.pairId).executeAsOne(), fx.tree) } }
        assertEquals(404, e.status)
        assertEquals("a", File(fx.dir, "a.txt").readText())
        assertFalse(fx.remote.exists())
        // a backup puts it back
        val bx = fixture(SyncMode.BACKUP, "PHOTOS/gone", create = false)
        write(File(bx.dir, "DCIM/IMG_1.jpg"), "one")
        assertEquals(1, bx.sync().uploaded)
        bx.remote.deleteRecursively()
        settle()
        assertEquals(1, bx.sync().uploaded)
        assertEquals("one", File(bx.remote, "DCIM/IMG_1.jpg").readText())
    }

    @Test
    fun downloadToPhone() {
        val fx = fixture(SyncMode.DOWNLOAD, "DOCS/offline")
        write(File(fx.remote, "manual.pdf"), "pdf")
        write(File(fx.remote, "sub/notes.txt"), "notes")
        assertEquals(2, fx.sync().downloaded)
        assertEquals("notes", File(fx.dir, "sub/notes.txt").readText())
        // phone-only files and phone edits never go up
        write(File(fx.dir, "mine.txt"), "mine")
        write(File(fx.dir, "manual.pdf"), "scribbled")
        val r = fx.sync()
        assertEquals(0, r.uploaded)
        assertFalse(File(fx.remote, "mine.txt").exists())
        assertEquals("pdf", File(fx.remote, "manual.pdf").readText())
        // when Burrow's copy changes too, the phone keeps its edit as a conflict copy
        Thread.sleep(1100)
        write(File(fx.remote, "manual.pdf"), "pdf v2")
        settle()
        fx.sync()
        assertEquals("pdf v2", File(fx.dir, "manual.pdf").readText())
        assertEquals("scribbled", File(fx.dir, "manual (conflict Sync Test).pdf").readText())
        // deleted on Burrow: deleted on the phone
        File(fx.remote, "sub/notes.txt").delete()
        settle()
        fx.sync()
        assertFalse(File(fx.dir, "sub/notes.txt").exists())
    }

    @Test
    fun anInterruptedUploadResumes() = runBlocking {
        val dir = Files.createTempDirectory("big").toFile()
        val data = ByteArray(20 shl 20) { (it % 251).toByte() }
        File(dir, "video.mp4").writeBytes(data)
        val tree = FileTree(dir)
        var savedId: String? = null
        var sent = 0L
        // first attempt: stop after the first chunk
        val first = runCatching {
            Uploader(api).upload("PHOTOS", "video.mp4", data.size.toLong(), 1_700_000_000_000, { tree.open("video.mp4") },
                saveId = { savedId = it }, progress = { if (it > 0) { sent = it; throw IllegalStateException("network dropped") } })
        }
        assertTrue(first.isFailure)
        assertTrue(savedId != null && sent == (8L shl 20), "id=$savedId sent=$sent")
        var resumedFrom = -1L
        val done = Uploader(api).upload("PHOTOS", "video.mp4", data.size.toLong(), 1_700_000_000_000, { tree.open("video.mp4") },
            resumeId = savedId, saveId = { savedId = it }, progress = { if (resumedFrom < 0) resumedFrom = it })
        assertEquals(8L shl 20, resumedFrom)
        assertEquals(null, savedId)
        assertEquals(data.size.toLong(), done.size)
        assertTrue(File(server.lib, "PHOTOS/video.mp4").readBytes().contentEquals(data))
    }

    @Test
    fun aNameFromAnotherDeviceStaysInItsFolder() = runBlocking {
        for (bad in listOf("", ".", "..", "a/b", "a\\b", "../x", "x\u0000")) assertFalse(safeName(bad), bad)
        for (good in listOf("a.txt", "...", ".bashrc", "Ann's (2).txt")) assertTrue(safeName(good), good)
        for (bad in listOf("../a", "a/../../b", "/etc/passwd", "a//b", "a/.")) assertFalse(safePath(bad), bad)
        // the phone's side refuses by itself too
        val dir = Files.createTempDirectory("phone").toFile()
        val inner = File(dir, "inner").apply { mkdirs() }
        assertFailsWith<IllegalArgumentException> { FileTree(inner).write("../out.txt", 0) { it.writeUtf8("x") } }
        assertFalse(File(dir, "out.txt").exists())
    }

    @Test
    fun whatThePhoneLeavesOutIsntDeletedOnBurrow() = runBlocking {
        val fx = fixture(SyncMode.TWO_WAY, "SYNC/hidden")
        write(File(fx.remote, ".gitignore"), "build")
        write(File(fx.remote, "a.txt"), "a")
        settle()
        val noHidden = object : LocalTree by fx.tree {
            override fun leavesOut(path: String) = path.split('/').any { it.startsWith(".") }
            override suspend fun list() = fx.tree.list().filterNot { leavesOut(it.path) }
        }
        repeat(3) { fx.engine.sync(fx.db.pairQueries.byId(fx.pairId).executeAsOne(), noHidden) }
        assertEquals("build", File(fx.remote, ".gitignore").readText())
        assertEquals("a", File(fx.dir, "a.txt").readText())
    }

    @Test
    fun aFolderWithFilesThePhoneDoesntShowStaysOnBurrow() = runBlocking {
        val fx = fixture(SyncMode.TWO_WAY, "SYNC/site")
        write(File(fx.remote, "site/index.html"), "x")
        write(File(fx.remote, "site/.env"), "secret")
        write(File(fx.remote, "plain/a.txt"), "a")
        settle()
        val noHidden = object : LocalTree by fx.tree {
            override fun leavesOut(path: String) = path.split('/').any { it.startsWith(".") }
            override suspend fun list() = fx.tree.list().filterNot { leavesOut(it.path) }
        }
        suspend fun go() = fx.engine.sync(fx.db.pairQueries.byId(fx.pairId).executeAsOne(), noHidden).also { assertEquals(emptyList(), it.errors) }
        go()
        File(fx.dir, "site").renameTo(File(fx.dir, "website"))
        File(fx.dir, "plain").renameTo(File(fx.dir, "other"))
        go() // the files move; both folders are left behind
        repeat(2) { go() } // with nothing new in Burrow's log, or with it
        settle()
        repeat(2) { go() }
        assertEquals("secret", File(fx.remote, "site/.env").readText())
        assertEquals("x", File(fx.remote, "website/index.html").readText())
        assertFalse(File(fx.remote, "plain").exists(), "an empty one goes")
        assertFalse(File(fx.dir, "site").exists(), "and it doesn't come back to the phone")
    }

    @Test
    fun aNameThePhoneCantUseIsNotADeletedFile() = runBlocking {
        for (mode in listOf(SyncMode.TWO_WAY, SyncMode.DOWNLOAD, SyncMode.BACKUP)) {
            val fx = fixture(mode, "SYNC/names-$mode")
            val time = 1_700_000_000_000
            val name = "AC\\DC.txt"
            write(File(fx.remote, name), "live", time)
            write(File(fx.dir, name), "live", time)
            write(File(fx.remote, "other.txt"), "o")
            settle()
            // as an earlier version of the app left it after a good sync
            fx.db.pairQueries.putBase(fx.pairId, name, 0, 4, time, 4, time, "")
            val r = fx.engine.sync(fx.db.pairQueries.byId(fx.pairId).executeAsOne(), fx.tree)
            assertEquals(listOf("$name: left alone, because this phone can't use such a name"), r.errors)
            assertEquals("live", File(fx.dir, name).readText())
            assertEquals("live", File(fx.remote, name).readText())
            // gone from Burrow for real: then it goes here too
            if (mode != SyncMode.BACKUP) {
                File(fx.remote, name).delete()
                settle()
                assertEquals(1, fx.sync().deletedLocal)
            }
        }
    }

    /** Downloads or DCIM on Android: hidden files are left out of the listing. */
    private fun Fixture.noHidden() = object : LocalTree by tree {
        override fun leavesOut(path: String) = path.split('/').any { it.startsWith(".") }
        override suspend fun list() = tree.list().filterNot { leavesOut(it.path) }
    }

    private fun Fixture.sync(with: LocalTree): SyncReport = runBlocking { engine.sync(db.pairQueries.byId(pairId).executeAsOne(), with) }

    @Test
    fun anUpdatedAppDeletesNothingItOnceMissed() {
        val time = 1_700_000_000_000
        for (mode in SyncMode.entries) for (quiet in listOf(false, true)) {
            val fx = fixture(mode, "SYNC/updated-$mode-$quiet")
            fun was(path: String, dir: Boolean = false) = fx.db.pairQueries.putBase(fx.pairId, path, if (dir) 1 else 0, if (dir) 0 else 4, if (dir) 0 else time, if (dir) 0 else 4, if (dir) 0 else time, "")
            // synced once by the old version, which was going to delete them on Burrow the next time
            for (n in listOf(".env", ".git/config", "site/.htaccess")) {
                write(File(fx.remote, n), "live", time)
                write(File(fx.dir, n), "live", time)
                was(n)
            }
            was(".git", dir = true)
            was("site", dir = true)
            // already deleted there by the old version, which forgot it: only the phone's copy is left
            write(File(fx.dir, ".profile"), "mine", time)
            settle()
            // Burrow says that nothing changed there since
            if (quiet) fx.db.pairQueries.setCursor(runBlocking { api.syncList("SYNC") }.cursor, clock, fx.pairId)
            for (tree in listOf(fx.noHidden(), fx.noHidden(), fx.tree)) {
                val r = fx.sync(tree)
                assertEquals(0, r.deletedLocal + r.deletedRemote, "$mode: $r")
                assertEquals(emptyList(), r.errors)
            }
            for (n in listOf(".env", ".git/config", "site/.htaccess")) {
                assertEquals("live", File(fx.remote, n).readText())
                assertEquals("live", File(fx.dir, n).readText())
            }
            assertEquals("mine", File(fx.dir, ".profile").readText())
        }
    }

    @Test
    fun aDownloadThatNeverGotItsNameIsntADeletedFile() {
        val time = 1_700_000_000_000
        for (mode in listOf(SyncMode.TWO_WAY, SyncMode.DOWNLOAD)) for (quiet in listOf(false, true)) {
            val fx = fixture(mode, "SYNC/half-$mode-$quiet")
            // the old version called it saved, in a folder of an app that can't rename
            write(File(fx.remote, "sub/half.txt"), "live", time)
            write(File(fx.dir, "sub/.burrow-dl-half.txt"), "live", time)
            fx.db.pairQueries.putBase(fx.pairId, "sub/half.txt", 0, 4, time, 4, time, "")
            fx.db.pairQueries.putBase(fx.pairId, "sub", 1, 0, 0, 0, 0, "")
            settle()
            if (quiet) fx.db.pairQueries.setCursor(runBlocking { api.syncList("SYNC") }.cursor, clock, fx.pairId)
            assertEquals(1, fx.sync().downloaded)
            assertEquals("live", File(fx.remote, "sub/half.txt").readText())
            assertEquals("live", File(fx.dir, "sub/half.txt").readText())
            // deleted by the person, it goes
            File(fx.dir, "sub/half.txt").delete()
            if (mode == SyncMode.TWO_WAY) assertEquals(1, fx.sync().deletedRemote)
        }
    }

    @Test
    fun whatThePhoneTreatsAsUnfinishedIsntDeletedOnBurrow() {
        val fx = fixture(SyncMode.TWO_WAY, "SYNC/unfinished")
        val names = listOf(".pending-1-a.jpg", ".trashed-2-b.jpg", ".pending-dir/c.jpg")
        for (n in names) write(File(fx.remote, n), "x")
        settle()
        repeat(2) { fx.sync(); settle() }
        repeat(2) { fx.sync() }
        for (n in names) assertTrue(File(fx.remote, n).exists(), n)
    }

    @Test
    fun theNamesBurrowHidesAreItsOwn() {
        server.web("PUT", "/api/settings", """{"excludes":".zfs\nprivate-*"}""")
        try {
            val fx = fixture(SyncMode.TWO_WAY, "SYNC/own-names")
            write(File(fx.remote, "desktop.ini"), "kept")
            write(File(fx.dir, "private-notes.txt"), "stays here")
            settle()
            repeat(3) { fx.sync(); settle() }
            repeat(2) { fx.sync() }
            assertTrue(File(fx.remote, "desktop.ini").exists(), "it isn't hidden there")
            assertFalse(File(fx.remote, "private-notes.txt").exists(), "Burrow doesn't take it")
        } finally {
            server.web("PUT", "/api/settings", """{"excludes":""}""")
        }
    }

    @Test
    fun aFolderThePhoneCouldntReadIsntDeletedOnBurrow() {
        val fx = fixture(SyncMode.TWO_WAY, "SYNC/unread")
        write(File(fx.dir, "card/a.txt"), "a")
        write(File(fx.dir, "b.txt"), "b")
        fx.sync()
        val blind = object : LocalTree by fx.tree {
            override val unread = setOf("card")
            override suspend fun list() = fx.tree.list().filterNot { it.path.startsWith("card/") }
        }
        val r = fx.sync(blind)
        assertEquals(0, r.changes, r.toString())
        assertEquals(1, r.errors.size)
        assertEquals("a", File(fx.remote, "card/a.txt").readText())
        assertEquals(0, fx.sync().changes)
        // the rest still syncs
        File(fx.dir, "b.txt").delete()
        assertEquals(1, fx.sync(blind).deletedRemote)
    }

    @Test
    fun aFolderBurrowCouldntReadIsntDeletedOnThePhone() {
        for (mode in SyncMode.entries) {
            val fx = fixture(mode, "SYNC/shut-$mode")
            val shut = File(fx.remote, "disk/shut")
            for (d in listOf(fx.dir, fx.remote)) for (n in listOf("disk/shut/a.txt", "b.txt")) write(File(d, n), "live", 1_700_000_000_000)
            settle()
            fx.sync()
            shut.setReadable(false, false)
            try {
                assumeTrue(shut.list() == null) // root reads everything
                File(fx.remote, "c.txt").writeText("news")
                settle()
                write(File(fx.dir, "disk/shut/new.txt"), "mine")
                val r = fx.sync(fx.tree)
                assertEquals("live", File(fx.dir, "disk/shut/a.txt").readText())
                assertEquals(0, r.deletedLocal + r.deletedRemote + r.uploaded + r.conflicts, "$mode: $r")
                assertEquals(1, r.errors.size, r.toString())
                // the folder is deleted on the phone: what Burrow has in it can't be known either
                File(fx.dir, "disk").deleteRecursively()
                assertEquals(0, fx.sync(fx.tree).deletedRemote)
            } finally {
                shut.setReadable(true, false)
            }
            assertEquals("live", File(shut, "a.txt").readText())
        }
    }

    @Test
    fun anotherFileOfTheSameSizeAndTimeIsNoMove() {
        for ((mode, known) in listOf(SyncMode.TWO_WAY to true, SyncMode.TWO_WAY to false, SyncMode.BACKUP to true)) {
            val fx = fixture(mode, "SYNC/stamps-$mode-$known")
            val time = 1_700_000_000_000
            write(File(fx.dir, "a.txt"), "first", time)
            if (!known) write(File(fx.remote, "a.txt"), "first", time) // then nobody has worked out its hash
            settle()
            fx.sync()
            File(fx.dir, "a.txt").delete()
            write(File(fx.dir, "b.txt"), "other", time)
            val r = fx.sync()
            assertEquals(0, r.moved, r.toString())
            assertEquals("other", File(fx.remote, "b.txt").readText())
            // and one that is the same file still moves
            File(fx.dir, "b.txt").renameTo(File(fx.dir, "c.txt"))
            assertEquals(1, fx.sync().moved)
            assertEquals("other", File(fx.remote, "c.txt").readText())
        }
    }

    @Test
    fun onePairSyncsOnceAtATime() = runBlocking {
        val fx = fixture(SyncMode.TWO_WAY, "SYNC/once")
        repeat(20) { write(File(fx.dir, "f$it.txt"), "file $it") }
        val inside = java.util.concurrent.atomic.AtomicInteger()
        val most = java.util.concurrent.atomic.AtomicInteger()
        val slow = object : LocalTree by fx.tree {
            override suspend fun list(): List<LocalEntry> {
                most.accumulateAndGet(inside.incrementAndGet(), ::maxOf)
                kotlinx.coroutines.delay(300)
                return fx.tree.list().also { inside.decrementAndGet() }
            }
        }
        val pair = fx.db.pairQueries.byId(fx.pairId).executeAsOne()
        val reps = (1..3).map { async(kotlinx.coroutines.Dispatchers.IO) { fx.engine.sync(pair, slow) } }.awaitAll()
        assertEquals(1, most.get())
        assertEquals(20, reps.sumOf { it.uploaded })
        assertEquals(emptyList(), reps.flatMap { it.errors })
        // one that was removed while it waited isn't synced, or written about, any more
        fx.db.pairQueries.remove(fx.pairId)
        write(File(fx.dir, "late.txt"), "late")
        assertEquals(0, fx.engine.sync(pair, slow).changes)
        assertFalse(File(fx.remote, "late.txt").exists())
    }

    @Test
    fun aDownloadThatFailedIsTriedTheNextTime() {
        val fx = fixture(SyncMode.TWO_WAY, "SYNC/again")
        write(File(fx.remote, "a.txt"), "a")
        settle()
        val full = object : LocalTree by fx.tree {
            override suspend fun write(path: String, mtime: Long, body: (okio.BufferedSink) -> Unit): LocalEntry = throw java.io.IOException("no room")
        }
        assertEquals(listOf("a.txt: no room"), fx.sync(full).errors)
        assertEquals(1, fx.sync().downloaded)
    }

    // ---- edits ----

    private suspend fun edit(text: String, mtime: Long, base: Stamp?, tried: Stamp? = null, name: String = "note.txt") =
        Uploader(api).deliver("DOCS", name, Stamp(text.length.toLong(), mtime), base, tried, "Ann's phone", { okio.Buffer().writeUtf8(text) })

    @Test
    fun anEditNeverReplacesWhatSomeoneElseWrote() = runBlocking {
        val f = File(server.lib, "DOCS/note.txt")
        write(f, "one")
        val base = api.look("DOCS/note.txt")!!.stamp
        assertEquals(f.lastModified(), base.mtime)
        val two = edit("two", 1_700_000_001_234, base)
        assertEquals("two", f.readText())
        assertEquals(1_700_000_001_234, two.mtime)
        // the answer got lost: the same edit again is recognized, and one made from it goes over it
        assertEquals("DOCS/note.txt", edit("two", 1_700_000_001_234, base).path)
        assertEquals("DOCS/note.txt", edit("three", 1_700_000_002_000, base, tried = Stamp(3, 1_700_000_001_234)).path)
        assertEquals("three", f.readText())
        // changed there meanwhile: both stay
        write(f, "an hour of work")
        assertEquals("DOCS/note (from Ann's phone).txt", edit("mine", 1_700_000_003_000, base).path)
        assertEquals("DOCS/note (from Ann's phone 2).txt", edit("mine too", 1_700_000_004_000, base).path)
        assertEquals("DOCS/note (from Ann's phone).txt", edit("mine", 1_700_000_003_000, base).path)
        assertEquals("an hour of work", f.readText())
        // a new file finds someone else's there; a deleted one comes back
        assertEquals("DOCS/note (from Ann's phone 3).txt", edit("new", 1_700_000_005_000, null).path)
        f.delete()
        assertEquals("DOCS/note.txt", edit("back", 1_700_000_006_000, base).path)
        assertEquals("back", f.readText())
    }

    @Test
    fun copiesAreNamedAsTheComputerDriveDoes() {
        assertEquals("report (from Laptop).docx", Uploader.fromName("report.docx", "Laptop"))
        assertEquals("report (from Laptop 2).docx", Uploader.fromName("report.docx", "Laptop", 2))
        assertEquals(".bashrc (from a-b)", Uploader.fromName(".bashrc", "a/b"))
        assertEquals("README (from another device)", Uploader.fromName("README", ""))
        assertEquals(255, Uploader.fromName("x".repeat(255), "Laptop").length)
    }

    @Test
    fun globMatchesLikeTheServer() {
        assertTrue(SyncEngine.excluded("a/._foo/b", listOf("._*")))
        assertTrue(SyncEngine.excluded("Thumbs.DB", listOf("thumbs.db")))
        assertTrue(SyncEngine.excluded("x/.Trash-1000/y", listOf(".Trash-*")))
        assertFalse(SyncEngine.excluded("photos/img.jpg", SyncEngine.DEFAULT_EXCLUDES))
        assertTrue(SyncEngine.excluded("a/.burrow-part-x", SyncEngine.DEFAULT_EXCLUDES))
    }
}
