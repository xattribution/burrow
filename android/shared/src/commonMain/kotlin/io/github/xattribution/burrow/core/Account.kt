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

// This device's membership of a Burrow account: signing in, being approved, keeping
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
    }
}

enum class AccountPhase {
    /** Not on an account. */
    WELCOME,

    /** The browser is open. */
    SIGNIN,

    /** Signed in, waiting for one of the account's devices (or a code) to let this one in. */
    APPROVE,
    READY,

    /** Another device took this one off the account. */
    REMOVED,
}

/** A device on the account's verified list, with what it last said about itself. */
data class AccountDevice(
    val id: String, val kind: String, val manager: Boolean, val isThis: Boolean,
    val online: Boolean, val lastSeen: Long, val presence: Presence, private val current: Boolean = false,
) {
    /** Known to be off or away. While this phone has no connection itself, nothing is known. */
    val asleep: Boolean get() = !online && current

    val name: String get() = presence.name.ifBlank { "New " + kindName(kind) }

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
    "ios" -> "iPhone"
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
}

data class AccountState(
    /** The saved account is still being read and checked. */
    val loading: Boolean = false,
    val phase: AccountPhase = AccountPhase.WELCOME,
    /** Something is being asked of the server for the screen being shown. */
    val busy: Boolean = false,
    /** Connected to the Connect server, so what is said about devices is current. */
    val online: Boolean = false,
    val server: String = "",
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
     * put it there only they can say, so nothing is used or shared until they do.
     */
    val confirm: Boolean = false,
    /** The last try to be approved is used up; the person decides about another ([AccountClient.tryAgain]). */
    val retry: Boolean = false,
    /** Something about the device list is wrong. */
    val alert: String? = null,
    /** Something the person should know once, like their recovery code no longer working. */
    val notice: String? = null,
    val recovery: Recovery = Recovery.NONE,
    /** The device that made the recovery code, when it was another one. */
    val recoveryBy: String = "",
    val devices: List<AccountDevice> = emptyList(),
    val joins: List<PendingJoin> = emptyList(),
)

@Serializable
private class SavedDevice(val online: Boolean = false, @SerialName("last_seen") val lastSeen: Long = 0, val presence: Presence = Presence())

@Serializable
private class SavedState(
    val server: String = "", val account: String = "", val email: String = "", val provider: String = "", val name: String = "",
    val entries: List<RosterEntry> = emptyList(), val recovery: Boolean = false, val removed: Boolean = false,
    /** Signed in but not on the list yet. */
    val pending: SignedIn? = null,
    val devices: Map<String, SavedDevice> = emptyMap(),
)

@Serializable
private class SavedKey(@Serializable(Bytes::class) val id: ByteArray, @Serializable(Bytes::class) val key: ByteArray)

@Serializable
private class SavedSignin(val verifier: String, val state: String, val until: Long)

@Serializable
private class SavedAsk(val join: String, val seq: Int, val head: String, val digits: String)

@Serializable
private class SavedSecrets(
    @Serializable(Bytes::class) val seed: ByteArray? = null, val signin: SavedSignin? = null, val keys: Map<String, SavedKey> = emptyMap(),
    /** The approval whose digits were shown, so closing the app doesn't lose what they vouch for. */
    val ask: SavedAsk? = null,
)

