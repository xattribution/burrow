package io.github.xattribution.burrow.ui.net

import android.content.Context
import android.content.Intent
import android.content.IntentFilter
import android.net.Uri
import android.os.BatteryManager
import android.provider.DocumentsContract
import android.text.format.DateFormat
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Text
import androidx.compose.material3.TimePicker
import androidx.compose.material3.rememberTimePickerState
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
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.work.WorkInfo
import io.github.xattribution.burrow.AppGraph
import io.github.xattribution.burrow.core.SyncMode
import io.github.xattribution.burrow.core.db.Pair as Folder
import io.github.xattribution.burrow.data.MediaTree
import io.github.xattribution.burrow.data.Place
import io.github.xattribution.burrow.graph
import io.github.xattribution.burrow.ui.files.rememberPhoneAccessRequest
import io.github.xattribution.burrow.work.When
import kotlinx.coroutines.delay
import java.io.File

private fun icon(m: SyncMode) = when (m) { SyncMode.BACKUP -> Ic.upload; SyncMode.TWO_WAY -> Ic.swap; SyncMode.DOWNLOAD -> Ic.download }
private fun ways(g: AppGraph, p: Folder): String {
    val there = placeOf(g, p.place, p.remote)
    return when (SyncMode.of(p.mode)) { SyncMode.BACKUP -> "To $there"; SyncMode.TWO_WAY -> "Both ways with $there"; SyncMode.DOWNLOAD -> "From $there" }
}

@Composable
private fun pairs(): List<Folder> {
    val g = LocalContext.current.graph
    var tick by remember { mutableStateOf(0) }
    LaunchedEffect(Unit) { while (true) { delay(2000); tick++ } }
    val live by g.scheduler.live.collectAsState()
    return remember(tick, live?.pairId) { g.db.pairQueries.all().executeAsList() }
}

/** The folders of this phone that are kept on a device, or the other way round. */
@Composable
fun BackupPage() {
    val ctx = LocalContext.current
    val g = ctx.graph
    val shell = LocalShell.current
    val all = pairs()
    val live by g.scheduler.live.collectAsState()
    LazyColumn(Modifier.fillMaxSize(), contentPadding = PaddingValues(start = lineEdge, end = lineEdge, top = if (LocalRoom.current.rail) 8.dp else 0.dp, bottom = 24.dp)) {
        item { Top("Backup", Modifier.padding(horizontal = 10.dp)) { if (all.isNotEmpty()) Button("Add folder", { shell.open(AddBackupPane()) }, icon = Ic.plus) } }
        if (all.isEmpty()) item { Empty("Nothing is backed up yet", null, "Add folder", Ic.upload) { shell.open(AddBackupPane()) } }
        item {
            Lines(all, 58.dp) { p ->
                val run = live?.takeIf { it.pairId == p.id }
                val bad = p.last_error.isNotEmpty() && run == null && p.enabled != 0L
                Line(p.name, note = ways(g, p) + "\n" + when {
                    run != null -> run.phase + if (run.total > 0) ", ${run.done + 1} of ${run.total}" else ""
                    p.enabled == 0L -> "Paused"
                    bad -> p.last_error.replace('\'', '’')
                    p.last_sync > 0 -> ago(ctx, p.last_sync)
                    else -> "Not run yet"
                }, lead = { Tile(if (bad) Ic.warn else icon(SyncMode.of(p.mode))) }, go = true, min = 76.dp, lines = 1, chosen = LocalRoom.current.two && (shell.panes().firstOrNull() as? BackupPane)?.id == p.id) { shell.open(BackupPane(p.id, p.name)) }
            }
        }
    }
}

class BackupPane(val id: Long, name: String) : Pane(name) {
    override val under = "Backup"

