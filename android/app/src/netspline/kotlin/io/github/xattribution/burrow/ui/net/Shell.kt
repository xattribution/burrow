@file:OptIn(ExperimentalLayoutApi::class)

package io.github.xattribution.burrow.ui.net

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.WindowInsetsSides
import androidx.compose.foundation.layout.consumeWindowInsets
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.isImeVisible
import androidx.compose.foundation.layout.only
import androidx.compose.foundation.layout.navigationBars
import androidx.compose.foundation.layout.offset
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.safeDrawing
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.layout.windowInsetsPadding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Icon
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.movableContentOf
import androidx.compose.runtime.mutableStateListOf
import androidx.compose.runtime.mutableStateMapOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveableStateHolder
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshots.SnapshotStateList
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.lifecycle.ViewModel
import androidx.lifecycle.viewmodel.compose.viewModel
import io.github.xattribution.burrow.core.Recovery
import io.github.xattribution.burrow.graph
import io.github.xattribution.burrow.ui.common.openPage
import io.github.xattribution.burrow.work.Notices
import kotlinx.coroutines.delay

/** The places of the app. The last four are under More on a phone. */
enum class Dest(val label: String, val icon: ImageVector) {
    FILES("Files", Ic.files), LINKS("Links", Ic.link), TRANSFERS("Transfers", Ic.swap), DEVICES("Devices", Ic.devices),
    ACTIVITY("Activity", Ic.clock), BACKUP("Backup", Ic.upload), TRASH("Recently deleted", Ic.trash), SETTINGS("Settings", Ic.gear)
}

/** How much room there is: [rail] for the navigation at the side, [two] for a second sheet. */
data class Room(val rail: Boolean, val two: Boolean)
val LocalRoom = staticCompositionLocalOf { Room(rail = false, two = false) }
val LocalShell = staticCompositionLocalOf<Shell> { error("no shell") }

/**
 * Something in hand beside the list, or over it on a phone: a file, a link, a form. It
 * keeps what was typed for as long as it is open, also when the phone is folded.
 */
abstract class Pane(val title: String) {
    /** The page it is a part of: it then has a way back there instead of an X. */
    open val under: String? = null
    /** Only its own button closes it. */
    open val held: Boolean get() = false
    open fun closed() {}
    @Composable
    abstract fun Body()
}

class Said(val text: String, val action: String? = null, val act: () -> Unit = {})

/** Where one is in the app, kept across folding and unfolding. */
class Shell : ViewModel() {
    var dest by mutableStateOf(Dest.FILES)
        private set
    private val stacks = mutableStateMapOf<Dest, SnapshotStateList<Pane>>()

    /** The place whose folders are open in Files; null for all of them. */
    var place by mutableStateOf<String?>(null)
    /** A folder Files should go to, until it has. */
    var wanted by mutableStateOf<String?>(null)
    var said by mutableStateOf<Said?>(null)
    var query by mutableStateOf("")
    /** The bar for what is ticked takes the place of the navigation. */
    var picking by mutableStateOf<(@Composable () -> Unit)?>(null)

    fun panes(d: Dest = dest): SnapshotStateList<Pane> = stacks.getOrPut(d) { mutableStateListOf() }

    fun go(d: Dest) {
        if (d == dest) {
            // again on the same: back to where it starts
            while (panes().isNotEmpty() && !panes().last().held) pop()
            if (d == Dest.FILES) { place = null; query = "" }
        }
        dest = d
    }

    /** Beside the list. [on]: on top of what is there already, else instead of it. */
    fun open(p: Pane, on: Boolean = false) {
        if (!on) while (panes().isNotEmpty() && !panes().last().held) pop()
        panes().add(p)
    }

    fun pop() { if (panes().lastOrNull()?.held != true) panes().removeLastOrNull()?.closed() }
    fun close(p: Pane) { stacks.values.forEach { if (it.remove(p)) p.closed() } }

    fun folder(place: String, path: String = "") {
        panes(Dest.FILES).run { while (isNotEmpty() && !last().held) removeAt(size - 1).closed() }
        query = ""
        this.place = place
        wanted = path
        dest = Dest.FILES
    }

    /** Someone signed out: whoever comes next starts at the beginning. */
    fun reset() {
        stacks.clear()
        dest = Dest.FILES
        place = null
        wanted = null
        said = null
        query = ""
        picking = null
    }

    fun say(text: String, action: String? = null, act: () -> Unit = {}) { said = Said(text, action, act) }
}