private data class Inner(
    val loading: Boolean = false,
    val me: Identity? = null,
    val signin: SavedSignin? = null,
    val pending: SignedIn? = null,
    val ask: SavedAsk? = null,
    val confirm: Boolean = false, val retry: Boolean = false, val notice: String? = null,
    val roster: Roster? = null,
    val server: String = "", val email: String = "", val provider: String = "", val name: String = "",
    val recovery: Boolean = false, val removed: Boolean = false,
    val busy: Boolean = false, val online: Boolean = false,
    val plan: Plan = Plan(), val relay: RelayUse = RelayUse(),
    val error: String? = null, val digits: String? = null, val alert: String? = null,
    val devices: Map<String, SavedDevice> = emptyMap(),
    val joins: List<JoinRequest> = emptyList(),
    val keys: Map<String, DeviceKeys> = emptyMap(),
) {
    val phase: AccountPhase
        get() = when {
            removed -> AccountPhase.REMOVED
            roster != null -> AccountPhase.READY
            pending != null -> AccountPhase.APPROVE
            signin != null -> AccountPhase.SIGNIN
            else -> AccountPhase.WELCOME
        }

    fun view(): AccountState {
        val myId = me?.id.orEmpty()
        return AccountState(
            loading = loading, phase = phase, busy = busy, online = online, server = server, email = email, provider = provider, plan = plan, relay = relay, name = name, id = myId,
            manager = roster?.devices?.get(myId)?.manager == true, error = error, digits = digits, alert = alert,
            confirm = confirm, retry = retry, notice = notice,
            recovery = when {
                roster?.hasCode != true -> Recovery.NONE
                roster.recoveryBy != myId -> Recovery.ELSEWHERE
                recovery -> Recovery.SAVED
                else -> Recovery.UNSAVED
            },
            recoveryBy = roster?.takeIf { it.hasCode }?.recoveryBy.orEmpty().let { by -> if (by.isEmpty() || by == myId) "" else devices[by]?.presence?.name?.ifBlank { null } ?: "another device" },
            devices = if (removed) emptyList() else roster?.devices?.values.orEmpty().map { m ->
                val d = devices[m.id] ?: SavedDevice()
                val mine = m.id == myId
                AccountDevice(m.id, m.kind, m.manager, mine, mine || (online && d.online), d.lastSeen, if (mine) d.presence.copy(name = name) else d.presence, online)
            }.sortedWith(compareBy({ !it.isThis }, { it.name.lowercase() }, { it.id })),
            joins = joins.map { PendingJoin(it.id, it.kind, it.created, it.ip) },
        )
    }
}

