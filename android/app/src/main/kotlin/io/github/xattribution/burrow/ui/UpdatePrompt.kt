package io.github.xattribution.burrow.ui

import android.widget.Toast
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.unit.dp
import io.github.xattribution.burrow.BuildConfig
import io.github.xattribution.burrow.work.AppRelease
import io.github.xattribution.burrow.work.AppUpdates
import kotlinx.coroutines.launch

/**
 * Only in the edition that updates itself from Burrow's GitHub releases
 * (BuildConfig.SELF_UPDATE). Looks for a newer phone app when it opens (every few hours at most) and offers
 * to install it. With [force] it checks now and says so when there is nothing new.
 */
@Composable
fun UpdatePrompt(force: Boolean = false, onDone: () -> Unit = {}) {
    val ctx = LocalContext.current
    val scope = rememberCoroutineScope()
    var release by remember { mutableStateOf<AppRelease?>(null) }
    var progress by remember { mutableStateOf<Float?>(null) }
    var err by remember { mutableStateOf<String?>(null) }
    val current = BuildConfig.VERSION_NAME
    LaunchedEffect(force) {
        if (!force && (!AppUpdates.updatable(current) || !AppUpdates.due(ctx, false))) return@LaunchedEffect onDone()
        val r = runCatching { AppUpdates.latest() }.getOrNull()
        AppUpdates.checked(ctx)
        when {
            r != null && AppUpdates.isNewer(current, r.version) && (force || !AppUpdates.putOff(ctx, r.version)) -> release = r
            force -> {
                Toast.makeText(ctx, if (r == null) "Couldn't reach GitHub to check" else "Burrow $current is the newest", Toast.LENGTH_SHORT).show()
                onDone()
            }
            else -> onDone()
        }
    }
    val r = release ?: return
    val close = { release = null; onDone() }
    AlertDialog(
        onDismissRequest = { if (progress == null) { AppUpdates.later(ctx, r.version); close() } },
        title = { Text("Update Burrow") },
        text = {
            Column(verticalArrangement = Arrangement.spacedBy(12.dp)) {
                Text("Version ${r.version} is ready. This phone has $current.")
                progress?.let { LinearProgressIndicator(progress = { it }, modifier = Modifier.fillMaxWidth()) }
                err?.let { Text(it, color = MaterialTheme.colorScheme.error) }
            }
        },
        confirmButton = {
            TextButton(enabled = progress == null, onClick = {
                progress = 0f
                err = null
                scope.launch {
                    try {
                        val apk = AppUpdates.download(ctx, r) { progress = it }
                        AppUpdates.install(ctx, apk)
                        close()
                    } catch (e: Exception) {
                        if (e is kotlinx.coroutines.CancellationException) throw e
                        err = e.message ?: "The download failed."
                    } finally {
                        progress = null
                    }
                }
            }) { Text(if (err == null) "Update" else "Try again") }
        },
        dismissButton = {
            TextButton(enabled = progress == null, onClick = { AppUpdates.later(ctx, r.version); close() }) { Text("Later") }
        },
    )
}
