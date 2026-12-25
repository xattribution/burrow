@file:OptIn(ExperimentalLayoutApi::class)

package io.github.xattribution.burrow.ui.net

import android.Manifest
import android.content.ClipboardManager
import android.content.Intent
import android.content.pm.PackageManager
import android.os.Build
import android.provider.Settings
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.aspectRatio
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.LifecycleResumeEffect
import io.github.xattribution.burrow.AppGraph
import io.github.xattribution.burrow.BuildConfig
import io.github.xattribution.burrow.core.AccountPhase
import io.github.xattribution.burrow.core.AccountState
import io.github.xattribution.burrow.core.JoinCode
import io.github.xattribution.burrow.core.PairingLink
import io.github.xattribution.burrow.core.Recovery
import io.github.xattribution.burrow.core.serverName
import io.github.xattribution.burrow.data.Link
import io.github.xattribution.burrow.data.Place
import io.github.xattribution.burrow.data.RoutePreference
import io.github.xattribution.burrow.data.SmbSettings
import io.github.xattribution.burrow.graph
import io.github.xattribution.burrow.ui.account.WelcomeScreen
import io.github.xattribution.burrow.ui.account.signOut
import io.github.xattribution.burrow.ui.common.helpAddress
import io.github.xattribution.burrow.ui.common.openPage
import io.github.xattribution.burrow.ui.files.rememberPhoneAccessRequest
import io.github.xattribution.burrow.ui.pair.QrScanner
import io.github.xattribution.burrow.work.Notices
import java.text.DateFormat
import java.util.Date

fun helpAddress(g: AppGraph): String? = helpAddress(g.account.state.value.server, g.device.current, g.connection.status.value)

/** Asks to show notifications, when something was started that ends in one. */
@Composable
fun rememberNotify(onResult: () -> Unit = {}): () -> Unit {
    val ctx = LocalContext.current
    val ask = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) { onResult() }
    return { if (Build.VERSION.SDK_INT >= 33 && ctx.checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED) ask.launch(Manifest.permission.POST_NOTIFICATIONS) }
}

