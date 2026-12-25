package io.github.xattribution.burrow.ui.account

import android.Manifest
import android.content.ClipboardManager
import android.content.pm.PackageManager
import androidx.activity.compose.BackHandler
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ColumnScope
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.aspectRatio
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.safeDrawingPadding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Icon
import androidx.compose.material3.Text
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
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.LinkAnnotation
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.TextLinkStyles
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.KeyboardCapitalization
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.style.LineBreak
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextDecoration
import androidx.compose.ui.text.withLink
import androidx.compose.ui.unit.dp
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.LocalLifecycleOwner
import androidx.lifecycle.repeatOnLifecycle
import io.github.xattribution.burrow.R
import io.github.xattribution.burrow.core.AccountDevice
import io.github.xattribution.burrow.core.AccountPhase
import io.github.xattribution.burrow.core.AccountState
import io.github.xattribution.burrow.core.Codes
import io.github.xattribution.burrow.core.JoinCode
import io.github.xattribution.burrow.core.PairingLink
import io.github.xattribution.burrow.core.Recovery
import io.github.xattribution.burrow.core.serverName
import io.github.xattribution.burrow.graph
import io.github.xattribution.burrow.ui.common.openPage
import io.github.xattribution.burrow.ui.net.Btn
import io.github.xattribution.burrow.ui.net.Button
import io.github.xattribution.burrow.ui.net.Confirm
import io.github.xattribution.burrow.ui.net.DigitsOut
import io.github.xattribution.burrow.ui.net.Field
import io.github.xattribution.burrow.ui.net.Hairline
import io.github.xattribution.burrow.ui.net.Ic
import io.github.xattribution.burrow.ui.net.IconBtn
import io.github.xattribution.burrow.ui.net.LeadIcon
import io.github.xattribution.burrow.ui.net.Line
import io.github.xattribution.burrow.ui.net.Lines
import io.github.xattribution.burrow.ui.net.Round
import io.github.xattribution.burrow.ui.net.SignOut
import io.github.xattribution.burrow.ui.net.Tile
import io.github.xattribution.burrow.ui.net.Trouble
import io.github.xattribution.burrow.ui.net.Type
import io.github.xattribution.burrow.ui.net.kindWord
import io.github.xattribution.burrow.ui.net.look
import io.github.xattribution.burrow.ui.net.outsetLines
import io.github.xattribution.burrow.ui.net.remembersFocus
import io.github.xattribution.burrow.ui.net.rememberRun
import io.github.xattribution.burrow.ui.net.removeWords
import io.github.xattribution.burrow.ui.net.said
import io.github.xattribution.burrow.ui.net.whenAt
import io.github.xattribution.burrow.ui.pair.AppMark
import io.github.xattribution.burrow.ui.pair.QrScanner
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

private enum class Step { START, SCAN, CODE, SERVER, ADDRESS }

/**
 * Getting this phone onto an account: sign in, scan or type a code, or pair with
 * one's own server as before. Once signed in, it waits here to be let in.
 */
@Composable
fun WelcomeScreen(
    /** A pairing or join link another app opened this one with. */
    link: String?,
    onLinkUsed: () -> Unit,
    /** On a sheet of a phone that is in use already with a Burrow of its own. */
    inside: Boolean = false,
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
                error = said(e)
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
        PairStep(pairLink.orEmpty(), back)
        return
    }
    val start = { error = null; step = Step.START }
    BackHandler(enabled = step != Step.START) { start() }
    Box(Modifier.fillMaxSize().background(look.surface).let { if (inside) it else it.safeDrawingPadding() }) {
        when {
            s.phase == AccountPhase.CHECK -> CheckDevices(s)
            step == Step.SCAN -> Page("Scan the code under Add device", onBack = start) {
                QrScanner(
                    onCode = { step = Step.START; use(it) }, accepts = { it.startsWith("burrow://pair?") || JoinCode.isLink(it) },
                    modifier = Modifier.fillMaxWidth().aspectRatio(1f).clip(Round.notice),
                )
                Button("Type the code", { step = Step.CODE })
            }
            step == Step.CODE -> CodeStep(code, { code = it; error = null }, busy = working, error = error, onScan = scan, onBack = start) { use(code) }
            step == Step.ADDRESS -> AddressStep(onBack = start) { start() }
            s.phase == AccountPhase.APPROVE -> Approve(s, error, working, onCode = { code = ""; error = null; step = Step.CODE }, onScan = scan, run = ::run)
            s.busy || s.loading -> Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) { CircularProgressIndicator(color = look.accent) }
            s.phase == AccountPhase.SIGNIN -> Page("Sign in in your browser") {
                Text("Netspline goes on here once you have.", color = look.ink2)
                Trouble(error)
                Button("Open the browser again", { signIn(null) }, kind = Btn.PRIMARY, big = true, enabled = !working)
                Button("Cancel", { run { g.account.cancelSignin() } }, kind = Btn.QUIET, big = true)
            }
            else -> Start(
                s, providers, error, working, recovering = recovery != null, onSignIn = signIn, onScan = scan, onCode = { error = null; step = Step.CODE },
                onPair = if (inside) null else ({ step = Step.SERVER }), onAddress = { step = Step.ADDRESS }, onDefaultServer = { run { g.account.useDefaultServer() } },
            )
        }
    }
}

