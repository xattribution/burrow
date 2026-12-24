package io.github.xattribution.burrow

import androidx.compose.ui.test.ExperimentalTestApi
import androidx.compose.ui.test.junit4.createEmptyComposeRule
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollTo
import androidx.test.core.app.ActivityScenario
import androidx.test.core.app.ApplicationProvider
import com.github.takahirom.roborazzi.captureScreenRoboImage
import io.github.xattribution.burrow.ui.MainActivity
import org.junit.AfterClass
import org.junit.Assert.assertTrue
import org.junit.BeforeClass
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.GraphicsMode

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

    private fun waitFor(text: String) = compose.waitUntil(20_000) { compose.onAllNodesWithText(text, substring = true).fetchSemanticsNodes().isNotEmpty() }

    private fun shots(name: String) {
        for ((size, q) in listOf("phone" to AccountUiTest.PHONE, "cover" to AccountUiTest.COVER, "open" to AccountUiTest.OPEN)) for (dark in listOf(false, true)) {
            RuntimeEnvironment.setQualifiers(if (dark) q.replace("-x", "-night-x") else q)
            compose.waitForIdle()
            captureScreenRoboImage("build/outputs/roborazzi/account-$name-$size${if (dark) "-dark" else ""}.png")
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
            compose.onNodeWithText("Pair with my own Burrow server").performScrollTo().performClick()
            waitFor("Paste a pairing link")
            compose.onNodeWithContentDescription("Back").performClick()
            compose.onNodeWithText("Continue with Google").performClick()
            compose.waitUntil(10_000) { shadowOf(app).peekNextStartedActivity() != null }
            assertTrue(shadowOf(app).nextStartedActivity.dataString!!.startsWith("https://127.0.0.1:1/signin/google?device="))
            waitFor("Finish signing in in your browser")
            shots("browser")
        }
    }
}
