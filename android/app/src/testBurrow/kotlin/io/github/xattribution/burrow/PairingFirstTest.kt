package io.github.xattribution.burrow

import android.content.Intent
import android.net.Uri
import androidx.compose.ui.test.ExperimentalTestApi
import androidx.compose.ui.test.junit4.createEmptyComposeRule
import androidx.compose.ui.test.onAllNodesWithText
import androidx.test.core.app.ActivityScenario
import androidx.test.core.app.ApplicationProvider
import com.github.takahirom.roborazzi.captureScreenRoboImage
import io.github.xattribution.burrow.ui.MainActivity
import org.junit.Assert.assertEquals
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.annotation.GraphicsMode

/** This edition starts with pairing and never mentions an account, whatever link it is opened with. */
@OptIn(ExperimentalTestApi::class, com.github.takahirom.roborazzi.ExperimentalRoborazziApi::class)
@RunWith(RobolectricTestRunner::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class PairingFirstTest {
    @get:Rule
    val compose = createEmptyComposeRule()

    private fun shown(text: String) = compose.onAllNodesWithText(text, substring = true).fetchSemanticsNodes().size

    @Test
    fun startsWithPairing() {
        for ((size, q) in listOf("cover" to AccountUiTest.COVER, "open" to AccountUiTest.OPEN)) for (link in listOf(null, "burrow://join?code=BJ-X")) {
            RuntimeEnvironment.setQualifiers(q)
            val ctx = ApplicationProvider.getApplicationContext<TestApp>()
            val i = Intent(ctx, MainActivity::class.java).apply { if (link != null) setAction(Intent.ACTION_VIEW).setData(Uri.parse(link)) }
            ActivityScenario.launch<MainActivity>(i).use {
                compose.waitUntil(20_000) { shown("Paste a pairing link") == 1 }
                assertEquals(1, shown("Pair with Burrow"))
                for (t in listOf("Sign in", "Continue with", "account", "join code")) assertEquals(t, 0, shown(t))
                if (link == null) captureScreenRoboImage("$SHOTS/first-$size.png")
            }
        }
    }
}