    @Composable
    override fun Body() {
        val ctx = LocalContext.current
        val g = ctx.graph
        val shell = LocalShell.current
        val live by g.scheduler.live.collectAsState()
        var tick by remember { mutableStateOf(0) }
        var ending by remember { mutableStateOf(false) }
        val p = remember(live, tick) { g.db.pairQueries.all().executeAsList().firstOrNull { it.id == id } }
        LaunchedEffect(Unit) { while (true) { delay(2000); tick++ } }
        if (p == null) { Empty("This folder isn’t backed up any more"); return }
        val plans by remember { g.scheduler.plans(id) }.collectAsState(null to null)
        fun save(on: Long = p.enabled, wifi: Long = p.wifi_only, charging: Long = p.charging_only) { g.db.pairQueries.update(p.name, p.mode, wifi, charging, on, p.id); g.scheduler.reschedule(); tick++ }
        val run = live?.takeIf { it.pairId == p.id }
        val log = remember(p.last_sync, run == null) { g.db.pairQueries.recentLog(p.id, 50).executeAsList() }
        Form {
            Column(Modifier.outsetLines()) {
                val mode = SyncMode.of(p.mode)
                Lines(listOfNotNull(
                    "On this phone" to p.local_label, "On ${g.places.nameOf(p.place)}" to p.remote.replace("/", " / "),
                    "Direction" to when (mode) { SyncMode.BACKUP -> "To ${g.places.nameOf(p.place)}"; SyncMode.TWO_WAY -> "Both ways"; SyncMode.DOWNLOAD -> "To this phone" },
                    "Files" to plural(g.db.pairQueries.countBase(p.id).executeAsOne(), "file"), "Last run" to if (p.last_sync > 0) ago(ctx, p.last_sync) else "Not yet",
                    "Next run" to if (run != null) "Now" else nextWords(ctx, p, plans.first, plans.second),
                )) { (a, b) -> Fact(a, b) }
            }
            // the room for a run is held, so the buttons stay where they are
            Column(Modifier.fillMaxWidth().padding(top = 12.dp).heightIn(min = 48.dp)) {
                if (run != null) {
                    Bar(if (run.totalBytes > 0) run.bytes.toFloat() / run.totalBytes else null)
                    Note(run.phase + (if (run.total > 0) ", ${run.done + 1} of ${run.total}" else "") + (if (run.totalBytes > 0) ", ${size(run.bytes)} of ${size(run.totalBytes)}" else ""), Modifier.padding(top = 6.dp), lines = 2)
                } else if (p.last_error.isNotEmpty()) Trouble(p.last_error.replace('\'', '’'))
            }
            Row(Modifier.padding(top = 4.dp), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                Button("Run now", { g.scheduler.syncNow(p.id) }, kind = Btn.PRIMARY, enabled = run == null && p.enabled != 0L)
                Button(if (p.enabled != 0L) "Pause" else "Resume", { save(on = if (p.enabled != 0L) 0 else 1) })
                Button("Remove", { ending = true }, kind = Btn.DANGER)
            }
            Times(p.local_uri.startsWith(MediaTree.PREFIX), When.of(p), p.at, p.wifi_only != 0L, p.charging_only != 0L) { w, at, wifi, charging ->
                if (w != When.of(p) || at != p.at) g.db.pairQueries.setWhen(w.id, at, System.currentTimeMillis() / 1000, p.id)
                save(wifi = if (wifi) 1 else 0, charging = if (charging) 1 else 0)
            }
            if (log.isNotEmpty()) {
                Head("Last changes", Modifier.padding(top = 24.dp))
                Column(Modifier.outsetLines()) { Lines(log) { e -> Line(e.path.base(), note = listOf(e.kind.cap(), e.detail).filter { it.isNotEmpty() }.joinToString(", "), value = ago(ctx, e.ts), lines = 1) } }
            }
        }
        if (ending) Confirm("Stop backing up ${p.name}?", "No file is deleted, here or on ${g.places.nameOf(p.place)}.", "Stop", { ending = false }) {
            g.scheduler.cancel(p.id)
            g.db.pairQueries.remove(p.id)
            if (!p.local_uri.startsWith(MediaTree.PREFIX)) runCatching { g.app.contentResolver.releasePersistableUriPermission(Uri.parse(p.local_uri), Intent.FLAG_GRANT_READ_URI_PERMISSION or Intent.FLAG_GRANT_WRITE_URI_PERMISSION) }
            g.scheduler.reschedule()
            shell.close(this)
        }
    }
}

