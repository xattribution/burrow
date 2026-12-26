package io.github.xattribution.burrow.ui.net

import android.Manifest
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.net.Uri
import android.os.Build
import android.provider.Settings
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.safeDrawingPadding
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.remember
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.unit.dp
import io.github.xattribution.burrow.graph
import io.github.xattribution.burrow.ui.files.rememberPhoneAccessRequest

/** What the app asks the phone for: once, right after signing in, and later only when something needs it. */
object Allow {
    /** Photos with where they were taken, and videos. */
    val photos: List<String> = (if (Build.VERSION.SDK_INT >= 33) listOf(Manifest.permission.READ_MEDIA_IMAGES, Manifest.permission.READ_MEDIA_VIDEO) else listOf(Manifest.permission.READ_EXTERNAL_STORAGE)) + Manifest.permission.ACCESS_MEDIA_LOCATION

    /** All of them, not a selection. */
    fun seesPhotos(ctx: Context) = photos.filter { it != Manifest.permission.ACCESS_MEDIA_LOCATION }.all { has(ctx, it) }
    fun notifies(ctx: Context) = Build.VERSION.SDK_INT < 33 || has(ctx, Manifest.permission.POST_NOTIFICATIONS)
    private fun has(ctx: Context, p: String) = ctx.checkSelfPermission(p) == PackageManager.PERMISSION_GRANTED

    private fun prefs(ctx: Context) = ctx.getSharedPreferences("allow", Context.MODE_PRIVATE)
    fun due(ctx: Context) = !prefs(ctx).getBoolean("asked", false) && !(seesPhotos(ctx) && notifies(ctx) && ctx.graph.phoneAccess())
    fun asked(ctx: Context) = prefs(ctx).edit().putBoolean("asked", true).apply()

    /** The app's own page in Android's settings: once someone said no twice, Android doesn't ask for it any more. */
    fun settings(ctx: Context) { runCatching { ctx.startActivity(Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS, Uri.parse("package:${ctx.packageName}"))) } }
}

/**
 * One tap, and Android asks: in its own windows for photos and notifications, on its own page
 * for all files, which it has no window for.
 */
@Composable
fun AllowStep(onDone: () -> Unit) {
    val ctx = LocalContext.current
    val g = ctx.graph
    val photos = remember { !Allow.seesPhotos(ctx) }
    val files = remember { !g.phoneAccess() }
    val notes = remember { !Allow.notifies(ctx) }
    fun done() { Allow.asked(ctx); if (g.phoneAccess()) g.places.refreshVolumes(); onDone() }
    val all = rememberPhoneAccessRequest { done() }
    val some = rememberLauncherForActivityResult(ActivityResultContracts.RequestMultiplePermissions()) { if (g.phoneAccess()) done() else all() }
    Box(Modifier.fillMaxSize().background(look.surface).safeDrawingPadding(), contentAlignment = Alignment.TopCenter) {
        Column(Modifier.widthIn(max = 448.dp).fillMaxSize().padding(horizontal = 24.dp).padding(top = 40.dp, bottom = 20.dp)) {
            Column(Modifier.weight(1f).verticalScroll(rememberScrollState())) {
                Text("Allow access on this phone", Modifier.padding(bottom = 20.dp).semantics { heading() }, style = Type.xxl)
                Column(Modifier.fillMaxWidth().outsetLines()) {
                    Lines(listOfNotNull(
                        if (photos) Triple("Photos and videos", Ic.image, null) else null, if (notes) Triple("Notifications", Ic.bell, null) else null,
                        if (files) Triple("All files", Ic.files, if (Build.VERSION.SDK_INT >= 30) "A switch on the page Android opens last" else null) else null,
                    ), 38.dp) { (label, icon, note) -> Line(label, note = note, lead = { LeadIcon(icon) }) }
                }
            }
            Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
                Button("Continue", { some.launch(((if (photos) Allow.photos else emptyList()) + (if (notes) listOf(Manifest.permission.POST_NOTIFICATIONS) else emptyList())).toTypedArray()) }, kind = Btn.PRIMARY, big = true)
                Button("Not now", ::done, kind = Btn.QUIET, big = true)
            }
        }
    }
}
