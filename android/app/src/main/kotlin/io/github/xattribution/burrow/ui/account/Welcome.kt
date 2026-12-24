package io.github.xattribution.burrow.ui.account

import android.Manifest
import android.content.ActivityNotFoundException
import android.content.ClipboardManager
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.net.Uri
import androidx.activity.compose.BackHandler
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.browser.customtabs.CustomTabsIntent
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ColumnScope
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.aspectRatio
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.safeDrawingPadding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.ArrowBack
import androidx.compose.material.icons.outlined.QrCodeScanner
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.LinkAnnotation
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.TextLinkStyles
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.KeyboardCapitalization
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.style.LineBreak
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextDecoration
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.text.withLink
import androidx.compose.ui.text.withStyle
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.compose.ui.window.DialogProperties
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.LocalLifecycleOwner
import androidx.lifecycle.repeatOnLifecycle
import io.github.xattribution.burrow.BuildConfig
import io.github.xattribution.burrow.R
import io.github.xattribution.burrow.core.AccountPhase
import io.github.xattribution.burrow.core.AccountState
import io.github.xattribution.burrow.core.Codes
import io.github.xattribution.burrow.core.JoinCode
import io.github.xattribution.burrow.core.serverName
import io.github.xattribution.burrow.graph
import io.github.xattribution.burrow.ui.common.friendly
import io.github.xattribution.burrow.ui.pair.AppMark
import io.github.xattribution.burrow.ui.pair.PairScreen
import io.github.xattribution.burrow.ui.pair.QrScanner
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

private enum class Step { START, SCAN, CODE, SERVER }

/**
 * Getting this phone onto an account: sign in, scan or type a code, or pair with
 * one's own server as before. Once signed in, it waits here to be let in.
 */
