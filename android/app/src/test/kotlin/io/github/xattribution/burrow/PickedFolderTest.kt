package io.github.xattribution.burrow

import android.content.ContentProvider
import android.content.ContentValues
import android.content.pm.ProviderInfo
import android.database.Cursor
import android.database.MatrixCursor
import android.net.Uri
import android.os.Bundle
import android.os.CancellationSignal
import android.os.ParcelFileDescriptor
import android.provider.DocumentsContract
import android.provider.DocumentsContract.Document
import android.provider.DocumentsProvider
import androidx.test.core.app.ApplicationProvider
import io.github.xattribution.burrow.core.LocalTree
import io.github.xattribution.burrow.data.SafTree
import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Robolectric
import org.robolectric.RobolectricTestRunner
import org.robolectric.shadows.ShadowContentResolver
import java.io.File
import java.nio.file.Files

/** A folder of another app, picked with Android's folder picker, as the phone's side of a sync. */
@RunWith(RobolectricTestRunner::class)
class PickedFolderTest {
    /** An app with folders. Ids are paths; what it can't do is up to the test. */
    class Folders : DocumentsProvider() {
        val root: File = Files.createTempDirectory("picked").toFile()
        var renames = true
        var loading: String? = null
        var broken: String? = null
        var cleans: (String) -> String = { it }

        private fun f(id: String) = if (id == "/") root else File(root, id)
        private fun id(f: File) = f.relativeTo(root).invariantSeparatorsPath.ifEmpty { "/" }
        private fun MatrixCursor.add(f: File) {
            val r = newRow()
            for (c in columnNames) r.add(c, when (c) {
                Document.COLUMN_DOCUMENT_ID -> id(f)
                Document.COLUMN_DISPLAY_NAME -> f.name
                Document.COLUMN_MIME_TYPE -> if (f.isDirectory) Document.MIME_TYPE_DIR else "application/octet-stream"
                Document.COLUMN_SIZE -> f.length()
                Document.COLUMN_LAST_MODIFIED -> f.lastModified()
                else -> null
            })
        }

        override fun onCreate() = true
        override fun queryRoots(projection: Array<String>?): Cursor = MatrixCursor(arrayOf())
        override fun queryDocument(documentId: String, projection: Array<String>?): Cursor {
            if (!f(documentId).exists()) throw java.io.FileNotFoundException(documentId)
            return MatrixCursor(projection!!).apply { add(f(documentId)) }
        }
        override fun queryChildDocuments(parentDocumentId: String, projection: Array<String>?, sortOrder: String?): Cursor? {
            if (parentDocumentId == broken) return null
            return MatrixCursor(projection!!).apply {
                if (parentDocumentId == loading) extras = Bundle().apply { putBoolean(DocumentsContract.EXTRA_LOADING, true) }
                else f(parentDocumentId).listFiles()!!.forEach { add(it) }
            }
        }
        override fun isChildDocument(parentDocumentId: String, documentId: String) = true
        override fun openDocument(documentId: String, mode: String, signal: CancellationSignal?): ParcelFileDescriptor =
            ParcelFileDescriptor.open(f(documentId), ParcelFileDescriptor.parseMode(mode))
        override fun createDocument(parentDocumentId: String, mimeType: String, displayName: String): String {
            val f = File(f(parentDocumentId), cleans(displayName))
            check(if (mimeType == Document.MIME_TYPE_DIR) f.mkdir() else f.createNewFile())
            return id(f)
        }
        override fun renameDocument(documentId: String, displayName: String): String {
            if (!renames) throw UnsupportedOperationException("Rename not supported")
            val to = File(f(documentId).parentFile, cleans(displayName))
            check(!to.exists() && f(documentId).renameTo(to))
            return id(to)
        }
        override fun deleteDocument(documentId: String) = check(f(documentId).delete())
    }

