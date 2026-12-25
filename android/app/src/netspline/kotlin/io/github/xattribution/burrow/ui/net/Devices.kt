@file:OptIn(ExperimentalMaterial3Api::class, ExperimentalLayoutApi::class)

package io.github.xattribution.burrow.ui.net

import android.view.WindowManager
import androidx.activity.compose.LocalActivity
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Text
import androidx.compose.material3.pulltorefresh.PullToRefreshBox
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.LocalLifecycleOwner
import androidx.lifecycle.repeatOnLifecycle
import io.github.xattribution.burrow.core.AccountDevice
import io.github.xattribution.burrow.core.AccountPhase
import io.github.xattribution.burrow.core.AccountState
import io.github.xattribution.burrow.core.PendingJoin
import io.github.xattribution.burrow.core.Recovery
import io.github.xattribution.burrow.core.WrongDigitsException
import io.github.xattribution.burrow.core.serverName
import io.github.xattribution.burrow.core.transient
import io.github.xattribution.burrow.data.Link
import io.github.xattribution.burrow.data.Place
import io.github.xattribution.burrow.graph
import io.github.xattribution.burrow.ui.common.Load
import io.github.xattribution.burrow.ui.links.copy
import io.github.xattribution.burrow.ui.links.qrBitmap
import io.github.xattribution.burrow.ui.links.shareText
import io.github.xattribution.burrow.work.Notices
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.launch

/** How [d] is connected right now. */
@Composable
fun linkOf(d: AccountDevice): String {
    val ctx = LocalContext.current
    val places by ctx.graph.places.list.collectAsState()
    val conn = (places.firstOrNull { it.id == Place.DEVICE + d.id } as? Place.Device)?.conn
    val l by remember(conn) { conn?.status ?: MutableStateFlow<Link>(Link.Unknown) }.collectAsState()
    // while it is on screen, about each minute
    val owner = LocalLifecycleOwner.current
    if (conn != null && d.online) LaunchedEffect(conn, owner) {
        owner.repeatOnLifecycle(Lifecycle.State.STARTED) {
            while (true) {
                runCatching { conn.peek() }.onFailure { if (it is CancellationException) throw it }
                delay(60_000)
            }
        }
    }
    return linkWords(d, l, ctx)
}