@Composable
fun WelcomeScreen(
    /** A pairing or join link another app opened this one with. */
    link: String?,
    onLinkUsed: () -> Unit,
    /** Set when this is opened from Settings of a phone already in use. */
    onClose: (() -> Unit)? = null,
) {
    val ctx = LocalContext.current
    val g = ctx.graph
    val scope = rememberCoroutineScope()
    val s by g.account.state.collectAsState()
    var step by rememberSaveable { mutableStateOf(Step.START) }
    var pairLink by rememberSaveable { mutableStateOf<String?>(null) }
    var code by remember { mutableStateOf("") }
    // a recovery code typed before signing in: used right after. Never written anywhere
    var recovery by remember { mutableStateOf<String?>(null) }
    var error by remember { mutableStateOf<String?>(null) }
    var working by remember { mutableStateOf(false) }

    fun run(block: suspend () -> Unit) {
        if (working) return
        working = true
        error = null
        scope.launch {
            try {
                block()
            } catch (e: Exception) {
                if (e is CancellationException) throw e
                error = friendly(e)
            } finally {
                working = false
            }
        }
    }

    /** Whatever was scanned, pasted or typed. */
    fun use(text: String) {
        val t = text.trim()
        when {
            t.startsWith("burrow://pair") -> { pairLink = t; step = Step.SERVER }
            Codes.kindOf(t) == Codes.RECOVERY -> run {
                Codes.decode(Codes.RECOVERY, t) // a typo shows now, not after signing in
                if (g.account.state.value.phase == AccountPhase.APPROVE) g.account.recover(t)
                else {
                    recovery = t
                    step = Step.START
                }
            }
            else -> run { g.account.join(t) }
        }
    }

    LaunchedEffect(link) {
        if (link != null) {
            if (JoinCode.isLink(link)) {
                // opened by another app: it is shown first and joins only when asked to
                code = link
                step = Step.CODE
            } else use(link)
            onLinkUsed()
        }
    }
    LaunchedEffect(s.phase, recovery) {
        val r = recovery
        if (s.phase == AccountPhase.APPROVE && r != null) {
            recovery = null
            run { g.account.recover(r) }
        }
    }
    // which ways in this server offers; until the usual one answers both are shown, and for a chosen one what it said last
    var usual by remember { mutableStateOf<List<String>?>(null) }
    val own = s.server != g.account.defaultServer
    val providers = if (own) s.providers else usual
    val owner = LocalLifecycleOwner.current
    LaunchedEffect(s.server, owner) {
        val server = s.server
        owner.repeatOnLifecycle(Lifecycle.State.STARTED) {
            while (own || usual == null) {
                try {
                    g.account.ways().let { if (!own && g.account.state.value.server == server) usual = it }
                    if (own) delay(30_000) // whoever runs it may be adding a way in right now
                } catch (e: Exception) {
                    if (e is CancellationException) throw e
                    delay(4000) // no connection yet
                }
            }
        }
    }
    val camera = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) { ok ->
        if (ok) step = Step.SCAN else error = "Scanning needs the camera. You can type the code instead."
    }
    val scan = {
        error = null
        if (ctx.checkSelfPermission(Manifest.permission.CAMERA) == PackageManager.PERMISSION_GRANTED) step = Step.SCAN else camera.launch(Manifest.permission.CAMERA)
    }
    val signIn: (String?) -> Unit = { provider -> run { openPage(ctx, g.account.startSignin(provider)) } }

    if (step == Step.SERVER && s.phase != AccountPhase.CHECK) {
        val back = { step = Step.START; pairLink = null }
        BackHandler { back() }
        PairScreen(initialLink = pairLink, onLinkUsed = { pairLink = null }, onBack = back)
        return
    }
    BackHandler(enabled = step != Step.START) { error = null; step = Step.START }
    Surface(Modifier.fillMaxSize(), color = MaterialTheme.colorScheme.background) {
        Box(Modifier.fillMaxSize().safeDrawingPadding()) {
            when {
                s.phase == AccountPhase.CHECK -> CheckDevices(s)
                step == Step.SCAN -> Page(onBack = { step = Step.START }) {
                    Heading("Scan the code on your other device")
                    QrScanner(
                        onCode = { step = Step.START; use(it) }, accepts = { it.startsWith("burrow://pair?") || JoinCode.isLink(it) },
                        modifier = Modifier.fillMaxWidth().aspectRatio(1f).clip(RoundedCornerShape(16.dp)),
                    )
                    Quiet("It's under Add a device.")
                    TextButton(onClick = { step = Step.CODE }) { Text("Type the code instead") }
                }
                step == Step.CODE -> CodeStep(
                    code, { code = it; error = null }, busy = working, error = error, onScan = scan,
                    onBack = { error = null; step = Step.START },
                ) { use(code) }
                s.phase == AccountPhase.APPROVE -> Approve(s, error, working, onCode = { code = ""; error = null; step = Step.CODE }, onScan = scan, run = ::run)
                s.busy || s.loading -> Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) { CircularProgressIndicator() }
                s.phase == AccountPhase.SIGNIN -> Page(onBack = null) {
                    Heading("Finish signing in in your browser")
                    Quiet("This phone goes on by itself after that.")
                    Problem(error)
                    Wide("Open the browser again", enabled = !working) { signIn(null) }
                    TextButton(onClick = { run { g.account.cancelSignin() } }) { Text("Cancel") }
                }
                else -> Start(
                    s, providers, error, working, recovering = recovery != null, onSignIn = signIn, onScan = scan, onCode = { error = null; step = Step.CODE },
                    onServer = if (onClose == null) ({ step = Step.SERVER }) else null, onDefaultServer = { run { g.account.useDefaultServer() } }, onChosen = { error = null }, onClose = onClose,
                )
            }
        }
    }
}