@Composable
fun SettingsPage() {
    val ctx = LocalContext.current
    val g = ctx.graph
    val shell = LocalShell.current
    val s by g.account.state.collectAsState()
    val paired by g.device.state.collectAsState()
    val places by g.places.list.collectAsState()
    var allowed by remember { mutableStateOf(g.phoneAccess()) }
    var notified by remember { mutableStateOf(Notices.allowed(ctx)) }
    var naming by remember { mutableStateOf(false) }
    val notices = remember { Notices.of(g) }
    LifecycleResumeEffect(Unit) { allowed = g.phoneAccess(); notified = Notices.allowed(ctx); onPauseOrDispose { } }
    val allow = rememberPhoneAccessRequest { allowed = it; if (it) g.places.refreshVolumes() }
    val inSystem = { runCatching { ctx.startActivity(Intent(Settings.ACTION_APP_NOTIFICATION_SETTINGS).putExtra(Settings.EXTRA_APP_PACKAGE, ctx.packageName)) } }
    val notify = rememberNotify { notified = Notices.allowed(ctx); if (!notified) inSystem() }
    val page = { url: String -> runCatching { openPage(ctx, url) }.onFailure { shell.say(said(it)) }; Unit }
    LazyColumn(Modifier.fillMaxSize(), contentPadding = PaddingValues(start = lineEdge, end = lineEdge, top = if (LocalRoom.current.rail) 8.dp else 0.dp, bottom = 28.dp)) {
        item { Top("Settings", Modifier.padding(horizontal = 10.dp)) }
        section("You") {
            if (s.phase == AccountPhase.READY) Line("Signing in", note = s.email.ifEmpty { null }, lead = { LeadIcon(Ic.lock) }, go = true) { shell.open(AccountPane()) }
            else if (g.connectUrl.isNotEmpty()) Line("Sign in", lead = { LeadIcon(Ic.lock) }, go = true) { shell.open(SignInPane()) }
            Hairline(Modifier.padding(start = 48.dp, end = 10.dp))
            if (s.manager && s.phase == AccountPhase.READY) { Line("Recovery code", note = recoveryWords(s), lead = { LeadIcon(Ic.shield) }, go = true) { shell.open(RecoveryPane(s.recovery)) }; Hairline(Modifier.padding(start = 48.dp, end = 10.dp)) }
            val menu = rememberMenu()
            val now = Appearance.of(ctx)
            Box { Line("Appearance", note = now.label, lead = { LeadIcon(Ic.look) }, go = true) { menu.open = true }; Menu(menu) { Appearance.entries.forEach { a -> Item(a.label, null, on = a == now) { Appearance.set(ctx, a) } } } }
        }
        section("This phone") {
            if (s.phase == AccountPhase.READY) { Line("Name", note = s.name, lead = { LeadIcon(Ic.phone) }, go = true) { naming = true }; Hairline(Modifier.padding(start = 48.dp, end = 10.dp)) }
            Line("Files on this phone", note = if (allowed) "Shown in Files" else "Not shown", lead = { LeadIcon(Ic.files) }, end = if (allowed) null else ({ Button("Allow", allow) }))
            Hairline(Modifier.padding(start = 48.dp, end = 10.dp))
            Line("Notifications", note = if (notified) "On" else "Off", lead = { LeadIcon(Ic.bell) }, end = {
                Toggle(notified, "Notifications") { v ->
                    notices.on = v
                    if (!v) notified = false
                    else if (Build.VERSION.SDK_INT >= 33 && ctx.checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED) notify()
                    else { notified = Notices.allowed(ctx); if (!notified) inSystem() }
                }
            })
            Hairline(Modifier.padding(start = 48.dp, end = 10.dp))
            Line("Backup", note = g.db.pairQueries.all().executeAsList().size.let { if (it == 0) "Nothing yet" else plural(it, "folder") }, lead = { LeadIcon(Ic.upload) }, go = true) { shell.go(Dest.BACKUP) }
        }
        val others = places.filter { it is Place.Smb || it is Place.Peer || it is Place.Folder }
        section("Connections") {
            for (p in others) { Line(p.name, note = connectionWords(p), lead = { LeadIcon(placeIcon(p)) }, go = true, lines = 1) { shell.open(ConnectionPane(p)) }; Hairline(Modifier.padding(start = 48.dp, end = 10.dp)) }
            paired?.let { Line("Burrow", note = "Paired as ${it.info.user}", lead = { LeadIcon(Ic.nas) }, go = true) { shell.open(PairedPane()) }; Hairline(Modifier.padding(start = 48.dp, end = 10.dp)) }
            Line("Add connection", lead = { LeadIcon(Ic.plus) }) { shell.open(ConnectPane()) }
        }
        section("More") {
            val nas = s.devices.firstOrNull { it.runsAccount }
            if (nas != null) { Line("Settings of ${nas.name}", note = "In the browser", lead = { LeadIcon(Ic.gear) }, go = true) { page(s.server + "/#/settings") }; Hairline(Modifier.padding(start = 48.dp, end = 10.dp)) }
            Line("Recently deleted", lead = { LeadIcon(Ic.trash) }, go = true) { shell.go(Dest.TRASH) }
            Hairline(Modifier.padding(start = 48.dp, end = 10.dp))
            helpAddress(g)?.let { h -> Line("Help", note = "In the browser", lead = { LeadIcon(Ic.help) }, go = true) { page(h) }; Hairline(Modifier.padding(start = 48.dp, end = 10.dp)) }
            Line("Version", value = BuildConfig.VERSION_NAME, lead = { LeadIcon(Ic.file) })
        }
    }
    if (naming) RenamePhone { naming = false }
}

private fun androidx.compose.foundation.lazy.LazyListScope.section(name: String, content: @Composable () -> Unit) {
    item { Head(name, Modifier.padding(start = 10.dp, top = 20.dp, bottom = 4.dp)) }
    item { Column { content() } }
}

/** Who is signed in where, the plan, and leaving. */
class AccountPane : Pane("Signing in") {
    override val under = "Settings"

    @Composable
    override fun Body() {
        val ctx = LocalContext.current
        val g = ctx.graph
        val shell = LocalShell.current
        val s by g.account.state.collectAsState()
        var leaving by remember { mutableStateOf(false) }
        Form {
            Column(Modifier.outsetLines()) {
                Lines(buildList {
                    if (s.email.isNotEmpty()) add((if (s.email.contains('@')) "Account" else "Username") to s.email)
                    mapOf("google" to "Google", "apple" to "Apple", "password" to "Password")[s.provider]?.let { add("Signed in with" to it) }
                    add("Server" to serverName(s.server))
                    plan(s)?.let { add("Plan" to it) }
                    if (s.relay.limit > 0) add("Through Netspline Connect this month" to "${size(s.relay.used)} of ${size(s.relay.limit)}")
                }) { (a, b) -> Fact(a, b) }
            }
            if (s.server.startsWith("https://") && s.plan.state.let { it.isNotEmpty() && it != "self_hosted" }) Button("Plan and payment", { runCatching { openPage(ctx, s.server + "/account") }.onFailure { shell.say(said(it)) } }, Modifier.padding(top = 16.dp), icon = Ic.open)
            Button("Sign out", { leaving = true }, Modifier.padding(top = 24.dp), kind = Btn.DANGER)
        }
        if (leaving) SignOut(s, { shell.open(RecoveryPane(s.recovery), on = true) }) { leaving = false }
    }
}

