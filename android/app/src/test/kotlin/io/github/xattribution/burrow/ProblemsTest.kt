package io.github.xattribution.burrow

import android.content.Context
import androidx.test.core.app.ApplicationProvider
import io.github.xattribution.burrow.work.Problems
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import java.io.File

/** Crashes are written down, and a run that keeps dying at startup starts without tethersys. */
@RunWith(RobolectricTestRunner::class)
class ProblemsTest {
    private val app = ApplicationProvider.getApplicationContext<TestApp>()
    private val prefs = app.getSharedPreferences("problems", Context.MODE_PRIVATE)
    private val dir = File(app.filesDir, "problems")

    @Test
    fun crashesAreWrittenDownAndHandedOn() {
        var handedOn: Throwable? = null
        val before = Thread.getDefaultUncaughtExceptionHandler()
        try {
            Thread.setDefaultUncaughtExceptionHandler { _, e -> handedOn = e }
            Problems(app).catchCrashes()
            val boom = IllegalStateException("boom")
            Thread.getDefaultUncaughtExceptionHandler()!!.uncaughtException(Thread.currentThread(), boom)
            assertEquals("Android still gets the crash", boom, handedOn)
            val report = dir.listFiles()!!.single { it.name.endsWith("_crash.txt") }.readText()
            assertTrue(report, report.contains("IllegalStateException: boom") && report.contains(BuildConfig.APP_NAME + " "))
            assertTrue(prefs.getBoolean("crashed", false))
        } finally {
            Thread.setDefaultUncaughtExceptionHandler(before)
        }
    }

    @Test
    fun twoQuickFailuresInARowStartSafely() {
        prefs.edit().clear().commit()
        assertFalse(Problems(app).safeStart)
        // the run above crashed before it had lived a minute
        prefs.edit().putBoolean("crashed", true).commit()
        assertFalse("one quick crash isn't a pattern", Problems(app).safeStart)
        prefs.edit().putBoolean("crashed", true).commit()
        val p = Problems(app)
        assertTrue(p.safeStart)
        assertTrue(dir.listFiles()!!.any { it.name.endsWith("_safe-start.txt") })
        // a run that lasted counts as healthy again
        prefs.edit().putLong("lastHealthy", System.currentTimeMillis() + 1000).commit()
        assertFalse(Problems(app).safeStart)
    }

    @Test
    fun aSafeStartLeavesTethersysOff() {
        val g = AppGraph(app, { app.keyWrapper(it) }, { false }, safeStart = true)
        assertFalse(g.tether.usable)
    }
}
