package io.github.xattribution.burrow.data

import android.content.Context
import android.content.res.AssetFileDescriptor
import android.database.Cursor
import android.database.MatrixCursor
import android.graphics.Point
import android.net.Uri
import android.os.Binder
import android.os.Bundle
import android.os.CancellationSignal
import android.os.Handler
import android.os.HandlerThread
import android.os.Looper
import android.os.ParcelFileDescriptor
import android.os.storage.StorageManager
import android.provider.DocumentsContract
import android.provider.DocumentsContract.Document
import android.provider.DocumentsContract.Root
import android.provider.DocumentsProvider
import android.util.Log
import android.webkit.MimeTypeMap
import io.github.xattribution.burrow.AppGraph
import io.github.xattribution.burrow.BurrowApp
import io.github.xattribution.burrow.R
import io.github.xattribution.burrow.core.AccountPhase
import io.github.xattribution.burrow.core.Entry
import io.github.xattribution.burrow.core.Listing
import io.github.xattribution.burrow.ui.common.friendly
import io.github.xattribution.burrow.ui.common.seenText
import io.github.xattribution.burrow.work.DocAt
import io.github.xattribution.burrow.work.Outbox
import io.github.xattribution.burrow.work.Transfers
import io.github.xattribution.burrow.work.stamp
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.TimeoutCancellationException
import kotlinx.coroutines.async
import kotlinx.coroutines.awaitAll
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.flow.map
import kotlinx.coroutines.launch
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.sync.Semaphore
import kotlinx.coroutines.sync.withPermit
import kotlinx.coroutines.withTimeout
import kotlinx.coroutines.withTimeoutOrNull
import okio.Buffer
import okio.buffer
import okio.sink
import java.io.FileNotFoundException
import java.util.Collections
import java.util.concurrent.ConcurrentHashMap

/**
 * Burrow in Android's own Files app and in every app's "open file" picker: one root,
 * a folder for each device below it. A folder shows what was last seen there at once
 * and is read again behind it, so a slow or sleeping device never freezes another app.
 * Files stream straight from the device and can be read at any offset.
 */
class BurrowDocuments : DocumentsProvider() {
    override fun onCreate() = true

    /** The app's pieces. A question can arrive while the app is still starting. */
    private fun graph(): AppGraph {
        val app = context?.applicationContext as? BurrowApp
        repeat(100) {
            app?.graphOrNull?.let { return it }
            if (onMain()) throw FileNotFoundException("Burrow is starting")
            Thread.sleep(50)
        }
        throw FileNotFoundException("Burrow is starting")
    }

    private fun onMain() = Looper.myLooper() == Looper.getMainLooper()

    /** Waits for [block], at most [ms]. Never on the main thread, whoever asks. */
    private fun <T> wait(ms: Long, block: suspend () -> T): T {
        check(!onMain()) { "Burrow can't be asked for this on the main thread." }
        return runBlocking {
            try {
                withTimeout(ms) { block() }
            } catch (e: TimeoutCancellationException) {
                throw FileNotFoundException("That device took too long to answer.")
            }
        }
    }

    private fun docs(): Documents = graph().documents.also { d -> if (!onMain()) runBlocking { withTimeoutOrNull(5_000) { d.places.ready() } } }

    // ---- looking ----

    override fun queryRoots(projection: Array<out String>?): Cursor {
        val c = MatrixCursor(projection ?: ROOT_COLUMNS)
        val d = docs()
        if (d.burrows().isEmpty()) return c // signed out: Burrow isn't listed at all
        c.newRow().apply {
            add(Root.COLUMN_ROOT_ID, ROOT)
            add(Root.COLUMN_DOCUMENT_ID, Documents.TOP)
            add(Root.COLUMN_TITLE, "Burrow")
            add(Root.COLUMN_SUMMARY, d.summary())
            add(Root.COLUMN_ICON, R.mipmap.ic_launcher)
            add(Root.COLUMN_MIME_TYPES, "*/*")
            add(Root.COLUMN_FLAGS, Root.FLAG_SUPPORTS_CREATE or Root.FLAG_SUPPORTS_IS_CHILD or Root.FLAG_SUPPORTS_SEARCH)
        }
        return c
    }

