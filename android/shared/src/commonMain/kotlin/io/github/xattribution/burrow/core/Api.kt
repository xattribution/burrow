package io.github.xattribution.burrow.core

import kotlinx.coroutines.withContext
import kotlinx.serialization.KSerializer
import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import kotlinx.serialization.Transient
import kotlinx.serialization.builtins.ListSerializer
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import kotlinx.serialization.json.putJsonArray
import kotlinx.serialization.json.add
import okio.BufferedSink
import kotlinx.coroutines.delay
import kotlin.time.Duration
import kotlin.time.Duration.Companion.hours
import kotlin.time.Duration.Companion.seconds
import kotlin.time.TimeSource

@Serializable
data class Entry(
    val path: String,
    val name: String,
    val dir: Boolean = false,
    val size: Long = 0,
    val mtime: Long = 0,
    val kind: String = "",
    val ext: String = "",
    val shared: Int = 0,
    val fav: Boolean = false,
    /** [mtime] in milliseconds; 0 from places and older Burrows that don't say. */
    @SerialName("mtime_ms") val ms: Long = 0,
) {
    val stamp get() = Stamp(size, if (ms != 0L) ms else mtime * 1000)

    internal val sound get() = safeName(name) && safePath(path)
}

/**
 * Whether [n] can be a file's name. Names come from other devices, and one that climbs
 * out of its folder must never get near this phone's own files.
 */
fun safeName(n: String) = n.isNotEmpty() && n != "." && n != ".." && n.none { it == '/' || it == '\\' || it == '\u0000' }

fun safePath(p: String) = p.split('/').all(::safeName)

@Serializable
data class Listing(
    val path: String,
    val entries: List<Entry>,
    @SerialName("can_share") val canShare: Boolean = false,
    @SerialName("can_write") val canWrite: Boolean = false,
    /** How many more are in the folder under names this phone can't use. */
    @Transient val skipped: Int = 0,
) {
    val note get() = if (skipped == 0) null else skippedText(skipped)
}

fun skippedText(n: Int) = if (n == 1) "1 item here has a name this phone can't use." else "$n items here have names this phone can't use."

@Serializable
data class SearchResult(val entries: List<Entry>, val total: Int = 0, @SerialName("took_ms") val tookMs: Double = 0.0)

@Serializable
data class Share(
    val id: String,
    val path: String,
    val dir: Boolean = false,
    val mode: String = "link",
    val label: String = "",
    val note: String = "",
    val created: Long = 0,
    val expires: Long = 0,
    @SerialName("has_password") val hasPassword: Boolean = false,
    @SerialName("max_downloads") val maxDownloads: Long = 0,
    val downloads: Long = 0,
    val revoked: Boolean = false,
    @SerialName("last_access") val lastAccess: Long = 0,
    @SerialName("allow_upload") val allowUpload: Boolean = false,
    val items: Int = 0,
    val state: String = "active",
    val url: String = "",
    val owner: String = "",
    /** Made from the share menu: its files were sent for it and are deleted when it ends. */
    val quick: Boolean = false,
    // of a link that takes files ([takesFiles])
    val sort: String = "",
    @SerialName("max_bytes") val maxBytes: Long = 0,
    val received: Int = 0,
    /** Files go below the drop folder, outside every folder that is shown. */
    val outside: Boolean = false,
    /** Why the link can't take files right now: "offline" or "old". */
    val reach: String = "",
    // of a link on the server to something on another device of the account
    /** The device that has it; [path] is there. */
    @SerialName("on_device") val device: String = "",
    val keep: Boolean = false,
    /** That device, a phone, sent the copy itself. */
    val pushed: Boolean = false,
    /** What the copy is at while it isn't whole: copying, waiting or failed. */
    val copy: String = "",
    @SerialName("copy_error") val copyError: String = "",
    /** The device is off, so the link opens later. */
    val waiting: Boolean = false,
) {
    val takesFiles get() = mode == "receive" || mode == "drop"
}

