package io.github.xattribution.burrow.work

import android.content.Context
import android.content.pm.ServiceInfo
import android.net.ConnectivityManager
import android.net.Network
import android.net.NetworkCapabilities
import android.net.NetworkRequest
import android.provider.MediaStore
import android.provider.Settings
import androidx.work.Constraints
import androidx.work.CoroutineWorker
import androidx.work.ExistingPeriodicWorkPolicy
import androidx.work.ExistingWorkPolicy
import androidx.work.ForegroundInfo
import androidx.work.NetworkType
import androidx.work.OneTimeWorkRequestBuilder
import androidx.work.PeriodicWorkRequestBuilder
import androidx.work.WorkInfo
import androidx.work.WorkManager
import androidx.work.WorkerParameters
import androidx.work.workDataOf
import io.github.xattribution.burrow.BuildConfig
import io.github.xattribution.burrow.core.AccountException
import io.github.xattribution.burrow.core.ApiException
import io.github.xattribution.burrow.core.ChannelException
import io.github.xattribution.burrow.core.NotPairedException
import io.github.xattribution.burrow.core.SyncEngine
import io.github.xattribution.burrow.core.UnreachableException
import io.github.xattribution.burrow.core.db.BurrowDb
import io.github.xattribution.burrow.core.db.Pair as SyncPair
import io.github.xattribution.burrow.data.MediaTree
import io.github.xattribution.burrow.data.Place
import io.github.xattribution.burrow.data.localTreeFor
import io.github.xattribution.burrow.data.sameBurrow
import io.github.xattribution.burrow.graph
import io.github.xattribution.burrow.ui.SERVER
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.combine
import java.text.SimpleDateFormat
import java.time.Instant
import java.time.LocalTime
import java.time.ZoneId
import java.time.ZonedDateTime
import java.util.Date
import java.util.Locale
import java.util.concurrent.TimeUnit

/** What a pair is doing right now, for the Sync screen. */
data class LiveSync(val pairId: Long, val phase: String, val done: Int, val total: Int, val bytes: Long, val totalBytes: Long, val current: String)

/** When a pair runs by itself. The empty one is what its kind does unless something else was chosen. */
enum class When(val id: String) {
    /** Shortly after a new photo; and every hour, for what couldn't be sent then. Photos only. */
    NEW(""),
    HOUR("hour"),
    DAY("day"),
    /** When the phone is on Wi-Fi again after it wasn't. */
    WIFI("wifi");

    companion object {
        fun of(p: SyncPair): When = entries.firstOrNull { it.id == p.runs && (it != NEW || p.photos) } ?: HOUR
    }
}

private val SyncPair.photos get() = local_uri.startsWith(MediaTree.PREFIX)

/** The first [at] (minutes after midnight) that comes after [after]; both in unix seconds. */
fun nextDaily(after: Long, at: Long, zone: ZoneId = ZoneId.systemDefault()): Long {
    val time = LocalTime.of((at / 60).toInt().coerceIn(0, 23), (at % 60).toInt())
    val day = Instant.ofEpochSecond(after).atZone(zone).toLocalDate()
    return listOf(day, day.plusDays(1)).map { ZonedDateTime.of(it, time, zone).toEpochSecond() }.firstOrNull { it > after } ?: ZonedDateTime.of(day.plusDays(2), time, zone).toEpochSecond()
}

/**
 * Schedules each pair on its own, with its own conditions (Wi-Fi only, charging only):
 * every hour, once a day, after new photos, or when Wi-Fi comes back.
 */
class SyncScheduler(private val context: Context, private val db: () -> BurrowDb) {
    private val wm get() = WorkManager.getInstance(context)
    private val cm get() = context.getSystemService(ConnectivityManager::class.java)
    private val prefs = context.getSharedPreferences("schedule", Context.MODE_PRIVATE)
    val live = MutableStateFlow<LiveSync?>(null)

    private fun constraints(p: SyncPair) = Constraints.Builder()
        .setRequiredNetworkType(if (p.wifi_only != 0L || When.of(p) == When.WIFI) NetworkType.UNMETERED else NetworkType.CONNECTED)
        .setRequiresCharging(p.charging_only != 0L)
        .setRequiresBatteryNotLow(true)
        .build()

    private fun pairs() = runCatching { db().pairQueries.all().executeAsList() }.getOrDefault(emptyList())

