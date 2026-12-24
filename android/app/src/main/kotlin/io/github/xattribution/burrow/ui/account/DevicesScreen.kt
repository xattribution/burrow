@file:OptIn(ExperimentalMaterial3Api::class)

package io.github.xattribution.burrow.ui.account

import android.widget.Toast
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.Add
import androidx.compose.material.icons.outlined.Computer
import androidx.compose.material.icons.outlined.DeleteOutline
import androidx.compose.material.icons.outlined.Dns
import androidx.compose.material.icons.outlined.DriveFileRenameOutline
import androidx.compose.material.icons.outlined.Folder
import androidx.compose.material.icons.outlined.Key
import androidx.compose.material.icons.outlined.LaptopMac
import androidx.compose.material.icons.outlined.PhoneAndroid
import androidx.compose.material.icons.outlined.PhoneIphone
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.BottomSheetDefaults
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.ListItem
import androidx.compose.material3.ListItemDefaults
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.ModalBottomSheetProperties
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Scaffold
import androidx.compose.material3.SheetValue
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TopAppBar
import androidx.compose.material3.pulltorefresh.PullToRefreshBox
import androidx.compose.material3.rememberModalBottomSheetState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.window.SecureFlagPolicy
import io.github.xattribution.burrow.BuildConfig
import io.github.xattribution.burrow.core.AccountDevice
import io.github.xattribution.burrow.core.AccountState
import io.github.xattribution.burrow.core.PendingJoin
import io.github.xattribution.burrow.core.Recovery
import io.github.xattribution.burrow.core.kindName
import io.github.xattribution.burrow.data.Link
import io.github.xattribution.burrow.data.Place
import io.github.xattribution.burrow.core.serverName
import io.github.xattribution.burrow.graph
import io.github.xattribution.burrow.ui.common.formatDate
import io.github.xattribution.burrow.ui.common.formatWhen
import io.github.xattribution.burrow.ui.common.friendly
import io.github.xattribution.burrow.ui.common.seenText
import io.github.xattribution.burrow.ui.links.copy
import io.github.xattribution.burrow.ui.links.qrBitmap
import io.github.xattribution.burrow.ui.links.shareText
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.launch

fun deviceIcon(kind: String): ImageVector = when (kind) {
    "mac" -> Icons.Outlined.LaptopMac
    "nas" -> Icons.Outlined.Dns
    "android" -> Icons.Outlined.PhoneAndroid
    "ios" -> Icons.Outlined.PhoneIphone
    else -> Icons.Outlined.Computer
}

/** How [d] is reached right now, in a few words. */
@Composable
fun deviceStatus(d: AccountDevice): String {
    val g = LocalContext.current.graph
    val places by g.places.list.collectAsState()
    val conn = (places.firstOrNull { it.id == Place.DEVICE + d.id } as? Place.Device)?.conn
    val link by remember(conn) { conn?.status ?: MutableStateFlow<Link>(Link.Unknown) }.collectAsState()
    val l = link
    return when {
        d.isThis -> "This phone"
        d.asleep && l !is Link.Online -> seenText(d).orEmpty()
        l is Link.Online && l.atHome -> "Connected on this network"
        l is Link.Online -> "Connected over the internet"
        d.online -> "Online"
        else -> if (d.lastSeen > 0) "Last seen ${formatWhen(d.lastSeen)}" else ""
    }
}

