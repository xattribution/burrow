@file:OptIn(ExperimentalMaterial3Api::class, ExperimentalLayoutApi::class)

package io.github.xattribution.burrow.ui.net

import android.content.Context
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.material3.DatePicker
import androidx.compose.material3.DatePickerDialog
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.SelectableDates
import androidx.compose.material3.Text
import androidx.compose.material3.rememberDatePickerState
import androidx.compose.runtime.Composable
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
import androidx.compose.ui.text.input.KeyboardCapitalization
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.lifecycle.viewModelScope
import io.github.xattribution.burrow.core.Entry
import io.github.xattribution.burrow.core.Share
import io.github.xattribution.burrow.core.ShareEvent
import io.github.xattribution.burrow.core.ShareInput
import io.github.xattribution.burrow.core.quickDir
import io.github.xattribution.burrow.data.Place
import io.github.xattribution.burrow.AppGraph
import io.github.xattribution.burrow.graph
import io.github.xattribution.burrow.work.placed
import io.github.xattribution.burrow.ui.links.copy
import io.github.xattribution.burrow.ui.links.qrBitmap
import io.github.xattribution.burrow.ui.links.shareText
import kotlinx.coroutines.delay
import kotlinx.serialization.json.JsonObjectBuilder
import kotlinx.serialization.json.put
import java.util.Calendar
import java.util.TimeZone

private const val DATE = 0.0
private val ENDS = listOf(24.0 to "1 day", 168.0 to "7 days", 720.0 to "30 days", DATE to "Date", -1.0 to "Never")
private const val GB = 1L shl 30

/** How long a link works, and what else it asks: what a form holds while it is filled in. */
class Options(private val receive: Boolean, /** Its code is its password. */ private val code: Boolean = false, /** A shared folder has no download limit. */ private val plain: Boolean = false, private val was: Share? = null, like: Share? = null, /** The server that can keep a copy, by name. */ keepOn: String? = null) {
    private val from = was ?: like
    var ends by mutableStateOf(from?.let { s -> if (s.expires == 0L) -1.0 else ENDS.map { it.first }.firstOrNull { it == Math.round((s.expires - s.created) / 3600.0).toDouble() } ?: if (was != null) DATE else 168.0 } ?: 168.0)
    var until by mutableStateOf(was?.expires ?: 0L)
    var locked by mutableStateOf(was?.hasPassword == true)
    var password by mutableStateOf("")
    private val before = if (receive) from?.maxBytes ?: 0 else from?.maxDownloads ?: 0
    var limited by mutableStateOf(before > 0)
    var limit by mutableStateOf(if (before == 0L) "" else if (receive) (before / GB.toDouble()).let { if (it % 1.0 == 0.0) it.toLong().toString() else "%.1f".format(java.util.Locale.US, it) } else before.toString())
    var noted by mutableStateOf(!from?.note.isNullOrEmpty())
    var note by mutableStateOf(from?.note.orEmpty())

    var keepOn by mutableStateOf(keepOn)
    var keep by mutableStateOf(was?.keep == true)

    private val number get() = limit.toDoubleOrNull()?.takeIf { it > 0 && limited } ?: 0.0
    val maxBytes get() = if (receive) (number * GB).toLong() else 0
    val maxDownloads get() = if (receive) 0 else number.toLong()
    val hours get() = if (ends == DATE) (if (until > 0) 0.0 else 168.0) else ends
    val at get() = if (ends == DATE) until else 0
    val secret get() = if (locked) password else ""
    val message get() = if (noted) note.trim() else ""

