@file:OptIn(ExperimentalTime::class)

package io.github.xattribution.burrow.core

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.NonCancellable
import kotlinx.coroutines.cancelAndJoin
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.delay
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.collectLatest
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext
import kotlinx.coroutines.withTimeoutOrNull
import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import kotlin.random.Random
import kotlin.time.Clock
import kotlin.time.ExperimentalTime

// This device's membership of an account: signing in, being approved, keeping
// the verified device list, and hearing about changes. account.go does the same for
// a computer or a NAS.

/** Where the account's files are kept. [SECRETS] holds keys: seal it with the platform's keystore. */
interface AccountStore {
    fun read(name: String): ByteArray?

    /** Replaces the file in one step; null deletes it. */
    fun write(name: String, data: ByteArray?)

    companion object {
        const val STATE = "account"
        const val SECRETS = "account-keys"

        /** The Connect server the person chose. Not part of the account: signing out keeps it. */
        const val SERVER = "server"
    }
}

enum class AccountPhase {
    /** Not on an account. */
    WELCOME,

    /** The browser is open. */
    SIGNIN,

    /** Signed in, waiting for one of the account's devices (or a code) to let this one in. */
    APPROVE,

    /**
     * Back in with a recovery code. A removal made after the code was made can be hidden
     * from this device, so it uses nobody and tells nobody anything until the person has
     * looked at the list ([AccountClient.confirmDevices]).
     */
    CHECK,
    READY,

    /** Another device took this one off the account. */
    REMOVED,
}

/** A device on the account's verified list, with what it last said about itself. */
data class AccountDevice(
    val id: String, val kind: String, val manager: Boolean, val isThis: Boolean,
    val online: Boolean, val lastSeen: Long, val presence: Presence, private val current: Boolean = false,
    /** Taking it off the account ends the recovery code. */
    val endsCode: Boolean = false,
    /** What goes through the server between it and this phone passes Cloudflare. */
    val cloudflare: Boolean = false,
) {
    /** Known to be off or away. While this phone has no connection itself, nothing is known. */
    val asleep: Boolean get() = !online && current

    val name: String get() = presence.name.ifBlank { "New " + kindName(kind) }

    /** The NAS the account runs on. A NAS that only joined is never a manager. */
    val runsAccount: Boolean get() = kind == "nas" && manager

    /** It shares folders. A phone never does. */
    val hasFiles: Boolean get() = !isThis && kind != "android" && kind != "ios" && presence.folders > 0
}

/** What a kind of device is called in a sentence. */
fun kindName(kind: String): String = when (kind) {
    "windows" -> "PC"
    "mac" -> "Mac"
    "linux" -> "Linux computer"
    "nas" -> "NAS"
    "android" -> "phone"
    "ios" -> "iPhone or iPad"
    else -> "device"
}

/** Someone's new device asking to be let in. */
data class PendingJoin(val id: String, val kind: String, val created: Long, val ip: String)

enum class Recovery {
    /** No code works. */
    NONE,

    /** Made by this phone, and not written down as far as it knows. */
    UNSAVED,
    SAVED,

    /** Made by another device, which knows whether it was saved. */
    ELSEWHERE,

    /** It works, but it was used, or the device that made it is gone: time for a new one. */
    REPLACE,
}

/** A device this one let in, and the digits it accepted: the new device asks the person to compare them. */
data class Approved(val id: String, val kind: String, val digits: String)

data class AccountState(
    /** The saved account is still being read and checked. */
    val loading: Boolean = false,
    val phase: AccountPhase = AccountPhase.WELCOME,
    /** Something is being asked of the server for the screen being shown. */
    val busy: Boolean = false,
    /** Connected to the Connect server, so what is said about devices is current. */
    val online: Boolean = false,
    /** The account's Connect server; without an account, the one signing in goes to. */
    val server: String = "",
    /** The ways to sign in a server the person chose had when it was chosen; null for the usual one. */
    val providers: List<String>? = null,
    val email: String = "",
    val provider: String = "",
    val plan: Plan = Plan(),
    val relay: RelayUse = RelayUse(),
    val name: String = "",
    val id: String = "",
    val manager: Boolean = false,
    /** Why signing in or being approved didn't work. */
    val error: String? = null,
    /** Six digits to type on another device, once someone opened this one's request there. */
    val digits: String? = null,
    /**
     * The account's list has this device on it. Whether one of the person's own devices
     * put it there only they can say, by comparing [digits], so nothing is used or shared until they do.
     */
    val confirm: Boolean = false,
    /** Someone turned the request down before any digits were shown; the person decides about another ([AccountClient.tryAgain]). */
    val retry: Boolean = false,
    /**
     * An attempt ended after its digits were shown. Another device may have put this one
     * on the list all the same, so the person looks there before the next one.
     */
    val brokeOff: Boolean = false,
    /** The server is the person's own NAS and can let this device in: the page for it, in any browser. "" otherwise. */
    val approveAt: String = "",
    /** The account runs on a NAS, which is on it as a manager and can't be taken off. */
    val onNas: Boolean = false,
    /** No device on the account can let others in, a NAS alone for example: only a code or starting over helps. */
    val nobody: Boolean = false,
    /** Let in from here just now, until [AccountClient.closeApproved]. */
    val approved: Approved? = null,
    /** This device is the only one that can let others in, and others stay when it leaves. */
    val lastManager: Boolean = false,
    /** This device came back with the recovery code: offer a new one, until [AccountClient.closeOffer]. */
    val offerCode: Boolean = false,
    /** Something about the device list is wrong. */
    val alert: String? = null,
    /** Something the person should know once, like their recovery code no longer working. */
    val notice: String? = null,
    val recovery: Recovery = Recovery.NONE,
    /** The device that made the recovery code, when it was another one. */
    val recoveryBy: String = "",
    val devices: List<AccountDevice> = emptyList(),
    val joins: List<PendingJoin> = emptyList(),
) {
    val onAccount: Boolean get() = phase == AccountPhase.READY || phase == AccountPhase.CHECK
}

@Serializable
private class SavedDevice(val online: Boolean = false, @SerialName("last_seen") val lastSeen: Long = 0, val presence: Presence = Presence(), val cloudflare: Boolean = false)

@Serializable
private class SavedState(
    val server: String = "", val account: String = "", val email: String = "", val provider: String = "", val name: String = "",
    val entries: List<RosterEntry> = emptyList(), val recovery: Boolean = false, val removed: Boolean = false,
    /** Signed in but not on the list yet. */
    val pending: SignedIn? = null,
    val devices: Map<String, SavedDevice> = emptyMap(),
    val check: Boolean = false,
    /** Id of the recovery key this device came back with. */
    @SerialName("used_code") val usedCode: String = "",
    @SerialName("offer_code") val offerCode: Boolean = false,
)

@Serializable
private class SavedKey(@Serializable(Bytes::class) val id: ByteArray, @Serializable(Bytes::class) val key: ByteArray)

@Serializable
private class SavedSignin(val verifier: String, val state: String, val until: Long)

@Serializable
private class SavedAsk(val join: String, val seq: Int, val head: String, val digits: String)

/**
 * A key that may be on an account's list although this device doesn't use it: taken off
 * there as soon as possible. Until [until] another device may still put it there.
 */
@Serializable
private class SavedLeft(@Serializable(Bytes::class) val seed: ByteArray, val server: String, val account: String, val until: Long = 0)