@Composable
private fun Start(
    s: AccountState, providers: List<String>?, error: String?, working: Boolean, recovering: Boolean,
    onSignIn: (String?) -> Unit, onScan: () -> Unit, onCode: () -> Unit, onServer: (() -> Unit)?, onDefaultServer: () -> Unit, onChosen: () -> Unit, onClose: (() -> Unit)?,
) {
    val g = LocalContext.current.graph
    val own = s.server != g.account.defaultServer
    var choosing by rememberSaveable { mutableStateOf(false) }
    if (choosing) ServerDialog(onChosen) { choosing = false }
    BoxWithConstraints(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
        // unfolded or on a tablet the two groups stay together instead of at the far ends
        val tall = if (maxWidth > 600.dp) minOf(maxHeight, 720.dp) else maxHeight
        Column(
            Modifier.fillMaxWidth().verticalScroll(rememberScrollState()).heightIn(min = tall).padding(horizontal = 24.dp, vertical = 16.dp),
            horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.SpaceBetween,
        ) {
            if (onClose != null) IconButton(onClick = onClose, modifier = Modifier.align(Alignment.Start)) { Icon(Icons.AutoMirrored.Filled.ArrowBack, "Back") }
            Column(Modifier.widthIn(max = 400.dp).fillMaxWidth().padding(top = 48.dp, bottom = 32.dp), horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(20.dp)) {
                AppMark(Modifier.size(88.dp))
                Text(
                    when {
                        s.phase == AccountPhase.REMOVED -> "This phone was taken off the account"
                        recovering -> "Now sign in"
                        s.brokeOff -> "This phone wasn't let in"
                        else -> "The folders on your computers, here on your phone"
                    },
                    style = MaterialTheme.typography.headlineMedium.copy(lineBreak = LineBreak.Heading), fontWeight = FontWeight.SemiBold, textAlign = TextAlign.Center, modifier = Modifier.semantics { heading() },
                )
                Quiet(
                    when {
                        s.phase == AccountPhase.REMOVED && s.onNas -> "It was removed under Devices, or your password was reset. Files saved on this phone are still here. To come back, sign in again."
                        s.phase == AccountPhase.REMOVED -> "Another of your devices removed it. Files saved on this phone are still here."
                        recovering -> "Your recovery code is used right after that."
                        s.brokeOff -> "Before you try again, look at Devices on your other device. If this phone is listed there, remove it."
                        else -> "Files go straight from device to device. We don't store them."
                    },
                )
            }
            Column(Modifier.widthIn(max = 400.dp).fillMaxWidth(), horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(12.dp)) {
                Problem(error ?: s.error)
                if (own) Column(horizontalAlignment = Alignment.CenterHorizontally) {
                    Text(
                        buildAnnotatedString {
                            append("Signing in to ")
                            withStyle(SpanStyle(fontWeight = FontWeight.SemiBold, color = MaterialTheme.colorScheme.onSurface)) { append(serverName(s.server)) }
                        },
                        style = MaterialTheme.typography.bodyLarge, color = MaterialTheme.colorScheme.onSurfaceVariant, textAlign = TextAlign.Center,
                    )
                    TextButton(onClick = onDefaultServer, enabled = !working) { Text("Use ${BuildConfig.APP_NAME}") }
                }
                if (providers == null || "google" in providers) BrandButton("Continue with Google", google = true, enabled = !working) { onSignIn("google") }
                if (providers == null || "apple" in providers) BrandButton("Continue with Apple", google = false, enabled = !working) { onSignIn("apple") }
                if (providers != null && "password" in providers) Wide("Sign in with a password", enabled = !working) { onSignIn("password") }
                // the developer sign-in, or one this app doesn't know yet: the server's own page has it
                if (providers != null && providers.any { it !in setOf("google", "apple", "password") }) Wide("Sign in", enabled = !working) { onSignIn(null) }
                if (providers != null && providers.isEmpty()) Quiet("This server has no way to sign in yet. Set one up on the server first.")
                if (!recovering) {
                    OutlinedButton(onClick = onScan, enabled = !working, modifier = Modifier.fillMaxWidth().heightIn(min = 52.dp)) {
                        Icon(Icons.Outlined.QrCodeScanner, null, Modifier.size(20.dp))
                        Text("Scan a code", Modifier.padding(start = 10.dp))
                    }
                    TextButton(onClick = onCode, enabled = !working) { Text("Use a join code or recovery code") }
                }
                if (!own) TextButton(onClick = { choosing = true }, enabled = !working) { Text("Use my own server") }
                if (!recovering) {
                    if (onServer != null) TextButton(onClick = onServer, colors = ButtonDefaults.textButtonColors(contentColor = MaterialTheme.colorScheme.onSurfaceVariant)) { Text("Pair with a self-hosted Burrow") }
                }
                Terms(s.server)
            }
        }
    }
}