/** The account's devices: how each is reached, and adding, naming and removing them. */
@Composable
fun DevicesScreen(onReview: (PendingJoin) -> Unit, onOpen: (String) -> Unit) {
    val ctx = LocalContext.current
    val g = ctx.graph
    val scope = rememberCoroutineScope()
    val s by g.account.state.collectAsState()
    var adding by remember { mutableStateOf(false) }
    var shown by remember { mutableStateOf<String?>(null) }
    var renaming by remember { mutableStateOf(false) }
    var recovery by remember { mutableStateOf(false) }
    var refreshing by remember { mutableStateOf(false) }

    // a light question to each device that is on, so the way there is known and not guessed
    val on = s.devices.filter { it.online && it.hasFiles }.map { it.id }
    LaunchedEffect(on) { on.forEach { id -> launch { runCatching { g.places.conn(Place.DEVICE + id)?.use { it.me() } }.onFailure { if (it is CancellationException) throw it } } } }

    Scaffold(
        containerColor = MaterialTheme.colorScheme.background,
        topBar = { TopAppBar(title = { Text("Devices") }) },
    ) { pad ->
        PullToRefreshBox(isRefreshing = refreshing, onRefresh = {
            refreshing = true
            scope.launch { try { runCatching { g.account.reload() } } finally { refreshing = false } }
        }, modifier = Modifier.padding(pad).fillMaxSize(), contentAlignment = Alignment.TopCenter) {
            LazyColumn(Modifier.widthIn(max = 720.dp).fillMaxSize()) {
                s.alert?.let { item { Notice(it, error = true) } }
                // the notice says so by itself when the code stopped working
                if (s.manager && s.recovery == Recovery.REPLACE) item { Notice("Your recovery code was used, or the device that made it is gone. Make a new one.", action = "Make one") { recovery = true } }
                s.notice?.let { item { Notice(it, action = "OK") { g.account.dismissNotice() } } }
                if (!s.online) item { Notice("No connection to ${BuildConfig.APP_NAME}. Devices on this network still work.") }
                items(s.joins, key = { "j${it.id}" }) { j ->
                    Notice("A new ${kindName(j.kind)} asks to join", action = "Review") { onReview(j) }
                }
                items(s.devices, key = { it.id }) { d ->
                    ListItem(
                        modifier = Modifier.clickable { shown = d.id }.padding(vertical = 4.dp),
                        colors = ListItemDefaults.colors(containerColor = Color.Transparent),
                        leadingContent = { Icon(deviceIcon(d.kind), null, Modifier.size(28.dp), tint = if (d.asleep) MaterialTheme.colorScheme.onSurfaceVariant else MaterialTheme.colorScheme.primary) },
                        headlineContent = { Text(d.name, style = MaterialTheme.typography.titleMedium, maxLines = 1, overflow = TextOverflow.Ellipsis) },
                        supportingContent = { Text(deviceStatus(d), maxLines = 1, overflow = TextOverflow.Ellipsis) },
                        trailingContent = folders(d)?.let { t -> { Text(t, style = MaterialTheme.typography.bodyMedium) } },
                    )
                }
                if (s.manager) item {
                    Button(onClick = { adding = true }, modifier = Modifier.padding(16.dp).fillMaxWidth().heightIn(min = 52.dp)) {
                        Icon(Icons.Outlined.Add, null, Modifier.size(20.dp))
                        Text("Add a device", Modifier.padding(start = 10.dp))
                    }
                }
                if (s.manager) item {
                    HorizontalDivider(Modifier.padding(horizontal = 16.dp), color = MaterialTheme.colorScheme.outlineVariant)
                    ListItem(
                        modifier = Modifier.clickable { recovery = true }.padding(vertical = 4.dp),
                        colors = ListItemDefaults.colors(containerColor = Color.Transparent),
                        leadingContent = { Icon(Icons.Outlined.Key, null, Modifier.size(28.dp), tint = MaterialTheme.colorScheme.primary) },
                        headlineContent = { Text("Recovery code", style = MaterialTheme.typography.titleMedium) },
                        supportingContent = {
                            Text(when (s.recovery) {
                                Recovery.NONE, Recovery.UNSAVED -> "Not saved yet. It gets you back in if you lose every device."
                                Recovery.SAVED -> "Saved"
                                Recovery.REPLACE -> "Time for a new one"
                                Recovery.ELSEWHERE -> "Made on ${s.recoveryBy}"
                            })
                        },
                    )
                }
            }
        }
    }
    if (adding) AddDeviceSheet(s.email) { adding = false }
    if (recovery) RecoverySheet(s.recovery) { recovery = false }
    shown?.let { id ->
        val d = s.devices.firstOrNull { it.id == id }
        if (d == null) shown = null
        else DeviceSheet(d, canRemove = s.manager && !d.isThis && !d.runsAccount, onOpen = { shown = null; onOpen(Place.DEVICE + id) }, onRename = { shown = null; renaming = true }) { shown = null }
    }
    if (renaming) RenameDialog(s.name) { renaming = false }
}