@Composable
fun NetApp(ask: String?, onAsked: () -> Unit) {
    val ctx = LocalContext.current
    val g = ctx.graph
    val shell: Shell = viewModel()
    val account by g.account.state.collectAsState()
    val wishes by g.net.wishes.collectAsState()
    // opened from a notification: straight to what it was about
    LaunchedEffect(ask, account.joins) {
        if (ask == null) return@LaunchedEffect
        if (ask == "transfers") shell.go(Dest.TRANSFERS)
        else {
            val j = account.joins.firstOrNull { it.id == ask }
            if (j == null && account.joins.isEmpty() && !account.online) return@LaunchedEffect // not known yet
            if (shell.dest != Dest.DEVICES) shell.go(Dest.DEVICES)
            if (j != null) shell.open(JoinPane(j))
        }
        onAsked()
    }
    // what comes in and what is asked, now and then while the app is in front of someone
    LaunchedEffect(account.devices.count { it.online }) { while (true) { runCatching { g.net.read() }; delay(20_000) } }
    LaunchedEffect(shell) { g.transfers.failed.collect { if (shell.dest != Dest.TRANSFERS) shell.say(it.replace('\'', '’')) } }
    Announce(shell)
    val asked = account.joins.size + wishes.size

    BoxWithConstraints(Modifier.fillMaxSize().background(look.page)) {
        val room = Room(rail = maxWidth >= 700.dp, two = maxWidth >= 860.dp)
        CompositionLocalProvider(LocalRoom provides room, LocalShell provides shell) {
            val panes = shell.panes()
            BackHandler(shell.dest != Dest.FILES) { shell.go(Dest.FILES) }
            // what is on screen moves along when the phone is folded, and a list comes back where it was left
            val kept = rememberSaveableStateHolder()
            val main = remember { movableContentOf { kept.SaveableStateProvider(shell.dest.name) {
                when (shell.dest) {
                    Dest.FILES -> FilesPage()
                    Dest.LINKS -> LinksPage()
                    Dest.TRANSFERS -> TransfersPage()
                    Dest.DEVICES -> DevicesPage()
                    Dest.ACTIVITY -> ActivityPage()
                    Dest.BACKUP -> BackupPage()
                    Dest.TRASH -> TrashPage()
                    Dest.SETTINGS -> SettingsPage()
                }
            } } }
            val front = remember { movableContentOf { p: Pane -> kept.SaveableStateProvider(System.identityHashCode(p)) { PaneFrame(shell, p) } } }
            if (room.rail) Row(Modifier.fillMaxSize().windowInsetsPadding(WindowInsets.safeDrawing.only(WindowInsetsSides.Horizontal + WindowInsetsSides.Top))) {
                Rail(shell, asked)
                Column(Modifier.weight(1f).fillMaxHeight().padding(end = 12.dp)) {
                    if (shell.dest == Dest.FILES) SearchField(Modifier.padding(vertical = 12.dp).widthIn(max = 640.dp)) else Spacer(Modifier.size(12.dp))
                    Row(Modifier.weight(1f), horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                        val side = room.two && panes.isNotEmpty()
                        val sheet = Modifier.fillMaxHeight().clip(Round.sheet.copy(bottomStart = androidx.compose.foundation.shape.CornerSize(0.dp), bottomEnd = androidx.compose.foundation.shape.CornerSize(0.dp))).background(look.surface)
                        if (side || panes.isEmpty()) Box(sheet.weight(.54f)) { main() }
                        panes.lastOrNull()?.let { Box(sheet.weight(.46f)) { front(it) } }
                    }
                    Status(shell)
                    shell.picking?.let { bar -> if (panes.isEmpty() || room.two) Box(Modifier.windowInsetsPadding(WindowInsets.navigationBars)) { bar() } }
                }
            } else Column(Modifier.fillMaxSize().background(look.surface)) {
                Box(Modifier.weight(1f).windowInsetsPadding(WindowInsets.safeDrawing.only(WindowInsetsSides.Horizontal + WindowInsetsSides.Top)).consumeWindowInsets(WindowInsets.navigationBars).imePadding()) {
                    val top = panes.lastOrNull()
                    if (top != null) front(top) else Column {
                        if (shell.dest == Dest.FILES) SearchField(Modifier.padding(start = 16.dp, end = 16.dp, top = 10.dp, bottom = 6.dp))
                        Box(Modifier.weight(1f)) { main() }
                    }
                }
                Status(shell)
                // while something is typed, the keyboard has that place
                if (!WindowInsets.isImeVisible) Box(Modifier.background(look.page).windowInsetsPadding(WindowInsets.safeDrawing.only(WindowInsetsSides.Horizontal + WindowInsetsSides.Bottom))) {
                    val bar = shell.picking
                    if (bar != null && panes.isEmpty()) bar() else Tabs(shell, asked)
                }
            }
            BackHandler(panes.isNotEmpty()) { shell.pop() }
        }
    }
}