/** One sender at a link that takes files, and how far it is. */
@Serializable
data class Arrival(
    val id: String,
    /** looking, sending, waiting, paused, stopped (by the owner), left (the sender gave up) or done. */
    val state: String = "",
    val who: String = "",
    val files: Long = 0,
    @SerialName("files_done") val filesDone: Long = 0,
    val bytes: Long = 0,
    @SerialName("bytes_done") val bytesDone: Long = 0,
    val failed: Long = 0,
    val speed: Long = 0,
    val left: Long = 0,
    val link: String = "",
    val started: Long = 0,
    val updated: Long = 0,
    val saved: List<String> = emptyList(),
)

@Serializable
private class ShareRows(val receives: List<Share> = emptyList())

@Serializable
private class Receives(val receives: List<Receiving> = emptyList())

@Serializable
private data class Receiving(val id: String, val transfers: List<Arrival> = emptyList())

/** A link that takes files, and what comes in through it. */
class Inbound(val share: Share, val arrivals: List<Arrival>)

/** Someone opened a link, or sent files to it. */
@Serializable
data class ShareEvent(val ts: Long = 0, val kind: String = "", val ip: String = "", val share: String = "", val detail: String = "")

/** A file or folder that was added, modified or deleted. */
@Serializable
data class FileChange(val id: Long = 0, val ts: Long = 0, val kind: String = "", val path: String = "", val dir: Boolean = false, val size: Long = 0) {
    val name get() = path.substringAfterLast('/')
}

/** An AI asks its owner to keep a share longer. */
@Serializable
data class MoreTime(val share: String, val title: String = "", val bytes: Long = 0, val from: Who = Who(), val by: Who = Who(), val why: String = "", val hours: Double = 0.0, val asked: Long = 0, val ends: Long = 0) {
    @Serializable
    data class Who(val id: String = "", val name: String = "")
}

@Serializable
private class MoreTimes(val requests: List<MoreTime> = emptyList())

@Serializable
data class Info(
    val entry: Entry,
    val shares: List<Share> = emptyList(),
    @SerialName("can_read") val canRead: Boolean = false,
    @SerialName("can_share") val canShare: Boolean = false,
    @SerialName("can_change") val canChange: Boolean = false,
    val preview: String = "",
    val items: Long = 0,
    @SerialName("total_size") val totalSize: Long = 0,
)

@Serializable
data class TrashItem(
    val id: String,
    val path: String,
    val name: String,
    val dir: Boolean = false,
    val size: Long = 0,
    val deleted: Long = 0,
    val user: String = "",
)

@Serializable
data class DeleteResult(val path: String, val ok: Boolean = false, val error: String = "", val code: Int = 0, @SerialName("trash_id") val trashId: String = "")

@Serializable
data class UploadStart(val id: String = "", val offset: Long = 0, val size: Long = 0, val skipped: Boolean = false, val path: String = "", val mtime: Long = 0)

@Serializable
data class UploadDone(val path: String = "", val name: String = "", val size: Long = 0, val mtime: Long = 0, val sha256: String = "", val skipped: Boolean = false)

@Serializable
data class SyncEntry(
    @SerialName("p") val path: String,
    @SerialName("d") val dir: Boolean = false,
    @SerialName("s") val size: Long = 0,
    @SerialName("m") val mtime: Long = 0,
    @SerialName("h") val hash: String = "",
)

@Serializable
data class SyncListing(
    val path: String,
    val cursor: Long,
    val entries: List<SyncEntry>,
    val excludes: List<String> = emptyList(),
    val writable: Boolean = false,
    /** What the other device couldn't look into. It isn't known what is there. */
    val unread: List<String> = emptyList(),
    /** Paths that are there under names this phone can't use. */
    @Transient val refused: List<String> = emptyList(),
)

@Serializable
data class SyncChanged(val changed: Boolean, val cursor: Long, val watching: Boolean = true)

@Serializable
data class FileHash(val path: String, val size: Long, val mtime: Long, val sha256: String)

@Serializable
data class UserSettings(
    val user: String = "",
    val admin: Boolean = false,
    @SerialName("public_url") val publicUrl: String = "",
    @SerialName("default_expiry_hours") val defaultExpiryHours: Double = 168.0,
)