    /** With [save] every change is made at once; what is typed is kept with its own button. */
    @Composable
    fun Fields(save: ((JsonObjectBuilder.() -> Unit) -> Unit)? = null) {
        var dating by remember { mutableStateOf(false) }
        val ctx = LocalContext.current
        Column(Modifier.padding(top = 18.dp)) {
            Label("Ends after")
            Segments(ENDS, ends, { v -> if (v == DATE) dating = true else { ends = v; save?.invoke { put("expires_hours", v) } } })
            if (ends == DATE && until > 0) Button(whenAt(ctx, until).cap(), { dating = true }, Modifier.padding(top = 8.dp), icon = Ic.clock)
        }
        Column(Modifier.padding(top = 10.dp)) {
            if (!code) {
                Opt("Password", locked, { locked = it; if (!it) { password = ""; save?.invoke { put("password", "") } } }) {
                    Typed(password, { password = it.take(72) }, "Password", if (was?.hasPassword == true) "Type a new password" else "Type a password", "", save?.let { s -> { s { put("password", password) } } })
                }
                Hairline()
            }
            if (!plain) {
                Opt(if (receive) "Size limit" else "Download limit", limited, { limited = it; if (!it) save?.invoke { put(if (receive) "max_bytes" else "max_downloads", 0) } }) {
                    Typed(limit, { v -> limit = v.filter { it.isDigit() || it == '.' && receive }.take(6) }, if (receive) "Size limit in GB" else "Download limit", if (receive) "50" else "10", if (receive) "GB" else "downloads", save?.let { s -> { s { if (receive) put("max_bytes", maxBytes) else put("max_downloads", maxDownloads) } } }, KeyboardType.Decimal)
                }
                Hairline()
            }
            keepOn?.let { on ->
                ToggleRow("Keep a copy on $on", keep) { keep = it; save?.invoke { put("keep", it) } }
                Hairline()
            }
            Opt("Message", noted, { noted = it; if (!it) save?.invoke { put("note", "") } }) {
                Typed(note, { note = it.take(2000) }, "Message", if (receive) "All the ones from the lake, please" else "The photos from our week at the lake", "", save?.let { s -> { s { put("note", note.trim()) } } }, lines = 2)
            }
        }
        if (dating) EndDate(until, { dating = false }) { t -> until = t; ends = DATE; save?.invoke { put("expires_at", t) } }
    }

    @Composable
    private fun Opt(label: String, on: Boolean, onChange: (Boolean) -> Unit, field: @Composable () -> Unit) = Column {
        ToggleRow(label, on, onChange = onChange)
        if (on) Box(Modifier.padding(bottom = 14.dp)) { field() }
    }

    @Composable
    private fun Typed(value: String, onChange: (String) -> Unit, name: String, example: String, unit: String, save: (() -> Unit)?, keyboard: KeyboardType = KeyboardType.Text, lines: Int = 1) {
        var kept by remember { mutableStateOf(value) }
        Field(value, onChange, name = name, example = example, lines = lines, keyboard = KeyboardOptions(keyboardType = keyboard, capitalization = if (lines > 1) KeyboardCapitalization.Sentences else KeyboardCapitalization.None, autoCorrectEnabled = lines > 1),
            end = when { save != null && value != kept && value.isNotBlank() -> ({ Button("Save", { kept = value; save() }, kind = Btn.LINK) }); unit.isNotEmpty() -> ({ Note(unit, Modifier.padding(end = 14.dp)) }); else -> null })
    }
}

@Composable
private fun EndDate(was: Long, onClose: () -> Unit, onDate: (Long) -> Unit) {
    val today = System.currentTimeMillis() - 86_400_000
    val state = rememberDatePickerState(initialSelectedDateMillis = if (was > 0) was * 1000 else null, selectableDates = object : SelectableDates { override fun isSelectableDate(utcTimeMillis: Long) = utcTimeMillis >= today })
    DatePickerDialog(onClose, confirmButton = {
        Button("Choose", {
            val utc = Calendar.getInstance(TimeZone.getTimeZone("UTC")).apply { timeInMillis = state.selectedDateMillis!! }
            onClose()
            onDate(Calendar.getInstance().apply { set(utc.get(Calendar.YEAR), utc.get(Calendar.MONTH), utc.get(Calendar.DAY_OF_MONTH), 23, 59, 0) }.timeInMillis / 1000)
        }, Modifier.padding(end = 8.dp, bottom = 8.dp), kind = Btn.PRIMARY, enabled = state.selectedDateMillis != null)
    }, dismissButton = { Button("Cancel", onClose, kind = Btn.QUIET) }) { DatePicker(state, title = null, showModeToggle = false) }
}

