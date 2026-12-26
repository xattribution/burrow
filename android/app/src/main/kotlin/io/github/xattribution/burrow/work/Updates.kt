package io.github.xattribution.burrow.work

import android.content.Context
import android.content.Intent
import androidx.core.content.FileProvider
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import org.json.JSONObject
import java.io.File
import java.io.IOException
import java.net.HttpURLConnection
import java.net.URL
import java.security.MessageDigest

/** A newer phone app published on GitHub: its version, its APK and the APK's SHA-256. */
data class AppRelease(val version: String, val apkUrl: String, val apkName: String, val sumsUrl: String)

/**
 * Finds new versions of the phone app on the project's GitHub releases and installs
 * them. The APK is checked against the release's SHA256SUMS before Android sees it,
 * and Android only installs it over this app when it is signed with the same key.
 * Only for the edition those releases are of (BuildConfig.SELF_UPDATE).
 */
object AppUpdates {
    private const val LATEST = "https://api.github.com/repos/xattribution/netspline/releases/latest"
    private const val PREFS = "updates"

    /** True when [candidate] ("v1.3.0") is a later release than [current] ("1.2.0"). */
    fun isNewer(current: String, candidate: String): Boolean {
        fun parts(v: String) = Regex("""^v?(\d+)\.(\d+)\.(\d+)""").find(v.trim())?.destructured?.toList()?.map { it.toInt() }
        val c = parts(current) ?: return false
        val n = parts(candidate) ?: return false
        for (i in 0..2) if (n[i] != c[i]) return n[i] > c[i]
        return false
    }

    /** The checksum listed for [name] in a SHA256SUMS file, or null. */
    fun sumFor(sums: String, name: String): String? = sums.lineSequence()
        .map { it.trim().split(Regex("""\s+\*?"""), limit = 2) }
        .firstOrNull { it.size == 2 && it[1].trim() == name }?.get(0)?.lowercase()

    /** Builds with no release version (local and CI test builds) never update themselves. */
    fun updatable(current: String) = Regex("""^\d+\.\d+\.\d+$""").matches(current)

    suspend fun latest(): AppRelease? = withContext(Dispatchers.IO) {
        val j = JSONObject(get(LATEST).decodeToString())
        if (j.optBoolean("draft") || j.optBoolean("prerelease")) return@withContext null
        val assets = j.getJSONArray("assets")
        var apk: Pair<String, String>? = null
        var sums: String? = null
        for (i in 0 until assets.length()) {
            val a = assets.getJSONObject(i)
            val name = a.getString("name")
            val url = a.getString("browser_download_url")
            when {
                name.endsWith(".apk") -> apk = name to url
                name == "SHA256SUMS" -> sums = url
            }
        }
        val (apkName, apkUrl) = apk ?: return@withContext null
        AppRelease(j.getString("tag_name").removePrefix("v"), apkUrl, apkName, sums ?: return@withContext null)
    }

    /** Looks no more than every few hours, unless [force]. */
    fun due(ctx: Context, force: Boolean): Boolean {
        if (force) return true
        val p = ctx.getSharedPreferences(PREFS, Context.MODE_PRIVATE)
        return System.currentTimeMillis() - p.getLong("checked", 0) > 4 * 3600_000L
    }

    fun checked(ctx: Context) = ctx.getSharedPreferences(PREFS, Context.MODE_PRIVATE).edit().putLong("checked", System.currentTimeMillis()).apply()

    fun later(ctx: Context, version: String) = ctx.getSharedPreferences(PREFS, Context.MODE_PRIVATE).edit()
        .putString("later", version).putLong("laterAt", System.currentTimeMillis()).apply()

    fun putOff(ctx: Context, version: String): Boolean {
        val p = ctx.getSharedPreferences(PREFS, Context.MODE_PRIVATE)
        return p.getString("later", null) == version && System.currentTimeMillis() - p.getLong("laterAt", 0) < 24 * 3600_000L
    }

    /** Downloads the APK into the cache and checks it; throws if it doesn't match. */
    suspend fun download(ctx: Context, r: AppRelease, progress: (Float) -> Unit): File = withContext(Dispatchers.IO) {
        val want = sumFor(get(r.sumsUrl).decodeToString(), r.apkName) ?: throw IOException("The release has no checksum for the app.")
        val dir = File(ctx.cacheDir, "updates").apply { deleteRecursively(); mkdirs() }
        val out = File(dir, "burrow.apk")
        val md = MessageDigest.getInstance("SHA-256")
        open(r.apkUrl).let { c ->
            val total = c.contentLengthLong
            c.inputStream.use { input ->
                out.outputStream().use { o ->
                    val buf = ByteArray(256 * 1024)
                    var got = 0L
                    while (true) {
                        val n = input.read(buf)
                        if (n < 0) break
                        o.write(buf, 0, n)
                        md.update(buf, 0, n)
                        got += n
                        if (total > 0) progress(got.toFloat() / total)
                    }
                }
            }
        }
        val sum = md.digest().joinToString("") { "%02x".format(it) }
        if (sum != want) {
            out.delete()
            throw IOException("The download didn't match the release's checksum.")
        }
        out
    }

    /** Hands the APK to Android's installer, which asks the person to confirm. */
    fun install(ctx: Context, apk: File) {
        val uri = FileProvider.getUriForFile(ctx, ctx.packageName + ".files", apk)
        ctx.startActivity(
            Intent(Intent.ACTION_VIEW).setDataAndType(uri, "application/vnd.android.package-archive")
                .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION or Intent.FLAG_ACTIVITY_NEW_TASK),
        )
    }

    private fun open(url: String): HttpURLConnection {
        val c = URL(url).openConnection() as HttpURLConnection
        c.connectTimeout = 15_000
        c.readTimeout = 30_000
        c.setRequestProperty("Accept", "application/vnd.github+json")
        c.setRequestProperty("User-Agent", "Burrow-Android")
        if (c.responseCode !in 200..299) throw IOException("GitHub answered ${c.responseCode}")
        return c
    }

    private fun get(url: String): ByteArray = open(url).inputStream.use { it.readBytes() }
}
