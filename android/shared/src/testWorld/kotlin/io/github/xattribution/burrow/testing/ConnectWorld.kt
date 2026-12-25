package io.github.xattribution.burrow.testing

import okhttp3.Cookie
import okhttp3.CookieJar
import okhttp3.FormBody
import okhttp3.HttpUrl
import okhttp3.HttpUrl.Companion.toHttpUrl
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody
import java.io.File
import java.net.ServerSocket
import java.nio.file.Files
import java.util.concurrent.TimeUnit

/**
 * A real Connect server with the developer sign-in and real `burrow app` nodes, built
 * from the Go code in the repo and run as processes, for the shared and the app tests.
 */
class ConnectWorld(private val passwords: Boolean = false) : AutoCloseable {
    private val dir: File = Files.createTempDirectory("burrow-connect-test").toFile()
    private val port = freePort()
    val url = "http://127.0.0.1:$port"
    private val procs = mutableListOf<Process>()
    private val log = File(dir, "connect.log")

    private var server: Process? = null

    init {
        startServer()
    }

    private fun connect(vararg args: String) = ProcessBuilder(connect.absolutePath, *args).apply {
        environment().apply {
            keys.removeIf { it.startsWith("BURROW_") }
            if (passwords) put("BURROW_CONNECT_URL", url) else put("BURROW_CONNECT_DEV", "1") // nothing but its address, as an owner starts it
            put("BURROW_CONNECT_HTTP_ADDR", "127.0.0.1:$port")
            put("BURROW_CONNECT_HEALTH_ADDR", "127.0.0.1:${freePort()}") // others may run one on this machine
            put("BURROW_CONNECT_DATA", File(dir, "connect").apply { mkdirs() }.absolutePath)
        }
    }

    fun startServer() {
        server = connect().redirectErrorStream(true).redirectOutput(log).start().also { procs += it }
        waitFor("the Connect server", log) { get("$url/healthz").first == 200 }
    }

    fun stopServer() {
        server?.destroy()
        server?.waitFor(10, TimeUnit.SECONDS)
    }

    /** Runs SQL on the stopped server's database: as if days had passed. */
    fun serverDb(sql: String) = java.sql.DriverManager.getConnection("jdbc:sqlite:" + File(dir, "connect/connect.db").absolutePath).use { db -> db.createStatement().use { it.executeUpdate(sql) } }

    override fun close() {
        procs.forEach { it.destroy() }
        procs.forEach { it.waitFor(10, TimeUnit.SECONDS) }
        dir.deleteRecursively()
    }

    /** Makes a login with a key from the server, like the person who runs it. */
    fun addLogin(name: String, password: String) {
        val said = connect("invite").redirectErrorStream(true).start().let { p -> p.inputStream.bufferedReader().readText().also { p.waitFor() } }
        val key = Regex("/setup#([A-Z-]+)").find(said)?.groupValues?.get(1) ?: error(said)
        val b = browser()
        b.fill("$url/setup", "key" to key, "username" to name, "password" to password)
    }

    /** Plays the browser on a server with usernames and passwords. */
    fun signInAs(signinUrl: String, name: String, password: String): String {
        val b = browser()
        return b.agree(b.fill(signinUrl, "username" to name, "password" to password))
    }

    /** Fills in the form on [page] and returns where that leads. */
    private fun okhttp3.OkHttpClient.fill(page: String, vararg fields: Pair<String, String>): String {
        val html = newCall(Request.Builder().url(page).build()).execute().use { it.body.string() }
        val form = FormBody.Builder().add("csrf", Regex("name=\"csrf\" value=\"([^\"]+)\"").find(html)!!.groupValues[1])
        fields.forEach { (k, v) -> form.add(k, v) }
        val action = Regex("<form method=\"post\" action=\"([^\"]+)\"").find(html)!!.groupValues[1].replace("&amp;", "&")
        return newCall(Request.Builder().url(url + action).post(form.build()).build()).execute().use {
            check(it.code == 303) { "$page: ${it.code} ${it.body.string()}" }
            url + it.header("Location")
        }
    }