private fun folders(d: AccountDevice): String? = when {
    d.isThis || d.kind == "android" || d.kind == "ios" -> null
    d.presence.folders == 0 -> "Nothing shared"
    d.presence.folders == 1 -> "1 folder"
    else -> "${d.presence.folders} folders"
}

/** Something to know or decide, above the list, on a plain raised surface. */
@Composable
fun Notice(text: String, error: Boolean = false, action: String? = null, onAction: () -> Unit = {}) {
    Surface(color = MaterialTheme.colorScheme.surfaceContainerHigh, shape = MaterialTheme.shapes.large, modifier = Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 6.dp)) {
        Row(Modifier.padding(start = 16.dp, end = 8.dp).heightIn(min = 56.dp).padding(vertical = 8.dp), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            Text(text, Modifier.weight(1f).padding(end = 8.dp), color = if (error) MaterialTheme.colorScheme.error else MaterialTheme.colorScheme.onSurface)
            if (action != null) Button(onClick = onAction) { Text(action) }
        }
    }
}

@Composable
internal fun Sheet(onClose: () -> Unit, secret: Boolean = false, /** Stays up until its own button closes it. */ hold: Boolean = false, content: @Composable () -> Unit) {
    val held by rememberUpdatedState(hold)
    ModalBottomSheet(
        onDismissRequest = { if (!held) onClose() }, sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true, confirmValueChange = { !(held && it == SheetValue.Hidden) }),
        dragHandle = { if (hold) Spacer(Modifier.height(32.dp)) else BottomSheetDefaults.DragHandle() },
        // a recovery code stays out of screenshots and the list of recent apps
        properties = ModalBottomSheetProperties(securePolicy = if (secret) SecureFlagPolicy.SecureOn else SecureFlagPolicy.Inherit),
    ) {
        Column(
            Modifier.fillMaxWidth().verticalScroll(rememberScrollState()).padding(horizontal = 24.dp).padding(bottom = 24.dp).navigationBarsPadding(),
            horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(16.dp),
        ) { content() }
    }
}