/** The address of someone's own Connect server. It is always typed here, never taken from a link. */
@Composable
private fun ServerDialog(onChosen: () -> Unit, onClose: () -> Unit) {
    val g = LocalContext.current.graph
    val scope = rememberCoroutineScope() // closing the dialog calls off the asking
    var address by rememberSaveable { mutableStateOf("") }
    var error by remember { mutableStateOf<String?>(null) }
    var busy by remember { mutableStateOf(false) }
    fun use() {
        if (busy || address.isBlank()) return
        busy = true
        error = null
        scope.launch {
            try {
                g.account.useServer(address)
                onChosen()
                onClose()
            } catch (e: Exception) {
                if (e is CancellationException) throw e
                error = friendly(e)
            } finally {
                busy = false
            }
        }
    }
    AlertDialog(
        onDismissRequest = onClose,
        // sizes itself: with the platform's width a field in a dialog never comes to rest under Robolectric
        properties = DialogProperties(usePlatformDefaultWidth = false), modifier = Modifier.padding(horizontal = 24.dp),
        title = { Text("Use my own server") },
        text = {
            Column(verticalArrangement = Arrangement.spacedBy(16.dp)) {
                Text("For a Connect server that you or someone you know runs. Your devices sign in there.")
                OutlinedTextField(
                    address, { address = it; error = null }, label = { Text("Server address") }, placeholder = { Text("connect.example.com") }, singleLine = true, readOnly = busy, isError = error != null,
                    supportingText = error?.let { { Text(it, Modifier.semantics { liveRegion = LiveRegionMode.Polite }) } },
                    keyboardOptions = KeyboardOptions(capitalization = KeyboardCapitalization.None, autoCorrectEnabled = false, keyboardType = KeyboardType.Uri, imeAction = ImeAction.Done),
                    keyboardActions = KeyboardActions(onDone = { use() }),
                    modifier = Modifier.fillMaxWidth(),
                )
            }
        },
        confirmButton = { TextButton(onClick = ::use, enabled = address.isNotBlank() && !busy) { Text(if (busy) "Checking…" else "Use this server") } },
        dismissButton = { TextButton(onClick = onClose) { Text("Cancel") } },
    )
}

@Composable
private fun Terms(server: String) {
    val style = TextLinkStyles(SpanStyle(textDecoration = TextDecoration.Underline))
    Text(
        buildAnnotatedString {
            append("By continuing you accept the ")
            withLink(LinkAnnotation.Url("$server/terms", style)) { append("terms") }
            append(" and the ")
            withLink(LinkAnnotation.Url("$server/privacy", style)) { append("privacy page") }
            append(".")
        },
        style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant, textAlign = TextAlign.Center,
    )
}

/** Google's and Apple's buttons in the colors and wording their rules set, the same size as each other. */
@Composable
private fun BrandButton(label: String, google: Boolean, enabled: Boolean, onClick: () -> Unit) {
    val dark = isSystemInDarkTheme()
    val (fill, ink, line) = when {
        google && dark -> Triple(Color(0xFF131314), Color(0xFFE3E3E3), Color(0xFF8E918F))
        google -> Triple(Color.White, Color(0xFF1F1F1F), Color(0xFF747775))
        dark -> Triple(Color.White, Color.Black, null)
        else -> Triple(Color.Black, Color.White, null)
    }
    Button(
        onClick = onClick, enabled = enabled, modifier = Modifier.fillMaxWidth().heightIn(min = 52.dp),
        colors = ButtonDefaults.buttonColors(containerColor = fill, contentColor = ink, disabledContainerColor = fill, disabledContentColor = ink),
        border = line?.let { BorderStroke(1.dp, it) }, contentPadding = PaddingValues(horizontal = 16.dp),
    ) {
        Icon(painterResource(if (google) R.drawable.ic_google else R.drawable.ic_apple), null, Modifier.size(20.dp), tint = if (google) Color.Unspecified else ink)
        Text(label, Modifier.padding(start = 10.dp), fontWeight = FontWeight.Medium, fontSize = 16.sp)
    }
}

