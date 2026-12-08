package io.github.xattribution.burrow

import android.content.Intent
import android.net.Uri
import io.github.xattribution.burrow.ui.Shared
import io.github.xattribution.burrow.ui.sharedOf
import org.junit.Assert.assertEquals
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner

/** What the share menu hands Burrow: files, a page's link, or text. */
@RunWith(RobolectricTestRunner::class)
class ShareIntentTest {
    private fun send(text: String? = null, subject: String? = null, stream: Uri? = null) = Intent(Intent.ACTION_SEND).apply {
        text?.let { putExtra(Intent.EXTRA_TEXT, it) }
        subject?.let { putExtra(Intent.EXTRA_SUBJECT, it) }
        stream?.let { putExtra(Intent.EXTRA_STREAM, it) }
    }

    @Test
    fun readsWhatWasShared() {
        val shot = Uri.parse("content://media/external/images/1")
        assertEquals(Shared.Files(listOf(shot)), sharedOf(send(stream = shot)))
        val many = Intent(Intent.ACTION_SEND_MULTIPLE).putParcelableArrayListExtra(Intent.EXTRA_STREAM, arrayListOf(shot, Uri.parse("content://x/2")))
        assertEquals(2, (sharedOf(many) as Shared.Files).uris.size)

        // a browser: the address, titled by the subject
        assertEquals(Shared.Link("https://example.com/a?b=1", "Example page"), sharedOf(send("https://example.com/a?b=1", "Example page")))
        // an app that writes a sentence around the address
        assertEquals(Shared.Link("https://x.com/p/1", "Look at this"), sharedOf(send("Look at this https://x.com/p/1")))
        // anything else is text
        assertEquals(Shared.Note("two\nhttps://a.com https://b.com", ""), sharedOf(send("two\nhttps://a.com https://b.com")))
        assertEquals(Shared.Note("buy milk", ""), sharedOf(send("buy milk")))
        assertEquals(Shared.Nothing, sharedOf(send()))
    }
}