    /** Safe at every start of the app, also the one Android made for a run that is due. */
    fun reschedule() {
        val pairs = pairs()
        pairs.forEach(::schedule)
        val on = pairs.filter { it.enabled != 0L }.map { When.of(it) }
        if (When.NEW in on) watchPhotos() else wm.cancelUniqueWork(PHOTOS)
        watchWifi(When.WIFI in on)
    }

    private fun schedule(p: SyncPair) {
        val on = When.of(p)
        if (p.enabled == 0L || on == When.WIFI) wm.cancelUniqueWork("sync-${p.id}")
        if (p.enabled == 0L || on == When.HOUR || on == When.DAY) wm.cancelUniqueWork(soon(p.id))
        if (p.enabled == 0L || on == When.WIFI) return
        val req = PeriodicWorkRequestBuilder<SyncWorker>(if (on == When.DAY) 24 else 1, TimeUnit.HOURS)
            // each day anew: a day isn't always 24 hours, and a run that is overdue stays so
            .apply { if (on == When.DAY) setNextScheduleTimeOverride(nextDaily(p.ran, p.at) * 1000) else clearNextScheduleTimeOverride() }
            .setConstraints(constraints(p))
            .setInputData(workDataOf(SyncWorker.PAIR to p.id))
            .addTag(TAG)
            .build()
        wm.enqueueUniquePeriodicWork("sync-${p.id}", ExistingPeriodicWorkPolicy.UPDATE, req)
    }

    /** A daily run was tried; the next one is another day's. */
    fun ran(pairId: Long) {
        db().pairQueries.setRan(System.currentTimeMillis() / 1000, pairId)
        db().pairQueries.byId(pairId).executeAsOneOrNull()?.let(::schedule)
    }

    /** As soon as the pair's own conditions are met. */
    private fun soon(p: SyncPair) {
        val name = soon(p.id)
        // what is running now may have looked already, so it doesn't count for what came since
        val running = runCatching { wm.getWorkInfosForUniqueWork(name).get(5, TimeUnit.SECONDS) }.getOrDefault(emptyList()).let { all -> all.any { it.state == WorkInfo.State.RUNNING } && all.none { it.state == WorkInfo.State.BLOCKED } }
        wm.enqueueUniqueWork(name, if (running) ExistingWorkPolicy.APPEND_OR_REPLACE else ExistingWorkPolicy.KEEP, OneTimeWorkRequestBuilder<SyncWorker>().setConstraints(constraints(p)).setInputData(workDataOf(SyncWorker.PAIR to p.id)).addTag(TAG).build())
    }

    /** New photos or videos start a photo backup within a couple of minutes. [again]: it fires once, so what fired sets it anew. */
    private fun watchPhotos(again: Boolean = false) {
        val c = Constraints.Builder()
            .addContentUriTrigger(MediaStore.Images.Media.EXTERNAL_CONTENT_URI, true)
            .addContentUriTrigger(MediaStore.Video.Media.EXTERNAL_CONTENT_URI, true)
            .setTriggerContentUpdateDelay(30, TimeUnit.SECONDS)
            .setTriggerContentMaxDelay(2, TimeUnit.MINUTES)
            .build()
        // the start of the app may be what it caused: replaced now, it would never run
        wm.enqueueUniqueWork(PHOTOS, if (again) ExistingWorkPolicy.REPLACE else ExistingWorkPolicy.KEEP, OneTimeWorkRequestBuilder<SyncWorker>().setConstraints(c).setInputData(workDataOf(SyncWorker.PHOTOS_ONLY to true)).build())
    }

    fun newPhotos() {
        val waiting = pairs().filter { it.enabled != 0L && When.of(it) == When.NEW }
        waiting.forEach(::soon)
        if (waiting.isNotEmpty()) watchPhotos(again = true)
    }

    private var near: ConnectivityManager.NetworkCallback? = null

