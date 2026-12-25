package io.github.xattribution.burrow.ui.common

import android.content.ActivityNotFoundException
import android.content.Context
import android.content.Intent
import android.net.Uri
import androidx.browser.customtabs.CustomTabsIntent
import io.github.xattribution.burrow.data.Link
import io.github.xattribution.burrow.data.Paired

/** Opens a web page in a tab over the app, which leaves passwords and passkeys to the browser; any browser will do. */
fun openPage(ctx: Context, url: String) {
    val uri = Uri.parse(url)
    try {
        CustomTabsIntent.Builder().setShareState(CustomTabsIntent.SHARE_STATE_OFF).setShowTitle(true).build().launchUrl(ctx, uri)
    } catch (e: ActivityNotFoundException) {
        try {
            ctx.startActivity(Intent(Intent.ACTION_VIEW, uri).addCategory(Intent.CATEGORY_BROWSABLE))
        } catch (e: ActivityNotFoundException) {
            throw IllegalStateException("This phone has no browser to sign in with.")
        }
    }
}

/** The wiki is on the server this phone uses, never in the app: the account's, else the Burrow it is paired with. */
internal fun helpAddress(server: String, paired: Paired?, status: Link): String? {
    val at = server.ifEmpty { if ((status as? Link.Online)?.atHome == true) paired?.home ?: paired?.away else paired?.away ?: paired?.home }
    return at?.takeIf { it.isNotEmpty() }?.let { it.trimEnd('/') + "/help" }
}
