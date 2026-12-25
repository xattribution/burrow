package io.github.xattribution.burrow.core

import kotlinx.serialization.KSerializer
import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import kotlinx.serialization.builtins.ListSerializer
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonObjectBuilder
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import kotlin.io.encoding.Base64

// Talking to the Connect server (docs/CONNECT.md section 4). It is a messenger that
// may lie: nothing here decides who belongs to the account. That is Roster's job.

/** Plain HTTPS for the Connect server; the platform supplies it (OkHttp). */
interface ConnectHttp {
    /** Throws an IOException-like error of the platform when the server can't be reached. */
    suspend fun send(method: String, url: String, headers: Map<String, String>, body: ByteArray?): ConnectReply

    /** Reads a stream of lines until it ends or goes quiet for [quietMs]. Returns the status. */
    suspend fun lines(url: String, headers: Map<String, String>, quietMs: Long, onOpen: suspend () -> Unit, onLine: suspend (String) -> Unit): ConnectReply

    /** A GET to an address someone just typed, where anything may answer: ten seconds and 64 KB at most, no redirects. Status 0: it isn't a web server like that. */
    suspend fun peek(url: String): ConnectReply
}

class ConnectReply(val status: Int, val body: ByteArray)

/** The Connect server said no: [code] is its machine word, [message] a sentence for the person. */
class ConnectException(val status: Int, val code: String, message: String) : AccountException(message)

open class ConnectDownException(cause: Throwable? = null, message: String = "Can't connect. Check the internet connection.") : Exception(message, cause)

/** Something answered, with a certificate this device doesn't trust. */
class ConnectUntrustedException(cause: Throwable? = null) : ConnectDownException(cause, "Can't connect safely. The Connect server's certificate isn't trusted.")

/** Trouble on the way or a server that is busy: worth another try, and no answer to anything. */
fun transient(e: Exception) = e is ConnectDownException || e is ConnectException && (e.status == 429 || e.status >= 500)

@Serializable
data class ConnectConfig(
    val name: String = "", val version: String = "",
    val providers: List<String> = emptyList(),
    @SerialName("self_hosted") val selfHosted: Boolean = false,
)

/** What only a Connect server says about itself: here nothing may be missing, or any JSON would pass for one. */
@Serializable
private class ConnectProof(val version: String, val providers: List<String>, @SerialName("self_hosted") val selfHosted: Boolean)

/**
 * Asks whether a Connect server answers at [server] and which ways to sign in it has.
 * Nothing about this device or its account goes there.
 */
internal suspend fun askServer(http: ConnectHttp, server: String): List<String> {
    val name = serverName(server)
    val r = try {
        http.peek("$server/v1/config")
    } catch (e: ConnectUntrustedException) {
        throw AccountException("The certificate of $name isn't trusted. The server needs one for this address from a public authority, such as Let's Encrypt.")
    } catch (e: ConnectDownException) {
        throw AccountException("No server found at $name. Check the address, and that the server is on.")
    }
    if (r.status == 429 || r.status >= 500) throw AccountException("$name has a problem right now (error ${r.status}). Check the server, then try again.")
    val c = if (r.status == 200) runCatching { json.decodeFromString(ConnectProof.serializer(), r.body.decodeToString()) }.getOrNull() else null
    return c?.providers ?: throw AccountException("No Connect server found at $name, something else answers there. Check the address and the port.")
}

@Serializable
data class SignedIn(
    val account: String, val email: String = "", val provider: String = "", val devices: Int = 0,
    /** A page of a server that is a NAS itself, where the person can let this device in. */
    @SerialName("approve_at") val approveAt: String = "",
    /** That NAS put this device on the list already. */
    val added: Boolean = false,
)

@Serializable
data class Plan(val state: String = "", val until: Long = 0)

@Serializable
data class RelayUse(val used: Long = 0, val limit: Long = 0)

@Serializable
data class AccountInfo(val account: String = "", val email: String = "", val provider: String = "", val plan: Plan = Plan(), val relay: RelayUse = RelayUse(), val cloudflare: Boolean = false)

