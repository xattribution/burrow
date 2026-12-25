package io.github.xattribution.burrow.ui

import androidx.compose.runtime.Composable
import io.github.xattribution.burrow.AppGraph
import io.github.xattribution.burrow.ui.theme.BurrowTheme

/** What the two editions do differently on screen; the other half is in src/netspline. */
@Composable
fun EditionTheme(content: @Composable () -> Unit) = BurrowTheme(content = content)

@Composable
fun EditionUi(link: String?, onLinkUsed: () -> Unit, ask: String?, onAsked: () -> Unit) = BurrowUi(pairLink = link, onLinkUsed = onLinkUsed)

fun editionStarted(g: AppGraph) {}
