package io.github.xattribution.burrow.ui.files

import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.clickable
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.Close
import androidx.compose.material.icons.outlined.Computer
import androidx.compose.material.icons.outlined.VerticalSplit
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.IconButtonDefaults
import androidx.compose.material3.LargeTopAppBar
import androidx.compose.material3.ListItem
import androidx.compose.material3.ListItemDefaults
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Scaffold
import androidx.compose.material3.Text
import androidx.compose.material3.TopAppBar
import androidx.compose.material3.TopAppBarDefaults
import androidx.compose.material3.pulltorefresh.PullToRefreshBox
import androidx.compose.runtime.Composable
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.input.nestedscroll.nestedScroll
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import io.github.xattribution.burrow.BuildConfig
import io.github.xattribution.burrow.data.Place
import io.github.xattribution.burrow.graph
import io.github.xattribution.burrow.ui.account.AddDeviceSheet
import io.github.xattribution.burrow.ui.account.deviceIcon
import io.github.xattribution.burrow.ui.account.deviceStatus
import io.github.xattribution.burrow.ui.common.EmptyState
import kotlinx.coroutines.launch

/** The account's devices as folders side by side, the way they look in the drive on a computer. */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun DevicesHome(places: List<Place>, compact: Boolean, split: Boolean?, onSplit: (() -> Unit)?, onClose: (() -> Unit)?, onAdd: () -> Unit, onPlace: (String) -> Unit) {
    val g = LocalContext.current.graph
    val scope = rememberCoroutineScope()
    val account by g.account.state.collectAsState()
    val devices = places.filterIsInstance<Place.Device>()
    var refreshing by remember { mutableStateOf(false) }
    var adding by remember { mutableStateOf(false) }
    val collapse = TopAppBarDefaults.exitUntilCollapsedScrollBehavior()
    val bg = MaterialTheme.colorScheme.background
    val colors = TopAppBarDefaults.topAppBarColors(containerColor = bg, scrolledContainerColor = bg)
    val title: @Composable () -> Unit = { PlaceSwitcher(places, Place.All.id, onPlace = onPlace, onAdd = onAdd) }
    val nav: @Composable () -> Unit = { if (onClose != null) IconButton(onClick = onClose) { Icon(Icons.Outlined.Close, "Close") } }
    val actions: @Composable androidx.compose.foundation.layout.RowScope.() -> Unit = {
        if (split != null && onSplit != null) IconButton(
            onClick = onSplit,
            colors = if (split) IconButtonDefaults.iconButtonColors(containerColor = MaterialTheme.colorScheme.primary, contentColor = MaterialTheme.colorScheme.onPrimary) else IconButtonDefaults.iconButtonColors(),
        ) { Icon(Icons.Outlined.VerticalSplit, if (split) "Close the second place" else "Show another place beside") }
    }
    Scaffold(
        modifier = if (compact) Modifier else Modifier.nestedScroll(collapse.nestedScrollConnection), containerColor = bg,
        topBar = {
            if (compact) TopAppBar(title = title, navigationIcon = nav, actions = actions, colors = colors)
            else LargeTopAppBar(title = title, navigationIcon = nav, actions = actions, colors = colors, scrollBehavior = collapse)
        },
    ) { pad ->
        Box(Modifier.padding(pad).fillMaxSize()) {
            if (devices.isEmpty()) EmptyState(
                Icons.Outlined.Computer, "No shared folders yet",
                "Install ${BuildConfig.APP_NAME} on a computer or NAS, sign in there and choose folders. They show up here.", action = "Add a device",
            ) { adding = true }
            else PullToRefreshBox(isRefreshing = refreshing, onRefresh = {
                refreshing = true
                scope.launch { try { runCatching { g.account.reload() } } finally { refreshing = false } }
            }, modifier = Modifier.fillMaxSize()) {
                LazyColumn(Modifier.fillMaxSize()) {
                    items(devices, key = { it.id }) { p ->
                        val d = p.device
                        ListItem(
                            modifier = Modifier.clickable { onPlace(p.id) }.padding(vertical = 4.dp),
                            colors = ListItemDefaults.colors(containerColor = Color.Transparent),
                            leadingContent = {
                                Box(Modifier.size(48.dp), contentAlignment = androidx.compose.ui.Alignment.Center) {
                                    Icon(deviceIcon(d.kind), null, Modifier.size(32.dp), tint = if (d.asleep) MaterialTheme.colorScheme.onSurfaceVariant else MaterialTheme.colorScheme.primary)
                                }
                            },
                            headlineContent = { Text(p.name, style = MaterialTheme.typography.titleMedium, maxLines = 1, overflow = TextOverflow.Ellipsis) },
                            supportingContent = { Text(deviceStatus(d), maxLines = 1, overflow = TextOverflow.Ellipsis) },
                            trailingContent = { Text(if (d.presence.folders == 1) "1 folder" else "${d.presence.folders} folders", style = MaterialTheme.typography.bodyMedium) },
                        )
                        if (p != devices.last()) HorizontalDivider(Modifier.padding(start = 88.dp, end = 16.dp), color = MaterialTheme.colorScheme.outlineVariant)
                    }
                }
            }
        }
    }
    if (adding) AddDeviceSheet(account.email) { adding = false }
}
