package io.github.xattribution.burrow.work

import android.content.Context
import android.net.Uri
import android.provider.OpenableColumns
import io.github.xattribution.burrow.core.Stamp
import io.github.xattribution.burrow.core.UploadDone
import io.github.xattribution.burrow.core.Uploader
import io.github.xattribution.burrow.core.db.BurrowDb
import io.github.xattribution.burrow.core.db.Transfer
import okio.source
import java.io.File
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

/** A file waiting to be sent, and what it is called. */
class Staged(val uri: Uri, val name: String)

/**
 * Files that are only in this app until a device has them: what other apps shared, and
 * edits they made through the system picker. Each lies in a folder of its own, always
 * under the same name, because names come from other apps and other devices. They
 * outlive the app, a reboot and a device that sleeps for a week, and go when they have
 * arrived or the person throws them away.
 */
class Outbox(private val context: Context, private val db: () -> BurrowDb, private val kick: () -> Unit) {
    private val dir = File(context.filesDir, "outbox")
    private val old = File(context.cacheDir, "outbox") // where earlier versions kept them
    private val q get() = db().transferQueries
    private val drafts = mutableMapOf<DocAt, Draft>()
    private var sending = 0L

    /** The version each app last saw of a document: what it writes next builds on that one. */
    private val seen = object : LinkedHashMap<Pair<Int, DocAt>, Stamp>(64, 0.75f, true) {
        override fun removeEldestEntry(eldest: MutableMap.MutableEntry<Pair<Int, DocAt>, Stamp>?) = size > 500
    }

    /** Runs once, before anything new is put here. */
    private val swept by lazy { sweep() }

    /** A document other apps are writing right now; several share one file, as they would on the device. */
    class Draft internal constructor(internal val id: Long, val file: File, internal val after: Long?) {
        internal var writers = 1
        internal var broken = false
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
        for (t in q.edits().executeAsList().filter { it.state == "writing" }) {
            val f = own(t.local_uri)
            if (f == null || !changed(f, t.seed)) q.remove(t.id)
            else q.edited(t.local_uri, f.length(), f.lastModified(), "failed", "Burrow stopped while this file was being written, so it may be incomplete.", now(), t.id)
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
            val f = File(uri.path.orEmpty()).canonicalFile
            if (f.startsWith(context.dataDir.canonicalFile)) throw SecurityException("That file belongs to Burrow itself.")
        }
        var name = if (uri.scheme == "file") uri.lastPathSegment.orEmpty() else ""
        cr.query(uri, arrayOf(OpenableColumns.DISPLAY_NAME), null, null, null)?.use { c -> if (c.moveToFirst() && !c.isNull(0)) name = c.getString(0) }
        return stage(name.ifEmpty { "shared-${System.currentTimeMillis()}" }) { out ->
            (cr.openInputStream(uri) ?: throw FileNotFoundException("The app that shared it didn't open it.")).use { it.copyTo(out) }
        }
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

    fun pending(): Map<DocAt, Pair<Transfer, File>> = q.edits().executeAsList().filter { it.state != "writing" }
        .mapNotNull { t -> own(t.local_uri)?.takeIf { it.exists() }?.let { t.at to (t to it) } }.toMap()

    /** App [who] has read [version] of [at]. */
    fun saw(who: Int, at: DocAt, version: Stamp) = synchronized(this) { seen[who to at] = version }

    /**
     * A file for another app to change [at] in. An edit that is still here is carried on.
     * Otherwise it starts from the device: [fetch] fills the file and says which version it
     * got, or, when the app empties it first, [current] says which one is there.
     */
    fun open(at: DocAt, empty: Boolean, who: Int, current: () -> Stamp, fetch: (File) -> Stamp): Draft {
        synchronized(this) { carryOn(at, empty) }?.let { return it }
        val f = create()
        try {
            // an app that read the file an hour ago and now writes all of it knows only the version it read
            val base = if (empty) current().let { cur -> f.createNewFile(); synchronized(this) { seen[who to at] } ?: cur } else fetch(f)
            return synchronized(this) {
                carryOn(at, empty)?.also { f.parentFile?.deleteRecursively() } ?: draft(at, f, base, if (empty) "" else hash(f), null)
            }
        } catch (e: Exception) {
            f.parentFile?.deleteRecursively()
            throw e
        }
    }

