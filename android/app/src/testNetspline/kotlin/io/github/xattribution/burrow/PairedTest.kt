package io.github.xattribution.burrow

import android.content.Intent
import android.net.Uri
import androidx.compose.ui.test.ExperimentalTestApi
import androidx.compose.ui.test.junit4.createEmptyComposeRule
import androidx.work.testing.TestListenableWorkerBuilder
import io.github.xattribution.burrow.data.Place
import io.github.xattribution.burrow.ui.MainActivity
import io.github.xattribution.burrow.ui.net.Appearance
import io.github.xattribution.burrow.work.TransferWorker
import kotlinx.coroutines.runBlocking
import org.junit.After
import org.junit.AfterClass
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.BeforeClass
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.GraphicsMode
import java.io.File

/** Netspline paired with a Burrow of its own, without an account, and the files of the phone itself. */
@OptIn(ExperimentalTestApi::class)
@RunWith(RobolectricTestRunner::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class PairedTest {
    companion object {
        lateinit var server: TestServer

        @BeforeClass @JvmStatic
        fun up() {
            server = TestServer()
            File(server.lib, "DOCS/Manuals").mkdirs()
            File(server.lib, "DOCS/recipes.md").writeText("# Pancakes\n\n2 eggs, 1 cup flour, milk.")
            TestApp.connect = "https://127.0.0.1:1"
        }

        @AfterClass @JvmStatic
        fun down() { TestApp.connect = ""; server.close() }
    }

    @get:Rule
    val compose = createEmptyComposeRule()
    private val s by lazy { Screens(compose, "paired") }
    private val g get() = s.app.graph

    @Before
    fun pair() {
        org.robolectric.shadows.ShadowBuild.setModel("Pixel 10")
        s.launch(Intent(Intent.ACTION_VIEW, Uri.parse(server.pairingLink()), s.app, MainActivity::class.java))
        s.waitFor("Connect to this server?")
        s.waitFor("127.0.0.1")
        s.press("Connect")
        s.waitFor("DOCS")
    }

    @After
    fun close() { s.close(); Appearance.forget(); s.app.allFiles = false }

    private fun work() = runBlocking { TestListenableWorkerBuilder<TransferWorker>(s.app).build().doWork() }

    @Test
    fun filesFromEndToEnd() {
        s.press("DOCS")
        s.waitFor("recipes.md")
        s.press("recipes.md")
        s.waitFor("Pancakes")
        s.shots("file")
        s.pressIcon("More for recipes.md")
        s.shots("file-menu")
        s.press("Rename")
        s.type("Pancakes.md", "Name")
        s.shots("rename")
        s.press("Rename", nth = 0)
        s.until { File(server.lib, "DOCS/Pancakes.md").exists() }
        s.waitFor("Pancakes.md")

        // a folder made where one is, and a file moved into it
        s.press("New")
        s.press("New folder")
        s.type("Kitchen", "Name")
        s.press("Create")
        s.until { File(server.lib, "DOCS/Kitchen").isDirectory }
        s.waitFor("Kitchen")
        s.pressIcon("More for Pancakes.md")
        s.press("Move to")
        s.waitFor("Move to: Pancakes.md")
        s.press("Kitchen")
        s.press("Move to Kitchen")
        s.until { File(server.lib, "DOCS/Kitchen/Pancakes.md").exists() }
        s.gone("Pancakes.md\u0000")

        // gone, and put back from Recently deleted
        s.pressIcon("More for notes.txt")
        s.press("Delete")
        s.waitFor("Deleted notes.txt")
        assertFalse(File(server.lib, "DOCS/notes.txt").exists())
        s.more("Recently deleted")
        s.waitFor("notes.txt")
        s.shots("trash")
        s.press("Put back")
        s.until { File(server.lib, "DOCS/notes.txt").exists() }
        s.waitFor("notes.txt is back")

        s.more("Settings")
        s.waitFor("Connected as admin")
        s.press("Connected as admin")
        s.waitFor("Address to use")
        s.shots("server")
        fun phones() = Regex("\"id\":").findAll(server.web("GET", "/api/devices")).count()
        val before = phones()
        s.press("Disconnect")
        s.waitFor("Disconnect from My server?")
        s.press("Disconnect", nth = 1)
        s.waitFor("Use my own server")
        s.until { phones() == before - 1 }
    }

    /** From the phone to the Burrow through Transfers; what can't get there stays, with everything one can do about it. */
    @Test
    fun aCopyAndOneThatWaits() {
        val top = android.os.Environment.getExternalStorageDirectory()
        File(top, "Trips/tickets.txt").apply { parentFile!!.mkdirs(); writeText("two tickets") }
        s.app.allFiles = true
        g.places.refreshVolumes()
        s.back() // Files is where the app starts; from another page it leads here
        s.scenario!!.moveToState(androidx.lifecycle.Lifecycle.State.RESUMED)
        s.waitFor("On this phone")
        s.press("Allow")
        val phone = g.places.list.value.first { it.id == Place.PHONE }.name
        s.scenario!!.onActivity { }
        g.transfers.copy(Place.PHONE, io.github.xattribution.burrow.core.Entry("Trips/tickets.txt", "tickets.txt", size = 11), Place.HOME, "DOCS", move = false)
        g.transfers.upload(g.outbox.stage("plans.txt") { it.write("big plans".toByteArray()) }, "DOCS/Gone", Place.HOME)
        assertTrue(phone.isNotEmpty())
        s.tab("Transfers")
        s.waitFor("On the way")
        s.waitFor("tickets.txt")
        s.shots("waiting")
        work()
        assertEquals("two tickets", File(server.lib, "DOCS/tickets.txt").readText())
        s.waitFor("Done")
        s.waitFor("The folder this file belongs in is gone.")
        s.shots("transfers")
        // taking the finished one off the list leaves the one that is only here
        s.pressIcon("Take tickets.txt off the list")
        s.gone("tickets.txt")
        assertEquals(1, g.db.transferQueries.kept().executeAsList().size)
        s.pressIcon("More for plans.txt")
        s.shots("kept-menu")
        s.press("Don’t send it")
        s.waitFor("Discard plans.txt?")
        s.press("Cancel")
        val gone = File(server.lib, "DOCS/Gone").apply { mkdirs() }
        Thread.sleep(2600) // the server notices
        s.press("Try again")
        s.until { g.db.transferQueries.kept().executeAsList().single().state == "queued" }
        work()
        assertEquals("big plans", File(gone, "plans.txt").readText())
        assertEquals(0, g.db.transferQueries.kept().executeAsList().size)
        File(top, "Trips").deleteRecursively()
    }

    /** Light, dark or as the phone is; and a connection added by hand says what went wrong in its form. */
    @Test
    fun settingsAndConnections() {
        s.more("Settings")
        s.press("Appearance")
        s.shots("appearance")
        s.press("Dark")
        s.shot("dark-by-choice")
        s.press("Appearance")
        s.press("Same as system")
        s.press("Add connection")
        s.waitFor("Address")
        s.waitFor("Another app")
        s.shots("connect")
        s.type("127.0.0.1", "Address")
        s.type("Media", "Share")
        s.type("1", "Port")
        s.press("Connect")
        s.waitFor("Nothing answers at that address.")
        s.shots("connect-error")
        assertEquals(0, g.places.list.value.count { it is Place.Smb })
    }

    /** A second server's code still works on a phone in use, and what was connected with it before stays. */
    @Test
    fun aCodeOfAnotherServer() = TestServer().use { other ->
        s.open(other.pairingLink())
        s.waitFor("Connect to this server?")
        s.waitFor("127.0.0.1")
        s.shots("other-server")
        s.type("Cabin", "Name")
        s.press("Connect")
        s.waitFor("Connected to Cabin")
        s.more("Settings")
        s.press("Cabin")
        s.waitFor("Show its files")
        s.shots("other-connection")
        assertEquals(1, g.places.list.value.count { it is Place.Peer })
        s.press("Remove")
        s.waitFor("Remove Cabin?")
        s.noSlop()
        s.press("Cancel")
    }
}
