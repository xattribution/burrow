@file:OptIn(ExperimentalLayoutApi::class, ExperimentalMaterial3AdaptiveApi::class)

package io.github.xattribution.burrow.ui.net

import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.gestures.rememberTransformableState
import androidx.compose.foundation.gestures.transformable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.aspectRatio
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.safeDrawingPadding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.material3.Text
import androidx.compose.material3.adaptive.ExperimentalMaterial3AdaptiveApi
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableFloatStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.unit.dp
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties
import coil3.compose.AsyncImage
import io.github.xattribution.burrow.core.Entry
import io.github.xattribution.burrow.core.Info
import io.github.xattribution.burrow.data.BurrowFs
import io.github.xattribution.burrow.data.Place
import io.github.xattribution.burrow.graph
import io.github.xattribution.burrow.media.FileImageFetcher
import io.github.xattribution.burrow.ui.common.Load
import io.github.xattribution.burrow.ui.files.FilesViewModel
import io.github.xattribution.burrow.ui.files.Preview
import io.github.xattribution.burrow.ui.files.openWith
import io.github.xattribution.burrow.ui.files.previewOf
import io.github.xattribution.burrow.ui.files.sendFiles
import kotlinx.coroutines.CancellationException

/** A file beside its list, or a folder's details: what it is, and what can be done with it. */
class FilePane(val place: String, val entry: Entry) : Pane(entry.name) {
    @Composable
    override fun Body() {
        val ctx = LocalContext.current
        val g = ctx.graph
        val shell = LocalShell.current
        val e = entry
        var info by remember { mutableStateOf<Load<Info>>(Load.Loading) }
        var tick by remember { mutableStateOf(0) }
        var full by remember { mutableStateOf(false) }
        LaunchedEffect(tick) {
            val fs = g.places.fs(place)
            info = try {
                Load.Ready((fs as? BurrowFs)?.conn?.use { it.info(e.path) } ?: fs.stat(e.path).let { Info(entry = it, canRead = true, canChange = true, preview = previewOf(it)) })
            } catch (x: Exception) {
                if (x is CancellationException) throw x
                Load.Failed(said(x, g.places.nameOf(place)))
            }
        }
        LaunchedEffect(Unit) { g.transfers.landed.collect { (p, dir) -> if (p == place && dir == e.path.parent()) tick++ } }
        val i = (info as? Load.Ready)?.value
        val preview = i?.preview ?: previewOf(e)
        Form {
            // its room is there from the start, so nothing under it moves
            when {
                e.dir -> Box(Modifier.fillMaxWidth().heightIn(min = 120.dp), contentAlignment = Alignment.Center) { FolderIcon(84.dp) }
                preview == "image" -> Box(Modifier.fillMaxWidth().aspectRatio(3 / 2f).clip(Round.notice).background(look.fill).clickable(role = Role.Button, onClickLabel = "Open full screen") { full = true }) {
                    // most photos fill the room that was held for them; tall and very wide ones are shown whole
                    var fills by remember { mutableStateOf(true) }
                    AsyncImage(FileImageFetcher.Image(e.path, e.mtime, place), null, Modifier.fillMaxSize(), contentScale = if (fills) ContentScale.Crop else ContentScale.Fit, onSuccess = { r -> fills = r.painter.intrinsicSize.let { it.width / it.height in 1.2f..1.6f } })
                }
                preview in setOf("video", "audio", "text", "pdf") && i != null -> Box(Modifier.fillMaxWidth().clip(Round.notice).background(look.fill)) { Preview(i, place, Modifier.fillMaxWidth().heightIn(min = 200.dp, max = 460.dp)) }
                else -> Pic(place, e.copy(kind = if (e.kind == "image") "file" else e.kind), Modifier.fillMaxWidth().aspectRatio(16 / 8f).clip(Round.notice), 52.dp)
            }
            FlowRow(Modifier.padding(top = 16.dp), horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                val own = g.places.get(place) is Place.Phone
                val shares = if (own) g.places.server() != null else g.places.conn(place) != null && g.places.get(place) !is Place.Peer
                if (shares) Button("Share link", { shell.open(SharePane(place, e), on = true) }, kind = Btn.PRIMARY, icon = Ic.link, enabled = own || i?.canShare != false)
                if (e.dir) Button("Open", { shell.folder(place, e.path) }, icon = Ic.files)
                else if (preview.isEmpty()) Button("Open with", { runCatching { openWith(ctx, place, e) }.onFailure { shell.say(said(it)) } }, icon = Ic.open)
                else if (g.places.get(place) !is Place.Phone) Button("Download", { download(g, shell, place, e) }, icon = Ic.download)
                else Button("Send", { runCatching { sendFiles(ctx, place, listOf(e)) }.onFailure { shell.say(said(it)) } }, icon = Ic.send)
                FileMenu(place, e, null, filled = true, onGone = { shell.close(this@FilePane) })
            }
            Trouble((info as? Load.Failed)?.message, Modifier.padding(top = 16.dp))
            Column(Modifier.padding(top = 20.dp)) {
                val at = listOf(e.path.parent().replace("/", " / "), g.places.nameOf(place)).filter { it.isNotEmpty() }
                Detail("Folder", at.joinToString(" on "))
                if (e.mtime > 0) Detail("Changed", whenAt(ctx, e.mtime).cap())
                Detail(if (e.dir) "Holds" else "Size", if (e.dir) i?.let { "${plural(it.items, "item")}, ${size(it.totalSize)}" }.orEmpty() else size(i?.entry?.size ?: e.size))
            }
            val links = i?.shares.orEmpty().filter { it.state == "active" }
            if (links.isNotEmpty() && g.places.conn(place) != null) {
                Head("Links", Modifier.padding(top = 24.dp))
                Column(Modifier.outsetLines()) { Lines(links) { s -> Line(s.url.substringAfter("://"), note = endsWords(ctx, s), lines = 1, go = true) { shell.open(LinkPane(place, s, "Links"), on = true) } } }
            }
        }
        if (full) FullScreen(place, e) { full = false }
    }
}