    private fun carryOn(at: DocAt, empty: Boolean): Draft? {
        drafts[at]?.let { it.writers++; return it }
        val (t, from) = pending(at) ?: return null
        val f = create()
        if (empty) f.createNewFile() else from.copyTo(f)
        return draft(at, f, t.stamp, if (empty) "" else hash(f), t.id)
    }

    private fun draft(at: DocAt, f: File, base: Stamp, seed: String, after: Long?): Draft {
        val id = q.transactionWithResult {
            q.draft(Uri.fromFile(f).toString(), placed(at.place, at.dir), at.name, base.size, base.mtime, seed, now(), now())
            q.lastId().executeAsOne()
        }
        return Draft(id, f, after).also { drafts[at] = it }
    }

    /** App [who] is done with [d]; [broken] when it went away without closing the file. */
    fun close(d: Draft, who: Int, broken: Boolean) {
        synchronized(this) {
            d.broken = d.broken || broken
            if (--d.writers > 0) return
            drafts.values.remove(d)
            val row = q.byId(d.id).executeAsOneOrNull()
            // emptied and left at that counts, unless the app died before it wrote anything
            val emptied = row != null && row.seed.isEmpty() && !d.broken && row.base_size != 0L
            if (row == null || !(emptied || changed(d.file, row.seed))) {
                q.remove(d.id)
                d.file.parentFile?.deleteRecursively()
                return
            }
            runCatching { FileOutputStream(d.file, true).use { it.fd.sync() } }
            val uri = row.local_uri
            val stamp = Stamp(d.file.length(), d.file.lastModified())
            if (d.broken) {
                q.edited(uri, stamp.size, stamp.mtime, "failed", "The app that was changing this file stopped before it was done, so it may be incomplete.", now(), d.id)
            } else {
                seen[who to row.at] = stamp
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
        }
        kick()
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
    fun sendingOver(t: Transfer, from: Stamp?) = (from ?: t.base).let { q.tried(it?.size ?: -1, it?.mtime ?: -1, t.size, t.mtime, t.id) }

    /** The person threw [t] away while it was being sent. */
    fun gone(t: Transfer) = q.byId(t.id).executeAsOneOrNull() == null

    /** The device has [t], as [done]. */
    fun arrived(t: Transfer, done: UploadDone) = synchronized(this) {
        val name = done.path.substringAfterLast('/').ifEmpty { t.name }
        val theirs = Stamp(done.size, done.mtime)
        seen.entries.filter { it.key.second == t.at && it.value == t.stamp }.forEach { it.setValue(theirs) }
        // whatever was made from this version goes on from the one the device has, under the name it has there
        for (e in q.edits().executeAsList().filter { it.at == t.at }) {
            val newer = e.id == t.id && e.local_uri != t.local_uri
            if (newer || (e.id != t.id && e.base == t.stamp)) {
                q.rebase(name, theirs.size, theirs.mtime, e.id)
                if (name != t.name) drafts.values.removeAll { it.id == e.id }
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
        q.again(now(), id)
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
        for (t in q.edits().executeAsList()) {
            val at = t.at.takeIf { it.place == place && within(it.path, from) } ?: continue
            val now = DocAt(place, to + at.path.removePrefix(from))
            q.place(placed(place, now.dir), now.name, t.id)
            drafts.remove(at)?.let { drafts[now] = it }
        }
    }

    /** [path] was deleted on its device: so are the edits of it. */
    fun deleted(place: String, path: String) = synchronized(this) {
        forget(place, path)
        for (t in q.edits().executeAsList()) if (t.state != "writing" && t.at.place == place && within(t.at.path, path)) discard(t.id)
    }

    /** What apps saw at [path] says nothing about the file that is there now. */
    fun forget(place: String, path: String) = synchronized(this) { seen.keys.removeAll { it.second.place == place && within(it.second.path, path) }; Unit }

    private fun within(p: String, top: String) = p == top || p.startsWith("$top/")

    private companion object {
        const val FILE = "file"
    }
}