/** What a new link should be. Zero values mean the server's defaults. */
@Serializable
data class ShareInput(
    val path: String,
    val label: String = "",
    val note: String = "",
    @SerialName("expires_hours") val expiresHours: Double = 0.0,
    @SerialName("expires_at") val expiresAt: Long = 0,
    val password: String = "",
    @SerialName("max_downloads") val maxDownloads: Long = 0,
    val slug: String = "",
    val quick: Boolean = false,
    /** link, or for one that takes files: receive, and drop when it has a password. */
    val mode: String = "link",
    val sort: String = "",
    @SerialName("max_bytes") val maxBytes: Long = 0,
    /** On a server that [BurrowApi.leadsOn]: [path] is on this other device of the account. */
    val device: String = "",
    /** A copy on the server, so that it opens while the device is off. */
    val keep: Boolean = false,
    /** The device sends that copy itself, into [quickDir]; [dir] says whether it is a folder. */
    val push: Boolean = false,
    val dir: Boolean = false,
)

@Serializable
private data class LinkPowers(val devices: Boolean = false)

@Serializable
private data class Had(val have: Boolean = false, val sum: Boolean = false)

@Serializable
data class QuickFiles(val uploads: List<Entry> = emptyList())

/** Where an upload goes to land in quick link [id] instead of a folder. */
fun quickDir(id: String) = "@share/$id"

/** The API said no: [status] is its HTTP status, [message] its explanation. */
class ApiException(val status: Int, message: String, val body: String = "") : Exception(message) {
    /** Nothing went wrong: the work goes on there, and the same question gets the answer later. */
    val stillSaving get() = status == 503 && runCatching { json.decodeFromString(ErrorBody.serializer(), body).code == "saving" }.getOrDefault(false)
}

/** Conflict details from an upload that would replace something that changed. */
@Serializable
data class Conflict(val error: String = "", val conflict: Boolean = false, val exists: Boolean = false, val size: Long = -1, val mtime: Long = -1, val offset: Long = -1)

@Serializable
data class LinkToken(val token: String = "", val name: String = "", val pin: String = "")

/** A one-use invite to Burrow's tethersys bridge, and the bridge's id. The invite is a credential. */
@Serializable
data class TetherInvite(val id: String = "", val invite: String = "")

@Serializable
data class RemoteView(val id: Long = 0, val name: String = "", val error: String = "")

@Serializable
private class DeviceList(val after: Int = 0, val entries: List<RosterEntry> = emptyList())

/** Typed access to Burrow's API, through the encrypted channel. */
class BurrowApi(val channel: BurrowChannel) {
    private suspend fun <T> get(path: String, ser: KSerializer<T>): T = withContext(ioDispatcher) { decode(channel.call("GET", path), ser) }

    private suspend fun <T> send(method: String, path: String, body: JsonObject?, ser: KSerializer<T>): T = withContext(ioDispatcher) {
        decode(channel.call(method, path, body = body?.let { RequestBody.json(it.toString()) }), ser)
    }

    private fun <T> decode(r: Response, ser: KSerializer<T>): T {
        val text = r.text()
        if (!r.ok) throw ApiException(r.status, errorText(text.encodeToByteArray(), "The other device answered with error ${r.status}."), text)
        return try {
            json.decodeFromString(ser, text)
        } catch (e: IllegalArgumentException) {
            throw ApiException(502, "The other device's answer couldn't be read.")
        }
    }

    private fun Entry.checked() = takeIf { it.sound } ?: throw ApiException(502, "That file has a name that can't be right.")

    private fun q(vararg kv: Pair<String, Any?>) = kv.filter { it.second != null && it.second != "" }
        .joinToString("&") { "${it.first}=${percentEncode(it.second.toString())}" }

    suspend fun me(): ServerInfo = get("/api/device/me", ServerInfo.serializer())

    suspend fun updateMe(name: String? = null, model: String? = null, appVersion: String? = null): ServerInfo = send("PATCH", "/api/device/me", buildJsonObject {
        name?.let { put("name", it) }
        model?.let { put("model", it) }
        appVersion?.let { put("app_version", it) }
    }, ServerInfo.serializer())

    /** Removes this device from Burrow. */
    suspend fun unpair() {
        channel.call("DELETE", "/api/device/me").close()
    }

    suspend fun settings(): UserSettings = get("/api/settings", UserSettings.serializer())

    /** A REST-only token for this account, for linking this Burrow to another one ("Link to my NAS"). */
    suspend fun linkToken(): LinkToken = send("POST", "/api/device/link-token", buildJsonObject { }, LinkToken.serializer())

