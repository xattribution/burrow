package io.github.xattribution.burrow.work

import android.content.ContentValues
import android.content.Context
import android.content.pm.ServiceInfo
import android.net.Uri
import android.os.Environment
import android.provider.MediaStore
import android.provider.OpenableColumns
import io.github.xattribution.burrow.BuildConfig
import io.github.xattribution.burrow.ui.SERVER
import java.util.concurrent.TimeUnit
import androidx.work.Constraints
import androidx.work.CoroutineWorker
import androidx.work.ExistingWorkPolicy
import androidx.work.ForegroundInfo
import androidx.work.NetworkType
import androidx.work.OneTimeWorkRequestBuilder
import androidx.work.WorkManager
import androidx.work.WorkerParameters
import io.github.xattribution.burrow.AppGraph
import io.github.xattribution.burrow.core.AccountException
import io.github.xattribution.burrow.core.AccountPhase
import io.github.xattribution.burrow.core.ApiException
import io.github.xattribution.burrow.core.ChannelException
import io.github.xattribution.burrow.core.ConnectDownException
import io.github.xattribution.burrow.core.NotPairedException
import io.github.xattribution.burrow.core.UnreachableException
import io.github.xattribution.burrow.core.Uploader
import io.github.xattribution.burrow.core.db.Transfer
import io.github.xattribution.burrow.core.safeName
import io.github.xattribution.burrow.core.db.BurrowDb
import io.github.xattribution.burrow.core.Entry
import io.github.xattribution.burrow.data.BurrowFs
import io.github.xattribution.burrow.data.Link
import io.github.xattribution.burrow.data.Opened
import io.github.xattribution.burrow.data.Place
import io.github.xattribution.burrow.data.PlaceFs
import io.github.xattribution.burrow.data.Places
import io.github.xattribution.burrow.graph
import io.github.xattribution.burrow.ui.KEPT_IN
import io.github.xattribution.burrow.ui.common.friendly
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.launch
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.flow.map
import kotlinx.coroutines.runBlocking
import kotlinx.serialization.Serializable
import kotlinx.serialization.json.Json
import okio.ForwardingSource
import okio.Source
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import okio.buffer
import okio.sink
import okio.source
import java.io.File
import java.io.FileNotFoundException
import java.io.IOException

/** A one-off upload or download, queued and run in the background. */
class Transfers(private val context: Context, private val mark: () -> String = { "" }, private val db: () -> BurrowDb) {
    /** Bumped whenever the queue changes, so screens can refresh. */
    val changed = MutableStateFlow(0L)

    /** Something arrived in (place, folder), or left it: the pane showing that folder reloads. */
    val landed = MutableSharedFlow<Pair<String, String>>(extraBufferCapacity = 32)

    /** A transfer that didn't make it, in words for the person: shown as soon as it happens. */
    val failed = MutableSharedFlow<String>(extraBufferCapacity = 8)

    private fun queue(direction: String, uri: String, dir: String, name: String, size: Long, mtime: Long) {
        val now = System.currentTimeMillis() / 1000
        db().transferQueries.run {
            transaction {
                queue(direction, uri, dir, name, size, mtime, now, now)
                meantFor(mark())
            }
        }
        kick()
    }

    fun upload(uri: Uri, dir: String, name: String? = null, place: String = Place.HOME) {
        val remoteDir = placed(place, dir)
        val cr = context.contentResolver
        var size = -1L
        var display = name
        cr.query(uri, arrayOf(OpenableColumns.DISPLAY_NAME, OpenableColumns.SIZE), null, null, null)?.use { c ->
            if (c.moveToFirst()) {
                if (display == null) display = c.getString(0)
                if (!c.isNull(1)) size = c.getLong(1)
            }
        }
        val mtime = runCatching {
            cr.query(uri, arrayOf("last_modified"), null, null, null)?.use { c -> if (c.moveToFirst() && !c.isNull(0)) c.getLong(0) else null }
        }.getOrNull() ?: System.currentTimeMillis()
        queue("up", uri.toString(), remoteDir, display ?: uri.lastPathSegment ?: "file", size, mtime)
    }