class AccountClient(
    private val store: AccountStore,
    private val http: ConnectHttp,
    /** The Connect server this build signs in to; a join code can name another. */
    private val defaultServer: String,
    private val kind: String,
    defaultName: String,
    private val model: String,
    private val version: String,
    private val scope: CoroutineScope,
) {
    // reading and checking the list takes a moment, so it doesn't happen where the app starts
    private val s = MutableStateFlow(Inner(loading = store.read(AccountStore.SECRETS) != null, name = defaultName, server = defaultServer))
    private val loaded = CompletableDeferred<Unit>()
    private val _state = MutableStateFlow(s.value.view())
    val state: StateFlow<AccountState> = _state

    private val saving = Mutex()
    private val rosterLock = Mutex() // one change or refresh of the list at a time
    private val active = MutableStateFlow(false)
    private val nudged = Channel<Unit>(Channel.CONFLATED)
    private val approvals = MutableStateFlow<Map<String, Approving>>(emptyMap())
    private var flow: Job? = null
    private var live: Job? = null
    private var published = ""

    private val retries = Channel<Unit>(Channel.CONFLATED)
    private var joining: Joining? = null

    private class Approving(val device: PublicKeys, val kind: String, val digits: String, val until: Long, val tries: Int = 0)

    /** A join code being used: trying it again keeps the same device key, in case the first try did arrive. */
    private class Joining(val code: String, val me: Identity, val signed: MutableSet<String> = mutableSetOf())

    init {
        if (!s.value.loading) loaded.complete(Unit)
        else scope.launch(ioDispatcher) {
            try {
                s.value = load(defaultName)
            } finally {
                change { it.copy(loading = false) }
                loaded.complete(Unit)
            }
            if (s.value.phase == AccountPhase.READY) goLive()
            s.value.pending?.takeIf { s.value.phase == AccountPhase.APPROVE }?.let { p -> flow = scope.launch { signedIn(p) } } // the app was closed while waiting
        }
    }

    /** Waits until the saved account has been read. */
    suspend fun loaded() = loaded.await()

    private fun load(defaultName: String): Inner {
        val blank = Inner(name = defaultName, server = defaultServer)
        val sec = store.read(AccountStore.SECRETS)?.let { runCatching { json.decodeFromString(SavedSecrets.serializer(), it.decodeToString()) }.getOrNull() } ?: return blank
        val st = store.read(AccountStore.STATE)?.let { runCatching { json.decodeFromString(SavedState.serializer(), it.decodeToString()) }.getOrNull() } ?: SavedState()
        val me = sec.seed?.let { runCatching { Identity(it) }.getOrNull() } ?: return blank
        val roster = if (st.entries.isEmpty()) null else runCatching { Roster.verify(st.account, st.entries) }.getOrNull()
        return blank.copy(
            me = me, signin = sec.signin?.takeIf { it.until > nowSeconds() }, pending = st.pending, ask = sec.ask, roster = roster,
            server = st.server.ifEmpty { defaultServer }, email = st.email, provider = st.provider, name = st.name.ifBlank { defaultName },
            recovery = st.recovery, removed = st.removed, devices = st.devices,
            keys = sec.keys.mapNotNull { (id, k) -> runCatching { id to DeviceKeys(k.id, k.key) }.getOrNull() }.toMap(),
        )
    }

    private inline fun change(crossinline f: (Inner) -> Inner) {
        s.update { f(it) }
        // two changes at once: whoever publishes last has looked at the newest
        do {
            val n = s.value
            _state.value = n.view()
        } while (s.value !== n)
    }

    /** Writes the newest state; whoever comes last wins, and nothing older can overwrite it. */
    private suspend fun save() = saving.withLock {
        val n = s.value
        withContext(ioDispatcher + NonCancellable) {
            if (n.me == null) {
                store.write(AccountStore.STATE, null)
                store.write(AccountStore.SECRETS, null)
                return@withContext
            }
            store.write(AccountStore.SECRETS, json.encodeToString(SavedSecrets.serializer(), SavedSecrets(n.me.seed(), n.signin, n.keys.mapValues { (_, k) -> SavedKey(k.deviceId, k.deviceKey) }, n.ask)).encodeToByteArray())
            store.write(
                AccountStore.STATE,
                json.encodeToString(SavedState.serializer(), SavedState(n.server, n.roster?.account.orEmpty(), n.email, n.provider, n.name, n.roster?.entries.orEmpty(), n.recovery, n.removed, n.pending, n.devices)).encodeToByteArray(),
            )
        }
    }

    private fun api(server: String = s.value.server) = ConnectApi(server.ifEmpty { throw AccountException("This copy of Burrow has no Connect server set.") }, http)

    /** The verified list and this device's identity, when it is on an account. */
    fun membership(): Pair<Roster, Identity>? = s.value.takeIf { it.phase == AccountPhase.READY }?.let { it.roster!! to it.me!! }

    private fun need(): Pair<Roster, Identity> = membership() ?: throw AccountException("This device isn't on an account.")

    /** Whether the app is in use: the connection for changes is only held while it is. */
    fun setActive(on: Boolean) {
        active.value = on
    }

    /** The network changed: try again now instead of after the current pause. */
    fun nudge() {
        nudged.trySend(Unit)
    }

    suspend fun config(): ConnectConfig = api().config()

    // ---- signing in ----

    /** Starts signing in and returns the page to open in the browser. It comes back through [finishSignin]. */
    suspend fun startSignin(provider: String?): String {
        loaded()
        if (membership() != null) throw AccountException("This phone is already on an account.")
        flow?.cancelAndJoin()
        val me = withContext(ioDispatcher) { Identity.random() }
        val f = SavedSignin(randomWord(32), randomWord(24), nowSeconds() + SIGNIN_LIMIT)
        change { Inner(name = it.name, server = defaultServer, me = me, signin = f) }
        save() // the app may be closed while the browser is open
        return api().signinUrl(me.id, f.verifier, f.state, kind, provider)
    }

    /**
     * The browser came back to burrow://signin. Any app can open that address, so it
     * counts only while a sign-in is under way and only with the state made for it.
     */
    suspend fun finishSignin(link: String): Boolean {
        if (!link.startsWith(ConnectApi.REDIRECT + "?")) return false
        loaded()
        val q = parseQuery(link.substringAfter('?').substringBefore('#'))
        val f = s.value.signin ?: return false
        if (s.value.phase != AccountPhase.SIGNIN || !constantTimeEquals(q["state"].orEmpty().encodeToByteArray(), f.state.encodeToByteArray())) return false
        var mine = false
        s.update { n -> mine = n.signin === f; if (mine) n.copy(signin = null) else n } // once
        if (!mine) return false
        val code = q["code"].orEmpty()
        when {
            nowSeconds() > f.until -> change { it.copy(error = "Signing in took too long. Try again.") }
            code.isEmpty() -> change { it.copy(error = "Signing in was canceled.") }
            else -> {
                change { it.copy(busy = true, error = null) }
                val me = s.value.me!!
                try {
                    val r = api().redeem(me, code, f.verifier, kind)
                    change { it.copy(pending = r, email = r.email, provider = r.provider, busy = false) }
                    save()
                    flow = scope.launch { signedIn(r) }
                    return true
                } catch (e: Exception) {
                    if (e is CancellationException) throw e
                    change { it.copy(busy = false, error = e.message) }
                }
            }
        }
        save()
        return true
    }

    /** Gives up signing in or waiting for approval. */
    suspend fun cancelSignin() {
        flow?.cancelAndJoin()
        if (membership() != null) return
        change { Inner(name = it.name, server = defaultServer) }
        save()
    }

    /** The server knows who this is. Now the device list decides. */
    private suspend fun signedIn(p: SignedIn) {
        val me = s.value.me ?: return
        while (true) {
            active.first { it }
            try {
                val entries = api().roster(me).second
                if (entries.isEmpty()) {
                    // the account's first device; a recovery code is made later, when the person is ready to keep it
                    val c = withContext(ioDispatcher) { Roster.start(p.account, me, kind) }
                    append(api(), me, p.account, c)
                    enter(c.roster, p.email, p.provider)
                    return
                }
                val why = askApproval(p, me) ?: return
                if (why.isEmpty()) continue // nobody had looked at the request yet, so asking again gives nothing away
                spent(why)
            } catch (e: Exception) {
                currentCoroutineContext().ensureActive()
                if (s.value.ask != null) {
                    spent(e.message.orEmpty())
                    continue
                }
                change { it.copy(digits = null, error = e.message) }
                if (e is ConnectException && e.status in setOf(401, 403, 409)) return
                pause(8000)
            }
        }
    }

    private suspend fun pause(ms: Long) = withTimeoutOrNull(ms) { nudged.receive() }

    /**
     * An attempt whose number was revealed is used up, whatever ended it. Another one
     * gives a server in the middle another chance, so only the person starts it.
     */
    private suspend fun spent(why: String) {
        retries.tryReceive()
        change { it.copy(ask = null, digits = null, confirm = false, error = why, retry = true) }
        save()
        retries.receive()
        change { it.copy(retry = false, error = null) }
    }

    fun tryAgain() {
        retries.trySend(Unit)
    }

    /**
     * One round of the six-digit approval (internal/account/join.go). Ends with null once
     * the list has this device and the person is being asked; "" when the request ran out
     * before anyone opened it; otherwise with why this try is over.
     */
    private suspend fun askApproval(p: SignedIn, me: Identity): String? {
        val a = api()
        var ask = s.value.ask // the app was closed while the digits were up
        var nonce = ByteArray(0)
        val id = ask?.join ?: Approval.nonce().let { nonce = it; a.askToJoin(me, Approval.commit(me.public, it)) }
        if (ask != null) change { it.copy(digits = ask!!.digits) }
        val asked = nowSeconds()
        var done = false
        try {
            while (true) {
                active.first { it }
                delay(1500)
                val cur = try {
                    a.join(me, id)
                } catch (e: ConnectDownException) {
                    continue
                } catch (e: ConnectException) {
                    if (e.status != 404) throw e
                    null // denied, run out, or approved and cleaned up
                }
                val ch = cur?.challenge
                if (ask == null && ch != null && ch.size == Approval.NONCE) {
                    val r = withContext(ioDispatcher) { Roster.verify(p.account, a.roster(me).second) }
                    val n = SavedAsk(id, r.seq, r.head, Approval.digits(p.account, r.head, me.public, nonce, ch))
                    ask = n
                    // noted before the number leaves this phone: from here on the try counts
                    change { it.copy(ask = n) }
                    save()
                    a.reveal(me, id, nonce)
                    change { it.copy(digits = n.digits, error = null) }
                }
                val seen = ask ?: when {
                    cur != null -> continue
                    nowSeconds() - asked > JOIN_LIFE - 30 -> return ""
                    else -> return "The other device said no."
                }
                val list = try {
                    listed(p, me, seen)
                } catch (e: ConnectDownException) {
                    continue
                }
                if (list != null) {
                    done = true
                    change { it.copy(confirm = true, digits = null, error = null) }
                    return null
                }
                if (cur == null) return "The other device said no, or the time ran out."
            }
        } finally {
            // when the whole app is closing the request stays: opening it again carries on from here
            if (!done && scope.isActive) withContext(NonCancellable) { runCatching { withTimeoutOrNull(5000) { a.dropJoin(me, id) } } }
        }
    }

    /** The account's list if this device is on it and it continues exactly the one whose digits were shown. */
    private suspend fun listed(p: SignedIn, me: Identity, seen: SavedAsk): Roster? = withContext(ioDispatcher) {
        val r = Roster.verify(p.account, api().roster(me).second)
        if (me.id !in r) return@withContext null
        if (!r.contains(seen.seq, seen.head)) throw AccountException("The account's device list isn't the one this phone was shown. It wasn't used.")
        r.also { it.key(me) }
    }

    /** The person says their other device approved this one. Only now is its list used. */
    suspend fun confirmApproval() = step {
        val n = s.value
        val p = n.pending
        val seen = n.ask
        if (!n.confirm || p == null || seen == null) throw AccountException("Start again.")
        val r = listed(p, n.me!!, seen) ?: throw AccountException("This phone isn't on the account's list any more. Start again.")
        enter(r, p.email, p.provider)
    }

    /** The person says it didn't: whoever put this device on a list, it wasn't them. */
    suspend fun rejectApproval() {
        stopAsking()
        change { Inner(name = it.name, server = defaultServer, error = "This phone isn't using the account, because someone may be interfering with the connection. Look at Devices on your other device and remove anything you don't recognize. Then try again on another network, or use a join code.") }
        save()
    }

    /** Saves a verified list that has this device on it and goes to work. */
    private suspend fun enter(r: Roster, email: String, provider: String) = withContext(NonCancellable) {
        change { it.copy(roster = r, email = email, provider = provider, pending = null, ask = null, confirm = false, retry = false, signin = null, removed = false, busy = false, error = null, digits = null, alert = null, notice = null) }
        published = ""
        save()
        goLive()
    }

    // ---- the other ways in ----

    /** Joins with a code one of the account's devices made: no sign-in, no approval. */
    suspend fun join(code: String) = step {
        loaded()
        val j = JoinCode.parse(code)
        if (membership() != null) throw AccountException("This phone is already on an account.")
        val inv = withContext(ioDispatcher) { Identity(j.seed) }
        val t = joining?.takeIf { it.code == inv.id } ?: Joining(inv.id, withContext(ioDispatcher) { Identity.random() }).also { joining = it }
        val me = t.me
        val server = j.server ?: defaultServer
        val a = api(server)
        val r = arrived(a, me, j.account, t.signed) ?: addSelf(a, inv, me, j.account, t.signed) { a.invited(inv, j.account) }
        joining = null
        stopAsking()
        change { Inner(name = it.name, server = server, me = me) }
        enter(r, "", "")
    }

    /** Lets this signed-in device in with the recovery code. */
    suspend fun recover(code: String) = step {
        val seed = Codes.decode(Codes.RECOVERY, code)
        val p = s.value.pending ?: throw AccountException("Sign in first, then use the recovery code.")
        val me = s.value.me!!
        val rec = withContext(ioDispatcher) { Identity(seed) }
        val a = api()
        val r = addSelf(a, rec, me, p.account, mutableSetOf()) { a.roster(me).second } // a wrong code leaves the waiting approval alone
        stopAsking()
        enter(r, p.email, p.provider)
    }

    /**
     * Replaces the account's device list with a new one that has only this device. The
     * other devices stop and have to be signed in again. No file is touched.
     */
    suspend fun startOver() = step {
        val p = s.value.pending ?: throw AccountException("Sign in first.")
        val me = s.value.me!!
        val c = withContext(ioDispatcher) { Roster.start(p.account, me, kind) }
        try {
            api().reset(me, c.entry)
        } catch (e: ConnectDownException) {
            arrived(api(), me, p.account, setOf(c.entry.hash)) ?: throw e
        }
        stopAsking()
        enter(c.roster, p.email, p.provider)
    }

    private suspend fun stopAsking() {
        flow?.cancelAndJoin()
        flow = null
    }

    private suspend fun step(block: suspend () -> Unit) {
        change { it.copy(busy = true) }
        try {
            block()
        } finally {
            change { it.copy(busy = false) }
        }
    }

    private suspend fun addSelf(a: ConnectApi, by: Identity, me: Identity, account: String, signed: MutableSet<String>, list: suspend () -> List<RosterEntry>): Roster {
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
                signed += c.entry.hash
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
        } catch (e: ConnectDownException) {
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
            if (all.none { it.hash in signed }) null else withContext(ioDispatcher) { Roster.verify(account, all) }
        } catch (e: ConnectDownException) {
            null
        } catch (e: ConnectException) {
            null // it doesn't know this device, so nothing arrived
        }
    }

    /**
     * Takes this device off the account and forgets it. If the server can't be reached
     * the device still forgets; another device can remove it from the list.
     */
    suspend fun signOut() {
        stopAsking()
        membership()?.let { (r, me) ->
            // the last device leaves the list as it is: a recovery code still opens it
            if (r.devices.size > 1) runCatching { withTimeoutOrNull(15_000) { edit { ro, i -> ro.remove(i, me.id) } } }
        }
        live?.cancelAndJoin()
        live = null
        approvals.value = emptyMap()
        change { Inner(name = it.name, server = defaultServer) }
        save()
    }

    // ---- the device list ----

    /** Fetches new entries and accepts them only if they continue the list this device has. */
    suspend fun refresh() = rosterLock.withLock { refreshLocked() }

    private suspend fun refreshLocked() {
        val (r, me) = need()
        val more = try {
            api().roster(me, r.seq).second
        } catch (e: ConnectException) {
            // only a signed entry can remove this device, so say so and keep working at home
            if (e.status == 401) alert("Burrow Connect no longer recognizes this phone. If you deleted the account or started it over, sign out here and sign in again.")
            throw e
        }
        if (more.isEmpty()) return
        val n = try {
            withContext(ioDispatcher) { r.extend(more) }
        } catch (e: AccountException) {
            alert("Burrow Connect sent a device list that doesn't check out. This phone keeps using the last good one.")
            throw e
        }
        adopt(n)
    }

    private fun alert(text: String?) = change { it.copy(alert = text) }

    /** Makes [n] the list in use and lets go of whoever is no longer on it. */
    private suspend fun adopt(n: Roster, mine: Boolean = false) {
        change { i ->
            val gone = i.me!!.id !in n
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
                keys = if (gone) emptyMap() else i.keys.filterKeys { it in n },
                devices = i.devices.filterKeys { it in n },
                joins = if (gone) emptyList() else i.joins.filter { it.device.id !in n },
            )
        }
        save()
        if (s.value.removed) live?.cancel()
    }

    /** Signs a change and appends it. If another device was first, takes that in and tries again on top. */
    private suspend fun edit(make: (Roster, Identity) -> Change): Change = rosterLock.withLock {
        var tries = 0
        while (true) {
            refreshLocked()
            val (r, me) = need()
            val c = withContext(ioDispatcher) { make(r, me) }
            try {
                append(api(), me, r.account, c)
            } catch (e: ConnectException) {
                if (e.code != "behind" || ++tries > 5) throw e
                continue
            }
            adopt(c.roster, mine = true)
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
        lastInvite?.let { (id, code, expires) ->
            if (expires - nowSeconds() > hours * 3600L - 15 * 60 && need().first.invites.containsKey(id)) return code to expires
        }
        // a NAS never becomes a manager, whatever the code allows
        val c = edit { r, me -> r.invite(me, manager = true, ttlSeconds = hours * 3600L) }
        val inv = c.made!!
        val server = s.value.server
        val code = Codes.encode(Codes.JOIN, inv.seed()) + "@" + c.roster.account + if (server != defaultServer) "#" + server.removePrefix("https://") else ""
        val expires = c.roster.invites.getValue(inv.id).expires
        lastInvite = Triple(inv.id, code, expires)
        return code to expires
    }

    /** Makes a new recovery code; the old one stops working. */
    fun dismissNotice() = change { it.copy(notice = null) }

    suspend fun newRecoveryCode(): String {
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
        val (r, me) = need()
        if (r.devices[me.id]?.manager != true) throw NotManagerException()
        val a = api()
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
        } ?: throw AccountException("The new device didn't answer. Check that Burrow is open there.")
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
        edit { r, me -> r.add(me, p.device, p.kind, p.kind != "nas") }
        approvals.update { it - id }
        change { i -> i.copy(joins = i.joins.filter { it.id != id }) }
    }

    suspend fun deny(id: String) {
        approvals.update { it - id }
        change { i -> i.copy(joins = i.joins.filter { it.id != id }) }
        val (_, me) = need()
        try {
            api().dropJoin(me, id)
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
                api().events(me, onOpen = {
                    change { it.copy(online = true, alert = null) }
                    catchUp("")
                }, onEvent = ::catchUp)
            } catch (e: Exception) {
                currentCoroutineContext().ensureActive()
                if (e is ConnectException && e.status in setOf(401, 403)) runCatching { whyRefused() }
                if (membership() == null) return
            }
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
        val (r, me) = membership() ?: return
        val all = api().roster(me).second
        try {
            withContext(ioDispatcher) { r.update(all) }
        } catch (e: RollbackException) {
            alert("This account was started over on another device, so this phone no longer belongs to it. Sign out here, then sign in again.")
        }
    }

    /** Asks the server for everything now, for a pull to refresh. */
    suspend fun reload() {
        refresh()
        catchUp("")
    }

    /** Fetches what an event says changed ("" for everything). */
    private suspend fun catchUp(what: String) {
        try {
            if (what == "" || what == "roster") refresh()
            val (r, me) = membership() ?: return
            if (what == "" || what == "roster") {
                publish()
                tidy()
            }
            if (what == "" || what == "plan") api().me(me).let { m -> change { it.copy(plan = m.plan, relay = m.relay, email = m.email.ifEmpty { it.email }, provider = m.provider.ifEmpty { it.provider }) } }
            if (what == "" || what == "presence" || what == "roster") loadDevices()
            if ((what == "" || what == "joins") && r.devices[me.id]?.manager == true) api().joins(me).let { js -> change { it.copy(joins = js) } }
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
        val rows = api().devices(me).filter { it.id in r }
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
            // a device that hasn't written under the new key yet keeps what it last said
            i.copy(devices = got.mapValues { (id, v) -> SavedDevice(v.first.online, v.first.lastSeen, v.second ?: i.devices[id]?.presence ?: Presence()) })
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
        api().publish(me, r.epoch, sealed)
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

    fun relayHeaders(url: String): Map<String, String> = s.value.me?.let { api().relayHeaders(it, url) }.orEmpty()

    /** Whether another device has the same list as this one, so nothing needs comparing. No information counts as the same. */
    internal fun sameList(theirs: RosterHead?): Boolean = theirs == null || theirs.seq < 1 || need().first.let { it.seq == theirs.seq && it.head == theirs.head }

    /**
     * Settles a difference between this device's list and [theirs], over the channel to
     * that device: whoever has the shorter list takes in the rest, checked like any other.
     * Throws when the two contradict each other: one of them was shown a false list.
     */
    internal suspend fun reconcile(theirs: RosterHead, api: BurrowApi) {
        fun fork(): Nothing {
            alert("One of your devices was given a different device list than this phone. Burrow stopped connecting them. Remove devices you don't recognize, or sign out and in again.")
            throw ForkException()
        }
        if (theirs.seq > need().first.seq) runCatching { refresh() }.onFailure { currentCoroutineContext().ensureActive() }
        val mine = need().first
        when {
            theirs.seq > mine.seq -> {
                // the server didn't have the rest, or didn't show it: the device does
                val more = api.deviceList(mine.seq)
                rosterLock.withLock {
                    val now = need().first
                    val n = try {
                        withContext(ioDispatcher) { now.extend(more.drop(now.seq - mine.seq)) }
                    } catch (e: AccountException) {
                        fork()
                    }
                    if (!n.contains(theirs.seq, theirs.head)) fork()
                    adopt(n)
                }
            }
            !mine.contains(theirs.seq, theirs.head) -> fork()
            theirs.seq < mine.seq -> try {
                api.sendDeviceList(theirs.seq, mine.entries.drop(theirs.seq))
            } catch (e: ApiException) {
                // it gets the rest from the server; what it has is part of this list
            }
        }
    }

    companion object {
        private const val SIGNIN_LIMIT = 15 * 60L
        private const val JOIN_LIFE = 10 * 60L // how long the server keeps a request
        private const val APPROVAL_LIMIT = 5 * 60L
    }
}

class WrongDigitsException : AccountException("Those digits don't match the ones on the new device.")

/** Two devices of an account hold device lists that contradict each other. */
class ForkException : AccountException("That device has a different device list. One of the two was shown a false one.")