/** When it runs, and what it waits for. Wi-Fi that comes back is Wi-Fi, so it isn't asked for twice. */
@Composable
private fun Times(photos: Boolean, on: When, at: Long, wifi: Boolean, charging: Boolean, onChange: (When, Long, Boolean, Boolean) -> Unit) {
    val ctx = LocalContext.current
    var asking by remember { mutableStateOf(false) }
    Column(Modifier.padding(top = 18.dp)) {
        Label("When")
        Row(Modifier.heightIn(min = 44.dp), horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
            Select(
                listOfNotNull((When.NEW to "After new photos").takeIf { photos }, When.HOUR to "Every hour", When.DAY to "Every day", When.WIFI to "When Wi-Fi comes back"),
                on, "When it runs", Modifier.weight(1f),
            ) { onChange(it, at, wifi, charging) }
            if (on == When.DAY) Button(timeWords(ctx, at), { asking = true }, icon = Ic.clock)
        }
        Column(Modifier.padding(top = 10.dp)) {
            if (on != When.WIFI) { ToggleRow("Only on Wi-Fi", wifi) { onChange(on, at, it, charging) }; Hairline() }
            ToggleRow("Only while charging", charging) { onChange(on, at, wifi, it) }
        }
    }
    if (asking) TimeAsk(at, { asking = false }) { onChange(on, it, wifi, charging) }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun TimeAsk(at: Long, onClose: () -> Unit, onTime: (Long) -> Unit) {
    val t = rememberTimePickerState((at / 60).toInt(), (at % 60).toInt(), DateFormat.is24HourFormat(LocalContext.current))
    Ask("Every day at", onClose) {
        TimePicker(t, Modifier.fillMaxWidth())
        Answers {
            Button("Cancel", onClose, kind = Btn.QUIET)
            Button("Set", { onTime(t.hour * 60L + t.minute); onClose() }, kind = Btn.PRIMARY)
        }
    }
}

private fun timeWords(ctx: Context, at: Long) = clock(ctx, java.time.LocalDate.now().atTime((at / 60).toInt(), (at % 60).toInt()).atZone(java.time.ZoneId.systemDefault()).toEpochSecond())

/** When a pair runs next, as Android has it. It may let a run wait to save battery, so a time is the earliest. */
internal fun nextWords(ctx: Context, p: Folder, own: WorkInfo?, soon: WorkInfo?): String {
    if (p.enabled == 0L) return "Paused"
    val on = When.of(p)
    if (soon == null && on == When.NEW) return "After new photos"
    if (soon == null && on == When.WIFI) return "When Wi-Fi comes back"
    val next = (soon ?: own)?.nextScheduleTimeMillis ?: return ""
    val now = System.currentTimeMillis()
    val g = ctx.graph
    val battery = ctx.registerReceiver(null, IntentFilter(Intent.ACTION_BATTERY_CHANGED))
    return when {
        next > now && next < Long.MAX_VALUE -> "After ${clock(ctx, next / 1000)}".let { t -> if (next / 1000 < tomorrow()) t else "Tomorrow " + t.replaceFirstChar(Char::lowercase) }
        p.charging_only != 0L && battery?.getIntExtra(BatteryManager.EXTRA_PLUGGED, 0) == 0 -> "When it’s charging"
        (p.wifi_only != 0L || on == When.WIFI) && !g.places.network.unmetered() -> "When it’s on Wi-Fi"
        battery?.getBooleanExtra(BatteryManager.EXTRA_BATTERY_LOW, false) == true -> "When the battery isn’t low"
        else -> "Soon"
    }
}

private fun tomorrow() = java.time.LocalDate.now().plusDays(1).atStartOfDay(java.time.ZoneId.systemDefault()).toEpochSecond()

/** A folder of this phone, where it goes, and when. */
class AddBackupPane : Pane("Add folder") {
    private var photos by mutableStateOf(true)
    private var local by mutableStateOf<Pair<String, String>?>(null) // address and name of a folder of the phone
    private var mode by mutableStateOf(SyncMode.BACKUP)
    private var to by mutableStateOf<Spot?>(null)
    private var wifi by mutableStateOf(true)
    private var charging by mutableStateOf(false)
    private var at by mutableStateOf(120L)
    private var runs by mutableStateOf<When?>(null)

    @Composable
    override fun Body() {
        val ctx = LocalContext.current
        val g = ctx.graph
        val shell = LocalShell.current
        val notify = rememberNotify()
        var error by remember { mutableStateOf<String?>(null) }
        var refused by remember { mutableStateOf(false) }
        val tree = rememberLauncherForActivityResult(ActivityResultContracts.OpenDocumentTree()) { uri: Uri? ->
            if (uri != null) {
                ctx.contentResolver.takePersistableUriPermission(uri, Intent.FLAG_GRANT_READ_URI_PERMISSION or Intent.FLAG_GRANT_WRITE_URI_PERMISSION)
                local = uri.toString() to DocumentsContract.getTreeDocumentId(uri).substringAfter(':').ifEmpty { "Phone storage" }
            }
        }
        val choose = {
            shell.open(ChoosePane("Folder on this phone", "Use", g.places.list.value.firstOrNull { it is Place.Phone }?.let { Spot(it.id, "") }, phone = true, reading = true) { s ->
                (g.places.get(s.place) as? Place.Phone)?.let { v -> local = Uri.fromFile(if (s.path.isEmpty()) v.root else File(v.root, s.path)).toString() to s.path.base().ifEmpty { v.name } }
            }, on = true)
        }
        // without access to all files, Android's own folder picker is the way
        val access = rememberPhoneAccessRequest { if (it) choose() else tree.launch(null) }
        fun start() {
            val (uri, name) = if (photos) MediaTree.ALL to "Photos" else local!!
            val at = to!!
            val q = g.db.pairQueries
            q.insertAt(name.base(), uri, if (photos) "Photos and videos" else name, at.path, (if (photos) SyncMode.BACKUP else mode).id, if (wifi) 1 else 0, if (charging) 1 else 0, System.currentTimeMillis() / 1000, at.place)
            val id = q.lastId().executeAsOne()
            runs?.let { q.setWhen(it.id, this.at, System.currentTimeMillis() / 1000, id) }
            g.net.used(at)
            g.scheduler.reschedule()
            g.scheduler.syncNow(id)
            notify()
            shell.open(BackupPane(id, name.base()))
        }
        val media = rememberLauncherForActivityResult(ActivityResultContracts.RequestMultiplePermissions()) { r ->
            if (r[Allow.photos.first()] == true || g.phoneAccess()) start()
            else { error = "Allow Netspline all photos and videos, not only selected ones."; refused = true }
        }
        Form(foot = {
            Button("Start", {
                refused = false
                error = when { !photos && local == null -> "Choose the folder on this phone first."; to == null -> "Choose where it goes first."; else -> null }
                if (error == null) {
                    if (photos) media.launch(Allow.photos.toTypedArray())
                    else start()
                }
            }, kind = Btn.PRIMARY, big = true)
        }) {
            Label("On this phone")
            Segments(listOf(true to "Photos and videos", false to "A folder"), photos, { photos = it; error = null; refused = false; if (!it && runs == When.NEW) runs = null })
            if (!photos) {
                Row(
                    Modifier.fillMaxWidth().padding(top = 10.dp).clip(Round.fill).background(look.field).border(1.dp, look.fieldLine, Round.fill).clickable(role = Role.Button) { if (g.phoneAccess()) choose() else access() }.heightIn(min = 56.dp).padding(horizontal = 15.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    FolderIcon(30.dp)
                    Text(local?.second ?: "Choose a folder", Modifier.weight(1f).padding(horizontal = 14.dp), maxLines = 1, overflow = TextOverflow.Ellipsis)
                    if (local != null) Text("Change", style = Type.mBold, color = look.accentInk)
                }
                Column(Modifier.padding(top = 18.dp)) {
                    Label("Direction")
                    Segments(listOf(SyncMode.BACKUP to "Back up", SyncMode.TWO_WAY to "Both ways", SyncMode.DOWNLOAD to "To this phone"), mode, { mode = it })
                    if (mode == SyncMode.TWO_WAY) Note("What is deleted on one side is deleted on the other.", Modifier.padding(top = 8.dp))
                }
            }
            FolderField(to, if (!photos && mode == SyncMode.DOWNLOAD) "Copy from" else "Save in") { to = it; error = null }
            Times(photos, runs ?: if (photos) When.NEW else When.HOUR, at, wifi, charging) { w, t, wi, ch -> runs = w; at = t; wifi = wi; charging = ch }
            Trouble(error, Modifier.padding(top = 14.dp))
            if (refused) Button("Open Android’s settings", { Allow.settings(ctx) }, Modifier.padding(top = 10.dp))
        }
    }
}
