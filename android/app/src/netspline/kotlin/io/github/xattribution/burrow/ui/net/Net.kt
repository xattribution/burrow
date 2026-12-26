package io.github.xattribution.burrow.ui.net

import android.content.Context
import io.github.xattribution.burrow.AppGraph
import io.github.xattribution.burrow.core.AccountDevice
import io.github.xattribution.burrow.core.Arrival
import io.github.xattribution.burrow.core.BurrowApi
import io.github.xattribution.burrow.core.FileChange
import io.github.xattribution.burrow.core.Entry
import io.github.xattribution.burrow.core.Inbound
import io.github.xattribution.burrow.core.Listing
import io.github.xattribution.burrow.core.MoreTime
import io.github.xattribution.burrow.core.Share
import io.github.xattribution.burrow.core.Way
import io.github.xattribution.burrow.core.serverName
import io.github.xattribution.burrow.graph
import io.github.xattribution.burrow.data.Link
import io.github.xattribution.burrow.data.Place
import io.github.xattribution.burrow.data.Places
import io.github.xattribution.burrow.ui.common.Load
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.async
import kotlinx.coroutines.awaitAll
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withTimeoutOrNull
import java.util.WeakHashMap

/** A link that takes files, on the device [place]. */
class In(val place: String, val link: Inbound)

/** An AI's wish for more time, on the server [place]. */
data class Wish(val place: String, val ask: MoreTime)

/** A folder on a device. */
data class Spot(val place: String, val path: String)

/**
 * What this edition knows across devices, kept while the app runs: what comes in through
 * links, what is being asked, the folders of each device, and the folders used last.
 */
class Net private constructor(val g: AppGraph) {
    val inbound = MutableStateFlow<List<In>?>(null)
    val wishes = MutableStateFlow<List<Wish>>(emptyList())

    /** Devices that were off or didn't answer when [inbound] was read. */
    val missing = MutableStateFlow<List<String>>(emptyList())
    val roots = MutableStateFlow<Map<String, Load<Listing>>>(emptyMap())
    /** Requests to join whose digits are up on the new device. */
    val opened: MutableSet<String> = java.util.Collections.synchronizedSet(mutableSetOf())

    /** What was read last, so that coming back to Files shows it at once. */
    var favorites: List<Pair<String, Entry>> = emptyList()
    var latest: List<Pair<String, FileChange>>? = null
    var links: List<Pair<String, Share>>? = null

    /** Counts up when a link was made or changed here, so the list is read again. */
    val linkVersion = MutableStateFlow(0)
    fun linksChanged() { linkVersion.value++ }
    private val reading = Mutex()

    /** The Burrow this phone is paired with and the account's devices, the ones that answer first. */
    fun sources(): List<Place> = g.places.burrows.filter { it !is Place.Home || g.device.current != null }.sortedBy { (it as? Place.Device)?.device?.asleep == true }

    suspend fun <T> on(place: String, block: suspend (BurrowApi) -> T): T = (g.places.conn(place) ?: throw IllegalStateException("That device isn’t on your account any more.")).use(block)

    /** Asks every device that is on, at the same time; null where one didn't answer. */
    suspend fun <T> each(from: List<Place> = sources(), ask: suspend (Place, BurrowApi) -> T): List<Pair<Place, T?>> = coroutineScope {
        from.map { p ->
            async {
                p to if ((p as? Place.Device)?.device?.asleep == true) null else try {
                    withTimeoutOrNull(25_000) { on(p.id) { ask(p, it) } }
                } catch (e: Exception) {
                    if (e is CancellationException) throw e
                    null
                }
            }
        }.awaitAll()
    }

    /** What comes in and what is asked, read afresh. */
    suspend fun read() = reading.withLock {
        val got = each { p, api -> api.receives() to if (p is Place.Device && p.device.runsAccount) api.moreTime() else emptyList() }
        missing.value = got.filter { it.second == null }.map { it.first.id }
        val away = missing.value.toSet()
        // what a device that is off said last still holds
        inbound.value = (got.flatMap { (p, v) -> v?.first.orEmpty().map { In(p.id, it) } } + inbound.value.orEmpty().filter { it.place in away && g.places.get(it.place) != null }).sortedByDescending { it.link.share.created }
        wishes.value = got.flatMap { (p, v) -> v?.second.orEmpty().map { Wish(p.id, it) } }
    }

    suspend fun answer(w: Wish, yes: Boolean) {
        on(w.place) { it.answerMoreTime(w.ask.share, yes) }
        wishes.value = wishes.value - w
    }

    suspend fun root(place: String) {
        val r = try { Load.Ready(g.places.fs(place).ls("")) } catch (e: Exception) { if (e is CancellationException) throw e; Load.Failed(said(e, g.places.nameOf(place))) }
        // folders seen before stay when the device doesn't answer
        if (r is Load.Ready || roots.value[place] !is Load.Ready) roots.value = roots.value + (place to r)
    }