@Composable
private fun Start(
    s: AccountState, providers: List<String>?, error: String?, working: Boolean, recovering: Boolean,
    onSignIn: (String?) -> Unit, onScan: () -> Unit, onCode: () -> Unit, onPair: (() -> Unit)?, onAddress: () -> Unit, onDefaultServer: () -> Unit,
) {
    val g = LocalContext.current.graph
    val own = s.server != g.account.defaultServer
    val removed = s.phase == AccountPhase.REMOVED
    Column(Modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(horizontal = 24.dp, vertical = 32.dp), horizontalAlignment = Alignment.CenterHorizontally) {
        Column(Modifier.widthIn(max = 400.dp).fillMaxWidth(), horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(12.dp)) {
            AppMark(Modifier.padding(top = 24.dp).size(60.dp).clip(Round.fill))
            Text(
                when { removed -> "This phone was taken off the account"; s.brokeOff -> "This phone wasn’t let in"; else -> "Sign in" },
                Modifier.padding(top = 4.dp, bottom = 8.dp).semantics { heading() }, style = Type.xxl.copy(lineBreak = LineBreak.Heading), textAlign = TextAlign.Center,
            )
            val why = when {
                removed && s.onNas -> "It was removed under Devices, or your password was reset. Files saved on this phone are still here."
                removed -> "Another of your devices removed it. Files saved on this phone are still here."
                recovering -> "Your recovery code is used right after that."
                s.brokeOff -> "Look at Devices on your other device first. If this phone is listed there, remove it."
                else -> null
            }
            if (why != null) Text(why, Modifier.padding(bottom = 8.dp), color = look.ink2, textAlign = TextAlign.Center)
            // where one signs in, and the way to another; it is always typed, never taken from a link
            Row(
                Modifier.fillMaxWidth().clip(Round.fill).background(look.field).border(1.dp, look.fieldLine, Round.fill).clickable(enabled = !working, role = Role.Button, onClick = onAddress).heightIn(min = 52.dp).padding(horizontal = 15.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Text(if (own) serverName(s.server) else "Use my own server", Modifier.weight(1f).padding(vertical = 8.dp))
                if (own) Text("Change", style = Type.mBold, color = look.accentInk) else Icon(Ic.chevron, null, Modifier.size(20.dp), tint = look.ink2)
            }
            Trouble((error ?: s.error)?.replace('\'', '’'), Modifier.fillMaxWidth())
            if (providers == null || "google" in providers) Brand("Continue with Google", google = true, enabled = !working) { onSignIn("google") }
            if (providers == null || "apple" in providers) Brand("Continue with Apple", google = false, enabled = !working) { onSignIn("apple") }
            if (providers != null && "password" in providers) Button("Sign in with a password", { onSignIn("password") }, kind = Btn.PRIMARY, big = true, enabled = !working)
            // the developer sign-in, or one this app doesn't know yet: the server's own page has it
            if (providers != null && providers.any { it !in setOf("google", "apple", "password") }) Button("Sign in", { onSignIn(null) }, kind = Btn.PRIMARY, big = true, enabled = !working)
            if (providers != null && providers.isEmpty()) Text("This server has no way to sign in yet. Set one up on the server first.", color = look.ink2, textAlign = TextAlign.Center)
            Column(Modifier.padding(top = 20.dp).fillMaxWidth().outsetLines()) {
                val more = buildList {
                    if (!recovering) { add(Triple("Scan a code", Ic.scan, onScan)); add(Triple("Type a code", Ic.key, onCode)) }
                    if (onPair != null && !recovering) add(Triple("Pair with a Burrow", Ic.nas, onPair))
                    if (own) add(Triple("Sign in at Netspline instead", Ic.globe, onDefaultServer))
                }
                Lines(more, 38.dp) { (label, icon, act) -> Line(label, lead = { LeadIcon(icon) }, go = true, min = 54.dp, onClick = if (working) null else act) }
            }
            Terms(s.server)
        }
    }
}

/** The address of someone's own server. */
@Composable
private fun AddressStep(onBack: () -> Unit, onChosen: () -> Unit) {
    val g = LocalContext.current.graph
    val scope = rememberCoroutineScope() // going back calls off the asking
    val was = g.account.state.collectAsState().value.server.takeIf { it != g.account.defaultServer }
    var address by rememberSaveable { mutableStateOf(was?.let(::serverName).orEmpty()) }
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
            } catch (e: Exception) {
                if (e is CancellationException) throw e
                error = said(e)
            } finally {
                busy = false
            }
        }
    }
    Page("Your server", onBack) {
        Field(
            address, { address = it; error = null }, Modifier.then(remembersFocus()), label = "Server address", example = "netspline.example.com", error = error, below = "",
            keyboard = KeyboardOptions(capitalization = KeyboardCapitalization.None, autoCorrectEnabled = false, keyboardType = KeyboardType.Uri, imeAction = ImeAction.Done), actions = KeyboardActions(onDone = { use() }),
        )
        Button("Use this server", ::use, kind = Btn.PRIMARY, big = true, enabled = address.isNotBlank(), busy = busy)
    }
}

