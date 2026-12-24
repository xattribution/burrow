package io.github.xattribution.burrow.ui.settings

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.ListItem
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import io.github.xattribution.burrow.BuildConfig
import io.github.xattribution.burrow.core.db.Transfer
import io.github.xattribution.burrow.graph
import io.github.xattribution.burrow.ui.common.formatSize
import io.github.xattribution.burrow.ui.common.friendly
import io.github.xattribution.burrow.work.SAVED_IN
import io.github.xattribution.burrow.work.at
import io.github.xattribution.burrow.work.saveToPhone
import io.github.xattribution.burrow.work.shownDir
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

/**
 * A file another device doesn't have yet, and what can be done about it, as on the
 * computer drive: try again, keep it on the phone instead, or throw it away.
 */
@Composable
internal fun WaitingRow(t: Transfer, say: (String) -> Unit) {
    val g = LocalContext.current.graph
    val scope = rememberCoroutineScope()
    var discarding by remember { mutableStateOf(false) }
    val place = g.places.get(t.at.place)?.name ?: "the other device"
    val failed = t.state == "failed"
    ListItem(
        headlineContent = { Text(t.name, maxLines = 1, overflow = TextOverflow.Ellipsis) },
        supportingContent = {
            Column {
                Text("$place${t.at.dir.let { if (it.isEmpty()) "" else "/${shownDir(it)}" }}, ${formatSize(t.size)}", maxLines = 2, overflow = TextOverflow.Ellipsis)
                when {
                    failed -> Text("Couldn't be saved there: ${t.result.trimEnd('.')}.", color = MaterialTheme.colorScheme.error)
                    t.state == "running" -> {
                        Text("Sending, ${formatSize(t.done_bytes)} of ${formatSize(t.size)}")
                        LinearProgressIndicator(progress = { if (t.size > 0) t.done_bytes.toFloat() / t.size else 0f }, modifier = Modifier.fillMaxWidth().padding(top = 4.dp))
                    }
                    else -> Text(if (t.result.isEmpty()) "Waiting for $place" else "Waiting. ${t.result.trimEnd('.')}.")
                }
                FlowRow(horizontalArrangement = Arrangement.spacedBy(4.dp)) {
                    if (t.state != "running" && g.outbox.meantForHere(t)) TextButton(onClick = { g.outbox.retry(t.id) }) { Text(if (t.incomplete != 0L) "Send as a copy" else "Try again") }
                    TextButton(onClick = {
                        scope.launch {
                            say(try {
                                withContext(Dispatchers.IO) { g.saveToPhone(t) }
                                "${t.name} is in $SAVED_IN"
                            } catch (e: Exception) {
                                if (e is CancellationException) throw e
                                friendly(e)
                            })
                        }
                    }) { Text("Save to phone") }
                    TextButton(onClick = { discarding = true }) { Text("Discard", color = MaterialTheme.colorScheme.error) }
                }
            }
        },
    )
    if (discarding) AlertDialog(
        onDismissRequest = { discarding = false },
        title = { Text("Discard ${t.name}?") },
        text = { Text(if (t.direction == "put") "The change you made to it is lost for good. What $place has stays as it is." else "It isn't sent, and the copy ${BuildConfig.APP_NAME} kept for sending is deleted.") },
        confirmButton = { TextButton(onClick = { discarding = false; g.outbox.discard(t.id) }) { Text(if (t.direction == "put") "Discard change" else "Discard file", color = MaterialTheme.colorScheme.error) } },
        dismissButton = { TextButton(onClick = { discarding = false }) { Text("Cancel") } },
    )
}
