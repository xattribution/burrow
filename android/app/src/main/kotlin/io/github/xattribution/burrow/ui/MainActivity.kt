package io.github.xattribution.burrow.ui

import android.content.Intent
import android.os.Bundle
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.compose.runtime.mutableStateOf
import io.github.xattribution.burrow.BuildConfig
import io.github.xattribution.burrow.graph
import kotlinx.coroutines.launch

class MainActivity : ComponentActivity() {
    /** A pairing link (burrow://pair, from any Burrow) or a join link of this edition this activity was opened with (from a QR scanned in another app). */
    private val pairLink = mutableStateOf<String?>(null)

    /** What a notification was about that this was opened with. */
    private val ask = mutableStateOf<String?>(null)

    override fun onCreate(savedInstanceState: Bundle?) {
        enableEdgeToEdge()
        super.onCreate(savedInstanceState)
        if (savedInstanceState == null) {
            pairLink.value = linkOf(intent)
            ask.value = intent?.getStringExtra("ask")
        } else {
            pairLink.value = savedInstanceState.getString("link")
            ask.value = savedInstanceState.getString("ask")
        }
        setContent {
            EditionTheme {
                EditionUi(link = pairLink.value, onLinkUsed = { pairLink.value = null }, ask = ask.value, onAsked = { ask.value = null })
            }
        }
    }

    // Android may make this anew before anything of it was on the screen
    override fun onSaveInstanceState(outState: Bundle) {
        super.onSaveInstanceState(outState)
        outState.putString("link", pairLink.value)
        outState.putString("ask", ask.value)
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        linkOf(intent)?.let { pairLink.value = it }
        intent.getStringExtra("ask")?.let { ask.value = it }
    }

    private fun linkOf(i: Intent?): String? {
        val u = i?.data ?: return null
        val accounts = u.scheme == BuildConfig.SCHEME && graph.connectUrl.isNotEmpty()
        return when {
            u.scheme == "burrow" && u.host == "pair" -> u.toString()
            accounts && u.host == "join" -> u.toString()
            accounts && u.host == "signin" -> {
                // checked against the sign-in under way; anything else that opens this address is ignored
                graph.scope.launch { graph.account.finishSignin(u.toString()) }
                null
            }
            else -> null
        }
    }
}
