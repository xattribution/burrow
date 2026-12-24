package io.github.xattribution.burrow

import android.Manifest
import android.content.Intent
import android.content.pm.PackageManager
import android.net.Uri
import androidx.test.core.app.ApplicationProvider
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner

/** The consumer edition: accounts, its own links, and no updates from Burrow's releases. */
@RunWith(RobolectricTestRunner::class)
class EditionTest {
    private val app = ApplicationProvider.getApplicationContext<BurrowApp>()

    private fun opens(link: String) =
        app.packageManager.queryIntentActivities(Intent(Intent.ACTION_VIEW, Uri.parse(link)).addCategory(Intent.CATEGORY_BROWSABLE), PackageManager.MATCH_DEFAULT_ONLY).isNotEmpty()

    @Test
    fun whatItIs() {
        assertEquals("com.netspline.app", app.packageName)
        assertEquals("Netspline", app.applicationInfo.loadLabel(app.packageManager).toString())
        assertTrue(BuildConfig.CONNECT_URL.isNotEmpty())
        assertFalse(BuildConfig.SELF_UPDATE)
        for (l in listOf("netspline://join?code=x", "netspline://signin?code=x", "burrow://pair?v=1")) assertTrue(l, opens(l))
        for (l in listOf("burrow://join?code=x", "burrow://signin?code=x")) assertFalse(l, opens(l))
    }

    /** Two apps on one phone can't share a provider's address or a permission of their own. */
    @Test
    fun sharesNothingWithTheOtherEdition() {
        val p = app.packageManager.getPackageInfo(app.packageName, PackageManager.GET_PROVIDERS or PackageManager.GET_PERMISSIONS)
        val own = p.providers!!.flatMap { it.authority.split(';') } + p.permissions.orEmpty().map { it.name }
        assertEquals(emptyList<String>(), own.filter { !it.startsWith(app.packageName + ".") })
        assertEquals(false, Manifest.permission.REQUEST_INSTALL_PACKAGES in p.requestedPermissions!!)
    }
}