    /** An invite to Burrow's tethersys bridge for this phone ("Reach from anywhere" must be on). */
    suspend fun tetherInvite(): TetherInvite = send("POST", "/api/device/tether", buildJsonObject { }, TetherInvite.serializer())

    /** The account's device list as this device has it, from entry [after] + 1 on. */
    suspend fun deviceList(after: Int): List<RosterEntry> = get("/api/device/roster?after=$after", DeviceList.serializer()).entries

    /** Gives this device the entries after the first [after] that it doesn't have yet. */
    suspend fun sendDeviceList(after: Int, entries: List<RosterEntry>) {
        decode(channel.call("POST", "/api/device/roster", body = RequestBody.json(json.encodeToString(DeviceList.serializer(), DeviceList(after, entries)))), ErrorBody.serializer())
    }

    /** Adds a connected NAS to this Burrow (admins); [config] is what Settings, Connected NAS takes. */
    suspend fun addRemote(config: JsonObject): RemoteView = send("POST", "/api/remotes", config, RemoteView.serializer())

    suspend fun ls(path: String): Listing =
        get("/api/ls?" + q("path" to path), Listing.serializer()).let { l -> l.entries.filter { it.sound }.let { l.copy(entries = it, skipped = l.entries.size - it.size) } }

    suspend fun info(path: String): Info = get("/api/info?" + q("path" to path), Info.serializer()).also { it.entry.checked() }

    /** The file at [path] with its exact version, or null when nothing is there. */
    suspend fun look(path: String): Entry? {
        val e = try {
            info(path).entry
        } catch (x: ApiException) {
            if (x.status == 404) return null
            throw x
        }
        if (e.dir || e.ms != 0L) return e
        // an older Burrow says it only here; a connected NAS doesn't at all
        return e.copy(ms = try { syncHash(path).mtime } catch (x: ApiException) { 0 })
    }

    suspend fun search(text: String, kind: String? = null, root: String? = null, sort: String? = null, limit: Int = 200): SearchResult =
        get("/api/search?" + q("q" to text, "kind" to kind, "root" to root, "sort" to sort, "limit" to limit), SearchResult.serializer())
            .let { r -> r.copy(entries = r.entries.filter { it.sound }) }

    suspend fun favorites(): List<Entry> = get("/api/favorites", ListSerializer(Entry.serializer())).filter { it.sound }

    suspend fun setFavorite(path: String, on: Boolean) {
        val r = if (on) channel.call("POST", "/api/favorites", body = RequestBody.json(buildJsonObject { put("path", path) }.toString()))
        else channel.call("DELETE", "/api/favorites?" + q("path" to path))
        decode(r, ErrorBody.serializer())
    }

    /** A file's bytes, optionally from [from] on (to resume a download). */
    suspend fun raw(path: String, from: Long = 0, ifRange: String? = null): Response {
        val h = mutableMapOf<String, String>()
        if (from > 0) h["Range"] = "bytes=$from-"
        if (from > 0 && ifRange != null) h["If-Range"] = ifRange
        val r = channel.call("GET", "/api/raw?" + q("path" to path), h)
        if (!r.ok) throw ApiException(r.status, errorText(r.text().encodeToByteArray(), "Couldn't open the file (${r.status})."))
        return r
    }

    /** A small JPEG preview, or null when there is none. */
    suspend fun thumb(path: String): ByteArray? {
        val r = channel.call("GET", "/api/thumb?" + q("path" to path))
        return r.use { if (it.ok) it.body.readByteArray() else null }
    }

    suspend fun shares(path: String? = null, device: String? = null): List<Share> = get("/api/shares?" + q("path" to path, "device" to device), ListSerializer(Share.serializer()))

    /** Links made there can lead to the account's other devices. */
    suspend fun leadsOn(): Boolean = try { get("/api/shares/people", LinkPowers.serializer()).devices } catch (e: ApiException) { if (e.status == 404) false else throw e }