    /** Robolectric asks the way Android did before version 8, which a DocumentsProvider refuses. */
    private class Front(val to: DocumentsProvider) : ContentProvider() {
        override fun onCreate() = true
        override fun query(uri: Uri, projection: Array<String>?, selection: String?, args: Array<String>?, sort: String?): Cursor? = to.query(uri, projection, null as Bundle?, null)
        override fun call(method: String, arg: String?, extras: Bundle?) = to.call(method, arg, extras)
        override fun call(authority: String, method: String, arg: String?, extras: Bundle?) = to.call(method, arg, extras)
        override fun openFile(uri: Uri, mode: String) = to.openFile(uri, mode)
        override fun getType(uri: Uri) = to.getType(uri)
        override fun insert(uri: Uri, values: ContentValues?): Uri? = null
        override fun delete(uri: Uri, selection: String?, args: Array<String>?) = 0
        override fun update(uri: Uri, values: ContentValues?, selection: String?, args: Array<String>?) = 0
    }

    private val app = ApplicationProvider.getApplicationContext<TestApp>()
    private val there: Folders = Robolectric.buildContentProvider(Folders::class.java).create(ProviderInfo().apply {
        authority = "test.folders"
        exported = true
        grantUriPermissions = true
        readPermission = android.Manifest.permission.MANAGE_DOCUMENTS
        writePermission = android.Manifest.permission.MANAGE_DOCUMENTS
    }).get().also { ShadowContentResolver.registerProviderInternal("test.folders", Front(it).apply { attachInfo(app, ProviderInfo().apply { authority = "test.folders" }) }) }

    private fun tree(): LocalTree = SafTree(app.contentResolver, DocumentsContract.buildTreeDocumentUri("test.folders", "/"))
    private fun names() = there.root.walkTopDown().filter { it != there.root }.map { it.relativeTo(there.root).invariantSeparatorsPath }.toSet()

    @Test
    fun aFileIsWrittenAndReplaced() = runBlocking {
        val t = tree()
        assertEquals(3, t.write("sub/a.txt", 0) { it.writeUtf8("one") }.size)
        assertEquals(5, t.write("sub/a.txt", 0) { it.writeUtf8("two!!") }.size)
        assertEquals("two!!", File(there.root, "sub/a.txt").readText())
        assertEquals(setOf("sub", "sub/a.txt"), names())
        assertEquals(listOf("sub", "sub/a.txt"), tree().list().map { it.path })
    }

    @Test
    fun aFileThatDoesntGetItsNameIsAnErrorAndTheOldOneStays() = runBlocking {
        File(there.root, "a.txt").writeText("old")
        there.renames = false
        assertTrue(runCatching { tree().write("a.txt", 0) { it.writeUtf8("new") } }.isFailure)
        assertTrue(runCatching { tree().write("b.txt", 0) { it.writeUtf8("new") } }.isFailure)
        assertEquals("old", File(there.root, "a.txt").readText())
        assertEquals(setOf("a.txt"), names())

        // the old one could be put aside, but the new one couldn't take its place
        there.renames = true
        there.cleans = { if (it == "a.txt" && File(there.root, ".burrow-dl-a.txt").exists()) error("no") else it }
        assertTrue(runCatching { tree().write("a.txt", 0) { it.writeUtf8("new") } }.isFailure)
        assertEquals("old", File(there.root, "a.txt").readText())
        assertEquals(setOf("a.txt"), names())
    }

    /** Taken for done, it would be a new file on the phone the next time, and the one on Burrow would go. */
    @Test
    fun aNameTheFolderChangesIsAnError() = runBlocking {
        there.cleans = { it.replace(':', '_') }
        assertTrue(runCatching { tree().write("at 10:30.txt", 0) { it.writeUtf8("x") } }.isFailure)
        assertTrue(runCatching { tree().mkdirs("10:30") }.isFailure)
        assertEquals(emptySet<String>(), names())
    }

    @Test
    fun aFolderThatIsntListedYetIsntEmpty() = runBlocking {
        File(there.root, "cloud").mkdirs()
        File(there.root, "cloud/a.txt").writeText("a")
        File(there.root, "b.txt").writeText("b")
        there.loading = "cloud"
        val t = tree()
        assertEquals(listOf("b.txt", "cloud"), t.list().map { it.path })
        assertEquals(setOf("cloud"), t.unread)
        there.loading = null
        there.broken = "cloud"
        t.list()
        assertEquals(setOf("cloud"), t.unread)
        there.broken = "/"
        assertTrue(runCatching { t.list() }.isFailure)
        there.broken = null
        assertEquals(3, t.list().size)
        assertEquals(emptySet<String>(), t.unread)
    }
}
