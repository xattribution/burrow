@file:OptIn(ExperimentalMaterial3Api::class, ExperimentalMaterial3AdaptiveApi::class, ExperimentalFoundationApi::class)

package io.github.xattribution.burrow.ui.files

import android.content.Intent
import android.net.Uri
import androidx.activity.compose.BackHandler
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.background
import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.draganddrop.dragAndDropSource
import androidx.compose.foundation.draganddrop.dragAndDropTarget
import androidx.compose.foundation.border
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.hapticfeedback.HapticFeedbackType
import androidx.compose.ui.platform.LocalHapticFeedback
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.aspectRatio
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.grid.GridCells
import androidx.compose.foundation.lazy.grid.LazyVerticalGrid
import androidx.compose.foundation.lazy.grid.items
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.ArrowBack
import androidx.compose.material.icons.outlined.CreateNewFolder
import androidx.compose.material.icons.outlined.Folder
import androidx.compose.material.icons.outlined.GridView
import androidx.compose.material.icons.outlined.Link
import androidx.compose.material.icons.outlined.MoreVert
import androidx.compose.material.icons.outlined.Refresh
import androidx.compose.material.icons.outlined.Search
import androidx.compose.material.icons.outlined.SearchOff
import androidx.compose.material.icons.outlined.Star
import androidx.compose.material.icons.outlined.Upload
import androidx.compose.material.icons.outlined.ViewList
import androidx.compose.material.icons.outlined.WifiOff
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.AssistChip
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.ListItem
import androidx.compose.material3.ListItemDefaults
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Scaffold
import androidx.compose.material3.SnackbarHost
import androidx.compose.material3.SnackbarHostState
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TextField
import androidx.compose.material3.TextFieldDefaults
import androidx.compose.material3.TopAppBar
import androidx.compose.material3.LargeTopAppBar
import androidx.compose.material3.TopAppBarDefaults
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material.icons.filled.Folder
import androidx.compose.material.icons.filled.Home
import androidx.compose.material.icons.automirrored.outlined.KeyboardArrowRight
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.heightIn
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.input.nestedscroll.nestedScroll
import androidx.compose.ui.text.font.FontWeight
import io.github.xattribution.burrow.BuildConfig
import io.github.xattribution.burrow.ui.common.formatDate
import androidx.compose.material3.adaptive.ExperimentalMaterial3AdaptiveApi
import android.content.Context
import androidx.compose.animation.AnimatedContent
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.core.FastOutSlowInEasing
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.core.tween
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.scaleIn
import androidx.compose.animation.scaleOut
import androidx.compose.animation.slideInHorizontally
import androidx.compose.animation.slideOutHorizontally
import androidx.compose.animation.togetherWith
import androidx.compose.foundation.gestures.awaitEachGesture
import androidx.compose.foundation.gestures.awaitFirstDown
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.RowScope
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.wrapContentWidth
import androidx.compose.foundation.lazy.LazyListState
import androidx.compose.foundation.lazy.grid.LazyGridState
import androidx.compose.material.icons.outlined.Lock
import androidx.compose.material3.IconButtonDefaults
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.Surface
import androidx.compose.material3.VerticalDivider
import androidx.compose.material3.adaptive.currentWindowAdaptiveInfo
import androidx.compose.material3.adaptive.layout.calculatePaneScaffoldDirective
import androidx.compose.material3.pulltorefresh.PullToRefreshBox
import androidx.compose.runtime.SideEffect
import androidx.compose.runtime.snapshotFlow
import androidx.compose.ui.draw.clipToBounds
import androidx.compose.ui.input.pointer.PointerEventPass
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.semantics.clearAndSetSemantics
import kotlinx.coroutines.delay
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draganddrop.mimeTypes
import androidx.compose.ui.draw.clip
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.lifecycle.viewmodel.compose.viewModel
import coil3.compose.AsyncImage
import io.github.xattribution.burrow.core.Entry
import io.github.xattribution.burrow.data.Place
import io.github.xattribution.burrow.ui.common.friendly
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.material.icons.filled.ArrowDropDown
import androidx.compose.material.icons.filled.Check
import androidx.compose.material.icons.outlined.Add
import androidx.compose.material.icons.outlined.Close
import androidx.compose.material.icons.outlined.Bedtime
import androidx.compose.material.icons.outlined.Devices
import androidx.compose.material.icons.outlined.Dns
import androidx.compose.material.icons.outlined.Lan
import androidx.compose.material.icons.outlined.Storage
import androidx.compose.material.icons.outlined.VerticalSplit
import androidx.compose.material.icons.outlined.Checklist
import androidx.compose.material.icons.outlined.FolderOff
import androidx.compose.material.icons.outlined.FolderShared
import androidx.compose.material.icons.outlined.PhoneAndroid
import androidx.compose.material.icons.outlined.SdCard
import androidx.compose.material.icons.outlined.Usb
import io.github.xattribution.burrow.graph
import io.github.xattribution.burrow.media.ThumbFetcher
import io.github.xattribution.burrow.ui.common.Busy
import io.github.xattribution.burrow.ui.common.EmptyState
import io.github.xattribution.burrow.ui.common.Load
import io.github.xattribution.burrow.ui.common.formatSize
import io.github.xattribution.burrow.ui.account.deviceIcon
import io.github.xattribution.burrow.ui.common.kindIcon
import io.github.xattribution.burrow.ui.common.seenText
import kotlinx.coroutines.flow.collectLatest
import kotlinx.coroutines.flow.filterNotNull
import kotlinx.coroutines.launch

/** A file open beside or over the list: "<place>\u0002<path>". */
private const val FILE_SEP = '\u0002'

private val paneMotion = tween<Float>(durationMillis = 240, easing = FastOutSlowInEasing)

