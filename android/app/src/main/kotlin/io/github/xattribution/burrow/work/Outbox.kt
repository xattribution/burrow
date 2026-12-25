package io.github.xattribution.burrow.work

import android.content.Context
import android.net.Uri
import android.os.Environment
import android.os.FileObserver
import android.os.ParcelFileDescriptor
import android.provider.OpenableColumns
import io.github.xattribution.burrow.BuildConfig
import io.github.xattribution.burrow.core.Stamp
import io.github.xattribution.burrow.core.UploadDone
import io.github.xattribution.burrow.core.Uploader
import io.github.xattribution.burrow.core.db.BurrowDb
import io.github.xattribution.burrow.core.db.Transfer
import io.github.xattribution.burrow.data.Place
import io.github.xattribution.burrow.data.sameBurrow
import okio.source
import java.io.File
import java.io.FileInputStream
import java.io.FileNotFoundException
import java.io.FileOutputStream
import java.io.IOException
import java.util.UUID

/** A file on a device: the place and its path there. */
data class DocAt(val place: String, val path: String) {
    val dir get() = path.substringBeforeLast('/', "")
    val name get() = path.substringAfterLast('/')
}

/** Where an edit or an upload belongs. */
val Transfer.at: DocAt get() = unplace(remote_dir).let { (p, dir) -> DocAt(p, if (dir.isEmpty()) name else "$dir/$name") }
val Transfer.stamp get() = Stamp(size, mtime)
val Transfer.base get() = if (base_size < 0) null else Stamp(base_size, base_mtime)
val Transfer.tried get() = if (tried_size < 0) null else Stamp(tried_size, tried_mtime)

/** The places it takes a file from or to. */
val Transfer.places get() = listOfNotNull(unplace(remote_dir).first, if (direction == "copy" || direction == "move") unplace(local_uri).first else null)

/** Stops sending a file that was thrown away, renamed or moved meanwhile. */
class Dropped : Exception()

/** A file waiting to be sent, and what it is called. */
class Staged(val uri: Uri, val name: String)

/**
 * Files that are only in this app until a device has them: what other apps shared, and
 * edits they made through the system picker. Each lies in a folder of its own, always
 * under the same name, because names come from other apps and other devices. They
 * outlive the app, a reboot and a device that sleeps for a week, and go when they have
 * arrived or the person throws them away.
 */
class Outbox(private val context: Context, private val db: () -> BurrowDb, private val mark: () -> String = { "" }, private val kick: () -> Unit) {
    private val dir = File(context.filesDir, "outbox")
    private val old = File(context.cacheDir, "outbox") // where earlier versions kept them
    private val q get() = db().transferQueries
    private val drafts = mutableMapOf<DocAt, Draft>()
    private var sending = 0L
    private val changing = mutableListOf<DocAt>()

    /** Runs once, before anything new is put here. */
    private val swept by lazy { sweep() }

    /** A document other apps are writing right now; several share one file, as they would on the device. */
    class Draft internal constructor(internal val id: Long, val file: File, internal val after: Long?) {
        internal var writers = 1
        internal var broken = false
        internal var finished = false

        // an app can keep the bare descriptor and write on after Android said it let go of it;
        // then only the file itself tells when everyone who opened it has closed it
        internal var opened = 1
        internal var closed = 0
        internal var detached = false
        internal var watch: FileObserver? = null
    }

    // ---- files ----

    /** Picks up after the last run of the app. */
    fun start() = swept

    private fun create(): File {
        swept
        val d = File(dir, UUID.randomUUID().toString())
        if (!d.mkdirs()) throw IOException("There is no room for it on this phone.")
        return File(d, FILE)
    }

    /** The file at [uri] if it is one of the outbox's own; nothing else is ever sent as an edit or deleted. */
    fun own(uri: String): File? {
        val u = Uri.parse(uri)
        if (u.scheme != "file") return null
        val f = File(u.path ?: return null).canonicalFile
        return f.takeIf { it.parentFile?.parentFile.let { p -> p != null && (p == dir.canonicalFile || p == old.canonicalFile) } }
    }

    private fun drop(uri: String) {
        own(uri)?.parentFile?.deleteRecursively()
    }

    private fun sweep() {
        q.trimSeen()
        // a queue from before didn't say which Burrow it was for: the one it was made with
        val now = mark()
        if (now.isNotEmpty()) (q.waiting().executeAsList() + q.kept().executeAsList()).filter { it.burrow.isEmpty() }.forEach { q.setBurrow(now, it.id) }
        for (t in q.edits().executeAsList().filter { it.state == "writing" }) {
            val f = own(t.local_uri)
            if (f == null || !changed(f, t.seed)) q.remove(t.id)
            else q.broke(f.length(), f.lastModified(), "${BuildConfig.APP_NAME} stopped while this file was being written, so it may be incomplete.", now(), t.id)
        }
        val used = (q.waiting().executeAsList() + q.kept().executeAsList()).mapNotNull { own(it.local_uri)?.parentFile }.toSet()
        dir.canonicalFile.listFiles()?.filter { it !in used }?.forEach { it.deleteRecursively() }
        val week = System.currentTimeMillis() - 7 * 86_400_000L
        old.canonicalFile.listFiles()?.filter { it !in used && it.lastModified() < week }?.forEach { it.deleteRecursively() }
    }