@Composable
private fun DeviceSheet(d: AccountDevice, canRemove: Boolean, onOpen: () -> Unit, onRename: () -> Unit, onClose: () -> Unit) {
    val ctx = LocalContext.current
    val g = ctx.graph
    val scope = rememberCoroutineScope()
    var removing by remember { mutableStateOf(false) }
    var busy by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf<String?>(null) }
    ModalBottomSheet(onDismissRequest = onClose, sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true)) {
        Column(Modifier.fillMaxWidth().padding(bottom = 16.dp).navigationBarsPadding()) {
            Column(Modifier.padding(horizontal = 24.dp).padding(bottom = 12.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                Text(d.name, style = MaterialTheme.typography.headlineSmall)
                Text(listOfNotNull(deviceStatus(d), folders(d)?.let { if (it == "Nothing shared") "nothing shared yet" else it }).filter { it.isNotEmpty() }.joinToString(", "), color = MaterialTheme.colorScheme.onSurfaceVariant)
                if (d.kind == "nas" && !d.manager) Text("It can't add or remove devices.", color = MaterialTheme.colorScheme.onSurfaceVariant)
                if (d.runsAccount) Text("Your account runs on it.", color = MaterialTheme.colorScheme.onSurfaceVariant)
            }
            val row: @Composable (ImageVector, String, Color, () -> Unit) -> Unit = { icon, label, color, act ->
                ListItem(
                    modifier = Modifier.clickable(enabled = !busy, onClick = act), colors = ListItemDefaults.colors(containerColor = Color.Transparent),
                    leadingContent = { Icon(icon, null, tint = color) }, headlineContent = { Text(label, color = color) },
                )
            }
            val ink = MaterialTheme.colorScheme.onSurface
            if (d.hasFiles) row(Icons.Outlined.Folder, "Open its folders", ink, onOpen)
            if (d.isThis) row(Icons.Outlined.DriveFileRenameOutline, "Rename", ink, onRename)
            if (canRemove) row(Icons.Outlined.DeleteOutline, "Remove from the account", MaterialTheme.colorScheme.error) { removing = true }
            if (busy) CircularProgressIndicator(Modifier.align(Alignment.CenterHorizontally).padding(8.dp))
            error?.let { Text(it, color = MaterialTheme.colorScheme.error, modifier = Modifier.padding(horizontal = 24.dp)) }
        }
    }
    if (removing) RemoveDialog(d, { removing = false }) {
        removing = false
        busy = true
        error = null
        scope.launch {
            try {
                g.account.removeDevice(d.id)
                onClose()
            } catch (e: Exception) {
                if (e is CancellationException) throw e
                error = friendly(e)
            } finally {
                busy = false
            }
        }
    }
}

@Composable
private fun RemoveDialog(d: AccountDevice, onClose: () -> Unit, onRemove: () -> Unit) = AlertDialog(
    onDismissRequest = onClose,
    title = { Text("Remove ${d.name}?") },
    text = { Text("It can no longer reach your other devices, and they can't reach it. Its files stay on it. Join codes you handed out stop working." + if (d.endsCode) " Your recovery code stops working too. Make a new one after this." else "") },
    confirmButton = { TextButton(onClick = onRemove) { Text("Remove", color = MaterialTheme.colorScheme.error) } },
    dismissButton = { TextButton(onClick = onClose) { Text("Cancel") } },
)

/**
 * Back in with the recovery code. A removal made after that code can be hidden from
 * this phone, so only the person can say whether every device on the list is theirs.
 */