    /** Whether the server has a file already that is about to be sent for a link, into [dir]; [sum] is only worked out when it may have. */
    suspend fun hasForLink(dir: String, name: String, size: Long, mtimeMs: Long, sum: () -> String): Boolean {
        suspend fun ask(sha: String) = send("POST", "/api/shares/${dir.removePrefix("@share/").substringBefore('/')}/have", buildJsonObject { put("dir", dir); put("name", name); put("size", size); put("mtime", mtimeMs); put("sha256", sha) }, Had.serializer())
        return ask("").let { it.have || it.sum && ask(sum()).have }
    }

    suspend fun createShare(input: ShareInput): Share =
        decode(channel.call("POST", "/api/shares", body = RequestBody.json(json.encodeToString(ShareInput.serializer(), input))), Share.serializer())

    /** Makes a link work until [until] (unix seconds); quick links end within a week. */
    suspend fun extendShare(id: String, until: Long): Share =
        send("PATCH", "/api/shares/$id", buildJsonObject { put("expires_at", until) }, Share.serializer())

    /** Sends a problem report (a crash, a freeze) for this phone; Burrow keeps it for its admin. */
    suspend fun sendReport(name: String, text: String, version: String) {
        send("POST", "/api/device/report", buildJsonObject { put("name", name); put("text", text); put("version", version) }, ErrorBody.serializer())
    }

    /** A quick link's files that have arrived. */
    suspend fun quickFiles(id: String): List<Entry> = get("/api/shares/$id/items", QuickFiles.serializer()).uploads

    suspend fun setShareActive(id: String, active: Boolean): Share =
        send("PATCH", "/api/shares/$id", buildJsonObject { put("revoked", !active) }, Share.serializer())

    /** Changes a link; [f] names what, as the API calls it. */
    suspend fun changeShare(id: String, f: kotlinx.serialization.json.JsonObjectBuilder.() -> Unit): Share = send("PATCH", "/api/shares/$id", buildJsonObject(f), Share.serializer())

    /** The links that take files, with what came in. */
    suspend fun receives(): List<Inbound> {
        val text = channel.call("GET", "/api/receives?drops=1").let { r -> r.text().also { if (!r.ok) throw ApiException(r.status, errorText(it.encodeToByteArray(), "The other device answered with error ${r.status}."), it) } }
        return try {
            val all = json.decodeFromString(ShareRows.serializer(), text).receives
            val moving = json.decodeFromString(Receives.serializer(), text).receives.associate { it.id to it.transfers }
            all.map { Inbound(it, moving[it.id].orEmpty()) }
        } catch (e: IllegalArgumentException) {
            throw ApiException(502, "The other device's answer couldn't be read.")
        }
    }

    /** pause, resume, stop or forget. */
    suspend fun arrival(link: String, id: String, action: String): Arrival =
        send("POST", "/api/receives/$link/transfers/$id", buildJsonObject { put("action", action) }, Arrival.serializer())

    suspend fun shareEvents(id: String): List<ShareEvent> = get("/api/shares/$id/events", ListSerializer(ShareEvent.serializer()))

    suspend fun changes(since: Long, kind: String = "", root: String = "", limit: Int = 300): List<FileChange> =
        get("/api/changes?" + q("since" to since, "kind" to kind, "root" to root, "limit" to limit), ListSerializer(FileChange.serializer())).filter { safePath(it.path) }

    /** What AIs ask this account's owner; none from a device that has no such service. */
    suspend fun moreTime(): List<MoreTime> = try {
        get("/api/ai/requests", MoreTimes.serializer()).requests
    } catch (e: ApiException) {
        if (e.status in listOf(403, 404)) emptyList() else throw e
    }

    /** Gives a share the hours that were asked for, or says no. */
    suspend fun answerMoreTime(share: String, yes: Boolean) {
        decode(channel.call("PATCH", "/api/ai/shares/${percentEncode(share)}", body = RequestBody.json(buildJsonObject { if (!yes) put("refuse", true) }.toString())), ErrorBody.serializer())
    }

    suspend fun deleteShare(id: String) {
        decode(channel.call("DELETE", "/api/shares/$id"), ErrorBody.serializer())
    }

    suspend fun mkdir(path: String, parents: Boolean = false): Entry =
        send("POST", "/api/fs/mkdir", buildJsonObject { put("path", path); put("parents", parents) }, Entry.serializer()).checked()

