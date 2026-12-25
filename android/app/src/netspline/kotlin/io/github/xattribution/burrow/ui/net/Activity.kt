@file:OptIn(ExperimentalMaterial3Api::class)

package io.github.xattribution.burrow.ui.net

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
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
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.unit.dp
import io.github.xattribution.burrow.core.FileChange
import io.github.xattribution.burrow.core.Share
import io.github.xattribution.burrow.core.ShareEvent
import io.github.xattribution.burrow.core.TrashItem
import io.github.xattribution.burrow.data.Place
import io.github.xattribution.burrow.graph
import kotlinx.coroutines.async
import kotlinx.coroutines.awaitAll
import kotlinx.coroutines.coroutineScope

private class Event(val key: String, val ts: Long, val place: String, val label: String, val note: String, val changes: List<FileChange> = emptyList(), val share: Share? = null, val kinds: Set<String> = emptySet())

private val VERB = mapOf("added" to "added", "modified" to "changed", "deleted" to "deleted")
private val DID = mapOf("view" to "opened", "download" to "downloaded", "zip" to "downloaded as zip", "upload" to "got files", "incomplete" to "got only a part of the files")

/** What the same thing happened to in one folder, close together, is one line. */
private fun changes(place: String, name: String, rows: List<FileChange>): List<Event> {
    class G(val kind: String, val dir: String, val items: MutableList<FileChange>)
    val out = mutableListOf<G>()
    for (c in rows.sortedByDescending { it.ts }) {
        val g = out.lastOrNull { it.kind == c.kind && it.dir == c.path.parent() && it.items.last().ts - c.ts < 5400 }
        if (g != null) g.items += c else out += G(c.kind, c.path.parent(), mutableListOf(c))
    }
    return out.map { g ->
        val one = g.items.singleOrNull()
        Event(place + g.items[0].id, g.items[0].ts, place, "${one?.name ?: plural(g.items.size, "file")} ${VERB[g.kind] ?: g.kind}", "In ${g.dir.replace("/", " / ").ifEmpty { "the top folder" }} on $name", g.items)
    }
}

/** One person at one link, close together. */
private fun visits(place: String, links: Map<String, Share>, rows: List<ShareEvent>): List<Event> {
    class G(val share: String, val ip: String, val bad: Boolean, val ts: Long, var last: Long, val did: MutableList<String>)
    val out = mutableListOf<G>()
    for (e in rows.sortedByDescending { it.ts }) {
        val bad = e.kind == "password-fail"
        val g = out.lastOrNull { it.share == e.share && it.ip == e.ip && it.bad == bad && it.last - e.ts < 5400 }
        if (g == null) out += G(e.share, e.ip, bad, e.ts, e.ts, mutableListOf(e.kind)) else { g.last = e.ts; if (e.kind !in g.did) g.did.add(0, e.kind) }
    }
    return out.map { g ->
        val s = links[g.share]
        val name = s?.let(::labelOf) ?: "A link"
        Event("$place${g.share}${g.ts}${g.ip}", g.ts, place, if (g.bad) "Wrong password for $name" else "$name ${g.did.joinToString(" and ") { DID[it] ?: it }}", "Link" + if (g.ip.isEmpty()) "" else ", from ${g.ip}", share = s, kinds = g.did.toSet())
    }
}