    /** Whether an app that had [f] open left something else in it. */
    private fun changed(f: File, seed: String) = f.exists() && if (seed.isEmpty()) f.length() > 0 else hash(f) != seed

    private fun hash(f: File) = Uploader.sha256 { f.source() }

    private fun now() = System.currentTimeMillis() / 1000

    /**
     * Copies a file another app handed over (share sheet, drag and drop): the access that
     * came with it ends when this app's screen closes, but sending it may take longer.
     */
    fun stage(uri: Uri): Staged {
        val cr = context.contentResolver
        if (uri.scheme == "file") {
            // opened as Burrow, so another app could name Burrow's own files, and by more than one path
            val f = File(uri.path.orEmpty()).canonicalFile
            if (!shared(f)) throw SecurityException("${BuildConfig.APP_NAME} only takes files from the phone's shared storage that way.")
            return stage(f.name) { out -> FileInputStream(f).use { it.copyTo(out) } }
        }
        var name = ""
        cr.query(uri, arrayOf(OpenableColumns.DISPLAY_NAME), null, null, null)?.use { c -> if (c.moveToFirst() && !c.isNull(0)) name = c.getString(0) }
        return stage(name.ifEmpty { "shared-${System.currentTimeMillis()}" }) { out ->
            (cr.openInputStream(uri) ?: throw FileNotFoundException("The app that shared it didn't open it.")).use { it.copyTo(out) }
        }
    }

    /** Whether [f] is where every app keeps files for the others, and not in Burrow's own corner of it. */
    private fun shared(f: File): Boolean {
        val top = listOf(Environment.getExternalStorageDirectory().canonicalFile, File("/storage"))
        return top.any { f.startsWith(it) } && !f.startsWith(context.dataDir.canonicalFile) && !f.path.contains("/${context.packageName}/", ignoreCase = true)
    }

    fun stage(name: String, write: (FileOutputStream) -> Unit): Staged {
        val f = create()
        try {
            FileOutputStream(f).use { write(it); it.fd.sync() }
        } catch (e: Exception) {
            f.parentFile?.deleteRecursively()
            throw e
        }
        return Staged(Uri.fromFile(f), name.replace('/', '_'))
    }

    // ---- edits ----

    /** The newest edit of [at] that the device doesn't have yet, and its file. */
    fun pending(at: DocAt): Pair<Transfer, File>? = pending()[at]

    fun pending(): Map<DocAt, Pair<Transfer, File>> = edits().filter { it.state != "writing" && it.incomplete == 0L }
        .mapNotNull { t -> own(t.local_uri)?.takeIf { it.exists() }?.let { t.at to (t to it) } }.toMap()

    private fun edits() = q.edits().executeAsList().filter(::meantForHere)

    /** Whether 'home' is still the Burrow it was when [t] was queued. */
    fun meantForHere(t: Transfer) = Place.HOME !in t.places || sameBurrow(t.burrow, mark())

    /** App [who] has read [version] of [at]. */
    fun saw(who: Int, at: DocAt, version: Stamp) {
        q.saw(who.toLong(), at.place, at.path, version.size, version.mtime, System.currentTimeMillis())
    }

    private fun seen(who: Int, at: DocAt) = q.seenBy(who.toLong(), at.place, at.path).executeAsOneOrNull()?.let { Stamp(it.size, it.mtime) }

    /**
     * A file for another app to change [at] in. An edit that is still here is carried on.
     * Otherwise it starts from the device: [fetch] fills the file and says which version it
     * got, or, when the app empties it first, [current] says which one is there.
     */
    fun open(at: DocAt, empty: Boolean, who: Int, current: () -> Stamp, fetch: (File) -> Stamp): Draft {
        synchronized(this) { carryOn(at, empty, who) }?.let { return it }
        val f = create()
        try {
            // an app that read the file an hour ago and now writes all of it knows only the version it read;
            // one that never read it means to replace whatever is there
            val base = if (empty) current().let { cur -> f.createNewFile(); seen(who, at) ?: cur } else fetch(f)
            return synchronized(this) {
                carryOn(at, empty, who)?.also { f.parentFile?.deleteRecursively() } ?: draft(at, f, who, base, if (empty) "" else hash(f), null)
            }
        } catch (e: Exception) {
            f.parentFile?.deleteRecursively()
            throw e
        }
    }

