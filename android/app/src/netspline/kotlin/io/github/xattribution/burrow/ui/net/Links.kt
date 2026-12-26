@file:OptIn(ExperimentalMaterial3Api::class)

package io.github.xattribution.burrow.ui.net

import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.pulltorefresh.PullToRefreshBox
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.unit.dp
import io.github.xattribution.burrow.core.Share
import io.github.xattribution.burrow.data.Place
import io.github.xattribution.burrow.graph

/** Every link on every device: what they lead to, and what came of them. */
@Composable
fun LinksPage() {
    val g = LocalContext.current.graph
    val shell = LocalShell.current
    val places by g.places.list.collectAsState()
    val version by g.net.linkVersion.collectAsState()
    var all by remember { mutableStateOf(g.net.links) }
    var away by remember { mutableStateOf<List<Place>>(emptyList()) }
    var only by rememberSaveable { mutableStateOf("") }
    var pulled by remember { mutableStateOf(false) }
    LaunchedEffect(places.filterIsInstance<Place.Device>().map { it.id to it.device.asleep }, version) {
        val got = g.net.each { _, api -> links(api) }
        away = got.filter { it.second == null }.map { it.first }
        val gone = away.map { it.id }.toSet()
        all = (got.flatMap { (p, l) -> l.orEmpty().map { p.id to it } } + all.orEmpty().filter { it.first in gone }).sortedByDescending { it.second.created }.also { g.net.links = it }
        pulled = false
    }
    val two = LocalRoom.current.rail
    PullToRefreshBox(pulled, { pulled = true; g.net.linksChanged() }, Modifier.fillMaxSize()) {
        LazyColumn(Modifier.fillMaxSize(), contentPadding = PaddingValues(start = lineEdge, end = lineEdge, top = if (two) 8.dp else 0.dp, bottom = 24.dp)) {
            item {
                Column(Modifier.padding(horizontal = 10.dp)) {
                    Top("Links") { Button("Receive files", { shell.open(ReceivePane(g.net.usedLast().firstOrNull())) }, icon = Ic.inbox) }
                    if (all.orEmpty().let { l -> l.any { it.second.takesFiles } && l.any { !it.second.takesFiles } }) Segments(listOf("" to "All", "out" to "Sharing", "in" to "Receiving"), only, { only = it }, stretch = false)
                }
            }
            val some = all?.filter { (_, s) -> only.isEmpty() || s.takesFiles == (only == "in") }
            if (some == null) item { Column(Modifier.padding(top = 20.dp)) { Ghosts(5) } }
            else {
                val (on, off) = some.partition { it.second.state == "active" }
                val section = { name: String, list: List<Pair<String, Share>> ->
                    if (list.isNotEmpty()) {
                        item { if (off.isNotEmpty()) Head(name, Modifier.padding(start = 10.dp, top = 22.dp, bottom = 4.dp)) }
                        itemsIndexed(list, key = { _, x -> x.first + x.second.id }) { i, (p, s) -> Column { if (i > 0) Hairline(Modifier.padding(start = 62.dp, end = 10.dp)); LinkLine(p, s) } }
                    }
                }
                if (on.isEmpty() && off.isEmpty()) item { Empty("No links yet", null, "Show files", Ic.link) { shell.go(Dest.FILES) } }
                section("On", on)
                section("Off", off.take(30))
                val gone = away.filter { (it as? Place.Device)?.device?.kind !in setOf("android", "ios") && (g.places.server() == null || some.any { l -> l.first == it.id }) }
                if (gone.isNotEmpty()) item { Column(Modifier.padding(horizontal = 10.dp, vertical = 24.dp)) { gone.forEach { p -> Note(if ((p as? Place.Device)?.device?.asleep == true) "${p.name} is offline, so its links don’t open." else "${p.name} didn’t answer, so its links aren’t listed.") } } }
            }
        }
    }
}

@Composable
private fun LinkLine(place: String, s: Share) {
    val g = LocalContext.current.graph
    val shell = LocalShell.current
    val on = s.state == "active"
    val where = when {
        s.waiting -> "Waits for ${deviceOf(g, place, s)}"
        s.mode == "collection" -> "${plural(s.items, "item")} on ${g.places.nameOf(place)}"
        s.outside -> "Into the uploads of ${g.places.nameOf(place)}"
        s.takesFiles -> "Into ${placeOf(g, place, s.path)}"
        s.device.isNotEmpty() -> "From ${(if (s.dir) s.path else s.path.parent()).base()} on ${deviceOf(g, place, s)}"
        else -> "From ${placeOf(g, place, if (s.dir) s.path.ifEmpty { "" } else s.path.parent())}"
    }
    val got = if (s.takesFiles) { if (s.received > 0) "${plural(s.received, "file")} arrived" else null } else if (s.downloads > 0) plural(s.downloads, "download") else null
    Line(
        labelOf(s), note = where, lead = { if (s.dir && !s.takesFiles) androidx.compose.foundation.layout.Box(Modifier.size(38.dp), contentAlignment = androidx.compose.ui.Alignment.Center) { FolderIcon(34.dp) } else Tile(if (s.takesFiles) Ic.inbox else if (s.mode == "collection") Ic.files else Ic.kind(kindOf(s.path)), 38.dp, dim = true) },
        value = got, go = true, dim = !on, lines = 1, chosen = LocalRoom.current.two && (shell.panes().firstOrNull() as? LinkPane)?.isOf(place, s.id) == true,
    ) { shell.open(LinkPane(place, s, "Links")) }
}