/** This phone and a Burrow of one's own, without an account: the code from its Settings, under Phones. */
@Composable
private fun PairStep(from: String, onBack: () -> Unit) {
    val ctx = LocalContext.current
    val g = ctx.graph
    val run = rememberRun()
    var link by rememberSaveable { mutableStateOf(from) }
    var name by rememberSaveable { mutableStateOf(android.os.Build.MODEL) }
    var scanning by rememberSaveable { mutableStateOf(false) }
    val camera = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) { ok -> if (ok) scanning = true else run.error = "Scanning needs the camera. Paste the link instead." }
    val parsed = remember(link) { link.trim().ifEmpty { null }?.let { runCatching { PairingLink.parse(it) } } }
    Box(Modifier.fillMaxSize().background(look.surface).safeDrawingPadding()) {
        Page("Pair with a Burrow", onBack) {
            if (scanning) {
                QrScanner(onCode = { link = it; scanning = false }, modifier = Modifier.fillMaxWidth().aspectRatio(1f).clip(Round.notice))
                Button("Cancel", { scanning = false }, kind = Btn.QUIET, big = true)
                return@Page
            }
            Field(
                link, { link = it; run.error = null }, label = "Pairing link from Burrow’s Settings", example = "burrow://pair?…", lines = 2, style = Type.mono, error = parsed?.exceptionOrNull()?.message?.replace('\'', '’'),
                below = parsed?.getOrNull()?.let { l -> "At " + listOfNotNull(l.lan, l.public).joinToString(" or ") { it.substringAfter("://") } } ?: "",
            )
            Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                Button("Scan", { if (ctx.checkSelfPermission(Manifest.permission.CAMERA) == PackageManager.PERMISSION_GRANTED) scanning = true else camera.launch(Manifest.permission.CAMERA) }, icon = Ic.scan)
                Button("Paste", { link = ctx.getSystemService(ClipboardManager::class.java).primaryClip?.getItemAt(0)?.coerceToText(ctx)?.toString()?.trim().orEmpty() }, icon = Ic.copy)
            }
            Field(name, { name = it }, label = "Name of this phone", example = "Pixel")
            Trouble(run.error)
            Button("Pair", { run.go { g.connection.pair(parsed!!.getOrThrow(), name.trim().ifEmpty { android.os.Build.MODEL }) } }, kind = Btn.PRIMARY, big = true, enabled = parsed?.isSuccess == true, busy = run.busy)
        }
    }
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
        Modifier.padding(top = 16.dp), style = Type.s, color = look.ink2, textAlign = TextAlign.Center,
    )
}

