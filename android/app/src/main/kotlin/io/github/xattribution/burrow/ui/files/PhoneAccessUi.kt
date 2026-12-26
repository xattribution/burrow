package io.github.xattribution.burrow.ui.files

import android.app.Activity
import android.app.AppOpsManager
import android.content.ActivityNotFoundException
import android.content.Intent
import android.os.Build
import android.provider.Settings
import androidx.activity.compose.LocalActivity
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.remember
import androidx.compose.ui.platform.LocalContext
import io.github.xattribution.burrow.data.PhoneAccess
import io.github.xattribution.burrow.graph

/**
 * Asks for access to the phone's files: the "All files access" switch in the
 * system settings on Android 11 and later, the storage permission on Android 10.
 * [onResult] runs when the person comes back, with whether it is on now.
 */
@Composable
fun rememberPhoneAccessRequest(onResult: (Boolean) -> Unit): () -> Unit {
    val ctx = LocalContext.current
    val activity = LocalActivity.current
    val watch = remember(activity) { activity?.let { SwitchWatch(it) } }
    DisposableEffect(watch) { onDispose { watch?.stop() } }
    val settings = rememberLauncherForActivityResult(ActivityResultContracts.StartActivityForResult()) { watch?.stop(); onResult(ctx.graph.phoneAccess()) }
    val legacy = rememberLauncherForActivityResult(ActivityResultContracts.RequestMultiplePermissions()) { onResult(ctx.graph.phoneAccess()) }
    return {
        if (Build.VERSION.SDK_INT >= 30) {
            watch?.start()
            try {
                settings.launch(PhoneAccess.settingsIntent(ctx))
            } catch (e: ActivityNotFoundException) {
                // some phones only have the list of all apps
                settings.launch(Intent(Settings.ACTION_MANAGE_ALL_FILES_ACCESS_PERMISSION))
            }
        } else {
            legacy.launch(PhoneAccess.legacyPermissions)
        }
    }
}

/**
 * The switch is on a page of Android's settings, which stays open once it is on. This comes
 * back to the app then, so nobody has to find the way. Where Android doesn't tell, Back does.
 */
private class SwitchWatch(private val activity: Activity) {
    private val ops = activity.getSystemService(AppOpsManager::class.java)
    private var on: AppOpsManager.OnOpChangedListener? = null

    fun start() {
        stop()
        val l = AppOpsManager.OnOpChangedListener { _, pkg ->
            if (pkg == null || pkg == activity.packageName) activity.runOnUiThread {
                if (on != null && activity.graph.phoneAccess()) {
                    stop()
                    // opening it again closes what it has opened on top of itself
                    runCatching { activity.startActivity(Intent(activity, activity.javaClass).addFlags(Intent.FLAG_ACTIVITY_CLEAR_TOP or Intent.FLAG_ACTIVITY_SINGLE_TOP)) }
                }
            }
        }
        on = l
        runCatching { ops.startWatchingMode("android:manage_external_storage", activity.packageName, l) }
    }

    fun stop() {
        on?.let { l -> runCatching { ops.stopWatchingMode(l) } }
        on = null
    }
}
