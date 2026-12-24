package io.github.xattribution.burrow.ui

import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.Devices
import androidx.compose.material.icons.outlined.Folder
import androidx.compose.material.icons.outlined.Link
import androidx.compose.material.icons.outlined.Settings
import androidx.compose.material.icons.outlined.Sync
import androidx.compose.material3.Badge
import androidx.compose.material3.Icon
import androidx.compose.material3.Text
import androidx.compose.material3.adaptive.navigationsuite.NavigationSuiteScaffold
import androidx.compose.material3.adaptive.navigationsuite.NavigationSuiteDefaults
import androidx.compose.material3.MaterialTheme
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.remember
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.platform.LocalContext
import io.github.xattribution.burrow.core.AccountPhase
import io.github.xattribution.burrow.core.PendingJoin
import io.github.xattribution.burrow.graph
import io.github.xattribution.burrow.ui.account.DevicesScreen
import io.github.xattribution.burrow.ui.account.ApprovedSheet
import io.github.xattribution.burrow.ui.account.JoinPrompt
import io.github.xattribution.burrow.ui.account.RecoverySheet
import io.github.xattribution.burrow.ui.account.WelcomeScreen
import io.github.xattribution.burrow.ui.files.FilesScreen
import io.github.xattribution.burrow.ui.links.LinksScreen
import io.github.xattribution.burrow.ui.pair.PairScreen
import io.github.xattribution.burrow.ui.settings.SettingsScreen
import io.github.xattribution.burrow.ui.sync.SyncScreen

enum class Dest(val label: String, val icon: ImageVector) {
    FILES("Files", Icons.Outlined.Folder),
    DEVICES("Devices", Icons.Outlined.Devices),
    SYNC("Sync", Icons.Outlined.Sync),
    LINKS("Links", Icons.Outlined.Link),
    SETTINGS("Settings", Icons.Outlined.Settings),
}

/** Not paired and not on an account: the first screen. Otherwise the app, with navigation that fits the window. */
@Composable
fun BurrowUi(pairLink: String?, onLinkUsed: () -> Unit) {
    val g = LocalContext.current.graph
    val paired by g.device.state.collectAsState()
    val account by g.account.state.collectAsState()
    if (account.loading) return // a moment: the saved account is being checked
    UpdatePrompt()
    val onAccount = account.phase == AccountPhase.READY
    if (paired == null && !onAccount) {
        val joining = pairLink?.startsWith("burrow://join") == true || account.phase != AccountPhase.WELCOME
        var welcome by rememberSaveable { mutableStateOf(g.connectUrl.isNotEmpty()) }
        if (joining) welcome = true
        if (welcome) WelcomeScreen(link = pairLink, onLinkUsed = onLinkUsed, onClose = if (g.connectUrl.isEmpty()) ({ welcome = false }) else null)
        else PairScreen(initialLink = pairLink, onLinkUsed = onLinkUsed)
        return
    }
    // a device asking to join is brought up once, wherever in the app the person is; later it waits under Devices
    var asked by rememberSaveable { mutableStateOf("") }
    var reviewing by remember { mutableStateOf<PendingJoin?>(null) }
    LaunchedEffect(account.joins) {
        val j = account.joins.lastOrNull()
        if (reviewing == null && j != null && j.id != asked) {
            asked = j.id
            reviewing = j
        }
    }
    val approved = account.approved
    when {
        approved != null -> ApprovedSheet(approved) { g.account.closeApproved() }
        reviewing != null -> JoinPrompt(reviewing!!) { reviewing = null }
        account.offerCode && onAccount -> RecoverySheet(account.recovery) { g.account.closeOffer() }
    }
    var place by rememberSaveable { mutableStateOf<String?>(null) }
    var dest by rememberSaveable { mutableStateOf(Dest.FILES) }
    if (dest == Dest.DEVICES && !onAccount) dest = Dest.FILES
    LaunchedEffect(pairLink) { if (pairLink != null) dest = Dest.SETTINGS } // where such links are answered
    // bottom bar on a phone or folded screen, a rail when unfolded or on a tablet
    // the bar sits on the same black as the screen; only the selected item is marked
    val black = MaterialTheme.colorScheme.background
    NavigationSuiteScaffold(
        containerColor = black,
        navigationSuiteColors = NavigationSuiteDefaults.colors(navigationBarContainerColor = black, navigationRailContainerColor = black),
        navigationSuiteItems = {
            Dest.entries.filter { it != Dest.DEVICES || onAccount }.forEach { d ->
                item(
                    selected = d == dest, onClick = { dest = d }, icon = { Icon(d.icon, contentDescription = null) }, label = { Text(d.label) },
                    badge = if (d == Dest.DEVICES && account.joins.isNotEmpty()) ({ Badge { Text("${account.joins.size}") } }) else null,
                )
            }
        },
    ) {
        when (dest) {
            Dest.FILES -> FilesScreen(goTo = place, onGone = { place = null })
            Dest.DEVICES -> DevicesScreen(onReview = { reviewing = it }, onOpen = { place = it; dest = Dest.FILES })
            Dest.SYNC -> SyncScreen()
            Dest.LINKS -> LinksScreen()
            Dest.SETTINGS -> SettingsScreen(pairLink = pairLink, onLinkUsed = onLinkUsed)
        }
    }
}