    private fun carryOn(at: DocAt, empty: Boolean, who: Int): Draft? {
        drafts[at]?.let { it.writers++; it.opened++; return it }
        val (t, from) = pending(at) ?: return null
        val f = create()
        if (empty) f.createNewFile() else from.copyTo(f)
        return draft(at, f, who, t.stamp, if (empty) "" else hash(f), t.id)
    }

    private fun draft(at: DocAt, f: File, who: Int, base: Stamp, seed: String, after: Long?): Draft {
        val id = q.transactionWithResult {
            q.draft(Uri.fromFile(f).toString(), placed(at.place, at.dir), at.name, base.size, base.mtime, seed, mark(), now(), now())
            q.lastId().executeAsOne()
        }
        val d = Draft(id, f, after)
        d.watch = object : FileObserver(f, CLOSE_WRITE) {
            override fun onEvent(event: Int, path: String?) {
                if (event and CLOSE_WRITE != 0) closedFor(d, who)
            }
        }.also { w -> runCatching { w.startWatching() } }
        drafts[at] = d
        return d
    }

    /**
     * App [who] is done with [d], or went away without closing the file when [err] says so.
     * One that took the bare descriptor is not done: it writes on, out of Android's sight.
     */
    fun close(d: Draft, who: Int, err: IOException?) {
        synchronized(this) {
            if (err is ParcelFileDescriptor.FileDescriptorDetachedException) d.detached = true
            else if (err != null) d.broken = true
            d.writers--
            if (!finish(d, who)) return
        }
        kick()
    }

    /** The file of [d] couldn't even be opened for app [who]. */
    fun abandon(d: Draft, who: Int) {
        synchronized(this) { d.opened-- }
        close(d, who, IOException("not opened"))
    }

    /** Someone who had the file of [d] open for writing has closed it. */
    internal fun closedFor(d: Draft, who: Int) {
        synchronized(this) {
            d.closed++
            if (!d.detached || !finish(d, who)) return
        }
        kick()
    }

    /** Queues [d] once everyone is done with it; true when there is something new to send. */
    private fun finish(d: Draft, who: Int): Boolean {
        if (d.finished || d.writers > 0 || (d.detached && d.closed < d.opened)) return false
        d.finished = true
        drafts.values.remove(d)
        d.watch?.stopWatching()
        val row = q.byId(d.id).executeAsOneOrNull()
        // emptied and left at that counts, unless the app died before it wrote anything
        val emptied = row != null && row.seed.isEmpty() && !d.broken && row.base_size != 0L
        if (row == null || !(emptied || changed(d.file, row.seed))) {
            q.remove(d.id)
            d.file.parentFile?.deleteRecursively()
            return false
        }
        runCatching { FileOutputStream(d.file, true).use { it.fd.sync() } }
        val uri = row.local_uri
        val stamp = Stamp(d.file.length(), d.file.lastModified())
        if (d.broken) {
            q.broke(stamp.size, stamp.mtime, "The app that was changing this file stopped before it was done, so it may be incomplete.", now(), d.id)
        } else {
            saw(who, row.at, stamp)
            val before = d.after?.let { q.byId(it).executeAsOneOrNull() }?.takeIf { it.state in listOf("queued", "running", "failed") }
            if (before == null) q.edited(uri, stamp.size, stamp.mtime, "queued", "", now(), d.id)
            else {
                // takes the place of the edit it was made from, which may be on its way right now
                q.transaction {
                    q.remove(d.id)
                    q.edited(uri, stamp.size, stamp.mtime, "queued", "", now(), before.id)
                }
                if (before.id != sending) drop(before.local_uri)
            }
        }
        return true
    }

    // ---- sending ----

    /** The worker starts on [id]; null when it isn't waiting any more. */
    fun begin(id: Long): Transfer? = synchronized(this) {
        q.byId(id).executeAsOneOrNull()?.takeIf { it.state == "queued" || it.state == "running" }?.also {
            sending = id
        }
    }

    /**
     * [t] is about to be sent over [from]. If the answer gets lost, this is how it is
     * recognized there. Nothing there now says nothing about later, so then the version
     * it was made from stays noted.
     */
    fun sendingOver(t: Transfer, from: Stamp?) = synchronized(this) {
        goesOn(t)
        (from ?: t.base).let { q.tried(it?.size ?: -1, it?.mtime ?: -1, t.size, t.mtime, t.id) }
        Unit
    }

    /** [sent] bytes of [t] are there, in upload [uploadId]. */
    fun progress(t: Transfer, sent: Long, uploadId: String) = synchronized(this) {
        goesOn(t)
        q.progress(sent, uploadId, now(), t.id, t.local_uri)
        Unit
    }