@Serializable
private class SavedSecrets(
    @Serializable(Bytes::class) val seed: ByteArray? = null, val signin: SavedSignin? = null, val keys: Map<String, SavedKey> = emptyMap(),
    /** The approval whose digits were shown, so closing the app doesn't lose what they vouch for. */
    val ask: SavedAsk? = null,
    /** Hashes of the entries that put this device on a list, noted before they are sent: the answer can get lost. */
    val signed: Set<String> = emptySet(),
    val left: List<SavedLeft> = emptyList(),
    @SerialName("broke_off") val brokeOff: Boolean = false,
)

/** A Connect server the person chose instead of the one the build has. */
@Serializable
private class ChosenServer(val url: String, val providers: List<String> = emptyList())

private data class Inner(
    /** Where signing in goes ([ChosenServer], else the build's). [server] is the one in use, which a join code can set. */
    val home: String = "", val providers: List<String>? = null,
    val loading: Boolean = false,
    val me: Identity? = null,
    val signin: SavedSignin? = null,
    val pending: SignedIn? = null,
    val ask: SavedAsk? = null,
    val signed: Set<String> = emptySet(), val left: List<SavedLeft> = emptyList(),
    val confirm: Boolean = false, val retry: Boolean = false, val brokeOff: Boolean = false, val nobody: Boolean = false, val notice: String? = null,
    val check: Boolean = false, val usedCode: String = "", val offerCode: Boolean = false, val approved: Approved? = null,
    /** Devices whose list contradicts this one's. */
    val forks: Set<String> = emptySet(),
    val roster: Roster? = null,
    val server: String = "", val email: String = "", val provider: String = "", val name: String = "",
    val recovery: Boolean = false, val removed: Boolean = false,
    val busy: Boolean = false, val online: Boolean = false,
    val plan: Plan = Plan(), val relay: RelayUse = RelayUse(), val cloudflare: Boolean = false,
    val error: String? = null, val digits: String? = null, val alert: String? = null,
    val devices: Map<String, SavedDevice> = emptyMap(),
    val joins: List<JoinRequest> = emptyList(),
    val keys: Map<String, DeviceKeys> = emptyMap(),
) {
    val phase: AccountPhase
        get() = when {
            removed -> AccountPhase.REMOVED
            roster != null -> if (check) AccountPhase.CHECK else AccountPhase.READY
            pending != null -> AccountPhase.APPROVE
            signin != null -> AccountPhase.SIGNIN
            else -> AccountPhase.WELCOME
        }

    /** Off any account, or before one. A key that may have made it onto a list isn't dropped, or nobody could take it off. */
    fun blank(server: String = home) = Inner(
        home = home, providers = providers, name = name, server = server,
        left = if (pending != null && (signed.isNotEmpty() || ask != null)) left + SavedLeft(me!!.seed(), this.server, pending.account, if (ask != null) nowSeconds() + ASK_LIFE else 0) else left,
    )

    fun view(): AccountState {
        val myId = me?.id.orEmpty()
        return AccountState(
            loading = loading, phase = phase, busy = busy, online = online, email = email, provider = provider, plan = plan, relay = relay, name = name, id = myId,
            manager = roster?.devices?.get(myId)?.manager == true, error = error, digits = digits,
            alert = alert ?: if (forks.isEmpty()) null else "One of your devices was given a different device list than this phone. It no longer connects to them. Remove devices you don't recognize, or sign out and in again.",
            confirm = confirm, retry = retry, brokeOff = brokeOff, nobody = nobody,
            // only a page of the server the person signed in to
            approveAt = pending?.approveAt?.takeIf { it.startsWith("$server/") }.orEmpty(), onNas = roster?.devices?.values.orEmpty().any { it.kind == "nas" && it.manager }, notice = notice, approved = approved, offerCode = offerCode && !check,
            lastManager = roster != null && !removed && roster.onlyManager(myId),
            recovery = when {
                roster?.hasCode != true -> Recovery.NONE
                roster.recoveryBy !in roster || roster.recovery!!.id == usedCode -> Recovery.REPLACE
                roster.recoveryBy != myId -> Recovery.ELSEWHERE
                recovery -> Recovery.SAVED
                else -> Recovery.UNSAVED
            },
            server = if (phase == AccountPhase.WELCOME || phase == AccountPhase.REMOVED) home else server, providers = providers,
            recoveryBy = roster?.takeIf { it.hasCode }?.recoveryBy.orEmpty().let { by -> if (by.isEmpty() || by == myId) "" else devices[by]?.presence?.name?.ifBlank { null } ?: "another device" },
            devices = if (removed) emptyList() else roster?.devices?.values.orEmpty().map { m ->
                val d = devices[m.id] ?: SavedDevice()
                val mine = m.id == myId
                AccountDevice(m.id, m.kind, m.manager, mine, mine || (online && d.online), d.lastSeen, if (mine) d.presence.copy(name = name) else d.presence, online,
                    endsCode = !mine && roster!!.hasCode && (roster.recoveryBy == m.id || roster.recoveryBy !in roster), cloudflare = cloudflare || d.cloudflare)
            }.sortedWith(compareBy({ !it.isThis }, { it.name.lowercase() }, { it.id })),
            joins = joins.map { PendingJoin(it.id, it.kind, it.created, it.ip) },
        )
    }
}

/** Nobody else could let a device in, and others stay when this one leaves. */
private fun Roster.onlyManager(id: String) = devices.size > 1 && devices.values.filter { it.manager }.map { it.id } == listOf(id)

/** How long digits that were shown can still lead to an entry on the list. */
private const val ASK_LIFE = 10 * 60L