/**
 * Browse and search Burrow, or another place this phone connects to.
 *
 * On a phone (or a folded foldable) the folder and a file take turns on screen.
 * With room for two panes (unfolded, a tablet, landscape) the list has the whole
 * width until something is opened: a file slides in on the right half, and the
 * split button puts a second place there to drag files between the two. With
 * two places up, a file opens over both and Back returns to them as they were.
 * The split, and what each side shows, are remembered.
 */
@Composable
fun FilesScreen(
    /** A place to show, asked for from another screen. */
    goTo: String? = null, onGone: () -> Unit = {},
) {
    val ctx = LocalContext.current
    val g = ctx.graph
    val places by g.places.list.collectAsState()
    val prefs = remember { ctx.getSharedPreferences("files", Context.MODE_PRIVATE) }
    var placeId by rememberSaveable { mutableStateOf(prefs.getString("place", null) ?: Place.HOME) }
    // a device that left the account, or a pairing that ended: back to the first place there is
    if (places.none { it.id == placeId }) placeId = places.first().id
    var split by rememberSaveable { mutableStateOf(prefs.getBoolean("split", false)) }
    var besideId by rememberSaveable { mutableStateOf(prefs.getString("beside", null).orEmpty()) }
    if (places.none { it.id == besideId }) besideId = places.firstOrNull { it.id != placeId }?.id ?: placeId
    var file by rememberSaveable { mutableStateOf<String?>(null) }
    LaunchedEffect(goTo) {
        if (goTo != null && places.any { it.id == goTo }) {
            file = null
            placeId = goTo
        }
        onGone()
    }
    LaunchedEffect(placeId, split, besideId) { prefs.edit().putString("place", placeId).putBoolean("split", split).putString("beside", besideId).apply() }

    val wide = calculatePaneScaffoldDirective(currentWindowAdaptiveInfo()).maxHorizontalPartitions > 1
    val vm: FilesViewModel = viewModel(key = "files:$placeId") { FilesViewModel(g.places.fs(placeId)) }

    // the right half: closed, a file, or the second place; it keeps its content while it slides shut
    val rightOpen = wide && (split || file != null)
    val right by animateFloatAsState(if (rightOpen) 0.5f else 0f, paneMotion, label = "right pane")
    var rightIsPlace by remember { mutableStateOf(split) }
    var lastFile by remember { mutableStateOf(file) }
    SideEffect {
        if (rightOpen) rightIsPlace = split
        if (file != null) lastFile = file
    }
    val besideShown = wide && (split || (rightIsPlace && right > 0.01f))
    val besideVm: FilesViewModel? = if (besideShown) viewModel(key = "beside:$besideId") { FilesViewModel(g.places.fs(besideId)) } else null
    // Back goes up in the pane touched last
    var focus by remember { mutableStateOf(0) }
    if (!besideShown) focus = 0

    // a copy that arrives (or a move that leaves) shows up without a manual refresh; one that fails says why
    LaunchedEffect(vm, besideVm, placeId, besideId) {
        g.transfers.landed.collect { (p, dir) ->
            if (p == placeId) vm.changed(dir)
            if (p == besideId) besideVm?.changed(dir)
        }
    }
    LaunchedEffect(vm) { g.transfers.failed.collect { vm.message.value = it } }

    val panesOf: (String) -> List<FilesViewModel> = { p -> listOfNotNull(vm.takeIf { placeId == p }, besideVm?.takeIf { besideId == p }) }
    val detail: @Composable (String, Boolean) -> Unit = { key, close ->
        val p = key.substringBefore(FILE_SEP)
        DetailPane(
            path = key.substringAfter(FILE_SEP), place = p, showBack = true, closeIcon = close,
            onBack = { file = null },
            onChanged = { panesOf(p).forEach { it.refresh() } },
            onOpenFolder = { folder -> (panesOf(p).firstOrNull() ?: vm).open(folder); file = null },
            onRenamed = { np -> panesOf(p).forEach { it.refresh() }; file = "$p$FILE_SEP$np" },
            onDeleted = { panesOf(p).forEach { it.refresh() }; file = null },
        )
    }
    val main: @Composable (Boolean) -> Unit = { covered ->
        FolderPane(
            vm, placeId, places,
            selected = file?.takeIf { wide && it.substringBefore(FILE_SEP) == placeId }?.substringAfter(FILE_SEP),
            compact = wide, active = !covered && focus == 0,
            onPlace = {
                // a file from the old place shouldn't stay open beside the new one
                if (file?.substringBefore(FILE_SEP) == placeId) file = null
                placeId = it
            },
            split = split.takeIf { wide }, onSplit = { split = !split },
        ) { e -> if (e.dir) vm.open(e.path) else file = "$placeId$FILE_SEP${e.path}" }
    }

    if (!wide) {
        AnimatedContent(
            targetState = file, label = "file",
            transitionSpec = {
                val opening = targetState != null
                (fadeIn(tween(200, delayMillis = 40)) + slideInHorizontally(tween(240, easing = FastOutSlowInEasing)) { if (opening) it / 5 else -it / 5 }) togetherWith
                    (fadeOut(tween(120)) + slideOutHorizontally(tween(240, easing = FastOutSlowInEasing)) { if (opening) -it / 8 else it / 5 })
            },
        ) { f -> if (f == null) main(false) else detail(f, false) }
    } else {
        Box(Modifier.fillMaxSize()) {
            val covered = split && file != null
            BoxWithConstraints(Modifier.fillMaxSize().let { if (covered) it.clearAndSetSemantics { } else it }) {
                val half = maxWidth / 2
                Row(Modifier.fillMaxSize()) {
                    Box(Modifier.weight(1f - right).fillMaxHeight().onTouched { focus = 0 }) { main(covered) }
                    if (right > 0.01f) {
                        VerticalDivider(color = MaterialTheme.colorScheme.outlineVariant)
                        // laid out at its full width from the first frame, so it slides in instead of reflowing
                        Box(Modifier.weight(right).fillMaxHeight().clipToBounds().onTouched { focus = 1 }) {
                            Box(Modifier.wrapContentWidth(Alignment.Start, unbounded = true).width(half)) {
                                if (rightIsPlace && besideVm != null) {
                                    FolderPane(
                                        besideVm, besideId, places, selected = null, compact = true, active = !covered && focus == 1,
                                        onPlace = { besideId = it }, split = null, onSplit = null, onClose = { split = false },
                                    ) { e -> if (e.dir) besideVm.open(e.path) else file = "$besideId$FILE_SEP${e.path}" }
                                } else if (!rightIsPlace) {
                                    lastFile?.let { detail(it, true) }
                                }
                            }
                        }
                    }
                }
            }
            // two places up: the file opens over both, and they are untouched underneath
            AnimatedVisibility(
                visible = covered,
                enter = fadeIn(tween(160)) + scaleIn(tween(240, easing = FastOutSlowInEasing), initialScale = 0.96f),
                exit = fadeOut(tween(140)) + scaleOut(tween(200), targetScale = 0.97f),
            ) { Surface(Modifier.fillMaxSize(), color = MaterialTheme.colorScheme.background) { lastFile?.let { detail(it, true) } } }
        }
    }
    BackHandler(enabled = file != null) { file = null }
}

