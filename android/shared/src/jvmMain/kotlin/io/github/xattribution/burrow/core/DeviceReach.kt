package io.github.xattribution.burrow.core

import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext
import okhttp3.OkHttpClient
import java.util.concurrent.ConcurrentHashMap
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicInteger

/**
 * Reaching one other device of the account: sets up the channel's key when it is
 * missing, and picks the way there: over the home network, a VPN such as Tailscale, or
 * through the Connect server (see [Ways]). The channel inside is the same whichever it
 * is, so a change of path doesn't interrupt anything.
 */
class DeviceReach(
    private val account: AccountClient,
    val id: String,
    private val scope: CoroutineScope,
    /** On Wi-Fi, Ethernet or a VPN, where one of the device's own addresses may answer. */
    private val nearby: () -> Boolean,
    base: OkHttpClient = OkHttpClient(),
) {
    object Path {
        val HOME = Way.HOME
        val RELAY = Way.RELAY
    }

    private val lock = Mutex()
    private var cached: Pair<DeviceKeys, BurrowApi>? = null
    private val relay = account.relayBase(id)
    private val transport = DeviceTransport({ device()?.presence?.pins.orEmpty().toSet() }, relay.substringBeforeLast('/') + "/", account::relayHeaders, base, ::saw)
    @Volatile private var near: Answer? = null
    private val kinds = ConcurrentHashMap<String, Way>()
    private val measures = ConcurrentHashMap<Way, Measure>()
    @Volatile private var far = false // the server is the quicker way, although near answers
    @Volatile private var compared = false
    @Volatile private var trial = false
    @Volatile private var tried = 0L
    @Volatile private var peeked = 0L
    private val using = AtomicInteger()
    private val guarding = AtomicBoolean(false)
    @Volatile private var knocked = 0L
    @Volatile private var enrolled = 0L
    private val looking = AtomicBoolean(false)
    private val _path = MutableStateFlow<Way?>(null)

    /** How the last request got there; null before the first, and after one that didn't. */
    val path: StateFlow<Way?> = _path

    /** The address requests go to right now. */
    val base: String? get() = channel?.activeBase
    private val channel get() = cached?.second?.channel

    private fun device() = account.state.value.devices.firstOrNull { it.id == id }
    private val name get() = device()?.name ?: "That device"

    /** The server is connected and says the device isn't. */
    private fun asleep() = account.state.value.online && device()?.online == false

    private val routes = object : Routes {
        override suspend fun prepare() {
            if (near == null && nearby() && System.currentTimeMillis() - knocked > (if (asleep()) 5_000 else 60_000)) knock()
        }

        override fun candidates() = listOfNotNull(near?.address, relay.takeUnless { asleep() }).let { if (far || trial) it.reversed() else it }

        override fun succeeded(base: String) {
            if (base != relay) _path.value = kinds[base] ?: Way.DIRECT else if (!trial) _path.value = Way.RELAY
        }

        override fun failed(base: String) {
            far = false
            trial = false
            if (base == near?.address) {
                near = null
                knocked = 0
            }
        }
    }

    private suspend fun knock() {
        val p = device()?.presence ?: return
        near = DeviceTransport.knock(p.lan.orEmpty().take(8), p.pins.orEmpty().toSet())?.also { kinds[it.address] = it.way }
        knocked = System.currentTimeMillis()
    }

    private suspend fun answers(address: String) = DeviceTransport.knock(listOf(address), device()?.presence?.pins.orEmpty().toSet()) != null

    /** The phone moved to another network: look for the way again. */
    fun networkChanged() {
        val was = near
        forget()
        measures.clear()
        tried = 0
        peeked = 0
        // else what is under way there would wait for minutes
        if (was != null && transport.busyThere) scope.launch { if (!answers(was.address) && !answers(was.address)) transport.cut() }
    }

    private fun forget() {
        near = null
        far = false
        trial = false
        compared = false
        knocked = 0
        channel?.forgetRoute()
    }

    /** Finds out how the device is connected when nothing was opened on it yet, for a screen that shows it. */
    suspend fun peek() {
        val now = System.currentTimeMillis()
        if (using.get() > 0 || transport.busyAnywhere || now - peeked < 60_000 || device() == null) return
        peeked = now
        if (nearby()) knock() else near = null
        _path.value = near?.way?.takeUnless { far } ?: if (account.state.value.online && !asleep()) Way.RELAY else null
        near?.takeUnless { far }?.let { channel?.useRoute(it.address) }
    }

    private suspend fun api(): BurrowApi = lock.withLock {
        val (list, me) = account.membership() ?: throw AccountException("This phone isn't on an account.")
        val peer = list.devices[id] ?: throw AccountException("That device isn't on this account.")
        val keys = account.deviceKeys(id)
        cached?.takeIf { it.first === keys }?.second?.let { return it }
        val k = keys ?: setUp(me, peer.keys)
        // devices compare lists whenever they talk; a session with one that has another list isn't used until that is settled
        val ch = BurrowChannel(transport, routes, k, check = { if (it.roster != settled && !account.sameList(id, it.roster)) throw ListsDiffer(it.roster!!) })
        BurrowApi(ch).also { cached = k to it }
    }

    private suspend fun setUp(me: Identity, peer: PublicKeys): DeviceKeys {
        routes.prepare()
        var last: Exception? = null
        for (base in routes.candidates()) {
            repeat(2) { again ->
                try {
                    // the other end takes each time only once, and only a newer one
                    enrolled = maxOf(System.currentTimeMillis(), enrolled + 1)
                    val r = withContext(ioDispatcher) { enroll(transport, base, me, peer, enrolled) }
                    account.saveDeviceKeys(id, r.keys)
                    routes.succeeded(base)
                    return r.keys
                } catch (e: UnreachableException) {
                    routes.failed(base)
                    last = e
                    return@repeat
                } catch (e: EnrollRefusedException) {
                    if (e.status == 409 && again == 0) return@repeat
                    throw when (e.status) {
                        401, 404 -> AccountException("$name doesn't recognize this phone yet. Try again in a moment.")
                        else -> e
                    }
                }
            }
        }
        throw last ?: UnreachableException("no way there")
    }

    private class ListsDiffer(val theirs: RosterHead) : Exception()

    /** A list of that device's that was compared and is part of ours. */
    @Volatile private var settled: RosterHead? = null

    private val settling = Mutex()

    private suspend fun <T> agreed(block: suspend (BurrowApi) -> T): T {
        // either list can grow while the two are compared, so once may not be enough
        repeat(4) {
            try {
                return block(api())
            } catch (e: ListsDiffer) {
                settle(e.theirs)
            }
        }
        throw UnreachableException("the device lists keep changing")
    }

    /** Once for all requests that wait for it, over a session of its own that asks for nothing but the lists. */
    private suspend fun settle(theirs: RosterHead) = settling.withLock {
        if (theirs != settled && !account.sameList(id, theirs)) {
            val keys = account.deviceKeys(id) ?: throw NotPairedException("no key")
            account.reconcile(id, theirs, BurrowApi(BurrowChannel(transport, routes, keys)))
            settled = theirs
        }
    }

    /** Runs [block] against the device. */
    suspend fun <T> use(block: suspend (BurrowApi) -> T): T {
        account.loaded()
        using.incrementAndGet()
        guard()
        try {
            val r = try {
                agreed(block)
            } catch (e: NotPairedException) {
                // it forgot the key, or its database was restored: set it up again, once
                account.saveDeviceKeys(id, null)
                agreed(block)
            }
            look()
            return r
        } catch (e: NotPairedException) {
            _path.value = null
            throw AccountException("$name doesn't let this phone in.")
        } catch (e: UnreachableException) {
            _path.value = null
            val s = account.state.value
            throw when {
                asleep() || (e.cause ?: e) is DeviceAsleepException || e is DeviceAsleepException -> DeviceAsleepException("$name is asleep or off.")
                !s.online -> DeviceAsleepException("Can't reach $name. Check the internet connection.")
                else -> DeviceAsleepException("Can't reach $name right now.")
            }
        } finally {
            using.decrementAndGet()
        }
    }

    /**
     * While not on the home network, looks for a better way about each minute in use. A VPN
     * can lead through a server of its own that is slower than ours.
     */
    private fun look() {
        val p = _path.value ?: return
        val wait = if (p == Way.RELAY || compared) Ways.LOOK_EVERY else Ways.FIRST_LOOK
        if (p == Way.HOME || trial || !nearby() || System.currentTimeMillis() - knocked < wait.inWholeMilliseconds || !looking.compareAndSet(false, true)) return
        scope.launch {
            try {
                val was = near
                knock()
                val ch = channel ?: return@launch
                val found = near ?: return@launch
                if (found.way == Way.HOME) {
                    far = false
                    ch.useRoute(found.address)
                    return@launch
                }
                val loaded = transport.busyAnywhere
                val ask = "/api/device/roster?after=${account.membership()?.first?.entries?.size ?: return@launch}"
                if (ch.activeBase == relay) {
                    // connecting is not enough: something has to come through as well
                    val there = ch.ping(found.address, ask)
                    if (there == null) {
                        far = true
                        return@launch
                    }
                    val m = measure(found.way).apply { pinged(there); fresh() }
                    if (!loaded) measure(Way.RELAY).rtt = ch.ping(relay, ask)
                    far = Ways.beats(measure(Way.RELAY), m, 1.2, loaded)
                    if (!far) {
                        compared = false
                        ch.useRoute(found.address)
                    }
                } else {
                    if (was != null && ch.activeBase == was.address) near = was // one VPN address is as good as another
                    compared = true
                    if (asleep()) return@launch
                    val at = near ?: found
                    val m = measure(at.way)
                    if (!loaded) {
                        measure(Way.RELAY).pinged(ch.ping(relay, ask) ?: return@launch)
                        m.rtt = ch.ping(at.address, ask)
                    }
                    if (!loaded && m.rtt == null || Ways.beats(measure(Way.RELAY), m, 1.5, loaded)) {
                        far = true
                        ch.useRoute(relay)
                    }
                }
            } finally {
                looking.set(false)
            }
        }
    }

    private fun measure(w: Way) = measures.getOrPut(w) { Measure() }

    /** What a transfer that is under way at [base] gets. A slow VPN has the next part go through the server, to compare. */
    private fun saw(base: String, rate: Double) {
        val way = if (base == relay) Way.RELAY else kinds[base] ?: return
        val m = measure(way).apply { saw(rate) }
        if (way == Way.RELAY) {
            if (trial && m.known) settle()
        } else if (way != Way.HOME && !trial && !far && m.known && m.rate < Ways.ENOUGH && !asleep()) {
            val server = measure(Way.RELAY).apply { fresh() }
            if (server.known) {
                if (!Ways.beats(server, m, 1.5, loaded = true)) return
                far = true
            } else {
                if (System.currentTimeMillis() - tried < Ways.RETRY_OTHER.inWholeMilliseconds) return
                tried = System.currentTimeMillis()
                trial = true
            }
            channel?.useRoute(relay)
        }
    }

    private fun settle() {
        val n = near
        trial = false
        if (n == null || Ways.beats(measure(Way.RELAY), measure(n.way), 1.5, loaded = true)) {
            far = n != null
            _path.value = Way.RELAY
        } else channel?.useRoute(n.address)
    }

    /** Watches what goes straight to the device: TCP alone takes minutes to notice that the other end is gone. */
    private fun guard() {
        if (!guarding.compareAndSet(false, true)) return
        scope.launch {
            var idle = 0
            var fails = 0
            var wait = Ways.STALL.inWholeMilliseconds
            try {
                while (idle < 5) {
                    delay(1000)
                    if (using.get() > 0 || transport.busyAnywhere) idle = 0 else idle++
                    if (trial && (idle > 2 || System.currentTimeMillis() - tried > 20_000)) settle()
                    if (idle == 0) look()
                    if (!transport.busyThere || System.currentTimeMillis() - transport.moved < Ways.STALL.inWholeMilliseconds) {
                        fails = 0
                        wait = Ways.STALL.inWholeMilliseconds
                    } else if (System.currentTimeMillis() - transport.moved >= wait) {
                        val at = near?.address
                        if (at != null && answers(at)) {
                            fails = 0
                            wait = minOf(2 * wait, 60_000)
                        } else if (++fails > 1) {
                            fails = 0
                            forget()
                            transport.cut()
                        }
                    }
                }
            } finally {
                guarding.set(false)
            }
        }
    }
}
