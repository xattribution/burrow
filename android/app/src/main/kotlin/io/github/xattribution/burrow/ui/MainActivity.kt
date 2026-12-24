package io.github.xattribution.burrow.ui

import android.content.Intent
import android.os.Bundle
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.compose.runtime.mutableStateOf
import io.github.xattribution.burrow.BuildConfig
import io.github.xattribution.burrow.graph
import io.github.xattribution.burrow.ui.theme.BurrowTheme
import kotlinx.coroutines.launch

class MainActivity : ComponentActivity() {
    /** A pairing link (burrow://pair, from any Burrow) or a join link of this edition this activity was opened with (from a QR scanned in another app). */
    private val pairLink = mutableStateOf<String?>(null)

    override fun onCreate(savedInstanceState: Bundle?) {
        enableEdgeToEdge()
        super.onCreate(savedInstanceState)
        if (savedInstanceState == null) pairLink.value = linkOf(intent)
        setContent {
            BurrowTheme {
                BurrowUi(pairLink = pairLink.value, onLinkUsed = { pairLink.value = null })
            }
        }
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        linkOf(intent)?.let { pairLink.value = it }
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