/** Google's and Apple's buttons in the colors and wording their rules set, the same size as each other. */
@Composable
private fun Brand(label: String, google: Boolean, enabled: Boolean, onClick: () -> Unit) {
    val k = look
    val (fill, ink) = if (google) k.google to k.googleInk else if (k.dark) Color.White to Color.Black else Color.Black to Color.White
    Row(
        Modifier.fillMaxWidth().alpha(if (enabled) 1f else .45f).clip(Round.full).background(fill).let { m -> if (google && k.googleLine != null) m.border(1.dp, k.googleLine, Round.full) else m }
            .clickable(enabled = enabled, role = Role.Button, onClick = onClick).heightIn(min = 52.dp).padding(horizontal = 16.dp),
        horizontalArrangement = Arrangement.spacedBy(12.dp, Alignment.CenterHorizontally), verticalAlignment = Alignment.CenterVertically,
    ) {
        Icon(painterResource(if (google) R.drawable.ic_google else R.drawable.ic_apple), null, Modifier.size(20.dp), tint = if (google) Color.Unspecified else ink)
        Text(label, style = Type.lBold, color = ink)
    }
}

@Composable
private fun CodeStep(code: String, onCode: (String) -> Unit, busy: Boolean, error: String?, onScan: () -> Unit, onBack: () -> Unit, onUse: () -> Unit) {
    val ctx = LocalContext.current
    Page("Join code or recovery code", onBack) {
        Field(
            code, onCode, label = "Code", example = "BJ-…", lines = 3, error = error, below = "", style = Type.mono,
            keyboard = KeyboardOptions(capitalization = KeyboardCapitalization.Characters, autoCorrectEnabled = false, keyboardType = KeyboardType.Ascii),
        )
        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            Button("Paste", { onCode(ctx.getSystemService(ClipboardManager::class.java).primaryClip?.getItemAt(0)?.coerceToText(ctx)?.toString()?.trim().orEmpty()) }, icon = Ic.copy)
            Button("Scan", onScan, icon = Ic.scan)
        }
        Button("Continue", onUse, kind = Btn.PRIMARY, big = true, enabled = code.isNotBlank(), busy = busy)
    }
}

/** Signed in, and not in yet: the digits to type on a device that is, then the question only the person can answer. */
@Composable
private fun Approve(s: AccountState, error: String?, working: Boolean, onCode: () -> Unit, onScan: () -> Unit, run: (suspend () -> Unit) -> Unit) {
    val g = LocalContext.current.graph
    var lost by remember { mutableStateOf(false) }
    val problem = (error ?: s.error)?.replace('\'', '’')
    if (s.confirm) {
        Page("Does ${if (s.approveAt.isEmpty()) "your other device" else "the device or browser you used"} say “Approved” with these same digits?") {
            DigitsOut(s.digits.orEmpty())
            Text("If it shows other digits, says anything else, or shows nothing, tap No.", color = look.ink2)
            Trouble(problem)
            // both answers weigh the same: this tap is what keeps a false device list out
            Button("Yes, the same digits", { run { g.account.confirmApproval() } }, big = true, enabled = !working)
            Button("No", { run { g.account.rejectApproval() } }, big = true, enabled = !working)
        }
        return
    }
    val d = s.digits
    val title = when {
        d != null -> if (s.approveAt.isEmpty()) "Type these digits on your other device" else "Type these digits where you approve this phone"
        s.retry -> "This phone wasn’t let in"
        s.nobody -> "None of your devices can let this phone in"
        else -> "Approve this phone"
    }
    Page(title) {
        when {
            d != null -> DigitsOut(d)
            s.retry -> Button("Try again", { g.account.tryAgain() }, kind = Btn.PRIMARY, big = true, enabled = !working)
            s.nobody -> Text("Use your recovery code. Without one, start over with this phone.", color = look.ink2)
            else -> Text(
                (if (s.approveAt.isEmpty()) "Open Netspline on a device that is already signed in." else "Open ${serverName(s.server)} in a browser on another device, or Netspline where you’re already signed in.") + " It asks about this phone.",
                color = look.ink2,
            )
        }
        if (d == null && s.email.isNotEmpty()) Text("Signed in as ${s.email}", style = Type.mBold)
        if (d == null && !s.retry && !s.nobody) Box(Modifier.fillMaxWidth().heightIn(min = 72.dp), contentAlignment = Alignment.Center) { if (problem == null || working) CircularProgressIndicator(color = look.accent) }
        Trouble(problem)
        // with the digits up there is one thing to do
        if (d == null) {
            if (s.nobody) {
                Button("Use my recovery code", onCode, kind = Btn.PRIMARY, big = true, enabled = !working)
                Button("I don’t have the code", { lost = true }, big = true, enabled = !working)
            } else Column(Modifier.outsetLines()) {
                Line("Scan a code", lead = { LeadIcon(Ic.scan) }, go = true, min = 54.dp, onClick = onScan)
                Hairline(Modifier.padding(start = 48.dp, end = 10.dp))
                Line("Type a code", lead = { LeadIcon(Ic.key) }, go = true, min = 54.dp, onClick = onCode)
                // the NAS is always there to ask, and refuses starting over
                if (s.approveAt.isEmpty()) {
                    Hairline(Modifier.padding(start = 48.dp, end = 10.dp))
                    Line("I don’t have any of my devices", lead = { LeadIcon(Ic.devices) }, go = true, min = 54.dp) { lost = true }
                }
            }
        }
        Button("Cancel", { run { g.account.cancelSignin() } }, kind = Btn.QUIET, big = true)
    }
    if (lost) Confirm("Start over with this phone?", "If you have your recovery code, use that instead. Starting over signs out every other device on this account. Their files stay where they are, and you can sign each one in again.", "Start over", { lost = false }) { run { g.account.startOver() } }
}

