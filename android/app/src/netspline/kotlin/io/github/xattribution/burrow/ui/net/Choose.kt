package io.github.xattribution.burrow.ui.net

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.offset
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.layout.layout
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import io.github.xattribution.burrow.core.Entry
import io.github.xattribution.burrow.core.Listing
import io.github.xattribution.burrow.data.Place
import io.github.xattribution.burrow.graph
import io.github.xattribution.burrow.ui.common.Load
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.delay

/**
 * Choosing a folder on any device: the ones used last, a search over all of them, one level
 * at a time, and a new folder where it is needed. The same wherever a folder is asked for.
 */
class ChoosePane(
    title: String, private val action: String, at: Spot?,
    /** Also the phone's own storage and connected shares, for copies. */
    private val anywhere: Boolean = false,
    /** Stay on this one device. */
    private val only: String? = null,
    /** Folders of the phone itself. */
    private val phone: Boolean = false,
    /** Reading is enough there. */
    private val reading: Boolean = false,
    /** What is being moved, above the list. */
    private val start: String? = null,
    private val bad: (Spot) -> Boolean = { false },
    private val done: (Spot) -> Unit,
) : Pane(title) {
    private var at by mutableStateOf(at ?: only?.let { Spot(it, "") })
    private var find by mutableStateOf("")

    @Composable
    override fun Body() {
        val g = LocalContext.current.graph
        val shell = LocalShell.current
        val here = at?.takeIf { g.places.get(it.place) != null }
        var list by remember { mutableStateOf<Load<Listing>>(Load.Loading) }
        var found by remember { mutableStateOf<List<Pair<Place, Entry>>?>(null) }
        var tick by remember { mutableStateOf(0) }
        var naming by remember { mutableStateOf(false) }
        LaunchedEffect(here, tick) {
            naming = false
            if (here == null) return@LaunchedEffect
            val slow = list
            if (slow !is Load.Loading) { delay(1); list = Load.Loading }
            list = try { Load.Ready(g.places.fs(here.place).ls(here.path)) } catch (e: Exception) { if (e is CancellationException) throw e; Load.Failed(said(e, g.places.nameOf(here.place))) }
        }
        val sources = g.net.sources().filter { only == null || it.id == only }
        LaunchedEffect(find) {
            val q = find.trim()
            if (q.isEmpty()) { found = null; return@LaunchedEffect }
            delay(200)
            found = g.net.each(sources) { _, api -> api.search(q) }.flatMap { (p, r) -> r?.entries.orEmpty().filter { it.dir && it.name.contains(q, ignoreCase = true) }.map { p to it } }.take(40)
        }
        val up = { at = here?.let { h -> if (h.path.isNotEmpty()) h.copy(path = h.path.parent()) else if (only != null) h else null } }
        BackHandler(here != null && !(only != null && here.path.isEmpty())) { up() }
        val l = (list as? Load.Ready)?.value
        val isBurrow = here != null && g.places.fs(here.place).isBurrow
        val whole = here != null && (here.path.isNotEmpty() || !isBurrow)
        val usable = whole && l != null && (reading || l.canWrite) && !bad(here!!)
        Column(Modifier.fillMaxSize().padding(horizontal = 16.dp)) {
            if (start != null) Note(start, Modifier.padding(top = 6.dp), lines = 2)
            if (!phone) Search(find, { find = it }, "Search folders", Modifier.padding(top = 12.dp))
            Row(Modifier.fillMaxWidth().padding(top = 8.dp).heightIn(min = 48.dp), verticalAlignment = Alignment.CenterVertically) {
                if (here != null && !(only != null && here.path.isEmpty())) IconBtn(Ic.up, "Up one folder", { find = ""; up() }, Modifier.offset(x = (-8).dp))
                Text(if (here == null) (if (phone) "This phone" else "All devices") else here.path.base().ifEmpty { g.places.nameOf(here.place) }, Modifier.weight(1f), style = Type.mBold, maxLines = 1, overflow = TextOverflow.Ellipsis)
                if (whole && l?.canWrite == true) Button("New folder", { naming = true }, kind = Btn.LINK, icon = Ic.newfolder)
            }
            LazyColumn(Modifier.weight(1f).outsetLines()) {
                if (naming && here != null) item { NewHere(here) { at = here.copy(path = join(here.path, it)) } }
                val hits = found
                when {
                    hits != null && find.isNotBlank() -> {
                        if (hits.isEmpty()) item { Note("No folder has that name", Modifier.padding(10.dp)) }
                        items(hits, key = { it.first.id + it.second.path }) { (p, e) -> Folder(e.name, listOf(p.name, e.path.parent().replace("/", " / ")).filter { it.isNotEmpty() }.joinToString(" / ")) { find = ""; at = Spot(p.id, e.path) } }
                    }
                    here == null -> {
                        val places = g.places.list.value.filter { p -> if (phone) p is Place.Phone else p in sources || anywhere && p !is Place.All && p !is Place.Device && p !is Place.Home }
                        val last = if (phone) emptyList() else g.net.usedLast()
                        if (last.isNotEmpty()) {
                            item { Head("Used last", Modifier.padding(start = 10.dp, top = 6.dp)) }
                            items(last, key = { "l" + it.place + it.path }) { s -> Folder(s.path.base(), g.places.nameOf(s.place)) { at = s } }
                            item { Head("Devices", Modifier.padding(start = 10.dp, top = 18.dp)) }
                        }
                        items(places, key = { it.id }) { p ->
                            val off = (p as? Place.Device)?.device?.asleep == true
                            Line(p.name, lead = { LeadIcon(placeIcon(p)) }, value = if (off) "Offline" else null, dim = off, go = !off, min = 52.dp, onClick = if (off) null else ({ at = Spot(p.id, "") }))
                        }
                    }
                    l != null -> {
                        val dirs = l.entries.filter { it.dir }
                        if (dirs.isEmpty() && !naming) item { Note("No folders in here", Modifier.padding(10.dp)) }
                        items(dirs, key = { it.path }) { e -> Folder(e.name) { at = here.copy(path = e.path) } }
                    }
                    list is Load.Failed -> item { Row(Modifier.padding(10.dp), verticalAlignment = Alignment.CenterVertically) { Trouble((list as Load.Failed).message, Modifier.weight(1f)); Button("Try again", { tick++ }) } }
                    else -> item { Ghosts(5, 30.dp, 48.dp) }
                }
            }
            val into = if (here == null) "" else here.path.base().ifEmpty { g.places.nameOf(here.place) }
            val label = when { !whole -> "Choose a folder"; l != null && !reading && !l.canWrite -> "Nothing can be added here"; else -> "$action $into" }
            Button(label, { shell.close(this@ChoosePane); done(here!!) }, Modifier.padding(top = 8.dp, bottom = 20.dp), kind = Btn.PRIMARY, big = true, enabled = usable)
        }
    }

    @Composable
    private fun Folder(name: String, note: String? = null, onClick: () -> Unit) = Line(name, note = note, lead = { FolderIcon(30.dp) }, go = true, min = 48.dp, lines = 1, onClick = onClick)

    @Composable
    private fun NewHere(at: Spot, onMade: (String) -> Unit) {
        val g = LocalContext.current.graph
        val run = rememberRun()
        var name by remember { mutableStateOf("") }
        val make = { if (name.isNotBlank()) run.go { run.error = null; val e = makeFolder(g, at, name.trim()); if (e == null) onMade(name.trim()) else throw IllegalStateException(e) } }
        Row(Modifier.padding(horizontal = 10.dp, vertical = 6.dp), verticalAlignment = Alignment.Top) {
            Box(Modifier.heightIn(min = 46.dp), contentAlignment = Alignment.Center) { FolderIcon(30.dp) }
            Field(name, { name = it }, Modifier.weight(1f).padding(horizontal = 12.dp).then(remembersFocus()), name = "Name of the new folder", example = "Name", error = run.error, actions = KeyboardActions(onDone = { make() }))
            Button("Create", make, enabled = name.isNotBlank(), busy = run.busy)
        }
    }
}

