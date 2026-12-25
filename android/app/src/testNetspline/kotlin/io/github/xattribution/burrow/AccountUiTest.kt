package io.github.xattribution.burrow

import android.content.Intent
import android.net.ConnectivityManager
import android.net.NetworkCapabilities
import android.net.Uri
import androidx.compose.ui.test.ExperimentalTestApi
import androidx.compose.ui.test.hasClickAction
import androidx.compose.ui.test.hasSetTextAction
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.isRoot
import androidx.compose.ui.test.junit4.v2.createEmptyComposeRule
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onLast
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollTo
import androidx.compose.ui.test.performTextInput
import androidx.test.core.app.ActivityScenario
import androidx.test.core.app.ApplicationProvider
import com.github.takahirom.roborazzi.captureScreenRoboImage
import io.github.xattribution.burrow.core.AccountClient
import io.github.xattribution.burrow.core.AccountPhase
import io.github.xattribution.burrow.core.AccountState
import io.github.xattribution.burrow.data.Link
import io.github.xattribution.burrow.data.Place
import io.github.xattribution.burrow.core.OkHttpConnect
import io.github.xattribution.burrow.testing.ConnectWorld
import io.github.xattribution.burrow.testing.NasWorld
import io.github.xattribution.burrow.ui.MainActivity

import kotlinx.coroutines.runBlocking
import org.junit.After
import org.junit.AfterClass
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.BeforeClass
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.GraphicsMode
import org.robolectric.shadows.ShadowNetworkCapabilities
import org.robolectric.util.ReflectionHelpers
import java.io.File

/**
 * The app as someone who only signs in meets it, against a real Connect server and
 * real `burrow app` computers: the first screen, being let in, the account's devices
 * as places, letting others in, and leaving.
 */