    /**
     * Android tells an app that isn't running when Wi-Fi is there, never that it went. So the
     * watch is due an hour after it last looked and then waits for Wi-Fi: away for longer, it
     * fires on coming back, and for a shorter time within that hour. While the app runs it
     * hears of it at once. A look reads one number and sends nothing.
     */
    @Synchronized private fun watchWifi(on: Boolean) {
        if (!on) {
            near?.let { n -> runCatching { cm.unregisterNetworkCallback(n) } }
            near = null
            prefs.edit().remove(SEEN).apply()
            wm.cancelUniqueWork(WIFI)
            return
        }
        // the Wi-Fi it was chosen on doesn't count as coming back
        if (!prefs.contains(SEEN)) prefs.edit().putString(SEEN, wifi().orEmpty()).apply()
        wm.enqueueUniquePeriodicWork(WIFI, ExistingPeriodicWorkPolicy.KEEP, PeriodicWorkRequestBuilder<SyncWorker>(1, TimeUnit.HOURS).setConstraints(Constraints.Builder().setRequiredNetworkType(NetworkType.UNMETERED).build()).setInputData(workDataOf(SyncWorker.WIFI to true)).build())
        lookForWifi()
        if (near == null) near = object : ConnectivityManager.NetworkCallback() {
            override fun onAvailable(network: Network) = lookForWifi()
        }.also { n -> runCatching { cm.registerNetworkCallback(NetworkRequest.Builder().addTransportType(NetworkCapabilities.TRANSPORT_WIFI).build(), n) } }
    }

    /** The Wi-Fi connection of this moment. Android numbers each one anew, and starts over when the phone does. */
    @Suppress("DEPRECATION")
    private fun wifi(): String? = runCatching {
        cm.allNetworks.firstOrNull { n -> cm.getNetworkCapabilities(n)?.let { it.hasTransport(NetworkCapabilities.TRANSPORT_WIFI) && !it.hasTransport(NetworkCapabilities.TRANSPORT_VPN) } == true }
            ?.let { "${Settings.Global.getInt(context.contentResolver, Settings.Global.BOOT_COUNT, 0)}/${it.networkHandle}" }
    }.getOrNull()

    @Synchronized fun lookForWifi() {
        val now = wifi() ?: return
        if (!prefs.contains(SEEN) || prefs.getString(SEEN, "") == now) return
        prefs.edit().putString(SEEN, now).apply()
        pairs().filter { it.enabled != 0L && When.of(it) == When.WIFI }.forEach(::soon)
    }

    /** What Android has for the pair: its own time, and a run that only waits for its conditions. */
    fun plans(pairId: Long): Flow<Pair<WorkInfo?, WorkInfo?>> = combine(wm.getWorkInfosForUniqueWorkFlow("sync-$pairId"), wm.getWorkInfosForUniqueWorkFlow(soon(pairId))) { a, b -> a.firstOrNull { !it.state.isFinished } to b.firstOrNull { !it.state.isFinished } }

    /** Syncs one pair (or all) now, honoring only the need for a network. */
    fun syncNow(pairId: Long? = null) {
        val req = OneTimeWorkRequestBuilder<SyncWorker>()
            .setConstraints(Constraints.Builder().setRequiredNetworkType(NetworkType.CONNECTED).build())
            .setInputData(if (pairId != null) workDataOf(SyncWorker.PAIR to pairId, SyncWorker.NOW to true) else workDataOf(SyncWorker.NOW to true))
            .build()
        wm.enqueueUniqueWork("sync-now-${pairId ?: "all"}", ExistingWorkPolicy.KEEP, req)
    }

    fun cancel(pairId: Long) {
        wm.cancelUniqueWork("sync-$pairId")
        wm.cancelUniqueWork("sync-now-$pairId")
        wm.cancelUniqueWork(soon(pairId))
    }

    companion object {
        const val TAG = "burrow-sync"
        const val PHOTOS = "photos-watch"
        const val WIFI = "wifi-watch"
        private const val SEEN = "wifi"
        private fun soon(id: Long) = "sync-soon-$id"
    }
}

class SyncWorker(context: Context, params: WorkerParameters) : CoroutineWorker(context, params) {
    private val g = context.graph

    override suspend fun getForegroundInfo(): ForegroundInfo = foreground("Syncing", "", 0, 0)

    private fun foreground(title: String, text: String, done: Long, total: Long) =
        ForegroundInfo(Notifications.ID_SYNC, g.notifications.progress(Notifications.SYNC, title, text, done, total), ServiceInfo.FOREGROUND_SERVICE_TYPE_DATA_SYNC)

