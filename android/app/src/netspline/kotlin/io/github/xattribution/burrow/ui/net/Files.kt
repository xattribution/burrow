@file:OptIn(ExperimentalFoundationApi::class, ExperimentalMaterial3Api::class, ExperimentalLayoutApi::class)

package io.github.xattribution.burrow.ui.net

import android.content.Context
import android.content.Intent
import android.net.Uri
import androidx.activity.compose.BackHandler
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.draganddrop.dragAndDropSource
import androidx.compose.foundation.draganddrop.dragAndDropTarget
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.aspectRatio
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.offset
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyListState
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.grid.GridCells
import androidx.compose.foundation.lazy.grid.GridItemSpan
import androidx.compose.foundation.lazy.grid.LazyGridState
import androidx.compose.foundation.lazy.grid.LazyVerticalGrid
import androidx.compose.foundation.lazy.grid.items
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Icon
import androidx.compose.material3.Text
import androidx.compose.material3.pulltorefresh.PullToRefreshBox
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshotFlow
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draganddrop.mimeTypes
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.hapticfeedback.HapticFeedbackType
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.layout.layout
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalHapticFeedback
import androidx.compose.ui.platform.LocalSoftwareKeyboardController
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.lifecycle.viewmodel.compose.viewModel
import coil3.compose.AsyncImage
import io.github.xattribution.burrow.AppGraph
import io.github.xattribution.burrow.core.FileChange
import io.github.xattribution.burrow.core.Entry
import io.github.xattribution.burrow.core.Listing
import io.github.xattribution.burrow.core.SearchResult
import io.github.xattribution.burrow.data.Link
import io.github.xattribution.burrow.data.Place
import io.github.xattribution.burrow.graph
import io.github.xattribution.burrow.media.ThumbFetcher
import io.github.xattribution.burrow.ui.common.Load
import io.github.xattribution.burrow.ui.files.DragDrop
import io.github.xattribution.burrow.ui.files.FilesViewModel
import io.github.xattribution.burrow.ui.files.deleteNote
import io.github.xattribution.burrow.ui.files.rememberPhoneAccessRequest
import io.github.xattribution.burrow.ui.files.sendFiles
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.collectLatest
import kotlinx.coroutines.flow.filterNotNull

@Composable
fun SearchField(modifier: Modifier) {
    val shell = LocalShell.current
    BackHandler(shell.query.isNotEmpty() && shell.panes().isEmpty()) { shell.query = "" }
    Search(shell.query, { shell.query = it }, "Search all devices", modifier)
}

@Composable
fun FilesPage() {
    val shell = LocalShell.current
    val g = LocalContext.current.graph
    val places by g.places.list.collectAsState()
    val at = shell.place
    // a device that left the account, or a pairing that ended
    LaunchedEffect(at, places) { if (at != null && places.none { it.id == at }) shell.place = null }
    when {
        shell.query.isNotBlank() -> SearchPage(places)
        at == null -> HomePage(places)
        else -> FolderPage(at)
    }
}

/** The margin of a sheet: wider where it has round corners. Lines bring 10 of it themselves, for their chosen fill. */
val edge: Dp @Composable get() = if (LocalRoom.current.rail) 24.dp else 16.dp
val lineEdge: Dp @Composable get() = edge - 10.dp

fun placeIcon(p: Place): ImageVector = when (p) {
    is Place.Device -> Ic.device(p.device.kind)
    is Place.Phone -> if (p.removable) Ic.drive else Ic.phone
    is Place.Folder -> Ic.files
    else -> Ic.nas
}

// ---- all devices ----