/** What a device tells the account's other devices about itself, sealed with the account key. */
@Serializable
data class Presence(
    val name: String = "",
    val model: String = "",
    val version: String = "",
    val lan: List<String>? = null,
    val public: String = "",
    val pins: List<String>? = null,
    val tether: String = "",
    val folders: Int = 0,
    val files: Long = 0,
    /** Of the disks its folders are on, roughly. */
    val free: Long = 0,
    val total: Long = 0,
)

@Serializable
internal class DeviceRow(
    val id: String, val kind: String = "", val online: Boolean = false, @SerialName("last_seen") val lastSeen: Long = 0, val epoch: Int = 0,
    @Serializable(Bytes::class) val sealed: ByteArray? = null,
    /** Its connection to the server leads through Cloudflare. */
    val cloudflare: Boolean = false,
)

/** A device waiting to be approved. */
@Serializable
class JoinRequest(
    val id: String,
    val device: PublicKeys = PublicKeys(),
    val kind: String = "",
    @Serializable(Bytes::class) val commit: ByteArray? = null,
    val created: Long = 0,
    val expires: Long = 0,
    val ip: String = "",
    @Serializable(Bytes::class) val challenge: ByteArray? = null,
    @Serializable(Bytes::class) val reveal: ByteArray? = null,
)

@Serializable
private class NewJoin(val id: String, val expires: Long = 0)

@Serializable
private class RosterReply(val account: String = "", val entries: List<RosterEntry> = emptyList())

@Serializable
private class ConnectError(val error: String = "", val code: String = "")

/** The Connect server's calls. Each is signed by the identity it is made for; there is no token. */
class ConnectApi(val server: String, private val http: ConnectHttp) {
    private val host = server.substringAfter("://")

    private suspend fun call(by: Identity?, method: String, path: String, body: String? = null): ByteArray {
        val bytes = body?.encodeToByteArray()
        val headers = buildMap {
            if (by != null) put("Authorization", by.authorization(method, host, path, bytes ?: ByteArray(0)))
            if (bytes != null) put("Content-Type", "application/json")
        }
        val r = http.send(method, server + path, headers, bytes)
        if (r.status !in 200..299) throw errorOf(r)
        if (r.status == 202) throw ConnectException(202, "waiting", "Still waiting.")
        return r.body
    }

    private fun errorOf(r: ConnectReply): ConnectException {
        val e = runCatching { json.decodeFromString(ConnectError.serializer(), r.body.decodeToString()) }.getOrDefault(ConnectError())
        return ConnectException(r.status, e.code, plain(e.code) ?: e.error.ifBlank { "The Connect server answered with error ${r.status}." + if (r.status >= 500) " Try again in a moment." else "" })
    }

    /** What a server that is a NAS refuses, with what to do about it. */
    private fun plain(code: String): String? = when (code) {
        "turned_off" -> "Your username is turned off on the NAS. An admin can turn it on again there."
        "signed_out" -> "Your password was reset, so this phone is being signed out. Sign in again with the new password."
        "own_device" -> "Your account runs on this NAS, so it can't be removed."
        else -> null
    }

    private fun <T> read(b: ByteArray, s: KSerializer<T>): T = try {
        json.decodeFromString(s, b.decodeToString())
    } catch (e: IllegalArgumentException) {
        throw ConnectException(200, "unreadable", "The Connect server sent something this app doesn't understand. Update the app.")
    }

    private fun obj(f: JsonObjectBuilder.() -> Unit): String = buildJsonObject(f).toString()
    private fun element(p: PublicKeys): JsonObject = json.encodeToJsonElement(PublicKeys.serializer(), p) as JsonObject

    suspend fun config(): ConnectConfig = read(call(null, "GET", "/v1/config"), ConnectConfig.serializer())

    /** Trades the code the browser came back with. [me]'s keys become known to the server here. */
    suspend fun redeem(me: Identity, code: String, verifier: String, kind: String): SignedIn =
        read(call(me, "POST", "/v1/signin/redeem", obj { put("code", code); put("verifier", verifier); put("device", element(me.public)); put("kind", kind) }), SignedIn.serializer())

    /** The entries after the first [after]. */
    suspend fun roster(by: Identity, after: Int = 0): Pair<String, List<RosterEntry>> =
        read(call(by, "GET", "/v1/roster?after=$after"), RosterReply.serializer()).let { it.account to it.entries }

