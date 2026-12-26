package io.github.xattribution.burrow

import android.app.NotificationManager
import androidx.compose.ui.test.ExperimentalTestApi
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.junit4.createEmptyComposeRule
import androidx.work.testing.TestListenableWorkerBuilder
import io.github.xattribution.burrow.core.AccountPhase
import io.github.xattribution.burrow.core.OkHttpConnect
import io.github.xattribution.burrow.data.Place
import io.github.xattribution.burrow.testing.NasWorld
import io.github.xattribution.burrow.ui.net.SharePane
import io.github.xattribution.burrow.ui.net.Appearance
import io.github.xattribution.burrow.ui.net.net
import io.github.xattribution.burrow.work.TransferWorker
import kotlinx.coroutines.runBlocking
import okhttp3.OkHttpClient
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.BeforeClass
import org.junit.AfterClass
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.GraphicsMode
import java.io.File

/** The phone with a server that is everything in one container: its folders, its links, its sign-in. */
@OptIn(ExperimentalTestApi::class)
@RunWith(RobolectricTestRunner::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class OneContainerTest {
    companion object {
        @BeforeClass @JvmStatic fun up() { TestApp.connect = "https://127.0.0.1:1" }
        @AfterClass @JvmStatic fun down() { TestApp.connect = "" }
        private const val DAY = 86_400_000L
    }

    @get:Rule
    val compose = createEmptyComposeRule()
    private val s by lazy { Screens(compose, "net") }
    private val g get() = s.app.graph

    @After
    fun close() { s.close(); Appearance.forget() }

    private fun fill(data: File) {
        fun put(path: String, days: Double, text: String = "x".repeat(4000)) = File(data, path).apply { parentFile!!.mkdirs(); writeText(text); setLastModified(System.currentTimeMillis() - (days * DAY).toLong()) }
        val names = listOf("Above the valley", "Black and white from the pass", "City from the ferry", "Cliffs", "Crossing", "Evening by the bay", "Forest walk 1", "From the ridge", "Grass", "Long beach")
        names.forEachIndexed { i, n ->
            val f = put("Photos/Canada 2026/$n.jpg", 7.0 + i / 10.0)
            if (PICTURES.isNotEmpty()) { PICTURES[(i * 3) % PICTURES.size].copyTo(f, true); f.setLastModified(System.currentTimeMillis() - 7 * DAY) }
        }
        put("Photos/Canada 2026/Best of/one.txt", 4.0)
        put("Photos/Canada 2026/Raw/one.txt", 10.0)
        put("Photos/Canada 2026/Packing list.txt", 20.0, "Tent, stove, map, good shoes")
        put("Family/Christmas/Menu.txt", 3.0, "Soup")
        put("Family/Summer at the farm/Horses.txt", 90.0)
        put("House/Kitchen plan v3.pdf", 1.0)
        put("House/Kitchen budget.xlsx", 12.0)
        for (d in listOf("Archive", "Books", "Films", "Music", "Projects")) put("$d/About.txt", 30.0)
    }

    private fun world() = NasWorld("Archive", "Books", "Family", "Films", "House", "Music", "Photos", "Projects") { fill(it) }.also { nas ->
        // what came after the first look at the folders is the latest
        Thread.sleep(1500)
        for ((i, n) in listOf("Family/Christmas/Tree.jpg", "Family/Christmas/Market.jpg", "House/Kitchen plan v4.pdf", "Photos/Old cars, Sunday.jpg").withIndex()) File(nas.data, n).let { f -> if (n.endsWith("jpg") && PICTURES.isNotEmpty()) PICTURES[(i * 7 + 2) % PICTURES.size].copyTo(f) else f.writeText("new") }
        nas.web("POST", "/api/rescan")
        for (p in listOf("Photos/Canada 2026", "Family", "House")) nas.web("POST", "/api/favorites", """{"path":"$p"}""")
    }

    /** In through the server's own sign-in, and with one button there. */
    private fun signIn(nas: NasWorld, pictures: Boolean = false) {
        s.app.real = OkHttpConnect(NasWorld.trusting())
        s.launch()
        s.waitFor("Continue with Google")
        if (pictures) s.shots("sign-in-first")
        s.press("Use my own server")
        s.waitFor("Server address")
        if (pictures) s.shots("sign-in-server")
        s.type(nas.url)
        s.press("Use this server")
        s.waitFor("Sign in with a password")
        s.gone("Continue with Google")
        if (pictures) s.shots("sign-in")
        s.press("Sign in with a password")
        // with the pictures it goes the longer way too, as with a server from before
        s.open(nas.signIn(if (pictures) s.page().replace("&add=1", "") else s.page(), "ann"))
        if (!pictures) return s.until(30_000) { g.account.state.value.let { it.phase == AccountPhase.READY && it.devices.size == 2 } }
        s.waitFor("Approve this phone")
        assertTrue(s.texts().none { "any of my devices" in it }) // starting over is refused there
        if (pictures) s.shots("sign-in-waiting")
        s.until { nas.joins().isNotEmpty() }
        val id = nas.joins()[0]
        nas.web("POST", "/api/app/joins/$id/open")
        s.waitFor("Type these digits where you approve this phone")
        if (pictures) s.shots("sign-in-digits")
        nas.web("POST", "/api/app/joins/$id/approve", """{"code":"${g.account.state.value.digits}"}""")
        s.waitFor("say “Approved” with these same digits?")
        if (pictures) s.shots("sign-in-confirm")
        s.press("Yes, the same digits")
        s.until(30_000) { g.account.state.value.let { it.phase == AccountPhase.READY && it.devices.size == 2 } }
    }

    private fun worker() = runBlocking { TestListenableWorkerBuilder<TransferWorker>(s.app).build().doWork() }

    @Test
    fun everyDay() = world().use { nas ->
        signIn(nas, pictures = true)
        s.waitFor("Archive")
        s.waitFor("Latest")
        s.waitFor("Tree.jpg")
        s.shots("home")

        // into a folder, a file beside the list, and what can be done with it
        s.press("Photos")
        s.press("Canada 2026")
        s.waitFor("Best of")
        compose.waitForIdle()
        s.shots("folder-grid")
        s.pressIcon("List")
        s.waitFor("Above the valley.jpg")
        s.shots("folder")
        s.press("Evening by the bay.jpg")
        s.waitFor("Share link")
        s.waitFor("Photos / Canada 2026")
        s.shots("file")
        s.press("Share link")
        s.waitFor("Ends after")
        s.press(hasText("Password") and androidx.compose.ui.test.isToggleable())
        s.type("red boat", "Password")
        s.shots("make-link")
        s.press("Make link")
        s.waitFor("Copy link")
        s.shots("link-made")
        assertTrue(nas.web("GET", "/api/shares").contains("\"has_password\":true"))
        s.back()
        s.back()
        s.pressIcon("Select")
        s.press("Cliffs.jpg")
        s.press("Crossing.jpg")
        s.waitFor("2 selected")
        s.shots("selection")

        // deleting can be undone, so it isn't asked about
        s.press("Delete")
        s.waitFor("Deleted 2 items")
        s.until { !File(nas.files, "Canada 2026/Cliffs.jpg").exists() }
        s.shots("deleted")
        s.press("Undo")
        s.until { File(nas.files, "Canada 2026/Cliffs.jpg").exists() }

        // search over all devices
        s.type("canada", "Search all devices")
        s.waitFor("Search")
        s.waitFor("Canada 2026")
        s.shots("search")
        s.pressIcon("Clear the search")

        s.tab("Links")
        s.waitFor("From Canada 2026 on")
        s.shots("links")
        s.press(hasText("Evening by the bay.jpg"))
        s.waitFor("Visits")
        s.shots("link")
        s.press("Turn off")
        s.waitFor("Turned off.")
        assertTrue(nas.web("GET", "/api/shares").contains("\"revoked\":true"))

        s.tab("Devices")
        s.waitFor("Home network")
        s.shots("devices")
        s.press("Atlas")
        s.waitFor("Can add devices")
        s.waitFor("Archive")
        assertTrue(s.texts().none { "Remove" in it }) // the account runs on it
        s.shots("device")
        s.back()
        s.press("Add device")
        s.press("Show QR code")
        s.waitFor("Copy code")
        s.shots("add-device")

        s.more("Activity")
        s.waitFor("deleted")
        s.shots("activity")
        s.more("Recently deleted")
        s.waitFor("Nothing was deleted")
        s.more("Settings")
        s.waitFor("Recovery code")
        s.shots("settings")
        s.press("Signing in")
        s.waitFor("ann")
        s.shots("account")
        s.press("Sign out")
        s.waitFor("To come back, sign in again.")
        s.shots("sign-out")
    }

    /** A folder on the phone, at the server's address: the phone sends it, except what is there already. */
    @Test
    fun aFolderOnThePhoneAsALink() = world().use { nas ->
        s.app.allFiles = true
        val lake = File(android.os.Environment.getExternalStorageDirectory(), "Pictures/Lake").apply { mkdirs() }
        File(lake, "day").mkdirs()
        File(lake, "menu.txt").writeText("Soup")
        File(lake, "day/boat.txt").writeText("a boat")
        signIn(nas)
        s.waitFor("Archive")
        val at = Place.DEVICE + g.account.state.value.devices.first { it.runsAccount }.id
        s.until { g.places.get(at) != null }
        s.onShell { it.open(SharePane(Place.PHONE, io.github.xattribution.burrow.core.Entry(path = "Pictures/Lake", name = "Lake", dir = true))) }
        s.waitFor("Ends after")
        s.shots("make-link-phone")
        assertTrue(s.texts().none { "Keep a copy" in it }) // a phone has no other way
        s.press("Make link")
        s.waitFor("Copy link")
        s.waitFor("being sent") // until then a visitor doesn't see all of it
        s.shots("link-made-phone")
        worker()
        s.gone("being sent")
        val id = Regex("\"id\":\"([^\"]+)\"[^}]*\"pushed\":true").find(nas.web("GET", "/api/shares"))!!.groupValues[1]
        g.db.transferQueries.recent(9).executeAsList().let { assertEquals(it.toString(), listOf("done"), it.map { t -> t.state }) }
        val kept = File(nas.data.parentFile, "state/kept/$id/Lake")
        assertEquals("a boat", File(kept, "day/boat.txt").readText())
        assertFalse("Menu.txt has it, so it wasn't sent", File(kept, "menu.txt").exists())
        // one on another device says where it is and whether that is on
        nas.db("INSERT INTO shares(id,path,is_dir,label,created) VALUES('else12345','@${g.account.state.value.devices.first { it.isThis }.id}/Pictures/Lake',1,'Else',1)")
        s.tab("Links")
        s.waitFor("Waits for this phone")
        s.shots("links-phone")
    }

    /** A link other people send files to: the folder is chosen when it is made and changed later. */
    @Test
    fun receiving() = world().use { nas ->
        signIn(nas)
        s.waitFor("Archive")
        s.press("New")
        s.shots("new")
        s.press("Receive files")
        s.waitFor("Choose a folder")
        s.press("Make link")
        s.waitFor("Choose the folder first.")
        s.press("Choose a folder")
        s.waitFor("Devices")
        s.shots("choose-device")
        s.press("Atlas")
        s.press("Family")
        s.waitFor("Christmas")
        s.shots("choose-folder")
        s.press("New folder")
        s.type("From Greta", "Name of the new folder")
        s.press("Create")
        s.waitFor("Save in From Greta")
        assertTrue(File(nas.data, "Family/From Greta").isDirectory)
        s.press("Save in From Greta")
        s.type("Photos from Greta", "Name")
        s.press("By day")
        s.press("30 days")
        s.shots("receive")
        s.press("Make link")
        s.waitFor("Copy link")
        s.shots("receive-made")
        val made = nas.web("GET", "/api/receives")
        for (x in listOf("\"mode\":\"receive\"", "\"path\":\"Family/From Greta\"", "\"sort\":\"day\"", "\"label\":\"Photos from Greta\"")) assertTrue("$x in $made", x in made)

        // another folder for what comes from now on, with the same link
        s.press("Change")
        s.waitFor("Save in From Greta")
        s.pressIcon("Up one folder")
        s.press("Christmas")
        s.press("Save in Christmas")
        s.waitFor("Atlas / Family")
        runCatching { s.until { "\"path\":\"Family/Christmas\"" in nas.web("GET", "/api/receives") } }.onFailure { throw AssertionError("${s.texts()} ${nas.web("GET", "/api/receives")}") }

        // someone sends files: here straight to its record, the way a sender leaves it
        val id = Regex("\"id\":\"([^\"]+)\"").find(nas.web("GET", "/api/receives"))!!.groupValues[1]
        val now = System.currentTimeMillis() / 1000
        nas.db("INSERT INTO receive_transfers(share_id,id,who,state,files,files_done,bytes,bytes_done,failed,started,updated,saved) VALUES('$id','t1','Greta','done',12,12,48000000,48000000,0,${now - 900},${now - 60},'[\"Lake.jpg\",\"Boat.jpg\",\"Dog.jpg\"]')")
        g.db.transferQueries.queue("down", "", "House", "Kitchen plan v3.pdf", 4000, 0, now, now)
        s.tab("Transfers")
        s.waitFor("Lake.jpg and 2 more")
        s.waitFor("From Greta to Christmas on")
        s.waitFor("Until ")
        s.shots("transfers")
        s.press("Lake.jpg and 2 more")
        s.waitFor("Summer at the farm".let { "Menu.txt" })
    }

    /** With the app put away, a notification asks and takes the answer. */
    @Test
    fun aWishForMoreTime() = world().use { nas ->
        signIn(nas)
        s.waitFor("Archive")
        val now = System.currentTimeMillis() / 1000
        fun ask(id: String) = nas.db("INSERT INTO ai_shares(id,user_id,from_agent,from_name,title,created,ready,ends,ask_at,ask_hours,ask_by,ask_why) VALUES('$id',1,'ag1','Claude on kdesktop','Test report.pdf',${now - 80000},${now - 80000},${now + 5000},$now,24,'ag1','The reviewer is back tomorrow.')")
        ask("sh1")
        runBlocking { g.net.read() }
        s.waitFor("Claude on kdesktop asks for more time.")
        s.shots("ai-asks")
        s.press("Claude on kdesktop asks for more time.")
        s.waitFor("The reviewer is back tomorrow.")
        s.shots("ai-ask")
        s.press("Allow 24 more hours")
        s.waitFor("stays 24 hours longer")
        s.gone("asks for more time")

        ask("sh2")
        s.scenario!!.moveToState(androidx.lifecycle.Lifecycle.State.CREATED)
        shadowOf(android.os.Looper.getMainLooper()).idleFor(java.time.Duration.ofSeconds(2))
        shadowOf(s.app).grantPermissions(android.Manifest.permission.POST_NOTIFICATIONS)
        runBlocking { io.github.xattribution.burrow.work.Notices.of(g).look() }
        val nm = shadowOf(s.app.getSystemService(NotificationManager::class.java))
        val n = nm.allNotifications.single { it.extras.getCharSequence("android.title").toString().startsWith("Claude on kdesktop asks for") }
        assertEquals(listOf("Allow", "No"), n.actions.map { it.title.toString() })
        val no = shadowOf(n.actions[1].actionIntent).savedIntent
        io.github.xattribution.burrow.work.AnswerReceiver().let { r -> runCatching { r.onReceive(s.app, no) } }
        s.until { "\"requests\":[]" in nas.web("GET", "/api/ai/requests").replace(" ", "") }
    }

    /** A new device is let in with the digits it shows; the phone says so at home and on Devices, never over what one is doing. */
    @Test
    fun aDeviceAsks() = world().use { nas ->
        signIn(nas)
        s.waitFor("Archive")
        val mac = io.github.xattribution.burrow.core.AccountClient(
            object : io.github.xattribution.burrow.core.AccountStore { override fun read(name: String): ByteArray? = null; override fun write(name: String, data: ByteArray?) {} },
            OkHttpConnect(NasWorld.trusting()), nas.url, "mac", "Mara’s MacBook", "Test", "1.0", kotlinx.coroutines.CoroutineScope(kotlinx.coroutines.SupervisorJob() + kotlinx.coroutines.Dispatchers.Default), BuildConfig.SCHEME,
        )
        mac.setActive(true)
        runBlocking { assertTrue(mac.finishSignin(nas.signIn(mac.startSignin("password"), "ann"))) }
        s.waitFor("A new Mac wants to join.")
        s.shots("home-asks")
        s.tab("Devices")
        s.waitFor("Waiting to join")
        s.shots("devices-asks")
        s.press("Review")
        s.waitFor("Let this Mac join?")
        s.until { mac.state.value.digits != null }
        val d = mac.state.value.digits!!
        s.shots("join")
        s.type(if (d == "000000") "111111" else "000000", "Type the six digits it shows")
        s.press("Approve")
        s.waitFor("don’t match")
        s.shots("join-wrong")
        s.type(d, "Type the six digits it shows")
        s.press("Approve")
        s.waitFor("Now tap Yes on the new device")
        s.shots("join-done")
        s.back() // the digits aren't lost to a stray gesture
        s.waitFor("Now tap Yes on the new device")
        s.press("Done")
        s.until { mac.state.value.confirm }
        runBlocking { mac.confirmApproval() }
        s.waitFor("Mara’s MacBook")
    }
}