@Composable
private fun Detail(label: String, value: String) = Row(Modifier.fillMaxWidth().padding(vertical = 6.dp)) {
    Text(label, Modifier.width(88.dp), color = look.ink2)
    SelectionContainer(Modifier.weight(1f)) { Text(value) }
}

@Composable
private fun FullScreen(place: String, e: Entry, onClose: () -> Unit) = Dialog(onClose, DialogProperties(usePlatformDefaultWidth = false, decorFitsSystemWindows = false)) {
    var scale by remember { mutableFloatStateOf(1f) }
    var offset by remember { mutableStateOf(Offset.Zero) }
    val state = rememberTransformableState { zoom, pan, _ -> scale = (scale * zoom).coerceIn(1f, 6f); offset = if (scale == 1f) Offset.Zero else offset + pan }
    Box(Modifier.fillMaxSize().background(look.page).transformable(state), contentAlignment = Alignment.Center) {
        AsyncImage(FileImageFetcher.Image(e.path, e.mtime, place), e.name, Modifier.fillMaxSize().graphicsLayer(scaleX = scale, scaleY = scale, translationX = offset.x, translationY = offset.y), contentScale = ContentScale.Fit)
        Row(Modifier.align(Alignment.TopEnd).safeDrawingPadding().padding(8.dp)) { IconBtn(Ic.x, "Close", onClose, filled = true, tint = look.ink) }
    }
}

fun download(g: io.github.xattribution.burrow.AppGraph, shell: Shell, place: String, e: Entry) {
    g.transfers.download(e.path, e.size, place)
    shell.say("Downloading ${e.name}", "Show") { shell.go(Dest.TRANSFERS) }
}

/** The three dots of a file or folder. */
@Composable
fun FileMenu(place: String, e: Entry, vm: FilesViewModel?, filled: Boolean = false, onGone: () -> Unit = {}) {
    val ctx = LocalContext.current
    val g = ctx.graph
    val shell = LocalShell.current
    val menu = rememberMenu()
    val run = rememberRun()
    var renaming by remember { mutableStateOf(false) }
    var deleting by remember { mutableStateOf(false) }
    val p = g.places.get(place)
    val burrow = g.places.conn(place)
    val root = !e.path.contains('/') && g.places.fs(place).isBurrow
    val away = p !is Place.Phone
    LaunchedEffect(run.error) { run.error?.let { shell.say(it); run.error = null } }
    Box {
        IconBtn(Ic.more, "More for ${e.name}", { menu.open = true }, filled = filled, tint = if (filled) look.ink else look.ink2)
        Menu(menu) {
            if (!filled && (if (p is Place.Phone) g.places.server() != null else burrow != null && p !is Place.Peer)) Item("Share link", Ic.link) { shell.open(SharePane(place, e)) }
            if (e.dir && burrow != null && p !is Place.Peer) Item("Receive files here", Ic.inbox) { shell.open(ReceivePane(Spot(place, e.path))) }
            if (!e.dir && away && (!filled || previewOf(e).isEmpty())) Item("Download", Ic.download) { download(g, shell, place, e) }
            if (!e.dir && (!filled || away)) Item("Send", Ic.send) { runCatching { sendFiles(ctx, place, listOf(e)) }.onFailure { shell.say(said(it)) } }
            if (!e.dir && (!filled || previewOf(e).isNotEmpty())) Item("Open with", Ic.open) { runCatching { openWith(ctx, place, e) }.onFailure { shell.say(said(it)) } }
            if (burrow != null) Item(if (e.fav) "Remove from favorites" else "Add to favorites", Ic.star) { run.go(p?.name) { burrow.use { it.setFavorite(e.path, !e.fav) }; g.transfers.landed.tryEmit(place to e.path.parent()); shell.say(if (e.fav) "${e.name} isn’t a favorite any more" else "${e.name} is a favorite") } }
            if (filled) Item("Show in its folder", Ic.files) { shell.folder(place, e.path.parent()) }
            if (e.dir && LocalRoom.current.two) Item("Open beside", Ic.open) { shell.open(BesidePane(Spot(place, e.path))) }
            Rule()
            Item("Copy to", Ic.copy) { shell.open(moveTo(g, shell, place, listOf(e), false, vm), on = filled) }
            if (!root) {
                Item("Move to", Ic.move) { shell.open(moveTo(g, shell, place, listOf(e), true, vm), on = filled) }
                Item("Rename", Ic.edit) { renaming = true }
            }
            if (!filled) Item("Details", if (e.dir) Ic.files else Ic.file) { shell.open(FilePane(place, e)) }
            if (!root) { Rule(); Item("Delete", Ic.trash, danger = true) { deleting = true } }
        }
    }
    val own = vm ?: if (renaming || deleting) androidx.lifecycle.viewmodel.compose.viewModel(key = "net:$place") { FilesViewModel(g.places.fs(place)) } else null
    if (renaming) NameAsk("Rename", "Rename", e.name, { renaming = false }) { n ->
        try {
            g.places.fs(place).move(e.path, join(e.path.parent(), n))
            g.transfers.landed.tryEmit(place to e.path.parent())
            onGone()
            null
        } catch (x: Exception) {
            if (x is CancellationException) throw x
            said(x, p?.name)
        }
    }
    if (deleting && own != null) DeleteAsk(own, place, listOf(e)) { deleting = false; onGone() }
}