private fun plan(s: AccountState): String? {
    fun until(t: Long, w: String) = if (t > 0) ", $w ${DateFormat.getDateInstance(DateFormat.MEDIUM, java.util.Locale.US).format(Date(t * 1000))}" else ""
    return when (s.plan.state) { "trial" -> "Free trial" + until(s.plan.until, "until"); "active" -> "Paid" + until(s.plan.until, "renews"); "past_due" -> "Payment didn’t go through"; "ended" -> "Ended"; else -> null }
}

/** Says what signing out means for this account before it happens. */
@Composable
fun SignOut(s: AccountState, onCode: (() -> Unit)? = null, onClose: () -> Unit) {
    val g = LocalContext.current.graph
    var busy by remember { mutableStateOf(false) }
    // with nobody left to let this phone in again, the code is the only way back
    val noCode = s.lastManager && (s.recovery == Recovery.NONE || s.recovery == Recovery.UNSAVED)
    Ask("Sign out of Netspline?", { if (!busy) onClose() }) {
        Text("This phone can’t reach your devices any more, and backups to them stop. No file is deleted.")
        Text(when {
            noCode && s.phase == AccountPhase.READY -> "You’d have no way back into this account. None of your other devices can let one in, and you have no recovery code."
            noCode -> "You’d have no way back into this account. First answer the question about your devices, then make a new recovery code."
            s.lastManager -> "None of your other devices can let one in, so your recovery code is the only way back. Make sure you have it."
            s.devices.size == 1 -> "It is the only device on the account. The next time you sign in, a new device list starts."
            s.onNas -> "To come back, sign in and approve it on another device, or at ${serverName(s.server)} in a browser."
            else -> "To come back, sign in and approve it on another device."
        }, style = if (s.lastManager) Type.mBold else Type.m)
        if (noCode && onCode != null) Button("Make recovery code", { onClose(); onCode() }, kind = Btn.PRIMARY, big = true, enabled = !busy)
        Answers {
            Button("Cancel", onClose, kind = Btn.QUIET, enabled = !busy)
            Button(if (noCode) "Sign out anyway" else "Sign out", {
                busy = true
                // outlives this screen, which goes away halfway through
                g.scope.launchQuiet {
                    try {
                        // if not, another device went just now, and this says what that means
                        if (signOut(g, last = s.lastManager)) onClose()
                    } finally { busy = false }
                }
            }, kind = Btn.DANGER, busy = busy)
        }
    }
}

/** Signing in on a phone that is already in use with a Burrow of its own. */
class SignInPane(private val link: String? = null) : Pane("") {
    @Composable
    override fun Body() {
        val g = LocalContext.current.graph
        val shell = LocalShell.current
        val s by g.account.state.collectAsState()
        LaunchedEffect(s.phase) { if (s.phase == AccountPhase.READY) shell.close(this@SignInPane) }
        WelcomeScreen(link, onLinkUsed = {}, inside = true)
    }
}

// ---- connections ----