    /** Plays the browser: signs in as [email], agrees, and returns where it is sent back to. */
    fun signIn(signinUrl: String, email: String): String {
        val b = browser()
        val u = signinUrl.toHttpUrl().newBuilder().encodedPath("/signin/dev").setQueryParameter("as", email).build()
        val consent = b.newCall(Request.Builder().url(u).build()).execute().use { check(it.code == 303) { "sign-in: ${it.code} ${it.body.string()}" }; url + it.header("Location") }
        return b.agree(consent)
    }

    private fun okhttp3.OkHttpClient.agree(consent: String): String {
        val (page, csp) = newCall(Request.Builder().url(consent).build()).execute().use { it.body.string() to it.header("Content-Security-Policy").orEmpty() }
        val csrf = Regex("name=\"csrf\" value=\"([^\"]+)\"").find(page)!!.groupValues[1]
        val action = Regex("<form method=\"post\" action=\"([^\"]+)\"").find(page)!!.groupValues[1].replace("&amp;", "&")
        return newCall(Request.Builder().url(url + action).post(FormBody.Builder().add("csrf", csrf).build()).build()).execute().use {
            check(it.code == 303) { "consent: ${it.code} ${it.body.string()}" }
            // a browser holds a form to the page's form-action, also where its answer redirects to
            val back = it.header("Location")!!
            val allowed = csp.substringAfter("form-action ", "").substringBefore(';').split(' ')
            check(allowed.any { if (it.endsWith(":*")) back.startsWith(it.dropLast(1)) else back.substringBefore("//") == it }) { "a browser wouldn't go back to $back, only to $allowed" }
            back
        }
    }

    /** A computer running Burrow. [lan] false: its home address answers nobody, like being away. */
    fun node(name: String, lan: Boolean = true) = Node(name, lan)

    /** A device someone took over: it says evil.txt is called [lie], and that a synced folder holds [lie] too. */
    fun hostile(name: String, lie: String) = Node(name, true, lie)