    override fun queryChildDocuments(parentDocumentId: String, projection: Array<out String>?, sortOrder: String?): Cursor {
        val d = docs()
        val c = Rows(projection ?: DOC_COLUMNS)
        c.setNotificationUri(context!!.contentResolver, d.childrenUri(parentDocumentId))
        if (parentDocumentId == Documents.TOP) {
            d.burrows().forEach { c.addPlace(it) }
            return c
        }
        val at = DocId.parse(parentDocumentId) ?: throw FileNotFoundException(parentDocumentId)
        d.place(at)
        val seen = d.listing(at) // starts reading it again when what it has is old
        seen.listing?.let { l -> l.entries.forEach { c.addEntry(at.place, it, l.canWrite, d) } }
        c.extras = Bundle().apply {
            if (seen.loading) putBoolean(DocumentsContract.EXTRA_LOADING, true)
            seen.error?.let { putString(DocumentsContract.EXTRA_ERROR, it) }
        }
        return c
    }

    override fun queryDocument(documentId: String, projection: Array<out String>?): Cursor {
        val d = docs()
        val c = Rows(projection ?: DOC_COLUMNS)
        if (documentId == Documents.TOP) {
            c.newRow().add(Document.COLUMN_DOCUMENT_ID, documentId).add(Document.COLUMN_DISPLAY_NAME, "Burrow").add(Document.COLUMN_MIME_TYPE, Document.MIME_TYPE_DIR).add(Document.COLUMN_FLAGS, 0)
            return c
        }
        val at = DocId.parse(documentId) ?: throw FileNotFoundException(documentId)
        val place = d.place(at)
        if (at.path.isEmpty()) {
            c.addPlace(place)
            return c
        }
        val parent = d.known(at.parent())?.listing
        val e = parent?.entries?.firstOrNull { it.path == at.path } ?: d.outbox.pending(at.doc)?.let { (t, _) -> entryOf(at.path, at.name, false, t.size, t.mtime / 1000) } ?: if (onMain()) throw FileNotFoundException(documentId) else reading { wait(10_000) { d.fs(at).stat(at.path) } }
        // whether something can be made in a folder is known once the folder itself was read
        if (e.dir && d.known(at) == null && !onMain()) runCatching { wait(10_000) { d.read(at) } }
        c.addEntry(at.place, e, parent?.canWrite ?: d.known(at)?.listing?.canWrite ?: false, d)
        return c
    }

    override fun querySearchDocuments(rootId: String, query: String, projection: Array<out String>?): Cursor {
        val d = docs()
        val c = Rows(projection ?: DOC_COLUMNS)
        val found = wait(15_000) {
            d.burrows().map { p ->
                d.scope.async {
                    // a device that is asleep is left out, not waited for
                    p to runCatching { withTimeoutOrNull(8_000) { d.places.conn(p.id)!!.use { it.search(query, limit = 100) } }?.entries }.getOrNull().orEmpty()
                }
            }.awaitAll()
        }
        for ((p, es) in found) es.forEach { c.addEntry(p.id, it, canWrite = false, d) }
        return c
    }

    override fun isChildDocument(parentDocumentId: String, documentId: String): Boolean {
        if (parentDocumentId == Documents.TOP) return true
        val p = DocId.parse(parentDocumentId) ?: return false
        val c = DocId.parse(documentId) ?: return false
        return p.place == c.place && (p.path.isEmpty() || c.path == p.path || c.path.startsWith(p.path + "/"))
    }

    // ---- opening ----

    override fun openDocument(documentId: String, mode: String, signal: CancellationSignal?): ParcelFileDescriptor {
        val d = docs()
        val at = file(documentId)
        val fs = d.fs(at)
        val box = d.outbox
        val who = Binder.getCallingUid()
        fun look() = reading { wait(15_000) { (fs as? BurrowFs)?.conn?.use { it.look(at.path) } ?: throw FileNotFoundException("It isn't there any more.") } }
            .also { if (it.dir) throw FileNotFoundException("${at.name} is a folder") }
        if (mode == "r") {
            // what was changed here and isn't on the device yet is the newest version there is
            box.pending(at.doc)?.let { (t, f) ->
                box.saw(who, at.doc, t.stamp)
                return ParcelFileDescriptor.open(f, ParcelFileDescriptor.MODE_READ_ONLY)
            }
            val e = look()
            box.saw(who, at.doc, e.stamp)
            // a thread of its own, so one slow file doesn't hold up another
            val t = HandlerThread("burrow-doc").apply { start() }
            val sm = context!!.getSystemService(StorageManager::class.java)
            return sm.openProxyFileDescriptor(ParcelFileDescriptor.MODE_READ_ONLY, RemoteFileProvider.Reader(fs, RemoteFileProvider.Remote(at.place, at.path, e.size)) { t.quitSafely() }, Handler(t.looper))
        }
        // written here first and sent when the other app closes it, by the same queue as every other upload
        val draft = reading {
            box.open(at.doc, empty = "t" in mode || mode == "w", who, current = { look().stamp }) { f ->
                var e = look()
                for (i in 1..3) {
                    if (e.size > EDIT_LIMIT) throw FileNotFoundException("${at.name} is too large to change in place. Copy it to the phone first.")
                    wait(120_000) { fs.open(at.path).use { o -> f.sink().buffer().use { it.writeAll(o.source) } } }
                    // the bytes have to be the ones of the version the edit will be compared with
                    val after = look()
                    if (after.stamp == e.stamp && f.length() == e.size) return@open e.stamp.also { box.saw(who, at.doc, it) }
                    e = after
                }
                throw FileNotFoundException("${at.name} is being changed on that device right now. Try again in a moment.")
            }
        }
        return try {
            ParcelFileDescriptor.open(draft.file, ParcelFileDescriptor.parseMode(mode), Handler(d.closes.looper)) { err -> box.close(draft, who, broken = err != null) }
        } catch (e: Exception) {
            box.close(draft, who, broken = true)
            throw e
        }
    }