@Composable
private fun HomePage(places: List<Place>) {
    val ctx = LocalContext.current
    val g = ctx.graph
    val shell = LocalShell.current
    val sources = remember(places) { g.net.sources() }
    val on = sources.filter { (it as? Place.Device)?.device?.asleep != true }
    val roots by g.net.roots.collectAsState()
    val account by g.account.state.collectAsState()
    var recent by remember { mutableStateOf(g.net.latest) }
    var favorites by remember { mutableStateOf(g.net.favorites) }
    var again by remember { mutableStateOf(0) }
    var pulled by remember { mutableStateOf(false) }
    var allowed by remember { mutableStateOf(g.phoneAccess()) }
    val allow = rememberPhoneAccessRequest { allowed = it; if (it) g.places.refreshVolumes() }
    LaunchedEffect(on.map { it.id }, again) {
        coroutineScope {
            // one that didn't answer is asked again without a word: the way to it may just be opening
            on.forEach { p -> launch { g.net.root(p.id); while (g.net.roots.value[p.id] is Load.Failed) { delay(6000); g.net.root(p.id) } } }
            launch {
                val since = System.currentTimeMillis() / 1000 - 30 * 86400
                val got = g.net.each(on) { _, api -> api.changes(since, "added", limit = 40) }
                if (on.isEmpty() || got.any { it.second != null }) recent = got.flatMap { (p, cs) -> cs.orEmpty().filter { !it.dir }.map { p.id to it } }.sortedByDescending { it.second.ts }.take(8).also { g.net.latest = it }
                else if (recent == null) recent = emptyList()
                pulled = false
            }
            launch { favorites = g.net.each(on) { _, api -> api.favorites() }.flatMap { (p, es) -> es.orEmpty().map { p.id to it } }.also { g.net.favorites = it } }
        }
    }
    val two = LocalRoom.current.rail
    PullToRefreshBox(pulled, { pulled = true; again++ }, Modifier.fillMaxSize()) {
        LazyColumn(Modifier.fillMaxSize(), contentPadding = PaddingValues(bottom = 28.dp)) {
            item { Column(Modifier.padding(horizontal = edge).padding(top = if (two) 18.dp else 8.dp)) { Asks(); Top("Files", if (two) Modifier.offset(y = (-6).dp) else Modifier) { NewButton(kind = if (LocalRoom.current.two && shell.panes().isNotEmpty()) Btn.PLAIN else Btn.PRIMARY) } } }
            val news = recent
            if (sources.isNotEmpty() && (news == null || news.isNotEmpty())) {
                item { Head("Latest", Modifier.padding(horizontal = edge)) }
                item {
                    LazyRow(contentPadding = PaddingValues(horizontal = edge, vertical = 10.dp), horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                        if (news == null) items(List(4) { it }) { Column(Modifier.width(136.dp)) { Box(Modifier.fillMaxWidth().aspectRatio(4 / 3f).clip(Round.fill).background(look.fill)); Text("", Modifier.padding(top = 8.dp)); Note("") } }
                        else items(news, key = { it.first + it.second.id }) { (p, c) ->
                            val e = c.entry()
                            Column(Modifier.width(if (two) 168.dp else 136.dp).clip(Round.fill).clickable(role = Role.Button) { shell.open(FilePane(p, e)) }) {
                                Pic(p, e, Modifier.fillMaxWidth().aspectRatio(4 / 3f), 34.dp)
                                Text(e.name, Modifier.padding(start = 2.dp, top = 8.dp), maxLines = 1, overflow = TextOverflow.Ellipsis)
                                Note(ago(ctx, c.ts), Modifier.padding(start = 2.dp), lines = 1)
                            }
                        }
                    }
                }
            }
            if (favorites.isNotEmpty()) {
                item { Head("Favorites", Modifier.padding(horizontal = edge).padding(top = 18.dp, bottom = 4.dp)) }
                item { Cells(favorites) { (p, e) -> Root(p, e, { if (e.dir) shell.folder(p, e.path) else shell.open(FilePane(p, e)) }) } }
            }
            items(sources, key = { it.id }) { p -> DeviceFolders(p, roots[p.id]) { again++ } }
            if (sources.isEmpty()) item {
                Empty(if (account.devices.any { !it.isThis && it.kind !in setOf("android", "ios") }) "No shared folders yet" else "No computers yet", null, "Add device", Ic.devices) { shell.go(Dest.DEVICES); shell.open(AddPane()) }
            }
            item { Head("On this phone", Modifier.padding(horizontal = edge).padding(top = 26.dp, bottom = 4.dp)) }
            item {
                val here = places.filter { it is Place.Phone || it is Place.Smb || it is Place.Folder || it is Place.Peer }.filter { allowed || it !is Place.Phone || it.removable }
                Cells(here.map<Place, Any> { it } + (if (allowed) emptyList() else listOf(Unit)) + 0) { x ->
                    when (x) {
                        is Place -> Line(x.name, lead = { LeadIcon(placeIcon(x)) }, go = !two, lines = 1, onClick = { shell.folder(x.id) })
                        is Unit -> Line("Files on this phone", lead = { LeadIcon(Ic.phone) }, end = { Text("Allow", style = Type.mBold, color = look.accentInk) }, onClick = allow)
                        else -> Line("Add connection", lead = { LeadIcon(Ic.plus) }, onClick = { shell.open(ConnectPane()) })
                    }
                }
            }
        }
    }
}

fun FileChange.entry() = Entry(path, name, dir, size, ts, kindOf(name), name.substringAfterLast('.', "").lowercase())

private val kinds = mapOf(
    "image" to "jpg jpeg png gif webp bmp heic heif avif tif tiff svg dng raw cr2 nef arw", "video" to "mp4 mov mkv avi webm m4v mts ts wmv", "audio" to "mp3 flac wav ogg m4a aac opus wma",
    "doc" to "pdf doc docx odt txt md rtf xls xlsx ods csv ppt pptx odp epub", "archive" to "zip 7z rar tar gz xz bz2 iso", "code" to "js ts go py kt java c cpp h rs sh json yaml yml xml html css", "3d" to "stl obj 3mf step stp gltf glb",
).flatMap { (k, v) -> v.split(' ').map { it to k } }.toMap()
fun kindOf(name: String) = kinds[name.substringAfterLast('.', "").lowercase()] ?: "other"

/** Side by side where there is room, else below each other. */
@Composable
private fun <T> Cells(items: List<T>, cell: @Composable (T) -> Unit) {
    val rail = LocalRoom.current.rail
    BoxWithConstraints(Modifier.padding(horizontal = lineEdge)) {
        val n = if (!rail) 1 else if (maxWidth < 560.dp) 2 else if (maxWidth < 1000.dp) 3 else 4
        Column {
            for (row in items.chunked(n)) Row { for (x in row) Box(Modifier.weight(1f)) { cell(x) }; repeat(n - row.size) { Spacer(Modifier.weight(1f)) } }
        }
    }
}

@Composable
private fun Root(place: String, e: Entry, onClick: () -> Unit) = Line(
    e.name, lead = { if (e.dir) Box(Modifier.size(38.dp), contentAlignment = Alignment.Center) { FolderIcon(34.dp) } else Pic(place, e, Modifier.size(38.dp), 24.dp) }, go = !LocalRoom.current.rail, min = 48.dp, lines = 1, onClick = onClick,
)

