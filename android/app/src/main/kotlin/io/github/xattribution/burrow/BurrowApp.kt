package io.github.xattribution.burrow

import android.app.Application
import android.content.Context
import coil3.ImageLoader
import coil3.PlatformContext
import coil3.SingletonImageLoader
import io.github.xattribution.burrow.data.KeyWrapper
import io.github.xattribution.burrow.data.KeystoreWrapper
import io.github.xattribution.burrow.data.PhoneAccess
import io.github.xattribution.burrow.work.Problems
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

open class BurrowApp : Application(), SingletonImageLoader.Factory {
    lateinit var graph: AppGraph
        private set

    override fun onCreate() {
        super.onCreate()
        val problems = Problems(this).also { it.catchCrashes() }
        graph = AppGraph(this, ::keyWrapper, ::phoneAccess, safeStart = problems.safeStart)
        graph.notifications.createChannels()
        graph.scheduler.reschedule()
        Thread {
            tidyCache()
            // uploads cut off by a crash or a reboot carry on from where they stopped
            runCatching { if (graph.db.transferQueries.next().executeAsOneOrNull() != null) graph.transfers.kick() }
        }.start()
        reportProblems(problems)
    }

    /** Reads how the last runs ended and sends any reports to Burrow, off the main thread. */
    open fun reportProblems(problems: Problems) {
        CoroutineScope(SupervisorJob() + Dispatchers.IO).launch {
            runCatching { problems.collectExits() }
            delay(5_000) // after the app's own first calls
            if (graph.device.current != null) runCatching { problems.send(graph.connection) }
        }
    }

    /** Files opened in other apps are kept a day; copies waiting to upload, a week. */
    private fun tidyCache() {
        val now = System.currentTimeMillis()
        cacheDir.resolve("open").listFiles()?.filter { now - it.lastModified() > 86_400_000 }?.forEach { it.delete() }
        cacheDir.resolve("outbox").listFiles()?.filter { now - it.lastModified() > 7 * 86_400_000L }?.forEach { it.deleteRecursively() }
    }

    /** Whether Burrow may read all of the phone's storage (tests swap it out). */
    open fun phoneAccess(): Boolean = PhoneAccess.granted(this)

    /** Where keys and passwords are sealed: the Android Keystore (tests swap it out). */
    open fun keyWrapper(alias: String = "burrow-device-key"): KeyWrapper = KeystoreWrapper(alias)

    override fun newImageLoader(context: PlatformContext): ImageLoader = graph.imageLoader()
}

val Context.graph: AppGraph get() = (applicationContext as BurrowApp).graph