@Composable
private fun PaneFrame(shell: Shell, p: Pane) = Column(Modifier.fillMaxSize()) {
    val under = p.under
    val deep = shell.panes().size > 1
    androidx.compose.runtime.key(p) {
        Row(Modifier.fillMaxWidth().padding(start = 16.dp, end = 8.dp, top = 12.dp).heightIn(min = 48.dp), verticalAlignment = Alignment.CenterVertically) {
            if (under != null && !LocalRoom.current.two) Row(
                Modifier.weight(1f).offset(x = (-6).dp).clip(Round.full).clickable(role = Role.Button) { shell.pop() }.heightIn(min = 44.dp).padding(end = 12.dp).semantics { contentDescription = "Back to $under" }, verticalAlignment = Alignment.CenterVertically,
            ) { Icon(Ic.back, null, Modifier.size(22.dp), tint = look.accentInk); Text(under, Modifier.padding(start = 6.dp), style = Type.mBold, color = look.accentInk) }
            else {
                if (deep && !p.held) IconBtn(Ic.back, "Back", { shell.pop() }, Modifier.offset(x = (-10).dp))
                Text(p.title, Modifier.weight(1f).semantics { heading() }, style = Type.xl, maxLines = 2, overflow = TextOverflow.Ellipsis)
                if (!deep && !p.held) IconBtn(Ic.x, "Close", { shell.pop() })
            }
        }
        if (under != null && !LocalRoom.current.two && p.title.isNotEmpty()) Text(p.title, Modifier.padding(horizontal = 16.dp).padding(top = 2.dp, bottom = 6.dp).semantics { heading() }, style = Type.xl)
        Box(Modifier.weight(1f)) { p.Body() }
    }
}

/** A form: it scrolls, and its one action stays at the foot. */
@Composable
fun Form(foot: (@Composable () -> Unit)? = null, content: @Composable () -> Unit) = Column(Modifier.fillMaxSize()) {
    Column(Modifier.weight(1f).verticalScroll(rememberScrollState()).padding(horizontal = 16.dp).padding(top = 10.dp, bottom = 24.dp)) { content() }
    if (foot != null) Box(Modifier.padding(horizontal = 16.dp).padding(top = 8.dp, bottom = 20.dp)) { foot() }
}

@Composable
private fun NavItem(label: String, icon: ImageVector, on: Boolean, count: Int, modifier: Modifier, onClick: () -> Unit) = Column(
    modifier.selectable(on, role = Role.Tab, onClick = onClick).padding(vertical = if (LocalRoom.current.rail) 9.dp else 6.dp), horizontalAlignment = Alignment.CenterHorizontally,
) {
    val k = look
    Box {
        Box(Modifier.size(58.dp, 32.dp).clip(Round.full).background(if (on) k.accent else k.page), contentAlignment = Alignment.Center) { Icon(icon, null, Modifier.size(22.dp), tint = if (on) k.onAccent else k.ink2) }
        if (count > 0) Box(Modifier.align(Alignment.TopEnd).offset(x = (-4).dp, y = (-4).dp).clip(Round.full).background(k.ink).heightIn(min = 18.dp).widthIn(min = 18.dp).padding(horizontal = 5.dp), contentAlignment = Alignment.Center) {
            Text("$count", style = Type.sBold.copy(lineHeight = Type.s.fontSize), color = k.page)
        }
    }
    Text(label, Modifier.padding(top = 2.dp), style = Type.s.copy(fontWeight = androidx.compose.ui.text.font.FontWeight.Medium), color = if (on) k.ink else k.ink2, maxLines = 1)
}

@Composable
private fun Tabs(shell: Shell, asked: Int) {
    val ctx = LocalContext.current
    val more = rememberMenu()
    Row(Modifier.fillMaxWidth().heightIn(min = 64.dp), verticalAlignment = Alignment.CenterVertically) {
        for (d in Dest.entries.take(4)) NavItem(d.label, d.icon, shell.dest == d, if (d == Dest.DEVICES) asked else 0, Modifier.weight(1f)) { shell.go(d) }
        NavItem("More", Ic.menu, shell.dest.ordinal > 3, 0, Modifier.weight(1f)) { more.open = true }
    }
    Menu(more) {
        for (d in Dest.entries.drop(4)) Item(d.label, d.icon) { shell.go(d) }
        val help = helpAddress(ctx.graph)
        if (help != null) Item("Help", Ic.help) { runCatching { openPage(ctx, help) }.onFailure { shell.say(said(it)) } }
    }
}