@Composable
private fun DeviceFolders(p: Place, state: Load<Listing>?, retry: () -> Unit) {
    val ctx = LocalContext.current
    val shell = LocalShell.current
    val d = (p as? Place.Device)?.device
    val off = d?.asleep == true
    Column(Modifier.padding(top = 26.dp)) {
        Row(Modifier.padding(horizontal = lineEdge).clip(Round.fill).clickable(role = Role.Button) { shell.folder(p.id) }.heightIn(min = 44.dp).padding(horizontal = 10.dp), verticalAlignment = Alignment.CenterVertically) {
            Icon(placeIcon(p), null, Modifier.size(20.dp), tint = look.ink2)
            Text(p.name, Modifier.weight(1f, fill = false).padding(horizontal = 10.dp).semantics { heading() }, style = Type.mBold, color = if (off) look.ink2 else look.ink, maxLines = 1, overflow = TextOverflow.Ellipsis)
            val free = d?.presence?.free ?: 0
            Note(if (off) linkWords(d, Link.Unknown, ctx) else if (free > 0) "${size(free)} free" else "", lines = 1)
        }
        val l = (state as? Load.Ready)?.value
        when {
            off -> {}
            l != null && l.entries.isEmpty() -> Note("No folders are shared on ${p.name}", Modifier.padding(horizontal = edge, vertical = 8.dp))
            l != null -> Cells(l.entries) { e -> Root(p.id, e) { shell.folder(p.id, e.path) } }
            state is Load.Failed -> Row(Modifier.padding(horizontal = edge), verticalAlignment = Alignment.CenterVertically) { Note(state.message, Modifier.weight(1f)); Button("Try again", retry) }
            else -> Column(Modifier.padding(horizontal = lineEdge)) { Ghosts(((d?.presence?.folders ?: 3) + (if (LocalRoom.current.rail) 2 else 0)) / (if (LocalRoom.current.rail) 3 else 1), height = 54.dp) }
        }
    }
}

// ---- New ----

/** What can be added, wherever one is. [here]: the folder that is open. */
@Composable
fun NewButton(here: Spot? = null, writable: Boolean = true, kind: Btn = Btn.PRIMARY) {
    val ctx = LocalContext.current
    val g = ctx.graph
    val shell = LocalShell.current
    val menu = rememberMenu()
    val manager = g.account.state.collectAsState().value.manager
    val pick = rememberLauncherForActivityResult(ActivityResultContracts.OpenMultipleDocuments()) { uris: List<Uri> ->
        if (uris.isEmpty()) return@rememberLauncherForActivityResult
        for (u in uris) runCatching { ctx.contentResolver.takePersistableUriPermission(u, Intent.FLAG_GRANT_READ_URI_PERMISSION) }
        val send = { to: Spot ->
            uris.forEach { g.transfers.upload(it, to.path, place = to.place) }
            shell.say("Uploading ${plural(uris.size, "file")} to ${to.path.base().ifEmpty { g.places.nameOf(to.place) }}", "Show") { shell.go(Dest.TRANSFERS) }
        }
        if (here != null && writable) send(here) else shell.open(ChoosePane("Upload to", "Upload to", g.net.usedLast().firstOrNull()) { g.net.used(it); send(it) })
    }
    var naming by remember { mutableStateOf<Spot?>(null) }
    Box {
        Button("New", { menu.open = true }, kind = kind, icon = Ic.plus)
        Menu(menu) {
            Item("Upload files", Ic.upload) { pick.launch(arrayOf("*/*")) }
            Item("New folder", Ic.newfolder) { if (here != null && writable) naming = here else shell.open(NewFolderPane(g.net.usedLast().firstOrNull())) }
            val takes = here == null || g.places.conn(here.place) != null
            if (takes) { Rule(); Item("Receive files", Ic.inbox) { shell.open(ReceivePane(here?.takeIf { writable && it.path.isNotEmpty() } ?: g.net.usedLast().firstOrNull())) } }
            if (here == null && g.connectUrl.isNotEmpty() && manager) { Rule(); Item("Add device", Ic.devices) { shell.go(Dest.DEVICES); shell.open(AddPane()) } }
        }
    }
    naming?.let { at -> NameAsk("New folder", "Create", onClose = { naming = null }) { n -> makeFolder(g, at, n) } }
}

/** A new folder, from where no folder is open. */
class NewFolderPane(at: Spot?) : Pane("New folder") {
    private var to by mutableStateOf(at)
    private var name by mutableStateOf("")

    @Composable
    override fun Body() {
        val g = LocalContext.current.graph
        val shell = LocalShell.current
        val run = rememberRun()
        Form(foot = {
            Button("Create", {
                val at = to
                if (at == null) run.error = "Choose where it goes first."
                else run.go(g.places.nameOf(at.place)) {
                    makeFolder(g, at, name.trim())?.let { throw IllegalStateException(it) }
                    g.net.used(at)
                    shell.close(this)
                    shell.folder(at.place, join(at.path, name.trim()))
                }
            }, kind = Btn.PRIMARY, big = true, enabled = name.isNotBlank(), busy = run.busy)
        }) {
            Field(name, { name = it; run.error = null }, label = "Name", example = "Photos 2027")
            FolderField(to, "Save in") { to = it }
            Trouble(run.error, Modifier.padding(top = 14.dp))
        }
    }
}

suspend fun makeFolder(g: AppGraph, at: Spot, name: String): String? = try {
    g.places.fs(at.place).mkdir(join(at.path, name))
    g.transfers.landed.tryEmit(at.place to at.path)
    null
} catch (e: Exception) {
    if (e is CancellationException) throw e
    said(e, g.places.nameOf(at.place))
}

// ---- a folder ----

enum class SortBy(val label: String) { NAME("Name"), DATE("Date"), SIZE("Size") }

@Composable
fun FolderPage(placeId: String) {
    val g = LocalContext.current.graph
    val shell = LocalShell.current
    val vm: FilesViewModel = viewModel(key = "net:$placeId") { FilesViewModel(g.places.fs(placeId)).also { it.asChosen(g) } }
    LaunchedEffect(shell.wanted) { shell.wanted?.let { w -> if (w != vm.shown.value.path || vm.loading.value.let { it != null && it != w }) vm.open(w); shell.wanted = null } }
    FolderList(vm, placeId, active = shell.panes(Dest.FILES).none { it is BesidePane }, onUp = { shell.place = null })
}

