package io.github.xattribution.burrow.ui.account

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.ListItem
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.unit.dp
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties
import io.github.xattribution.burrow.AppGraph
import io.github.xattribution.burrow.BuildConfig
import io.github.xattribution.burrow.core.AccountPhase
import io.github.xattribution.burrow.core.AccountState
import io.github.xattribution.burrow.core.LastManagerException
import io.github.xattribution.burrow.core.Recovery
import io.github.xattribution.burrow.data.Place
import io.github.xattribution.burrow.core.serverName
import io.github.xattribution.burrow.graph
import io.github.xattribution.burrow.ui.common.formatSize
import kotlinx.coroutines.launch
import java.text.DateFormat
import java.util.Date

/** The account in Settings: who, the plan, and leaving. Without an account, the way to one. */
@Composable
fun AccountSection() {
    val ctx = LocalContext.current
    val g = ctx.graph
    val scope = rememberCoroutineScope()
    val s by g.account.state.collectAsState()
    var signing by remember { mutableStateOf(false) }
    var leaving by remember { mutableStateOf(false) }

    if (s.phase != AccountPhase.READY) {
        if (g.connectUrl.isEmpty()) return
        ListItem(
            headlineContent = {
                Text(when (s.phase) {
                    AccountPhase.REMOVED -> "This phone was taken off the account"
                    AccountPhase.CHECK -> "Look at the list of your devices"
                    else -> "${BuildConfig.APP_NAME} account"
                })
            },
            supportingContent = { Text(if (s.phase == AccountPhase.CHECK) "This phone connects to them after you say they're all still yours." else "Reach the folders on all your devices, without setting up a server.") },
            trailingContent = { TextButton(onClick = { signing = true }) { Text(if (s.phase == AccountPhase.APPROVE || s.phase == AccountPhase.CHECK) "Continue" else "Sign in") } },
        )
        HorizontalDivider()
        if (signing) Dialog(onDismissRequest = { signing = false }, properties = DialogProperties(usePlatformDefaultWidth = false, decorFitsSystemWindows = false)) {
            WelcomeScreen(link = null, onLinkUsed = {}, onClose = { signing = false })
        }
        return
    }
    Column(Modifier.fillMaxWidth()) {
        ListItem(
            headlineContent = { Text(s.email.ifEmpty { "${BuildConfig.APP_NAME} account" }) },
            supportingContent = {
                val lines = planLines(s)
                if (lines.isNotEmpty()) Column(verticalArrangement = Arrangement.spacedBy(2.dp)) { lines.forEach { Text(it) } }
            },
            trailingContent = { if (s.busy) CircularProgressIndicator() else TextButton(onClick = { leaving = true }) { Text("Sign out") } },
        )
        if (s.server != g.account.defaultServer) ListItem(headlineContent = { Text("Connect server") }, supportingContent = { Text(serverName(s.server)) })
        if (s.server.startsWith("https://") && s.plan.state.let { it.isNotEmpty() && it != "self_hosted" }) ListItem(
            headlineContent = { Text("Plan and payment") },
            supportingContent = { Text("Opens your account page in the browser.") },
            trailingContent = { TextButton(onClick = { runCatching { openPage(ctx, s.server + "/account") } }) { Text("Open") } },
        )
        HorizontalDivider()
    }
    if (leaving) SignOutDialog(s) { leaving = false }
}

/** Says what signing out means for this account before it happens. */
@Composable
fun SignOutDialog(s: AccountState, onClose: () -> Unit) {
    val g = LocalContext.current.graph
    var recovery by remember { mutableStateOf(false) }
    // with nobody left to let this phone in again, the code is the only way back
    val noCode = s.lastManager && (s.recovery == Recovery.NONE || s.recovery == Recovery.UNSAVED)
    val needsCode = noCode && s.phase == AccountPhase.READY
    var busy by remember { mutableStateOf(false) }
    if (recovery) {
        RecoverySheet(s.recovery) { recovery = false }
        return
    }
    val leave: @Composable (String) -> Unit = { label ->
        TextButton(enabled = !busy, onClick = {
            busy = true
            // outlives this screen, which goes away halfway through
            g.scope.launch {
                try {
                    // if not, another device went just now, and this dialog says what that means
                    if (signOut(g, last = s.lastManager)) onClose()
                } finally {
                    busy = false
                }
            }
        }) { Text(label, color = if (busy) Color.Unspecified else MaterialTheme.colorScheme.error) }
    }
    AlertDialog(
        onDismissRequest = { if (!busy) onClose() },
        title = { Text("Sign out of ${BuildConfig.APP_NAME}?") },
        text = {
            Text(
                "This phone can no longer reach your devices, and folder syncing with them stops. Nothing is deleted. " + when {
                    needsCode -> "None of your other devices can let a device in, so a recovery code is the only way back. Make one first."
                    noCode -> "None of your other devices can let a device in, and no recovery code works any more. To be able to come back, first answer the question about your devices, then make a new code."
                    s.lastManager -> "None of your other devices can let a device in, so your recovery code is the only way back. Make sure you have it."
                    s.devices.size == 1 -> "It is the only device on the account. The next time you sign in, a new device list starts."
                    s.onNas -> "To come back, sign in and approve it on another device, or at ${serverName(s.server)} in a browser."
                    else -> "To come back, sign in and approve it on another device."
                },
            )
        },
        confirmButton = {
            if (needsCode) {
                leave("Sign out anyway")
                TextButton(enabled = !busy, onClick = { recovery = true }) { Text("Make a recovery code") }
            } else leave(if (noCode) "Sign out anyway" else "Sign out")
        },
        dismissButton = { TextButton(enabled = !busy, onClick = onClose) { Text("Cancel") } },
    )
}

/**
 * Leaves the account, then stops what depended on it. [last]: the person knows no other
 * device can let one in. False, and still on the account, when that turns out to be so and they don't.
 */
suspend fun signOut(g: AppGraph, last: Boolean = false): Boolean {
    try {
        g.account.signOut(last)
    } catch (e: LastManagerException) {
        return false
    }
    g.db.pairQueries.all().executeAsList().filter { it.place.startsWith(Place.DEVICE) }.forEach { g.scheduler.cancel(it.id); g.db.pairQueries.remove(it.id) }
    g.scheduler.reschedule()
    return true
}

private fun planLines(s: AccountState): List<String> {
    fun day(t: Long) = DateFormat.getDateInstance(DateFormat.MEDIUM).format(Date(t * 1000))
    val plan = when (s.plan.state) {
        "trial" -> if (s.plan.until > 0) "Trial until ${day(s.plan.until)}" else "Trial"
        "active" -> if (s.plan.until > 0) "Paid until ${day(s.plan.until)}" else "Paid"
        "past_due" -> "The last payment didn't go through"
        "ended" -> "Your plan has ended. Devices still reach each other on the same network."
        else -> null
    }
    val used = if (s.relay.limit > 0) "${formatSize(s.relay.used)} of ${formatSize(s.relay.limit)} passed on through our server this month" else null
    return listOfNotNull(plan, used)
}