/** What changed in the folders and who opened the links, day by day, on all devices. */
@Composable
fun ActivityPage() {
    val ctx = LocalContext.current
    val g = ctx.graph
    val shell = LocalShell.current
    val places by g.places.list.collectAsState()
    var kind by rememberSaveable { mutableStateOf("") }
    var days by rememberSaveable { mutableStateOf(7) }
    var where by rememberSaveable { mutableStateOf("") }
    var all by remember { mutableStateOf<List<Event>?>(null) }
    var pulled by remember { mutableStateOf(false) }
    var tick by remember { mutableStateOf(0) }
    val sources = remember(places) { g.net.sources() }
    LaunchedEffect(kind, days, where, tick, sources.map { it.id to (it as? Place.Device)?.device?.asleep }) {
        val since = System.currentTimeMillis() / 1000 - days * 86400L
        all = g.net.each(sources.filter { where.isEmpty() || it.id == where }) { p, api ->
            val files = if (kind == "links") emptyList() else changes(p.id, p.name, api.changes(since, limit = 1000))
            val links = if (kind == "files") emptyList() else {
                val shares = links(api).associateBy { it.id }
                // asked link by link: the list of all visits is for the browser
                val seen = coroutineScope { shares.values.filter { it.lastAccess > since || it.takesFiles }.take(20).map { s -> async { api.shareEvents(s.id).map { it.copy(share = s.id) } } }.awaitAll().flatten() }
                visits(p.id, shares, seen.filter { it.ts > since })
            }
            files + links
        }.flatMap { it.second.orEmpty() }.sortedByDescending { it.ts }
        pulled = false
    }
    PullToRefreshBox(pulled, { pulled = true; tick++ }, Modifier.fillMaxSize()) {
        LazyColumn(Modifier.fillMaxSize(), contentPadding = PaddingValues(start = lineEdge, end = lineEdge, top = if (LocalRoom.current.rail) 8.dp else 0.dp, bottom = 24.dp)) {
            item {
                Column(Modifier.padding(horizontal = 10.dp)) {
                    Top("Activity")
                    Segments(listOf("" to "All", "files" to "Files", "links" to "Links"), kind, { all = null; kind = it })
                    Row(Modifier.padding(top = 8.dp), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        Select(listOf(1 to "Last 24 hours", 7 to "Last 7 days", 30 to "Last 30 days", 180 to "Last 180 days"), days, "Time", Modifier.weight(1f)) { all = null; days = it }
                        if (sources.size > 1) Select(listOf("" to "All devices") + sources.map { it.id to it.name }, where, "Device", Modifier.weight(1f)) { all = null; where = it }
                    }
                }
            }
            val list = all
            if (list == null) { item { Column(Modifier.padding(top = 44.dp)) { Ghosts(6, 38.dp) } }; return@LazyColumn }
            if (list.isEmpty()) item { Empty("Nothing happened in this time") }
            for ((d, es) in list.groupBy { day(it.ts) }) {
                item { Head(d.cap(), Modifier.padding(start = 10.dp, top = 22.dp, bottom = 4.dp)) }
                itemsIndexed(es, key = { _, e -> e.key }) { i, e ->
                    Column {
                        if (i > 0) Hairline(Modifier.padding(start = 62.dp, end = 10.dp))
                        val c = e.changes
                        val gone = c.firstOrNull()?.kind == "deleted"
                        Line(e.label, note = e.note, value = clock(ctx, e.ts), lead = {
                            when {
                                c.size == 1 -> Pic(e.place, c[0].entry().let { if (gone) it.copy(kind = if (it.kind == "image") "doc" else it.kind) else it }, Modifier.size(38.dp), 25.dp)
                                c.isNotEmpty() -> Box(Modifier.size(38.dp), contentAlignment = Alignment.Center) { FolderIcon(34.dp) }
                                else -> Tile(if ("password-fail" in e.kinds) Ic.lock else if (e.share?.takesFiles == true) Ic.inbox else Ic.link, 38.dp, dim = true)
                            }
                        }) {
                            when {
                                e.share != null -> shell.open(LinkPane(e.place, e.share, "Activity"))
                                c.size == 1 && !gone && !c[0].dir -> shell.open(FilePane(e.place, c[0].entry()))
                                c.isNotEmpty() -> shell.folder(e.place, c[0].path.parent())
                            }
                        }
                        val pics = if (gone || c.size < 2) emptyList() else c.map { it.entry() }.filter { it.kind == "image" }.take(4)
                        if (pics.size > 1) Row(Modifier.padding(start = 62.dp, bottom = 10.dp), horizontalArrangement = Arrangement.spacedBy(8.dp)) { pics.forEach { Pic(e.place, it, Modifier.size(56.dp), 24.dp) } }
                    }
                }
            }
        }
    }
}

/** What was deleted in the last 30 days, on every device that is on. */
@Composable
fun TrashPage() {
    val ctx = LocalContext.current
    val g = ctx.graph
    val shell = LocalShell.current
    var all by remember { mutableStateOf<List<Pair<Place, TrashItem>>?>(null) }
    var pulled by remember { mutableStateOf(false) }
    var tick by remember { mutableStateOf(0) }
    var ending by remember { mutableStateOf<Pair<Place, TrashItem>?>(null) }
    LaunchedEffect(tick) {
        all = g.net.each { _, api -> api.trash() }.flatMap { (p, l) -> l.orEmpty().map { p to it } }.sortedByDescending { it.second.deleted }.take(300)
        pulled = false
    }
    PullToRefreshBox(pulled, { pulled = true; tick++ }, Modifier.fillMaxSize()) {
        LazyColumn(Modifier.fillMaxSize(), contentPadding = PaddingValues(start = lineEdge, end = lineEdge, top = if (LocalRoom.current.rail) 8.dp else 0.dp, bottom = 24.dp)) {
            item { Top("Recently deleted", Modifier.padding(horizontal = 10.dp)) }
            val list = all
            if (list == null) { item { Ghosts(6, 38.dp) }; return@LazyColumn }
            if (list.isEmpty()) item { Empty("Nothing was deleted in the last 30 days") }
            itemsIndexed(list, key = { _, x -> x.first.id + x.second.id }) { i, (p, t) ->
                Column {
                    if (i > 0) Hairline(Modifier.padding(start = 62.dp, end = 10.dp))
                    val menu = rememberMenu()
                    Line(t.name, note = "${t.path.parent().replace("/", " / ").ifEmpty { p.name }} on ${p.name}, ${ago(ctx, t.deleted).replaceFirstChar { it.lowercase() }}", lines = 1,
                        lead = { Box(Modifier.size(38.dp), contentAlignment = Alignment.Center) { if (t.dir) FolderIcon(34.dp) else LeadIcon(Ic.kind(kindOf(t.name))) } },
                        end = {
                            Button("Put back", { g.scope.launchSafe(shell) { val to = g.net.on(p.id) { it.restore(t.id) }; g.transfers.landed.tryEmit(p.id to to.parent()); shell.say("${t.name} is back", "Show") { shell.folder(p.id, to.parent()) }; tick++ } })
                            Box { IconBtn(Ic.more, "More for ${t.name}", { menu.open = true }, tint = look.ink2); Menu(menu) { Item("Delete for good", Ic.trash, danger = true) { ending = p to t } } }
                        })
                }
            }
        }
    }
    ending?.let { (p, t) -> Confirm("Delete ${t.name} for good?", null, "Delete", { ending = null }) { g.scope.launchSafe(shell) { g.net.on(p.id) { it.purge(t.id) }; tick++ } } }
}
