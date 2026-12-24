package io.github.xattribution.burrow

import android.content.Intent
import android.net.ConnectivityManager
import android.net.NetworkCapabilities
import android.net.Uri
import androidx.compose.ui.test.ExperimentalTestApi
import androidx.compose.ui.test.hasSetTextAction
import androidx.compose.ui.test.isRoot
import androidx.compose.ui.test.junit4.createEmptyComposeRule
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
import io.github.xattribution.burrow.core.AccountPhase
import io.github.xattribution.burrow.core.AccountState
import io.github.xattribution.burrow.data.Link
import io.github.xattribution.burrow.data.Place
import io.github.xattribution.burrow.testing.ConnectWorld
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
        lateinit var world: ConnectWorld

        @BeforeClass @JvmStatic
        fun up() {
            world = ConnectWorld()
            TestApp.connect = world.url
        }

        @AfterClass @JvmStatic
        fun down() {
            TestApp.connect = ""
            world.close()
        }

        const val PHONE = "w411dp-h914dp-port-xxhdpi"
        const val COVER = "w412dp-h960dp-port-xhdpi"
        const val OPEN = "w880dp-h980dp-port-xhdpi"
    }

    @get:Rule
    val compose = createEmptyComposeRule()

    private val app get() = ApplicationProvider.getApplicationContext<TestApp>()
    private var scenario: ActivityScenario<MainActivity>? = null

    @After
    fun close() {
        scenario?.close()
    }

    private fun shot(name: String) {
        compose.waitForIdle()
        captureScreenRoboImage("build/outputs/roborazzi/account-$name.png")
    }

    /** The same screen at the sizes and in the colors people have. */
    private fun shots(name: String) {
        for ((size, q) in listOf("phone" to PHONE, "cover" to COVER, "open" to OPEN)) for (dark in listOf(false, true)) {
            RuntimeEnvironment.setQualifiers(if (dark) q.replace("-x", "-night-x") else q)
            shot("$name-$size${if (dark) "-dark" else ""}")
        }
        RuntimeEnvironment.setQualifiers(COVER)
    }

    private fun texts(): List<String> = runCatching {
        fun all(n: androidx.compose.ui.semantics.SemanticsNode): List<String> = n.config.getOrElseNullable(androidx.compose.ui.semantics.SemanticsProperties.Text) { null }.orEmpty().map { it.text } + n.children.flatMap(::all)
        compose.onAllNodes(isRoot()).fetchSemanticsNodes().flatMap(::all)
    }.getOrDefault(emptyList())

    private fun waitFor(text: String, ms: Long = 30_000) {
        try {
            compose.waitUntil(ms) { settle(); compose.onAllNodesWithText(text, substring = true).fetchSemanticsNodes().isNotEmpty() }
        } catch (e: Throwable) {
            runCatching { shot("fail") }
            throw AssertionError("waiting for \"$text\"; on screen: ${texts()}\n${app.graph.account.state.value}\nserver: ${runBlocking { runCatching { app.graph.account.config() } }}", e)
        }
    }

    /** The back gesture, for the sheet or dialog on top. */
    private fun back() {
        compose.runOnUiThread { org.robolectric.shadows.ShadowDialog.getLatestDialog().onBackPressed() }
    }

    private fun gone(text: String) = compose.waitUntil(20_000) { settle(); compose.onAllNodesWithText(text, substring = true).fetchSemanticsNodes().isEmpty() }

    // Compose passes on state changes from a coroutine that dies with the first test's main looper
    private fun settle() = androidx.compose.runtime.snapshots.Snapshot.sendApplyNotifications()

    private fun until(what: String, ok: (AccountState) -> Boolean): AccountState {
        compose.waitUntil(what, 30_000) { ok(app.graph.account.state.value) }
        return app.graph.account.state.value
    }

    private fun tab(name: String) = compose.onNode(androidx.compose.ui.test.hasText(name) and androidx.compose.ui.test.isSelectable()).performClick()

    private fun wifi() {
        val cm = app.getSystemService(ConnectivityManager::class.java)
        val caps = ShadowNetworkCapabilities.newInstance()
        shadowOf(caps).addTransportType(NetworkCapabilities.TRANSPORT_WIFI)
        shadowOf(cm).setNetworkCapabilities(cm.activeNetwork, caps)
    }

    private fun launch(q: String = COVER) {
        RuntimeEnvironment.setQualifiers(q)
        wifi()
        scenario = ActivityScenario.launch(MainActivity::class.java)
    }

    private fun open(link: String) = scenario!!.onActivity { a ->
        val i = Intent(Intent.ACTION_VIEW, Uri.parse(link))
        ReflectionHelpers.callInstanceMethod<Unit>(a, "onNewIntent", ReflectionHelpers.ClassParameter.from(Intent::class.java, i))
    }

    /** Taps [button], plays the browser it opens and comes back the way the browser does. */
    private fun signIn(email: String, button: String = "Sign in") {
        compose.onNodeWithText(button).performScrollTo().performClick()
        var page: Intent? = null
        compose.waitUntil(20_000) { shadowOf(app).nextStartedActivity?.also { page = it } != null }
        assertEquals(Intent.ACTION_VIEW, page!!.action)
        val url = page!!.dataString!!
        assertTrue(url, url.startsWith(world.url + "/signin"))
        open(world.signIn(url, email))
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
        waitFor("Files go straight from device to device")
        waitFor("Sign in") // the test server has neither Google nor Apple
        signIn("ann@example.test")
        waitFor("Let this phone in from another device")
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
        compose.onNodeWithText("Yes, the same digits").performClick()

        // every device that shares folders is there without any setting up
        waitFor("Study PC")
        waitFor("Attic NAS")
        waitFor("2 folders")
        shots("files")
        compose.onNodeWithText("Study PC").performClick()
        waitFor("Photos")
        compose.onNodeWithText("Photos").performClick()
        waitFor("notes.txt")
        compose.onNodeWithText("notes.txt").performClick()
        waitFor("hello from the PC")
        val pcPlace = app.graph.places.list.value.first { it.name == "Study PC" } as Place.Device
        assertEquals(Link.Online(true, ""), pcPlace.conn.status.value)
        shot("file")

        // a link served by the PC, made and listed on the phone
        compose.onNodeWithText("Share link").performClick()
        waitFor("Create link")
        compose.onNodeWithText("Create link").performClick()
        waitFor("Link ready")
        compose.onNodeWithText("Done").performClick()
        gone("Link ready")
        tab("Links")
        waitFor("notes.txt")
        waitFor("Study PC")
        shot("links")

        // how each is reached
        tab("Devices")
        waitFor("Connected on this network")
        waitFor("Connected over the internet")
        shots("devices")
        compose.onNodeWithText("Add a device").performScrollTo().performClick()
        waitFor("Copy")
        shots("add")
        assertTrue(app.graph.account.membership()!!.first.invites.isNotEmpty())
        back()
        gone("Or sign in there")
        compose.onNodeWithText("Recovery code").performScrollTo().performClick()
        waitFor("Show a new code")
        compose.onNodeWithText("Show a new code").performClick()
        waitFor("I saved it")
        shots("recovery")
        back() // a new code can't be lost to a stray gesture
        compose.waitForIdle()
        waitFor("I saved it")
        compose.onNodeWithText("I saved it").performClick()
        gone("I saved it")
        waitFor("Saved")

        tab("Sync")
        waitFor("Nothing syncs yet")
        shots("sync")

        // the settings of someone who only has an account
        tab("Settings")
        waitFor("ann@example.test")
        shots("settings")

        // asleep: still listed, and said plainly
        attic.stop()
        until("asleep") { s -> s.devices.any { it.name == "Attic NAS" && it.asleep } }
        tab("Files")
        waitFor("notes.txt") // where it was left
        while (compose.onAllNodesWithText("All devices").fetchSemanticsNodes().isEmpty()) {
            scenario!!.onActivity { it.onBackPressedDispatcher.onBackPressed() }
            compose.waitForIdle()
        }
        waitFor("Asleep, last seen")
        shot("asleep-list")
        compose.onNodeWithText("Attic NAS").performClick()
        waitFor("is asleep or off")
        shots("asleep")

        // the PC takes the phone off: its folders are gone from here at once
        val me = app.graph.account.state.value.id
        pc.api("DELETE", "/api/app/devices/$me")
        waitFor("This phone was taken off the account")
        shot("removed")
        assertTrue(app.graph.places.list.value.none { it is Place.Device })
    }

    @Test
    fun thePhoneLetsOthersIn() {
        launch(PHONE)
        waitFor("Files go straight from device to device")
        waitFor("Sign in")
        signIn("bo@example.test")
        waitFor("No shared folders yet")
        shots("empty")
        val pc = world.node("Bo's PC")
        pc.file("Work/plan.txt", "plan")
        pc.signIn("bo@example.test")
        waitFor("Let a new Linux computer in?")
        shots("ask")
        compose.onNodeWithText("It's mine").performClick()
        waitFor("Type the digits the new Linux computer shows")
        var digits = ""
        pc.until("digits") { s -> Regex("\"code\":\"(\\d{6})\"").find(s)?.let { digits = it.groupValues[1] } != null }
        compose.onNode(hasSetTextAction()).performTextInput(if (digits == "000000") "111111" else "000000")
        compose.onNodeWithText("Let it in").performClick()
        waitFor("don't match")
        shots("wrong")
        compose.onNode(hasSetTextAction()).performTextInput(digits)
        compose.onNodeWithText("Let it in").performClick()
        waitFor("Approved. Now tap Yes on the new device if it shows the same digits.")
        waitFor(digits.take(3) + " " + digits.drop(3))
        shots("approved")
        back() // the digits aren't lost to a stray gesture
        compose.waitForIdle()
        waitFor(digits.take(3) + " " + digits.drop(3))
        compose.onNodeWithText("Done").performClick()
        pc.until("the question") { "\"ask\":\"confirm\"" in it }
        pc.api("POST", "/api/app/approval", """{"answer":"yes"}""")
        pc.until("ready") { "\"phase\":\"ready\"" in it && "\"online\":true" in it }
        pc.share("Work")
        waitFor("Bo's PC")
        waitFor("1 folder")

        // signing out forgets everything
        tab("Settings")
        waitFor("bo@example.test")
        compose.onAllNodesWithText("Sign out").onLast().performClick()
        waitFor("Sign out of Burrow?")
        waitFor("approve it on another device")
        compose.onAllNodesWithText("Sign out").onLast().performClick()
        waitFor("Files go straight from device to device")
        assertTrue(File(app.noBackupFilesDir, "account").list().orEmpty().isEmpty())
        pc.until("the phone gone") { Regex("\"kind\":\"android\"").findAll(it).none() }
    }

    /** Another phone or a NAS, run by the same code as the app's own account. */
    private fun other(name: String, kind: String, email: String) = io.github.xattribution.burrow.core.AccountClient(
        object : io.github.xattribution.burrow.core.AccountStore {
            override fun read(name: String): ByteArray? = null
            override fun write(name: String, data: ByteArray?) {}
        },
        io.github.xattribution.burrow.core.OkHttpConnect(), world.url, kind, name, "Test", "1.0",
        kotlinx.coroutines.CoroutineScope(kotlinx.coroutines.SupervisorJob() + kotlinx.coroutines.Dispatchers.Default),
    ).also { c ->
        c.setActive(true)
        runBlocking { assertTrue(c.finishSignin(world.signIn(c.startSignin(null), email))) }
    }

    /** With the phone gone nobody can approve: said before signing out, and the way back is the code and a look at the list. */
    @Test
    fun leavingANasBehindAndComingBack() {
        launch()
        waitFor("Files go straight from device to device")
        waitFor("Sign in")
        signIn("dee@example.test")
        waitFor("No shared folders yet")
        val nas = other("Shelf", "nas", "dee@example.test")
        waitFor("Let a new NAS in?")
        compose.onNodeWithText("It's mine").performClick()
        waitFor("Type the digits the new NAS shows")
        compose.waitUntil(20_000) { nas.state.value.digits != null }
        compose.onNode(hasSetTextAction()).performTextInput(nas.state.value.digits!!)
        compose.onNodeWithText("Let it in").performClick()
        waitFor("Approved.")
        compose.onNodeWithText("Done").performClick()
        compose.waitUntil(20_000) { nas.state.value.confirm }
        runBlocking { nas.confirmApproval() }

        tab("Settings")
        waitFor("dee@example.test")
        until("last manager") { it.lastManager }
        compose.onAllNodesWithText("Sign out").onLast().performClick()
        waitFor("a recovery code is the only way back")
        shots("leaving")
        compose.onNodeWithText("Make a recovery code").performClick()
        waitFor("Show a new code")
        compose.onNodeWithText("Show a new code").performClick()
        waitFor("I saved it")
        val code = texts().first { it.startsWith("BR-") }.replace('\n', '-')
        compose.onNodeWithText("I saved it").performClick()
        waitFor("Make sure you have it")
        shots("leaving-with-code")
        compose.onAllNodesWithText("Sign out").onLast().performClick()
        waitFor("Files go straight from device to device")

        signIn("dee@example.test")
        waitFor("None of your devices can let this phone in")
        shots("nobody")
        compose.onNodeWithText("Use my recovery code").performScrollTo().performClick()
        waitFor("Join code or recovery code")
        compose.onNode(hasSetTextAction()).performTextInput(code)
        compose.onNodeWithText("Continue").performClick()
        waitFor("Is this device still yours?")
        waitFor("Shelf")
        shots("check")
        assertTrue(app.graph.account.membership() == null)
        compose.onNodeWithText("Remove").performClick()
        waitFor("Remove Shelf?")
        compose.onNodeWithText("Cancel").performClick()
        gone("Remove Shelf?")
        compose.onNodeWithText("Yes, it's mine").performScrollTo().performClick()
        // the code was used: a new one is offered right away, and later under Devices
        waitFor("A new code replaces it")
        shots("offer")
        back()
        gone("A new code replaces it")
        tab("Devices")
        waitFor("Make one")
        shots("replace")
    }

    /** An attempt that broke off after the digits sends the person to the other device first. */
    @Test
    fun anAttemptThatBrokeOff() {
        launch()
        waitFor("Files go straight from device to device")
        val first = other("Eli's phone", "android", "eli@example.test")
        compose.waitUntil(20_000) { first.state.value.online }
        waitFor("Sign in")
        signIn("eli@example.test")
        waitFor("Let this phone in from another device")
        compose.waitUntil(20_000) { first.state.value.joins.isNotEmpty() }
        runBlocking { first.openJoin(first.state.value.joins[0].id) }
        until("digits") { it.digits != null }
        runBlocking { first.deny(first.state.value.joins.firstOrNull()?.id ?: "") }
        waitFor("This phone wasn't let in")
        waitFor("If this phone is listed there, remove it.")
        shots("broke-off")
        signIn("eli@example.test")
        waitFor("Let this phone in from another device")
    }

    @Test
    fun codesAndLinksOnTheFirstScreen() {
        val pc = world.node("Cy's PC")
        pc.first("cy@example.test", "Docs")
        val code = pc.invite()
        launch()
        waitFor("Files go straight from device to device")
        // a page that opens the sign-in address does nothing
        open("burrow://signin?code=abc&state=def")
        compose.waitForIdle()
        assertEquals(AccountPhase.WELCOME, app.graph.account.state.value.phase)

        compose.onNodeWithText("Use a join code or recovery code").performScrollTo().performClick()
        waitFor("Join code or recovery code")
        compose.onNode(hasSetTextAction()).performTextInput("BJ-12345")
        compose.onNodeWithText("Continue").performClick()
        waitFor("isn't complete or has a typo")
        shots("code")
        // a join link opened from another app waits for a tap
        open("burrow://join?code=" + Uri.encode(code))
        waitFor(code.take(12))
        assertEquals(AccountPhase.WELCOME, app.graph.account.state.value.phase)
        compose.onNodeWithText("Continue").performClick()
        waitFor("Cy's PC")
        until("ready") { it.phase == AccountPhase.READY }
    }
}