/** List or grid, as it was chosen last; until then a folder of pictures decides for itself. */
private fun FilesViewModel.asChosen(g: AppGraph) {
    val prefs = g.app.getSharedPreferences("files", Context.MODE_PRIVATE)
    if (!prefs.contains("grid")) return
    viewChosen = true
    grid.value = prefs.getBoolean("grid", false)
}

/** Another folder on the second sheet, to drag files between the two. */
class BesidePane(val spot: Spot) : Pane("") {
    @Composable
    override fun Body() {
        val g = LocalContext.current.graph
        val shell = LocalShell.current
        val vm: FilesViewModel = viewModel(key = "beside:${spot.place}") { FilesViewModel(g.places.fs(spot.place)).also { it.asChosen(g) } }
        LaunchedEffect(Unit) { vm.open(spot.path) }
        FolderList(vm, spot.place, active = true, beside = true) { shell.close(this) }
    }
}

@Composable
private fun FolderList(vm: FilesViewModel, placeId: String, active: Boolean, beside: Boolean = false, onUp: () -> Unit) {
    val ctx = LocalContext.current
    val g = ctx.graph
    val shell = LocalShell.current
    val scope = rememberCoroutineScope()
    val haptic = LocalHapticFeedback.current
    val places by g.places.list.collectAsState()
    val place = places.firstOrNull { it.id == placeId }
    val shown by vm.shown.collectAsState()
    val loading by vm.loading.collectAsState()
    val grid by vm.grid.collectAsState()
    val picked by vm.picked.collectAsState()
    val needsAccess by vm.needsAccess.collectAsState()
    val allow = rememberPhoneAccessRequest { if (it) vm.refresh() }
    var picking by rememberSaveable(vm) { mutableStateOf(false) }
    val prefs = remember { ctx.getSharedPreferences("files", Context.MODE_PRIVATE) }
    var sort by remember { mutableStateOf(SortBy.entries.firstOrNull { it.name == prefs.getString("sort", null) } ?: SortBy.NAME) }
    var down by remember { mutableStateOf(prefs.getBoolean("sort-down", false)) }
    val listing = shown.listing
    // a folder that is being opened for the first time shows its name and the shape of its list
    val path = if (listing == null) loading ?: shown.path else shown.path
    val writable = listing?.canWrite == true
    val isBurrow = vm.fs.isBurrow
    val dd = remember(placeId, vm) { DragDrop(ctx, scope, vm, placeId) { haptic.performHapticFeedback(HapticFeedbackType.LongPress) } }
    val entries = remember(listing, sort, down) {
        val by: Comparator<Entry> = when (sort) { SortBy.NAME -> compareBy(NATURAL) { it.name }; SortBy.DATE -> compareByDescending<Entry> { it.mtime }.thenBy(NATURAL) { it.name }; SortBy.SIZE -> compareByDescending<Entry> { it.size }.thenBy(NATURAL) { it.name } }
        listing?.entries.orEmpty().sortedWith(compareByDescending<Entry> { it.dir }.then(if (down) by.reversed() else by))
    }
    // a Burrow's first level are its libraries: they don't move, and aren't ticked
    val pickable = path.isNotEmpty() || !isBurrow

    LaunchedEffect(vm) { vm.message.filterNotNull().collectLatest { vm.message.value = null; shell.say(it.replace('\'', '’')) } }
    // back from a file that lay over it: what was done there shows
    LaunchedEffect(vm) { if (vm.shown.value.listing != null && vm.loading.value == null) vm.refresh() }
    LaunchedEffect(vm) { g.transfers.landed.collect { (p, dir) -> if (p == placeId) vm.changed(dir) } }
    BackHandler(active && shell.panes().let { it.isEmpty() || beside || it.none { p -> p !is BesidePane } } && !picking) { if (!vm.up()) onUp() }
    BackHandler(picking) { picking = false; vm.picked.value = emptySet() }
    // another folder: nothing in it is ticked
    var ticked by rememberSaveable(vm) { mutableStateOf(path) }
    LaunchedEffect(path) { if (ticked != path) { ticked = path; picking = false; vm.picked.value = emptySet() } }
    val chosen = entries.filter { it.path in picked }
    val stop = { picking = false; vm.picked.value = emptySet() }
    if (picking && !beside) {
        shell.picking = { PickBar(vm, placeId, place, chosen, all = { vm.picked.value = entries.map { it.path }.toSet() }, onDone = stop) }
        DisposableEffect(Unit) { onDispose { shell.picking = null } }
    } else LaunchedEffect(picking) { if (!beside) shell.picking = null }

    val open: (Entry) -> Unit = { e -> if (picking) vm.pick(e.path) else if (e.dir) vm.open(e.path) else shell.open(FilePane(placeId, e)) }
    val hold: (Entry) -> Unit = { e -> if (pickable) { picking = true; vm.pick(e.path) } }
    val seeing = (shell.panes().lastOrNull() as? FilePane)?.takeIf { it.place == placeId }?.entry?.path
    val here = Spot(placeId, path)
    val drops = writable && pickable

    val head = @Composable {
        Column(Modifier.padding(horizontal = edge).padding(top = 6.dp, bottom = 8.dp)) {
            Crumbs(placeId, path, dd, beside, onUp) { vm.open(it) }
            Title(path.base().ifEmpty { place?.name.orEmpty() }, Modifier.padding(bottom = 8.dp))
            Row(Modifier.fillMaxWidth().heightIn(min = 46.dp), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                if (!picking && (listing != null || shown.error == null)) {
                    val menu = rememberMenu()
                    Box {
                        IconBtn(Ic.sort, "Sort by ${sort.label.lowercase()}", { menu.open = true }, filled = true)
                        Menu(menu) {
                            for (s in SortBy.entries) Item(s.label, null, on = s == sort) { if (s == sort) down = !down else { sort = s; down = false }; prefs.edit().putString("sort", sort.name).putBoolean("sort-down", down).apply() }
                            Rule()
                            Item(when (sort) { SortBy.NAME -> "Z to A"; SortBy.DATE -> "Oldest first"; SortBy.SIZE -> "Smallest first" }, null, on = down) { down = !down; prefs.edit().putBoolean("sort-down", down).apply() }
                        }
                    }
                    Spacer(Modifier.weight(1f))
                    if (beside) IconBtn(Ic.x, "Close this folder", onUp)
                    Segments(listOf(false to "List", true to "Grid"), grid, { vm.viewChosen = true; vm.grid.value = it; prefs.edit().putBoolean("grid", it).apply() }, stretch = false, icons = { if (it) Ic.grid else Ic.list })
                    if (pickable && !beside) IconBtn(Ic.check, "Select", { picking = true }, filled = true, enabled = entries.isNotEmpty())
                    if (!beside) NewButton(here, drops, if (LocalRoom.current.two && shell.panes().isNotEmpty()) Btn.PLAIN else Btn.PRIMARY)
                }
            }
        }
    }
    Column(
        Modifier.fillMaxSize().dragAndDropTarget({ it.mimeTypes().isNotEmpty() }, remember(path, drops) { dd.target(path, enabled = drops, why = if (drops || listing == null) null else if (path.isEmpty() && isBurrow) "Drop it on a folder" else "${path.base()} is read-only") })
            .let { if (dd.over == path && drops) it.border(2.dp, look.accent, Round.sheet) else it },
    ) {
        dd.hint?.let { LaunchedEffect(it, dd.denied) { shell.say(it) } }
        var pulled by remember { mutableStateOf(false) }
        LaunchedEffect(loading) { if (loading == null) pulled = false }
        PullToRefreshBox(pulled && loading != null, { pulled = true; vm.refresh() }, Modifier.weight(1f)) {
            when {
                listing == null && shown.error == null -> Column { head(); Column(Modifier.padding(horizontal = lineEdge)) { Ghosts(8, 40.dp) } }
                listing == null -> Column {
                    head()
                    val d = (place as? Place.Device)?.device
                    when {
                        needsAccess -> Empty("Netspline can’t open this phone’s files yet", null, "Allow", Ic.phone) { allow() }
                        d?.asleep == true -> Empty("${d.name} is offline", if (d.lastSeen > 0) "Last seen ${whenAt(ctx, d.lastSeen)}." else null, "Try again", Ic.device(d.kind)) { vm.refresh() }
                        else -> Empty("This folder couldn’t be opened", shown.error?.replace('\'', '’'), "Try again") { vm.refresh() }
                    }
                }
                else -> {
                    val at = remember(path, vm) { vm.scrollOf(path) }
                    val rows = remember(path, vm) { LazyListState(at.first, at.second) }
                    val cells = remember(path, vm) { LazyGridState(at.first, at.second) }
                    LaunchedEffect(path, grid) {
                        snapshotFlow { if (grid) cells.firstVisibleItemIndex to cells.firstVisibleItemScrollOffset else rows.firstVisibleItemIndex to rows.firstVisibleItemScrollOffset }.collect { (i, o) -> vm.keepScroll(path, i, o) }
                    }
                    val foot = listing.note?.replace('\'', '’')
                    val empty = @Composable { Empty(if (listing.skipped > 0) "Nothing to show here" else if (path.isEmpty() && isBurrow) "No folders are shared here" else "This folder is empty") }
                    if (grid) LazyVerticalGrid(GridCells.Adaptive(if (LocalRoom.current.rail) 160.dp else 150.dp), Modifier.fillMaxSize(), cells, contentPadding = PaddingValues(start = edge, end = edge, bottom = 24.dp), horizontalArrangement = Arrangement.spacedBy(12.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                        item(span = { GridItemSpan(maxLineSpan) }) { Box(Modifier.outset(edge)) { head() } }
                        if (entries.isEmpty()) item(span = { GridItemSpan(maxLineSpan) }) { empty() }
                        items(entries, key = { it.path }) { e -> GridCell(vm, placeId, e, e.path in picked, picking, e.path == seeing || e.path == loading, dd, chosen, { open(e) }, { hold(e) }) }
                        if (foot != null) item(span = { GridItemSpan(maxLineSpan) }) { Note(foot, Modifier.padding(vertical = 12.dp)) }
                    } else LazyColumn(Modifier.fillMaxSize(), rows, contentPadding = PaddingValues(bottom = 24.dp)) {
                        item { head() }
                        if (entries.isEmpty()) item { empty() }
                        items(entries, key = { it.path }) { e -> FileRow(vm, placeId, e, e.path in picked, picking, e.path == seeing || e.path == loading, dd, chosen, { open(e) }, { hold(e) }) }
                        if (foot != null) item { Note(foot, Modifier.padding(horizontal = edge, vertical = 12.dp)) }
                    }
                }
            }
        }
    }
}

private val NATURAL = Comparator<String> { a, b ->
    // "2" before "10", and no difference between upper and lower case
    var i = 0
    var j = 0
    var r = 0
    while (r == 0 && i < a.length && j < b.length) {
        if (a[i].isDigit() && b[j].isDigit()) {
            val x = a.drop(i).takeWhile { it.isDigit() }
            val y = b.drop(j).takeWhile { it.isDigit() }
            r = x.trimStart('0').length.compareTo(y.trimStart('0').length).let { if (it != 0) it else x.trimStart('0').compareTo(y.trimStart('0')) }
            i += x.length
            j += y.length
        } else {
            r = a[i].lowercaseChar().compareTo(b[j].lowercaseChar())
            i++
            j++
        }
    }
    if (r != 0) r else (a.length - i).compareTo(b.length - j).let { if (it != 0) it else a.compareTo(b) }
}

/** Undoes the margin its parent gives everything. */
private fun Modifier.outset(by: Dp) = layout { m, c ->
    val x = by.roundToPx()
    val p = m.measure(c.copy(maxWidth = c.maxWidth + 2 * x, minWidth = 0))
    layout(c.maxWidth, p.height) { p.place(-x, 0) }
}

@Composable
private fun Crumbs(placeId: String, path: String, dd: DragDrop, beside: Boolean, onHome: () -> Unit, onOpen: (String) -> Unit) {
    val g = LocalContext.current.graph
    val up = path.parent()
    val ways = buildList {
        if (!beside) add("Files" to null)
        if (path.isNotEmpty()) add(g.places.nameOf(placeId) to "")
        val segs = up.split('/').filter { it.isNotEmpty() }
        segs.forEachIndexed { i, s -> add(s to segs.take(i + 1).joinToString("/")) }
    }
    if (ways.isEmpty()) return
    val scroll = rememberScrollState()
    LaunchedEffect(path, scroll.maxValue) { scroll.scrollTo(scroll.maxValue) }
    Row(Modifier.fillMaxWidth().offset(x = (-10).dp), verticalAlignment = Alignment.CenterVertically) {
        IconBtn(Ic.back, "Up one folder", { if (path.isEmpty()) onHome() else onOpen(up) }, tint = look.ink2)
        Row(Modifier.horizontalScroll(scroll), verticalAlignment = Alignment.CenterVertically) {
            ways.forEachIndexed { i, (name, to) ->
                if (i > 0) Note("/", Modifier.padding(horizontal = 1.dp))
                val lit = to != null && dd.over == to
                Text(
                    name, maxLines = 1, style = Type.s, color = if (lit) look.onAccent else look.ink2,
                    modifier = Modifier.clip(Round.small).background(if (lit) look.accent else Color.Transparent).clickable(role = Role.Button) { if (to == null) onHome() else onOpen(to) }
                        .let { m -> if (to.isNullOrEmpty()) m else m.dragAndDropTarget({ it.mimeTypes().isNotEmpty() }, remember(to) { dd.target(to) }) }.padding(horizontal = 6.dp, vertical = 12.dp),
                )
            }
        }
    }
}

/** A picture of the file where there is one, else the quiet icon of its kind. */
@Composable
fun Pic(place: String, e: Entry, modifier: Modifier, icon: Dp, dim: Boolean = false) {
    var bad by remember(e.path) { mutableStateOf(false) }
    val picture = !e.dir && !bad && (e.kind == "image" || e.kind == "video" && (place == Place.PHONE || place.startsWith("vol-")))
    Box(modifier.clip(Round.small).background(if (picture || icon > 26.dp) look.fill else Color.Transparent), contentAlignment = Alignment.Center) {
        when {
            picture -> AsyncImage(ThumbFetcher.Thumb(e.path, e.mtime, place), null, Modifier.fillMaxSize(), contentScale = ContentScale.Crop, onError = { bad = true })
            e.dir -> FolderIcon(icon * 1.3f, dim)
            else -> Column(horizontalAlignment = Alignment.CenterHorizontally) {
                Icon(Ic.kind(e.kind), null, Modifier.size(icon), tint = look.ink2)
                if (icon > 32.dp && e.ext.isNotEmpty()) Note(e.ext.lowercase(), Modifier.padding(top = 4.dp), lines = 1)
            }
        }
    }
}

@Composable
private fun Modifier.dragged(e: Entry, dd: DragDrop, picked: List<Entry>): Modifier {
    if (!e.path.contains('/') && dd.isBurrow) return if (!e.dir) this else dragAndDropTarget({ it.mimeTypes().isNotEmpty() }, remember(e.path) { dd.target(e.path) })
    return alpha(if (dd.lifted == e.path) .45f else 1f).dragAndDropSource { _ -> dd.transfer(e, picked) }
        .let { m -> if (e.dir) m.dragAndDropTarget({ it.mimeTypes().isNotEmpty() }, remember(e.path) { dd.target(e.path) }) else m }
}

@Composable
private fun Tick(on: Boolean) = Box(Modifier.size(22.dp).clip(Round.full).background(if (on) look.accent else Color.Transparent).border(1.5.dp, if (on) look.accent else look.ink2, Round.full), contentAlignment = Alignment.Center) {
    if (on) Icon(Ic.check, null, Modifier.size(15.dp), tint = look.onAccent)
}

@Composable
private fun FileRow(vm: FilesViewModel, place: String, e: Entry, on: Boolean, picking: Boolean, seen: Boolean, dd: DragDrop, picked: List<Entry>, onOpen: () -> Unit, onHold: () -> Unit) {
    val k = look
    val lit = dd.over == e.path
    val ink = if (lit) k.onAccent else k.ink
    Row(
        Modifier.padding(horizontal = lineEdge).dragged(e, dd, picked).fillMaxWidth().clip(Round.fill).background(if (lit) k.accent else if (on || seen) k.fill2 else Color.Transparent)
            .combinedClickable(onClick = onOpen, onLongClick = onHold, onLongClickLabel = "Select").semantics { if (picking) selected = on }.heightIn(min = 60.dp).padding(start = 10.dp, end = 2.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        if (picking) { Tick(on); Spacer(Modifier.width(12.dp)) }
        Pic(place, e, Modifier.size(40.dp), 25.dp)
        Column(Modifier.weight(1f).padding(start = 12.dp, end = 6.dp)) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Text(e.name, Modifier.weight(1f, fill = false), color = ink, maxLines = 1, overflow = TextOverflow.Ellipsis)
                if (e.shared > 0) Icon(Ic.link, "Has a link", Modifier.padding(start = 8.dp).size(15.dp), tint = if (lit) ink else k.ink2)
            }
            val quiet = if (lit) ink else if (on || seen) k.ink else k.ink2
            Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween) { Note(whenShort(LocalContext.current, e.mtime), color = quiet); if (!e.dir) Note(size(e.size), color = quiet) }
        }
        if (picking) Spacer(Modifier.width(12.dp)) else FileMenu(place, e, vm)
    }
}

