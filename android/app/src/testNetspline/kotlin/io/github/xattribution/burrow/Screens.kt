package io.github.xattribution.burrow

import android.content.Intent
import android.net.ConnectivityManager
import android.net.NetworkCapabilities
import android.net.Uri
import androidx.compose.ui.semantics.SemanticsActions
import androidx.compose.ui.semantics.SemanticsNode
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.semantics.getOrNull
import androidx.compose.ui.test.ExperimentalTestApi
import androidx.compose.ui.test.SemanticsMatcher
import androidx.compose.ui.test.hasClickAction
import androidx.compose.ui.test.hasContentDescription
import androidx.compose.ui.test.hasSetTextAction
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.isRoot
import androidx.compose.ui.test.isSelectable
import androidx.compose.ui.test.junit4.ComposeTestRule
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.performTextInput
import androidx.compose.ui.test.performTextReplacement
import androidx.test.core.app.ActivityScenario
import androidx.test.core.app.ApplicationProvider
import com.github.takahirom.roborazzi.ExperimentalRoborazziApi
import com.github.takahirom.roborazzi.captureScreenRoboImage
import io.github.xattribution.burrow.ui.MainActivity
import org.junit.Assert.assertEquals
import org.robolectric.RuntimeEnvironment
import org.robolectric.Shadows.shadowOf
import org.robolectric.shadows.ShadowNetworkCapabilities
import org.robolectric.util.ReflectionHelpers
import java.io.File

/** Working the Netspline app in a test the way a person does, and taking pictures of it. */
@OptIn(ExperimentalTestApi::class, ExperimentalRoborazziApi::class, coil3.annotation.DelicateCoilApi::class)
class Screens(private val compose: ComposeTestRule, private val what: String) : AutoCloseable {
    val app: TestApp get() = ApplicationProvider.getApplicationContext()
    var scenario: ActivityScenario<MainActivity>? = null

    override fun close() { scenario?.close() }

    // Compose passes on state changes from a coroutine that dies with the first test's main looper,
    // and what waits on the main thread needs its clock moved on
    fun settle() {
        androidx.compose.runtime.snapshots.Snapshot.sendApplyNotifications()
        shadowOf(android.os.Looper.getMainLooper()).idleFor(java.time.Duration.ofMillis(50))
    }

    fun until(ms: Long = 20_000, ok: () -> Boolean) = compose.waitUntil(ms) { settle(); ok() }

    fun launch(intent: Intent = Intent(app, MainActivity::class.java), q: String = COVER) {
        coil3.SingletonImageLoader.reset() // the one of the test before asks a server that is gone
        RuntimeEnvironment.setQualifiers(q)
        val cm = app.getSystemService(ConnectivityManager::class.java)
        val caps = ShadowNetworkCapabilities.newInstance()
        shadowOf(caps).addTransportType(NetworkCapabilities.TRANSPORT_WIFI)
        shadowOf(cm).setNetworkCapabilities(cm.activeNetwork, caps)
        scenario = ActivityScenario.launch(intent)
    }

    fun open(i: Intent) = scenario!!.onActivity { a -> ReflectionHelpers.callInstanceMethod<Unit>(a, "onNewIntent", ReflectionHelpers.ClassParameter.from(Intent::class.java, i)) }
    fun onShell(f: (io.github.xattribution.burrow.ui.net.Shell) -> Unit) = scenario!!.onActivity { f(androidx.lifecycle.ViewModelProvider(it)[io.github.xattribution.burrow.ui.net.Shell::class.java]) }
    fun open(link: String) = open(Intent(Intent.ACTION_VIEW, Uri.parse(link)))

    fun texts(): List<String> = runCatching {
        fun all(n: SemanticsNode): List<String> = (n.config.getOrNull(SemanticsProperties.Text).orEmpty().map { it.text } + n.config.getOrNull(SemanticsProperties.EditableText)?.text.orEmpty()).filter { it.isNotEmpty() } + n.children.flatMap(::all)
        compose.onAllNodes(isRoot()).fetchSemanticsNodes().flatMap(::all)
    }.getOrDefault(emptyList())

    fun waitFor(text: String, ms: Long = 30_000) {
        try {
            compose.waitUntil(ms) { settle(); compose.onAllNodesWithText(text, substring = true).fetchSemanticsNodes().isNotEmpty() }
        } catch (e: Throwable) {
            runCatching { shot("fail") }
            throw AssertionError("waiting for \"$text\"; on screen: ${texts()}\n${app.graph.account.state.value}", e)
        }
    }