    private val prefs = g.app.getSharedPreferences("net", Context.MODE_PRIVATE)

    /** The folders things went to last, newest first. */
    fun usedLast(): List<Spot> = prefs.getString("folders", null)?.split('\n')?.mapNotNull { l -> l.split('\t').takeIf { it.size == 2 }?.let { Spot(it[0], it[1]) } }.orEmpty().filter { g.places.get(it.place) != null }

    fun used(s: Spot) {
        if (s.path.isEmpty() || g.places.conn(s.place) == null) return
        prefs.edit().putString("folders", (listOf(s) + usedLast().filter { it != s }).take(4).joinToString("\n") { it.place + "\t" + it.path }).apply()
    }

    companion object {
        private val all = WeakHashMap<AppGraph, Net>()
        fun of(g: AppGraph): Net = synchronized(all) { all.getOrPut(g) { Net(g) } }
    }
}

val AppGraph.net: Net get() = Net.of(this)

/** For what goes on after its button is gone, on the main thread like all that a screen shows; [shell] says what went wrong. */
fun CoroutineScope.launchSafe(shell: Shell, block: suspend () -> Unit) = launch(Dispatchers.Main) {
    try {
        block()
    } catch (e: Exception) {
        if (e is CancellationException) throw e
        shell.say(said(e))
    }
}

fun CoroutineScope.launchQuiet(block: suspend () -> Unit) = launch(Dispatchers.Main) { try { block() } catch (e: Exception) { if (e is CancellationException) throw e } }

// ---- words for devices and links, as in the browser ----

fun kindWord(kind: String) = when (kind) { "windows" -> "Windows PC"; "mac" -> "Mac"; "linux" -> "Linux computer"; "nas" -> "NAS"; "android" -> "Android phone"; "ios" -> "iPhone or iPad"; "web" -> "Browser"; else -> "Device" }

/** How a device is connected. */
fun linkWords(d: AccountDevice, l: Link, ctx: Context): String = when {
    d.isThis -> "This phone"
    l is Link.Online -> when (l.way) {
        Way.HOME -> "Home network"
        Way.TAILSCALE -> "Tailscale"
        Way.VPN -> "VPN"
        Way.DIRECT -> "Direct"
        Way.RELAY -> if (d.cloudflare) "Cloudflare" else ctx.graph.account.let { a -> "Through " + a.state.value.server.let { if (it.isEmpty() || it == a.defaultServer) "Netspline Connect" else serverName(it) } }
    }
    d.online -> "On"
    d.lastSeen > 0 -> "Offline since ${whenAt(ctx, d.lastSeen)}"
    else -> "Offline"
}

/** All links of a device: those that take files with a code are kept in a list of their own there. */
suspend fun links(api: BurrowApi): List<Share> = api.shares().let { all -> all + api.receives().map { it.share }.filter { r -> all.none { it.id == r.id } } }

fun labelOf(s: Share) = s.label.ifBlank { s.path.base() }
val MOVING = setOf("looking", "sending", "connecting", "waiting", "paused", "queued", "running", "copying")

/** Nothing has come for a quarter of an hour, and something is missing. */
fun Arrival.stands(now: Long = System.currentTimeMillis() / 1000) = state in setOf("waiting", "sending") && updated > 0 && now - updated > 15 * 60

fun newsOf(i: In, a: Arrival, where: String): String {
    val who = a.who.ifBlank { "Someone" }
    val part = "${a.filesDone} of ${plural(a.files, "file")} arrived in $where."
    return when {
        a.state == "left" -> "$who stopped sending. $part"
        a.state != "done" -> "$who hasn’t sent anything for a while. $part"
        else -> "$who sent ${plural(a.filesDone, "file")} to $where" + if (a.failed > 0) ", except ${plural(a.failed, "file")}" else ""
    }
}

/** The server whose address links to anything on the account can have, if the account has one of its own. */
fun Places.server(): Place.Device? = list.value.filterIsInstance<Place.Device>().firstOrNull { it.device.runsAccount }

/** The device a link on [place] leads to. */
fun deviceOf(g: AppGraph, place: String, s: Share): String =
    if (s.device.isEmpty()) g.places.nameOf(place) else g.account.state.value.devices.firstOrNull { it.id == s.device }.let { if (it == null) "a removed device" else if (it.isThis) "this phone" else it.name }

/** Where a link leads or takes files to. */
fun placeOf(g: AppGraph, place: String, path: String) = "${path.base().ifEmpty { "a folder" }} on ${if (place == Place.PHONE) "this phone" else g.places.nameOf(place)}"
