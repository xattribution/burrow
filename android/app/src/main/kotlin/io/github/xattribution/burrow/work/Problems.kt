package io.github.xattribution.burrow.work

import android.app.ActivityManager
import android.app.Application
import android.app.ApplicationExitInfo
import android.content.Context
import android.os.Build
import android.os.Handler
import android.os.Looper
import android.os.Process
import android.util.Log
import io.github.xattribution.burrow.BuildConfig
import io.github.xattribution.burrow.data.Connection
import java.io.File
import java.io.PrintWriter
import java.io.StringWriter
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale
import java.util.TimeZone

/**
 * What went wrong in earlier runs, and getting going again after it.
 *
 * - A crash in Kotlin code is written down before the process dies.
 * - On Android 11 and later, the next start also reads Android's own record of how
 *   the last runs ended: freezes (ANRs, with every thread's stack), native crashes
 *   (the tethersys library), being killed for memory.
 * - Reports are sent to Burrow when the phone next reaches it, then deleted here.
 * - Two runs in a row that died within a minute of starting mean something at
 *   startup keeps failing: the next run starts without "Reach from anywhere"
 *   (tethersys, the one native part), so the rest of the app still works.
 */
class Problems(private val app: Application) {
    private val dir = File(app.filesDir, "problems").apply { mkdirs() }
    private val prefs = app.getSharedPreferences("problems", Context.MODE_PRIVATE)
    private val started = System.currentTimeMillis()

    /** True when this run started in safe mode, without tethersys. */
    val safeStart: Boolean

    init {
        val lastStart = prefs.getLong("lastStart", 0)
        val lastHealthy = prefs.getLong("lastHealthy", 0)
        val endedBadly = prefs.getBoolean("crashed", false) || lastExitWasFailure(lastStart)
        val quick = if (lastStart > 0 && lastHealthy < lastStart && endedBadly) prefs.getInt("quickFails", 0) + 1 else 0
        safeStart = quick >= 2
        prefs.edit().putLong("lastStart", started).putInt("quickFails", quick).putBoolean("crashed", false).apply()
        if (safeStart) write("safe-start", "${BuildConfig.APP_NAME} started without Reach from anywhere: the last $quick runs ended within a minute of starting.")
        // a run that lasts a minute is a good one
        Handler(Looper.getMainLooper()).postDelayed({ prefs.edit().putLong("lastHealthy", System.currentTimeMillis()).putInt("quickFails", 0).apply() }, 60_000)
    }

    /** Writes down any crash before the process dies, then lets Android handle it as usual. */
    fun catchCrashes() {
        val previous = Thread.getDefaultUncaughtExceptionHandler()
        Thread.setDefaultUncaughtExceptionHandler { thread, e ->
            runCatching {
                prefs.edit().putBoolean("crashed", true).commit() // now: the process is about to die
                val sw = StringWriter()
                e.printStackTrace(PrintWriter(sw))
                write("crash", "Crash on thread \"${thread.name}\", ${(System.currentTimeMillis() - started) / 1000}s after start\n\n$sw")
            }
            previous?.uncaughtException(thread, e) ?: Process.killProcess(Process.myPid())
        }
    }

    /** Reports how recent runs ended, where Android says it went wrong. */
    fun collectExits() {
        if (Build.VERSION.SDK_INT < 30) return
        val am = app.getSystemService(ActivityManager::class.java) ?: return
        val seen = prefs.getLong("exitsSeen", 0)
        val exits = runCatching { am.getHistoricalProcessExitReasons(app.packageName, 0, 16) }.getOrDefault(emptyList())
        for (x in exits.filter { it.timestamp > seen }.sortedBy { it.timestamp }) {
            if (x.reason !in interesting) continue
            val trace = if (x.reason == ApplicationExitInfo.REASON_ANR) {
                runCatching { x.traceInputStream?.use { s -> s.readBytes().let { b -> String(b, 0, minOf(b.size, 400_000)) } } }.getOrNull()
            } else null
            write(
                "exit-${reasonName(x.reason)}",
                buildString {
                    appendLine("The app ended: ${reasonName(x.reason)} (${x.description ?: "no description"})")
                    appendLine("At: ${stamp(x.timestamp)}, process ${x.processName}, importance ${x.importance}, memory ${x.pss / 1024} MB (pss)")
                    if (trace != null) appendLine().appendLine(trace)
                },
            )
        }
        exits.maxOfOrNull { it.timestamp }?.let { prefs.edit().putLong("exitsSeen", maxOf(it, seen)).apply() }
    }