/** Notices a touch anywhere in a pane without taking it from what is touched. */
private fun Modifier.onTouched(block: () -> Unit) = pointerInput(Unit) {
    awaitEachGesture {
        awaitFirstDown(requireUnconsumed = false, pass = PointerEventPass.Initial)
        block()
    }
}

@Composable
private fun FolderPane(
    vm: FilesViewModel,
    placeId: String,
    places: List<Place>,
    selected: String?,
    /** A short top bar: two panes share the screen. */
    compact: Boolean,
    /** Back acts on this pane. */
    active: Boolean,
    onPlace: (String) -> Unit,
    /** Whether a second place is up; null where there is no room for one (or this is it). */
    split: Boolean?,
    onSplit: (() -> Unit)?,
    onClose: (() -> Unit)? = null,
    onOpen: (Entry) -> Unit,
) {
    val ctx = LocalContext.current
    val place = places.firstOrNull { it.id == placeId }
    if (place is Place.All) {
        var adding by remember { mutableStateOf(false) }
        DevicesHome(places, compact, split, onSplit, onClose, onAdd = { adding = true }, onPlace = onPlace)
        if (adding) io.github.xattribution.burrow.ui.settings.AddConnectionDialog(onDismiss = { adding = false }, onAdded = { p -> adding = false; onPlace(p.id) })
        return
    }
    val isBurrow = vm.fs.isBurrow
    var adding by remember { mutableStateOf(false) }
    val shown by vm.shown.collectAsState()
    val loading by vm.loading.collectAsState()
    val path = shown.path
    val listing = shown.listing
    val query by vm.query.collectAsState()
    val results by vm.results.collectAsState()
    val favorites by vm.favorites.collectAsState()
    val grid by vm.grid.collectAsState()
    val picked by vm.picked.collectAsState()
    val needsAccess by vm.needsAccess.collectAsState()
    val searching by vm.searching.collectAsState()
    val requestAccess = rememberPhoneAccessRequest { if (it) vm.refresh() }
    val snack = remember { SnackbarHostState() }
    var menu by remember { mutableStateOf(false) }
    var newFolder by remember { mutableStateOf(false) }
    var shareFolder by remember { mutableStateOf(false) }
    val canWrite = listing?.canWrite == true
    val canShare = listing?.canShare == true
    val here = path.substringAfterLast('/').ifEmpty { ctx.graph.places.nameOf(placeId) }
    // opening a folder from search results leaves search
    val open: (Entry) -> Unit = { e ->
        if (e.dir && searching) vm.stopSearch()
        onOpen(e)
    }

    // a newer message replaces the one on screen; clearing it first lets the same
    // message be said twice in a row
    LaunchedEffect(vm) {
        vm.message.filterNotNull().collectLatest { vm.message.value = null; snack.showSnackbar(it) }
    }
    BackHandler(enabled = active && (picked.isNotEmpty() || searching || path.isNotEmpty() || (loading != null && loading != path) || place is Place.Device)) {
        when {
            picked.isNotEmpty() -> vm.picked.value = emptySet()
            searching -> vm.stopSearch()
            // from a device's folders back to all devices
            !vm.up() && place is Place.Device -> onPlace(Place.All.id)
        }
    }
    // what is on screen, to turn picked paths back into entries
    val onScreen: List<Entry> = (if (searching) (results as? Load.Ready)?.value?.entries else listing?.entries).orEmpty()
    val pickedEntries = onScreen.filter { it.path in picked }
    var acting by remember { mutableStateOf<String?>(null) } // "copy", "move" or "delete" for the picked items
    val pick = rememberLauncherForActivityResult(ActivityResultContracts.OpenMultipleDocuments()) { uris: List<Uri> ->
        for (u in uris) {
            runCatching { ctx.contentResolver.takePersistableUriPermission(u, Intent.FLAG_GRANT_READ_URI_PERMISSION) }
            ctx.graph.transfers.upload(u, path, place = placeId)
        }
        if (uris.isNotEmpty()) vm.message.value = "Sending ${uris.size} file${if (uris.size == 1) "" else "s"} to $here"
    }

    val scope = rememberCoroutineScope()
    val haptic = LocalHapticFeedback.current
    val dd = remember(placeId, vm) { DragDrop(ctx, scope, vm, placeId) { haptic.performHapticFeedback(HapticFeedbackType.LongPress) } }
    val pickable: (Entry) -> Boolean = { e -> !isLibraryRoot(e, dd) }
    // the folder being opened stays lit until it shows
    val opening = loading?.takeIf { it != path }
    val list: @Composable (String, List<Entry>, Boolean, Boolean) -> Unit = { p, entries, asGrid, where ->
        EntryList(
            entries, grid = asGrid, selected = selected, showWhere = where, dd = dd, place = placeId,
            picked = picked, pickedEntries = pickedEntries, opening = opening, scrollKey = p.takeIf { !where }, vm = vm,
            onPick = { e -> if (pickable(e)) { haptic.performHapticFeedback(HapticFeedbackType.LongPress); vm.pick(e.path) } },
            onOpen = { e -> if (picked.isNotEmpty()) { if (pickable(e)) vm.pick(e.path) } else open(e) },
        )
    }
    val takesDrops = canWrite && (path.isNotEmpty() || !isBurrow)
    val paneTarget = remember(path, takesDrops, placeId, here) {
        dd.target(path, enabled = takesDrops, why = when {
            takesDrops || listing == null -> null
            path.isEmpty() && isBurrow -> "Drop it on a folder"
            else -> "$here is read-only"
        })
    }

    // on a phone the folder name starts large and collapses into the bar as the list scrolls, like the system apps
    val collapse = TopAppBarDefaults.exitUntilCollapsedScrollBehavior()
    val barColors = TopAppBarDefaults.topAppBarColors(
        containerColor = MaterialTheme.colorScheme.background,
        scrolledContainerColor = MaterialTheme.colorScheme.background,
    )
    val navIcon: @Composable () -> Unit = {
        if (path.isNotEmpty() || (place is Place.Device && onClose == null)) IconButton(onClick = { if (!vm.up()) onPlace(Place.All.id) }) { Icon(Icons.AutoMirrored.Filled.ArrowBack, "Up") }
        else if (onClose != null) IconButton(onClick = onClose) { Icon(Icons.Outlined.Close, "Close") }
    }
    val crumbs: @Composable (Boolean) -> Unit = { inBar ->
        Crumbs(
            path, dd, rootName = ctx.graph.places.nameOf(placeId), rootIsFolder = !isBurrow,
            rootIcon = place?.let { placeIcon(it) } ?: Icons.Filled.Home, inBar = inBar,
            readOnly = listing != null && !canWrite && loading != path,
            onReadOnly = { vm.message.value = if (isBurrow && place !is Place.Device) "$here is read-only: Burrow can't add or change files here." else "$here is read-only." },
        ) { vm.open(it) }
    }
    val title: @Composable () -> Unit = {
        when {
            path.isEmpty() -> PlaceSwitcher(places, placeId, onPlace = onPlace, onAdd = { adding = true })
            // sharing the screen, the path is the title: one row instead of two
            compact -> crumbs(true)
            else -> Text(path.substringAfterLast('/'), maxLines = 1, overflow = TextOverflow.Ellipsis)
        }
    }
    val actions: @Composable RowScope.() -> Unit = {
        if (isBurrow || vm.fs.canSearch) IconButton(onClick = { vm.searching.value = true }) { Icon(Icons.Outlined.Search, "Search") }
        if (split != null && onSplit != null) {
            // solid while the second place is up
            IconButton(
                onClick = onSplit,
                colors = if (split) IconButtonDefaults.iconButtonColors(containerColor = MaterialTheme.colorScheme.primary, contentColor = MaterialTheme.colorScheme.onPrimary) else IconButtonDefaults.iconButtonColors(),
            ) { Icon(Icons.Outlined.VerticalSplit, if (split) "Close the second place" else "Show another place beside") }
        }
        IconButton(onClick = { menu = true }) { Icon(Icons.Outlined.MoreVert, "More") }
        DropdownMenu(expanded = menu, onDismissRequest = { menu = false }) {
            if (canWrite) {
                DropdownMenuItem(text = { Text("Upload files here") }, leadingIcon = { Icon(Icons.Outlined.Upload, null) }, onClick = { menu = false; pick.launch(arrayOf("*/*")) })
                DropdownMenuItem(text = { Text("New folder") }, leadingIcon = { Icon(Icons.Outlined.CreateNewFolder, null) }, onClick = { menu = false; newFolder = true })
            }
            DropdownMenuItem(text = { Text(if (grid) "Show as list" else "Show as grid") }, leadingIcon = { Icon(if (grid) Icons.Outlined.ViewList else Icons.Outlined.GridView, null) }, onClick = { menu = false; vm.grid.value = !grid })
            if (canShare && (placeId == Place.HOME || place is Place.Device)) DropdownMenuItem(text = { Text("Share link to this folder") }, leadingIcon = { Icon(Icons.Outlined.Link, null) }, onClick = { menu = false; shareFolder = true })
            if (onScreen.any(pickable)) DropdownMenuItem(text = { Text("Select") }, leadingIcon = { Icon(Icons.Outlined.Checklist, null) }, onClick = { menu = false; onScreen.firstOrNull(pickable)?.let { vm.pick(it.path) } })
            DropdownMenuItem(text = { Text("Refresh") }, leadingIcon = { Icon(Icons.Outlined.Refresh, null) }, onClick = { menu = false; vm.refresh() })
        }
    }
    Scaffold(
        modifier = if (searching || compact) Modifier else Modifier.nestedScroll(collapse.nestedScrollConnection),
        containerColor = MaterialTheme.colorScheme.background,
        topBar = {
            if (picked.isNotEmpty()) {
                PickBar(
                    count = picked.size,
                    canChange = canWrite || searching,
                    hasFiles = pickedEntries.any { !it.dir },
                    onClear = { vm.picked.value = emptySet() },
                    onAll = { vm.picked.value = onScreen.filter(pickable).map { it.path }.toSet() },
                    onSend = { runCatching { sendFiles(ctx, placeId, pickedEntries.filter { !it.dir }) }.onFailure { vm.message.value = friendly(it) } },
                    onCopy = { acting = "copy" },
                    onMove = { acting = "move" },
                    onDelete = { acting = "delete" },
                )
            } else if (searching) {
                TopAppBar(
                    navigationIcon = { IconButton(onClick = { vm.stopSearch() }) { Icon(Icons.AutoMirrored.Filled.ArrowBack, "Close search") } },
                    title = {
                        TextField(
                            value = query, onValueChange = vm::search, singleLine = true,
                            placeholder = { Text(if (path.isEmpty()) "Search everything" else "Search in ${path.substringAfterLast('/')}") },
                            colors = TextFieldDefaults.colors(focusedContainerColor = MaterialTheme.colorScheme.surface, unfocusedContainerColor = MaterialTheme.colorScheme.surface),
                            modifier = Modifier.fillMaxWidth(),
                        )
                    },
                )
            } else if (compact) {
                TopAppBar(colors = barColors, navigationIcon = navIcon, title = title, actions = actions)
            } else {
                LargeTopAppBar(scrollBehavior = collapse, colors = barColors, navigationIcon = navIcon, title = title, actions = actions)
            }
        },
        snackbarHost = { SnackbarHost(snack) },
    ) { pad ->
        Box(
            Modifier.padding(pad).fillMaxSize()
                .dragAndDropTarget(shouldStartDragAndDrop = { e -> e.mimeTypes().isNotEmpty() }, target = paneTarget)
                .let { if (dd.over == path && takesDrops) it.border(3.dp, MaterialTheme.colorScheme.primary) else it },
        ) {
            val r = results
            when {
                searching && r != null -> when (r) {
                    is Load.Loading -> Busy()
                    is Load.Failed -> EmptyState(Icons.Outlined.WifiOff, r.message, action = "Try again") { vm.search(query) }
                    is Load.Ready -> if (r.value.entries.isEmpty()) EmptyState(Icons.Outlined.SearchOff, "Nothing matches “$query”", if (isBurrow) "Every word has to appear somewhere in the path." else "Every word has to appear in the name.")
                    else list("", r.value.entries, false, true)
                }
                searching -> if (isBurrow) EmptyState(Icons.Outlined.Search, if (place is Place.Device) "Search ${place.name}" else "Search Burrow", "Type part of any file or folder name. ext:pdf and type:video narrow it down.")
                else EmptyState(Icons.Outlined.Search, "Search $here", "Type part of a file or folder name.")
                listing == null -> when {
                    shown.error == null -> Busy()
                    needsAccess -> EmptyState(Icons.Outlined.FolderOff, "${BuildConfig.APP_NAME} needs access to all files", "Android asks for it once, in Settings.", action = "Allow access") { requestAccess() }
                    place is Place.Device && place.device.asleep -> EmptyState(Icons.Outlined.Bedtime, "${place.name} is asleep or off", seenText(place.device)?.substringAfter(", ", "")?.replaceFirstChar { it.uppercase() }?.ifEmpty { null }, action = "Try again") { vm.refresh() }
                    else -> EmptyState(Icons.Outlined.WifiOff, shown.error.orEmpty(), action = "Try again") { vm.refresh() }
                }
                else -> Column {
                    if (path.isNotEmpty() && !compact) crumbs(false)
                    if (path.isEmpty() && favorites.isNotEmpty()) Favorites(favorites, open)
                    // into a folder the list comes in from the right, back up from the left
                    AnimatedContent(
                        targetState = path, label = "folder", modifier = Modifier.fillMaxSize(),
                        transitionSpec = {
                            val into = vm.forward
                            (fadeIn(tween(180, delayMillis = 30)) + slideInHorizontally(tween(220, easing = FastOutSlowInEasing)) { if (into) it / 6 else -it / 6 }) togetherWith
                                (fadeOut(tween(90)) + slideOutHorizontally(tween(220, easing = FastOutSlowInEasing)) { if (into) -it / 10 else it / 10 })
                        },
                    ) { p ->
                        // the list sliding away shows what it showed
                        val l = if (p == path) listing else vm.seen(p) ?: listing
                        Column {
                            l.note?.let { Text(it, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant, modifier = Modifier.padding(horizontal = 16.dp, vertical = 8.dp)) }
                            if (l.entries.isEmpty()) {
                                EmptyState(
                                    Icons.Outlined.Folder,
                                    if (p.isEmpty() && isBurrow) "No folders yet" else if (l.skipped > 0) "Nothing to show here" else "This folder is empty",
                                    if (p.isEmpty() && place is Place.Device) "Choose folders to share in ${BuildConfig.APP_NAME} on ${place.name}." else if (p.isEmpty() && isBurrow) "Ask an admin to give you access to a folder." else if (l.canWrite) "Upload files or drag them here." else null,
                                )
                            } else {
                                var pulled by remember { mutableStateOf(false) }
                                LaunchedEffect(loading) { if (loading == null) pulled = false }
                                PullToRefreshBox(isRefreshing = pulled && loading != null, onRefresh = { pulled = true; vm.refresh() }, modifier = Modifier.fillMaxSize()) {
                                    list(p, l.entries, grid, false)
                                }
                            }
                        }
                    }
                }
            }
            // only when it takes long enough to notice: a line, never a blank screen
            var slow by remember { mutableStateOf(false) }
            LaunchedEffect(loading) {
                slow = false
                if (loading != null) { delay(200); slow = true }
            }
            if (slow && listing != null && !searching) LinearProgressIndicator(Modifier.fillMaxWidth().align(Alignment.TopCenter))
            dd.hint?.let { DropHint(it, dd.denied, Modifier.align(Alignment.BottomCenter).padding(bottom = 24.dp)) }
        }
    }
    if (adding) io.github.xattribution.burrow.ui.settings.AddConnectionDialog(onDismiss = { adding = false }, onAdded = { p -> adding = false; onPlace(p.id) })
    if (shareFolder) io.github.xattribution.burrow.ui.links.NewLinkSheet(path = path, place = placeId, onDismiss = { shareFolder = false }, onCreated = { vm.refresh() })
    when (val a = acting) {
        "copy", "move" -> PlaceTargetPicker(
            title = (if (a == "move") "Move " else "Copy ") + (if (pickedEntries.size == 1) pickedEntries[0].name else "${pickedEntries.size} items"),
            confirm = if (a == "move") "Move here" else "Copy here",
            onDismiss = { acting = null },
            onPick = { dst, dir ->
                acting = null
                val items = pickedEntries
                vm.picked.value = emptySet()
                val where = dir.substringAfterLast('/').ifEmpty { ctx.graph.places.nameOf(dst) }
                val what = if (items.size == 1) items[0].name else "${items.size} items"
                if (dst == placeId && a == "move") {
                    vm.act(done = "Moved $what to $where") { fs -> items.filter { DragDrop.canMove(it.path, dir, !isBurrow) }.forEach { fs.move(it.path, if (dir.isEmpty()) it.name else "$dir/${it.name}") } }
                } else {
                    items.forEach { ctx.graph.transfers.copy(placeId, it, dst, dir, a == "move") }
                    vm.message.value = (if (a == "move") "Moving " else "Copying ") + "$what to $where"
                }
            },
        )
        "delete" -> AlertDialog(
            onDismissRequest = { acting = null },
            title = { Text("Delete " + (if (pickedEntries.size == 1) pickedEntries[0].name else "${pickedEntries.size} items") + "?") },
            text = { Text(deleteNote(place)) },
            confirmButton = {
                TextButton(onClick = {
                    acting = null
                    val items = pickedEntries
                    vm.picked.value = emptySet()
                    vm.act(done = "Deleted " + if (items.size == 1) items[0].name else "${items.size} items") { fs -> items.forEach { fs.delete(it.path) } }
                }) { Text("Delete") }
            },
            dismissButton = { TextButton(onClick = { acting = null }) { Text("Cancel") } },
        )
    }
    if (newFolder) {
        var name by remember { mutableStateOf("") }
        AlertDialog(
            onDismissRequest = { newFolder = false },
            title = { Text("New folder") },
            text = { OutlinedTextField(name, { name = it }, label = { Text("Name") }, singleLine = true) },
            confirmButton = { TextButton(enabled = name.isNotBlank(), onClick = { newFolder = false; vm.act { it.mkdir(if (path.isEmpty()) name.trim() else "$path/${name.trim()}") } }) { Text("Create") } },
            dismissButton = { TextButton(onClick = { newFolder = false }) { Text("Cancel") } },
        )
    }
}

