package io.github.xattribution.burrow.work

import android.app.Activity
import android.app.Application
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.os.Bundle
import androidx.core.app.NotificationCompat
import androidx.work.Constraints
import androidx.work.CoroutineWorker
import androidx.work.ExistingPeriodicWorkPolicy
import androidx.work.NetworkType
import androidx.work.PeriodicWorkRequestBuilder
import androidx.work.WorkManager
import androidx.work.WorkerParameters
import io.github.xattribution.burrow.AppGraph
import io.github.xattribution.burrow.BurrowApp
import io.github.xattribution.burrow.R
import io.github.xattribution.burrow.core.AccountPhase
import io.github.xattribution.burrow.graph
import io.github.xattribution.burrow.ui.MainActivity
import io.github.xattribution.burrow.ui.net.kindWord
import io.github.xattribution.burrow.ui.net.net
import io.github.xattribution.burrow.ui.net.newsOf
import io.github.xattribution.burrow.ui.net.placeOf
import io.github.xattribution.burrow.ui.net.plural
import io.github.xattribution.burrow.ui.net.stands
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.flow.collectLatest
import kotlinx.coroutines.flow.combine
import kotlinx.coroutines.flow.drop
import kotlinx.coroutines.launch
import java.util.concurrent.TimeUnit

/**
 * What the owner should hear without looking: a device wants to join, an AI asks for more
 * time, and files that arrived or stopped arriving. On screen the app says it itself; put
 * away, a notification does. The account keeps its line open for a minute after the app was
 * left; after that a look every quarter of an hour has to do, since nothing pushes to phones.
 */
class Notices(private val g: AppGraph) {
    private val app = g.app
    private val nm = app.getSystemService(NotificationManager::class.java)
    private val prefs = app.getSharedPreferences("notices", Context.MODE_PRIVATE)

    class News(val id: String, val text: String)

    private val told get() = prefs.getStringSet("told", emptySet()).orEmpty()
    private fun tell(ids: List<String>) { if (ids.isNotEmpty()) prefs.edit().putStringSet("told", (ids + told.toList()).distinct().take(500).toSet()).apply() }

    /** What ended or stands still and wasn't said yet; it counts as said from now on. */
    fun news(): List<News> {
        val now = System.currentTimeMillis() / 1000
        val all = g.net.inbound.value.orEmpty().flatMap { i ->
            i.link.arrivals.filter { it.updated > now - 2 * 86400 && (it.state == "done" || it.state == "left" || it.stands(now)) }.map { a ->
                val s = i.link.share
                News("${s.id}/${a.id}/${a.filesDone}/${if (a.stands(now)) "still" else a.state}", newsOf(i, a, if (s.outside) "the uploads of ${g.places.nameOf(i.place)}" else placeOf(g, i.place, s.path)))
            }
        }
        val fresh = all.filter { it.id !in told }
        tell(fresh.map { it.id })
        return fresh
    }

    /** How many of the app's windows are in front of someone. */
    @Volatile private var windows = 0
    private val showing get() = windows > 0

    fun start() {
        // a device that asks waits ten minutes, so that may show over other apps
        nm.createNotificationChannels(listOf(NotificationChannel(ASKS, "Questions", NotificationManager.IMPORTANCE_HIGH), NotificationChannel(ARRIVED, "Received files", NotificationManager.IMPORTANCE_DEFAULT)))
        app.registerActivityLifecycleCallbacks(object : Application.ActivityLifecycleCallbacks {
            override fun onActivityStarted(activity: Activity) { windows++ }
            override fun onActivityStopped(activity: Activity) { windows-- }
            override fun onActivityCreated(activity: Activity, savedInstanceState: Bundle?) {}
            override fun onActivityResumed(activity: Activity) {}
            override fun onActivityPaused(activity: Activity) {}
            override fun onActivitySaveInstanceState(activity: Activity, outState: Bundle) {}
            override fun onActivityDestroyed(activity: Activity) {}
        })
        g.scope.launch { g.account.state.collect { s -> if (!showing) joins(); s.joins.map { it.id }.let { now -> (shown - now.toSet()).forEach { id -> nm.cancel(id, JOIN); shown -= id } } } }
        g.scope.launch { combine(g.net.inbound, g.net.wishes) { a, b -> a to b }.drop(1).collectLatest { if (!showing) comeIn() } }
        schedule()
    }

    private val shown = java.util.Collections.synchronizedSet(mutableSetOf<String>())

    // Both are called from the background look and when news comes in. One at a time: who finds
    // something told already can rely on its being on the screen, before the system may stop the app.
    @Synchronized private fun joins() {
        for (j in g.account.state.value.joins) if (shown.add(j.id)) post(j.id, JOIN, "A new ${kindWord(j.kind)} wants to join", "Review it if it is yours.", j.id)
    }

