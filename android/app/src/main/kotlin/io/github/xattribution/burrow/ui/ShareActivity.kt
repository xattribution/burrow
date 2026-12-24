package io.github.xattribution.burrow.ui

import android.content.Intent
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.provider.OpenableColumns
import android.widget.Toast
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.ContentCopy
import androidx.compose.material.icons.outlined.CreateNewFolder
import androidx.compose.material.icons.outlined.Description
import androidx.compose.material.icons.outlined.Link
import androidx.compose.material.icons.outlined.QrCode2
import androidx.compose.material.icons.outlined.Share
import androidx.compose.material3.Button
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Icon
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.SheetValue
import androidx.compose.material3.rememberModalBottomSheetState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshotFlow
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import coil3.compose.AsyncImage
import io.github.xattribution.burrow.core.Share
import io.github.xattribution.burrow.core.ShareInput
import io.github.xattribution.burrow.core.quickDir
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.material.icons.filled.ArrowDropDown
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import io.github.xattribution.burrow.core.AccountPhase
import io.github.xattribution.burrow.data.Place
import io.github.xattribution.burrow.ui.files.placeIcon
import io.github.xattribution.burrow.graph
import io.github.xattribution.burrow.ui.common.BurrowFolderPicker
import io.github.xattribution.burrow.ui.common.formatSize
import io.github.xattribution.burrow.ui.common.friendly
import io.github.xattribution.burrow.ui.links.ExtendLink
import io.github.xattribution.burrow.ui.links.copy
import io.github.xattribution.burrow.ui.links.qrBitmap
import io.github.xattribution.burrow.ui.links.shareText
import io.github.xattribution.burrow.ui.theme.BurrowTheme
import io.github.xattribution.burrow.work.stageForUpload
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import java.io.File

/** What another app handed over: files, a link, or some text. */
sealed interface Shared {
    data class Files(val uris: List<Uri>) : Shared
    data class Link(val url: String, val title: String) : Shared
    data class Note(val text: String, val title: String) : Shared
    data object Nothing : Shared
}

private val urlRe = Regex("""https?://\S+""")

/** Reads a share intent. Short text with a web address in it is a link (a page shared from a browser). */
@Suppress("DEPRECATION")
fun sharedOf(i: Intent): Shared {
    val uris = when (i.action) {
        Intent.ACTION_SEND -> listOfNotNull(if (Build.VERSION.SDK_INT >= 33) i.getParcelableExtra(Intent.EXTRA_STREAM, Uri::class.java) else i.getParcelableExtra(Intent.EXTRA_STREAM))
        Intent.ACTION_SEND_MULTIPLE -> (if (Build.VERSION.SDK_INT >= 33) i.getParcelableArrayListExtra(Intent.EXTRA_STREAM, Uri::class.java) else i.getParcelableArrayListExtra(Intent.EXTRA_STREAM)).orEmpty()
        else -> emptyList()
    }
    if (uris.isNotEmpty()) return Shared.Files(uris)
    val text = i.getCharSequenceExtra(Intent.EXTRA_TEXT)?.toString()?.trim().orEmpty()
    val subject = i.getStringExtra(Intent.EXTRA_SUBJECT)?.trim().orEmpty()
    if (text.isEmpty()) return Shared.Nothing
    val urls = urlRe.findAll(text).map { it.value.trimEnd('.', ',', ')', '"', '\'') }.toList()
    if (urls.size == 1 && text.length <= 500) {
        val rest = text.replace(urls[0], "").trim().trim('-', '|', ':').trim()
        return Shared.Link(urls[0], subject.ifEmpty { rest })
    }
    return Shared.Note(text, subject)
}

/**
 * "Burrow" in other apps' share menus: a small popup over the app you were in.
 * It turns what you shared into a QR code anyone nearby can scan, through a short-lived
 * link on Burrow that keeps working after the popup closes, or saves it to a folder.
 * A web link's QR code is the link itself.
 */