@Composable
private fun GridCell(vm: FilesViewModel, place: String, e: Entry, on: Boolean, picking: Boolean, seen: Boolean, dd: DragDrop, picked: List<Entry>, onOpen: () -> Unit, onHold: () -> Unit) {
    val k = look
    val ring = dd.over == e.path || on || seen
    Column(Modifier.dragged(e, dd, picked).clip(Round.fill).combinedClickable(onClick = onOpen, onLongClick = onHold, onLongClickLabel = "Select").semantics { if (picking) selected = on }) {
        Box {
            Pic(place, e, Modifier.fillMaxWidth().aspectRatio(4 / 2.8f).clip(Round.fill).let { if (ring) it.border(3.dp, k.accent, Round.fill) else it }, 40.dp)
            if (picking) Box(Modifier.padding(10.dp).clip(Round.full).background(k.surface)) { Tick(on) }
        }
        Row(Modifier.heightIn(min = 44.dp).padding(start = 2.dp), verticalAlignment = Alignment.CenterVertically) {
            Text(e.name, Modifier.weight(1f), maxLines = 1, overflow = TextOverflow.Ellipsis)
            if (!picking) FileMenu(place, e, vm)
        }
    }
}

/** What can be done with several at once, where the navigation was. */
@Composable
private fun PickBar(vm: FilesViewModel, placeId: String, place: Place?, items: List<Entry>, all: () -> Unit, onDone: () -> Unit) {
    val ctx = LocalContext.current
    val g = ctx.graph
    val shell = LocalShell.current
    val more = rememberMenu()
    var deleting by remember { mutableStateOf(false) }
    val writable = vm.shown.collectAsState().value.listing?.canWrite == true
    val away = place !is Place.Phone
    Row(Modifier.fillMaxWidth().heightIn(min = 64.dp).padding(horizontal = 6.dp), verticalAlignment = Alignment.CenterVertically) {
        IconBtn(Ic.x, "Stop selecting", onDone)
        Text(if (items.isEmpty()) "Select" else "${items.size} selected", Modifier.weight(1f).padding(start = 2.dp), style = Type.mBold, maxLines = 1)
        if (items.isEmpty()) { Button("Select all", all, Modifier.padding(end = 6.dp)); return@Row }
        val act = @Composable { icon: ImageVector, name: String, danger: Boolean, does: () -> Unit ->
            Column(Modifier.clip(Round.fill).clickable(role = Role.Button, onClick = does).heightIn(min = 52.dp).padding(horizontal = 9.dp, vertical = 5.dp), horizontalAlignment = Alignment.CenterHorizontally) {
                Icon(icon, null, Modifier.size(22.dp), tint = if (danger) look.bad else look.ink)
                Text(name, style = Type.sBold, color = if (danger) look.bad else look.ink, maxLines = 1)
            }
        }
        if (away && items.none { it.dir }) act(Ic.download, "Download", false) { items.forEach { g.transfers.download(it.path, it.size, placeId) }; shell.say("Downloading ${plural(items.size, "file")}", "Show") { shell.go(Dest.TRANSFERS) }; onDone() }
        if (writable) act(Ic.move, "Move", false) { shell.open(moveTo(g, shell, placeId, items, true, vm)); onDone() }
        if (writable) act(Ic.trash, "Delete", true) { deleting = true }
        Box {
            IconBtn(Ic.more, "More", { more.open = true })
            Menu(more) {
                Item("Select all", Ic.check, onClick = all)
                Item("Copy to", Ic.copy) { shell.open(moveTo(g, shell, placeId, items, false, vm)); onDone() }
                if (items.none { it.dir }) Item("Send", Ic.send) { runCatching { sendFiles(ctx, placeId, items) }.onFailure { shell.say(said(it)) } }
            }
        }
    }
    if (deleting) DeleteAsk(vm, placeId, items) { deleting = false; onDone() }
}