    /** Moves or renames; returns the new path. */
    suspend fun move(from: String, to: String): String =
        send("POST", "/api/fs/move", buildJsonObject { put("from", from); put("to", to) }, MovedTo.serializer()).path

    suspend fun delete(paths: List<String>): List<DeleteResult> =
        send("POST", "/api/fs/delete", buildJsonObject { putJsonArray("paths") { paths.forEach { add(it) } } }, ListSerializer(DeleteResult.serializer()))

    /** Deletes a file only if it is still the version seen (size and mtime in ms). */
    suspend fun deleteIfUnchanged(path: String, size: Long, mtime: Long): DeleteResult =
        send("POST", "/api/fs/delete", buildJsonObject {
            put("items", kotlinx.serialization.json.buildJsonArray {
                add(buildJsonObject { put("path", path); put("size", size); put("mtime", mtime) })
            })
        }, ListSerializer(DeleteResult.serializer())).first()

    suspend fun trash(): List<TrashItem> = get("/api/trash", ListSerializer(TrashItem.serializer()))

    suspend fun restore(id: String): String = send("POST", "/api/trash/$id/restore", null, MovedTo.serializer()).path

    suspend fun purge(id: String) {
        decode(channel.call("DELETE", "/api/trash/$id"), ErrorBody.serializer())
    }

    // ---- uploads ----

    suspend fun startUpload(
        dir: String, name: String, size: Long, mtime: Long, sha256: String = "",
        conflict: String = "rename", expectSize: Long? = null, expectMtime: Long? = null,
    ): UploadStart = send("POST", "/api/uploads", buildJsonObject {
        put("dir", dir); put("name", name); put("size", size); put("mtime", mtime); put("conflict", conflict)
        if (sha256.isNotEmpty()) put("sha256", sha256)
        if (expectSize != null && expectMtime != null) { put("expect_size", expectSize); put("expect_mtime", expectMtime) }
    }, UploadStart.serializer())

    suspend fun uploadOffset(id: String): Long = get("/api/uploads/$id", UploadStart.serializer()).offset

    /** Sends [length] bytes at [offset]; returns the new offset. A 409 carries the server's offset. */
    suspend fun putChunk(id: String, offset: Long, length: Long, write: (BufferedSink) -> Unit): Long =
        decode(channel.call("PUT", "/api/uploads/$id?offset=$offset", body = RequestBody(length, "application/octet-stream", write)), UploadStart.serializer()).offset

    /**
     * Has the other device check the file and put it in place. A big one can take it minutes;
     * it then says that it is still saving, and is asked again until it has an answer.
     */
    suspend fun finishUpload(id: String, sha256: String = "", conflict: String? = null): UploadDone = untilSaved {
        send("POST", "/api/uploads/$id/finish", buildJsonObject {
            if (sha256.isNotEmpty()) put("sha256", sha256)
            conflict?.let { put("conflict", it) }
        }, UploadDone.serializer())
    }

    suspend fun cancelUpload(id: String) {
        channel.call("DELETE", "/api/uploads/$id").close()
    }

    // ---- sync ----

    suspend fun syncList(path: String): SyncListing =
        get("/api/sync/list?" + q("path" to path), SyncListing.serializer()).let { l ->
            val (good, bad) = l.entries.partition { safePath(it.path) }
            l.copy(entries = good, refused = bad.map { it.path })
        }

    suspend fun syncChanged(path: String, since: Long): SyncChanged = get("/api/sync/changed?" + q("path" to path, "since" to since), SyncChanged.serializer())

    suspend fun syncHash(path: String): FileHash = get("/api/sync/hash?" + q("path" to path), FileHash.serializer())

    fun conflictOf(e: ApiException): Conflict? =
        if (e.status == 409) runCatching { json.decodeFromString(Conflict.serializer(), e.body) }.getOrNull() else null
}

internal suspend fun <T> untilSaved(wait: Duration = 2.seconds, most: Duration = 6.hours, ask: suspend () -> T): T {
    val asked = TimeSource.Monotonic.markNow()
    while (true) try {
        return ask()
    } catch (e: ApiException) {
        if (!e.stillSaving || asked.elapsedNow() > most) throw e
        delay(wait)
    }
}

@Serializable
internal data class MovedTo(val path: String)