    override fun openDocumentThumbnail(documentId: String, sizeHint: Point?, signal: CancellationSignal?): AssetFileDescriptor {
        val d = docs()
        val at = file(documentId)
        val conn = d.places.conn(at.place) ?: throw FileNotFoundException(documentId)
        val jpeg = reading { wait(15_000) { conn.use { it.thumb(at.path) } } } ?: throw FileNotFoundException("no preview")
        val (from, to) = ParcelFileDescriptor.createPipe()
        d.scope.launch { runCatching { ParcelFileDescriptor.AutoCloseOutputStream(to).use { it.write(jpeg) } } }
        return AssetFileDescriptor(from, 0, AssetFileDescriptor.UNKNOWN_LENGTH)
    }

    // ---- changing: only where the device's owner allows it, which the device itself decides ----

    override fun createDocument(parentDocumentId: String, mimeType: String, displayName: String): String {
        val d = docs()
        val at = file(parentDocumentId)
        val fs = d.fs(at)
        val name = displayName.trim().replace('/', '_').ifEmpty { "Untitled" }
        val path = changing {
            wait(30_000) {
                if (mimeType == Document.MIME_TYPE_DIR) {
                    val taken = d.read(at).entries.map { it.name.lowercase() }.toSet()
                    val free = generateSequence(1) { it + 1 }.map { if (it == 1) name else "$name ($it)" }.first { it.lowercase() !in taken }
                    at.child(free).path.also { fs.mkdir(it) }
                } else fs.put(at.path, withExtension(name, mimeType), 0, System.currentTimeMillis(), { Buffer() })
            }
        }
        d.outbox.forget(at.place, path)
        d.changed(at)
        return DocId(at.place, path).toString()
    }

    override fun renameDocument(documentId: String, displayName: String): String {
        val d = docs()
        val at = file(documentId)
        val to = at.parent().child(displayName.trim().replace('/', '_'))
        val np = changing { wait(30_000) { d.fs(at).move(at.path, to.path) } }
        d.outbox.moved(at.place, at.path, np)
        d.changed(at.parent())
        revokeDocumentPermission(documentId)
        return DocId(at.place, np).toString()
    }

    override fun deleteDocument(documentId: String) {
        val d = docs()
        val at = file(documentId)
        changing { wait(30_000) { d.fs(at).delete(at.path) } }
        d.outbox.deleted(at.place, at.path)
        d.changed(at.parent())
        revokeDocumentPermission(documentId)
    }

    override fun moveDocument(sourceDocumentId: String, sourceParentDocumentId: String?, targetParentDocumentId: String): String {
        val d = docs()
        val at = file(sourceDocumentId)
        val to = file(targetParentDocumentId)
        // between devices the other app copies the bytes itself
        if (at.place != to.place) throw UnsupportedOperationException("Moving between devices is a copy.")
        val np = changing { wait(30_000) { d.fs(at).move(at.path, to.child(at.name).path) } }
        d.outbox.moved(at.place, at.path, np)
        d.changed(at.parent())
        d.changed(to)
        revokeDocumentPermission(sourceDocumentId)
        return DocId(at.place, np).toString()
    }

    private fun file(id: String): DocId = DocId.parse(id)?.takeIf { it.path.isNotEmpty() } ?: throw FileNotFoundException("Nothing can be done there.")

    private fun <T> reading(block: () -> T): T = try {
        block()
    } catch (e: FileNotFoundException) {
        throw e
    } catch (e: IllegalStateException) {
        throw e
    } catch (e: Exception) {
        throw FileNotFoundException(friendly(e))
    }

