package io.github.xattribution.burrow

import android.content.Intent
import android.net.Uri
import android.os.Bundle
import io.github.xattribution.burrow.ui.MainActivity
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Robolectric
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment

/** On a slow start Android can make the window anew before anything was drawn. What it was opened with goes along. */
@RunWith(RobolectricTestRunner::class)
class OpenedWithLinkTest {
    private fun again(i: Intent): Bundle {
        val first = Bundle()
        Robolectric.buildActivity(MainActivity::class.java, i).create().saveInstanceState(first).destroy()
        val second = Bundle()
        Robolectric.buildActivity(MainActivity::class.java, i).create(first).saveInstanceState(second).destroy()
        return second
    }

    @Test
    fun aLinkIsntLostWhenTheWindowIsMadeAnew() {
        val open = Intent(RuntimeEnvironment.getApplication(), MainActivity::class.java)
        assertEquals("burrow://pair/x", again(Intent(open).setData(Uri.parse("burrow://pair/x"))).getString("link"))
        assertEquals("d-7", again(Intent(open).putExtra("ask", "d-7")).getString("ask"))
        assertNull(again(open).getString("link"))
    }
}
