package io.github.xattribution.burrow.ui.account

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Button
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.material3.rememberModalBottomSheetState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import io.github.xattribution.burrow.core.Approved
import io.github.xattribution.burrow.core.PendingJoin
import io.github.xattribution.burrow.core.WrongDigitsException
import io.github.xattribution.burrow.core.kindName
import io.github.xattribution.burrow.core.transient
import io.github.xattribution.burrow.graph
import io.github.xattribution.burrow.ui.common.formatWhen
import io.github.xattribution.burrow.ui.common.friendly
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.launch

/**
 * A new device asks to join. Letting it in takes the six digits it shows, typed here,
 * so nobody in between can put a device of their own in its place.
 */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun JoinPrompt(j: PendingJoin, onClose: () -> Unit) {
    val g = LocalContext.current.graph
    val scope = rememberCoroutineScope()
    var opened by remember(j.id) { mutableStateOf(false) }
    var busy by remember(j.id) { mutableStateOf(false) }
    var over by remember(j.id) { mutableStateOf(false) }
    var digits by remember(j.id) { mutableStateOf("") }
    var error by remember(j.id) { mutableStateOf<String?>(null) }
    val focus = remember { FocusRequester() }
    val kind = kindName(j.kind)

    fun run(block: suspend () -> Unit) {
        if (busy) return
        busy = true
        error = null
        scope.launch {
            try {
                block()
            } catch (e: Exception) {
                if (e is CancellationException) throw e
                error = friendly(e)
                when {
                    transient(e) -> {} // the same digits can be sent again, also when they did arrive
                    e is WrongDigitsException -> digits = ""
                    else -> over = opened // this request can't be used any more
                }
            } finally {
                busy = false
            }
        }
    }
    ModalBottomSheet(onDismissRequest = onClose, sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true)) {
        Column(
            Modifier.fillMaxWidth().verticalScroll(rememberScrollState()).padding(horizontal = 24.dp).padding(bottom = 24.dp).navigationBarsPadding(),
            horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(16.dp),
        ) {
            when {
                over -> {
                    Heading("The $kind wasn't let in")
                    Problem(error)
                    Wide("Close", onClick = onClose)
                }
                !opened -> {
                    Heading("Let a new $kind in?")
                    Quiet("It asked ${formatWhen(j.created)}" + (if (j.ip.isEmpty()) "" else " from ${j.ip}") + ". It would see every folder your devices share.")
                    Problem(error)
                    if (busy) CircularProgressIndicator() else Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        OutlinedButton(onClick = { run { g.account.deny(j.id); onClose() } }, modifier = Modifier.weight(1f).heightIn(min = 52.dp)) { Text("Not mine") }
                        Button(onClick = { run { g.account.openJoin(j.id); opened = true } }, modifier = Modifier.weight(1f).heightIn(min = 52.dp)) { Text("It's mine") }
                    }
                }
                else -> {
                    Heading("Type the digits the new $kind shows")
                    OutlinedTextField(
                        digits, { v -> digits = v.filter(Char::isDigit).take(6); error = null }, singleLine = true, isError = error != null, enabled = !busy,
                        label = { Text("Six digits") },
                        supportingText = error?.let { { Text(it, Modifier.semantics { liveRegion = LiveRegionMode.Polite }) } },
                        textStyle = MaterialTheme.typography.headlineLarge.copy(textAlign = TextAlign.Center, letterSpacing = 6.sp, fontWeight = FontWeight.SemiBold, fontFeatureSettings = "tnum"),
                        keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.NumberPassword),
                        modifier = Modifier.fillMaxWidth().focusRequester(focus),
                    )
                    LaunchedEffect(Unit) { runCatching { focus.requestFocus() } }
                    Button(onClick = { run { g.account.approve(j.id, digits); onClose() } }, enabled = digits.length == 6 && !busy, modifier = Modifier.fillMaxWidth().heightIn(min = 52.dp)) {
                        if (busy) CircularProgressIndicator(Modifier.size(20.dp), strokeWidth = 2.dp) else Text("Let it in")
                    }
                }
            }
        }
    }
}

/**
 * The new device asks whether this one says "Approved" with the digits it shows, so
 * they stay up until this is closed on purpose.
 */
@Composable
fun ApprovedSheet(a: Approved, onClose: () -> Unit) = Sheet({}, hold = true) {
    Heading("Approved. Now tap Yes on the new device if it shows the same digits.")
    Digits(a.digits)
    Wide("Done", onClick = onClose)
}
