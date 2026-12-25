package io.github.xattribution.burrow.testing

import okhttp3.FormBody
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody
import java.io.File
import java.net.URLDecoder
import java.nio.file.Files
import java.security.SecureRandom
import java.security.cert.X509Certificate
import java.util.concurrent.TimeUnit
import javax.net.ssl.SSLContext
import javax.net.ssl.X509TrustManager

/** A real Burrow that is its own Connect server (BURROW_SERVE_CONNECT), with the admin "ann" signed in to its web UI. */
class NasWorld(vararg folders: String = arrayOf("Photos"), before: (File) -> Unit = {}) : AutoCloseable {
    private val dir: File = Files.createTempDirectory("burrow-nas-test").toFile()
    private val port = ConnectWorld.freePort()
    private val home = "https://127.0.0.1:${ConnectWorld.freePort()}"
    private val log = File(dir, "burrow.log")
    val url = "https://localhost:$port"
    val data = File(dir, "data")
    val files = File(data, "Photos")
    private val proc: Process
    private val ann = trusting()

    init {
        folders.forEach { File(data, it).mkdirs() }
        before(data)
        val pb = ProcessBuilder(ConnectWorld.burrow.absolutePath)
        pb.environment().apply {
            keys.removeIf { it.startsWith("BURROW_") }
            put("HOME", dir.absolutePath)
            put("BURROW_SERVE_CONNECT", url)
            put("BURROW_ADDR", home.substringAfter("://"))
            put("BURROW_PUBLIC_ADDR", "127.0.0.1:$port")
            put("BURROW_TETHER_BIN", "none")
            listOf("DATA" to "data", "STATE" to "state", "DROP" to "drop").forEach { (k, v) -> put("BURROW_$k", File(dir, v).apply { mkdirs() }.absolutePath) }
        }
        proc = pb.redirectErrorStream(true).redirectOutput(log).start()
        ConnectWorld.waitFor("Burrow", log) { runCatching { ann.newCall(Request.Builder().url("$home/healthz").build()).execute().use { it.code == 200 } }.getOrDefault(false) }
        web("POST", "/api/setup", """{"user":"ann","password":"$PASSWORD","roots":[${folders.joinToString(",") { "\"$it\"" }}]}""")
        web("PUT", "/api/settings", """{"lan_url":"$home"}""") // loopback stands in for the home network
        web("PATCH", "/api/app/device", """{"name":"$NAME"}""")
    }

    /** The web UI at home, as the admin or as whoever is signed in in [by]. */
    fun web(method: String, path: String, body: String? = null, by: OkHttpClient = ann): String =
        by.newCall(Request.Builder().url(home + path).header("X-Burrow", "1").method(method, if (method == "GET") null else (body ?: "{}").toRequestBody("application/json".toMediaType())).build()).execute().use {
            val t = it.body.string()
            check(it.code == 200) { "$method $path: ${it.code} $t\n${log.readText()}" }
            t
        }

    /** Another person's browser, signed in to the web UI. */
    fun person(name: String) = trusting().also { web("POST", "/api/login", """{"user":"$name","password":"$PASSWORD"}""", it) }

    /** Straight into its database, for what takes an AI and a day otherwise. */
    fun db(sql: String) = java.sql.DriverManager.getConnection("jdbc:sqlite:" + File(dir, "state/burrow.db").absolutePath + "?busy_timeout=5000").use { db -> db.createStatement().use { it.executeUpdate(sql) } }

    /** The requests to join, as the web UI shows them. */
    fun joins(by: OkHttpClient = ann): List<String> = Regex("\"joins\":\\[(.*?)]").find(web("GET", "/api/app/state", by = by))?.groupValues?.get(1).orEmpty().let { j -> Regex("\"id\":\"([^\"]+)\"").findAll(j).map { it.groupValues[1] }.toList() }

    fun userId(name: String): String = Regex("\\{[^{}]*\"username\":\"$name\"").find(web("GET", "/api/users"))!!.value.let { Regex("\"id\":(\\d+)").find(it)!!.groupValues[1] }

    /** Plays the browser a device opens: the NAS's own sign-in form, then the question about the device. Returns where it is sent back to. */
    fun signIn(page: String, name: String, password: String = PASSWORD): String {
        val b = trusting()
        fun next(from: String) = b.newCall(Request.Builder().url(from).build()).execute().use { check(it.code == 303) { "$from: ${it.code} ${it.body.string()}" }; url + it.header("Location") }
        val form = next(page).let { if ("/?next=" in it) it else next(it) } // a page of one way to sign in leads to the usual one
        check("/?next=" in form) { form }
        b.newCall(Request.Builder().url("$url/api/login").header("X-Burrow", "1").post("""{"user":"$name","password":"$password"}""".toRequestBody("application/json".toMediaType())).build()).execute().use { check(it.code == 200) { "login: ${it.code} ${it.body.string()}" } }
        val consent = next(url + URLDecoder.decode(form.substringAfter("next="), "UTF-8"))
        val html = b.newCall(Request.Builder().url(consent).build()).execute().use { it.body.string() }
        val csrf = Regex("name=\"csrf\" value=\"([^\"]+)\"").find(html)!!.groupValues[1]
        val action = Regex("<form method=\"post\" action=\"([^\"]+)\"").find(html)!!.groupValues[1].replace("&amp;", "&")
        return b.newCall(Request.Builder().url(url + action).post(FormBody.Builder().add("csrf", csrf).build()).build()).execute().use {
            check(it.code == 303) { "consent: ${it.code} ${it.body.string()}" }
            it.header("Location")!!
        }
    }

    override fun close() {
        proc.destroy()
        proc.waitFor(10, TimeUnit.SECONDS)
        dir.deleteRecursively()
    }

    companion object {
        const val NAME = "Atlas"
        const val PASSWORD = "correct horse battery"

        /** Burrow makes its own certificate here; a proxy has a real one in front of it. */
        fun trusting(base: OkHttpClient = ConnectWorld.browser()): OkHttpClient {
            val tm = object : X509TrustManager {
                override fun checkClientTrusted(c: Array<X509Certificate>, a: String) {}
                override fun checkServerTrusted(c: Array<X509Certificate>, a: String) {}
                override fun getAcceptedIssuers() = arrayOf<X509Certificate>()
            }
            val ctx = SSLContext.getInstance("TLS").apply { init(null, arrayOf(tm), SecureRandom()) }
            return base.newBuilder().sslSocketFactory(ctx.socketFactory, tm).hostnameVerifier { _, _ -> true }.build()
        }
    }
}
