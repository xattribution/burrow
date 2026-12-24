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
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.unit.dp
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties
import io.github.xattribution.burrow.AppGraph
import io.github.xattribution.burrow.core.AccountPhase
import io.github.xattribution.burrow.core.AccountState
import io.github.xattribution.burrow.data.Place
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
    var busy by remember { mutableStateOf(false) }

    if (s.phase != AccountPhase.READY) {
        if (g.connectUrl.isEmpty() && s.phase == AccountPhase.WELCOME) return
        ListItem(
            headlineContent = { Text(if (s.phase == AccountPhase.REMOVED) "This phone was taken off the account" else "Burrow account") },
            supportingContent = { Text("Reach the folders on all your devices, without setting up a server.") },
            trailingContent = { TextButton(onClick = { signing = true }) { Text(if (s.phase == AccountPhase.APPROVE) "Continue" else "Sign in") } },
        )
        HorizontalDivider()
        if (signing) Dialog(onDismissRequest = { signing = false }, properties = DialogProperties(usePlatformDefaultWidth = false, decorFitsSystemWindows = false)) {
            WelcomeScreen(link = null, onLinkUsed = {}, onClose = { signing = false })
        }
        return
    }
    Column(Modifier.fillMaxWidth()) {
        ListItem(
            headlineContent = { Text(s.email.ifEmpty { "Burrow account" }) },
            supportingContent = {
                val lines = planLines(s)
                if (lines.isNotEmpty()) Column(verticalArrangement = Arrangement.spacedBy(2.dp)) { lines.forEach { Text(it) } }
            },
            trailingContent = { if (busy) CircularProgressIndicator() else TextButton(onClick = { leaving = true }) { Text("Sign out") } },
        )
        if (s.server.startsWith("https://") && s.plan.state.let { it.isNotEmpty() && it != "self_hosted" }) ListItem(
            headlineContent = { Text("Plan and payment") },
            supportingContent = { Text("Opens your account page in the browser.") },
            trailingContent = { TextButton(onClick = { runCatching { openPage(ctx, s.server + "/account") } }) { Text("Open") } },
        )
        HorizontalDivider()
    }
    if (leaving) AlertDialog(
        onDismissRequest = { leaving = false },
        title = { Text("Sign out of Burrow?") },
        text = {
            Text(
                "This phone can no longer reach your devices, and folder syncing with them stops. Nothing is deleted." +
                    if (s.devices.size == 1) " It is the only device on the account, so without a recovery code you start over next time." else " To come back, sign in and approve it on another device.",
            )
        },
        confirmButton = {
            TextButton(onClick = {
                leaving = false
                busy = true
                // outlives this screen, which goes away halfway through
                g.scope.launch { signOut(g) }
            }) { Text("Sign out", color = MaterialTheme.colorScheme.error) }
        },
        dismissButton = { TextButton(onClick = { leaving = false }) { Text("Cancel") } },
    )
}

/** Stops what depends on the account, then leaves it. */
suspend fun signOut(g: AppGraph) {
    g.db.pairQueries.all().executeAsList().filter { it.place.startsWith(Place.DEVICE) }.forEach { g.scheduler.cancel(it.id); g.db.pairQueries.remove(it.id) }
    g.scheduler.reschedule()
    g.account.signOut()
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