@Composable
fun DevicesPage() {
    val g = LocalContext.current.graph
    val shell = LocalShell.current
    val s by g.account.state.collectAsState()
    val wishes by g.net.wishes.collectAsState()
    var pulled by remember { mutableStateOf(false) }
    var tick by remember { mutableStateOf(0) }
    // a light question to each device that is on, so the way there is known and not guessed
    val on = s.devices.filter { it.online && it.hasFiles }.map { it.id }
    LaunchedEffect(on) { on.forEach { id -> launch { runCatching { g.places.conn(Place.DEVICE + id)?.use { it.me() } }.onFailure { if (it is CancellationException) throw it } } } }
    LaunchedEffect(tick) { if (tick > 0) { runCatching { g.account.reload() }; runCatching { g.net.read() }; pulled = false } }
    PullToRefreshBox(pulled, { pulled = true; tick++ }, Modifier.fillMaxSize()) {
        LazyColumn(Modifier.fillMaxSize(), contentPadding = PaddingValues(start = lineEdge, end = lineEdge, top = if (LocalRoom.current.rail) 8.dp else 0.dp, bottom = 24.dp)) {
            item {
                Top("Devices", Modifier.padding(horizontal = 10.dp)) {
                    if (s.manager) Button("Add device", { shell.open(AddPane()) }, kind = if (s.joins.isEmpty() && wishes.isEmpty() && shell.panes().isEmpty()) Btn.PRIMARY else Btn.PLAIN, icon = Ic.plus)
                }
            }
            s.alert?.let { a -> item { Trouble(a.replace('\'', '’'), Modifier.padding(horizontal = 10.dp, vertical = 8.dp)) } }
            s.notice?.let { n -> item { Row(Modifier.padding(horizontal = 10.dp, vertical = 6.dp), verticalAlignment = Alignment.CenterVertically) { Text(n.replace('\'', '’'), Modifier.weight(1f)); IconBtn(Ic.x, "Close this message", { g.account.dismissNotice() }) } } }
            if (s.phase != AccountPhase.READY) {
                item { Empty("This phone isn’t on an account", null, "Sign in", Ic.devices) { shell.open(SignInPane()) } }
                return@LazyColumn
            }
            if (s.joins.isNotEmpty() || wishes.isNotEmpty()) item {
                Column(Modifier.padding(bottom = 4.dp)) {
                    if (s.joins.isNotEmpty()) Head("Waiting to join", Modifier.padding(start = 10.dp, bottom = 4.dp))
                    for (j in s.joins) Line("A ${kindWord(j.kind)}", note = "Asked ${whenAt(LocalContext.current, j.created)}", lead = { Tile(Ic.device(j.kind)) }, min = 72.dp, end = { Button("Review", { shell.open(JoinPane(j)) }, kind = if (shell.panes().isEmpty()) Btn.PRIMARY else Btn.PLAIN) }) { shell.open(JoinPane(j)) }
                    if (wishes.isNotEmpty()) Head("Asking for more time", Modifier.padding(start = 10.dp, top = if (s.joins.isEmpty()) 0.dp else 16.dp, bottom = 4.dp))
                    for (w in wishes) Line(w.ask.from.name.ifBlank { "An AI" }, note = w.ask.title, lead = { Tile(Ic.clock) }, min = 72.dp, end = { Button("Review", { shell.open(WishPane(w)) }, kind = if (shell.panes().isEmpty() && s.joins.isEmpty()) Btn.PRIMARY else Btn.PLAIN) }) { shell.open(WishPane(w)) }
                    Head("On your account", Modifier.padding(start = 10.dp, top = 20.dp))
                }
            }
            val chosen = (shell.panes().firstOrNull() as? DevicePane)?.id
            item {
                Lines(s.devices, 58.dp) { d ->
                    val off = d.asleep || !d.online && !d.isThis
                    Line(d.name, note = linkOf(d), lead = { Tile(Ic.device(d.kind), dim = off) }, value = if (d.presence.free > 0 && !off) "${size(d.presence.free)} free" else null, go = true, dim = off, min = 76.dp, lines = 1, chosen = chosen == d.id) { shell.open(DevicePane(d.id, d.name)) }
                }
            }
            if (!s.online) item { Note("No connection to Netspline. Devices on this network still work.", Modifier.padding(horizontal = 10.dp, vertical = 20.dp)) }
        }
    }
}

class DevicePane(val id: String, name: String) : Pane(name) {
    override val under = "Devices"

    @Composable
    override fun Body() {
        val g = LocalContext.current.graph
        val ctx = LocalContext.current
        val shell = LocalShell.current
        val s by g.account.state.collectAsState()
        val roots by g.net.roots.collectAsState()
        val run = rememberRun()
        var naming by remember { mutableStateOf(false) }
        var removing by remember { mutableStateOf(false) }
        val d = s.devices.firstOrNull { it.id == id }
        if (d == null) { Empty("That device isn’t on your account any more"); return }
        val place = Place.DEVICE + d.id
        val on = d.online && d.hasFiles
        LaunchedEffect(on) { if (on) g.net.root(place) }
        Form {
            Column(Modifier.outsetLines()) {
                val facts = buildList {
                    add("Kind" to kindWord(d.kind))
                    if (!d.isThis) add("Connection" to linkOf(d).let { if (it.startsWith("Offline")) "Offline" else it })
                    if (!d.isThis && !d.online) add("Last seen" to if (d.lastSeen > 0) whenAt(ctx, d.lastSeen).cap() else "Not yet")
                    if (d.presence.total > 0) add("Space" to "${size(d.presence.free)} free of ${size(d.presence.total)}")
                    add("Can add devices" to if (d.manager) "Yes" else "No")
                }
                Lines(facts) { (a, b) -> Fact(a, b) }
            }
            if (on) {
                Head("Folders", Modifier.padding(top = 26.dp, bottom = 4.dp))
                Column(Modifier.outsetLines()) {
                    when (val r = roots[place]) {
                        is Load.Ready -> r.value.entries.forEach { e -> Line(e.name, lead = { FolderIcon(32.dp) }, go = true, min = 48.dp, lines = 1) { shell.folder(place, e.path) } }
                        is Load.Failed -> Note(r.message, Modifier.padding(10.dp))
                        else -> Ghosts(d.presence.folders, 32.dp, 48.dp)
                    }
                }
            }
            Column(Modifier.outsetLines().padding(top = 20.dp)) {
                if (on) Line("Recently deleted", lead = { LeadIcon(Ic.trash) }, go = true, min = 52.dp) { shell.go(Dest.TRASH) }
                if (d.isThis) Line("Rename", lead = { LeadIcon(Ic.edit) }, min = 52.dp) { naming = true }
                if (d.isThis) Line("Settings", lead = { LeadIcon(Ic.gear) }, go = true, min = 52.dp) { shell.go(Dest.SETTINGS) }
                if (s.manager && !d.isThis && !d.runsAccount) Line("Remove from account", lead = { LeadIcon(Ic.trash, look.bad) }, danger = true, min = 52.dp) { removing = true }
            }
            if (run.busy) Note("Removing ${d.name}", Modifier.padding(top = 8.dp))
            Trouble(run.error, Modifier.padding(top = 8.dp))
        }
        if (naming) RenamePhone { naming = false }
        if (removing) Confirm("Remove ${d.name}?", removeWords(d), "Remove device", { removing = false }) { run.go { g.account.removeDevice(d.id); shell.close(this@DevicePane); shell.say("${d.name} was removed") } }
    }
}