@Composable
private fun CodeStep(code: String, onCode: (String) -> Unit, busy: Boolean, error: String?, onScan: () -> Unit, onBack: (() -> Unit)?, onUse: () -> Unit) {
    val ctx = LocalContext.current
    Page(onBack = onBack) {
        Heading("Join code or recovery code")
        OutlinedTextField(
            code, onCode, label = { Text("Code") }, minLines = 3, isError = error != null, modifier = Modifier.fillMaxWidth(),
            supportingText = error?.let { { Text(it, Modifier.semantics { liveRegion = LiveRegionMode.Polite }) } },
            textStyle = MaterialTheme.typography.bodyLarge.copy(fontFamily = FontFamily.Monospace),
            keyboardOptions = KeyboardOptions(capitalization = KeyboardCapitalization.Characters, autoCorrectEnabled = false, keyboardType = KeyboardType.Ascii),
        )
        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            OutlinedButton(onClick = {
                val cm = ctx.getSystemService(Context.CLIPBOARD_SERVICE) as ClipboardManager
                onCode(cm.primaryClip?.getItemAt(0)?.coerceToText(ctx)?.toString()?.trim().orEmpty())
            }, modifier = Modifier.weight(1f).heightIn(min = 52.dp)) { Text("Paste") }
            Button(onClick = onUse, enabled = code.isNotBlank() && !busy, modifier = Modifier.weight(1f).heightIn(min = 52.dp)) { Text(if (busy) "Checking…" else "Continue") }
        }
        Quiet("A join code comes from one of your devices, under Add a device. A recovery code is the one you wrote down.")
        TextButton(onClick = onScan) { Text("Scan a code instead") }
    }
}

/** Signed in, and not in yet: the digits to type on a device that is, then the question only the person can answer. */
@Composable
private fun Approve(s: AccountState, error: String?, working: Boolean, onCode: () -> Unit, onScan: () -> Unit, run: (suspend () -> Unit) -> Unit) {
    val g = LocalContext.current.graph
    var lost by remember { mutableStateOf(false) }
    if (s.confirm) {
        Page(onBack = null) {
            Spacer(Modifier.size(24.dp))
            Heading("Does ${if (s.approveAt.isEmpty()) "your other device" else "the device or browser you used"} say “Approved” with these same digits?")
            Digits(s.digits.orEmpty())
            Quiet("If it shows other digits, says anything else, or shows nothing, tap No.")
            Problem(error)
            Spacer(Modifier.size(8.dp))
            // both answers weigh the same: this tap is what keeps a false device list out
            OutlinedButton(onClick = { run { g.account.confirmApproval() } }, enabled = !working, modifier = Modifier.fillMaxWidth().heightIn(min = 52.dp)) { Text("Yes, the same digits") }
            OutlinedButton(onClick = { run { g.account.rejectApproval() } }, enabled = !working, modifier = Modifier.fillMaxWidth().heightIn(min = 52.dp)) { Text("No") }
        }
        return
    }
    Page(onBack = null) {
        val d = s.digits
        val problem = error ?: s.error
        when {
            d != null -> {
                Heading(if (s.approveAt.isEmpty()) "Type these digits on your other device" else "Type these digits where you approve this phone")
                Digits(d)
                Problem(problem)
            }
            s.retry -> {
                Heading("This phone wasn't let in")
                Problem(problem)
                Wide("Try again", enabled = !working) { g.account.tryAgain() }
            }
            s.nobody -> {
                Heading("None of your devices can let this phone in")
                Quiet("A NAS can't do that. Use your recovery code. Without one, start over with this phone.")
                if (s.email.isNotEmpty()) Text(s.email, style = MaterialTheme.typography.titleMedium, maxLines = 1, overflow = TextOverflow.MiddleEllipsis)
                Problem(problem)
            }
            else -> {
                if (s.approveAt.isEmpty()) {
                    Heading("Let this phone in from another device")
                    Quiet("Open ${BuildConfig.APP_NAME} on a computer or phone that is already signed in. It asks about this phone.")
                } else {
                    Heading("Approve this phone")
                    Quiet("Open ${serverName(s.server)} in a browser on another device, or ${BuildConfig.APP_NAME} where you're already signed in. It asks about this phone.")
                }
                if (s.email.isNotEmpty()) Text(s.email, style = MaterialTheme.typography.titleMedium, maxLines = 1, overflow = TextOverflow.MiddleEllipsis)
                if (problem == null || working) CircularProgressIndicator(Modifier.padding(vertical = 24.dp))
                Problem(problem)
            }
        }
        // with the digits up there is one thing to do
        if (d == null) {
            Spacer(Modifier.size(8.dp))
            if (s.nobody) {
                Wide("Use my recovery code", enabled = !working, onClick = onCode)
                TextButton(onClick = { lost = true }) { Text("I don't have the code") }
            } else {
                OutlinedButton(onClick = onScan, modifier = Modifier.fillMaxWidth().heightIn(min = 52.dp)) { Text("Scan a code instead") }
                OutlinedButton(onClick = onCode, modifier = Modifier.fillMaxWidth().heightIn(min = 52.dp)) { Text("Use a join code or recovery code") }
                // the NAS is always there to ask, and refuses starting over
                if (s.approveAt.isEmpty()) TextButton(onClick = { lost = true }) { Text("I don't have any of my devices") }
            }
        }
        TextButton(onClick = { run { g.account.cancelSignin() } }, colors = ButtonDefaults.textButtonColors(contentColor = MaterialTheme.colorScheme.onSurfaceVariant)) { Text("Cancel") }
    }
    if (lost) AlertDialog(
        onDismissRequest = { lost = false },
        title = { Text("Start over with this phone?") },
        text = { Text("If you have your recovery code, use that instead. Starting over signs out every other device on this account. Their files stay where they are, and you can sign each one in again.") },
        confirmButton = { TextButton(onClick = { lost = false; run { g.account.startOver() } }) { Text("Start over", color = MaterialTheme.colorScheme.error) } },
        dismissButton = { TextButton(onClick = { lost = false }) { Text("Cancel") } },
    )
}