/** The path as a pill: home, then each folder; the folder you're in is in the accent color. */
@Composable
private fun Crumbs(
    path: String, dd: DragDrop?, rootName: String, rootIsFolder: Boolean,
    rootIcon: ImageVector = Icons.Filled.Home,
    /** In the top bar of a pane that shares the screen: slimmer, and it is the title. */
    inBar: Boolean = false,
    readOnly: Boolean = false, onReadOnly: () -> Unit = {}, onOpen: (String) -> Unit,
) {
    val segs = path.split('/')
    val scroll = rememberScrollState()
    LaunchedEffect(path, scroll.maxValue) { scroll.animateScrollTo(scroll.maxValue) }
    Row(
        (if (inBar) Modifier.padding(end = 4.dp).fillMaxWidth().heightIn(min = 44.dp) else Modifier.padding(horizontal = 16.dp, vertical = 4.dp).fillMaxWidth().heightIn(min = 52.dp))
            .clip(CircleShape).background(MaterialTheme.colorScheme.surfaceContainerHigh)
            .horizontalScroll(scroll).padding(horizontal = if (inBar) 2.dp else 6.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        val homeLit = dd?.over == "" && rootIsFolder
        IconButton(
            onClick = { onOpen("") },
            modifier = Modifier
                .let { if (dd != null && rootIsFolder) it.dragAndDropTarget(shouldStartDragAndDrop = { e -> e.mimeTypes().isNotEmpty() }, target = remember(dd) { dd.target("") }) else it }
                .let { if (homeLit) it.clip(CircleShape).background(MaterialTheme.colorScheme.primary) else it },
        ) { Icon(rootIcon, rootName, tint = if (homeLit) MaterialTheme.colorScheme.onPrimary else MaterialTheme.colorScheme.onSurfaceVariant) }
        segs.forEachIndexed { i, s ->
            Icon(Icons.AutoMirrored.Outlined.KeyboardArrowRight, null, Modifier.size(18.dp), tint = MaterialTheme.colorScheme.onSurfaceVariant)
            val last = i == segs.size - 1
            val target = segs.take(i + 1).joinToString("/")
            val lit = dd?.over == target && !last
            Text(
                s, maxLines = 1,
                style = MaterialTheme.typography.titleMedium,
                fontWeight = if (last) FontWeight.SemiBold else FontWeight.Normal,
                color = when { lit -> MaterialTheme.colorScheme.onPrimary; last -> MaterialTheme.colorScheme.primary; else -> MaterialTheme.colorScheme.onSurfaceVariant },
                modifier = Modifier.clip(CircleShape)
                    .let { if (last) it else it.combinedClickable(onClick = { onOpen(target) }) }
                    .let { if (dd == null || last) it else it.dragAndDropTarget(shouldStartDragAndDrop = { e -> e.mimeTypes().isNotEmpty() }, target = remember(target) { dd.target(target) }) }
                    .let { if (lit) it.background(MaterialTheme.colorScheme.primary) else it }
                    .padding(horizontal = if (inBar) 8.dp else 10.dp, vertical = if (inBar) 10.dp else 12.dp),
            )
        }
        // nothing can be added here: said once, by a lock, before anyone tries
        if (readOnly) IconButton(onClick = onReadOnly) { Icon(Icons.Outlined.Lock, "Read-only", Modifier.size(18.dp), tint = MaterialTheme.colorScheme.onSurfaceVariant) }
        else Spacer(Modifier.width(8.dp))
    }
}

@Composable
private fun Favorites(favs: List<Entry>, onOpen: (Entry) -> Unit) {
    Row(Modifier.fillMaxWidth().horizontalScroll(rememberScrollState()).padding(horizontal = 12.dp, vertical = 4.dp), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
        favs.forEach { f ->
            AssistChip(onClick = { onOpen(f) }, label = { Text(f.name, maxLines = 1) }, leadingIcon = { Icon(Icons.Outlined.Star, null, Modifier.size(18.dp)) })
        }
    }
}

@Composable
fun EntryList(
    entries: List<Entry>,
    grid: Boolean,
    selected: String?,
    showWhere: Boolean,
    dd: DragDrop? = null,
    place: String = Place.HOME,
    picked: Set<String> = emptySet(),
    pickedEntries: List<Entry> = emptyList(),
    /** A folder that was tapped and is still loading: lit like the selected file. */
    opening: String? = null,
    /** The folder this list shows, to come back to where it was scrolled; null for search results. */
    scrollKey: String? = null,
    vm: FilesViewModel? = null,
    onPick: ((Entry) -> Unit)? = null,
    onOpen: (Entry) -> Unit,
) {
    val at = remember(scrollKey) { if (scrollKey != null && vm != null) vm.scrollOf(scrollKey) else 0 to 0 }
    val listState = remember(scrollKey) { LazyListState(at.first, at.second) }
    val gridState = remember(scrollKey) { LazyGridState(at.first, at.second) }
    if (scrollKey != null && vm != null) {
        LaunchedEffect(scrollKey, grid) {
            snapshotFlow { if (grid) gridState.firstVisibleItemIndex to gridState.firstVisibleItemScrollOffset else listState.firstVisibleItemIndex to listState.firstVisibleItemScrollOffset }
                .collect { (i, o) -> vm.keepScroll(scrollKey, i, o) }
        }
    }
    if (grid) {
        LazyVerticalGrid(columns = GridCells.Adaptive(112.dp), state = gridState, modifier = Modifier.fillMaxSize(), contentPadding = androidx.compose.foundation.layout.PaddingValues(8.dp)) {
            items(entries, key = { it.path }) { e -> Tile(e, place, e.path == selected || e.path == opening, e.path in picked, dd?.over == e.path, Modifier.animateItem().draggable(e, dd, pickedEntries), onPick?.let { { it(e) } }) { onOpen(e) } }
        }
    } else {
        LazyColumn(Modifier.fillMaxSize(), state = listState) {
            items(entries, key = { it.path }) { e ->
                EntryRow(e, place, e.path == selected || e.path == opening, e.path in picked, showWhere, dd?.over == e.path, Modifier.animateItem().draggable(e, dd, pickedEntries), onPick?.let { { it(e) } }) { onOpen(e) }
                if (e != entries.last()) HorizontalDivider(Modifier.padding(start = 88.dp, end = 16.dp), color = MaterialTheme.colorScheme.outlineVariant)
            }
        }
    }
}

@Composable
private fun EntryRow(e: Entry, place: String, selected: Boolean, picked: Boolean, showWhere: Boolean, lit: Boolean, drag: Modifier, onLongClick: (() -> Unit)?, onClick: () -> Unit) {
    val ctx = LocalContext.current
    val cs = MaterialTheme.colorScheme
    ListItem(
        modifier = drag.combinedClickable(onClick = onClick, onLongClick = onLongClick, onLongClickLabel = if (onLongClick != null) "Select" else null).padding(vertical = 4.dp),
        colors = when {
            lit -> ListItemDefaults.colors(containerColor = cs.primary, headlineColor = cs.onPrimary, supportingColor = cs.onPrimary, trailingIconColor = cs.onPrimary)
            picked -> ListItemDefaults.colors(containerColor = cs.primaryContainer, headlineColor = cs.onPrimaryContainer, supportingColor = cs.onPrimaryContainer)
            else -> ListItemDefaults.colors(containerColor = if (selected) cs.surfaceContainerHigh else Color.Transparent)
        },
        leadingContent = { if (picked) PickedMark(48) else Leading(e, place, 48, if (lit) cs.onPrimary else null) },
        headlineContent = { Text(e.name, style = MaterialTheme.typography.titleMedium, maxLines = 1, overflow = TextOverflow.Ellipsis) },
        supportingContent = {
            Column {
                if (showWhere) Text(e.path.substringBeforeLast('/', "").ifEmpty { ctx.graph.places.nameOf(place) }, maxLines = 1, overflow = TextOverflow.Ellipsis)
                Row(horizontalArrangement = Arrangement.spacedBy(16.dp)) {
                    Text(formatDate(e.mtime, ctx), maxLines = 1)
                    if (!e.dir) Text(formatSize(e.size), maxLines = 1)
                }
            }
        },
        trailingContent = if (e.shared > 0) ({ Icon(Icons.Outlined.Link, "Shared", tint = MaterialTheme.colorScheme.primary) }) else null,
    )
}

@Composable
private fun Tile(e: Entry, place: String, selected: Boolean, picked: Boolean, lit: Boolean, drag: Modifier, onLongClick: (() -> Unit)?, onClick: () -> Unit) {
    val cs = MaterialTheme.colorScheme
    Column(
        Modifier.padding(4.dp).clip(RoundedCornerShape(12.dp)).then(drag).combinedClickable(onClick = onClick, onLongClick = onLongClick, onLongClickLabel = if (onLongClick != null) "Select" else null)
            .background(when { lit -> cs.primary; picked -> cs.primaryContainer; selected -> cs.surfaceContainerHighest; else -> cs.surfaceContainerLow }),
    ) {
        Box(Modifier.fillMaxWidth().aspectRatio(1f), contentAlignment = Alignment.Center) {
            Leading(e, place, 0, if (lit) cs.onPrimary else null)
            if (picked) Box(Modifier.align(Alignment.TopStart).padding(8.dp)) { PickedMark(28) }
        }
        Text(e.name, style = MaterialTheme.typography.labelMedium, color = when { lit -> cs.onPrimary; picked -> cs.onPrimaryContainer; else -> Color.Unspecified }, maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.padding(8.dp))
    }
}

/** A thumbnail for pictures, an icon for everything else. size 0 fills the space. */
@Composable
private fun Leading(e: Entry, place: String, size: Int, tint: Color? = null) {
    val m = if (size > 0) Modifier.size(size.dp).clip(RoundedCornerShape(8.dp)) else Modifier.fillMaxSize()
    // pictures everywhere; videos on the phone itself, where a frame is cheap to read
    if (!e.dir && (e.kind == "image" || (e.kind == "video" && place.startsWithPhone()))) {
        AsyncImage(model = ThumbFetcher.Thumb(e.path, e.mtime, place), contentDescription = null, contentScale = ContentScale.Crop, modifier = m.background(MaterialTheme.colorScheme.surfaceVariant))
    } else {
        Box(m, contentAlignment = Alignment.Center) {
            Icon(if (e.dir) Icons.Filled.Folder else kindIcon(e.kind, false), null, Modifier.size(if (size > 0) 36.dp else 48.dp), tint = tint ?: if (e.dir) MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.onSurfaceVariant)
        }
    }
}

private fun String.startsWithPhone() = this == Place.PHONE || startsWith("vol-")

/** A picked item: a check in a solid circle where its icon was. */
@Composable
private fun PickedMark(size: Int) {
    Box(Modifier.size(size.dp).clip(CircleShape).background(MaterialTheme.colorScheme.primary), contentAlignment = Alignment.Center) {
        Icon(Icons.Filled.Check, "Selected", Modifier.size((size * 0.6f).dp), tint = MaterialTheme.colorScheme.onPrimary)
    }
}

/** Hold and move to drag (a picked item takes the others along); folders also take drops. Dims while it's the thing being dragged. */
@Composable
private fun Modifier.draggable(e: Entry, dd: DragDrop?, picked: List<Entry> = emptyList()): Modifier {
    if (dd == null || isLibraryRoot(e, dd)) return this
    return this
        .let { if (dd.lifted == e.path) it.alpha(0.45f) else it }
        .dragAndDropSource { _ -> dd.transfer(e, picked) }
        .let { if (e.dir) it.dragAndDropTarget(shouldStartDragAndDrop = { ev -> ev.mimeTypes().isNotEmpty() }, target = remember(e.path) { dd.target(e.path) }) else it }
}

/** Where a drop goes, as a solid pill like the system's drag badge. */
@Composable
private fun DropHint(text: String, denied: Boolean, modifier: Modifier) {
    val cs = MaterialTheme.colorScheme
    Text(
        text, maxLines = 1, overflow = TextOverflow.Ellipsis,
        style = MaterialTheme.typography.titleSmall, fontWeight = FontWeight.Bold,
        color = if (denied) cs.onError else cs.onPrimary,
        modifier = modifier.clip(CircleShape).background(if (denied) cs.error else cs.primary).padding(horizontal = 20.dp, vertical = 12.dp),
    )
}

/** A Burrow's top entries are libraries, which don't move; an SMB share's are ordinary files. */
private fun isLibraryRoot(e: Entry, dd: DragDrop) = !e.path.contains('/') && dd.isBurrow

/** The place's name with a menu to switch places or add one. */
@Composable
internal fun PlaceSwitcher(places: List<Place>, current: String, onPlace: (String) -> Unit, onAdd: () -> Unit) {
    var open by remember { mutableStateOf(false) }
    val name = LocalContext.current.graph.places.nameOf(current)
    Box {
        Row(
            Modifier.clip(RoundedCornerShape(12.dp)).combinedClickable(onClick = { open = true }).padding(end = 8.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Text(name, maxLines = 1, overflow = TextOverflow.Ellipsis)
            Icon(Icons.Filled.ArrowDropDown, "Switch place")
        }
        DropdownMenu(expanded = open, onDismissRequest = { open = false }) {
            places.forEach { p ->
                DropdownMenuItem(
                    text = {
                        Column {
                            Text(p.name, fontWeight = if (p.id == current) FontWeight.SemiBold else FontWeight.Normal)
                            (p as? Place.Device)?.let { seenText(it.device) }?.let { Text(it, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant) }
                        }
                    },
                    leadingIcon = { Icon(placeIcon(p), null, tint = if (p.id == current) MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.onSurfaceVariant) },
                    trailingIcon = if (p.id == current) ({ Icon(Icons.Filled.Check, null, tint = MaterialTheme.colorScheme.primary) }) else null,
                    onClick = { open = false; if (p.id != current) onPlace(p.id) },
                )
            }
            HorizontalDivider()
            DropdownMenuItem(text = { Text("Add a connection") }, leadingIcon = { Icon(Icons.Outlined.Add, null) }, onClick = { open = false; onAdd() })
        }
    }
}

fun placeIcon(p: Place) = when (p) {
    is Place.Smb -> Icons.Outlined.Lan
    is Place.Peer -> Icons.Outlined.Dns
    is Place.Phone -> if (!p.removable) Icons.Outlined.PhoneAndroid else if (p.name.contains("usb", ignoreCase = true)) Icons.Outlined.Usb else Icons.Outlined.SdCard
    is Place.Folder -> Icons.Outlined.FolderShared
    is Place.Device -> deviceIcon(p.device.kind)
    is Place.All -> Icons.Outlined.Devices
    else -> Icons.Outlined.Storage
}