fun removeWords(d: AccountDevice) = "It can’t open your other devices any more, and they can’t open it. Its files stay on it. Join codes you handed out stop working." + if (d.endsCode) " Your recovery code stops working too. Make a new one after this." else ""

@Composable
fun RenamePhone(onClose: () -> Unit) {
    val g = LocalContext.current.graph
    NameAsk("Name of this phone", "Rename", g.account.state.collectAsState().value.name, onClose) { n -> try { g.account.rename(n); null } catch (e: Exception) { if (e is CancellationException) throw e; said(e) } }
}

// ---- letting a device in ----

/** The six digits, large and in two groups. */
@Composable
fun DigitsOut(d: String) = Text(
    d.take(3) + " " + d.drop(3), Modifier.fillMaxWidth().padding(vertical = 20.dp).semantics { contentDescription = d.toList().joinToString(" "); liveRegion = LiveRegionMode.Polite },
    style = Type.xxl.copy(fontSize = 52.sp, lineHeight = 60.sp, fontFeatureSettings = "tnum", textAlign = TextAlign.Center), maxLines = 1, softWrap = false,
)

/**
 * A new device asks to join. Letting it in takes the six digits it shows, typed here, so
 * nobody in between can put a device of their own in its place.
 */
class JoinPane(private val j: PendingJoin) : Pane("Let this ${kindWord(j.kind)} join?") {
    private var opened by mutableStateOf(false)
    private var digits by mutableStateOf("")
    private var over by mutableStateOf<String?>(null)
    private var done by mutableStateOf<String?>(null)
    override val held get() = done != null