@Composable
internal fun Page(onBack: (() -> Unit)?, content: @Composable ColumnScope.() -> Unit) {
    Column(Modifier.fillMaxSize().verticalScroll(rememberScrollState()), horizontalAlignment = Alignment.CenterHorizontally) {
        Row(Modifier.fillMaxWidth().heightIn(min = 64.dp).padding(horizontal = 4.dp), verticalAlignment = Alignment.CenterVertically) {
            if (onBack != null) IconButton(onClick = onBack) { Icon(Icons.AutoMirrored.Filled.ArrowBack, "Back") }
        }
        Column(
            Modifier.widthIn(max = 440.dp).fillMaxWidth().padding(horizontal = 24.dp).padding(bottom = 24.dp),
            horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(16.dp), content = content,
        )
    }
}

@Composable
internal fun Wide(label: String, enabled: Boolean = true, onClick: () -> Unit) =
    Button(onClick = onClick, enabled = enabled, modifier = Modifier.fillMaxWidth().heightIn(min = 52.dp)) { Text(label) }

@Composable
internal fun Heading(text: String) =
    Text(text, style = MaterialTheme.typography.headlineSmall.copy(lineBreak = LineBreak.Heading), fontWeight = FontWeight.SemiBold, textAlign = TextAlign.Center, modifier = Modifier.fillMaxWidth().semantics { heading() })

/** The six digits of an approval, the same on both devices: large, in two groups. */
@Composable
internal fun Digits(d: String) = Text(
    d.take(3) + " " + d.drop(3), fontSize = 64.sp, lineHeight = 72.sp, fontWeight = FontWeight.SemiBold, maxLines = 1, softWrap = false,
    style = MaterialTheme.typography.displayLarge.copy(fontFeatureSettings = "tnum"), color = MaterialTheme.colorScheme.primary,
    modifier = Modifier.padding(vertical = 24.dp).semantics { contentDescription = d.toList().joinToString(" "); liveRegion = LiveRegionMode.Polite },
)

@Composable
internal fun Quiet(text: String) =
    Text(text, style = MaterialTheme.typography.bodyLarge.copy(lineBreak = LineBreak.Heading), color = MaterialTheme.colorScheme.onSurfaceVariant, textAlign = TextAlign.Center, modifier = Modifier.fillMaxWidth())

@Composable
internal fun Problem(text: String?) {
    if (!text.isNullOrEmpty()) Text(text, color = MaterialTheme.colorScheme.error, textAlign = TextAlign.Center, modifier = Modifier.fillMaxWidth().semantics { liveRegion = LiveRegionMode.Polite })
}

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