@Composable
private fun Rail(shell: Shell, asked: Int) = Column(Modifier.width(92.dp).fillMaxHeight().padding(vertical = 8.dp).windowInsetsPadding(WindowInsets.navigationBars), horizontalAlignment = Alignment.CenterHorizontally) {
    Column(Modifier.weight(1f).verticalScroll(rememberScrollState())) {
        for (d in Dest.entries.filter { it != Dest.SETTINGS && it != Dest.TRASH }) NavItem(d.label, d.icon, shell.dest == d, if (d == Dest.DEVICES) asked else 0, Modifier.fillMaxWidth()) { shell.go(d) }
    }
    NavItem("Settings", Ic.gear, shell.dest == Dest.SETTINGS || shell.dest == Dest.TRASH, 0, Modifier.fillMaxWidth()) { shell.go(Dest.SETTINGS) }
}

/** What just happened: in a place of its own above the navigation, never over the page. */
@Composable
private fun Status(shell: Shell) {
    val s = shell.said ?: return
    LaunchedEffect(s) { delay(if (s.action != null) 9000 else 5000); if (shell.said === s) shell.said = null }
    Row(
        Modifier.fillMaxWidth().padding(horizontal = 12.dp, vertical = 8.dp).clip(Round.notice).background(look.fill2).heightIn(min = 52.dp).padding(start = 16.dp, end = 4.dp).semantics { liveRegion = LiveRegionMode.Polite },
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Text(s.text, Modifier.weight(1f).padding(vertical = 8.dp), maxLines = 3, overflow = TextOverflow.Ellipsis)
        if (s.action != null) Button(s.action, { shell.said = null; s.act() }, kind = Btn.LINK)
        IconBtn(Ic.x, "Close this message", { shell.said = null })
    }
}

/** Someone wants something: a line that is there until it is answered. */
@Composable
fun AskLine(icon: ImageVector, text: String, onReview: () -> Unit) = Row(
    Modifier.fillMaxWidth().padding(bottom = 10.dp).clip(Round.notice).background(look.fill).clickable(role = Role.Button, onClick = onReview).heightIn(min = 68.dp).padding(start = 18.dp, end = 12.dp),
    verticalAlignment = Alignment.CenterVertically,
) {
    Icon(icon, null, Modifier.size(22.dp), tint = look.ink2)
    Text(text, Modifier.weight(1f).padding(horizontal = 14.dp, vertical = 8.dp), style = Type.mBold)
    Box(Modifier.clip(Round.full).background(look.fill2).heightIn(min = 44.dp).padding(horizontal = 16.dp), contentAlignment = Alignment.Center) { Text("Review", style = Type.mBold) }
}

/** The questions that wait, on Files and in Devices. */
@Composable
fun Asks() {
    val g = LocalContext.current.graph
    val shell = LocalShell.current
    val account by g.account.state.collectAsState()
    val wishes by g.net.wishes.collectAsState()
    for (j in account.joins) AskLine(Ic.devices, "A new ${kindWord(j.kind)} wants to join.") { shell.open(JoinPane(j)) }
    if (account.manager && (account.offerCode || account.recovery == Recovery.REPLACE)) AskLine(Ic.key, "You need a new recovery code.") { shell.open(RecoveryPane(Recovery.REPLACE) { g.account.closeOffer() }) }
    for (w in wishes) AskLine(Ic.clock, "${w.ask.from.name.ifBlank { "An AI" }} asks for more time.") { shell.open(WishPane(w)) }
}

/** Says what ended or stands still, wherever in the app one is; with the app put away a notification does (work/Notices.kt). */
@Composable
private fun Announce(shell: Shell) {
    val g = LocalContext.current.graph
    val inbound by g.net.inbound.collectAsState()
    LaunchedEffect(inbound) {
        if (inbound == null) return@LaunchedEffect
        val n = Notices.of(g).news().firstOrNull() ?: return@LaunchedEffect
        if (shell.dest != Dest.TRANSFERS) shell.say(n.text, "Show") { shell.go(Dest.TRANSFERS) }
    }
}

/** The screen's name and its actions on one line, the same height on every screen. */
@Composable
fun Top(title: String, modifier: Modifier = Modifier, action: @Composable () -> Unit = {}) = Row(modifier.fillMaxWidth().padding(top = 16.dp, bottom = 14.dp).heightIn(min = 44.dp), verticalAlignment = Alignment.CenterVertically) {
    Title(title, Modifier.weight(1f))
    action()
}