class ShareActivity : ComponentActivity() {
    @OptIn(ExperimentalMaterial3Api::class)
    override fun onCreate(savedInstanceState: Bundle?) {
        enableEdgeToEdge()
        super.onCreate(savedInstanceState)
        val shared = sharedOf(intent)
        setContent {
            BurrowTheme {
                var picking by remember { mutableStateOf(false) }
                val account by graph.account.state.collectAsState()
                val places by graph.places.list.collectAsState()
                // where a link's files can go: this phone's own Burrow, or a device of the account that is on
                val targets = places.filter { (it is Place.Home && graph.device.current != null) || (it is Place.Device && !it.device.asleep) }
                var via by rememberSaveable { mutableStateOf(graph.app.getSharedPreferences("files", MODE_PRIVATE).getString("share", null)) }
                val target = targets.firstOrNull { it.id == via } ?: targets.firstOrNull()
                if (picking) {
                    Surface(Modifier.fillMaxSize(), color = MaterialTheme.colorScheme.background) {
                        SaveToFolder(shared, onDone = { finish() }, onCancel = { picking = false })
                    }
                } else {
                    val sheet = rememberModalBottomSheetState(skipPartiallyExpanded = true)
                    // the window is see-through: once the sheet has been up and is gone, close it,
                    // whatever took it away, so nothing invisible is left over the screen
                    LaunchedEffect(sheet) {
                        var shown = false
                        snapshotFlow { sheet.currentValue }.collect { v ->
                            if (v != SheetValue.Hidden) shown = true else if (shown) finish()
                        }
                    }
                    ModalBottomSheet(onDismissRequest = { finish() }, sheetState = sheet) {
                        Column(
                            Modifier.fillMaxWidth().verticalScroll(rememberScrollState()).padding(horizontal = 24.dp).padding(bottom = 16.dp).navigationBarsPadding(),
                            verticalArrangement = Arrangement.spacedBy(16.dp),
                        ) {
                            when {
                                account.loading -> CircularProgressIndicator(Modifier.align(Alignment.CenterHorizontally))
                                targets.isEmpty() -> NotPaired(account.phase == AccountPhase.READY)
                                shared is Shared.Nothing -> Text("There was nothing to share.", style = MaterialTheme.typography.titleMedium)
                                else -> SharePopup(shared, target!!, targets, onTarget = { via = it; graph.app.getSharedPreferences("files", MODE_PRIVATE).edit().putString("share", it).apply() }, onAddToFolder = { picking = true }, onClose = { finish() })
                            }
                        }
                    }
                }
            }
        }
    }

    @Composable
    private fun NotPaired(onAccount: Boolean) {
        when {
            onAccount -> {
                Text("None of your devices is on", style = MaterialTheme.typography.titleLarge)
                Text("A link needs one of your computers or your NAS to be on and sharing a folder.")
            }
            graph.connectUrl.isNotEmpty() -> {
                Text("Sign in first", style = MaterialTheme.typography.titleLarge)
                Text("Open Burrow and sign in, then share again.")
            }
            else -> {
                Text("Pair Burrow first", style = MaterialTheme.typography.titleLarge)
                Text("Open the Burrow app and scan the code from Burrow's Settings.")
            }
        }
        Button(onClick = { startActivity(Intent(this, MainActivity::class.java)); finish() }, modifier = Modifier.fillMaxWidth()) { Text("Open Burrow") }
    }

