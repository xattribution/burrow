package io.github.xattribution.burrow.ui.net

import android.app.DownloadManager
import android.content.Intent
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.material3.Icon
import androidx.compose.material3.Text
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
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import io.github.xattribution.burrow.AppGraph
import io.github.xattribution.burrow.core.Arrival
import io.github.xattribution.burrow.core.db.Transfer
import io.github.xattribution.burrow.data.Place
import io.github.xattribution.burrow.graph
import io.github.xattribution.burrow.work.SAVED_IN
import io.github.xattribution.burrow.work.saveToPhone
import io.github.xattribution.burrow.work.unplace
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.withContext

/** One thing on its way or done, the same shape for a file this phone sends and for files someone sends to a link. */
class Move(
    val id: String, val state: String, val dir: Boolean, val kind: String, val name: String, val line: String,
    val bytes: Long, val done: Long, val files: Long = 0, val filesDone: Long = 0, val speed: Long = 0, val left: Long = 0,
    /** In place of the numbers: why it waits, or that it is being put in place. */
    val note: String? = null, val trouble: String? = null, val why: String = "Stopped", val at: Long = 0,
    val open: ((Shell) -> Unit)? = null, val again: Pair<String, suspend () -> Unit>? = null, val pause: (suspend () -> Unit)? = null, val resume: (suspend () -> Unit)? = null,
    val stop: (suspend () -> Unit)? = null, val forget: (suspend () -> Unit)? = null,
    /** This phone has the only copy, of [Transfer]. */
    val kept: Transfer? = null,
) {
    val moving get() = state in MOVING
}

fun giftOf(g: AppGraph, i: In, a: Arrival): Move {
    val s = i.link.share
    val act: (String) -> suspend () -> Unit = { v -> { g.net.on(i.place) { it.arrival(s.id, a.id, v) }; g.net.read() } }
    val own = s.mode == "receive" // a file drop's sender decides alone
    val one = a.files == 1L && a.saved.size == 1 && a.saved[0].contains('.')
    val there = "${size(a.bytesDone)} of ${size(a.bytes)}"
    return Move(
        i.place + a.id, a.state, dir = !one, kind = if (one) kindOf(a.saved[0]) else "", name = if (a.saved.isEmpty()) labelOf(s) else a.saved[0] + if (a.saved.size > 1) " and ${a.saved.size - 1} more" else "",
        line = "From ${a.who.ifBlank { "someone" }} to ${if (s.outside) "the uploads of ${g.places.nameOf(i.place)}" else placeOf(g, i.place, s.path)}", bytes = a.bytes, done = a.bytesDone, files = a.files, filesDone = a.filesDone, speed = a.speed, left = a.left,
        note = if (a.state == "waiting") "Waiting for the sender, $there are there" else null, trouble = if (a.failed > 0 && a.state !in MOVING) "${if (a.state == "done") "Done" else "Stopped"}, except ${plural(a.failed, "file")}" else null,
        why = if (a.state == "left") "Stopped by the sender" else "Stopped by you", at = a.updated, open = if (s.outside) null else ({ it.folder(i.place, s.path) }),
        again = if (own && a.state == "stopped") "Let it go on" to act("resume") else null, pause = if (own) act("pause") else null, resume = if (own) act("resume") else null, stop = if (own) act("stop") else null, forget = if (own) act("forget") else null,
    )
}

/** How fast the phone's own transfers go: the queue only knows how far they are. */
private class Pace {
    private class At(val bytes: Long, val ms: Long, val speed: Long)
    private val was = HashMap<Long, At>()
    fun of(t: Transfer): Long {
        val now = System.currentTimeMillis()
        val a = was[t.id]
        if (a == null || t.done_bytes < a.bytes) { was[t.id] = At(t.done_bytes, now, 0); return 0 }
        if (now - a.ms < 900) return a.speed
        val v = (t.done_bytes - a.bytes) * 1000 / (now - a.ms)
        was[t.id] = At(t.done_bytes, now, if (a.speed == 0L) v else (a.speed * 2 + v) / 3)
        return was[t.id]!!.speed
    }
}

