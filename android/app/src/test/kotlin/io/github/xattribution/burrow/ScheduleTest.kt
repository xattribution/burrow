package io.github.xattribution.burrow

import android.net.ConnectivityManager
import android.net.NetworkCapabilities
import android.net.NetworkInfo
import androidx.test.core.app.ApplicationProvider
import androidx.work.NetworkType
import androidx.work.WorkInfo
import androidx.work.WorkManager
import androidx.work.testing.TestListenableWorkerBuilder
import androidx.work.workDataOf
import io.github.xattribution.burrow.data.MediaTree
import io.github.xattribution.burrow.data.Place
import io.github.xattribution.burrow.work.SyncScheduler
import io.github.xattribution.burrow.work.SyncWorker
import io.github.xattribution.burrow.work.When
import io.github.xattribution.burrow.work.nextDaily
import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.Shadows.shadowOf
import org.robolectric.shadows.ShadowNetwork
import org.robolectric.shadows.ShadowNetworkCapabilities
import java.time.ZoneId
import java.time.ZonedDateTime

/** When a folder is kept up: what was chosen is what Android is asked for. */
@RunWith(RobolectricTestRunner::class)
class ScheduleTest {
    private val app = ApplicationProvider.getApplicationContext<TestApp>()
    private val g = app.graph
    private val q get() = g.db.pairQueries
    private val now get() = System.currentTimeMillis() / 1000

    private fun folder(uri: String = MediaTree.ALL, wifi: Boolean = true, charging: Boolean = false, on: When = When.NEW, at: Long = 120, ran: Long = now): Long {
        q.insertAt("Photos", uri, "Photos", "PHOTOS", "backup", if (wifi) 1 else 0, if (charging) 1 else 0, 1, Place.HOME)
        val id = q.lastId().executeAsOne()
        q.setWhen(on.id, at, ran, id)
        return id
    }

    private fun works(name: String) = WorkManager.getInstance(app).getWorkInfosForUniqueWork(name).get().filter { !it.state.isFinished }
    private fun work(vararg input: Pair<String, Any?>) = runBlocking { TestListenableWorkerBuilder<SyncWorker>(app).setInputData(workDataOf(*input)).build().doWork() }

    @Test
    fun aTimeOfDay() {
        val zone = ZoneId.of("Europe/Berlin")
        fun at(s: String) = ZonedDateTime.parse(s).toEpochSecond()
        assertEquals(at("2026-05-02T02:00+02:00"), nextDaily(at("2026-05-01T15:00+02:00"), 120, zone))
        assertEquals("not yet that day", at("2026-05-01T16:30+02:00"), nextDaily(at("2026-05-01T15:00+02:00"), 990, zone))
        assertEquals("the day after the one that was done", at("2026-05-02T02:00+02:00"), nextDaily(at("2026-05-01T02:00+02:00"), 120, zone))
        assertEquals("the hour that a night in spring leaves out", at("2026-03-29T03:30+02:00"), nextDaily(at("2026-03-28T12:00+01:00"), 150, zone))
    }

    /** Android starts the app for the run that is due. That start must not put it off to the next day. */
    @Test
    fun aDailyRunThatIsDueStaysDue() {
        val passed = ZonedDateTime.now().minusMinutes(5).let { it.hour * 60L + it.minute }
        val id = folder(on = When.DAY, at = passed, ran = now - 86_400)
        g.scheduler.reschedule()
        works("sync-$id").single().let { assertTrue("$it ${it.nextScheduleTimeMillis - System.currentTimeMillis()}", it.nextScheduleTimeMillis <= System.currentTimeMillis()) }
        // tried, though the server didn't answer: the next one is tomorrow's
        q.setRan(now, id)
        g.scheduler.reschedule()
        assertTrue(works("sync-$id").single().nextScheduleTimeMillis > System.currentTimeMillis() + 23 * 3_600_000L)
        assertEquals(NetworkType.UNMETERED, works("sync-$id").single().constraints.requiredNetworkType)
        // and back to every hour
        q.setWhen(When.HOUR.id, passed, now, id)
        g.scheduler.reschedule()
        assertEquals(3_600_000L, works("sync-$id").single().periodicityInfo!!.repeatIntervalMillis)
        assertTrue(works("sync-$id").single().nextScheduleTimeMillis <= System.currentTimeMillis() + 3_600_000L)
    }