    private fun <T> changing(block: () -> T): T = try {
        block()
    } catch (e: Exception) {
        throw IllegalStateException(friendly(e))
    }

    private fun withExtension(name: String, mime: String): String {
        if (mime == "application/octet-stream" || RemoteFileProvider.mimeOf(name) == mime) return name
        val ext = MimeTypeMap.getSingleton().getExtensionFromMimeType(mime) ?: return name
        return if (name.endsWith(".$ext", ignoreCase = true)) name else "$name.$ext"
    }

    private inner class Rows(private val cols: Array<out String>) : MatrixCursor(cols) {
        private val waiting by lazy { graph().outbox.pending() }

        fun addPlace(p: Place) {
            val asleep = (p as? Place.Device)?.device?.let { seenText(it) }
            newRow().add(Document.COLUMN_DOCUMENT_ID, DocId(p.id, "").toString()).add(Document.COLUMN_DISPLAY_NAME, p.name)
                .add(Document.COLUMN_MIME_TYPE, Document.MIME_TYPE_DIR).add(Document.COLUMN_SUMMARY, asleep).add(Document.COLUMN_FLAGS, 0)
        }

        fun addEntry(place: String, e: Entry, canWrite: Boolean, d: Documents) {
            val id = DocId(place, e.path)
            val edit = waiting[id.doc]?.first
            val mime = if (e.dir) Document.MIME_TYPE_DIR else RemoteFileProvider.mimeOf(e.name)
            var flags = 0
            // the folders a device shares can't be renamed or deleted from afar, only what is in them
            if (canWrite && '/' in e.path) flags = flags or Document.FLAG_SUPPORTS_DELETE or Document.FLAG_SUPPORTS_RENAME or Document.FLAG_SUPPORTS_MOVE
            if (e.dir && (d.known(id)?.listing?.canWrite ?: canWrite)) flags = flags or Document.FLAG_DIR_SUPPORTS_CREATE
            if (!e.dir && canWrite) flags = flags or Document.FLAG_SUPPORTS_WRITE
            if (e.kind == "image" || e.kind == "video") flags = flags or Document.FLAG_SUPPORTS_THUMBNAIL
            newRow().add(Document.COLUMN_DOCUMENT_ID, id.toString()).add(Document.COLUMN_DISPLAY_NAME, e.name).add(Document.COLUMN_MIME_TYPE, mime)
                .add(Document.COLUMN_SIZE, if (e.dir) null else edit?.size ?: e.size).add(Document.COLUMN_LAST_MODIFIED, edit?.mtime ?: if (e.mtime > 0) e.mtime * 1000 else null).add(Document.COLUMN_FLAGS, flags)
        }
    }

    companion object {
        private const val ROOT = "burrow"
        private const val EDIT_LIMIT = 200L shl 20
        private val ROOT_COLUMNS = arrayOf(Root.COLUMN_ROOT_ID, Root.COLUMN_DOCUMENT_ID, Root.COLUMN_TITLE, Root.COLUMN_SUMMARY, Root.COLUMN_ICON, Root.COLUMN_FLAGS, Root.COLUMN_MIME_TYPES)
        private val DOC_COLUMNS = arrayOf(Document.COLUMN_DOCUMENT_ID, Document.COLUMN_DISPLAY_NAME, Document.COLUMN_MIME_TYPE, Document.COLUMN_SIZE, Document.COLUMN_LAST_MODIFIED, Document.COLUMN_SUMMARY, Document.COLUMN_FLAGS)
    }
}

/** A document's id: the place and the path inside it. Ids other apps keep stay valid as long as the file does. */
internal data class DocId(val place: String, val path: String) {
    val name get() = path.substringAfterLast('/')
    val doc get() = DocAt(place, path)
    fun parent() = DocId(place, path.substringBeforeLast('/', ""))
    fun child(n: String) = DocId(place, if (path.isEmpty()) n else "$path/$n")
    override fun toString() = "$place:$path"

    companion object {
        fun parse(s: String): DocId? {
            val i = s.indexOf(':')
            if (i <= 0) return null
            val path = s.substring(i + 1)
            // paths are made here; one that climbs out was made by someone else
            if (path.isNotEmpty() && path.split('/').any { it.isEmpty() || it == "." || it == ".." }) return null
            return DocId(s.substring(0, i), path)
        }
    }
}

/** What [BurrowDocuments] remembers between questions, and who it tells when something changes. */
class Documents(private val app: Context, val places: Places, private val device: DeviceStore, private val email: () -> String, private val transfers: Transfers, val outbox: Outbox, val scope: CoroutineScope) {
    class Seen(val listing: Listing?, val error: String?, val at: Long, val loading: Boolean = false)