@Composable
internal fun CheckDevices(s: AccountState) {
    val g = LocalContext.current.graph
    val scope = rememberCoroutineScope()
    var removing by remember { mutableStateOf<AccountDevice?>(null) }
    var leaving by remember { mutableStateOf(false) }
    var busy by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf<String?>(null) }
    fun run(block: suspend () -> Unit) {
        if (busy) return
        busy = true
        error = null
        scope.launch {
            try {
                block()
            } catch (e: Exception) {
                if (e is CancellationException) throw e
                error = friendly(e)
            } finally {
                busy = false
            }
        }
    }
    val others = s.devices.filter { !it.isThis }
    Page(onBack = null) {
        Heading(if (others.size == 1) "Is this device still yours?" else "Are these devices all still yours?")
        Quiet("Your recovery code worked. This phone connects to ${if (others.size == 1) "it" else "them"} after you say yes. " + if (others.size == 1) "If you no longer have it or don't recognize it, remove it." else "Remove what you no longer have or don't recognize.")
        Surface(color = MaterialTheme.colorScheme.surfaceContainerHigh, shape = MaterialTheme.shapes.large, modifier = Modifier.fillMaxWidth()) {
            Column {
                others.forEachIndexed { i, d ->
                    if (i > 0) HorizontalDivider(Modifier.padding(horizontal = 16.dp), color = MaterialTheme.colorScheme.outlineVariant)
                    ListItem(
                        colors = ListItemDefaults.colors(containerColor = Color.Transparent),
                        leadingContent = { Icon(deviceIcon(d.kind), null, Modifier.size(28.dp), tint = MaterialTheme.colorScheme.primary) },
                        headlineContent = { Text(d.presence.name.ifBlank { "Name not known" }, style = MaterialTheme.typography.titleMedium, maxLines = 2, overflow = TextOverflow.Ellipsis) },
                        supportingContent = {
                            val kind = kindName(d.kind).replaceFirstChar(Char::uppercase)
                            Text(kind + if (d.online) ", on now" else if (d.lastSeen > 0) ", last seen ${formatWhen(d.lastSeen)}" else "")
                        },
                        trailingContent = if (d.runsAccount) null else ({ TextButton(enabled = !busy, onClick = { removing = d }) { Text("Remove", color = if (busy) Color.Unspecified else MaterialTheme.colorScheme.error) } }),
                    )
                }
            }
        }
        if (s.recovery == Recovery.NONE) Quiet("Your recovery code no longer works. You can make a new one after this.")
        Problem(error ?: s.alert)
        Button(onClick = { run { g.account.confirmDevices(others.map { it.id }.toSet()) } }, enabled = !busy, modifier = Modifier.fillMaxWidth().heightIn(min = 52.dp)) {
            if (busy) CircularProgressIndicator(Modifier.size(20.dp), strokeWidth = 2.dp) else Text(if (others.size == 1) "Yes, it's mine" else "Yes, all are mine")
        }
        TextButton(onClick = { leaving = true }, colors = ButtonDefaults.textButtonColors(contentColor = MaterialTheme.colorScheme.onSurfaceVariant)) { Text("Sign out") }
    }
    removing?.let { d -> RemoveDialog(d, { removing = null }) { removing = null; run { g.account.removeDevice(d.id) } } }
    if (leaving) SignOutDialog(s) { leaving = false }
}

@Composable
private fun RenameDialog(name: String, onClose: () -> Unit) {
    val g = LocalContext.current.graph
    val scope = rememberCoroutineScope()
    var n by remember { mutableStateOf(name) }
    var error by remember { mutableStateOf<String?>(null) }
    AlertDialog(
        onDismissRequest = onClose,
        title = { Text("Name this phone") },
        text = { OutlinedTextField(n, { n = it; error = null }, singleLine = true, isError = error != null, supportingText = error?.let { { Text(it) } }) },
        confirmButton = {
            TextButton(enabled = n.isNotBlank(), onClick = {
                scope.launch {
                    try {
                        g.account.rename(n)
                        onClose()
                    } catch (e: Exception) {
                        if (e is CancellationException) throw e
                        error = friendly(e)
                    }
                }
            }) { Text("Save") }
        },
        dismissButton = { TextButton(onClick = onClose) { Text("Cancel") } },
    )
}