    override suspend fun doWork(): Result {
        if (inputData.getBoolean(PHOTOS_ONLY, false)) { g.scheduler.newPhotos(); return Result.success() }
        if (inputData.getBoolean(WIFI, false)) { g.scheduler.lookForWifi(); return Result.success() }
        g.places.ready()
        val now = inputData.getBoolean(NOW, false)
        val one = inputData.getLong(PAIR, -1)
        val q = g.db.pairQueries
        val all = q.all().executeAsList().filter { p ->
            p.enabled != 0L && (one < 0 || p.id == one)
        }
        val fmt = SimpleDateFormat("yyyy-MM-dd HHmm", Locale.US)
        // a pair with this phone's own Burrow waits while the phone isn't paired
        val pairs = all.filter { it.place != Place.HOME || g.device.current != null }
        if (pairs.isEmpty()) return Result.success()
        var retry = false
        var skipped = false
        try {
            for (p in pairs) {
                // a scheduled run keeps to the pair's conditions even if the system starts it early
                if (!now && p.wifi_only != 0L && !g.places.network.unmetered()) { skipped = true; continue }
                if (p.place == Place.HOME) {
                    // a folder set up with one Burrow, a photo backup say, never goes to another
                    val here = g.device.current?.mark ?: continue
                    if (p.burrow.isNotEmpty() && !sameBurrow(p.burrow, here)) {
                        q.finished(p.last_sync, OTHER, p.id)
                        continue
                    }
                    if (p.burrow != here) q.setBurrow(here, p.id) // certificates change now and then
                }
                val conn = g.places.conn(p.place)
                if (conn == null) {
                    q.finished(p.last_sync, GONE, p.id)
                    continue
                }
                val device = g.nameAt(p.place)
                runCatching { setForeground(foreground("Syncing ${p.name}", "Checking", 0, 0)) }
                val tree = localTreeFor(applicationContext, p.local_uri)
                try {
                    val rep = conn.use { api -> SyncEngine(api, g.db, conflictTag = { "conflict $device ${fmt.format(Date())}" }).sync(p, tree) { pr ->
                        g.scheduler.live.value = LiveSync(p.id, pr.phase, pr.done, pr.total, pr.bytes, pr.totalBytes, pr.current)
                        val text = if (pr.total > 0) "${pr.phase} ${pr.done + 1} of ${pr.total}: ${pr.current.substringAfterLast('/')}" else pr.phase
                        runCatching { setForegroundAsync(foreground("Syncing ${p.name}", text, pr.bytes, pr.totalBytes)) }
                    } }
                    if (rep.errors.isNotEmpty()) {
                        g.notifications.alert(Notifications.ID_SYNC_PROBLEM, "Some files in ${p.name} didn't sync", rep.errors.take(3).joinToString("\n"))
                    }
                } catch (e: SecurityException) {
                    // the folder permission was taken back (or the photo permission): the pair can't run
                    q.finished(p.last_sync, "${BuildConfig.APP_NAME} lost access to this folder on the phone. Pick it again.", p.id)
                } catch (e: UnreachableException) {
                    if (p.place == Place.HOME) throw e
                    // one device that is asleep doesn't hold up folders on the others
                    q.finished(p.last_sync, e.message.orEmpty(), p.id)
                    retry = true
                } catch (e: AccountException) {
                    q.finished(p.last_sync, e.message.orEmpty(), p.id)
                } catch (e: ApiException) {
                    // Burrow refused this pair (its folder is gone, say): the engine noted why on the pair; go on with the others
                }
            }
        } catch (e: NotPairedException) {
            g.notifications.alert(Notifications.ID_REMOVED, "This phone was removed from $SERVER", "Pair it again to keep syncing.")
            return Result.failure()
        } catch (e: UnreachableException) {
            retry = true
        } catch (e: ChannelException) {
            retry = true
        } catch (e: java.io.IOException) {
            retry = true
        } finally {
            g.scheduler.live.value = null
        }
        if (retry && runAttemptCount < 5) return Result.retry()
        if (!now && one >= 0 && pairs.single().let { When.of(it) == When.DAY && !skipped }) g.scheduler.ran(one)
        return Result.success()
    }

    companion object {
        const val PAIR = "pair"
        const val GONE = "That device isn't sharing with this phone any more."
        const val OTHER = "This folder was set up with another server. To keep it on this one, remove it here and add it again."
        const val NOW = "now"
        const val PHOTOS_ONLY = "photos"
        const val WIFI = "wifi"
    }
}