    @Composable
    private fun SharePopup(shared: Shared, target: Place, targets: List<Place>, onTarget: (String) -> Unit, onAddToFolder: () -> Unit, onClose: () -> Unit) {
        val scope = rememberCoroutineScope()
        var link by remember { mutableStateOf<Share?>(null) }
        var making by remember { mutableStateOf(false) }
        var err by remember { mutableStateOf<String?>(null) }
        val sending = remember { files(shared) }

        Summary(shared, sending)
        val l = link
        when {
            shared is Shared.Link -> QrBlock(shared.url, null, target.id) {}
            l != null -> {
                QrBlock(l.url, l, target.id) { link = it }
                Arrival(l, sending.size, target.id)
            }
            making -> Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                CircularProgressIndicator(Modifier.size(24.dp))
                Text("Making the link…")
            }
            else -> {
              if (targets.size > 1) Via(target, targets, onTarget)
              Button(modifier = Modifier.fillMaxWidth(), onClick = {
                making = true
                err = null
                scope.launch {
                    try {
                        link = makeQuickLink(shared, sending, target.id)
                    } catch (e: Exception) {
                        if (e is kotlinx.coroutines.CancellationException) throw e
                        err = friendly(e)
                    } finally {
                        making = false
                    }
                }
              }) { Icon(Icons.Outlined.QrCode2, null); Text("QR code", Modifier.padding(start = 8.dp)) }
            }
        }
        err?.let { Text(it, color = MaterialTheme.colorScheme.error) }
        Row(horizontalArrangement = Arrangement.spacedBy(8.dp), modifier = Modifier.fillMaxWidth()) {
            if (link == null) {
                OutlinedButton(onClick = onAddToFolder, modifier = Modifier.weight(1f)) {
                    Icon(Icons.Outlined.CreateNewFolder, null); Text("Add to folder", Modifier.padding(start = 8.dp))
                }
            }
            TextButton(onClick = onClose, modifier = if (link == null) Modifier else Modifier.weight(1f)) { Text("Done") }
        }
    }

    /** Which device hands the files out: it has to stay on while people download. */
    @Composable
    private fun Via(target: Place, targets: List<Place>, onTarget: (String) -> Unit) {
        var open by remember { mutableStateOf(false) }
        Box {
            TextButton(onClick = { open = true }) {
                Icon(placeIcon(target), null, Modifier.size(20.dp))
                Text("From ${target.name}", Modifier.padding(horizontal = 8.dp))
                Icon(Icons.Filled.ArrowDropDown, "Choose another device")
            }
            DropdownMenu(expanded = open, onDismissRequest = { open = false }) {
                targets.forEach { p -> DropdownMenuItem(text = { Text(p.name) }, leadingIcon = { Icon(placeIcon(p), null) }, onClick = { open = false; onTarget(p.id) }) }
            }
        }
    }

    /** One line about what is being shared, with a picture when it is one. */
    @Composable
    private fun Summary(shared: Shared, files: List<Picked>) {
        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(12.dp)) {
            val first = (shared as? Shared.Files)?.uris?.firstOrNull()
            val isImage = first != null && contentResolver.getType(first)?.startsWith("image/") == true
            if (isImage) {
                AsyncImage(first, null, Modifier.size(56.dp).background(MaterialTheme.colorScheme.surfaceVariant), contentScale = ContentScale.Crop)
            } else {
                Icon(if (shared is Shared.Link) Icons.Outlined.Link else Icons.Outlined.Description, null, Modifier.size(32.dp), tint = MaterialTheme.colorScheme.primary)
            }
            Column(Modifier.weight(1f)) {
                val (title, sub) = when (shared) {
                    is Shared.Link -> shared.title.ifEmpty { Uri.parse(shared.url).host.orEmpty() } to shared.url
                    is Shared.Note -> shared.title.ifEmpty { "Text" } to shared.text.lineSequence().first()
                    else -> {
                        val size = files.sumOf { maxOf(it.size, 0) }
                        (if (files.size == 1) files[0].name else "${files.size} files") to formatSize(size)
                    }
                }
                Text(title, style = MaterialTheme.typography.titleMedium, maxLines = 1, overflow = TextOverflow.Ellipsis)
                Text(sub, style = MaterialTheme.typography.bodySmall, maxLines = 1, overflow = TextOverflow.Ellipsis)
            }
        }
    }

    @Composable
    private fun QrBlock(url: String, link: Share?, place: String, onExtended: (Share) -> Unit) {
        val bmp = remember(url) { qrBitmap(url, 720) }
        Box(Modifier.fillMaxWidth(), contentAlignment = Alignment.Center) {
            Box(Modifier.background(Color.White).padding(12.dp)) { Image(bmp.asImageBitmap(), "QR code", Modifier.size(260.dp)) }
        }
        Text(url, style = MaterialTheme.typography.bodySmall.copy(fontFamily = FontFamily.Monospace), maxLines = 2, overflow = TextOverflow.Ellipsis)
        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            OutlinedButton(onClick = { copy(this@ShareActivity, url); Toast.makeText(this@ShareActivity, "Link copied", Toast.LENGTH_SHORT).show() }) {
                Icon(Icons.Outlined.ContentCopy, null); Text("Copy", Modifier.padding(start = 8.dp))
            }
            OutlinedButton(onClick = { shareText(this@ShareActivity, url) }) { Icon(Icons.Outlined.Share, null); Text("Send", Modifier.padding(start = 8.dp)) }
        }
        if (link != null) ExtendLink(link, place, onExtended)
    }

    /** How many of the files have reached Burrow, so you know when people can download them. */
    @Composable
    private fun Arrival(link: Share, total: Int, place: String) {
        var arrived by remember { mutableStateOf(0) }
        LaunchedEffect(link.id) {
            while (arrived < total) {
                runCatching { graph.places.conn(place)?.use { it.quickFiles(link.id) }?.let { arrived = it.size } }
                if (arrived < total) delay(1500)
            }
        }
        if (arrived < total) {
            Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                Text("Sending ${arrived + 1} of $total…", style = MaterialTheme.typography.bodyMedium)
                LinearProgressIndicator(progress = { arrived.toFloat() / total }, modifier = Modifier.fillMaxWidth())
            }
        } else {
            Text(if (total == 1) "Ready to download" else "All $total ready to download", style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.primary)
        }
    }

    /** A file to send: copied into the app first, since the sharing app's permission ends with this popup. */
    data class Picked(val uri: Uri, val name: String, val size: Long)

    private fun files(shared: Shared): List<Picked> = when (shared) {
        is Shared.Files -> shared.uris.map { u ->
            var name = u.lastPathSegment ?: "file"
            var size = -1L
            runCatching {
                contentResolver.query(u, arrayOf(OpenableColumns.DISPLAY_NAME, OpenableColumns.SIZE), null, null, null)?.use { c ->
                    if (c.moveToFirst()) {
                        if (!c.isNull(0)) name = c.getString(0)
                        if (!c.isNull(1)) size = c.getLong(1)
                    }
                }
            }
            Picked(u, name, size)
        }
        is Shared.Note -> listOf(Picked(Uri.EMPTY, noteName(shared), shared.text.toByteArray().size.toLong()))
        is Shared.Link -> listOf(Picked(Uri.EMPTY, linkName(shared), 0))
        Shared.Nothing -> emptyList()
    }

    /** Makes the link, then queues the files for it; they keep sending after the popup closes. */
    private suspend fun makeQuickLink(shared: Shared, files: List<Picked>, place: String): Share {
        val label = when {
            shared is Shared.Note -> noteName(shared).removeSuffix(".txt")
            files.size == 1 -> files[0].name
            else -> "${files.size} files"
        }
        val link = (graph.places.conn(place) ?: throw IllegalStateException("That device isn't on your account any more.")).use { it.createShare(ShareInput(path = "", label = label, quick = true)) }
        queue(shared, quickDir(link.id), place)
        return link
    }

    /** Copies what was shared into the app and queues it for upload into [dir]. */
    private suspend fun queue(shared: Shared, dir: String, place: String) = withContext(Dispatchers.IO) {
        when (shared) {
            is Shared.Files -> shared.uris.forEach { graph.transfers.upload(stageForUpload(this@ShareActivity, it), dir, place = place) }
            is Shared.Note -> graph.transfers.upload(writeOut(noteName(shared), shared.text), dir, place = place)
            is Shared.Link -> graph.transfers.upload(writeOut(linkName(shared), "[InternetShortcut]\r\nURL=${shared.url}\r\n"), dir, place = place)
            Shared.Nothing -> {}
        }
    }

    private fun writeOut(name: String, body: String): Uri {
        val dir = File(cacheDir, "outbox/${System.nanoTime()}").apply { mkdirs() }
        val f = File(dir, name)
        f.writeText(body)
        return Uri.fromFile(f)
    }

    private fun clean(s: String) = s.replace(Regex("""[\\/:*?"<>|\u0000-\u001f]"""), " ").trim().take(80)

    private fun noteName(n: Shared.Note) = clean(n.title.ifEmpty { n.text.lineSequence().first() }).ifEmpty { "Note" } + ".txt"

    private fun linkName(l: Shared.Link) = clean(l.title.ifEmpty { Uri.parse(l.url).host.orEmpty() }).ifEmpty { "Link" } + ".url"

    @Composable
    private fun SaveToFolder(shared: Shared, onDone: () -> Unit, onCancel: () -> Unit) {
        val scope = rememberCoroutineScope()
        var staging by remember { mutableStateOf(false) }
        if (staging) {
            Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) { CircularProgressIndicator() }
            return
        }
        val what = when (shared) {
            is Shared.Files -> "${shared.uris.size} file${if (shared.uris.size == 1) "" else "s"}"
            is Shared.Link -> "link"
            else -> "text"
        }
        BurrowFolderPicker(
            title = if (graph.device.current != null) "Save $what to Burrow" else "Save $what", needWrite = true, confirm = "Save here",
            onCancel = onCancel,
            onPick = { place, dir ->
                staging = true
                scope.launch {
                    val msg = try {
                        queue(shared, dir, place)
                        "Sending to ${dir.ifEmpty { "Burrow" }}"
                    } catch (e: Exception) {
                        if (e is kotlinx.coroutines.CancellationException) throw e
                        "Couldn't save it: ${friendly(e)}"
                    }
                    Toast.makeText(this@ShareActivity, msg, Toast.LENGTH_LONG).show()
                    onDone()
                }
            },
        )
    }
}
