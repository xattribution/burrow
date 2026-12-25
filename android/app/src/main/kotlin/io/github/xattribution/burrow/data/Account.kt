package io.github.xattribution.burrow.data

import android.content.Context
import android.net.ConnectivityManager
import android.net.Network
import android.net.NetworkCapabilities
import android.util.AtomicFile
import android.util.Log
import io.github.xattribution.burrow.core.AccountClient
import io.github.xattribution.burrow.core.AccountDisabledException
import io.github.xattribution.burrow.core.AccountStore
import io.github.xattribution.burrow.core.BurrowApi
import io.github.xattribution.burrow.core.DeviceReach
import io.github.xattribution.burrow.core.UnreachableException
import io.github.xattribution.burrow.core.Way
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import java.io.File
import java.io.FileNotFoundException

/**
 * The account's files, outside every backup. The keys are sealed with the Android
 * Keystore; the rest is the signed device list and what the devices are called.
 */
class AccountFiles(context: Context, private val wrapper: KeyWrapper) : AccountStore {
    private val dir = File(context.noBackupFilesDir, "account")

    private fun file(name: String) = AtomicFile(File(dir, name))

    override fun read(name: String): ByteArray? = try {
        file(name).readFully().let { if (name == AccountStore.SECRETS) wrapper.unwrap(it) else it }
    } catch (e: FileNotFoundException) {
        null
    } catch (e: Exception) {
        // the Keystore key is gone or the file is damaged: this phone has to sign in again
        Log.w("BurrowAccount", "couldn't read $name: ${e.javaClass.simpleName}")
        null
    }

    override fun write(name: String, data: ByteArray?) {
        if (data == null) {
            file(name).delete()
            if (name == AccountStore.SECRETS) wrapper.forget()
            return
        }
        dir.mkdirs()
        val f = file(name)
        val out = f.startWrite()
        try {
            out.write(if (name == AccountStore.SECRETS) wrapper.wrap(data) else data)
            f.finishWrite(out)
        } catch (e: Exception) {
            f.failWrite(out)
            throw e
        }
    }
}

/** A Burrow the app talks to through the encrypted channel: the one it is paired with, or a device of the account. */
interface BurrowConn {
    val status: StateFlow<Link>
    suspend fun <T> use(block: suspend (BurrowApi) -> T): T

    /** The address requests go to right now, where that can change under a long one. */
    val base: String? get() = null
}

/** One of the account's devices. */
class DeviceConnection(account: AccountClient, id: String, scope: CoroutineScope, net: Network) : BurrowConn {
    private val reach = DeviceReach(account, id, scope, net::nearby)
    private val _status = MutableStateFlow<Link>(Link.Unknown)
    override val status: StateFlow<Link> = _status

    fun networkChanged() = reach.networkChanged()
    @Volatile private var awake = false

    /** What the account says about the device. Once it went away, how it was reached before says nothing. */
    fun heard(asleep: Boolean) {
        if (asleep && awake) _status.value = Link.Unknown
        awake = !asleep
    }

    override val base: String? get() = reach.base

    private fun seen() = reach.path.value?.let { Link.Online(it == Way.HOME, "", way = it) }

    /** Finds out how it is connected before anything is opened there. */
    suspend fun peek() {
        reach.peek()
        seen()?.let { _status.value = it }
    }

    override suspend fun <T> use(block: suspend (BurrowApi) -> T): T = try {
        reach.use(block).also { seen()?.let { l -> _status.value = l } }
    } catch (e: UnreachableException) {
        _status.value = Link.Offline(e.message.orEmpty())
        throw e
    } catch (e: AccountDisabledException) {
        _status.value = Link.Disabled(e.message.orEmpty())
        throw e
    }

    /** What the phone is connected to, watched once for all devices. */
    class Network(context: Context) {
        private val cm = context.getSystemService(ConnectivityManager::class.java)

        private fun caps() = cm.getNetworkCapabilities(cm.activeNetwork)

        /** Wi-Fi or Ethernet, also behind a VPN: a device's home address may answer. */
        fun nearby(): Boolean = caps()?.let { it.hasTransport(NetworkCapabilities.TRANSPORT_WIFI) || it.hasTransport(NetworkCapabilities.TRANSPORT_ETHERNET) || it.hasTransport(NetworkCapabilities.TRANSPORT_VPN) } ?: false

        fun unmetered(): Boolean = caps()?.hasCapability(NetworkCapabilities.NET_CAPABILITY_NOT_METERED) ?: false

        fun onChange(block: () -> Unit) {
            runCatching {
                cm.registerDefaultNetworkCallback(object : ConnectivityManager.NetworkCallback() {
                    override fun onAvailable(network: android.net.Network) = block()
                    override fun onLost(network: android.net.Network) = block()
                })
            }
        }
    }
}