    @Composable
    override fun Body() {
        val ctx = LocalContext.current
        val g = ctx.graph
        val shell = LocalShell.current
        val s by g.account.state.collectAsState()
        val run = rememberRun()
        val no = rememberRun()
        LaunchedEffect(Unit) { if (!opened && done == null) run.go {
            // a request can be opened once; whoever comes back to it later goes on with the same digits
            if (g.net.opened.add(j.id)) try { g.account.openJoin(j.id) } catch (e: Exception) { g.net.opened -= j.id; throw e }
            opened = true
        } }
        LaunchedEffect(s.joins) { if (s.online && done == null && !run.busy && digits.isEmpty() && s.joins.none { it.id == j.id }) { shell.close(this@JoinPane); shell.say("That device stopped asking") } }
        val code = done
        if (code != null) {
            // it stays until it is closed on purpose: the new device asks whether it was said here, with these digits
            Form(foot = { Button("Done", { g.account.closeApproved(); done = null; shell.close(this) }, kind = Btn.PRIMARY, big = true) }) {
                Head("Approved")
                DigitsOut(code)
                Text("Now tap Yes on the new device if it shows the same digits. If it shows others, tap No there.")
            }
            return
        }
        val approve = {
            if (digits.length == 6) run.go {
                try { g.account.approve(j.id, digits); done = digits } catch (e: Exception) {
                    // the same digits can be sent again after a break; wrong ones are typed anew
                    if (e is WrongDigitsException) digits = "" else if (e !is CancellationException && !transient(e)) over = said(e)
                    throw e
                }
            }
        }
        Form {
            Text("It will be able to open, change and delete files in every shared folder on all your devices" + if (j.kind == "nas") "." else ", and add or remove devices.")
            Text("Only go on if this device is yours and in front of you.", Modifier.padding(top = 10.dp), style = Type.mBold)
            if (over == null) {
                Field(
                    digits, { v -> digits = v.filter(Char::isDigit).take(6); run.error = null }, Modifier.padding(top = 20.dp).then(remembersFocus()), label = "Type the six digits it shows", example = "000000", center = true,
                    style = Type.mono.copy(fontSize = 34.sp, lineHeight = 60.sp, letterSpacing = 6.sp, fontWeight = FontWeight.Medium), keyboard = KeyboardOptions(keyboardType = KeyboardType.NumberPassword), actions = KeyboardActions(onDone = { approve() }), error = run.error,
                    below = "Asked ${whenAt(ctx, j.created)}" + if (j.ip.isEmpty()) "" else " from ${j.ip}",
                )
            } else Trouble(over, Modifier.padding(top = 20.dp))
            Trouble(no.error, Modifier.padding(top = 10.dp))
            Row(Modifier.fillMaxWidth().padding(top = 22.dp), horizontalArrangement = Arrangement.spacedBy(8.dp, Alignment.End)) {
                if (over != null) Button("Close", { shell.close(this@JoinPane) }, kind = Btn.PRIMARY)
                else {
                    Button("Don’t allow", { no.go { g.account.deny(j.id); shell.close(this@JoinPane); shell.say("The device wasn’t added") } }, kind = Btn.DANGER, busy = no.busy)
                    Button("Approve", { approve() }, kind = Btn.PRIMARY, enabled = digits.length == 6 && opened, busy = run.busy && opened)
                }
            }
        }
    }
}

/** An AI asks to keep a share longer. Only the owner can say so. */
class WishPane(private val w: Wish) : Pane("More time?") {
    @Composable
    override fun Body() {
        val ctx = LocalContext.current
        val g = ctx.graph
        val shell = LocalShell.current
        val run = rememberRun()
        val a = w.ask
        val name = a.from.name.ifBlank { "An AI" }
        val hours = a.hours.toLong().coerceAtLeast(1)
        fun answer(yes: Boolean) = run.go(g.places.nameOf(w.place)) {
            g.net.answer(w, yes)
            Notices.of(g).said(a.share)
            shell.close(this)
            shell.say(if (yes) "${a.title.ifBlank { "It" }} stays ${plural(hours, "hour")} longer" else "It ends on time")
        }
        Form {
            Column(Modifier.outsetLines()) {
                Lines(listOf("Asked by" to name, "What" to listOf(a.title, if (a.bytes > 0) size(a.bytes) else "").filter { it.isNotBlank() }.joinToString(", "), "Ends" to whenAt(ctx, a.ends).cap())) { (l, v) -> Fact(l, v) }
            }
            if (a.why.isNotBlank()) Text(a.why, Modifier.fillMaxWidth().padding(top = 14.dp).clip(Round.fill).background(look.fill).padding(15.dp))
            Trouble(run.error, Modifier.padding(top = 14.dp))
            Row(Modifier.fillMaxWidth().padding(top = 22.dp), horizontalArrangement = Arrangement.spacedBy(8.dp, Alignment.End)) {
                Button("No", { answer(false) }, enabled = !run.busy)
                Button("Allow ${plural(hours, "more hour", "more hours")}", { answer(true) }, kind = Btn.PRIMARY, busy = run.busy)
            }
        }
    }
}

// ---- adding a device ----

/** Two ways: sign in there, or hand it a code that lets one device in by itself. */
class AddPane : Pane("Add device") {
    private var made by mutableStateOf<Pair<String, Long>?>(null)