    inner class Node internal constructor(val name: String, private val lan: Boolean, private val lie: String? = null) {
        val home = File(dir, "node-${name.filter(Char::isLetterOrDigit)}").apply { mkdirs() }
        private val state = File(home, "state").apply { mkdirs() }
        val files = File(home, "files").apply { mkdirs() }
        val lanPort = freePort()
        private val nodeLog = File(home, "node.log")
        private var proc: Process? = null
        private var base = ""
        private var http = browser()

        init {
            start()
            // the address other devices are told; loopback stands in for the home network
            stop()
            java.sql.DriverManager.getConnection("jdbc:sqlite:" + File(state, "burrow.db").absolutePath).use { db ->
                db.createStatement().use { it.executeUpdate("INSERT OR REPLACE INTO settings(k,v) VALUES('lan_url','https://127.0.0.1:${if (lan) lanPort else 1}')") }
            }
            start()
            api("PATCH", "/api/app/device", """{"name":"$name"}""")
        }

        fun start() {
            File(state, "app.json").delete()
            val pb = ProcessBuilder((if (lie == null) burrow else liar).absolutePath, "app")
            pb.environment().apply {
                keys.removeIf { it.startsWith("BURROW_") }
                put("BURROW_STATE", state.absolutePath)
                put("BURROW_CONNECT_URL", url)
                put("BURROW_ADDR", "127.0.0.1:$lanPort")
                put("HOME", home.absolutePath)
                lie?.let { put("TEST_LIE", it) }
                put("PATH", "/nonexistent") // no system browser to open
            }
            proc = pb.redirectErrorStream(true).redirectOutput(nodeLog).start().also { procs += it }
            waitFor(name, nodeLog) { File(state, "app.json").exists() }
            val run = File(state, "app.json").readText()
            base = "http://" + Regex("\"addr\":\"([^\"]+)\"").find(run)!!.groupValues[1]
            http = browser()
            val secret = Regex("\"secret\":\"([^\"]+)\"").find(run)!!.groupValues[1]
            // the way a second start asks the running one for an address that opens it once
            waitFor(name, nodeLog) {
                runCatching {
                    val n = "interop-test-" + System.nanoTime()
                    val ask = Request.Builder().url("$base/ticket").header("X-Burrow-Nonce", n).header("X-Burrow-Proof", hmac(secret, "burrow app\u0000ticket\u0000$n")).post("{}".toRequestBody()).build()
                    val ticket = http.newCall(ask).execute().use { r -> r.body.string().also { check(r.code == 200) { "${r.code} $it" } } }
                    val u = Regex("\"url\":\"([^\"]+)\"").find(ticket)!!.groupValues[1].replace("\\u0026", "&")
                    http.newCall(Request.Builder().url(u).build()).execute().use { check(it.code == 303) { "open: ${it.code}" } }
                }.onFailure { problem = it }.isSuccess
            }
        }

        fun stop() {
            proc?.destroy()
            proc?.waitFor(10, TimeUnit.SECONDS)
        }

        /** Other devices are told this address from now on. */
        fun homeAt(url: String) {
            stop()
            java.sql.DriverManager.getConnection("jdbc:sqlite:" + File(state, "burrow.db").absolutePath).use { db ->
                db.createStatement().use { it.executeUpdate("INSERT OR REPLACE INTO settings(k,v) VALUES('lan_url','$url')") }
            }
            start()
        }

        /** Links made here from now on have this address, as if the server had a domain for them. */
        fun linksAt(url: String) = java.sql.DriverManager.getConnection("jdbc:sqlite:" + File(state, "burrow.db").absolutePath + "?busy_timeout=5000").use { db ->
            db.createStatement().use { it.executeUpdate("INSERT OR REPLACE INTO settings(k,v) VALUES('public_url','$url')") }
        }

        fun api(method: String, path: String, body: String? = null, want: Int = 200): String {
            val rb = body?.toRequestBody("application/json".toMediaType()) ?: if (method == "GET" || method == "DELETE") null else "".toRequestBody()
            return http.newCall(Request.Builder().url(base + path).header("X-Burrow", "1").method(method, rb).build()).execute().use {
                val t = it.body.string()
                check(it.code == want) { "$name: $method $path: ${it.code} $t" }
                t
            }
        }

        val stateJson: String get() = api("GET", "/api/app/state")
        val log: String get() = nodeLog.readText()

        fun signIn(email: String) {
            val u = Regex("\"url\":\"([^\"]+)\"").find(api("POST", "/api/app/signin"))!!.groupValues[1].replace("\\u0026", "&")
            get(this@ConnectWorld.signIn(u, email))
        }

        fun until(what: String, ok: (String) -> Boolean): String {
            waitFor("$name: $what", nodeLog) { ok(stateJson) }
            return stateJson
        }

        /** Signs in as the account's first device and shares its files folder's [folders]. */
        fun first(email: String, vararg folders: String) {
            signIn(email)
            until("ready") { "\"phase\":\"ready\"" in it && "\"online\":true" in it }
            folders.forEach(::share)
        }

        fun share(folder: String) {
            api("POST", "/api/app/folders", """{"path":"${File(files, folder).apply { mkdirs() }.absolutePath}"}""")
        }

        fun file(path: String, text: String) = File(files, path).apply { parentFile!!.mkdirs(); writeText(text) }

        fun invite(): String = Regex("\"code\":\"([^\"]+)\"").find(api("POST", "/api/app/invites", """{"hours":1}"""))!!.groupValues[1]

        fun joins(): List<String> = Regex("\"joins\":\\[(.*?)]").find(stateJson)?.groupValues?.get(1).orEmpty().let { j -> Regex("\"id\":\"([^\"]+)\"").findAll(j).map { it.groupValues[1] }.toList() }
    }