/** Two ways to add a device: sign in there, or hand it this code, which lets one device in by itself. */
@Composable
fun AddDeviceSheet(email: String, onClose: () -> Unit) {
    val ctx = LocalContext.current
    val g = ctx.graph
    val s by g.account.state.collectAsState()
    var made by remember { mutableStateOf<Pair<String, Long>?>(null) }
    var error by remember { mutableStateOf<String?>(null) }
    var tries by remember { mutableStateOf(0) }
    LaunchedEffect(tries) {
        error = null
        try {
            made = g.account.invite(1)
        } catch (e: Exception) {
            if (e is CancellationException) throw e
            error = friendly(e)
        }
    }
    Sheet(onClose) {
        Heading("Add a device")
        val m = made
        when {
            m != null -> {
                Quiet("Install ${BuildConfig.APP_NAME} on it, then scan this or paste the code. It works for one device until ${formatDate(m.second, ctx)}.")
                val bmp = remember(m.first) { qrBitmap(g.account.joinLink(m.first), 720) }
                Box(Modifier.background(Color.White, MaterialTheme.shapes.large).padding(12.dp)) { Image(bmp.asImageBitmap(), "QR code that adds a device", Modifier.size(232.dp)) }
                // breaks between groups, never inside one; Copy hands out the code itself
                Text(m.first.replace("-", "-\u200b").replace("@", "\u200b@"), style = MaterialTheme.typography.bodyMedium.copy(fontFamily = FontFamily.Monospace), textAlign = TextAlign.Center)
                Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    OutlinedButton(onClick = { copy(ctx, m.first); Toast.makeText(ctx, "Code copied", Toast.LENGTH_SHORT).show() }, modifier = Modifier.weight(1f).heightIn(min = 52.dp)) { Text("Copy") }
                    OutlinedButton(onClick = { shareText(ctx, m.first) }, modifier = Modifier.weight(1f).heightIn(min = 52.dp)) { Text("Send") }
                }
                if (email.isNotEmpty()) {
                    val how = if (s.server == g.account.defaultServer) "Or sign in there as $email." else "Or choose Use my own server there, type ${serverName(s.server)}, and sign in as $email."
                    Quiet("$how This phone then asks you about it.")
                }
            }
            error != null -> {
                Problem(error)
                Wide("Try again") { tries++ }
            }
            else -> CircularProgressIndicator(Modifier.padding(48.dp))
        }
    }
}

@Composable
fun RecoverySheet(state: Recovery, onClose: () -> Unit) {
    val ctx = LocalContext.current
    val g = ctx.graph
    val scope = rememberCoroutineScope()
    var code by remember { mutableStateOf<String?>(null) }
    var busy by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf<String?>(null) }
    // a new code that is up isn't lost to a stray tap or swipe: it can't be shown again
    Sheet(onClose, secret = true, hold = code != null) {
        Heading("Recovery code")
        val c = code
        if (c == null) {
            Quiet("It lets a new device in when you have none of your others. We can't make one for you, so keep it somewhere safe that isn't this phone.")
            if (state == Recovery.REPLACE) Quiet("The one you have was used, or the device that made it is gone. A new code replaces it.")
            else if (state == Recovery.SAVED || state == Recovery.ELSEWHERE) Quiet("A new code replaces the one you have.")
            Problem(error)
            Button(enabled = !busy, modifier = Modifier.fillMaxWidth().heightIn(min = 52.dp), onClick = {
                busy = true
                error = null
                scope.launch {
                    try {
                        code = g.account.newRecoveryCode()
                    } catch (e: Exception) {
                        if (e is CancellationException) throw e
                        error = friendly(e)
                    } finally {
                        busy = false
                    }
                }
            }) { if (busy) CircularProgressIndicator(Modifier.size(20.dp), strokeWidth = 2.dp) else Text(if (state == Recovery.SAVED || state == Recovery.ELSEWHERE || state == Recovery.REPLACE) "Replace the code" else "Show a new code") }
        } else {
            Quiet("Write it down or save it in a password manager. It isn't shown again.")
            Surface(color = MaterialTheme.colorScheme.surfaceContainerHighest, shape = MaterialTheme.shapes.large, modifier = Modifier.fillMaxWidth()) {
                // four groups to a line, so it is easy to copy by hand
                SelectionContainer {
                    Text(
                        c.split('-').let { p -> listOf(p.take(1) + p.drop(1).take(3)) + p.drop(4).chunked(4) }.joinToString("\n") { it.joinToString("-") },
                        style = MaterialTheme.typography.titleLarge.copy(fontFamily = FontFamily.Monospace), textAlign = TextAlign.Center, modifier = Modifier.padding(20.dp),
                    )
                }
            }
            OutlinedButton(onClick = { copy(ctx, c, secret = true) }, modifier = Modifier.fillMaxWidth().heightIn(min = 52.dp)) { Text("Copy") }
            Wide("I saved it") { scope.launch { g.account.recoverySaved(); onClose() } }
        }
    }
}
