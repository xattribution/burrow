package io.github.xattribution.burrow

import android.Manifest
import android.app.Activity
import android.content.Intent
import android.net.Uri
import android.provider.Settings
import androidx.compose.ui.test.junit4.createEmptyComposeRule
import io.github.xattribution.burrow.data.Place
import io.github.xattribution.burrow.ui.MainActivity
import io.github.xattribution.burrow.work.SyncScheduler
import io.github.xattribution.burrow.work.When
import org.junit.After
import org.junit.AfterClass
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.BeforeClass
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.GraphicsMode

/** What the phone lets the app do: asked once after signing in, and what a backup does with it. */
@RunWith(RobolectricTestRunner::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class AllowTest {
    companion object {
        lateinit var server: TestServer
        @BeforeClass @JvmStatic fun up() { server = TestServer(); TestApp.connect = "https://127.0.0.1:1" }
        @AfterClass @JvmStatic fun down() { TestApp.connect = ""; server.close() }
        private const val STEP = "Allow access on this phone"
    }

    @get:Rule
    val compose = createEmptyComposeRule()
    private val s by lazy { Screens(compose, "phone") }
    private val g get() = s.app.graph
    private val asked get() = s.app.getSharedPreferences("allow", 0)

    @After
    fun close() { s.close(); s.app.allFiles = false }

    private fun signIn() {
        s.launch(Intent(Intent.ACTION_VIEW, Uri.parse(server.pairingLink()), s.app, MainActivity::class.java))
        s.waitFor("Connect to this server?")
        s.press("Connect")
    }

    /** Answers the system's windows for permissions. */
    private fun answer(vararg yes: String): List<String> {
        var all = emptyList<String>()
        s.scenario!!.onActivity { a ->
            val r = shadowOf(a).lastRequestedPermission
            all = r.requestedPermissions.toList()
            shadowOf(s.app).grantPermissions(*yes)
            a.onRequestPermissionsResult(r.requestCode, r.requestedPermissions, r.requestedPermissions.map { a.checkSelfPermission(it) }.toIntArray())
        }
        compose.waitForIdle()
        return all
    }

    @Test
    fun askedOnceRightAfterSigningIn() {
        asked.edit().clear().commit()
        signIn()
        s.waitFor(STEP)
        assertTrue(s.texts().none { it == "DOCS" })
        assertEquals(listOf(STEP, "Photos and videos", "Notifications", "All files", "Continue", "Not now"), s.texts())
        s.shots("allow")
        while (shadowOf(s.app).nextStartedActivity != null) Unit
        s.press("Continue")
        // photos and notifications in one go, one window after the other
        val photos = arrayOf(Manifest.permission.READ_MEDIA_IMAGES, Manifest.permission.READ_MEDIA_VIDEO, Manifest.permission.ACCESS_MEDIA_LOCATION)
        assertEquals(photos.toList() + Manifest.permission.POST_NOTIFICATIONS, answer(*photos))
        // then the one thing Android has a page for, not a window: this app's own, not the list of all
        val page = shadowOf(s.app).nextStartedActivity
        assertEquals(Settings.ACTION_MANAGE_APP_ALL_FILES_ACCESS_PERMISSION to "package:${s.app.packageName}", page.action to page.dataString)
        s.app.allFiles = true
        s.scenario!!.onActivity { a -> shadowOf(a).receiveResult(page, Activity.RESULT_CANCELED, null) }
        s.waitFor("DOCS")
        s.waitFor("On this phone")
        assertFalse(s.texts().any { it == "Allow" })
        s.scenario!!.recreate()
        s.waitFor("DOCS")
        assertTrue(s.texts().none { it == STEP })
    }

    /** No to everything is an answer: nothing asks again until a backup needs the photos, and then there is a way. */
    @Test
    fun refused() {
        asked.edit().clear().commit()
        signIn()
        s.waitFor(STEP)
        s.press("Not now")
        s.waitFor("DOCS")
        assertTrue(asked.getBoolean("asked", false))
        s.scenario!!.recreate()
        s.waitFor("DOCS")
        assertTrue(s.texts().none { it == STEP })

        s.more("Backup")
        s.press("Add folder")
        s.press("Choose a folder")
        s.press("My server")
        s.press("PHOTOS")
        s.press("Save in PHOTOS")
        s.press("Start")
        answer()
        s.waitFor("Allow Netspline all photos and videos")
        s.shots("backup-refused")
        s.press("Open Android’s settings")
        assertEquals(Settings.ACTION_APPLICATION_DETAILS_SETTINGS, shadowOf(s.app).nextStartedActivity.action)
    }

    /** A backup's time: chosen when it is made or later, and what the page says is what Android was asked for. */
    @Test
    fun whenABackupRuns() {
        s.app.allFiles = true
        signIn()
        s.waitFor("DOCS")
        s.more("Backup")
        s.press("Add folder")
        s.waitFor("After new photos")
        s.press("Choose a folder")
        s.press("My server")
        s.press("PHOTOS")
        s.press("Save in PHOTOS")
        s.waitFor("PHOTOS")
        s.shots("backup-add")
        s.press("Start")
        answer()
        s.waitFor("Next run")
        fun pair() = g.db.pairQueries.all().executeAsList().single()
        fun works(name: String) = androidx.work.WorkManager.getInstance(s.app).getWorkInfosForUniqueWork(name).get().filter { !it.state.isFinished }
        assertEquals(When.NEW, When.of(pair()))
        assertEquals(1, works(SyncScheduler.PHOTOS).size)
        s.shots("backup-photos")

        s.press(androidx.compose.ui.test.hasContentDescription("When it runs"))
        s.waitFor("When Wi-Fi comes back")
        s.shots("backup-when")
        s.press("Every day")
        s.waitFor("Tomorrow after")
        val at = works("sync-${pair().id}").single().nextScheduleTimeMillis
        assertTrue(at > System.currentTimeMillis())
        s.shots("backup-daily")
        s.press("2:00 AM")
        s.waitFor("Every day at")
        s.shots("backup-time")
        s.press("Set")
        s.press(androidx.compose.ui.test.hasContentDescription("When it runs"))
        s.press("When Wi-Fi comes back")
        s.until { When.of(pair()) == When.WIFI }
        s.gone("Only on Wi-Fi")
        assertEquals(1, works(SyncScheduler.WIFI).size)
        assertEquals(0, works("sync-${pair().id}").size)
        s.shots("backup-wifi")
        s.press("Pause")
        s.waitFor("Paused")
        s.until { works(SyncScheduler.WIFI).isEmpty() }
        assertEquals(1, g.places.list.value.count { it is Place.Home })
    }
}