/** Lines bring a margin for their chosen fill; their text still starts on the sheet's edge. */
fun Modifier.outsetLines() = layout { m, c ->
    val x = 10.dp.roundToPx()
    val p = m.measure(c.copy(maxWidth = c.maxWidth + 2 * x, minWidth = c.minWidth.let { if (it == c.maxWidth) it + 2 * x else it }))
    layout(c.maxWidth, p.height) { p.place(-x, 0) }
}

/** The folder something will go to, and the way to another. */
@Composable
fun FolderField(at: Spot?, label: String, note: String? = null, only: String? = null, onChange: (Spot) -> Unit) {
    val g = LocalContext.current.graph
    val shell = LocalShell.current
    Column(Modifier.padding(top = 18.dp)) {
        Label(label)
        Row(
            Modifier.fillMaxWidth().clip(Round.fill).background(look.field).border(1.dp, look.fieldLine, Round.fill)
                .clickable(role = Role.Button) { shell.open(ChoosePane(label, label, if (note == null) at else null, only = only, done = onChange), on = true) }.heightIn(min = 62.dp).padding(horizontal = 15.dp, vertical = 8.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            FolderIcon(30.dp)
            Column(Modifier.weight(1f).padding(horizontal = 14.dp)) {
                Text(at?.path?.base() ?: "Choose a folder", maxLines = 1, overflow = TextOverflow.Ellipsis)
                if (at != null) Note(note ?: (listOf(g.places.nameOf(at.place)) + at.path.parent().split('/').filter { it.isNotEmpty() }).joinToString(" / "), lines = 1)
            }
            if (at != null) Text("Change", style = Type.mBold, color = look.accentInk)
        }
    }
}