    /** A new photo starts what waits for one, under that folder's own conditions; others keep their time. */
    @Test
    fun aNewPhoto() {
        val a = folder(charging = true)
        val b = folder(on = When.DAY)
        val c = folder(uri = "file:///sdcard/Trips")
        g.scheduler.reschedule()
        assertEquals(1, works(SyncScheduler.PHOTOS).size)
        val watch = works(SyncScheduler.PHOTOS).single().id
        g.scheduler.reschedule()
        assertEquals("a start of the app leaves the watch as it is: it may be what started it", watch, works(SyncScheduler.PHOTOS).single().id)
        work(SyncWorker.PHOTOS_ONLY to true)
        val soon = works("sync-soon-$a").single()
        assertEquals(WorkInfo.State.ENQUEUED, soon.state)
        assertTrue(soon.constraints.requiresCharging())
        assertEquals(NetworkType.UNMETERED, soon.constraints.requiredNetworkType)
        assertEquals(0, works("sync-soon-$b").size + works("sync-soon-$c").size)
        assertEquals("it watches for the next one", 1, works(SyncScheduler.PHOTOS).size)
        work(SyncWorker.PHOTOS_ONLY to true)
        assertEquals(1, works("sync-soon-$a").size)
        q.setWhen(When.HOUR.id, 0, now, a)
        g.scheduler.reschedule()
        assertEquals("nothing waits for photos now", 0, works(SyncScheduler.PHOTOS).size + works("sync-soon-$a").size)
    }

    /** Wi-Fi counts as back when it is another connection than the one seen last, not each time someone looks. */
    @Test
    fun wifiThatComesBack() {
        val cm = app.getSystemService(ConnectivityManager::class.java)
        fun network(n: Int, transport: Int, on: Boolean = true) {
            val net = ShadowNetwork.newInstance(n)
            if (!on) { shadowOf(cm).removeNetwork(net); return }
            shadowOf(cm).addNetwork(net, org.robolectric.shadows.ShadowNetworkInfo.newInstance(NetworkInfo.DetailedState.CONNECTED, ConnectivityManager.TYPE_WIFI, 0, true, NetworkInfo.State.CONNECTED))
            shadowOf(cm).setNetworkCapabilities(net, ShadowNetworkCapabilities.newInstance().also { c -> shadowOf(c).addTransportType(transport) })
        }
        shadowOf(cm).clearAllNetworks()
        network(101, NetworkCapabilities.TRANSPORT_WIFI)
        val id = folder(on = When.WIFI, wifi = false)
        g.scheduler.reschedule()
        assertEquals("on it already when it was chosen", 0, works("sync-soon-$id").size)
        assertEquals("no hourly run", 0, works("sync-$id").size)
        assertEquals(NetworkType.UNMETERED, works(SyncScheduler.WIFI).single().constraints.requiredNetworkType)
        work(SyncWorker.WIFI to true)
        assertEquals(0, works("sync-soon-$id").size)
        network(101, 0, on = false)
        network(102, NetworkCapabilities.TRANSPORT_CELLULAR)
        work(SyncWorker.WIFI to true)
        assertEquals("away", 0, works("sync-soon-$id").size)
        network(103, NetworkCapabilities.TRANSPORT_WIFI)
        work(SyncWorker.WIFI to true)
        assertEquals("it never runs over mobile data", NetworkType.UNMETERED, works("sync-soon-$id").single().constraints.requiredNetworkType)
        WorkManager.getInstance(app).cancelUniqueWork("sync-soon-$id").result.get()
        g.scheduler.reschedule()
        assertEquals("once for each time", 0, works("sync-soon-$id").size)
        q.setWhen(When.NEW.id, 0, now, id)
        g.scheduler.reschedule()
        assertEquals(0, works(SyncScheduler.WIFI).size)
    }
}
