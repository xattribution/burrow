package io.github.xattribution.burrow.ui.net

import android.Manifest
import android.content.Intent
import android.net.Uri
import android.os.Build
import android.provider.DocumentsContract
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
import androidx.compose.material3.Text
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
import io.github.xattribution.burrow.AppGraph
import io.github.xattribution.burrow.core.SyncMode
import io.github.xattribution.burrow.core.db.Pair as Folder
import io.github.xattribution.burrow.data.MediaTree
import io.github.xattribution.burrow.data.Place
import io.github.xattribution.burrow.graph
import io.github.xattribution.burrow.ui.files.rememberPhoneAccessRequest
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
            Column(Modifier.padding(top = 14.dp)) {
                ToggleRow("Only on Wi-Fi", p.wifi_only != 0L) { save(wifi = if (it) 1 else 0) }
                Hairline()
                ToggleRow("Only while charging", p.charging_only != 0L) { save(charging = if (it) 1 else 0) }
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

/** A folder of this phone, where it goes, and when. */
class AddBackupPane : Pane("Add folder") {
    private var photos by mutableStateOf(true)
    private var local by mutableStateOf<Pair<String, String>?>(null) // address and name of a folder of the phone
    private var mode by mutableStateOf(SyncMode.BACKUP)
    private var to by mutableStateOf<Spot?>(null)
    private var wifi by mutableStateOf(true)
    private var charging by mutableStateOf(false)

    @Composable
    override fun Body() {
        val ctx = LocalContext.current
        val g = ctx.graph
        val shell = LocalShell.current
        val notify = rememberNotify()
        var error by remember { mutableStateOf<String?>(null) }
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
            g.net.used(at)
            g.scheduler.reschedule()
            g.scheduler.syncNow(id)
            notify()
            shell.open(BackupPane(id, name.base()))
        }
        val media = rememberLauncherForActivityResult(ActivityResultContracts.RequestMultiplePermissions()) { r ->
            if (r[if (Build.VERSION.SDK_INT >= 33) Manifest.permission.READ_MEDIA_IMAGES else Manifest.permission.READ_EXTERNAL_STORAGE] == true) start()
            else error = "Allow Netspline all photos and videos, not only selected ones."
        }
        Form(foot = {
            Button("Start", {
                error = when { !photos && local == null -> "Choose the folder on this phone first."; to == null -> "Choose where it goes first."; else -> null }
                if (error == null) {
                    if (photos) media.launch((if (Build.VERSION.SDK_INT >= 33) arrayOf(Manifest.permission.READ_MEDIA_IMAGES, Manifest.permission.READ_MEDIA_VIDEO) else arrayOf(Manifest.permission.READ_EXTERNAL_STORAGE)) + Manifest.permission.ACCESS_MEDIA_LOCATION)
                    else start()
                }
            }, kind = Btn.PRIMARY, big = true)
        }) {
            Label("On this phone")
            Segments(listOf(true to "Photos and videos", false to "A folder"), photos, { photos = it; error = null })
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
            Column(Modifier.padding(top = 12.dp)) {
                ToggleRow("Only on Wi-Fi", wifi) { wifi = it }
                Hairline()
                ToggleRow("Only while charging", charging) { charging = it }
            }
            Trouble(error, Modifier.padding(top = 14.dp))
        }
    }
}