    @Synchronized private fun comeIn() {
        if (!allowed(app)) return
        for (w in g.net.wishes.value) {
            val a = w.ask
            if ("ask/${a.share}/${a.asked}" in told) continue
            tell(listOf("ask/${a.share}/${a.asked}"))
            post(a.share, WISH, "${a.from.name.ifBlank { "An AI" }} asks for ${plural(a.hours.toLong().coerceAtLeast(1), "more hour", "more hours")}", listOf(a.title, a.why).filter { it.isNotBlank() }.joinToString("\n"), "devices") {
                addAction(0, "Allow", answer(w.place, a.share, true))
                addAction(0, "No", answer(w.place, a.share, false))
            }
        }
        for (n in news().takeLast(3)) post(n.id, FILES, n.text, "", "transfers")
    }

    private fun answer(place: String, share: String, yes: Boolean): PendingIntent = PendingIntent.getBroadcast(
        app, "$share$yes".hashCode(), Intent(app, AnswerReceiver::class.java).putExtra("place", place).putExtra("share", share).putExtra("yes", yes), PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT,
    )

    private fun post(tag: String, id: Int, title: String, text: String, ask: String, more: NotificationCompat.Builder.() -> Unit = {}) {
        if (!allowed(app)) return
        val open = PendingIntent.getActivity(app, ask.hashCode(), Intent(app, MainActivity::class.java).putExtra(ASK, ask).addFlags(Intent.FLAG_ACTIVITY_SINGLE_TOP), PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT)
        nm.notify(tag, id, NotificationCompat.Builder(app, if (id == FILES) ARRIVED else ASKS).setSmallIcon(R.drawable.ic_notification).setContentTitle(title).setContentText(text).setStyle(NotificationCompat.BigTextStyle().bigText(text)).setAutoCancel(true).setContentIntent(open).apply(more).build())
    }

    fun said(share: String) = nm.cancel(share, WISH)

    /** Asks the account and its devices once, for when no screen does. */
    suspend fun look() {
        g.places.ready()
        if (g.account.state.value.phase == AccountPhase.READY) try { g.account.reload() } catch (e: Exception) { if (e is CancellationException) throw e }
        g.places.ready()
        try { g.net.read() } catch (e: Exception) { if (e is CancellationException) throw e }
        if (!showing) { joins(); comeIn() }
    }

    private fun schedule() {
        val wm = WorkManager.getInstance(app)
        if (!prefs.getBoolean("on", true)) { wm.cancelUniqueWork("notices"); return }
        wm.enqueueUniquePeriodicWork("notices", ExistingPeriodicWorkPolicy.KEEP, PeriodicWorkRequestBuilder<NoticeWorker>(15, TimeUnit.MINUTES).setConstraints(Constraints.Builder().setRequiredNetworkType(NetworkType.CONNECTED).build()).build())
    }

    var on: Boolean
        get() = prefs.getBoolean("on", true)
        set(v) { prefs.edit().putBoolean("on", v).apply(); schedule() }

    companion object {
        const val ASK = "ask"
        private const val ASKS = "asks"
        private const val ARRIVED = "arrived"
        private const val JOIN = 11
        private const val WISH = 12
        private const val FILES = 13
        private val all = java.util.WeakHashMap<AppGraph, Notices>()
        fun of(g: AppGraph): Notices = synchronized(all) { all.getOrPut(g) { Notices(g) } }

        fun allowed(ctx: Context) = ctx.getSystemService(NotificationManager::class.java).areNotificationsEnabled() && of(ctx.graph).on
    }
}

/** The quarter-hourly look. */
class NoticeWorker(context: Context, params: WorkerParameters) : CoroutineWorker(context, params) {
    override suspend fun doWork(): Result {
        Notices.of(applicationContext.graph).look()
        return Result.success()
    }
}

/** Allow or No on the notification itself. */
class AnswerReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        val g = (context.applicationContext as BurrowApp).graphOrNull ?: return
        val share = intent.getStringExtra("share") ?: return
        val place = intent.getStringExtra("place") ?: return
        val done: PendingResult? = goAsync()
        g.scope.launch {
            try {
                g.places.ready()
                g.net.on(place) { it.answerMoreTime(share, intent.getBooleanExtra("yes", false)) }
                g.net.wishes.value = g.net.wishes.value.filter { it.ask.share != share }
                Notices.of(g).said(share)
            } catch (e: Exception) {
                g.notifications.alert(Notifications.ID_ANSWER, "Your answer didn’t get there", "Open Netspline and answer it under Devices.")
            } finally {
                done?.finish()
            }
        }
    }
}
