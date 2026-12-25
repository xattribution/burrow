package io.github.xattribution.burrow.ui

import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.ui.platform.LocalContext
import androidx.lifecycle.viewmodel.compose.viewModel
import io.github.xattribution.burrow.AppGraph
import io.github.xattribution.burrow.core.AccountPhase
import io.github.xattribution.burrow.graph
import io.github.xattribution.burrow.ui.account.WelcomeScreen
import io.github.xattribution.burrow.ui.net.NetApp
import io.github.xattribution.burrow.ui.net.NetTheme
import io.github.xattribution.burrow.ui.net.OpenedWith
import io.github.xattribution.burrow.ui.net.Shell
import io.github.xattribution.burrow.work.Notices

/** What the two editions do differently on screen; the other half is in src/burrow. */
@Composable
fun EditionTheme(content: @Composable () -> Unit) = NetTheme(content)

/** Not on an account and not paired: the first screen. Otherwise the app. */
@Composable
fun EditionUi(link: String?, onLinkUsed: () -> Unit, ask: String?, onAsked: () -> Unit) {
    val g = LocalContext.current.graph
    val paired by g.device.state.collectAsState()
    val account by g.account.state.collectAsState()
    if (account.loading) return // a moment: the saved account is being checked
    if (paired == null && account.phase != AccountPhase.READY) {
        val shell: Shell = viewModel()
        LaunchedEffect(Unit) { shell.reset() }
        WelcomeScreen(link, onLinkUsed)
    }
    else {
        OpenedWith(link, onLinkUsed)
        NetApp(ask, onAsked)
    }
}

fun editionStarted(g: AppGraph) = Notices.of(g).start()