    /** Sends a file that was copied into the [Outbox]. */
    fun upload(file: Staged, dir: String, place: String = Place.HOME) {
        val f = File(file.uri.path!!)
        queue("up", file.uri.toString(), placed(place, dir), file.name, f.length(), f.lastModified())
    }

    fun download(remotePath: String, size: Long, place: String = Place.HOME) {
        queue("down", "", placed(place, remotePath.substringBeforeLast('/', "")), remotePath.substringAfterLast('/'), size, 0)
    }

    /**
     * Copies (or moves) a file or folder from one place to another through the
     * phone: read from one, written to the other, the original deleted last.
     */
    fun copy(from: String, e: Entry, to: String, dir: String, move: Boolean) {
        queue(if (move) "move" else "copy", placed(from, e.path), placed(to, dir), e.name, if (e.dir) -1 else e.size, e.mtime * 1000)
    }

    fun kick() {
        changed.value++
        WorkManager.getInstance(context).enqueueUniqueWork(
            "transfers", ExistingWorkPolicy.APPEND_OR_REPLACE,
            OneTimeWorkRequestBuilder<TransferWorker>().setConstraints(online).build(),
        )
    }

    private val online = Constraints.Builder().setRequiredNetworkType(NetworkType.CONNECTED).build()

    /** Looks at the queue again in [seconds]; WorkManager remembers that over a reboot. */
    fun later(seconds: Long) {
        WorkManager.getInstance(context).enqueueUniqueWork(
            "transfers-later", ExistingWorkPolicy.REPLACE,
            OneTimeWorkRequestBuilder<LaterWorker>().setConstraints(online).setInitialDelay(seconds, TimeUnit.SECONDS).build(),
        )
    }

    /** Sends what waits for a device as soon as that device is seen again. */
    fun watch(places: Places, home: Flow<Link>, scope: CoroutineScope) {
        scope.launch { places.list.map { l -> l.filterIsInstance<Place.Device>().filter { it.device.online }.map { it.id }.toSet() }.distinctUntilChanged().collect(::wake) }
        scope.launch { home.map { it is Link.Online }.distinctUntilChanged().collect { if (it) wake(setOf(Place.HOME)) } }
    }

    internal fun wake(awake: Set<String>) {
        if (awake.isEmpty()) return
        val now = System.currentTimeMillis() / 1000
        val rows = db().transferQueries.waiting().executeAsList().filter { it.due > now && unplace(it.remote_dir).first in awake }
        rows.forEach { db().transferQueries.due(0, it.id) }
        if (rows.isNotEmpty()) kick()
    }
}

/** Starts the queue again after a wait. */
class LaterWorker(context: Context, params: WorkerParameters) : CoroutineWorker(context, params) {
    override suspend fun doWork(): Result {
        applicationContext.graph.transfers.kick()
        return Result.success()
    }
}

class TransferWorker(context: Context, params: WorkerParameters) : CoroutineWorker(context, params) {
    private val g = context.graph

    companion object {
        const val MAX_TRIES = 8

        /** Seconds between tries once a device has been away for a while. */
        const val MAX_WAIT = 900L

        /** A connection that dropped or can't be made right now, as opposed to an answer of "no". */
        fun retryable(e: Throwable): Boolean {
            var c: Throwable? = e
            repeat(6) {
                when (c) {
                    null -> return false
                    is UnreachableException, is ConnectDownException, is java.net.SocketException, is java.net.SocketTimeoutException, is java.net.UnknownHostException,
                    is javax.net.ssl.SSLException, is java.io.InterruptedIOException, is java.io.EOFException, is com.hierynomus.protocol.transport.TransportException -> return true
                    is com.hierynomus.mssmb2.SMBApiException -> return false
                }
                c = c?.cause
            }
            return false
        }

        fun whyOf(e: Throwable): String = when (e) {
            is com.hierynomus.mssmb2.SMBApiException -> io.github.xattribution.burrow.data.SmbFs.smbMessage(e)
            else -> e.message ?: e.javaClass.simpleName
        }
    }

    override suspend fun getForegroundInfo() = info("Sending", "", 0, 0)