/**
 * Back in with the recovery code. A removal made after that code can be hidden from
 * this phone, so only the person can say whether every device on the list is theirs.
 */
@Composable
private fun CheckDevices(s: AccountState) {
    val ctx = LocalContext.current
    val g = ctx.graph
    val run = rememberRun()
    var removing by remember { mutableStateOf<AccountDevice?>(null) }
    var leaving by remember { mutableStateOf(false) }
    val others = s.devices.filter { !it.isThis }
    val one = others.size == 1
    Page(if (one) "Is this device still yours?" else "Are these devices all still yours?") {
        Text("This phone connects to ${if (one) "it" else "them"} after you say yes. Remove what you no longer have or don’t recognize.", color = look.ink2)
        Column(Modifier.fillMaxWidth().outsetLines()) {
            Lines(others, 58.dp) { d ->
                Line(
                    d.presence.name.ifBlank { "Name not known" }, note = kindWord(d.kind) + if (d.online) ", on now" else if (d.lastSeen > 0) ", last seen ${whenAt(ctx, d.lastSeen)}" else "", lead = { Tile(Ic.device(d.kind)) }, min = 72.dp,
                    end = if (d.runsAccount) null else ({ Button("Remove", { removing = d }, kind = Btn.DANGER, enabled = !run.busy) }),
                )
            }
        }
        if (s.recovery == Recovery.NONE) Text("Your recovery code no longer works. You can make a new one after this.")
        Trouble(run.error ?: s.alert?.replace('\'', '’'))
        Button(if (one) "Yes, it’s mine" else "Yes, all are mine", { run.go { g.account.confirmDevices(others.map { it.id }.toSet()) } }, kind = Btn.PRIMARY, big = true, busy = run.busy)
        Button("Sign out", { leaving = true }, kind = Btn.QUIET, big = true)
    }
    removing?.let { d -> Confirm("Remove ${d.name}?", removeWords(d), "Remove device", { removing = null }) { run.go { g.account.removeDevice(d.id) } } }
    if (leaving) SignOut(s) { leaving = false }
}

@Composable
private fun Page(title: String, onBack: (() -> Unit)? = null, content: @Composable ColumnScope.() -> Unit) = Column(Modifier.fillMaxSize().verticalScroll(rememberScrollState()), horizontalAlignment = Alignment.CenterHorizontally) {
    Row(Modifier.widthIn(max = 448.dp).fillMaxWidth().heightIn(min = 60.dp).padding(start = 14.dp), verticalAlignment = Alignment.CenterVertically) { if (onBack != null) IconBtn(Ic.back, "Back", onBack) }
    Column(Modifier.widthIn(max = 448.dp).fillMaxWidth().padding(horizontal = 24.dp).padding(bottom = 24.dp), verticalArrangement = Arrangement.spacedBy(16.dp)) {
        Text(title, Modifier.semantics { heading() }, style = Type.xxl.copy(fontSize = Type.xl.fontSize, lineHeight = Type.xl.lineHeight, lineBreak = LineBreak.Heading))
        content()
    }
}