fun endsWords(ctx: Context, s: Share) = if (s.expires > 0) "Ends ${whenAt(ctx, s.expires)}" else "No end date"

/** Something other people can open: a link to a file or folder. */
class SharePane(private val place: String, private val entry: Entry) : Pane("Share link") {
    private val options = Options(receive = false)
    private var made by mutableStateOf<Share?>(null)
    /** Links this already has; null until that is known. */
    private var known by mutableStateOf(false)
    /** Where the link is made: the server, where it can lead to other devices, or the device itself. */
    private var at by mutableStateOf(place)

    private suspend fun find(g: AppGraph) {
        val server = g.places.server() ?: return
        val leads = server.id != place && g.net.on(server.id) { it.leadsOn() }
        if (leads) at = server.id
        else if (g.places.get(place) is Place.Phone) throw IllegalStateException("${server.name} has an older version that can’t do this. Update it first.")
        if (leads && g.places.get(place) !is Place.Phone) options.keepOn = server.name
    }

    @Composable
    override fun Body() {
        val g = LocalContext.current.graph
        val run = rememberRun()
        LaunchedEffect(Unit) {
            if (known) return@LaunchedEffect
            runCatching {
                find(g)
                val here = at == place
                (if (here) null else g.net.on(at) { it.shares(entry.path, deviceId(g)) }.firstOrNull { it.state == "active" })?.let { made = it; return@runCatching }
                if (g.places.get(place) is Place.Phone) return@runCatching
                g.net.on(place) { it.shares(entry.path) }.firstOrNull { it.mode == "link" && it.device.isEmpty() && it.state == "active" }?.let { at = place; made = it }
            }
            known = true
        }
        val s = made
        Form(foot = if (s != null) null else ({
            Button("Make link", {
                run.go(g.places.nameOf(place)) {
                    find(g)
                    val own = g.places.get(place) is Place.Phone
                    val s = g.net.on(at) { it.createShare(ShareInput(path = entry.path, note = options.message, expiresHours = options.hours, expiresAt = options.at, password = options.secret, maxDownloads = options.maxDownloads, device = if (at == place) "" else deviceId(g), keep = options.keep && at != place, push = own, dir = own && entry.dir)) }
                    if (own) g.transfers.copy(place, entry, at, quickDir(s.id), move = false) // the phone sleeps, so it sends what the link leads to
                    made = s
                    g.transfers.landed.tryEmit(place to entry.path.parent())
                    g.net.linksChanged()
                }
            }, kind = Btn.PRIMARY, icon = Ic.link, big = true, busy = run.busy)
        })) {
            Row(Modifier.padding(bottom = 4.dp), verticalAlignment = Alignment.CenterVertically) {
                Pic(place, entry, Modifier.size(56.dp), if (entry.dir) 38.dp else 30.dp)
                Column(Modifier.padding(start = 14.dp)) {
                    Text(entry.name, maxLines = 2, overflow = TextOverflow.Ellipsis)
                    Note((listOf(g.places.nameOf(place)) + entry.path.parent().split('/').filter { it.isNotEmpty() }).joinToString(" / "))
                }
            }
            if (s == null) { options.Fields(); Trouble(run.error, Modifier.padding(top = 14.dp)) }
            else LinkView(at, s, onOff = { made = null }, onChange = { made = it })
        }
    }

    private fun deviceId(g: AppGraph): String = (g.places.get(place) as? Place.Device)?.device?.id ?: g.account.state.value.devices.first { it.isThis }.id
}

