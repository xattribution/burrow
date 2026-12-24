package io.github.xattribution.burrow

import androidx.compose.ui.semantics.SemanticsNode
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.semantics.getOrNull
import androidx.compose.ui.test.ExperimentalTestApi
import androidx.compose.ui.test.hasSetTextAction
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.isRoot
import androidx.compose.ui.test.isSelectable
import androidx.compose.ui.test.junit4.v2.createEmptyComposeRule
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollTo
import androidx.compose.ui.test.performTextInput
import androidx.compose.ui.text.LinkAnnotation
import androidx.lifecycle.Lifecycle
import androidx.test.core.app.ActivityScenario
import androidx.test.core.app.ApplicationProvider
import com.github.takahirom.roborazzi.captureScreenRoboImage
import io.github.xattribution.burrow.core.ConnectReply
import io.github.xattribution.burrow.testing.ConnectWorld
import io.github.xattribution.burrow.ui.MainActivity
import kotlinx.coroutines.runBlocking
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
import org.robolectric.shadows.ShadowDialog

/** What someone sees first in a build that names a Connect server; the two buttons follow Google's and Apple's rules. */
@OptIn(ExperimentalTestApi::class, com.github.takahirom.roborazzi.ExperimentalRoborazziApi::class)
@RunWith(RobolectricTestRunner::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class FirstScreenTest {
    companion object {
        @BeforeClass @JvmStatic
        fun up() {
            TestApp.connect = "https://127.0.0.1:1" // answers nobody, so both ways in are offered
        }

        @AfterClass @JvmStatic
        fun down() {
            TestApp.connect = ""
        }
    }

    @get:Rule
    val compose = createEmptyComposeRule()

    // Compose passes on state changes from a coroutine that dies with the first test's main looper
    private fun settle() = androidx.compose.runtime.snapshots.Snapshot.sendApplyNotifications()

    private fun texts() = compose.onAllNodes(isRoot()).fetchSemanticsNodes().flatMap { r ->
        fun all(n: SemanticsNode): List<String> = n.config.getOrNull(SemanticsProperties.Text).orEmpty().map { it.text } + n.children.flatMap(::all)
        all(r)
    }

    private fun waitFor(text: String) = try {
        compose.waitUntil(20_000) { settle(); compose.onAllNodesWithText(text, substring = true).fetchSemanticsNodes().isNotEmpty() }
    } catch (e: Throwable) {
        throw AssertionError("waiting for \"$text\"; on screen: ${texts()}", e)
    }

    private fun shots(name: String) {
        for ((size, q) in listOf("phone" to AccountUiTest.PHONE, "cover" to AccountUiTest.COVER, "open" to AccountUiTest.OPEN)) for (dark in listOf(null, true, false)) {
            RuntimeEnvironment.setQualifiers(if (dark == true) q.replace("-x", "-night-x") else q)
            compose.waitForIdle()
            if (dark == null) continue // the first layout after another size still has some of its measures
            captureScreenRoboImage("$SHOTS/account-$name-$size${if (dark) "-dark" else ""}.png")
            compose.places("$SHOTS/account-$name-$size${if (dark) "-dark" else ""}.json")
        }
        RuntimeEnvironment.setQualifiers(AccountUiTest.COVER)
    }

    @Test
    fun firstScreen() {
        RuntimeEnvironment.setQualifiers(AccountUiTest.COVER)
        val app = ApplicationProvider.getApplicationContext<TestApp>()
        ActivityScenario.launch(MainActivity::class.java).use {
            waitFor("Continue with Google")
            waitFor("Continue with Apple")
            shots("welcome")
            compose.onNodeWithText("Pair with a self-hosted Burrow").performScrollTo().performClick()
            waitFor("Paste a pairing link")
            shots("pair")
            compose.onNodeWithContentDescription("Back").performClick()
            compose.onNodeWithText("Continue with Google").performClick()
            compose.waitUntil(10_000) { shadowOf(app).peekNextStartedActivity() != null }
            assertTrue(shadowOf(app).nextStartedActivity.dataString!!.startsWith("https://127.0.0.1:1/signin/google?device="))
            waitFor("Finish signing in in your browser")
            shots("browser")
        }
    }

    private fun gone(text: String) = compose.waitUntil(20_000) { settle(); compose.onAllNodesWithText(text, substring = true).fetchSemanticsNodes().isEmpty() }

    private fun tap(text: String) = compose.onNodeWithText(text).performScrollTo().performClick()

    /** Someone who runs their own server types its address, signs in there, and can go back. */
    @Test
    fun aServerOfOnesOwn() = ConnectWorld().use { world ->
        RuntimeEnvironment.setQualifiers(AccountUiTest.COVER)
        val app = ApplicationProvider.getApplicationContext<TestApp>()
        val account = app.graph.account
        val use = "Use ${BuildConfig.APP_NAME}"
        ActivityScenario.launch(MainActivity::class.java).use { screen ->
            waitFor("Continue with Google")
            // an address in a link is never taken for the choice
            assertTrue(compose.onAllNodesWithText("Signing in to", substring = true).fetchSemanticsNodes().isEmpty())
            tap("Use my own server")
            waitFor("Server address")
            shots("server")
            compose.onNode(hasSetTextAction()).performTextInput("127.0.0.1:2")
            compose.onNodeWithText("Use this server").performClick()
            waitFor("Can't reach 127.0.0.1:2.")
            shots("server-error")
            compose.onNodeWithText("Cancel").performClick()
            gone("Server address")
            waitFor("Continue with Google")

            tap("Use my own server")
            compose.onNode(hasSetTextAction()).performTextInput(world.url)
            compose.onNodeWithText("Use this server").performClick()
            waitFor("Signing in to ${world.url}")
            gone("Server address")
            // this server has neither
            waitFor("Sign in")
            gone("Continue with Google")
            gone("Continue with Apple")
            gone("Use my own server")
            shots("own")
            // the pages the terms line leads to are the chosen server's
            val terms = compose.onNodeWithText("By continuing you accept", substring = true).fetchSemanticsNode().config[SemanticsProperties.Text].single()
            assertEquals(listOf("${world.url}/terms", "${world.url}/privacy"), terms.getLinkAnnotations(0, terms.length).map { (it.item as LinkAnnotation.Url).url })

            tap(use)
            waitFor("Continue with Google")
            waitFor("Continue with Apple")
            gone("Signing in to")
            runBlocking { account.useServer(world.url) }
            waitFor("Signing in to ${world.url}")

            compose.onNodeWithText("Sign in").performScrollTo().performClick()
            compose.waitUntil(10_000) { shadowOf(app).peekNextStartedActivity() != null }
            val page = shadowOf(app).nextStartedActivity.dataString!!
            assertTrue(page, page.startsWith(world.url + "/signin?"))
            runBlocking { assertTrue(account.finishSignin(world.signIn(page, "own@example.test"))) }
            waitFor("No shared folders yet")
            compose.onNode(hasText("Devices") and isSelectable()).performClick()
            tap("Add a device")
            waitFor("Or choose Use my own server there, type ${world.url}, and sign in as own@example.test.")
            shots("own-add")
            compose.runOnUiThread { ShadowDialog.getLatestDialog().onBackPressed() }
            gone("Or choose")
            compose.onNode(hasText("Settings") and isSelectable()).performClick()
            waitFor("own@example.test")
            waitFor("Connect server")
            waitFor(world.url)
            shots("own-settings")
            // signing out keeps the choice
            runBlocking { account.signOut() }
            waitFor("Signing in to ${world.url}")
            screen.recreate()
            waitFor("Signing in to ${world.url}")
        }
    }

    /** What a chosen server said about itself then counts while it can't be asked again, and only its own ways are offered. */
    @Test
    fun onlyTheWaysTheServerHas() {
        RuntimeEnvironment.setQualifiers(AccountUiTest.COVER)
        val app = ApplicationProvider.getApplicationContext<TestApp>()
        val none = "no way to sign in yet"
        val password = "Sign in with a password"
        ActivityScenario.launch(MainActivity::class.java).use {
            waitFor("Continue with Google")
            for ((ways, shown) in listOf("\"google\"" to "Continue with Google", "\"apple\"" to "Continue with Apple", "\"password\"" to password, "" to none)) {
                app.chosen = ConnectReply(200, """{"name":"x","version":"1","providers":[$ways],"self_hosted":true}""".encodeToByteArray())
                runBlocking { app.graph.account.useServer("connect.a-rather-long-name.example.com:8443") }
                waitFor("Signing in to connect.a-rather-long-name.example.com:8443")
                waitFor(shown)
                for (other in listOf("Continue with Google", "Continue with Apple", password, none) - shown) gone(other)
                if (shown == password) {
                    shots("own-password")
                    compose.onNodeWithText("Sign in").assertDoesNotExist() // one button for it, not two
                    while (shadowOf(app).nextStartedActivity != null) Unit
                    tap(password)
                    var page: String? = null
                    compose.waitUntil(20_000) { shadowOf(app).nextStartedActivity?.also { page = it.dataString } != null }
                    assertTrue(page, page!!.startsWith("https://connect.a-rather-long-name.example.com:8443/signin/password?"))
                    runBlocking { app.graph.account.cancelSignin() }
                }
                if (ways == "\"google\"") shots("own-google")
                if (ways == "") shots("own-none")
                runBlocking { app.graph.account.useDefaultServer() }
                gone("Signing in to")
            }
        }
    }

    /** What went wrong before belongs to the server before, and a way in added on the chosen one shows up by itself. */
    @Test
    fun theScreenFollowsTheServer() {
        RuntimeEnvironment.setQualifiers(AccountUiTest.COVER)
        val app = ApplicationProvider.getApplicationContext<TestApp>()
        fun says(ways: String) = ConnectReply(200, """{"name":"x","version":"1","providers":[$ways],"self_hosted":true}""".encodeToByteArray())
        ActivityScenario.launch(MainActivity::class.java).use { screen ->
            waitFor("Continue with Google")
            shadowOf(app).checkActivities(true) // no browser
            tap("Continue with Google")
            waitFor("no browser to sign in with")
            shadowOf(app).checkActivities(false)
            runBlocking { app.graph.account.cancelSignin() }
            waitFor("Use my own server")
            waitFor("no browser to sign in with")

            app.chosen = says("")
            tap("Use my own server")
            compose.onNode(hasSetTextAction()).performTextInput("connect.example.com")
            compose.onNodeWithText("Use this server").performClick()
            waitFor("Signing in to connect.example.com")
            gone("no browser to sign in with")
            waitFor("no way to sign in yet")

            // they add one on the server and come back
            app.chosen = says("\"apple\"")
            screen.moveToState(Lifecycle.State.CREATED)
            screen.moveToState(Lifecycle.State.RESUMED)
            waitFor("Continue with Apple")
            gone("no way to sign in yet")
            runBlocking { app.graph.account.useDefaultServer() }
            waitFor("Continue with Google")
        }
    }
}