private fun ofQueue(g: AppGraph, t: Transfer, speed: Long): Move {
    val (place, dir) = unplace(t.remote_dir)
    val there = if (dir.startsWith("@share/")) "a link on ${g.places.nameOf(place)}" else if (dir.isEmpty()) g.places.nameOf(place) else placeOf(g, place, dir)
    val away = g.places.nameOf(place)
    val sending = t.direction == "up" || t.direction == "put"
    val kept = sending && (t.direction == "put" || t.local_uri.startsWith("file:"))
    val line = when (t.direction) {
        "down" -> "From $there to $SAVED_IN"
        "copy", "move" -> unplace(t.local_uri).let { (p, path) -> "From ${if (path.contains('/')) placeOf(g, p, path.parent()) else g.places.nameOf(p)} to $there" }
        else -> "From this phone to $there"
    }
    val forget: suspend () -> Unit = { g.db.transferQueries.remove(t.id); g.transfers.changed.value++ }
    return Move(
        "q${t.id}", if (t.state == "failed") "failed" else t.state, dir = t.size < 0 && t.direction in setOf("copy", "move"), kind = kindOf(t.name), name = t.name, line = line, bytes = t.size, done = t.done_bytes, speed = if (t.state == "running") speed else 0,
        note = when {
            t.state == "running" && sending && t.size > 0 && t.done_bytes >= t.size -> "Saving on $away"
            t.state == "running" && t.size < 0 -> size(t.done_bytes)
            t.state == "queued" -> if (t.result.isEmpty()) "Waiting" else "Waiting for $away" + if (t.done_bytes > 0 && t.size > 0) ", ${size(t.done_bytes)} of ${size(t.size)} are there" else ""
            else -> null
        },
        trouble = if (t.state == "failed") t.result.replace('\'', '’').trimEnd('.').cap() + "." else null, at = t.updated,
        open = if (t.state != "done") null else if (t.direction == "down") ({ it.said = null; g.app.startActivity(Intent(DownloadManager.ACTION_VIEW_DOWNLOADS).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)) }) else if (dir.startsWith("@")) null else ({ it.folder(place, dir) }),
        again = if (t.state == "failed") (if (t.incomplete != 0L) "Send as a copy" else "Try again") to { g.outbox.retry(t.id) } else null, stop = if (kept) null else ({ g.outbox.discard(t.id) }), forget = if (kept && t.state != "done") null else forget, kept = t.takeIf { kept && it.state != "done" },
    )
}

/** Keeps what comes in fresh while it is on screen. */
@Composable
fun Watching() {
    val g = LocalContext.current.graph
    LaunchedEffect(Unit) { while (true) { runCatching { g.net.read() }; delay(2000) } }
}

@Composable
fun TransfersPage() {
    val g = LocalContext.current.graph
    val shell = LocalShell.current
    val inbound by g.net.inbound.collectAsState()
    val missing by g.net.missing.collectAsState()
    val changed by g.transfers.changed.collectAsState()
    val pace = remember { Pace() }
    var tick by remember { mutableStateOf(0) }
    Watching()
    LaunchedEffect(Unit) { while (true) { delay(1000); tick++ } }
    val queue = remember(changed, tick) { (g.db.transferQueries.recent(60).executeAsList() + g.db.transferQueries.kept().executeAsList()).distinctBy { it.id } }
    val all = queue.map { ofQueue(g, it, pace.of(it)) } + inbound.orEmpty().flatMap { i -> i.link.arrivals.map { giftOf(g, i, it) } }
    val now = all.filter { it.moving }
    val over = all.filter { !it.moving }.sortedByDescending { it.at }
    val open = inbound.orEmpty().filter { it.link.share.state == "active" }
    LazyColumn(Modifier.fillMaxSize(), contentPadding = PaddingValues(start = lineEdge, end = lineEdge, top = if (LocalRoom.current.rail) 8.dp else 0.dp, bottom = 24.dp)) {
        item { Top("Transfers", Modifier.padding(horizontal = 10.dp)) { Button("Receive files", { shell.open(ReceivePane(g.net.usedLast().firstOrNull())) }, icon = Ic.inbox) } }
        if (inbound == null && all.isEmpty()) { item { Ghosts(4, 38.dp, 76.dp) }; return@LazyColumn }
        if (all.isEmpty() && open.isEmpty()) item { Empty("Nothing is on its way", icon = Ic.swap) }
        group("On the way", now) { MoveRow(it) }
        if (open.isNotEmpty()) {
            item { Head("Waiting for files", Modifier.padding(start = 10.dp, top = 22.dp, bottom = 4.dp)) }
            itemsIndexed(open, key = { _, i -> "w" + i.place + i.link.share.id }) { n, i ->
                val s = i.link.share
                Column {
                    if (n > 0) Hairline(Modifier.padding(start = 62.dp, end = 10.dp))
                    Line(labelOf(s), note = if (s.outside) "Into the uploads of ${g.places.nameOf(i.place)}" else "Into ${placeOf(g, i.place, s.path)}", lead = { Tile(Ic.inbox, 38.dp, dim = true) }, value = if (s.expires > 0) "Until ${day(s.expires)}" else "No end", go = true, lines = 1) { shell.open(LinkPane(i.place, s, "Transfers")) }
                }
            }
        }
        group("Done", over) { MoveRow(it) }
        val gone = missing.mapNotNull { g.places.get(it) }.filter { (it as? Place.Device)?.device?.kind !in setOf("android", "ios") }
        if (gone.isNotEmpty()) item { Column(Modifier.padding(horizontal = 10.dp, vertical = 24.dp)) { gone.forEach { Note("${it.name} ${if ((it as? Place.Device)?.device?.asleep == true) "is offline" else "didn’t answer"}, so what it receives isn’t listed.") } } }
    }
}