/** A link with which other people send files here, into the folder that is chosen for it. */
class ReceivePane(at: Spot?, like: Share? = null) : Pane("Receive files") {
    private var to by mutableStateOf(at)
    private var name by mutableStateOf(like?.label.orEmpty())
    private var sort by mutableStateOf(like?.sort.orEmpty())
    private val options = Options(receive = true, like = like)
    private var made by mutableStateOf<Pair<String, Share>?>(null)

    @Composable
    override fun Body() {
        val g = LocalContext.current.graph
        val shell = LocalShell.current
        val run = rememberRun()
        val notify = rememberNotify()
        val m = made
        if (m != null) { Form { LinkView(m.first, m.second, onOff = { shell.close(this) }, onChange = { made = m.first to it }) }; return }
        Form(foot = {
            Button("Make link", {
                val at = to
                if (at == null) run.error = "Choose the folder first."
                else run.go(g.places.nameOf(at.place)) {
                    // a code is its own password, so a link with another one is of the older kind
                    val s = g.net.on(at.place) { it.createShare(ShareInput(path = at.path, label = name.trim(), note = options.message, expiresHours = options.hours, expiresAt = options.at, password = options.secret, mode = if (options.secret.isEmpty()) "receive" else "drop", sort = sort, maxBytes = options.maxBytes)) }
                    g.net.used(at)
                    made = at.place to s
                    notify() // so that it can be said when files arrive
                    g.net.linksChanged()
                    runCatching { g.net.read() }
                }
            }, kind = Btn.PRIMARY, icon = Ic.link, big = true, busy = run.busy)
        }) {
            Field(name, { name = it.take(100) }, label = "Name", example = "Photos from Mom", keyboard = KeyboardOptions(capitalization = KeyboardCapitalization.Sentences))
            FolderField(to, "Save in") { to = it; run.error = null }
            Column(Modifier.padding(top = 18.dp)) {
                Label("Sort into folders")
                Segments(listOf("" to "No", "sender" to "By sender", "day" to "By day"), sort, { sort = it })
            }
            options.Fields()
            Trouble(run.error, Modifier.padding(top = 14.dp))
        }
    }
}

/** One link, on its own sheet. */
class LinkPane(private val place: String, share: Share, override val under: String? = null) : Pane(labelOf(share)) {
    private var s by mutableStateOf(share)
    fun isOf(p: String, id: String) = p == place && id == s.id

