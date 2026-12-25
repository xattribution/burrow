package io.github.xattribution.burrow.ui.common

import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.Computer
import androidx.compose.material.icons.outlined.Dns
import androidx.compose.material.icons.outlined.LaptopMac
import androidx.compose.material.icons.outlined.PhoneAndroid
import androidx.compose.material.icons.outlined.PhoneIphone
import androidx.compose.ui.graphics.vector.ImageVector

fun deviceIcon(kind: String): ImageVector = when (kind) {
    "mac" -> Icons.Outlined.LaptopMac
    "nas" -> Icons.Outlined.Dns
    "android" -> Icons.Outlined.PhoneAndroid
    "ios" -> Icons.Outlined.PhoneIphone
    else -> Icons.Outlined.Computer
}