    private fun info(title: String, text: String, done: Long, total: Long) =
        ForegroundInfo(Notifications.ID_TRANSFER, g.notifications.progress(Notifications.TRANSFERS, title, text, done, total), ServiceInfo.FOREGROUND_SERVICE_TYPE_DATA_SYNC)

    override suspend fun doWork(): Result {
        g.places.ready()
        val q = g.db.transferQueries
        g.outbox.start()
        Landed.sweep(applicationContext) { q.byId(it).executeAsOneOrNull().let { t -> t != null && t.state != "done" && t.state != "cancelled" } }
        while (true) {
            val now = now()
            // a clock that was set back doesn't hold anything up for longer than the longest wait
            val next = q.waiting().executeAsList().firstOrNull { it.due <= now || it.due > now + MAX_WAIT } ?: break
            val t = g.outbox.begin(next.id) ?: continue
            try {
                run(t)
            } finally {
                g.outbox.end(t)
            }
            g.transfers.changed.value++
            if (q.byId(t.id).executeAsOneOrNull()?.state != "queued") unplace(t.remote_dir).let { (p, dir) -> g.transfers.landed.tryEmit(p to dir) }
        }
        q.waiting().executeAsList().minOfOrNull { it.due }?.let { g.transfers.later((it - now()).coerceIn(10, MAX_WAIT)) }
        return Result.success()
    }

    private fun now() = System.currentTimeMillis() / 1000

    /** Stopped by the person: its row is gone. */
    private fun goesOn(id: Long) {
        if (g.db.transferQueries.byId(id).executeAsOneOrNull() == null) throw Dropped()
    }

