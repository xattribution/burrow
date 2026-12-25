package io.github.xattribution.burrow.core

import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.delay
import kotlinx.coroutines.ensureActive
import okio.Buffer
import okio.ByteString.Companion.toByteString
import okio.HashingSink
import okio.Source
import okio.blackholeSink
import okio.buffer

/** A file's size and modification time (milliseconds): how changes are noticed. */
data class Stamp(val size: Long, val mtime: Long)

/** The server refused to replace a file because it changed since it was last seen. */
class UploadConflictException(val conflict: Conflict) : Exception("It changed on the other device in the meantime.")

/**
 * Resumable uploads: 8 MB chunks, each sent whole or not at all, a SHA-256 of
 * the whole file checked by the server at the end. An interrupted upload picks
 * up from the last chunk Burrow has.
 */
class Uploader(private val api: BurrowApi, private val chunkSize: Int = 8 shl 20) {
    suspend fun upload(
        dir: String,
        name: String,
        size: Long,
        mtime: Long,
        open: () -> Source,
        conflict: String = "rename",
        expect: Stamp? = null,
        resumeId: String? = null,
        saveId: suspend (String?) -> Unit = {},
        progress: (Long) -> Unit = {},
    ): UploadDone {
        var id = resumeId
        var offset = 0L
        if (id != null) {
            offset = try {
                api.uploadOffset(id)
            } catch (e: ApiException) {
                if (e.status != 404) throw e
                id = null
                0L
            }
        }
        if (id == null) {
            val st = api.startUpload(dir, name, size, mtime, conflict = conflict, expectSize = expect?.size, expectMtime = expect?.mtime)
            if (st.skipped) return UploadDone(path = st.path, name = name, size = st.size, mtime = st.mtime, skipped = true)
            id = st.id
            saveId(id)
        }
        var attempt = 0
        var broke = 0
        while (true) {
            val hasher = HashingSink.sha256(blackholeSink())
            val src = open().buffer()
            try {
                // hash what Burrow already has, then send the rest chunk by chunk
                var skip = offset
                val tmp = ByteArray(64 * 1024)
                while (skip > 0) {
                    val n = src.read(tmp, 0, minOf(skip, tmp.size.toLong()).toInt())
                    if (n < 0) throw IllegalStateException("$name got shorter while it was being uploaded.")
                    hasher.write(Buffer().write(tmp, 0, n), n.toLong())
                    skip -= n
                }
                progress(offset)
                val chunk = ByteArray(chunkSize)
                var resync = false
                while (offset < size) {
                    currentCoroutineContext().ensureActive()
                    val len = minOf(chunkSize.toLong(), size - offset).toInt()
                    var got = 0
                    while (got < len) {
                        val n = src.read(chunk, got, len - got)
                        if (n < 0) throw IllegalStateException("$name got shorter while it was being uploaded.")
                        got += n
                    }
                    val next = try {
                        api.putChunk(id!!, offset, len.toLong()) { it.write(chunk, 0, len) }
                    } catch (e: ApiException) {
                        val c = api.conflictOf(e)
                        if (c != null && c.offset >= 0) {
                            offset = c.offset // Burrow has a different amount: start over from there
                            resync = true
                            break
                        }
                        throw e
                    } catch (e: okio.IOException) {
                        // the way there broke, and there may be another one: on from what has arrived
                        if (++broke > 3) throw e
                        delay(300L shl broke)
                        offset = api.uploadOffset(id!!)
                        resync = true
                        break
                    }
                    broke = 0
                    hasher.write(Buffer().write(chunk, 0, len), len.toLong())
                    offset = next
                    progress(offset)
                }
                if (resync) {
                    if (broke == 0 && ++attempt > 3) throw IllegalStateException("The upload of $name kept losing its place.")
                    continue
                }
                if (!src.exhausted()) throw IllegalStateException("$name grew while it was being uploaded.")
            } finally {
                src.close()
            }
            val sha = hasher.hash.hex()
            try {
                val done = api.finishUpload(id!!, sha)
                saveId(null)
                return done
            } catch (e: ApiException) {
                when (e.status) {
                    409 -> {
                        val c = api.conflictOf(e) ?: Conflict(error = e.message.orEmpty())
                        if (c.offset >= 0 && !c.conflict) { // not complete after all
                            offset = c.offset
                            if (++attempt > 3) throw e
                            continue
                        }
                        runCatching { api.cancelUpload(id!!) }
                        saveId(null)
                        throw UploadConflictException(c)
                    }
                    410, 422 -> saveId(null)
                }
                throw e
            }
        }
    }