    @Composable
    override fun Body() {
        val ctx = LocalContext.current
        val g = ctx.graph
        val shell = LocalShell.current
        val run = rememberRun()
        val inbound by g.net.inbound.collectAsState()
        var events by remember { mutableStateOf<List<ShareEvent>?>(null) }
        var unread by remember { mutableStateOf(false) }
        var deleting by remember { mutableStateOf(false) }
        LaunchedEffect(s.id) { runCatching { g.net.on(place) { it.shareEvents(s.id) } }.onSuccess { events = it }.onFailure { unread = true } }
        Watching()
        Form {
            if (s.state == "active") LinkView(place, s, onOff = { s = s.copy(state = "revoked", revoked = true) }, onChange = { s = it })
            else {
                Text(STATES[s.state] ?: "Not working", color = look.ink2)
                Row(Modifier.padding(top = 12.dp), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    if (s.state in setOf("revoked", "expired", "used-up")) Button(if (s.state == "expired") "Turn on for 7 days" else "Turn on again", {
                        run.go(g.places.nameOf(place)) {
                            val v = g.net.on(place) { api -> api.changeShare(s.id) { when (s.state) { "expired" -> put("expires_hours", 168); "used-up" -> put("max_downloads", 0); else -> put("revoked", false) } } }
                            s = s.copy(state = v.state, expires = v.expires, maxDownloads = v.maxDownloads, revoked = v.revoked)
                        }
                    }, kind = Btn.PRIMARY, busy = run.busy)
                    Button("Delete", { deleting = true }, kind = Btn.DANGER)
                }
                Trouble(run.error, Modifier.padding(top = 12.dp))
            }
            val gifts = inbound?.firstOrNull { it.place == place && it.link.share.id == s.id }
            if (gifts != null && gifts.link.arrivals.isNotEmpty()) {
                Head("Transfers", Modifier.padding(top = 28.dp))
                Column(Modifier.outsetLines()) { Lines(gifts.link.arrivals, 52.dp) { a -> MoveRow(giftOf(g, gifts, a)) } }
            }
            Head("Visits", Modifier.padding(top = 28.dp))
            val ev = events
            when {
                ev == null -> if (unread) Note("The visits couldn’t be read.", Modifier.padding(top = 8.dp)) else Column(Modifier.outsetLines()) { Ghosts(2, 0.dp) }
                ev.isEmpty() -> Note("Nobody has opened it yet.", Modifier.padding(top = 8.dp))
                else -> Column(Modifier.outsetLines()) { Lines(ev.take(50)) { e -> Line(DID[e.kind] ?: e.kind.cap(), note = listOf(if (e.ip.isEmpty()) "" else "From ${e.ip}", e.detail).filter { it.isNotEmpty() }.joinToString(", "), value = whenAt(ctx, e.ts).cap()) } }
            }
        }
        if (deleting) Confirm("Delete the link ${labelOf(s)}?", if (s.quick) "Its address never works again, and the files sent for it are deleted." else "Its address never works again. No file is deleted.", "Delete link", { deleting = false }) {
            run.go(g.places.nameOf(place)) { g.net.on(place) { it.deleteShare(s.id) }; g.net.linksChanged(); shell.close(this@LinkPane) }
        }
    }

    private companion object {
        val STATES = mapOf("expired" to "It has ended.", "revoked" to "Turned off.", "used-up" to "The download limit is reached.", "missing" to "The file is gone.", "unavailable" to "You can’t open this folder any more.")
        val DID = mapOf("view" to "Opened", "download" to "Downloaded a file", "zip" to "Downloaded as zip", "upload" to "Added a file", "password-fail" to "Wrong password", "incomplete" to "Sent only a part")
    }
}