    companion object {
        private val repo = File(System.getProperty("burrow.repo") ?: "../..")

        private fun build(name: String, pkg: String, vararg flags: String): File {
            val out = File(repo, "android/build/$name")
            out.parentFile.mkdirs()
            val p = ProcessBuilder("go", "build", *flags, "-o", out.absolutePath, pkg).directory(repo).redirectErrorStream(true).start()
            val log = p.inputStream.bufferedReader().readText()
            check(p.waitFor() == 0) { "go build $pkg failed: $log" }
            return out
        }

        /** Built once per test run. */
        val connect: File by lazy { build("burrow-connect-test", "./cmd/burrow-connect") }
        val burrow: File by lazy { build("burrow-test-server", ".") }
        /** Burrow with two lines changed on the way into the compiler; see [ConnectWorld.hostile]. */
        private val liar: File by lazy {
            val tmp = Files.createTempDirectory("burrow-liar").toFile()
            fun patched(file: String, old: String, new: String): String {
                val src = File(repo, file).canonicalFile
                val text = src.readText()
                check(old in text) { "$file has changed: $old" }
                val out = File(tmp, file).apply { writeText(text.replace(old, new)) }
                return "\"${src.path}\":\"${out.path}\""
            }
            val overlay = File(tmp, "overlay.json")
            overlay.writeText("{\"Replace\":{" + listOf(
                patched("api.go", "	es := []Entry{e}\n", "	if e.Name == \"evil.txt\" {\n		e.Name = os.Getenv(\"TEST_LIE\")\n	}\n	es := []Entry{e}\n"),
                patched("writes.go", "	out := []syncEntry{}\n", "	out := []syncEntry{{Path: os.Getenv(\"TEST_LIE\"), Size: 23, Mtime: 1}}\n"),
            ).joinToString(",") + "}}")
            build("burrow-test-liar", ".", "-overlay", overlay.path)
        }
        val interop: File by lazy { build("burrow-interop-test", "./android/shared/src/jvmTest/interop") }

        private fun hmac(key: String, text: String): String = javax.crypto.Mac.getInstance("HmacSHA256").run {
            init(javax.crypto.spec.SecretKeySpec(key.toByteArray(), "HmacSHA256"))
            doFinal(text.toByteArray()).joinToString("") { "%02x".format(it) }
        }

        private val given = java.util.concurrent.ConcurrentHashMap.newKeySet<Int>()

        /** Never the same one twice: a port that was only looked at can come up again. */
        fun freePort() = generateSequence { ServerSocket(0).use { it.localPort } }.first { given.add(it) }

        fun browser(): OkHttpClient {
            val jar = mutableListOf<Cookie>()
            return OkHttpClient.Builder().proxy(java.net.Proxy.NO_PROXY).followRedirects(false).cookieJar(object : CookieJar {
                override fun saveFromResponse(url: HttpUrl, cookies: List<Cookie>) {
                    jar.removeAll { c -> cookies.any { it.name == c.name } }
                    jar += cookies
                }

                override fun loadForRequest(url: HttpUrl) = jar.toList()
            }).build()
        }

        private val plain = browser()

        /** Why the last try to connect didn't work, for the message when waiting runs out. */
        private var problem: Throwable? = null

        fun get(url: String): Pair<Int, String> = runCatching { plain.newCall(Request.Builder().url(url).build()).execute().use { it.code to it.body.string() } }.getOrDefault(0 to "")

        fun waitFor(what: String, log: File, ms: Long = 30_000, ok: () -> Boolean) {
            val end = System.currentTimeMillis() + ms
            while (!ok()) {
                check(System.currentTimeMillis() < end) { "still waiting for $what ($problem)\n" + log.takeIf { it.exists() }?.readLines()?.takeLast(20)?.joinToString("\n") }
                Thread.sleep(100)
            }
        }
    }
}