    /** The list for whoever holds a join code. */
    suspend fun invited(invite: Identity, account: String): List<RosterEntry> =
        read(call(invite, "GET", "/v1/invite?account=${percentEncode(account)}"), RosterReply.serializer()).entries

    suspend fun append(me: Identity, account: String, e: RosterEntry) {
        call(me, "POST", "/v1/roster", obj { put("account", account); put("entry", json.encodeToJsonElement(RosterEntry.serializer(), e)) })
    }

    suspend fun reset(me: Identity, e: RosterEntry) {
        call(me, "POST", "/v1/roster/reset", obj { put("entry", json.encodeToJsonElement(RosterEntry.serializer(), e)) })
    }

    suspend fun me(by: Identity): AccountInfo = read(call(by, "GET", "/v1/me"), AccountInfo.serializer())
    internal suspend fun devices(by: Identity): List<DeviceRow> = read(call(by, "GET", "/v1/devices"), ListSerializer(DeviceRow.serializer()))

    suspend fun publish(me: Identity, epoch: Int, sealed: ByteArray) {
        call(me, "PUT", "/v1/presence", obj { put("epoch", epoch); put("sealed", Base64.encode(sealed)) })
    }

    // ---- approving ----

    suspend fun askToJoin(me: Identity, commit: ByteArray): String =
        read(call(me, "POST", "/v1/joins", obj { put("commit", Base64.encode(commit)) }), NewJoin.serializer()).id

    suspend fun joins(by: Identity): List<JoinRequest> = read(call(by, "GET", "/v1/joins"), ListSerializer(JoinRequest.serializer()))
    suspend fun join(by: Identity, id: String): JoinRequest = read(call(by, "GET", "/v1/joins/${percentEncode(id)}"), JoinRequest.serializer())

    suspend fun challenge(by: Identity, id: String, nonce: ByteArray) {
        call(by, "POST", "/v1/joins/${percentEncode(id)}/challenge", obj { put("nonce", Base64.encode(nonce)) })
    }

    suspend fun reveal(me: Identity, id: String, nonce: ByteArray) {
        call(me, "POST", "/v1/joins/${percentEncode(id)}/reveal", obj { put("nonce", Base64.encode(nonce)) })
    }

    suspend fun dropJoin(by: Identity, id: String) {
        call(by, "DELETE", "/v1/joins/${percentEncode(id)}")
    }

    // ---- staying in touch ----

    /** Listens for changes until the stream ends; [onEvent] gets "roster", "joins", "presence" or "plan". */
    suspend fun events(me: Identity, onOpen: suspend () -> Unit, onEvent: suspend (String) -> Unit) {
        // the server sends a comment every 20 seconds: three missed means the connection is dead
        val r = http.lines(server + "/v1/events", mapOf("Authorization" to me.authorization("GET", host, "/v1/events", ByteArray(0))), 70_000, onOpen) { l ->
            if (l.startsWith("event:")) onEvent(l.substringAfter(':').trim())
        }
        if (r.status != 200) throw errorOf(r)
    }

    /** The address of another device of the account, through this server. Only sealed bytes go this way. */
    fun relay(device: String) = "$server/r/$device"

    /** The header a request to [relay] needs; [url] is the full address it is posted to. */
    fun relayHeaders(me: Identity, url: String): Map<String, String> =
        mapOf("Authorization" to me.authorization("POST", host, url.removePrefix(server), null))

    /** The page the browser signs in on. [provider] skips the page that asks which one; [redirect] is the app's own link it ends at. */
    fun signinUrl(me: String, verifier: String, state: String, kind: String, provider: String?, redirect: String, add: Boolean = false): String {
        val challenge = b64url.encode(Crypto.sha256(verifier.encodeToByteArray())).trimEnd('=')
        val q = listOf("device" to me, "challenge" to challenge, "redirect" to redirect, "state" to state, "kind" to kind) + if (add) listOf("add" to "1") else emptyList()
        return "$server/signin" + (provider?.let { "/$it" } ?: "") + "?" + q.joinToString("&") { (k, v) -> "$k=${percentEncode(v)}" }
    }
}

/** A random word for a PKCE verifier or a state. */
internal fun randomWord(bytes: Int) = b64url.encode(Crypto.random(bytes)).trimEnd('=')