/** Where to: another folder of the same place moves at once, anything else goes through Transfers. */
fun moveTo(g: AppGraph, shell: Shell, from: String, items: List<Entry>, move: Boolean, vm: FilesViewModel?): Pane {
    val what = if (items.size == 1) items[0].name else "${items.size} items"
    val verb = if (move) "Move to" else "Copy to"
    return ChoosePane(verb, verb, Spot(from, items.first().path.parent()), anywhere = true, start = "$verb: $what", bad = { s -> s.place == from && items.all { !DragDrop.canMove(it.path, s.path, true) } }) { to ->
        g.net.used(to)
        val where = to.path.base().ifEmpty { g.places.nameOf(to.place) }
        if (move && to.place == from && vm != null) vm.act("Moved $what to $where") { fs -> items.filter { DragDrop.canMove(it.path, to.path, true) }.forEach { fs.move(it.path, join(to.path, it.name)) }; g.transfers.landed.tryEmit(from to to.path) }
        else {
            items.forEach { g.transfers.copy(from, it, to.place, to.path, move) }
            shell.say("${if (move) "Moving" else "Copying"} $what to $where", "Show") { shell.go(Dest.TRANSFERS) }
        }
    }
}

@Composable
fun DeleteAsk(vm: FilesViewModel, placeId: String, items: List<Entry>, onClose: () -> Unit) {
    val g = LocalContext.current.graph
    val shell = LocalShell.current
    val what = if (items.size == 1) items[0].name else "${items.size} items"
    val place = g.places.get(placeId)
    val conn = g.places.conn(placeId)
    val go = {
        val gone = mutableListOf<String>()
        vm.act { fs ->
            if (conn == null) items.forEach { fs.delete(it.path) }
            else {
                // as fs.delete does, but keeping what it takes to put them back
                for (e in items) g.outbox.changing(placeId, e.path) {
                    val r = conn.use { api -> api.delete(listOf(e.path)) }.first()
                    if (!r.ok) throw IllegalStateException(r.error.ifEmpty { "${e.name} couldn’t be deleted." })
                    g.outbox.deleted(placeId, e.path)
                    gone += r.trashId
                }
            }
            shell.say("Deleted $what", if (conn != null && gone.all { it.isNotEmpty() }) "Undo" else null) { vm.act("$what ${if (items.size == 1) "is" else "are"} back") { conn!!.use { api -> gone.forEach { id -> api.restore(id) } } } }
        }
    }
    // what can be undone isn't asked about
    if (conn != null) LaunchedEffect(Unit) { go(); onClose() }
    else Confirm("Delete $what?", deleteNote(place, items.size > 1).replace('\'', '’'), "Delete", onClose) { go() }
}

