package io.github.xattribution.burrow

import android.app.Activity
import android.app.Application
import android.content.Context
import android.os.Bundle
import coil3.ImageLoader
import coil3.PlatformContext
import coil3.SingletonImageLoader
import io.github.xattribution.burrow.core.ConnectHttp
import io.github.xattribution.burrow.core.OkHttpConnect
import io.github.xattribution.burrow.data.KeyWrapper
import io.github.xattribution.burrow.data.KeystoreWrapper
import io.github.xattribution.burrow.data.PhoneAccess
import io.github.xattribution.burrow.ui.editionStarted
import io.github.xattribution.burrow.work.Problems
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

open class BurrowApp : Application(), SingletonImageLoader.Factory {
    lateinit var graph: AppGraph
        private set

    /** Null while the app is still starting: a content provider can be asked before that is done. */
    val graphOrNull: AppGraph? get() = if (::graph.isInitialized) graph else null

    override fun onCreate() {
        super.onCreate()
        val problems = Problems(this).also { it.catchCrashes() }
        graph = AppGraph(this, ::keyWrapper, ::phoneAccess, safeStart = problems.safeStart, connectUrl = connectUrl(), connectHttp = connectHttp())
        graph.documents.watch()
        graph.transfers.watch(graph.places, graph.connection.status, graph.scope)
        followUse()
        graph.notifications.createChannels()
        graph.scheduler.reschedule()
        editionStarted(graph)
        Thread {
            tidyCache()
            // uploads cut off by a crash or a reboot carry on from where they stopped
            runCatching {
                graph.outbox.start()
                if (graph.db.transferQueries.waiting().executeAsList().isNotEmpty()) graph.transfers.kick()
            }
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

    /** Files opened to look at are kept a day. What waits to be sent is the outbox's and stays. */
    private fun tidyCache() {
        val now = System.currentTimeMillis()
        cacheDir.resolve("open").listFiles()?.filter { now - it.lastModified() > 86_400_000 }?.forEach { it.delete() }
    }

    /** Keeps the connection for account changes while the app is on screen, and for a minute after. */
    private fun followUse() {
        registerActivityLifecycleCallbacks(object : ActivityLifecycleCallbacks {
            private var showing = 0
            private var later: Job? = null
            override fun onActivityStarted(activity: Activity) {
                showing++
                later?.cancel()
                graph.account.setActive(true)
            }

            override fun onActivityStopped(activity: Activity) {
                if (--showing > 0) return
                later = graph.scope.launch {
                    delay(60_000)
                    graph.account.setActive(false)
                }
            }

            override fun onActivityCreated(activity: Activity, savedInstanceState: Bundle?) {}
            override fun onActivityResumed(activity: Activity) {}
            override fun onActivityPaused(activity: Activity) {}
            override fun onActivitySaveInstanceState(activity: Activity, outState: Bundle) {}
            override fun onActivityDestroyed(activity: Activity) {}
        })
    }

    /** The Connect server to sign in to; empty in the edition without accounts (tests swap it out). */
    open fun connectUrl(): String = BuildConfig.CONNECT_URL

    /** The way to the Connect server (tests put trouble on it). */
    open fun connectHttp(): ConnectHttp = OkHttpConnect()

    /** Whether the app may read all of the phone's storage (tests swap it out). */
    open fun phoneAccess(): Boolean = PhoneAccess.granted(this)

    /** Where keys and passwords are sealed: the Android Keystore (tests swap it out). */
    open fun keyWrapper(alias: String = "burrow-device-key"): KeyWrapper = KeystoreWrapper(alias)

    override fun newImageLoader(context: PlatformContext): ImageLoader = graph.imageLoader()
}

val Context.graph: AppGraph get() = (applicationContext as BurrowApp).graph