    /** Sends what has been written down; what Burrow took is deleted here. */
    suspend fun send(conn: Connection) {
        val files = dir.listFiles()?.sortedBy { it.name }.orEmpty()
        for (f in files) {
            try {
                conn.use { it.sendReport(f.nameWithoutExtension.substringAfter('_'), f.readText(), BuildConfig.VERSION_NAME) }
                f.delete()
            } catch (e: Exception) {
                if (e is kotlinx.coroutines.CancellationException) throw e
                return // not reachable now; try again next start
            }
        }
    }

    private fun lastExitWasFailure(since: Long): Boolean {
        if (Build.VERSION.SDK_INT < 30 || since == 0L) return false
        val am = app.getSystemService(ActivityManager::class.java) ?: return false
        val last = runCatching { am.getHistoricalProcessExitReasons(app.packageName, 0, 1) }.getOrNull()?.firstOrNull() ?: return false
        return last.timestamp >= since && last.reason in failures
    }

    private fun write(kind: String, text: String) {
        runCatching {
            // the newest 30 at most, in case the phone can't reach Burrow for a long time
            dir.listFiles()?.sortedBy { it.name }?.dropLast(29)?.forEach { it.delete() }
            val header = "${BuildConfig.APP_NAME} ${BuildConfig.VERSION_NAME} on ${Build.MANUFACTURER} ${Build.MODEL}, Android ${Build.VERSION.RELEASE} (API ${Build.VERSION.SDK_INT})\n"
            File(dir, "${System.currentTimeMillis()}_$kind.txt").writeText(header + text)
        }.onFailure { Log.w(TAG, "could not write a problem report", it) }
    }

    private fun stamp(ms: Long) = SimpleDateFormat("yyyy-MM-dd HH:mm:ss 'UTC'", Locale.US).apply { timeZone = TimeZone.getTimeZone("UTC") }.format(Date(ms))

    companion object {
        const val TAG = "BurrowProblems"

        private val failures = setOf(
            ApplicationExitInfo.REASON_CRASH,
            ApplicationExitInfo.REASON_CRASH_NATIVE,
            ApplicationExitInfo.REASON_ANR,
            ApplicationExitInfo.REASON_INITIALIZATION_FAILURE,
        )
        private val interesting = failures + setOf(
            ApplicationExitInfo.REASON_EXCESSIVE_RESOURCE_USAGE,
            ApplicationExitInfo.REASON_LOW_MEMORY,
            ApplicationExitInfo.REASON_DEPENDENCY_DIED,
        )

        fun reasonName(r: Int) = when (r) {
            ApplicationExitInfo.REASON_ANR -> "freeze"
            ApplicationExitInfo.REASON_CRASH -> "crash"
            ApplicationExitInfo.REASON_CRASH_NATIVE -> "native-crash"
            ApplicationExitInfo.REASON_INITIALIZATION_FAILURE -> "start-failure"
            ApplicationExitInfo.REASON_EXCESSIVE_RESOURCE_USAGE -> "too-much-resource-use"
            ApplicationExitInfo.REASON_LOW_MEMORY -> "low-memory"
            ApplicationExitInfo.REASON_DEPENDENCY_DIED -> "dependency-died"
            else -> "reason-$r"
        }
    }
}