/** A link that works: its address, what limits it, its code to scan, and off. */
@Composable
fun LinkView(place: String, share: Share, onOff: () -> Unit, onChange: (Share) -> Unit = {}) {
    val ctx = LocalContext.current
    val g = ctx.graph
    val shell = LocalShell.current
    val run = rememberRun()
    var s by remember(share) { mutableStateOf(share) }
    var copied by remember { mutableStateOf(false) }
    val name = g.places.nameOf(place)
    val save: (JsonObjectBuilder.() -> Unit) -> Unit = { f -> run.go(name) { s = g.net.on(place) { it.changeShare(s.id, f) }.copy(state = "active", received = s.received); g.net.linksChanged(); onChange(s) } }
    Column(Modifier.padding(top = 6.dp)) {
        SelectionContainer { Text(s.url.substringAfter("://"), Modifier.fillMaxWidth().clip(Round.fill).background(look.fill).padding(horizontal = 15.dp, vertical = 13.dp)) }
        LaunchedEffect(copied) { if (copied) { delay(2000); copied = false } }
        FlowRow(Modifier.padding(top = 12.dp), horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
            Button(if (copied) "Copied" else "Copy link", { copy(ctx, s.url); copied = true }, kind = Btn.PRIMARY, icon = if (copied) Ic.check else Ic.copy)
            Button("Send", { shareText(ctx, s.url) }, icon = Ic.send)
            Button("Turn off", {
                run.go(name) {
                    g.net.on(place) { it.setShareActive(s.id, false) }
                    g.net.linksChanged()
                    onOff()
                    shell.say("Link turned off", "Undo") { g.scope.launchSafe(shell) { g.net.on(place) { it.setShareActive(s.id, true) }; g.net.linksChanged(); shell.say("The link works again") } }
                }
            }, kind = Btn.DANGER)
        }
        val warn = when {
            s.takesFiles && s.reach == "offline" -> "$name isn’t connected to the server right now. The link works once it is."
            s.takesFiles && s.reach == "old" -> "$name has an older version that can’t receive files. Update it first."
            else -> null
        }
        val moved by g.transfers.changed.collectAsState()
        var sending by remember(s.id) { mutableStateOf(false) }
        LaunchedEffect(s.id, moved) { sending = s.pushed && placed(place, quickDir(s.id)).let { to -> g.db.transferQueries.waiting().executeAsList().any { it.remote_dir == to } } }
        val facts = listOfNotNull(if (s.expires > 0) endsWords(ctx, s) else null, if (s.hasPassword) "password needed" else null, when {
            sending -> "being sent"
            s.waiting -> "waits for ${deviceOf(g, place, s)}"
            s.copy == "copying" -> "being copied"
            s.copy == "failed" -> "the copy didn’t work: ${s.copyError}"
            s.keep -> null
            s.device.isNotEmpty() || (g.places.get(place) as? Place.Device)?.device?.let { it.kind != "nas" } == true -> "works while ${deviceOf(g, place, s)} is on"
            else -> null
        }).joinToString(", ").cap()
        // the line is there either way, so nothing moves when a date is set
        if (warn != null) Note(warn, Modifier.padding(top = 10.dp), color = look.bad) else Note(facts, Modifier.padding(top = 10.dp))
        Trouble(run.error, Modifier.padding(top = 8.dp))
        if (s.mode != "link") {
            var label by remember(s.id) { mutableStateOf(s.label) }
            Field(label, { label = it.take(100) }, Modifier.padding(top = 18.dp), label = "Name", example = "Photos from Mom", end = if (label.isNotBlank() && label.trim() != s.label) ({ Button("Save", { save { put("label", label.trim()) } }, kind = Btn.LINK) }) else null)
        }
        if (s.takesFiles) FolderField(Spot(place, s.path), "Save in", note = if (s.outside) "Uploads of $name" else null, only = place) { to ->
            val had = !s.outside && (g.net.inbound.value?.firstOrNull { it.place == place && it.link.share.id == s.id }?.link?.share ?: s).received > 0
            // this view was away while the folder was chosen: what follows is for the one that is back
            shell.viewModelScope.launchSafe(shell) {
                val v = g.net.on(place) { it.changeShare(s.id) { put("path", to.path) } }
                if (v.path != to.path) throw IllegalStateException("$name has an older version that can’t change the folder. Update it first.")
                s = v.copy(state = "active")
                g.net.used(to)
                g.net.linksChanged()
                onChange(s)
                if (had) shell.say("New files go to ${to.path.base()}", "Move the others too") { g.scope.launchSafe(shell) { g.net.on(place) { it.changeShare(s.id) { put("path", to.path); put("move", true) } }; shell.say("Moved to ${to.path.base()}") } }
            }
        }
        val o = remember(s.id) { Options(s.takesFiles, code = s.mode == "receive", plain = s.mode == "collection", was = s, keepOn = name.takeIf { s.device.isNotEmpty() && !s.pushed }) }
        o.Fields(save)
        FlowRow(Modifier.padding(top = 18.dp), horizontalArrangement = Arrangement.spacedBy(16.dp), verticalArrangement = Arrangement.spacedBy(12.dp), itemVerticalAlignment = Alignment.CenterVertically) {
            val qr = remember(s.url) { qrBitmap(s.url, 480).asImageBitmap() }
            Image(qr, "QR code for this link", Modifier.clip(Round.fill).background(Color.White).border(1.dp, look.rule, Round.fill).padding(10.dp).size(132.dp))
            if (s.takesFiles) Button("Make another like this", { shell.open(ReceivePane(if (s.outside) null else Spot(place, s.path), s)) })
        }
    }
}