class AccountClient(
    private val store: AccountStore,
    private val http: ConnectHttp,
    defaultServer: String,
    private val kind: String,
    defaultName: String,
    private val model: String,
    private val version: String,
    private val scope: CoroutineScope,
    /** The app's own link scheme ("netspline"), for the way back from the browser and for join links. */
    private val scheme: String,
) {
    /** The Connect server this build signs in to. The person can choose another, and a join code can name one. */
    val defaultServer: String = serverUrl(defaultServer) ?: defaultServer

    private val fresh = chosen().let { Inner(home = it?.url ?: this.defaultServer, providers = it?.providers, name = defaultName, server = it?.url ?: this.defaultServer) }

    // reading and checking the list takes a moment, so it doesn't happen where the app starts
    private val s = MutableStateFlow(fresh.copy(loading = store.read(AccountStore.SECRETS) != null))
    private val loaded = CompletableDeferred<Unit>()
    private val _state = MutableStateFlow(s.value.view())
    val state: StateFlow<AccountState> = _state

    private val saving = Mutex()
    private val rosterLock = Mutex() // one change or refresh of the list at a time
    private val active = MutableStateFlow(false)
    private val nudged = Channel<Unit>(Channel.CONFLATED)
    private val approvals = MutableStateFlow<Map<String, Approving>>(emptyMap())
    private val way = Mutex() // getting onto an account and off it: one step at a time
    private var flow: Job? = null
    private var live: Job? = null
    private var published = ""

    private val retries = Channel<Unit>(Channel.CONFLATED)
    private var joining: Joining? = null

    private class Approving(val device: PublicKeys, val kind: String, val digits: String, val until: Long, val tries: Int = 0)

    /** What waiting for approval works with. Its own copy: the state may be about another way in by then. */
    private class Waiting(val signed: SignedIn, val me: Identity, val api: ConnectApi)

    /** A join code being used: trying it again keeps the same device key, in case the first try did arrive. */
    private class Joining(val code: String, val me: Identity, server: String, account: String) {
        val signed = mutableSetOf<String>()
        val left = SavedLeft(me.seed(), server, account)
    }

    init {
        if (!s.value.loading) loaded.complete(Unit)
        else scope.launch(ioDispatcher) {
            try {
                s.value = load(defaultName)
            } finally {
                change { it.copy(loading = false) }
                loaded.complete(Unit)
            }
            if (own() != null) goLive() else settleLater()
            if (s.value.phase == AccountPhase.APPROVE) awaitList() // the app was closed while waiting
        }
    }

    /** Waits until the saved account has been read. */
    suspend fun loaded() = loaded.await()

    private fun chosen(): ChosenServer? = store.read(AccountStore.SERVER)
        ?.let { runCatching { json.decodeFromString(ChosenServer.serializer(), it.decodeToString()) }.getOrNull() }
        ?.takeIf { serverUrl(it.url) == it.url && it.url != defaultServer }

    private fun load(defaultName: String): Inner {
        val blank = fresh
        val sec = store.read(AccountStore.SECRETS)?.let { runCatching { json.decodeFromString(SavedSecrets.serializer(), it.decodeToString()) }.getOrNull() } ?: return blank
        val st = store.read(AccountStore.STATE)?.let { runCatching { json.decodeFromString(SavedState.serializer(), it.decodeToString()) }.getOrNull() } ?: SavedState()
        val list = if (st.entries.isEmpty()) null else runCatching { Roster.verify(st.account, st.entries) }.getOrNull()
        // closed after the list was written and before the keys were: the key that belongs to it is still among the ones to take off
        val late = if (list == null || st.removed || identity(sec.seed)?.id.orEmpty() in list) null else sec.left.firstOrNull { it.account == st.account && identity(it.seed)?.id.orEmpty() in list }
        val me = identity(late?.seed ?: sec.seed) ?: return blank.copy(left = sec.left, brokeOff = sec.brokeOff)
        val roster = list?.takeIf { st.removed || me.id in it }
        val waiting = roster == null
        return blank.copy(
            me = me, signin = sec.signin?.takeIf { waiting && it.until > nowSeconds() }, pending = st.pending, ask = sec.ask.takeIf { waiting }, signed = if (waiting) sec.signed else emptySet(),
            left = sec.left - listOfNotNull(late).toSet(), brokeOff = sec.brokeOff && waiting, roster = roster, check = st.check, usedCode = st.usedCode, offerCode = st.offerCode,
            server = st.server.ifEmpty { fresh.home }, email = st.email, provider = st.provider, name = st.name.ifBlank { defaultName },
            recovery = st.recovery, removed = st.removed, devices = st.devices,
            keys = sec.keys.mapNotNull { (id, k) -> runCatching { id to DeviceKeys(k.id, k.key) }.getOrNull() }.toMap(),
        )
    }

    private fun identity(seed: ByteArray?) = seed?.let { runCatching { Identity(it) }.getOrNull() }

    private inline fun change(crossinline f: (Inner) -> Inner) {
        s.update { f(it) }
        show()
    }

    /** Two changes at once: whoever publishes last has looked at the newest. */
    private fun show() {
        do {
            val n = s.value
            _state.value = n.view()
        } while (s.value !== n)
    }

    /**
     * Writes the newest state; whoever comes last wins, and nothing older can overwrite it.
     * The app can be killed between the two files: the list comes first, so what the keys
     * file notes about getting onto it goes only once it is there.
     */
    private suspend fun save() = saving.withLock {
        val n = s.value
        withContext(ioDispatcher + NonCancellable) {
            if (n.me == null) {
                store.write(AccountStore.SECRETS, if (n.left.isEmpty() && !n.brokeOff) null else json.encodeToString(SavedSecrets.serializer(), SavedSecrets(left = n.left, brokeOff = n.brokeOff)).encodeToByteArray())
                store.write(AccountStore.STATE, null)
                return@withContext
            }
            store.write(
                AccountStore.STATE,
                json.encodeToString(SavedState.serializer(), SavedState(n.server, n.roster?.account.orEmpty(), n.email, n.provider, n.name, n.roster?.entries.orEmpty(), n.recovery, n.removed, n.pending, n.devices, n.check, n.usedCode, n.offerCode)).encodeToByteArray(),
            )
            store.write(AccountStore.SECRETS, json.encodeToString(SavedSecrets.serializer(), SavedSecrets(n.me.seed(), n.signin, n.keys.mapValues { (_, k) -> SavedKey(k.deviceId, k.deviceKey) }, n.ask, n.signed, n.left, n.brokeOff)).encodeToByteArray())
        }
    }

    private fun api(server: String = s.value.server) = ConnectApi(server.ifEmpty { throw AccountException("This app has no Connect server set.") }, http)

    /**
     * The account's server while this phone is still on the account as [me]. An answer can
     * take longer than signing out and in elsewhere: what was asked for one account neither
     * goes to nor counts for the next, which may be on another server.
     */
    private fun api(me: Identity) = api(s.value.also { still(me, it) }.server)

    private fun still(me: Identity, n: Inner = s.value) {
        if (n.me !== me) throw AccountException("This device isn't on that account any more.")
    }

    /** The list and this device's identity while it is on an account, looked at by the person or not: for keeping the list itself. */
    private fun own(): Pair<Roster, Identity>? = s.value.takeIf { it.phase == AccountPhase.READY || it.phase == AccountPhase.CHECK }?.let { it.roster!! to it.me!! }

    /** The verified list and this device's identity, when it is on an account and may use it. */
    fun membership(): Pair<Roster, Identity>? = if (s.value.phase == AccountPhase.READY) own() else null

    private fun need(): Pair<Roster, Identity> = own() ?: throw AccountException("This device isn't on an account.")

    private fun ready(): Pair<Roster, Identity> = need().also { if (s.value.check) throw AccountException("First look at the list of your devices.") }

    /** Whether the app is in use: the connection for changes is only held while it is. */
    fun setActive(on: Boolean) {
        active.value = on
    }

    /** The network changed: try again now instead of after the current pause. */
    fun nudge() {
        nudged.trySend(Unit)
    }

    /** What the server signing in goes to says about itself. */
    suspend fun config(): ConnectConfig = api(s.value.home).config()

    /** Asks the server signing in goes to which ways it has now. What a chosen one says is kept: its owner may have just added one. */
    suspend fun ways(): List<String> {
        val was = s.value
        if (was.providers == null) return config().providers
        val now = askServer(http, was.home)
        if (now != was.providers) alone {
            if (s.value.home == was.home && s.value.providers != null) keep(ChosenServer(was.home, now))
        }
        return now
    }

    /**
     * Signs in to the server at [address] from now on, which the person typed, once a
     * Connect server answers there. A server gets no trust by being chosen: like any
     * other it can't put a device on an account's list.
     */
    suspend fun useServer(address: String) {
        val url = serverUrl(address) ?: throw AccountException(
            if (address.trim().startsWith("http://", ignoreCase = true)) "The server needs an address that starts with https." else "That isn't a server address. Type one like connect.example.com.",
        )
        if (url == defaultServer) return useDefaultServer()
        val ways = try {
            askServer(http, url)
        } catch (e: IllegalArgumentException) {
            throw AccountException("That isn't a server address. Type one like connect.example.com.")
        }
        currentCoroutineContext().ensureActive() // called off while asking
        choose(ChosenServer(url, ways))
    }

    /** Back to the server this build has. */
    suspend fun useDefaultServer() = choose(null)

    private suspend fun choose(c: ChosenServer?) = alone {
        loaded()
        val phase = s.value.phase
        if (own() != null) throw AccountException("This phone is already on an account. Sign out before you choose another server.")
        if (phase != AccountPhase.WELCOME && phase != AccountPhase.REMOVED) throw AccountException("Cancel signing in before you choose another server.")
        keep(c)
        change { it.copy(error = null) }
    }

    private suspend fun keep(c: ChosenServer?) {
        withContext(ioDispatcher) { store.write(AccountStore.SERVER, c?.let { json.encodeToString(ChosenServer.serializer(), it).encodeToByteArray() }) }
        change { it.copy(home = c?.url ?: defaultServer, providers = c?.providers) }
    }

    // ---- signing in ----

    /** One way in or out at a time, and to its end: a screen that goes away doesn't stop it halfway. */
    private suspend fun <T> alone(block: suspend () -> T): T = withContext(NonCancellable) { way.withLock { block() } }

    private suspend fun step(block: suspend () -> Unit) = alone {
        change { it.copy(busy = true) }
        try {
            block()
        } finally {
            change { it.copy(busy = false) }
        }
    }

    /** Starts signing in and returns the page to open in the browser. It comes back through [finishSignin]. */
    suspend fun startSignin(provider: String?): String = alone {
        loaded()
        if (own() != null) throw AccountException("This phone is already on an account.")
        askServer(http, s.value.home) // said here, not by an error page in the browser
        stopAsking()
        change { it.blank().copy(error = it.error, brokeOff = it.brokeOff) }
        save()
        s.value.left.filter { it.server == s.value.home }.forEach { settle(it) } // one left on another server doesn't matter to this one
        val me = withContext(ioDispatcher) { Identity.random() }
        val f = SavedSignin(randomWord(32), randomWord(24), nowSeconds() + SIGNIN_LIMIT)
        change { it.blank().copy(me = me, signin = f, brokeOff = it.brokeOff) }
        save() // the app may be closed while the browser is open
        api().signinUrl(me.id, f.verifier, f.state, kind, provider, "$scheme://signin", add = s.value.home != defaultServer) // see admitted
    }

    /**
     * The browser came back to the app's signin link. Any app can open that address, so it
     * counts only while a sign-in is under way and only with the state made for it.
     */
    suspend fun finishSignin(link: String): Boolean {
        if (!link.startsWith("$scheme://signin?")) return false
        loaded()
        return alone { finish(parseQuery(link.substringAfter('?').substringBefore('#'))) }
    }

    private suspend fun finish(q: Map<String, String>): Boolean {
        val f = s.value.signin ?: return false
        if (s.value.phase != AccountPhase.SIGNIN || !constantTimeEquals(q["state"].orEmpty().encodeToByteArray(), f.state.encodeToByteArray())) return false
        change { it.copy(signin = null) } // once
        val code = q["code"].orEmpty()
        when {
            nowSeconds() > f.until -> change { it.copy(error = "Signing in took too long. Try again.") }
            code.isEmpty() -> change { it.copy(error = "Signing in was canceled.") }
            else -> {
                change { it.copy(busy = true, error = null) }
                try {
                    val r = api().redeem(s.value.me!!, code, f.verifier, kind)
                    change { it.copy(pending = r, email = r.email, provider = r.provider, busy = false, brokeOff = false) }
                    save()
                    awaitList()
                    return true
                } catch (e: Exception) {
                    change { it.copy(busy = false, error = e.message) }
                }
            }
        }
        save()
        return true
    }

    /** The link in the QR code that adds a device with join code [code]. */
    fun joinLink(code: String): String = JoinCode.link(scheme, code)

    /** Gives up signing in or waiting for approval. Once the digits were up, the other device may have let this one in all the same. */
    suspend fun cancelSignin() = alone {
        stopAsking()
        if (own() == null) {
            change { it.blank().copy(brokeOff = it.brokeOff || it.ask != null) }
            save()
            val (here, elsewhere) = s.value.left.partition { it.server == s.value.home }
            settleLater(elsewhere) // that server may be long gone: nobody waits for it
            runCatching { withTimeoutOrNull(8000) { here.forEach { settle(it) } } } // else before the next sign-in
        }
    }

    /**
     * Takes a key that isn't used any more off the list it may be on. Left there
     * it would count as a device, and as the one to ask, although nobody has it.
     */
    private suspend fun settle(l: SavedLeft) {
        val a = api(l.server)
        try {
            val me = withContext(ioDispatcher) { Identity(l.seed) }
            while (true) {
                val r = a.roster(me).second.let { withContext(ioDispatcher) { Roster.verify(l.account, it) } }
                if (me.id !in r) {
                    if (nowSeconds() < l.until) return
                    break
                }
                try {
                    a.append(me, l.account, withContext(ioDispatcher) { r.remove(me, me.id) }.entry)
                    break
                } catch (e: ConnectException) {
                    if (e.code != "behind") throw e
                }
            }
        } catch (e: AccountException) {
            if (transient(e)) throw e
            // no list, or it doesn't know the key: then it isn't on one
        }
        change { it.copy(left = it.left - l) }
        save()
    }

    /** The same on the side, while there is a connection anyway. */
    private fun settleLater(all: List<SavedLeft> = s.value.left) {
        if (all.isNotEmpty()) scope.launch { all.forEach { runCatching { settle(it) } } }
    }

    private fun awaitList() {
        val n = s.value
        val w = Waiting(n.pending!!, n.me!!, api(n.server))
        flow = scope.launch { signedIn(w) }
    }

    private suspend fun stopAsking() {
        flow?.cancelAndJoin()
        flow = null
    }

    /** Notes an entry that puts this device on a list before it is sent. */
    private suspend fun note(e: RosterEntry) {
        change { it.copy(signed = it.signed + e.hash) }
        save()
    }

    /** The server knows who this is. Now the device list decides. */
    private suspend fun signedIn(w: Waiting) {
        while (true) {
            active.first { it }
            try {
                val r = w.api.roster(w.me).second.takeIf { it.isNotEmpty() }?.let { withContext(ioDispatcher) { Roster.verify(w.signed.account, it) } }
                if (r != null && landed(r, w)) return
                if (r == null || r.devices.isEmpty()) {
                    // the account's first device, or the first after all others signed out; a recovery code is made later, when the person is ready to keep it
                    val c = withContext(ioDispatcher) { Roster.start(w.signed.account, w.me, kind) }
                    note(c.entry)
                    if (r == null) append(w.api, w.me, w.signed.account, c) else w.api.reset(w.me, c.entry)
                    enter(c.roster, w.signed)
                    return
                }
                if (admitted(r, w)) {
                    enter(r, w.signed)
                    return
                }
                change { it.copy(nobody = !r.hasManager, error = if (r.hasManager) it.error else null) }
                if (!r.hasManager) {
                    pause(8000)
                    continue
                }
                val why = askApproval(w) ?: return
                if (s.value.ask != null) return breakOff(why)
                if (why.isEmpty()) continue // nobody had looked at the request yet, so asking again gives nothing away
                // no digits were shown, so the same key can ask again; the person says when
                retries.tryReceive()
                change { it.copy(error = why, retry = true) }
                retries.receive()
                change { it.copy(retry = false, error = null) }
            } catch (e: Exception) {
                currentCoroutineContext().ensureActive()
                if (s.value.ask != null || e is OffAgainException) return breakOff(e.message.orEmpty(), listed = e !is OffAgainException)
                if (e is ConnectException && e.status in setOf(401, 403, 409) && e.code != "behind" && e.code != "no_devices") return breakOff(e.message.orEmpty(), listed = e.code == "already_on_list")
                change { it.copy(digits = null, error = e.message) }
                pause(8000)
            }
        }
    }

    /**
     * The server is a NAS on this account and let this device in. For a server the person
     * chose its word is enough: it has the account's files anyway. For the app's own server
     * another device has to say so.
     */
    private fun admitted(r: Roster, w: Waiting): Boolean {
        if (!w.signed.added || s.value.server == defaultServer || w.me.id !in r) return false
        if (r.devices[r.addedBy(w.me.id)]?.kind != "nas") return false
        r.key(w.me)
        return true
    }

    /** Whether [r] holds an entry this device signed itself, sent in a try whose answer got lost. If so, that try worked. */
    private suspend fun landed(r: Roster, w: Waiting): Boolean {
        val signed = s.value.signed
        if (r.entries.none { it.hash in signed }) return false
        if (w.me.id !in r) throw OffAgainException()
        enter(r, w.signed, recovered = r.entries[0].hash !in signed)
        return true
    }

    private suspend fun pause(ms: Long) = withTimeoutOrNull(ms) { nudged.receive() }

    /**
     * Back to the first screen. Once digits were shown a try is used up, whatever ended
     * it: another one gives a server in the middle another chance, so only the person
     * starts it. It takes a new key, because the old one may be on the list by now or
     * have been taken off again.
     */
    private suspend fun breakOff(why: String, listed: Boolean = true) = withContext(NonCancellable) {
        change { it.blank().copy(error = why, brokeOff = listed) }
        save()
        settleLater()
    }

    fun tryAgain() {
        retries.trySend(Unit)
    }

    /**
     * One round of the six-digit approval (internal/account/join.go). Ends with null once
     * the list has this device and the person is being asked, or this device got in by
     * itself; "" when the request ran out before anyone opened it; otherwise with why
     * this try is over.
     */
    private suspend fun askApproval(w: Waiting): String? {
        val a = w.api
        val me = w.me
        var ask = s.value.ask // the app was closed while the digits were up
        var nonce: ByteArray? = null // until the server has it
        val id = ask?.join ?: Approval.nonce().let { nonce = it; a.askToJoin(me, Approval.commit(me.public, it)) }
        if (ask != null) change { it.copy(digits = ask!!.digits) }
        val asked = nowSeconds()
        var done = false
        try {
            while (true) {
                active.first { it }
                delay(1500)
                try {
                    // a code or starting over may have worked although the answer never came
                    if (s.value.signed.isNotEmpty() && !s.value.busy && landed(withContext(ioDispatcher) { Roster.verify(w.signed.account, a.roster(me).second) }, w)) return null
                    val cur = try {
                        a.join(me, id)
                    } catch (e: ConnectException) {
                        if (e.status != 404) throw e
                        null // denied, run out, or approved and cleaned up
                    }
                    val ch = cur?.challenge
                    if (ask == null && ch != null && ch.size == Approval.NONCE) {
                        val r = withContext(ioDispatcher) { Roster.verify(w.signed.account, a.roster(me).second) }
                        val n = SavedAsk(id, r.seq, r.head, Approval.digits(w.signed.account, r.head, me.public, nonce!!, ch))
                        ask = n
                        // noted before the number leaves this phone: from here on the try counts
                        change { it.copy(ask = n) }
                        save()
                    }
                    val seen = ask ?: when {
                        cur != null -> continue
                        nowSeconds() - asked > JOIN_LIFE - 30 -> return ""
                        else -> return "The other device said no."
                    }
                    if (cur != null) nonce?.let { n ->
                        try {
                            a.reveal(me, id, n)
                        } catch (e: ConnectException) {
                            if (e.code != "already_revealed") throw e // the answer to an earlier try got lost
                        }
                        nonce = null
                        change { it.copy(digits = seen.digits, error = null) }
                    }
                    if (listed(w, seen) != null) {
                        done = true
                        change { it.copy(confirm = true, digits = seen.digits, error = null) }
                        return null
                    }
                    if (cur == null) return "The other device said no, or the time ran out."
                } catch (e: Exception) {
                    if (!transient(e)) throw e
                }
            }
        } finally {
            // when the whole app is closing the request stays: opening it again carries on from here
            if (!done && scope.isActive) withContext(NonCancellable) { runCatching { withTimeoutOrNull(5000) { a.dropJoin(me, id) } } }
        }
    }

    /** The account's list if this device is on it and it continues exactly the one whose digits were shown. */
    private suspend fun listed(w: Waiting, seen: SavedAsk): Roster? = withContext(ioDispatcher) {
        val r = Roster.verify(w.signed.account, w.api.roster(w.me).second)
        if (w.me.id !in r) return@withContext null
        if (!r.contains(seen.seq, seen.head)) throw AccountException("The account's device list isn't the one this phone was shown. It wasn't used.")
        r.also { it.key(w.me) }
    }

    /** The person says their other device shows the same digits as accepted. Only now is its list used. */
    suspend fun confirmApproval() = step {
        val n = s.value
        val seen = n.ask
        if (!n.confirm || n.pending == null || seen == null) throw AccountException("Start again.")
        try {
            val w = Waiting(n.pending, n.me!!, api(n.server))
            enter(listed(w, seen) ?: throw AccountException("This phone isn't on the account's list any more."), n.pending)
        } catch (e: AccountException) {
            if (transient(e)) throw e
            breakOff(e.message.orEmpty())
        }
    }

    /** The person says it didn't: whoever put this device on a list, it wasn't them. */
    suspend fun rejectApproval() = step {
        stopAsking()
        breakOff("Someone may be interfering with the connection, so this phone isn't using the account.")
    }

    /** Saves a verified list that has this device on it and goes to work. */
    private suspend fun enter(r: Roster, p: SignedIn?, recovered: Boolean = false) = withContext(NonCancellable) {
        change {
            Inner(
                home = it.home, providers = it.providers, name = it.name, server = it.server, left = it.left, me = it.me, roster = r, email = p?.email.orEmpty(), provider = p?.provider.orEmpty(),
                check = recovered && r.devices.size > 1, usedCode = if (recovered) r.recovery?.id.orEmpty() else "", offerCode = recovered,
            )
        }
        published = ""
        save()
        goLive()
    }

    /**
     * The person has seen the list after coming back with a recovery code and says the
     * devices in [seen] are all theirs. One that turned up since then has to be seen too.
     */
    suspend fun confirmDevices(seen: Set<String>) {
        rosterLock.withLock {
            val (r, me) = need()
            if (!seen.containsAll(r.devices.keys - me.id)) throw AccountException("The list just changed. Look at it again.")
            change { it.copy(check = false) }
            save()
        }
        scope.launch { catchUp("") }
    }

    // ---- the other ways in ----

    /** Joins with a code one of the account's devices made: no sign-in, no approval. */
    suspend fun join(code: String) = step {
        loaded()
        val j = JoinCode.parse(code)
        if (own() != null) throw AccountException("This phone is already on an account.")
        val inv = withContext(ioDispatcher) { Identity(j.seed) }
        val server = j.server ?: defaultServer // not the chosen one: a code leaves out only the server every copy of the app has
        val t = joining?.takeIf { it.code == inv.id } ?: Joining(inv.id, withContext(ioDispatcher) { Identity.random() }, server, j.account).also { joining = it }
        val me = t.me
        val a = api(server)
        // only a code that worked ends the way in that was under way
        val r = try {
            arrived(a, me, j.account, t.signed)
        } catch (e: OffAgainException) {
            joining = null // the next try needs a new key
            throw e
        } ?: addSelf(a, inv, me, j.account, {
            t.signed += it.hash
            // the app may be closed before the answer comes; nobody else could take this key off again
            change { i -> i.copy(left = i.left - t.left + t.left) }
            save()
        }) { a.invited(inv, j.account) }
        joining = null
        stopAsking()
        change { i -> i.blank(server).let { it.copy(me = me, left = it.left - t.left) } }
        enter(r, null)
    }

    /** Lets this signed-in device in with the recovery code. */
    suspend fun recover(code: String) = step {
        val seed = Codes.decode(Codes.RECOVERY, code)
        val p = s.value.pending ?: throw AccountException("Sign in first, then use the recovery code.")
        val me = s.value.me!!
        val rec = withContext(ioDispatcher) { Identity(seed) }
        val a = api()
        // a wrong code, or no connection, leaves the waiting approval alone
        val r = arrived(a, me, p.account, s.value.signed) ?: addSelf(a, rec, me, p.account, ::note) { a.roster(me).second }
        stopAsking()
        enter(r, p, recovered = true)
    }

    /**
     * Replaces the account's device list with a new one that has only this device. The
     * other devices stop and have to be signed in again. No file is touched.
     */
    suspend fun startOver() = step {
        val p = s.value.pending ?: throw AccountException("Sign in first.")
        val me = s.value.me!!
        val c = withContext(ioDispatcher) { Roster.start(p.account, me, kind) }
        note(c.entry)
        try {
            api().reset(me, c.entry)
        } catch (e: Exception) {
            if (!transient(e)) {
                change { it.copy(signed = it.signed - c.entry.hash) }
                throw e
            }
            arrived(api(), me, p.account, setOf(c.entry.hash)) ?: throw e
        }
        stopAsking()
        enter(c.roster, p)
    }

    private suspend fun addSelf(a: ConnectApi, by: Identity, me: Identity, account: String, note: suspend (RosterEntry) -> Unit, list: suspend () -> List<RosterEntry>): Roster {
        var tries = 0
        while (true) {
            val c = list().let { entries ->
                withContext(ioDispatcher) {
                    val r = Roster.verify(account, entries)
                    val inv = r.invites[by.id]
                    if (inv == null && r.recovery?.id != by.id) throw AccountException("That code was already used, has expired, or belongs to another account.")
                    r.add(by, me.public, kind, inv == null || inv.manager)
                }
            }
            try {
                note(c.entry)
                append(a, me, account, c)
                return c.roster
            } catch (e: ConnectException) {
                if (e.code != "behind" || ++tries > 5) throw e
            }
        }
    }

    /** Sends a signed change. When the answer is lost on the way, the list says whether it arrived. */
    private suspend fun append(a: ConnectApi, me: Identity, account: String, c: Change) {
        try {
            a.append(me, account, c.entry)
        } catch (e: Exception) {
            if (!transient(e)) throw e
            repeat(3) { n ->
                delay(1000L * n)
                if (arrived(a, me, account, setOf(c.entry.hash)) != null) return
            }
            throw e
        }
    }

    /** The server's list, if it holds an entry this device signed (its hash is in [signed]). */
    private suspend fun arrived(a: ConnectApi, me: Identity, account: String, signed: Set<String>): Roster? {
        if (signed.isEmpty()) return null
        return try {
            val all = a.roster(me).second
            if (all.none { it.hash in signed }) return null
            withContext(ioDispatcher) { Roster.verify(account, all) }
        } catch (e: ConnectDownException) {
            return null
        } catch (e: ConnectException) {
            return null // it doesn't know this device, so nothing arrived
        }.also { if (me.id !in it) throw OffAgainException() }
    }

    /**
     * Takes this device off the account and forgets it. If the server can't be reached,
     * only the key stays, to take it off the list later. The only device leaves an empty
     * list, so the next sign-in starts a new one. Leaving devices behind that can't let
     * anyone in takes [last]: the person was told what it means.
     */
    suspend fun signOut(last: Boolean = false) = step {
        if (!last && s.value.view().lastManager) throw LastManagerException()
        stopAsking()
        val gone = own() == null || try {
            withTimeoutOrNull(15_000) {
                edit(leaving = true) { r, me ->
                    // the list just fetched can say something else than the one the person saw
                    if (!last && r.onlyManager(me.id)) throw LastManagerException()
                    r.remove(me, me.id)
                }
            } != null
        } catch (e: LastManagerException) {
            throw e
        } catch (e: Exception) {
            false
        }
        val left = if (gone) null else own()?.let { (r, me) -> SavedLeft(me.seed(), s.value.server, r.account) }
        live?.cancelAndJoin()
        live = null
        joining = null
        approvals.value = emptyMap()
        change { i -> i.blank().let { it.copy(left = it.left + listOfNotNull(left)) } }
        save()
    }

    // ---- the device list ----

    /** Fetches new entries and accepts them only if they continue the list this device has. */
    suspend fun refresh() = rosterLock.withLock { refreshLocked() }

    private suspend fun refreshLocked() {
        val (r, me) = need()
        val more = try {
            api(me).roster(me, r.seq).second.also { still(me) }
        } catch (e: ConnectException) {
            still(me)
            if (e.code == "turned_off" || e.code == "signed_out") alert(e.message)
            // only a signed entry can remove this device, so say so and keep working at home
            if (e.status == 401) alert("The Connect server no longer recognizes this phone. If you deleted the account or started it over, sign out here and sign in again.")
            throw e
        }
        if (more.isEmpty()) return
        val n = try {
            withContext(ioDispatcher) { r.extend(more) }
        } catch (e: AccountException) {
            alert("The Connect server sent a device list that doesn't check out. This phone keeps using the last good one.")
            throw e
        }
        adopt(n, me)
    }

    private fun alert(text: String?) = change { it.copy(alert = text) }

    /** Makes [n] the list in use and lets go of whoever is no longer on it. */
    private suspend fun adopt(n: Roster, me: Identity, mine: Boolean = false) {
        s.update { i ->
            if (i.me !== me) return@update i
            val gone = me.id !in n
            val before = i.roster?.recovery?.id
            val now = n.recovery?.id
            // a code someone wrote down may have just stopped working
            val lost = before != null && before != now && !(mine && now != null)
            val by = i.devices[n.recoveryBy]?.presence?.name?.ifBlank { null } ?: "Another device"
            i.copy(
                roster = n, removed = gone, recovery = i.recovery && before == now,
                notice = when {
                    gone || !lost -> i.notice
                    now == null -> if (!i.roster.hasCode) i.notice else "Your recovery code stopped working, because the device that made it was removed. Make a new one."
                    else -> "$by made a new recovery code, so the one from before no longer works. If that wasn't you, remove that device now."
                }, online = i.online && !gone,
                check = i.check && n.devices.size > 1, forks = i.forks.filterTo(mutableSetOf()) { it in n },
                keys = if (gone) emptyMap() else i.keys.filterKeys { it in n },
                devices = i.devices.filterKeys { it in n },
                joins = if (gone) emptyList() else i.joins.filter { it.device.id !in n },
            )
        }
        try {
            save() // before it is shown: an app that is closed now must not come back as if nothing had happened
        } finally {
            show()
        }
        if (s.value.removed) live?.cancel()
    }

    /** Signs a change and appends it. If another device was first, takes that in and tries again on top. */
    private suspend fun edit(leaving: Boolean = false, make: (Roster, Identity) -> Change): Change = rosterLock.withLock {
        var tries = 0
        while (true) {
            refreshLocked()
            val (r, me) = need()
            val c = withContext(ioDispatcher) { make(r, me) }
            try {
                append(api(me), me, r.account, c)
            } catch (e: ConnectException) {
                if (e.code != "behind" || ++tries > 5) throw e
                continue
            }
            if (!leaving) adopt(c.roster, me, mine = true)
            return c
        }
        @Suppress("UNREACHABLE_CODE") error("")
    }

    suspend fun removeDevice(id: String) {
        edit { r, me -> if (r.devices[me.id]?.manager != true) throw NotManagerException() else r.remove(me, id) }
    }

    private var lastInvite: Triple<String, String, Long>? = null

    /**
     * A code that lets one new device in, for [hours]. One made a moment ago and still
     * unused is handed out again, so looking twice doesn't make the list longer.
     */
    suspend fun invite(hours: Int): Pair<String, Long> {
        ready()
        lastInvite?.let { (id, code, expires) ->
            if (expires - nowSeconds() > hours * 3600L - 15 * 60 && ready().first.invites.containsKey(id)) return code to expires
        }
        // a NAS never becomes a manager, whatever the code allows
        val c = edit { r, me -> r.invite(me, manager = true, ttlSeconds = hours * 3600L) }
        val inv = c.made!!
        val server = s.value.server
        val code = Codes.encode(Codes.JOIN, inv.seed()) + "@" + c.roster.account + if (server != defaultServer) "#" + serverName(server) else ""
        val expires = c.roster.invites.getValue(inv.id).expires
        lastInvite = Triple(inv.id, code, expires)
        return code to expires
    }

    fun dismissNotice() = change { it.copy(notice = null) }

    fun closeOffer() {
        change { it.copy(offerCode = false) }
        scope.launch { save() }
    }

    /** Makes a new recovery code; the old one stops working. */
    suspend fun newRecoveryCode(): String {
        ready()
        val c = edit { r, me -> r.newRecovery(me) }
        change { it.copy(recovery = false, notice = null) }
        save()
        return Codes.encode(Codes.RECOVERY, c.made!!.seed())
    }

    suspend fun recoverySaved() {
        change { it.copy(recovery = true) }
        save()
    }

    suspend fun rename(name: String) {
        val n = name.trim()
        if (n.isEmpty() || n.length > 60 || n.startsWith(".") || n.any { it in "/\\<>:\"|?*" || it < ' ' }) throw AccountException("Pick a name of up to 60 characters without / \\ : * ? \" < > |")
        change { it.copy(name = n) }
        save()
        if (membership() != null) runCatching { publish() } // else with the next connection
    }

    // ---- approving others ----

    /** Opens a request: the digits appear on the new device, and this one learns what they must be. */
    suspend fun openJoin(id: String) {
        refresh() // the digits vouch for the newest list, so both sides have to look at the same one
        val (r, me) = ready()
        if (r.devices[me.id]?.manager != true) throw NotManagerException()
        val a = api(me)
        val j = a.join(me, id)
        val commit = j.commit
        if (!j.device.valid || commit?.size != 32 || j.challenge?.isNotEmpty() == true || j.reveal?.isNotEmpty() == true) throw AccountException("That request can't be used. Start again on the new device.")
        val mine = Approval.nonce()
        a.challenge(me, id, mine)
        val answer = withTimeoutOrNull(20_000) {
            while (true) {
                delay(400)
                a.join(me, id).reveal?.takeIf { it.isNotEmpty() }?.let { return@withTimeoutOrNull it }
            }
            @Suppress("UNREACHABLE_CODE") null
        } ?: throw AccountException("The new device didn't answer. Check that the app is open there.")
        // everything but the nonce comes from the first look: nothing may change after the challenge
        if (!Approval.checkCommit(commit, j.device, answer)) {
            runCatching { a.dropJoin(me, id) }
            throw AccountException("The new device's answer doesn't match its request, so it wasn't let in.")
        }
        approvals.update { it + (id to Approving(j.device, j.kind, Approval.digits(r.account, r.head, j.device, answer, mine), nowSeconds() + APPROVAL_LIMIT)) }
    }

    /** Lets the device in if [digits] are the ones it shows. Three wrong tries turn it down. */
    suspend fun approve(id: String, digits: String) {
        val typed = digits.filter { it in '0'..'9' }
        val p = approvals.value[id] ?: throw AccountException("That request is gone. Start again on the new device.")
        if (nowSeconds() > p.until) {
            deny(id)
            throw AccountException("That took too long, so the request was turned down. Start again on the new device.")
        }
        if (!Approval.same(typed, p.digits)) {
            if (p.tries >= 2) {
                deny(id)
                throw AccountException("Those digits don't match either, so the request was turned down. Start again on the new device.")
            }
            approvals.update { it + (id to Approving(p.device, p.kind, p.digits, p.until, p.tries + 1)) }
            throw WrongDigitsException()
        }
        try {
            edit { r, me -> if (p.device.id in r) throw NothingToDo() else r.add(me, p.device, p.kind, p.kind != "nas") }
        } catch (e: NothingToDo) {
            // an earlier try worked, only its answer got lost
        }
        approvals.update { it - id }
        change { i -> i.copy(joins = i.joins.filter { it.id != id }, approved = Approved(id, p.kind, p.digits)) }
    }

    fun closeApproved() = change { it.copy(approved = null) }

    suspend fun deny(id: String) {
        approvals.update { it - id }
        change { i -> i.copy(joins = i.joins.filter { it.id != id }) }
        val (_, me) = need()
        try {
            api(me).dropJoin(me, id)
        } catch (e: ConnectException) {
            if (e.status != 404) throw e
        }
    }

    // ---- staying in touch ----

    private fun goLive() {
        live?.cancel()
        live = scope.launch { active.collectLatest { on -> if (on) listen() else change { it.copy(online = false) } } }
    }

    private suspend fun listen() {
        var wait = 1000L
        while (true) {
            val began = nowSeconds()
            try {
                val me = need().second
                api(me).events(me, onOpen = {
                    change { it.copy(online = true) }
                    catchUp("", connected = true)
                }, onEvent = { catchUp(it) })
            } catch (e: Exception) {
                currentCoroutineContext().ensureActive()
                if (e is ConnectException && e.status in setOf(401, 403)) runCatching { whyRefused() }
                if (own() == null) return
            }
            currentCoroutineContext().ensureActive() // a newer loop may be connected already
            change { it.copy(online = false) }
            wait = if (nowSeconds() - began < 60) minOf(wait * 2, 60_000) else 1000
            pause(wait / 2 + Random.nextLong(wait))
        }
    }

    /**
     * Finds out why the server turned this device away: it was removed (a signed entry
     * says so) or the account has a new list. The server's word alone removes nothing.
     */
    private suspend fun whyRefused() {
        refresh()
        val (r, me) = own() ?: return
        val all = api(me).roster(me).second
        try {
            withContext(ioDispatcher) { r.update(all) }
        } catch (e: RollbackException) {
            still(me)
            alert("This account was started over on another device, so this phone no longer belongs to it. Sign out here, then sign in again.")
        }
    }

    /** Asks the server for everything now, for a pull to refresh. */
    suspend fun reload() {
        refresh()
        catchUp("")
    }

    /** Fetches what an event says changed ("" for everything). */
    private suspend fun catchUp(what: String, connected: Boolean = false) {
        try {
            if (what == "" || what == "roster") refresh()
            if (connected) {
                alert(null) // it knows this device, and its list continues this one's
                settleLater()
            }
            val (r, me) = own() ?: return
            val open = membership() != null // until the person has looked at the list, nothing about this device goes to the others
            if (open && (what == "" || what == "roster")) {
                publish()
                tidy()
            }
            if (what == "" || what == "plan") api(me).me(me).let { m -> change { if (it.me !== me) it else it.copy(plan = m.plan, relay = m.relay, cloudflare = m.cloudflare, email = m.email.ifEmpty { it.email }, provider = m.provider.ifEmpty { it.provider }) } }
            if (what == "" || what == "presence" || what == "roster") loadDevices()
            if (open && (what == "" || what == "joins") && r.devices[me.id]?.manager == true) api(me).joins(me).let { js -> change { if (it.me !== me) it else it.copy(joins = js) } }
        } catch (e: Exception) {
            currentCoroutineContext().ensureActive() // one failed fetch: the next event or reconnect makes up for it
        }
    }

    /** Cancels join codes that ran out, so nobody can still try one. */
    private suspend fun tidy() {
        val (r, me) = need()
        if (r.devices[me.id]?.manager != true || r.expired().isEmpty()) return
        try {
            edit { ro, i -> ro.expired().let { ids -> if (ids.isEmpty()) throw NothingToDo() else ro.void(i, ids) } }
        } catch (e: NothingToDo) {
            // another device did it first
        }
    }

    private class NothingToDo : Exception()

    private suspend fun loadDevices() {
        val (r, me) = need()
        val rows = api(me).devices(me).filter { it.id in r }
        val key = withContext(ioDispatcher) { r.key(me) }
        val got = withContext(ioDispatcher) {
            rows.associate { d ->
                // only notes under the current key: a removed device knows the older ones and could write some
                val p = d.sealed?.takeIf { it.isNotEmpty() && d.epoch == r.epoch }?.let { sealed ->
                    runCatching { json.decodeFromString(Presence.serializer(), openWith(key, sealed, "presence ${d.id}").decodeToString()) }.getOrNull()
                }
                d.id to (d to p)
            }
        }
        change { i ->
            if (i.me !== me) return@change i
            // a device that hasn't written under the new key yet keeps what it last said
            i.copy(devices = got.mapValues { (id, v) -> SavedDevice(v.first.online, v.first.lastSeen, v.second ?: i.devices[id]?.presence ?: Presence(), v.first.cloudflare) })
        }
        save()
    }

    /** Tells the other devices this one's name, once per name and account key. */
    private suspend fun publish() {
        val (r, me) = need()
        val note = json.encodeToString(Presence.serializer(), Presence(name = s.value.name, model = model, version = version))
        val key = "${r.epoch} $note"
        if (key == published) return
        val sealed = withContext(ioDispatcher) { sealWith(r.key(me), note.encodeToByteArray(), "presence ${me.id}") }
        api(me).publish(me, r.epoch, sealed)
        still(me)
        published = key
    }

    // ---- for the channel to another device ----

    fun deviceKeys(id: String): DeviceKeys? = s.value.keys[id]

    suspend fun saveDeviceKeys(id: String, keys: DeviceKeys?) {
        change { i -> i.copy(keys = if (keys == null || i.roster?.contains(id) != true) i.keys - id else i.keys + (id to keys)) }
        save()
    }

    /** Where the Connect server passes sealed bytes on to [device], and the header that needs. */
    fun relayBase(device: String): String = api().relay(device)

    fun relayHeaders(url: String): Map<String, String> =
        s.value.let { n -> n.me?.takeIf { url.startsWith(n.server + "/") }?.let { api(n.server).relayHeaders(it, url) } }.orEmpty()

    /** Whether [device] has the same list as this one, so nothing needs comparing. No information counts as the same. */
    internal fun sameList(device: String, theirs: RosterHead?): Boolean {
        if (theirs == null || theirs.seq < 1) return true
        val mine = need().first
        return (mine.seq == theirs.seq && mine.head == theirs.head).also { if (it) agree(device) }
    }

    private fun agree(device: String) {
        if (device in s.value.forks) change { it.copy(forks = it.forks - device) }
    }

    /**
     * Settles a difference between this device's list and [theirs], over the channel to
     * [device]: whoever has the shorter list takes in the rest, checked like any other.
     * Throws a [ForkException] when the two contradict each other: one of them was shown
     * a false list. Not getting an answer says nothing about the lists, so that is only
     * a device that can't be reached.
     */
    internal suspend fun reconcile(device: String, theirs: RosterHead, api: BurrowApi) {
        val me = need().second
        fun fork(): Nothing {
            still(me)
            change { it.copy(forks = it.forks + device) }
            throw ForkException()
        }
        if (theirs.seq > need().first.seq) runCatching { refresh() }.onFailure { currentCoroutineContext().ensureActive() }
        val mine = need().first
        when {
            theirs.seq > mine.seq -> {
                // the server didn't have the rest, or didn't show it: the device does
                val more = answered { api.deviceList(mine.seq) }
                rosterLock.withLock {
                    val now = need().first.also { still(me) }
                    val n = try {
                        withContext(ioDispatcher) { now.extend(more.drop(now.seq - mine.seq)) }
                    } catch (e: AccountException) {
                        fork()
                    }
                    if (!n.contains(theirs.seq, theirs.head)) fork()
                    adopt(n, me)
                }
            }
            !mine.contains(theirs.seq, theirs.head) -> fork()
            theirs.seq < mine.seq -> answered {
                try {
                    api.sendDeviceList(theirs.seq, mine.entries.drop(theirs.seq))
                } catch (e: ApiException) {
                    // it gets the rest from the server; what it has is part of this list
                }
            }
        }
        agree(device)
    }

    /** Whatever goes wrong while lists are exchanged is a device that can't be reached, unless it doesn't know this one. */
    private suspend fun <T> answered(ask: suspend () -> T): T = try {
        ask()
    } catch (e: Exception) {
        currentCoroutineContext().ensureActive()
        throw if (e is NotPairedException || e is AccountDisabledException || e is UnreachableException) e else UnreachableException("That device didn't answer.", e)
    }

    companion object {
        private const val SIGNIN_LIMIT = 15 * 60L
        private const val JOIN_LIFE = 10 * 60L // how long the server keeps a request
        private const val APPROVAL_LIMIT = 5 * 60L
    }
}

class WrongDigitsException : AccountException("Those digits don't match the ones on the new device.")

private class OffAgainException : AccountException("This phone was let in and then taken off the account again.")

/** Signing out would leave only devices that can't let anyone in. The person has to be told first. */
class LastManagerException : AccountException("None of your other devices can let a device in.")

/** Two devices of an account hold device lists that contradict each other. */
class ForkException : AccountException("That device has a different device list. One of the two was shown a false one.")