// ---- search ----

private class Hits(val place: Place, val result: SearchResult?)

@Composable
private fun SearchPage(places: List<Place>) {
    val ctx = LocalContext.current
    val g = ctx.graph
    val shell = LocalShell.current
    val keyboard = LocalSoftwareKeyboardController.current
    val q = shell.query.trim()
    var kind by rememberSaveable { mutableStateOf("") }
    // someone in a folder of this phone or on a share looks there, since those aren't asked otherwise
    val own = places.filter { it !is Place.All && (it !is Place.Home || g.device.current != null) }
    var where by remember { mutableStateOf(shell.place?.takeIf { g.places.conn(it) == null }.orEmpty()) }
    var time by rememberSaveable { mutableStateOf(0) }
    var hits by remember { mutableStateOf<List<Hits>?>(null) }
    LaunchedEffect(q, kind, where, places.map { it.id }) {
        delay(220)
        val from = if (where.isEmpty()) g.net.sources() else own.filter { it.id == where }
        val (burrows, others) = from.partition { g.places.conn(it.id) != null }
        val got = g.net.each(burrows) { _, api -> api.search(q, kind.ifEmpty { null }) }.map { (p, r) -> Hits(p, r) } +
            others.map { p -> Hits(p, try { SearchResult(g.places.fs(p.id).find("", q).filter { kind.isEmpty() || it.kind == kind }) } catch (e: Exception) { if (e is CancellationException) throw e; null }) }
        hits = got
    }
    val since = if (time == 0) 0 else System.currentTimeMillis() / 1000 - time * 86400L
    LazyColumn(Modifier.fillMaxSize(), contentPadding = PaddingValues(bottom = 24.dp)) {
        item {
            Column(Modifier.padding(horizontal = edge)) {
                Top("Search")
                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    Select(listOf("" to "Any kind", "image" to "Pictures", "video" to "Videos", "audio" to "Music", "doc" to "Documents", "archive" to "Archives", "code" to "Code", "3d" to "3D models"), kind, "Kind", Modifier.weight(1f)) { kind = it }
                    Select(listOf("" to "All devices") + own.map { it.id to it.name }, where, "Device", Modifier.weight(1.1f)) { where = it }
                    Select(listOf(0 to "Any time", 1 to "Last day", 7 to "Last 7 days", 30 to "Last 30 days", 365 to "Last year"), time, "Time", Modifier.weight(1f)) { time = it }
                }
            }
        }
        val all = hits
        if (all == null) item { Column(Modifier.padding(horizontal = lineEdge).padding(top = 24.dp)) { Ghosts(5) } }
        else {
            val some = all.map { h -> h to h.result?.entries.orEmpty().filter { it.mtime >= since } }.filter { it.second.isNotEmpty() }
            if (some.isEmpty()) item { Empty("Nothing found") }
            for ((h, es) in some) {
                item {
                    Row(Modifier.padding(horizontal = edge).padding(top = 22.dp, bottom = 4.dp), verticalAlignment = Alignment.CenterVertically) {
                        Icon(placeIcon(h.place), null, Modifier.size(20.dp), tint = look.ink2)
                        Head(h.place.name, Modifier.padding(horizontal = 10.dp))
                        Note(plural(maxOf(es.size, if (time == 0) h.result!!.total else 0), "result"))
                    }
                }
                items(es, key = { h.place.id + it.path }) { e ->
                    val go = { keyboard?.hide(); if (e.dir) shell.folder(h.place.id, e.path) else shell.open(FilePane(h.place.id, e)) }
                    Row(Modifier.padding(horizontal = lineEdge).fillMaxWidth().clip(Round.fill).clickable(role = Role.Button) { go() }.heightIn(min = 60.dp).padding(start = 10.dp, end = 2.dp), verticalAlignment = Alignment.CenterVertically) {
                        Pic(h.place.id, e, Modifier.size(40.dp), 25.dp)
                        Column(Modifier.weight(1f).padding(start = 12.dp, end = 8.dp)) {
                            Text(marked(e.name, q), maxLines = 1, overflow = TextOverflow.Ellipsis)
                            Note(e.path.parent().replace("/", " / "), lines = 1)
                        }
                        if (!e.dir) Note(size(e.size))
                        FileMenu(h.place.id, e, null)
                    }
                }
            }
            val away = all.filter { it.result == null }.map { it.place }
            if (away.isNotEmpty()) item { Column(Modifier.padding(horizontal = edge, vertical = 20.dp)) { away.forEach { Note("${it.name} ${if ((it as? Place.Device)?.device?.asleep == true) "is offline" else "didn’t answer"}, so its files aren’t searched.") } } }
        }
    }
}

private fun marked(name: String, q: String) = buildAnnotatedString {
    append(name)
    for (w in q.split(' ').filter { it.isNotEmpty() }) { val i = name.indexOf(w, ignoreCase = true); if (i >= 0) addStyle(SpanStyle(fontWeight = FontWeight.SemiBold), i, i + w.length) }
}