    @Composable
    override fun Body() {
        val ctx = LocalContext.current
        val g = ctx.graph
        val run = rememberRun()
        val s by g.account.state.collectAsState()
        Form {
            Text(buildList {
                add("Install Netspline on the other device.")
                if (s.server != g.account.defaultServer) add("There, choose Use my own server and type ${serverName(s.server)}.")
                add("Sign in" + (if (s.email.isEmpty()) "" else " as ${s.email}") + ", then approve it here.")
            }.joinToString(" "))
            Head("Or with a code", Modifier.padding(top = 26.dp, bottom = 10.dp))
            val m = made
            if (m == null) {
                Button("Show QR code", { run.go { made = g.account.invite(1) } }, big = true, busy = run.busy)
                Note("It works once, for an hour. Whoever uses it can open all your folders.", Modifier.padding(top = 10.dp))
            } else {
                val qr = remember(m.first) { qrBitmap(g.account.joinLink(m.first), 720).asImageBitmap() }
                Image(qr, "QR code that adds a device", Modifier.clip(Round.fill).background(Color.White).border(1.dp, look.rule, Round.fill).padding(12.dp).size(212.dp))
                // breaks between groups, never inside one; Copy hands out the code itself
                SelectionContainer { Text(m.first.replace("-", "-\u200b").replace("@", "\u200b@"), Modifier.padding(top = 14.dp), style = Type.mono) }
                Row(Modifier.padding(top = 14.dp), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    Button("Copy code", { copy(ctx, m.first) }, kind = Btn.PRIMARY, icon = Ic.copy)
                    Button("Send", { shareText(ctx, m.first) }, icon = Ic.send)
                }
                Note("It works once, until ${whenAt(ctx, m.second)}. Whoever uses it can open all your folders.", Modifier.padding(top = 12.dp))
            }
            Trouble(run.error, Modifier.padding(top = 12.dp))
        }
    }
}

// ---- the recovery code ----

fun recoveryWords(s: AccountState) = when (s.recovery) {
    Recovery.NONE, Recovery.UNSAVED -> "Not saved yet"
    Recovery.SAVED -> "Saved"
    Recovery.REPLACE -> "Needs a new one"
    Recovery.ELSEWHERE -> "Made on ${s.recoveryBy}"
}

class RecoveryPane(private val state: Recovery, private val onDone: () -> Unit = {}) : Pane("Recovery code") {
    private var code by mutableStateOf<String?>(null)
    // a new code that is up isn't lost to a stray tap: it can't be shown again
    override val held get() = code != null
    override fun closed() = onDone()

    @Composable
    override fun Body() {
        val ctx = LocalContext.current
        val g = ctx.graph
        val shell = LocalShell.current
        val run = rememberRun()
        val c = code
        val again = state != Recovery.NONE && state != Recovery.UNSAVED
        if (c == null) Form(foot = { Button(if (again) "Replace the code" else "Make recovery code", { run.go { code = g.account.newRecoveryCode() } }, kind = Btn.PRIMARY, big = true, busy = run.busy) }) {
            Text("The way back in when you have none of your devices. Nobody else has it, so keep it somewhere that isn’t this phone.")
            if (again) Text("The code you have stops working.", Modifier.padding(top = 10.dp), style = Type.mBold)
            Trouble(run.error, Modifier.padding(top = 14.dp))
        } else {
            Secret()
            Form(foot = { Button("I saved it", { run.go { g.account.recoverySaved(); code = null; g.account.closeOffer(); shell.close(this) } }, kind = Btn.PRIMARY, big = true, busy = run.busy) }) {
                // four groups to a line, so it is easy to copy by hand
                SelectionContainer {
                    Text(c.split('-').let { p -> listOf(p.take(1) + p.drop(1).take(3)) + p.drop(4).chunked(4) }.joinToString("\n") { it.joinToString("-") }, Modifier.fillMaxWidth().clip(Round.fill).background(look.fill).padding(vertical = 20.dp), style = Type.mono.copy(fontSize = 19.sp, lineHeight = 32.sp, textAlign = TextAlign.Center, fontFamily = FontFamily.Monospace))
                }
                Button("Copy", { copy(ctx, c, secret = true) }, Modifier.padding(top = 12.dp), icon = Ic.copy)
                Text("It isn’t shown again.", Modifier.padding(top = 14.dp), style = Type.mBold)
            }
        }
    }
}

/** Keeps what is on screen out of screenshots and the list of recent apps. */
@Composable
private fun Secret() {
    val w = LocalActivity.current?.window ?: return
    DisposableEffect(w) { w.addFlags(WindowManager.LayoutParams.FLAG_SECURE); onDispose { w.clearFlags(WindowManager.LayoutParams.FLAG_SECURE) } }
}
