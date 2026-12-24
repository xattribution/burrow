package io.github.xattribution.burrow.core

import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext
import okhttp3.OkHttpClient
import java.util.concurrent.atomic.AtomicBoolean

/**
 * Reaching one other device of the account: sets up the channel's key when it is
 * missing, and picks the way there. On the same network it goes straight to the
 * device; otherwise through the Connect server. The channel inside is the same either
 * way, so a change of path doesn't interrupt anything.
 */
class DeviceReach(
    private val account: AccountClient,
    val id: String,
    private val scope: CoroutineScope,
    /** On Wi-Fi or Ethernet, where the device's home address may answer. */
    private val nearby: () -> Boolean,
    base: OkHttpClient = OkHttpClient(),
) {
    enum class Path { HOME, RELAY }

    private val lock = Mutex()
    private var cached: Pair<DeviceKeys, BurrowApi>? = null
    private val relay = account.relayBase(id)
    private val transport = DeviceTransport({ device()?.presence?.pins.orEmpty().toSet() }, relay.substringBeforeLast('/') + "/", account::relayHeaders, base)
    @Volatile private var near: String? = null
    @Volatile private var knocked = 0L
    @Volatile private var enrolled = 0L
    private val looking = AtomicBoolean(false)
    private val _path = MutableStateFlow<Path?>(null)

    /** How the last request got there; null before the first, and after one that didn't. */
    val path: StateFlow<Path?> = _path

    private fun device() = account.state.value.devices.firstOrNull { it.id == id }
    private val name get() = device()?.name ?: "That device"

    /** The server is connected and says the device isn't. */
    private fun asleep() = account.state.value.online && device()?.online == false

    private val routes = object : Routes {
        override suspend fun prepare() {
            if (near == null && nearby() && System.currentTimeMillis() - knocked > (if (asleep()) 5_000 else 60_000)) knock()
        }

        override fun candidates() = listOfNotNull(near, relay.takeUnless { asleep() })

        override fun succeeded(base: String) {
            _path.value = if (base == relay) Path.RELAY else Path.HOME
        }

        override fun failed(base: String) {
            if (base == near) {
                near = null
                knocked = 0
            }
        }
    }

    private suspend fun knock() {
        val p = device()?.presence ?: return
        near = DeviceTransport.knock(p.lan.orEmpty().take(8), p.pins.orEmpty().toSet())
        knocked = System.currentTimeMillis()
    }

    /** The phone moved to another network: look for the way again. */
    fun networkChanged() {
        near = null
        knocked = 0
        cached?.second?.channel?.forgetRoute()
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
        try {
            val r = try {
                agreed(block)
            } catch (e: NotPairedException) {
                // it forgot the key, or its database was restored: set it up again, once
                account.saveDeviceKeys(id, null)
                agreed(block)
            }
            shorten()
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
        }
    }

    /** While requests go through the server, looks for the straight way now and then. */
    private fun shorten() {
        if (_path.value != Path.RELAY || !nearby() || System.currentTimeMillis() - knocked < 60_000 || !looking.compareAndSet(false, true)) return
        scope.launch {
            try {
                knock()
                near?.let { b -> cached?.second?.channel?.useRoute(b) }
            } finally {
                looking.set(false)
            }
        }
    }
}