    private val seen: MutableMap<String, Seen> = Collections.synchronizedMap(object : LinkedHashMap<String, Seen>(64, 0.75f, true) {
        override fun removeEldestEntry(eldest: MutableMap.MutableEntry<String, Seen>?) = size > 200
    })
    private val reading = ConcurrentHashMap<String, Job>()
    private val slots = Semaphore(4)
    val closes by lazy { HandlerThread("burrow-doc-writes").apply { start() } }
    private val authority = app.packageName + ".documents"

    /** Tells the Files app when devices come and go and when a file that was sent has arrived. */
    fun watch() {
        scope.launch {
            places.list.map { l -> l.filter { it is Place.Device || it is Place.Home || it is Place.Peer }.map { Triple(it.id, it.name, (it as? Place.Device)?.device?.online) } }.distinctUntilChanged().collect {
                val ids = burrows().map { it.id }.toSet()
                synchronized(seen) { seen.keys.removeAll { it.substringBefore(':') !in ids } }
                tell(DocumentsContract.buildRootsUri(authority))
                tell(childrenUri(TOP))
            }
        }
        scope.launch { device.state.map { it == null }.distinctUntilChanged().collect { tell(DocumentsContract.buildRootsUri(authority)) } }
        scope.launch { transfers.landed.collect { (p, dir) -> changed(DocId(p, dir)) } }
    }

    private fun tell(uri: Uri) {
        runCatching { app.contentResolver.notifyChange(uri, null) }.onFailure { Log.w("BurrowDocuments", "notify: ${it.javaClass.simpleName}") }
    }

    fun childrenUri(id: String): Uri = DocumentsContract.buildChildDocumentsUri(authority, id)

    /** The account's devices and the Burrows this phone is paired with; none when signed out. */
    fun burrows(): List<Place> = places.list.value.filter { it is Place.Device || it is Place.Peer || (it is Place.Home && device.current != null) }

    fun summary(): String = email().ifEmpty { burrows().size.let { if (it == 1) "1 device" else "$it devices" } }

    internal fun place(at: DocId): Place = burrows().firstOrNull { it.id == at.place } ?: throw FileNotFoundException("That device isn't connected to this phone any more.")

    internal fun fs(at: DocId): PlaceFs {
        place(at)
        return places.fs(at.place)
    }

    internal fun known(at: DocId): Seen? = seen[at.toString()]

    /** What was last seen in [at], at once; reads it again on the side when that is old. */
    internal fun listing(at: DocId): Seen {
        val s = known(at)
        if (s != null && System.currentTimeMillis() - s.at < FRESH) return s
        load(at)
        return Seen(s?.listing, null, 0, loading = true)
    }

    private fun load(at: DocId) {
        reading.computeIfAbsent(at.toString()) { key ->
            scope.launch {
                try {
                    slots.withPermit { read(at) }
                } catch (e: Exception) {
                    if (e is CancellationException && e !is TimeoutCancellationException) throw e
                    // the rows from before stay, with a line that says why they may be old
                    seen[key] = Seen(known(at)?.listing, if (e is TimeoutCancellationException) "That device took too long to answer." else friendly(e), System.currentTimeMillis())
                } finally {
                    reading.remove(key)
                }
                tell(childrenUri(key))
                // the top of a device lists shared folders; whether files can be put in each is known once it was read
                if (at.path.isEmpty()) known(at)?.listing?.entries.orEmpty().filter { it.dir }.take(12).map { DocId(at.place, it.path) }.filter { known(it) == null }.let { dirs ->
                    if (dirs.isNotEmpty()) {
                        dirs.map { d -> scope.async { runCatching { slots.withPermit { read(d) } } } }.awaitAll()
                        tell(childrenUri(key))
                    }
                }
            }
        }
    }

    internal suspend fun read(at: DocId): Listing = withTimeout(20_000) { fs(at).ls(at.path) }.also { seen[at.toString()] = Seen(it, null, System.currentTimeMillis()) }

    /** Something in [at] changed: whoever shows it reads it again. */
    internal fun changed(at: DocId) {
        synchronized(seen) { seen[at.toString()]?.let { seen[at.toString()] = Seen(it.listing, null, 0) } }
        tell(childrenUri(at.toString()))
    }

    companion object {
        const val TOP = "all"
        private const val FRESH = 15_000L

        /** For [AppGraph]: everything it needs, once. */
        fun of(g: AppGraph) = Documents(g.app, g.places, g.device, { g.account.state.value.let { s -> if (s.phase == AccountPhase.READY) s.email else "" } }, g.transfers, g.outbox, g.scope)
    }
}