    /**
     * Whether sending [t] still makes sense. Under a name that was changed meanwhile, the file
     * looks deleted on the device, and the edit would bring the old name back.
     */
    private fun goesOn(t: Transfer) {
        val at = q.byId(t.id).executeAsOneOrNull()?.at
        if (at != t.at || changing.any { it.place == at.place && within(at.path, it.path) }) throw Dropped()
    }

    /** Sending [t] was stopped by [Dropped]: it starts again under its new name, if it is still wanted. */
    fun dropped(t: Transfer) = synchronized(this) {
        // the rename isn't through yet: give it a moment
        if (q.byId(t.id).executeAsOneOrNull()?.at == t.at) q.later("", t.tries, now() + 5, now(), t.id, t.local_uri)
        Unit
    }

    /** Runs [change], which renames or deletes [path] on its device; no edit of it is sent meanwhile. */
    suspend fun <T> changing(place: String, path: String, change: suspend () -> T): T {
        val at = DocAt(place, path)
        synchronized(this) { changing += at }
        try {
            return change()
        } finally {
            synchronized(this) { changing -= at }
        }
    }

    /** The device has [t], as [done]. */
    fun arrived(t: Transfer, done: UploadDone) = synchronized(this) {
        // renamed since: what is waiting goes there, whatever this one was called
        val at = q.byId(t.id).executeAsOneOrNull()?.at ?: t.at
        val name = if (at == t.at) done.path.substringAfterLast('/').ifEmpty { t.name } else at.name
        val theirs = Stamp(done.size, done.mtime)
        q.seenAs(theirs.size, theirs.mtime, t.at.place, t.at.path, t.size, t.mtime)
        // whatever was made from this version goes on from the one the device has, under the name it has there
        for (e in edits().filter { it.at == at }) {
            val newer = e.id == t.id && e.local_uri != t.local_uri
            if (newer || (e.id != t.id && e.base == t.stamp)) {
                q.rebase(name, theirs.size, theirs.mtime, e.id)
                if (name != at.name) drafts.values.removeAll { it.id == e.id }
            }
        }
        q.finish("done", done.path, t.size, now(), t.id, t.local_uri)
    }

    /** The worker is done with [t] for now. */
    fun end(t: Transfer) = synchronized(this) {
        sending = 0
        val row = q.byId(t.id).executeAsOneOrNull()
        if (row == null || row.state == "done" || row.local_uri != t.local_uri) drop(t.local_uri)
    }

    // ---- what the person does ----

    fun retry(id: Long) {
        synchronized(this) {
            val t = q.byId(id).executeAsOneOrNull() ?: return
            val f = own(t.local_uri)?.takeIf { it.exists() && id != sending }
            // an app that stopped halfway for Android may have written on
            if (f != null && Stamp(f.length(), f.lastModified()) != t.stamp) q.edited(t.local_uri, f.length(), f.lastModified(), "queued", "", now(), id)
            else q.again(now(), id)
        }
        kick()
    }

    /** Forgets [id]; with [uri], only while that is still its newest version. */
    fun discard(id: Long, uri: String? = null) {
        synchronized(this) {
            val t = q.byId(id).executeAsOneOrNull()?.takeIf { uri == null || it.local_uri == uri } ?: return
            q.remove(id)
            // an app may be changing it further: that builds on what the device has
            for (d in drafts.values.filter { it.after == id }) q.byId(d.id).executeAsOneOrNull()?.let { q.rebase(it.name, t.base_size, t.base_mtime, d.id) }
            if (id != sending) drop(t.local_uri)
        }
        kick()
    }

    /** [from] has another name on its device now, or is in another folder there; so are edits of it and of what is in it. */
    fun moved(place: String, from: String, to: String) = synchronized(this) {
        forget(place, from)
        forget(place, to)
        for (t in edits()) {
            val at = t.at.takeIf { it.place == place && within(it.path, from) } ?: continue
            val now = DocAt(place, to + at.path.removePrefix(from))
            q.place(placed(place, now.dir), now.name, t.id)
            drafts.remove(at)?.let { drafts[now] = it }
        }
    }

    /** [path] was deleted on its device: so are the edits of it, but not what an app left half written. */
    fun deleted(place: String, path: String) = synchronized(this) {
        forget(place, path)
        for (t in edits()) if (t.state != "writing" && t.incomplete == 0L && t.at.place == place && within(t.at.path, path)) discard(t.id)
    }

    /** What apps saw at [path] says nothing about the file that is there now. */
    fun forget(place: String, path: String) = q.forget(place, path)

    private fun within(p: String, top: String) = p == top || p.startsWith("$top/")

    private companion object {
        const val FILE = "file"
    }
}