private fun LazyListScope.group(name: String, list: List<Move>, row: @Composable (Move) -> Unit) {
    if (list.isEmpty()) return
    item { Head(name, Modifier.padding(start = 10.dp, top = 22.dp, bottom = 4.dp)) }
    itemsIndexed(list, key = { _, m -> m.id }) { i, m -> Column { if (i > 0) Hairline(Modifier.padding(start = 62.dp, end = 10.dp)); row(m) } }
}

@Composable
fun MoveRow(m: Move) {
    val ctx = LocalContext.current
    val g = ctx.graph
    val shell = LocalShell.current
    val scope = rememberCoroutineScope()
    val more = rememberMenu()
    var discarding by remember { mutableStateOf(false) }
    val act = { f: suspend () -> Unit -> scope.launchSafe(shell) { f() }; Unit }
    val opens = m.open.takeIf { !m.moving }
    Row(
        Modifier.fillMaxWidth().clip(Round.fill).let { if (opens != null) it.clickable(role = Role.Button) { runCatching { opens(shell) }.onFailure { x -> shell.say(said(x)) } } else it }.heightIn(min = 68.dp).padding(start = 10.dp, end = 2.dp, top = 9.dp, bottom = 9.dp),
        verticalAlignment = if (m.moving) Alignment.Top else Alignment.CenterVertically,
    ) {
        Box(Modifier.size(38.dp), contentAlignment = Alignment.Center) { if (m.dir) FolderIcon(34.dp) else Icon(Ic.kind(m.kind), null, Modifier.size(26.dp), tint = look.ink2) }
        Column(Modifier.weight(1f).padding(start = 14.dp, end = 8.dp)) {
            Text(m.name, maxLines = 2, overflow = TextOverflow.Ellipsis)
            Note(m.line, lines = 2)
            if (m.moving) {
                val part = if (m.bytes > 0) m.done.toFloat() / m.bytes else null
                Bar(part, Modifier.padding(vertical = 6.dp).semantics { contentDescription = "${m.name}, ${((part ?: 0f) * 100).toInt()} percent" })
                val there = "${size(m.done)} of ${size(m.bytes)}"
                Note(m.note ?: when {
                    m.state == "paused" -> "Paused at $there"
                    m.bytes <= 0 -> if (m.files > 0) "${m.filesDone} of ${plural(m.files, "file")}" else "Looking at the files"
                    else -> listOf(there, if (m.speed > 0) "${size(m.speed)}/s" else "", if (m.speed > 0) timeLeft(if (m.left > 0) m.left else (m.bytes - m.done) / m.speed) else "").filter { it.isNotEmpty() }.joinToString(", ")
                }, lines = 3)
            } else if (m.trouble != null) {
                Note(m.trouble, color = look.bad)
                if (m.again != null) Button(m.again.first, { act(m.again.second) }, Modifier.padding(top = 8.dp))
            } else if (m.again != null) Button(m.again.first, { act(m.again.second) }, Modifier.padding(top = 8.dp))
        }
        if (m.moving) {
            if (m.state == "paused") m.resume?.let { IconBtn(Ic.play, "Go on with ${m.name}", { act(it) }) } else m.pause?.let { IconBtn(Ic.pause, "Pause ${m.name}", { act(it) }) }
            m.stop?.let { f -> IconBtn(Ic.x, "Stop ${m.name}", { act(f); shell.say("Stopped ${m.name}") }) }
        } else {
            if (m.trouble == null) Column(horizontalAlignment = Alignment.End, verticalArrangement = Arrangement.Center) { Note(if (m.state == "done") size(m.done) else m.why); Note(ago(ctx, m.at)) }
            m.forget?.let { f -> IconBtn(Ic.x, "Take ${m.name} off the list", { act(f) }, tint = look.ink2) }
        }
        val t = m.kept
        if (t != null) Box {
            IconBtn(Ic.more, "More for ${m.name}", { more.open = true }, tint = look.ink2)
            Menu(more) {
                if (t.state == "queued") Item("Try now", Ic.retry) { g.outbox.retry(t.id) }
                Item("Keep it on this phone", Ic.download) { act { withContext(Dispatchers.IO) { g.saveToPhone(t) }; shell.say("${t.name} is in $SAVED_IN") } }
                Rule()
                Item(if (t.direction == "put") "Discard the change" else "Don’t send it", Ic.trash, danger = true) { discarding = true }
            }
        }
        if (discarding && t != null) Confirm("Discard ${t.name}?", if (t.direction == "put") "The change you made to it is lost for good." else "It isn’t sent, and the copy kept for sending is deleted.", "Discard", { discarding = false }) { g.outbox.discard(t.id) }
    }
}
