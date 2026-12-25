package io.github.xattribution.burrow

import android.app.Application
import android.os.Build
import app.cash.sqldelight.driver.android.AndroidSqliteDriver
import coil3.ImageLoader
import coil3.disk.DiskCache
import coil3.memory.MemoryCache
import coil3.request.crossfade
import io.github.xattribution.burrow.core.db.BurrowDb
import io.github.xattribution.burrow.core.AccountClient
import io.github.xattribution.burrow.core.ConnectHttp
import io.github.xattribution.burrow.core.OkHttpConnect
import io.github.xattribution.burrow.data.AccountFiles
import io.github.xattribution.burrow.data.Connection
import io.github.xattribution.burrow.data.DeviceStore
import io.github.xattribution.burrow.data.Documents
import io.github.xattribution.burrow.data.KeyWrapper
import io.github.xattribution.burrow.data.Place
import io.github.xattribution.burrow.data.Places
import io.github.xattribution.burrow.data.Tether
import io.github.xattribution.burrow.media.FileImageFetcher
import io.github.xattribution.burrow.media.ThumbFetcher
import io.github.xattribution.burrow.work.Notifications
import io.github.xattribution.burrow.work.Outbox
import io.github.xattribution.burrow.work.SyncScheduler
import io.github.xattribution.burrow.work.Transfers
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import okio.Path.Companion.toOkioPath

/** The app's long-lived pieces, made once per process. */
class AppGraph(val app: Application, keyWrapper: (String) -> KeyWrapper, val phoneAccess: () -> Boolean, safeStart: Boolean = false, val connectUrl: String = "", connectHttp: ConnectHttp = OkHttpConnect()) {
    val scope = CoroutineScope(SupervisorJob() + Dispatchers.Default)
    val db: BurrowDb by lazy { BurrowDb(AndroidSqliteDriver(BurrowDb.Schema, app, "burrow.db")) }
    val device = DeviceStore(app, keyWrapper("burrow-device-key"))
    val tether = Tether(app.filesDir.resolve("tether"), { device.current?.info?.deviceName?.ifBlank { null } ?: Build.MODEL })
        .also { if (safeStart) it.disable() }
    val connection = Connection(app, device, tether)
    val account = AccountClient(
        AccountFiles(app, keyWrapper("burrow-account")), connectHttp, connectUrl, kind = "android",
        defaultName = Build.MODEL, model = "${Build.MANUFACTURER} ${Build.MODEL}".trim(), version = BuildConfig.VERSION_NAME, scope = scope, scheme = BuildConfig.SCHEME,
    )
    val places = Places(app, connection, tether, keyWrapper, phoneAccess, device, account, scope) { outbox }
    val notifications = Notifications(app)
    val scheduler = SyncScheduler(app) { db }
    private val mark = { device.current?.mark.orEmpty() }
    init {
        connection.leaving = { mark().let { if (it.isNotEmpty()) db.pairQueries.claim(it) } }
    }
    val transfers = Transfers(app, mark) { db }
    val outbox: Outbox = Outbox(app, { db }, mark) { transfers.kick() }
    val documents = Documents.of(this)

    /** What this phone is called at a place, for the names of copies made there. */
    fun nameAt(place: String): String =
        (if (place.startsWith(Place.DEVICE)) account.state.value.name else device.current?.info?.deviceName)?.ifBlank { null } ?: Build.MODEL

    fun imageLoader(): ImageLoader = ImageLoader.Builder(app)
        .components {
            add(ThumbFetcher.Factory(places), ThumbFetcher.Thumb::class)
            add(ThumbFetcher.ThumbKeyer())
            add(FileImageFetcher.Factory(places), FileImageFetcher.Image::class)
            add(FileImageFetcher.ImageKeyer())
        }
        .memoryCache { MemoryCache.Builder().maxSizePercent(app, 0.2).build() }
        .diskCache { DiskCache.Builder().directory(app.cacheDir.resolve("images").toOkioPath()).maxSizeBytes(256L shl 20).build() }
        .crossfade(true)
        .build()
}
