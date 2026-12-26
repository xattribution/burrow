package io.github.xattribution.burrow.ui

import androidx.compose.foundation.layout.padding
import androidx.compose.material3.Button
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.unit.dp
import io.github.xattribution.burrow.AppGraph
import io.github.xattribution.burrow.ui.common.BurrowFolderPicker
import io.github.xattribution.burrow.ui.theme.BurrowTheme

/** What the two editions do differently on screen; the other half is in src/netspline. */
@Composable
fun EditionTheme(content: @Composable () -> Unit) = BurrowTheme(content = content)

/** Where a file is shown that is only on this phone still, as a message says it. */
const val KEPT_IN = "Settings"

@Composable
fun EditionUi(link: String?, onLinkUsed: () -> Unit, ask: String?, onAsked: () -> Unit) = BurrowUi(pairLink = link, onLinkUsed = onLinkUsed)

/** A button of the share popup; [main]: the one it is for. */
@Composable
fun EditionButton(text: String, icon: ImageVector?, modifier: Modifier = Modifier, main: Boolean = false, onClick: () -> Unit) {
    val inside = @Composable {
        if (icon != null) Icon(icon, null)
        Text(text, if (icon != null) Modifier.padding(start = 8.dp) else Modifier)
    }
    if (main) Button(onClick, modifier) { inside() } else OutlinedButton(onClick, modifier) { inside() }
}

@Composable
fun editionIcon() = MaterialTheme.colorScheme.primary

@Composable
fun EditionFolderPicker(title: String, action: String, onCancel: () -> Unit, onPick: (place: String, dir: String) -> Unit) =
    BurrowFolderPicker(title = title, needWrite = true, confirm = action, onCancel = onCancel, onPick = onPick)

fun editionStarted(g: AppGraph) {}

/** The paired server: its place among the others, and what sentences call it. */
const val HOME_NAME = "Burrow"
const val SERVER = "Burrow"
