package io.github.xattribution.burrow

import androidx.work.Configuration
import androidx.work.testing.SynchronousExecutor
import androidx.work.testing.WorkManagerTestInitHelper
import io.github.xattribution.burrow.core.ConnectHttp
import io.github.xattribution.burrow.core.ConnectReply
import io.github.xattribution.burrow.core.OkHttpConnect
import io.github.xattribution.burrow.data.KeyWrapper

/** Where screenshots go: each edition's in its own folder. */
const val SHOTS = "build/outputs/roborazzi/" + BuildConfig.FLAVOR

/** The screens people have: a phone, and a foldable's cover and inside. */
const val PHONE = "w411dp-h914dp-port-xxhdpi"
const val COVER = "w412dp-h960dp-port-xhdpi"
const val OPEN = "w880dp-h980dp-port-xhdpi"

/** The app under Robolectric: a test WorkManager, and no Android Keystore (Robolectric has none). */
class TestApp : BurrowApp() {
    override fun onCreate() {
        WorkManagerTestInitHelper.initializeTestWorkManager(this, Configuration.Builder().setExecutor(SynchronousExecutor()).build())
        getSharedPreferences("allow", MODE_PRIVATE).edit().putBoolean("asked", true).commit() // AllowTest is about that step
        super.onCreate()
    }

    /** Robolectric can't answer the All files access check; tests flip this instead. */
    var allFiles = false

    override fun phoneAccess() = allFiles

    /** The Connect server a test runs; empty, as in the edition without accounts, unless it sets one. */
    override fun connectUrl() = connect

    /** Calls to the Connect server matching [failing] ("POST /v1/roster") get this far and are answered with an error. */
    override fun connectHttp() = object : ConnectHttp {
        override suspend fun send(method: String, url: String, headers: Map<String, String>, body: ByteArray?): ConnectReply =
            real.send(method, url, headers, body).let { r -> if (failing?.invoke("$method /" + url.substringAfter("://").substringAfter('/')) == true) ConnectReply(502, ByteArray(0)) else r }

        override suspend fun lines(url: String, headers: Map<String, String>, quietMs: Long, onOpen: suspend () -> Unit, onLine: suspend (String) -> Unit) =
            if (failing?.invoke("GET /v1/events") == true) ConnectReply(502, ByteArray(0)) else real.lines(url, headers, quietMs, onOpen, onLine)

        override suspend fun peek(url: String) = chosen ?: real.peek(url)
    }

    /** The way to the server. A test with a server that made its own certificate sets one that takes it. */
    @Volatile var real: ConnectHttp = OkHttpConnect()

    /** What a server says when it is chosen; null asks the real one. */
    @Volatile var chosen: ConnectReply? = null

    @Volatile var failing: ((String) -> Boolean)? = null

    /** Tests check problem reports themselves (ProblemsTest), not in the background of others. */
    override fun reportProblems(problems: io.github.xattribution.burrow.work.Problems) {}

    companion object {
        @Volatile var connect = ""
    }

    override fun keyWrapper(alias: String) = object : KeyWrapper {
        override fun wrap(plain: ByteArray) = plain.reversedArray()
        override fun unwrap(sealed: ByteArray) = sealed.reversedArray()
    }
}