@OptIn(ExperimentalTestApi::class, com.github.takahirom.roborazzi.ExperimentalRoborazziApi::class)
@RunWith(RobolectricTestRunner::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class AccountUiTest {
    companion object {
        const val DIGITS = "Type the six digits it shows"
        lateinit var world: ConnectWorld

        /**
         * Each test gets its own server: together they sign in more often than one address
         * may. The app reads the address before @Before runs, so the next one is up early.
         */
        @BeforeClass @JvmStatic
        fun next() {
            world = ConnectWorld()
            TestApp.connect = world.url
        }

        @AfterClass @JvmStatic
        fun down() {
            TestApp.connect = ""
            world.close()
        }

    }

    @get:Rule
    val compose = createEmptyComposeRule()

    private val app get() = ApplicationProvider.getApplicationContext<TestApp>()

    @After
    fun close() {
        app.failing = null
        s.close()
        world.close()
        next()
    }

    private val s by lazy { Screens(compose, "account") }
    private fun shots(name: String) = s.shots(name)
    private fun texts() = s.texts()
    private fun waitFor(text: String) = s.waitFor(text)
    private fun gone(text: String) = s.gone(text)
    private fun press(text: String, nth: Int = 0) = s.press(text, nth)
    private fun tab(name: String) = s.tab(name)

    private fun until(what: String, ok: (AccountState) -> Boolean): AccountState {
        s.until(30_000) { ok(app.graph.account.state.value) }
        return app.graph.account.state.value
    }

    private fun launch(q: String = COVER) = s.launch(q = q)
    private fun open(link: String) = s.open(link)

    /** Taps [button], plays the browser it opens and comes back the way the browser does. */
    private fun signIn(email: String, button: String = "Sign in") {
        // the test server has neither Google nor Apple
        gone("Continue with Google")
        s.press(hasText(button) and hasClickAction())
        val url = s.page()
        assertTrue(url, url.startsWith(world.url + "/signin"))
        open(world.signIn(url, email))
    }

    /** Lets the one device that asks in, with the digits it shows. */
    private fun approve(kind: String, digits: () -> String?) {
        waitFor("A new $kind wants to join.")
        press("A new $kind wants to join.")
        waitFor("Let this $kind join?")
        s.until { digits() != null }
        s.type(digits()!!, DIGITS)
        press("Approve")
        waitFor("Now tap Yes on the new device")
        press("Done")
    }

    @Test
    fun aComputersFoldersOnThePhone() {
        val pc = world.node("Study PC")
        pc.file("Photos/2026/beach.txt", "sand and sea")
        pc.file("Photos/notes.txt", "hello from the PC")
        pc.first("ann@example.test", "Photos", "Documents")
        val attic = world.node("Attic NAS", lan = false)
        attic.file("Media/song.txt", "la la")
        attic.api("POST", "/api/app/join", """{"code":"${pc.invite()}"}""")
        attic.until("ready") { "\"phase\":\"ready\"" in it && "\"online\":true" in it }
        attic.share("Media")

        launch()
        signIn("ann@example.test")
        waitFor("Open Netspline on a device that is already signed in.")
        shots("waiting")
        pc.until("a request") { pc.joins().size == 1 }
        pc.api("POST", "/api/app/joins/${pc.joins()[0]}/open")
        val d = until("digits") { it.digits != null }.digits!!
        waitFor(d.take(3) + " " + d.drop(3))
        shots("digits")
        pc.api("POST", "/api/app/joins/${pc.joins()[0]}/approve", """{"code":"$d"}""")
        waitFor("Does your other device say “Approved” with these same digits?")
        waitFor(d.take(3) + " " + d.drop(3))
        shots("confirm")
        assertEquals(AccountPhase.APPROVE, app.graph.account.state.value.phase)
        press("Yes, the same digits")

        // every device that shares folders is there without any setting up
        waitFor("Study PC")
        waitFor("Attic NAS")
        waitFor("Photos")
        waitFor("Media")
        shots("files")
        press("Photos")
        waitFor("notes.txt")
        press("notes.txt")
        waitFor("hello from the PC")
        val pcPlace = app.graph.places.list.value.first { it.name == "Study PC" } as Place.Device
        assertEquals(Link.Online(true, ""), pcPlace.conn.status.value)
        shots("file")

        // a link served by the PC, made and listed on the phone
        pc.linksAt("https://quiet-otter-41.links.example")
        attic.linksAt("https://calm-heron-12.links.example")
        press("Share link")
        press("Make link")
        waitFor("quiet-otter-41.links.example/s/")
        waitFor("works while Study PC is on")
        shots("link-ready")
        tab("Links")
        waitFor("From Photos on Study PC")
        shots("links")

        // how each is reached
        tab("Devices")
        waitFor("Home network")
        waitFor("Through Netspline Connect")
        shots("devices")
        press("Add device")
        waitFor("Sign in as ann@example.test")
        assertTrue("a code is made only when asked", app.graph.account.membership()!!.first.invites.isEmpty())
        press("Show QR code")
        waitFor("Copy code")
        shots("add")
        assertTrue(app.graph.account.membership()!!.first.invites.isNotEmpty())
        s.more("Settings")
        press("Recovery code")
        press("Make recovery code")
        waitFor("I saved it")
        shots("recovery")
        s.back() // a new code can't be lost to a stray gesture
        waitFor("I saved it")
        press("I saved it")
        gone("I saved it")
        waitFor("Saved")
        waitFor("ann@example.test")
        shots("settings")

        s.more("Backup")
        waitFor("Nothing is backed up yet")
        shots("backup-empty")
        shadowOf(app).grantPermissions(android.Manifest.permission.READ_MEDIA_IMAGES, android.Manifest.permission.READ_MEDIA_VIDEO, android.Manifest.permission.READ_EXTERNAL_STORAGE, android.Manifest.permission.ACCESS_MEDIA_LOCATION)
        press("Add folder")
        press("A folder")
        press("Both ways")
        waitFor("What is deleted on one side is deleted on the other.")
        shots("backup-add")
        press("Photos and videos")
        press("Start")
        waitFor("Choose where it goes first.")
        press("Choose a folder")
        press("Study PC")
        press("Photos")
        press("Save in Photos")
        waitFor("Study PC")
        press("Start")
        waitFor("Run now")
        shots("backup")
        assertEquals("Photos" to pcPlace.id, app.graph.db.pairQueries.all().executeAsList().single().let { it.remote to it.place })
        press("Remove")
        press("Stop")
        waitFor("Nothing is backed up yet")

        // what other apps hand over
        val text = Intent(Intent.ACTION_SEND).setClass(app, io.github.xattribution.burrow.ui.ShareActivity::class.java).setType("text/plain").putExtra(Intent.EXTRA_TEXT, "Tent, stove, map, good shoes").putExtra(Intent.EXTRA_SUBJECT, "Packing list")
        ActivityScenario.launch<io.github.xattribution.burrow.ui.ShareActivity>(text).use {
            waitFor("Add to folder")
            shots("share")
            press("QR code")
            waitFor("+1 day")
            shots("share-qr")
        }

        // off: still listed, and said plainly
        attic.stop()
        until("asleep") { x -> x.devices.any { it.name == "Attic NAS" && it.asleep } }
        tab("Files")
        tab("Files") // again: back to where it starts
        waitFor("Offline since")
        shots("offline-list")
        press("Attic NAS")
        waitFor("Attic NAS is offline")
        shots("offline")

        // the PC takes the phone off: its folders are gone from here at once
        val me = app.graph.account.state.value.id
        pc.api("DELETE", "/api/app/devices/$me")
        waitFor("This phone was taken off the account")
        shots("removed")
        assertTrue(app.graph.places.list.value.none { it is Place.Device })
    }

    @Test
    fun thePhoneLetsOthersIn() {
        launch(PHONE)
        signIn("bo@example.test")
        waitFor("No computers yet")
        shots("empty")
        val pc = world.node("Bo's PC")
        pc.file("Work/plan.txt", "plan")
        pc.signIn("bo@example.test")
        approve("Linux computer") { Regex("\"code\":\"(\\d{6})\"").find(pc.api("GET", "/api/app/state"))?.let { it.groupValues[1] } }
        pc.until("the question") { "\"ask\":\"confirm\"" in it }
        pc.api("POST", "/api/app/approval", """{"answer":"yes"}""")
        pc.until("ready") { "\"phase\":\"ready\"" in it && "\"online\":true" in it }
        pc.share("Work")
        waitFor("Bo's PC")
        waitFor("Work")

        // signing out forgets everything
        s.more("Settings")
        press("Signing in")
        press("Sign out")
        waitFor("Sign out of Netspline?")
        waitFor("approve it on another device")
        press("Sign out", nth = last("Sign out"))
        waitFor("Use my own server")
        assertTrue(File(app.noBackupFilesDir, "account").list().orEmpty().isEmpty())
        pc.until("the phone gone") { Regex("\"kind\":\"android\"").findAll(it).none() }
    }

    /** The last button of that name: the one in the dialog on top. */
    private fun last(text: String) = compose.onAllNodes(hasText(text) and hasClickAction()).fetchSemanticsNodes().size - 1

    /** Another phone or a NAS, run by the same code as the app's own account. */
    private fun other(name: String, kind: String, email: String) = io.github.xattribution.burrow.core.AccountClient(
        object : io.github.xattribution.burrow.core.AccountStore {
            override fun read(name: String): ByteArray? = null
            override fun write(name: String, data: ByteArray?) {}
        },
        io.github.xattribution.burrow.core.OkHttpConnect(), world.url, kind, name, "Test", "1.0",
        kotlinx.coroutines.CoroutineScope(kotlinx.coroutines.SupervisorJob() + kotlinx.coroutines.Dispatchers.Default), BuildConfig.SCHEME,
    ).also { c ->
        c.setActive(true)
        runBlocking { assertTrue(c.finishSignin(world.signIn(c.startSignin(null), email))) }
    }

    /** With the phone gone nobody can approve: said before signing out, and the way back is the code and a look at the list. */
    @Test
    fun leavingANasBehindAndComingBack() {
        launch()
        signIn("dee@example.test")
        waitFor("No computers yet")
        val nas = other("Shelf", "nas", "dee@example.test")
        approve("NAS") { nas.state.value.digits }
        s.until { nas.state.value.confirm }
        runBlocking { nas.confirmApproval() }

        s.more("Settings")
        waitFor("dee@example.test")
        until("last manager") { it.lastManager }
        press("Signing in")
        press("Sign out")
        waitFor("You’d have no way back into this account.")
        shots("leaving")
        press("Make recovery code")
        press("Make recovery code")
        waitFor("I saved it")
        val code = texts().first { it.startsWith("BR-") }.replace('\n', '-')
        press("I saved it")
        press("Sign out")
        waitFor("Make sure you have it")
        shots("leaving-with-code")
        press("Sign out", nth = last("Sign out"))
        waitFor("Use my own server")
        waitFor("Sign in")

        signIn("dee@example.test")
        waitFor("None of your devices can let this phone in")
        shots("nobody")
        press("Use my recovery code")
        s.type(code)
        press("Continue")
        waitFor("Is this device still yours?")
        waitFor("Shelf")
        shots("check")
        assertTrue(app.graph.account.membership() == null)
        press("Remove")
        waitFor("Remove Shelf?")
        press("Cancel")
        gone("Remove Shelf?")
        press("Yes, it’s mine")
        // the code was used: a line says that a new one is due until it is made
        waitFor("You need a new recovery code.")
        shots("offer")
        press("You need a new recovery code.")
        press("Replace the code")
        press("I saved it")
        gone("You need a new recovery code.")
    }

    /** Lets [b] in from [a], both run by [other]. */
    private fun letIn(a: AccountClient, b: AccountClient) {
        s.until { a.state.value.joins.isNotEmpty() }
        val id = a.state.value.joins[0].id
        runBlocking { a.openJoin(id) }
        s.until { b.state.value.digits != null }
        runBlocking { a.approve(id, b.state.value.digits!!) }
        s.until { b.state.value.confirm }
        runBlocking { b.confirmApproval() }
    }

    /** Removing the code's maker during the look at the list ends the code: said before, and signing out doesn't call it a way back. */
    @Test
    fun leavingBeforeTheListWasLookedAt() {
        val maker = other("Old laptop", "mac", "zed@example.test")
        s.until { maker.state.value.online }
        letIn(maker, other("Shelf", "nas", "zed@example.test"))
        val code = runBlocking { maker.newRecoveryCode() }
        launch()
        signIn("zed@example.test")
        until("asking") { it.phase == AccountPhase.APPROVE }
        runBlocking { app.graph.account.recover(code) }
        waitFor("Are these devices all still yours?")
        waitFor("Old laptop")
        press("Remove", nth = app.graph.account.state.value.devices.filter { !it.isThis }.indexOfFirst { it.kind == "mac" })
        waitFor("Remove Old laptop?")
        waitFor("Your recovery code stops working too.")
        shots("check-remove")
        press("Remove device")
        waitFor("Is this device still yours?")
        waitFor("Your recovery code no longer works.")
        shots("check-no-code")
        press("Sign out")
        waitFor("You’d have no way back into this account.")
        waitFor("Sign out anyway")
        assertTrue(texts().none { "only way back" in it })
        shots("check-leaving")
    }

    /** The last other device that could approve leaves unheard: the dialog stays and says what changed. */
    @Test
    fun signingOutOnAnOldList() {
        launch()
        signIn("gus@example.test")
        waitFor("No computers yet")
        val me = app.graph.account
        val laptop = other("Laptop", "mac", "gus@example.test")
        letIn(me, laptop)
        me.closeApproved()
        letIn(me, other("Shelf", "nas", "gus@example.test"))
        me.closeApproved()
        until("three devices") { it.devices.size == 3 }
        app.failing = { "events" in it }
        me.setActive(false)
        until("offline") { !it.online }
        me.setActive(true)
        runBlocking { laptop.signOut() }
        s.more("Settings")
        waitFor("gus@example.test")
        press("Signing in")
        press("Sign out")
        waitFor("approve it on another device")
        press("Sign out", nth = last("Sign out"))
        waitFor("You’d have no way back into this account.")
        assertEquals(AccountPhase.READY, me.state.value.phase)
        waitFor("Make recovery code")
        press("Sign out anyway")
        waitFor("Use my own server")
        gone("Sign out of Netspline?")
    }

    /** An error on the way keeps the digits field: the entry may have arrived, and trying again finds out. */
    @Test
    fun approvingThroughAnError() {
        launch()
        signIn("hol@example.test")
        waitFor("No computers yet")
        val pc = other("New PC", "windows", "hol@example.test")
        press("A new Windows PC wants to join.")
        waitFor("Let this Windows PC join?")
        s.until { pc.state.value.digits != null }
        val d = pc.state.value.digits!!
        s.type(d, DIGITS)
        var stored = false
        app.failing = { c -> stored = stored || c == "POST /v1/roster"; stored }
        press("Approve")
        waitFor("answered with error 502")
        waitFor(d) // still there to be sent again
        shots("approve-error")
        app.failing = null
        press("Approve")
        waitFor("Now tap Yes on the new device")
        waitFor(d.take(3) + " " + d.drop(3))
        press("Done")
    }

    /** An attempt that broke off after the digits sends the person to the other device first. */
    @Test
    fun anAttemptThatBrokeOff() {
        launch()
        val first = other("Eli's phone", "android", "eli@example.test")
        s.until { first.state.value.online }
        signIn("eli@example.test")
        waitFor("Open Netspline on a device that is already signed in.")
        s.until { first.state.value.joins.isNotEmpty() }
        runBlocking { first.openJoin(first.state.value.joins[0].id) }
        until("digits") { it.digits != null }
        runBlocking { first.deny(first.state.value.joins.firstOrNull()?.id ?: "") }
        waitFor("This phone wasn’t let in")
        waitFor("If this phone is listed there, remove it.")
        shots("broke-off")
        signIn("eli@example.test")
        waitFor("Open Netspline on a device that is already signed in.")
        // calling it off with the digits up is no different: the other device may have approved them just then
        s.until { first.state.value.joins.isNotEmpty() }
        runBlocking { first.openJoin(first.state.value.joins[0].id) }
        until("new digits") { it.digits != null }
        waitFor("Type these digits on your other device")
        press("Cancel")
        waitFor("If this phone is listed there, remove it.")
    }

    @Test
    fun codesAndLinksOnTheFirstScreen() {
        val pc = world.node("Cy's PC")
        pc.first("cy@example.test", "Docs")
        val code = pc.invite()
        launch()
        // a page that opens the sign-in address does nothing
        open("${BuildConfig.SCHEME}://signin?code=abc&state=def")
        compose.waitForIdle()
        assertEquals(AccountPhase.WELCOME, app.graph.account.state.value.phase)

        press("Type a code")
        waitFor("Join code or recovery code")
        s.type("BJ-12345")
        press("Continue")
        waitFor("isn’t complete or has a typo")
        shots("code")
        // a join link opened from another app waits for a tap
        open("${BuildConfig.SCHEME}://join?code=" + Uri.encode(code))
        waitFor(code.take(12))
        assertEquals(AccountPhase.WELCOME, app.graph.account.state.value.phase)
        press("Continue")
        waitFor("Cy's PC")
        until("ready") { it.phase == AccountPhase.READY }
    }
}