    fun gone(text: String) = try {
        compose.waitUntil(20_000) { settle(); compose.onAllNodesWithText(text, substring = true).fetchSemanticsNodes().isEmpty() }
    } catch (e: Throwable) {
        throw AssertionError("still there: \"$text\"; on screen: ${texts()}", e)
    }

    /** Presses without a finger: right after the window had other sizes a touch can still miss. */
    fun press(text: String, nth: Int = 0) = press(hasText(text), nth)
    fun pressIcon(name: String, nth: Int = 0) = press(hasContentDescription(name), nth)
    fun press(m: SemanticsMatcher, nth: Int = 0) {
        val it = m and hasClickAction() and androidx.compose.ui.test.isEnabled()
        try {
            compose.waitUntil(20_000) { settle(); compose.onAllNodes(it).fetchSemanticsNodes().size > nth }
        } catch (e: Throwable) {
            runCatching { shot("fail") }
            throw AssertionError("nothing to press: ${m.description}; on screen: ${texts()}", e)
        }
        compose.onAllNodes(it)[nth].fetchSemanticsNode().let { n -> scenario!!.onActivity { n.config[SemanticsActions.OnClick].action!!() } }
        compose.waitForIdle()
    }

    fun type(text: String, name: String? = null) {
        val f = if (name == null) hasSetTextAction() else hasSetTextAction() and hasContentDescription(name)
        compose.waitUntil(20_000) { settle(); compose.onAllNodes(f).fetchSemanticsNodes().isNotEmpty() }
        compose.onAllNodes(f)[0].performTextReplacement(text)
        compose.waitForIdle()
    }

    fun tab(name: String) = press(hasText(name) and isSelectable())
    fun more(name: String) { tab("More"); press(name) }
    fun back() { scenario!!.onActivity { it.onBackPressedDispatcher.onBackPressed() }; compose.waitForIdle() }

    fun shot(name: String) {
        compose.waitForIdle()
        // pictures come from the server and are decoded beside the app's own clock
        pictures(12)
        if (PICTURES.isNotEmpty()) {
            // a picture fades in from the first time it is drawn, which is when one is taken here
            captureScreenRoboImage("build/first-look.png")
            pictures(8)
        }
        captureScreenRoboImage("$SHOTS/$what-$name.png")
        compose.places("$SHOTS/$what-$name.json")
    }

    private fun pictures(n: Int) { if (PICTURES.isNotEmpty()) repeat(n) { Thread.sleep(60); settle(); compose.waitForIdle() } }

    /** The same screen folded and unfolded, light and dark. */
    fun shots(name: String) {
        for ((size, q) in listOf("cover" to COVER, "open" to OPEN)) for (dark in listOf(null, false, true)) {
            RuntimeEnvironment.setQualifiers(if (dark == true) q.replace("-x", "-night-x") else q)
            compose.waitForIdle()
            if (dark == null) { pictures(25); continue } // the first layout after another size still has some of its measures
            shot("$name-$size${if (dark) "-dark" else ""}")
        }
        RuntimeEnvironment.setQualifiers(COVER)
        compose.waitForIdle()
        noSlop()
    }

    /** What must never be on a screen of this edition, whatever it shows. */
    fun noSlop() {
        val all = texts()
        for (t in all) {
            assertEquals("no exclamation marks: $t", false, t.contains('!'))
            assertEquals("no em dashes: $t", false, t.contains('\u2014'))
            assertEquals("the other edition's name: $t", false, t.contains("burrow", ignoreCase = true))
        }
        fun desc(n: SemanticsNode): List<String> = n.config.getOrNull(SemanticsProperties.ContentDescription).orEmpty() + n.children.flatMap(::desc)
        val icons = compose.onAllNodes(isRoot()).fetchSemanticsNodes().flatMap(::desc)
        for (d in icons) assertEquals("no info icons: $d", false, Regex("(?i)\\b(info|information|learn more|what is this|tip)\\b").containsMatchIn(d))
    }

    /** Signs in on [server] through the browser it opens, as [person], and comes back the way the browser does. */
    fun page(): String {
        var page: Intent? = null
        compose.waitUntil(20_000) { shadowOf(app).nextStartedActivity?.also { page = it } != null }
        assertEquals(Intent.ACTION_VIEW, page!!.action)
        return page!!.dataString!!
    }
}

/** Photos to look at, where there are some; tests go without. */
val PICTURES: List<File> = System.getenv("SHOT_PHOTOS")?.let { File(it).listFiles { f -> f.name.endsWith(".jpg") }?.sortedBy { f -> f.name.length * 1000 + f.name.hashCode() % 1000 } }.orEmpty()