    private suspend fun run(t: Transfer) {
        val q = g.db.transferQueries
        val (place, dir) = unplace(t.remote_dir)
        // an edit, or a file another app handed over: this phone has the only copy to send, so it waits as long as it takes
        val own = g.outbox.own(t.local_uri)
        val keep = t.direction == "put" || own != null

        // marks it failed, tells the person now, and lets the queue go on to the next one
        fun fail(why: String) {
            q.finish("failed", why, t.done_bytes, now(), t.id, t.local_uri)
            val verb = when (t.direction) { "copy" -> "copy"; "move" -> "move"; "up", "put" -> "send"; else -> "save" }
            val text = "Couldn't $verb ${t.name}: ${why.trimEnd('.')}" + if (keep) ". It is kept in $KEPT_IN" else ""
            // on screen it's said there; with the app put away, a notification says it
            if (g.transfers.failed.subscriptionCount.value > 0) g.transfers.failed.tryEmit(text)
            else g.notifications.alert(Notifications.ID_TRANSFER_FAILED, "A file didn't make it", text)
        }

        // tries it again after a while, and goes on with the next one meanwhile
        fun later(why: String, wait: Long = minOf(MAX_WAIT, 10L shl t.tries.coerceAtMost(7).toInt())) {
            if (!keep && t.tries >= MAX_TRIES) return fail(why)
            q.later(why, t.tries + 1, now() + wait, now(), t.id, t.local_uri)
        }

        // nothing may land in another place than the one it was meant for
        if (g.device.current != null && !g.outbox.meantForHere(t)) return fail("it was meant for another server than the one this phone is paired with now")
        for (p in t.places) if (g.places.get(p) == null) {
            val phase = g.account.state.value.phase
            if (p.startsWith(Place.DEVICE) && phase !in listOf(AccountPhase.READY, AccountPhase.WELCOME, AccountPhase.REMOVED)) return later("This phone isn't ready on your account yet.")
            // the signed list decides whether a device is gone; what it shares can change any moment
            if (g.account.state.value.devices.any { Place.DEVICE + it.id == p }) return later("That device isn't sharing any folder right now.")
            return fail(if (p.startsWith(Place.DEVICE)) "that device isn't on your account any more" else if (p == Place.HOME) "this phone isn't paired with $SERVER any more" else "that connection isn't on this phone any more")
        }
        try {
            when (t.direction) {
                "copy", "move" -> {
                    copyAcross(t.id, t.name, t.local_uri, t.remote_dir, t.direction == "move")
                    q.finish("done", "${g.places.nameOf(place)}/" + listOf(dir, t.name).filter { it.isNotEmpty() }.joinToString("/"), t.done_bytes, now(), t.id, t.local_uri)
                    if (t.direction == "move") unplace(t.local_uri).let { (sp, spath) -> g.transfers.landed.tryEmit(sp to spath.substringBeforeLast('/', "")) }
                }
                "up", "put" -> send(t, own, place, dir)
                else -> {
                    runCatching { setForeground(info("Saving ${t.name}", "to $SAVED_IN", 0, t.size)) }
                    val fs = g.places.fs(place)
                    val saved = saveToDownloads(applicationContext, t.name, { fs.open(if (dir.isEmpty()) t.name else "$dir/${t.name}") }) { got ->
                        goesOn(t.id)
                        q.progress(got, "", now(), t.id, t.local_uri)
                        g.transfers.changed.value++
                        setForegroundAsync(info("Saving ${t.name}", "to $SAVED_IN", got, t.size))
                    }
                    q.finish("done", saved, t.size, now(), t.id, t.local_uri)
                }
            }
        } catch (e: Dropped) {
            g.outbox.dropped(t)
        } catch (e: NotPairedException) {
            fail("This phone was removed from $SERVER.")
        } catch (e: ApiException) {
            when {
                e.status == 403 && e.message.orEmpty().contains("read-only") -> fail(if (place.startsWith(Place.DEVICE)) "that folder is read-only" else "that folder on the NAS is read-only")
                keep && e.status == 404 -> fail("the folder this file belongs in is gone")
                keep && e.status == 507 -> later("The disk of that device is full. ${BuildConfig.APP_NAME} tries again every few minutes.", 600)
                keep && (e.status in listOf(408, 409, 410, 422, 429) || e.status >= 500) -> later(e.message.orEmpty())
                else -> fail(e.message.orEmpty())
            }
        } catch (e: FileNotFoundException) {
            fail("The file on the phone is gone.")
        } catch (e: SecurityException) {
            fail("${BuildConfig.APP_NAME} can't read that file any more.")
        } catch (e: kotlinx.coroutines.CancellationException) {
            throw e
        } catch (e: Exception) {
            // only a lost connection is worth waiting for; anything else (no permission,
            // a full disk, a name the place won't take) fails the same way every time
            if (retryable(e)) {
                later(friendly(e))
                // the rest for the same device would only run into the same wall now
                val until = q.byId(t.id).executeAsOneOrNull()?.due ?: (now() + 10)
                if (t.direction == "up" || t.direction == "put") q.waiting().executeAsList().filter { it.id != t.id && it.due <= now() && unplace(it.remote_dir).first == place && (it.direction == "up" || it.direction == "put") }
                    .forEach { q.due(until, it.id) }
            } else if (keep && (e is AccountException || e is ChannelException)) later(friendly(e))
            else fail(whyOf(e))
        }
    }

    private suspend fun send(t: Transfer, own: File?, place: String, dir: String) {
        val q = g.db.transferQueries
        val uri = Uri.parse(t.local_uri)
        // only its own copies are read as plain files, never a path that leads elsewhere
        if (own == null && (t.direction == "put" || uri.scheme == "file")) throw FileNotFoundException(t.name)
        val open = { own?.source() ?: (applicationContext.contentResolver.openInputStream(uri) ?: throw FileNotFoundException(t.name)).source() }
        val size = if (t.size >= 0) t.size else applicationContext.contentResolver.openInputStream(uri)?.use { it.skip(Long.MAX_VALUE) } ?: throw FileNotFoundException(t.name)
        var uploadId = t.upload_id
        val progress = { sent: Long ->
            g.outbox.progress(t, sent, uploadId)
            g.transfers.changed.value++
            setForegroundAsync(info("Sending ${t.name}", shownDir(dir), sent, size))
            Unit
        }
        val saveId: suspend (String?) -> Unit = { id -> uploadId = id.orEmpty(); g.outbox.progress(t, t.done_bytes, uploadId) }
        val fs = g.places.fs(place)
        if (fs !is BurrowFs) {
            runCatching { setForeground(info("Sending ${t.name}", g.places.get(place)?.name.orEmpty(), 0, size)) }
            q.finish("done", fs.put(dir, t.name, size, t.mtime, open, progress), size, now(), t.id, t.local_uri)
            return
        }
        runCatching { setForeground(info("Sending ${t.name}", shownDir(dir), 0, size)) }
        val resume = t.upload_id.ifEmpty { null }
        if (t.direction == "put") {
            val device = g.nameAt(place)
            g.outbox.arrived(t, fs.conn.use { Uploader(it).deliver(dir, t.name, t.stamp, t.base, t.tried, device, open, resume, saveId, { from -> g.outbox.sendingOver(t, from) }, progress) })
        } else {
            val done = fs.conn.use { Uploader(it).upload(dir, t.name, size, t.mtime, open, "rename", resumeId = resume, saveId = saveId, progress = progress) }
            q.finish("done", done.path, size, now(), t.id, t.local_uri)
        }
    }