private fun connectionWords(p: Place) = when (p) {
    is Place.Smb -> "SMB share, ${p.settings.host}/${p.settings.share}" + if (p.settings.folder.isNotEmpty()) "/${p.settings.folder}" else ""
    is Place.Peer -> p.store.current?.info?.let { "Burrow, ${it.public.ifBlank { it.lan }.substringAfter("://")}, as ${it.user}" } ?: "Burrow"
    is Place.Folder -> "Folder of another app"
    else -> ""
}

class ConnectionPane(private val p: Place) : Pane(p.name) {
    override val under = "Settings"

    @Composable
    override fun Body() {
        val g = LocalContext.current.graph
        val shell = LocalShell.current
        val run = rememberRun()
        val admin = g.device.state.collectAsState().value?.info?.admin == true
        var removing by remember { mutableStateOf(false) }
        Form {
            Text(connectionWords(p), color = look.ink2)
            Column(Modifier.padding(top = 16.dp).outsetLines()) {
                Line("Show its files", lead = { LeadIcon(Ic.files) }, go = true, min = 52.dp) { shell.folder(p.id) }
                if (admin && (p is Place.Smb || p is Place.Peer)) Line("Add it to Burrow too", lead = { LeadIcon(Ic.link) }, min = 52.dp) { run.go { shell.say(g.places.linkToHome(p.id, true)) } }
                Line("Remove", lead = { LeadIcon(Ic.trash, look.bad) }, danger = true, min = 52.dp) { removing = true }
            }
            Trouble(run.error, Modifier.padding(top = 10.dp))
        }
        if (removing) Confirm("Remove ${p.name}?", if (p is Place.Peer) "This phone is removed from that Burrow too. Files there stay where they are." else "Its files stay where they are.", "Remove", { removing = false }) { run.go { g.places.remove(p.id); shell.close(this) } }
    }
}

/** The Burrow this phone is paired with, beside or without an account. */
class PairedPane : Pane("Burrow") {
    override val under = "Settings"

    @Composable
    override fun Body() {
        val g = LocalContext.current.graph
        val shell = LocalShell.current
        val p = g.device.state.collectAsState().value
        val link by g.connection.status.collectAsState()
        val run = rememberRun()
        var naming by remember { mutableStateOf(false) }
        var removing by remember { mutableStateOf(false) }
        if (p == null) { Empty("This phone isn’t paired any more"); return }
        Form {
            Column(Modifier.outsetLines()) {
                Lines(listOf(
                    "Connection" to when (val l = link) { is Link.Online -> if (l.tethered) "From anywhere" else if (l.atHome) "Same network" else "From outside"; is Link.Offline -> "Out of reach"; is Link.Disabled -> "Turned off"; else -> "Not yet" },
                    "Signed in as" to p.info.user, "At home" to (p.home?.substringAfter("://") ?: "Not set"), "Away" to (p.away?.substringAfter("://") ?: "Not set"), "Name of this phone" to p.info.deviceName,
                )) { (a, b) -> Fact(a, b) }
            }
            Column(Modifier.padding(top = 18.dp)) { Label("Address to use"); Segments(listOf(RoutePreference.AUTO to "Automatic", RoutePreference.HOME to "Home", RoutePreference.AWAY to "Away"), p.preference, { g.device.setPreference(it) }) }
            Column(Modifier.padding(top = 16.dp).outsetLines()) {
                Line("Rename this phone", lead = { LeadIcon(Ic.edit) }, min = 52.dp) { naming = true }
                Line("Remove this phone from Burrow", lead = { LeadIcon(Ic.trash, look.bad) }, danger = true, min = 52.dp) { removing = true }
            }
            Trouble(run.error, Modifier.padding(top = 10.dp))
        }
        if (naming) NameAsk("Name of this phone", "Rename", p.info.deviceName, { naming = false }) { n -> try { g.connection.use { api -> g.device.updateInfo(api.updateMe(name = n)) }; null } catch (e: Exception) { if (e is kotlinx.coroutines.CancellationException) throw e; said(e, "Burrow") } }
        if (removing) Confirm("Remove this phone?", "It can’t reach Burrow any more, and its backups there stop. No file is deleted.", "Remove", { removing = false }) {
            g.scope.launchQuiet {
                g.db.pairQueries.all().executeAsList().filter { it.place == Place.HOME }.forEach { g.scheduler.cancel(it.id); g.db.pairQueries.remove(it.id) }
                g.scheduler.reschedule()
                g.connection.unpair()
            }
            shell.close(this)
        }
    }
}

/** Another Burrow, a share in the network, or a folder of another app. */
class ConnectPane(link: String = "") : Pane("Add connection") {
    private var kind by mutableStateOf(if (link.isEmpty()) "smb" else "burrow")
    private var link by mutableStateOf(link)
    private var name by mutableStateOf("")
    private var host by mutableStateOf("")
    private var share by mutableStateOf("")
    private var user by mutableStateOf("")
    private var pass by mutableStateOf("")
    private var port by mutableStateOf("")
    private var domain by mutableStateOf("")
    private var folder by mutableStateOf("")

    @Composable
    override fun Body() {
        val ctx = LocalContext.current
        val g = ctx.graph
        val shell = LocalShell.current
        val run = rememberRun()
        var scanning by remember { mutableStateOf(false) }
        val added = { p: Place -> shell.folder(p.id); shell.close(this); shell.say("Connected to ${p.name}") }
        val camera = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) { ok -> if (ok) scanning = true else run.error = "Scanning needs the camera. Paste the link instead." }
        val tree = rememberLauncherForActivityResult(ActivityResultContracts.OpenDocumentTree()) { uri ->
            if (uri != null) run.go {
                ctx.contentResolver.takePersistableUriPermission(uri, Intent.FLAG_GRANT_READ_URI_PERMISSION or Intent.FLAG_GRANT_WRITE_URI_PERMISSION)
                added(g.places.addFolder(uri))
            }
        }
        val parsed = remember(link) { link.trim().ifEmpty { null }?.let { runCatching { PairingLink.parse(it) }.getOrNull() } }
        Form(foot = {
            if (kind == "folder") Button("Choose a folder", { tree.launch(null) }, kind = Btn.PRIMARY, big = true, busy = run.busy)
            else Button("Connect", {
                run.go {
                    added(if (kind == "burrow") g.places.pairPeer(parsed!!, name.trim(), g.device.current?.info?.deviceName?.ifBlank { null } ?: g.account.state.value.name.ifBlank { Build.MODEL })
                    else g.places.addSmb(name.trim(), SmbSettings(host = host, port = port.toIntOrNull() ?: 445, share = share.trim('/', '\\'), user = user, password = pass, domain = domain, folder = folder.trim('/', '\\'))))
                }
            }, kind = Btn.PRIMARY, big = true, busy = run.busy, enabled = if (kind == "burrow") parsed != null else host.isNotBlank() && share.isNotBlank())
        }) {
            Segments(listOf("smb" to "SMB share", "burrow" to "Burrow", "folder" to "Another app"), kind, { kind = it; run.error = null })
            val gap = Modifier.padding(top = 18.dp)
            when (kind) {
                "smb" -> {
                    Field(host, { host = it.trim() }, gap, label = "Address", example = "192.168.1.20", keyboard = KeyboardOptions(keyboardType = KeyboardType.Uri))
                    Field(share, { share = it.trim() }, gap, label = "Share", example = "Media")
                    Field(user, { user = it }, gap, label = "Username")
                    Field(pass, { pass = it }, gap, label = "Password", secret = true)
                    Row(horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                        Field(port, { port = it.filter(Char::isDigit) }, gap.weight(1f), label = "Port", example = "445", keyboard = KeyboardOptions(keyboardType = KeyboardType.Number))
                        Field(domain, { domain = it }, gap.weight(1f), label = "Domain", example = "WORKGROUP")
                    }
                    Field(folder, { folder = it.trim() }, gap, label = "Start in folder", example = "Films")
                    Field(name, { name = it }, gap, label = "Name", example = "Office NAS")
                }
                "burrow" -> {
                    if (scanning) {
                        QrScanner(onCode = { link = it; scanning = false }, modifier = gap.fillMaxWidth().aspectRatio(1f).clip(Round.notice))
                        Button("Cancel", { scanning = false }, Modifier.padding(top = 10.dp))
                    } else {
                        Field(link, { link = it }, gap, label = "Pairing link", example = "burrow://pair?…", error = if (link.isNotBlank() && parsed == null) "That isn’t a pairing link." else null)
                        Row(Modifier.padding(top = 10.dp), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                            Button("Scan", { if (ctx.checkSelfPermission(Manifest.permission.CAMERA) == PackageManager.PERMISSION_GRANTED) scanning = true else camera.launch(Manifest.permission.CAMERA) }, icon = Ic.scan)
                            Button("Paste", { ctx.getSystemService(ClipboardManager::class.java).primaryClip?.getItemAt(0)?.text?.toString()?.let { link = it } }, icon = Ic.copy)
                        }
                        parsed?.let { l -> Note("At ${listOfNotNull(l.lan, l.public).joinToString(" or ") { it.substringAfter("://") }}", Modifier.padding(top = 10.dp)) }
                    }
                    Field(name, { name = it }, gap, label = "Name", example = "Alex’s NAS")
                }
            }
            Trouble(run.error, Modifier.padding(top = 14.dp))
        }
    }
}

/** A link another app opened this one with, on a phone that is in use already. */
@Composable
fun OpenedWith(link: String?, onUsed: () -> Unit) {
    val g = LocalContext.current.graph
    val shell: Shell = androidx.lifecycle.viewmodel.compose.viewModel()
    val s by g.account.state.collectAsState()
    if (link == null) return
    when {
        JoinCode.isLink(link) && s.onAccount -> Ask("This phone is already on an account", onUsed) { Text("Sign out first, then open the code again."); Answers { Button("Close", onUsed, kind = Btn.PRIMARY) } }
        JoinCode.isLink(link) -> Confirm("Join with this code?", "This phone joins the account the code belongs to.", "Join", onUsed, danger = false) { g.scope.launchSafe(shell) { g.account.join(link); shell.say("This phone joined the account") } }
        else -> LaunchedEffect(link) { shell.go(Dest.SETTINGS); shell.open(ConnectPane(link)); onUsed() }
    }
}