    /**
     * Takes an edit made here to the device that has the file, as the computer drive does:
     * over the version it was made from, and only that one. When someone else changed the
     * file meanwhile, both stay, and this one becomes "report (from Phone).docx" next to it.
     * [tried] is what was sent before without hearing back; [over] hears what is about to be replaced.
     */
    suspend fun deliver(
        dir: String, name: String, mine: Stamp, base: Stamp?, tried: Stamp?, device: String, open: () -> Source,
        resumeId: String? = null, saveId: suspend (String?) -> Unit = {}, over: (Stamp?) -> Unit = {}, progress: (Long) -> Unit = {},
    ): UploadDone {
        fun at(n: String) = if (dir.isEmpty()) n else "$dir/$n"
        fun there(n: String) = UploadDone(path = at(n), name = n, size = mine.size, mtime = mine.mtime)
        var from = base
        var before = tried
        for (i in 1..4) {
            val cur = api.look(at(name))
            when {
                cur == null -> from = null // deleted there: the edit brings the file back
                cur.dir -> break
                cur.stamp == mine -> return there(name) // an earlier try got there
                cur.stamp == from -> {}
                cur.stamp == before -> { from = before; before = null }
                else -> break
            }
            over(from)
            try {
                return exact(upload(
                    dir, name, mine.size, mine.mtime, open, if (from == null) "fail" else "overwrite", from,
                    resumeId.takeIf { i == 1 && from == base }, saveId, progress,
                ))
            } catch (e: UploadConflictException) {
                // it changed just now
            } catch (e: ApiException) {
                if (e.status != 409) throw e
            }
        }
        for (n in 1..99) {
            val copy = fromName(name, device, n)
            val cur = api.look(at(copy))
            if (cur?.stamp == mine && !cur.dir) return there(copy)
            // a copy this very edit was made from is brought up to date; anyone else's stays
            val old = cur?.stamp?.takeIf { !cur.dir && (it == base || it == tried) }
            if (cur != null && old == null) continue
            try {
                return exact(upload(dir, copy, mine.size, mine.mtime, open, if (old == null) "fail" else "overwrite", old, progress = progress))
            } catch (e: UploadConflictException) {
                // taken just now
            }
        }
        throw IllegalStateException("Too many copies of $name are there already.")
    }

    /** Some disks keep coarser times than what was sent, and the next edit is compared with what is there. */
    private suspend fun exact(d: UploadDone): UploadDone {
        val e = try { api.look(d.path) } catch (e: ApiException) { null } catch (e: UnreachableException) { null }
        return if (e != null && e.size == d.size && kotlin.math.abs(e.stamp.mtime - d.mtime) <= 2000) d.copy(mtime = e.stamp.mtime) else d
    }

    companion object {
        /** "report (from Phone).docx", the way the computer drive names it. */
        fun fromName(name: String, device: String, n: Int = 1): String {
            val dev = device.map { if (it < ' ' || it in "/\\:*?\"<>|") '-' else it }.joinToString("").ifEmpty { "another device" }
            val tag = if (n > 1) " (from $dev $n)" else " (from $dev)"
            val dot = name.lastIndexOf('.')
            var ext = if (dot < 0) "" else name.substring(dot)
            var stem = name.removeSuffix(ext)
            if (stem.isEmpty() || ext.encodeToByteArray().size > 20) {
                stem = name
                ext = ""
            }
            while ((stem + tag + ext).encodeToByteArray().size > 255 && stem.length > 1) stem = stem.dropLast(if (stem.last().isLowSurrogate()) 2 else 1)
            return stem + tag + ext
        }

        fun sha256(open: () -> Source): String {
            val h = HashingSink.sha256(blackholeSink())
            val b = h.buffer()
            open().buffer().use { b.writeAll(it) }
            b.flush()
            return h.hash.hex()
        }
    }
}

internal fun ByteArray.hex(): String = toByteString().hex()