    /** Reads from one place and writes into another; folders are copied whole. */
    private suspend fun copyAcross(id: Long, name: String, from: String, to: String, move: Boolean) {
        val (sp, spath) = unplace(from)
        val (dp, ddir) = unplace(to)
        val src = g.places.fs(sp)
        val dst = g.places.fs(dp)
        val q = g.db.transferQueries
        val there = Landed(applicationContext, id)
        val label = "${if (move) "Moving" else "Copying"} $name"
        val where = "to ${g.places.nameOf(dp)}"
        var done = 0L
        var missed = 0
        suspend fun copy(e: Entry, into: String) {
            if (!safeName(e.name)) {
                missed++
                return
            }
            if (e.dir) {
                val target = if (into.isEmpty()) e.name else "$into/${e.name}"
                try {
                    dst.mkdir(target)
                } catch (x: Exception) {
                    // already there: the copy merges into it
                    if (runCatching { dst.stat(target).dir }.getOrDefault(false).not()) throw x
                }
                // a move deletes the folder with all that is in it, so hidden files have to come along
                val all = if (move) src.lsAll(e.path) else src.ls(e.path)
                missed += all.skipped
                for (c in all.entries) copy(c, target)
                return
            }
            // changed on this phone and not sent yet: that is the file as the person knows it
            val edit = g.outbox.pending(DocAt(sp, e.path))
            val size = edit?.first?.size ?: e.size
            val mtime = edit?.first?.mtime ?: (e.mtime * 1000)
            // the connection dropped after this one: once more would make a "name (2)" of it
            val file = Landed.File(placed(sp, e.path), size, mtime, into)
            there.at(file)?.let { at ->
                val had = try {
                    dst.stat(at)
                } catch (x: Exception) {
                    if (retryable(x)) throw x
                    null
                }
                if (had != null && !had.dir && had.size == size) {
                    done += size
                    return
                }
            }
            runCatching { setForeground(info(label, where, done, done + size)) }
            // what a backup has brought there needn't go twice
            if (into.startsWith("@share/") && dst is BurrowFs && dst.conn.use { api -> api.hasForLink(into, e.name, size, mtime) { sumOf(edit?.second?.source() ?: openSource(src, e.path)) } }) {
                done += size
                return
            }
            val at = dst.put(into, e.name, size, mtime, open = { edit?.second?.source() ?: openSource(src, e.path) }) { n ->
                goesOn(id)
                q.progress(done + n, "", now(), id, from)
                g.transfers.changed.value++
            }
            there.add(file, at)
            done += size
        }
        copy(src.stat(spath).copy(path = spath), ddir)
        if (missed > 0) throw IOException((if (missed == 1) "1 item has a name that can't be used here" else "$missed items have names that can't be used here") + ". Everything else was copied" + if (move) ", and nothing was deleted" else "")
        if (move) src.delete(spath)
    }

    private fun sumOf(s: Source): String {
        val hash = okio.HashingSource.sha256(s)
        hash.buffer().use { it.readAll(okio.blackholeSink()) }
        return hash.hash.hex()
    }

    private fun openSource(fs: PlaceFs, path: String): Source {
        val o = runBlocking { fs.open(path) }
        return object : ForwardingSource(o.source) {
            override fun close() {
                super.close()
                o.close()
            }
        }
    }
}

/**
 * The files a copy has already put in place. A copy that lost its connection starts
 * over later, and leaves these alone; a move needs to be sure of them before it deletes
 * anything, so what counts is what was written, never just a name and a size.
 */
private class Landed(context: Context, id: Long) {
    @Serializable
    data class File(val from: String, val size: Long, val mtime: Long, val into: String)

    @Serializable
    private data class Line(val file: File, val at: String)

    private val store = java.io.File(dir(context), id.toString())
    private val have by lazy {
        // the last line may be cut short
        if (store.exists()) store.readLines().mapNotNull { l -> runCatching { Json.decodeFromString<Line>(l) }.getOrNull() }.associate { it.file to it.at }.toMutableMap() else mutableMapOf()
    }

    fun at(f: File): String? = have[f]

    fun add(f: File, at: String) {
        have[f] = at
        runCatching {
            store.parentFile?.mkdirs()
            store.appendText(Json.encodeToString(Line(f, at)) + "\n")
        }
    }

    companion object {
        private fun dir(context: Context) = java.io.File(context.filesDir, "copies")

        /** Forgets the copies that are over. */
        fun sweep(context: Context, goesOn: (Long) -> Boolean) {
            dir(context).listFiles()?.filter { f -> f.name.toLongOrNull()?.let(goesOn) != true }?.forEach { it.delete() }
        }
    }
}

/** Where files saved to the phone go, as it is said on screen. */
const val SAVED_IN = "Downloads/" + BuildConfig.APP_NAME

/** Streams a file into [SAVED_IN] through the media store. */
suspend fun saveToDownloads(context: Context, name: String, open: suspend () -> Opened, progress: (Long) -> Unit = {}): String {
    val cr = context.contentResolver
    val values = ContentValues().apply {
        put(MediaStore.Downloads.DISPLAY_NAME, name)
        put(MediaStore.Downloads.RELATIVE_PATH, Environment.DIRECTORY_DOWNLOADS + "/" + BuildConfig.APP_NAME)
        put(MediaStore.Downloads.IS_PENDING, 1)
    }
    val uri = cr.insert(MediaStore.Downloads.EXTERNAL_CONTENT_URI, values) ?: throw FileNotFoundException("Downloads isn't available")
    try {
        open().use { r ->
            (cr.openOutputStream(uri, "wt") ?: throw FileNotFoundException(name)).sink().buffer().use { out ->
                var got = 0L
                val buf = okio.Buffer()
                while (true) {
                    val n = r.source.read(buf, 256 * 1024)
                    if (n < 0) break
                    out.write(buf, n)
                    got += n
                    progress(got)
                }
            }
        }
        cr.update(uri, ContentValues().apply { put(MediaStore.Downloads.IS_PENDING, 0) }, null, null)
        return "$SAVED_IN/$name"
    } catch (e: Exception) {
        cr.delete(uri, null, null)
        throw e
    }
}

/** Where an upload is going, for people: a quick link's folder has no name of its own. */
internal fun shownDir(dir: String) = if (dir.startsWith("@share/")) "QR link" else dir

/** A folder in a place, as one queue column: this phone's Burrow stays a plain path. */
internal fun placed(place: String, path: String) = if (place == Place.HOME) path else "$place\u0000$path"

internal fun unplace(s: String): Pair<String, String> {
    val i = s.indexOf('\u0000')
    return if (i < 0) Place.HOME to s else s.substring(0, i) to s.substring(i + 1)
}

/** Puts a file that waits for a device into Downloads instead, and takes it out of the queue. */
suspend fun AppGraph.saveToPhone(t: Transfer) {
    // the newest version, should it have been changed since the row was shown
    val now = db.transferQueries.byId(t.id).executeAsOneOrNull() ?: throw IOException("It was sent in the meantime.")
    val f = outbox.own(now.local_uri) ?: throw FileNotFoundException("The file on the phone is gone.")
    saveToDownloads(app, now.name, { f.inputStream().let { s -> Opened(f.length(), s.source().buffer(), s::close) } })
    outbox.discard(t.id, now.local_uri)
}
