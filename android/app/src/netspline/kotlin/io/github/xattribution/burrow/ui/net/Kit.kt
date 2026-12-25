@file:OptIn(ExperimentalMaterial3Api::class, ExperimentalFoundationApi::class)

package io.github.xattribution.burrow.ui.net

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.interaction.collectIsFocusedAsState
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ColumnScope
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.RowScope
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.selection.toggleable
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Icon
import androidx.compose.material3.LocalContentColor
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.Text
import androidx.compose.material3.rememberModalBottomSheetState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.text.input.VisualTransformation
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.DpOffset
import androidx.compose.ui.unit.dp
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties

// ---- words ----

@Composable
fun Title(text: String, modifier: Modifier = Modifier) = Text(text, modifier.semantics { heading() }, style = Type.xxl)

@Composable
fun Head(text: String, modifier: Modifier = Modifier) = Text(text, modifier.semantics { heading() }, style = Type.mBold)

@Composable
fun Note(text: String, modifier: Modifier = Modifier, color: Color = look.ink2, lines: Int = Int.MAX_VALUE, align: TextAlign? = null) =
    Text(text, modifier, style = Type.s, color = color, maxLines = lines, overflow = TextOverflow.Ellipsis, textAlign = align)

/** What went wrong, right where it did. */
@Composable
fun Trouble(text: String?, modifier: Modifier = Modifier) {
    if (!text.isNullOrEmpty()) Text(text, modifier.semantics { liveRegion = LiveRegionMode.Polite }, style = Type.m, color = look.bad)
}

// ---- buttons ----

enum class Btn { PRIMARY, PLAIN, QUIET, DANGER, LINK }

@Composable
fun Button(
    text: String, onClick: () -> Unit, modifier: Modifier = Modifier, kind: Btn = Btn.PLAIN, icon: ImageVector? = null,
    /** The form's one action, across its whole width. */
    big: Boolean = false, enabled: Boolean = true, busy: Boolean = false,
) {
    val k = look
    val (fill, ink) = when (kind) {
        Btn.PRIMARY -> k.accent to k.onAccent
        Btn.PLAIN -> k.fill2 to k.ink
        Btn.QUIET -> k.fill to k.ink
        Btn.DANGER -> k.fill to k.bad
        Btn.LINK -> Color.Transparent to k.accentInk
    }
    Row(
        modifier.let { if (big) it.fillMaxWidth() else it }.alpha(if (enabled) 1f else .45f).clip(Round.full).background(fill)
            .clickable(enabled = enabled && !busy, role = Role.Button, onClick = onClick).heightIn(min = if (big) 52.dp else 44.dp).padding(horizontal = if (kind == Btn.LINK) 8.dp else 16.dp),
        horizontalArrangement = Arrangement.Center, verticalAlignment = Alignment.CenterVertically,
    ) {
        CompositionLocalProvider(LocalContentColor provides ink) {
            if (busy) CircularProgressIndicator(Modifier.size(18.dp), color = ink, strokeWidth = 2.dp)
            else if (icon != null) Icon(icon, null, Modifier.size(20.dp))
            if (busy || icon != null) Spacer(Modifier.width(7.dp))
            Text(text, style = if (big) Type.lBold else Type.mBold, maxLines = if (big) 2 else 1, overflow = TextOverflow.Ellipsis, textAlign = TextAlign.Center)
        }
    }
}

@Composable
fun IconBtn(icon: ImageVector, name: String, onClick: () -> Unit, modifier: Modifier = Modifier, filled: Boolean = false, tint: Color = LocalContentColor.current, enabled: Boolean = true) = Box(
    modifier.size(44.dp).alpha(if (enabled) 1f else .45f).clip(Round.full).background(if (filled) look.fill2 else Color.Transparent).clickable(enabled = enabled, role = Role.Button, onClick = onClick).semantics { contentDescription = name },
    contentAlignment = Alignment.Center,
) { Icon(icon, null, Modifier.size(22.dp), tint = tint) }

/** One of a few, all in view. The chosen one is a solid piece on the track. */
@Composable
fun <T> Segments(options: List<Pair<T, String>>, chosen: T, onChoose: (T) -> Unit, modifier: Modifier = Modifier, stretch: Boolean = true, icons: ((T) -> ImageVector)? = null) {
    val k = look
    Row(modifier.let { if (stretch) it.fillMaxWidth() else it }.clip(Round.full).background(k.fill2).padding(3.dp)) {
        for ((v, label) in options) {
            val on = v == chosen
            Box(
                Modifier.let { if (stretch) it.weight(1f, fill = true) else it }.clip(Round.full).background(if (on) k.thumb else Color.Transparent).selectable(on, role = Role.RadioButton) { onChoose(v) }
                    .heightIn(min = 40.dp).padding(horizontal = if (icons != null) 11.dp else if (stretch) 4.dp else 13.dp).semantics { if (icons != null) contentDescription = label },
                contentAlignment = Alignment.Center,
            ) {
                if (icons != null) Icon(icons(v), null, Modifier.size(20.dp), tint = if (on) k.ink else k.ink2)
                else Text(label, style = Type.sBold, color = if (on) k.ink else k.ink2, maxLines = 1)
            }
        }
    }
}

@Composable
fun Toggle(on: Boolean, name: String, enabled: Boolean = true, onChange: (Boolean) -> Unit) = Box(
    Modifier.toggleable(on, enabled = enabled, role = Role.Switch, onValueChange = onChange).semantics { contentDescription = name }.heightIn(min = 44.dp),
    contentAlignment = Alignment.Center,
) { Switch(on, enabled) }

@Composable
private fun Switch(on: Boolean, enabled: Boolean) = Box(Modifier.alpha(if (enabled) 1f else .5f).size(52.dp, 32.dp).clip(Round.full).background(if (on) look.accent else look.off).padding(3.dp), contentAlignment = if (on) Alignment.CenterEnd else Alignment.CenterStart) {
    Box(Modifier.size(26.dp).clip(Round.full).background(Color.White))
}

/** A line that is a switch as a whole. */
@Composable
fun ToggleRow(label: String, on: Boolean, note: String? = null, onChange: (Boolean) -> Unit) = Row(
    Modifier.fillMaxWidth().toggleable(on, role = Role.Switch, onValueChange = onChange).heightIn(min = 60.dp).padding(vertical = 8.dp),
    verticalAlignment = Alignment.CenterVertically,
) {
    Column(Modifier.weight(1f).padding(end = 12.dp)) { Text(label); if (note != null) Note(note) }
    Switch(on, true)
}

// ---- fields ----

@Composable
fun Label(text: String) = Text(text, Modifier.padding(bottom = 6.dp), style = Type.sBold)

@Composable
fun Field(
    value: String, onChange: (String) -> Unit, modifier: Modifier = Modifier,
    label: String? = null, name: String? = label, example: String = "", error: String? = null, /** Under the field, in the place an error takes; "" only holds that place. */ below: String? = null, icon: ImageVector? = null, secret: Boolean = false, enabled: Boolean = true, lines: Int = 1,
    style: TextStyle = Type.l, center: Boolean = false, keyboard: KeyboardOptions = KeyboardOptions.Default, actions: KeyboardActions = KeyboardActions.Default, pill: Boolean = false, fill: Color = look.field, end: (@Composable () -> Unit)? = null,
) {
    val k = look
    val touch = remember { MutableInteractionSource() }
    val focused by touch.collectIsFocusedAsState()
    val shape = if (pill) Round.full else Round.fill
    Column(modifier) {
        if (label != null) Label(label)
        BasicTextField(
            value, onChange, enabled = enabled, singleLine = lines == 1, minLines = lines, interactionSource = touch,
            textStyle = style.copy(color = k.ink, textAlign = if (center) TextAlign.Center else TextAlign.Start), cursorBrush = SolidColor(k.accentInk),
            keyboardOptions = if (secret) keyboard.copy(keyboardType = KeyboardType.Password) else keyboard, keyboardActions = actions,
            visualTransformation = if (secret) PasswordVisualTransformation() else VisualTransformation.None,
            modifier = Modifier.fillMaxWidth().semantics { if (name != null) contentDescription = name },
            decorationBox = { inner ->
                Row(
                    Modifier.clip(shape).background(if (focused) k.surface else fill).border(if (focused || error != null) 2.dp else 1.dp, if (error != null) k.bad else if (focused) k.accentInk else k.fieldLine, shape)
                        .heightIn(min = 46.dp).padding(start = if (pill) 16.dp else 15.dp, end = if (end != null) 2.dp else 15.dp).padding(vertical = if (lines > 1) 11.dp else 0.dp),
                    verticalAlignment = if (lines > 1) Alignment.Top else Alignment.CenterVertically,
                ) {
                    if (icon != null) { Icon(icon, null, Modifier.size(20.dp), tint = k.ink2); Spacer(Modifier.width(12.dp)) }
                    Box(Modifier.weight(1f), contentAlignment = if (center) Alignment.Center else Alignment.CenterStart) {
                        if (value.isEmpty() && example.isNotEmpty()) Text(example, style = style, color = k.ink2, maxLines = lines, overflow = TextOverflow.Ellipsis)
                        inner()
                    }
                    end?.invoke()
                }
            },
        )
        if (error == null && below != null) Note(below, Modifier.padding(top = 6.dp))
        if (error != null) Text(error, Modifier.padding(top = 6.dp).semantics { liveRegion = LiveRegionMode.Polite }, style = Type.s, color = k.bad)
    }
}

@Composable
fun Search(value: String, onChange: (String) -> Unit, example: String, modifier: Modifier = Modifier) = Field(
    value, onChange, modifier, name = example, example = example, icon = Ic.search, pill = true, fill = if (LocalRoom.current.rail) look.surface else look.field, style = Type.l.copy(fontSize = Type.m.fontSize),
    end = if (value.isEmpty()) null else ({ IconBtn(Ic.x, "Clear the search", { onChange("") }, tint = look.ink2) }),
)

/** A field that opens its choices: what is chosen, and a caret. */
@Composable
fun <T> Select(options: List<Pair<T, String>>, chosen: T, name: String, modifier: Modifier = Modifier, onChoose: (T) -> Unit) {
    val k = look
    val menu = rememberMenu()
    Box(modifier) {
        Row(
            Modifier.fillMaxWidth().clip(Round.full).background(k.field).border(1.dp, k.fieldLine, Round.full).clickable(role = Role.DropdownList) { menu.open = true }.heightIn(min = 42.dp).padding(start = 14.dp, end = 10.dp).semantics { contentDescription = name },
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Text(options.firstOrNull { it.first == chosen }?.second.orEmpty(), Modifier.weight(1f), maxLines = 1, overflow = TextOverflow.Ellipsis)
            Icon(Ic.down, null, Modifier.size(18.dp), tint = k.ink2)
        }
        Menu(menu) { options.forEach { (v, l) -> Item(l, icon = null, on = v == chosen) { onChoose(v) } } }
    }
}

// ---- menus ----

class MenuState { var open by mutableStateOf(false) }

@Composable
fun rememberMenu() = remember { MenuState() }

class MenuScope(private val col: ColumnScope, private val sheet: Boolean, private val close: () -> Unit) {
    @Composable
    fun Item(text: String, icon: ImageVector?, on: Boolean = false, danger: Boolean = false, onClick: () -> Unit) {
        val ink = if (danger) look.bad else look.ink
        Row(
            Modifier.fillMaxWidth().clickable(role = Role.Button) { close(); onClick() }.heightIn(min = if (sheet) 52.dp else 46.dp).padding(horizontal = if (sheet) 22.dp else 16.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            if (icon != null) { Icon(icon, null, Modifier.size(22.dp), tint = if (danger) ink else look.ink2); Spacer(Modifier.width(18.dp)) }
            Text(text, Modifier.weight(1f, fill = sheet), color = ink)
            if (on) { Spacer(Modifier.width(18.dp)); Icon(Ic.check, "Chosen", Modifier.size(20.dp), tint = look.accentInk) }
        }
    }

    @Composable
    fun Rule() = Hairline(Modifier.padding(horizontal = 20.dp, vertical = 6.dp))
}

/** Choices: from the bottom edge on a phone, at the button where there is room. */
@Composable
fun Menu(state: MenuState, content: @Composable MenuScope.() -> Unit) {
    if (LocalRoom.current.rail) DropdownMenu(state.open, { state.open = false }, offset = DpOffset(0.dp, 6.dp), containerColor = if (look.dark) look.fill else look.surface, border = BorderStroke(1.dp, if (look.dark) look.fieldLine else look.rule), shape = Round.fill, modifier = Modifier.widthIn(min = 200.dp)) { MenuScope(this, false) { state.open = false }.content() }
    else if (state.open) ModalBottomSheet({ state.open = false }, sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true), dragHandle = null, containerColor = look.surface, contentColor = look.ink, shape = Round.notice.copy(bottomStart = androidx.compose.foundation.shape.CornerSize(0.dp), bottomEnd = androidx.compose.foundation.shape.CornerSize(0.dp))) {
        Column(Modifier.padding(vertical = 10.dp).navigationBarsPadding()) { MenuScope(this, true) { state.open = false }.content() }
    }
}

// ---- lists ----

@Composable
fun Hairline(modifier: Modifier = Modifier) = Box(modifier.fillMaxWidth().height(1.dp).background(look.rule))

/** A line of a list. All of it opens what it is about. */
@Composable
fun Line(
    label: String, modifier: Modifier = Modifier, note: String? = null, lead: (@Composable () -> Unit)? = null, end: (@Composable RowScope.() -> Unit)? = null, value: String? = null,
    go: Boolean = false, dim: Boolean = false, danger: Boolean = false, chosen: Boolean = false, min: Dp = 60.dp, lines: Int = 2, onLongClick: (() -> Unit)? = null, onClick: (() -> Unit)? = null,
) {
    val k = look
    Row(
        modifier.fillMaxWidth().clip(Round.fill).background(if (chosen) k.fill2 else Color.Transparent)
            .let { if (onClick != null) it.combinedClickable(role = Role.Button, onClick = onClick, onLongClick = onLongClick) else it }
            .heightIn(min = min).padding(horizontal = 10.dp, vertical = 8.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        if (lead != null) { lead(); Spacer(Modifier.width(14.dp)) }
        Column(Modifier.weight(1f)) {
            Text(label, color = if (danger) k.bad else if (dim) k.ink2 else k.ink, maxLines = lines, overflow = TextOverflow.Ellipsis)
            if (!note.isNullOrEmpty()) Note(note, lines = 2)
        }
        if (value != null) Note(value, Modifier.padding(start = 12.dp).widthIn(max = 200.dp), align = TextAlign.End)
        if (end != null) { Spacer(Modifier.width(10.dp)); end() }
        if (go) Icon(Ic.chevron, null, Modifier.padding(start = 8.dp).size(20.dp), tint = k.ink2)
    }
}

/** Lines with hairlines between them, their text on the sheet's edge. [inset]: where the hairlines begin. */
@Composable
fun <T> Lines(items: List<T>, inset: Dp = 0.dp, line: @Composable (T) -> Unit) = Column {
    items.forEachIndexed { i, x ->
        if (i > 0) Hairline(Modifier.padding(start = 10.dp + inset, end = 10.dp))
        line(x)
    }
}

/** A fact and its value. */
@Composable
fun Fact(label: String, value: String) = Row(Modifier.fillMaxWidth().heightIn(min = 48.dp).padding(horizontal = 10.dp, vertical = 8.dp), verticalAlignment = Alignment.CenterVertically) {
    Text(label, Modifier.padding(end = 16.dp))
    Text(value, Modifier.weight(1f), color = look.ink2, textAlign = TextAlign.End)
}

/** An icon on a soft square, as devices and links have it. */
@Composable
fun Tile(icon: ImageVector, size: Dp = 44.dp, dim: Boolean = false) = Box(Modifier.size(size).clip(Round.fill).background(look.fill), contentAlignment = Alignment.Center) {
    Icon(icon, null, Modifier.size(size * .55f), tint = if (dim) look.ink2 else look.ink)
}

@Composable
fun LeadIcon(icon: ImageVector, tint: Color = look.ink2) = Icon(icon, null, Modifier.size(24.dp), tint = tint)

@Composable
fun FolderIcon(size: Dp, dim: Boolean = false) {
    val k = look
    val v = remember(k) { folderVector(k) }
    Icon(v, null, Modifier.size(size).alpha(if (dim) .6f else 1f), tint = Color.Unspecified)
}

/** Nothing there, or it couldn't be read: said once, with what helps. */
@Composable
fun Empty(title: String, body: String? = null, action: String? = null, icon: ImageVector? = null, onAction: () -> Unit = {}) = Column(
    Modifier.fillMaxWidth().padding(horizontal = 24.dp, vertical = 56.dp), horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(8.dp),
) {
    if (icon != null) Icon(icon, null, Modifier.size(40.dp), tint = look.ink2)
    Text(title, style = Type.xl, textAlign = TextAlign.Center, modifier = Modifier.semantics { heading() })
    if (body != null) Text(body, color = look.ink2, textAlign = TextAlign.Center, modifier = Modifier.widthIn(max = 380.dp))
    if (action != null) Button(action, onAction, Modifier.padding(top = 8.dp), kind = Btn.PRIMARY)
}

/** The shape of lines that are still being read. */
@Composable
fun Ghosts(n: Int, pic: Dp = 36.dp, height: Dp = 60.dp) = Column {
    repeat(n.coerceIn(1, 12)) { i ->
        Row(Modifier.fillMaxWidth().height(height).padding(horizontal = 10.dp), verticalAlignment = Alignment.CenterVertically) {
            Box(Modifier.size(pic).clip(Round.small).background(look.fill))
            Column(Modifier.padding(start = 14.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                Box(Modifier.fillMaxWidth(listOf(.52f, .38f, .6f, .45f)[i % 4]).height(11.dp).clip(Round.full).background(look.fill))
                Box(Modifier.fillMaxWidth(.22f).height(9.dp).clip(Round.full).background(look.fill))
            }
        }
    }
}

@Composable
fun Bar(part: Float?, modifier: Modifier = Modifier) = Box(modifier.fillMaxWidth().height(6.dp).clip(Round.full).background(look.fill2)) {
    if (part != null && part > 0f) Box(Modifier.fillMaxWidth(part.coerceIn(0f, 1f)).fillMaxHeight().clip(Round.full).background(look.accent))
}

// ---- dialogs: a name, or a yes or no ----

@Composable
fun Ask(title: String, onClose: () -> Unit, content: @Composable ColumnScope.() -> Unit) = Dialog(onClose, DialogProperties(usePlatformDefaultWidth = false)) { // sizes itself: a field in it never comes to rest under Robolectric otherwise
    Column(Modifier.padding(horizontal = 20.dp).imePadding().widthIn(max = 420.dp).fillMaxWidth().clip(Round.sheet).background(look.surface).padding(24.dp), verticalArrangement = Arrangement.spacedBy(14.dp)) {
        CompositionLocalProvider(LocalContentColor provides look.ink) {
            Text(title, style = Type.xl, modifier = Modifier.semantics { heading() })
            content()
        }
    }
}

@Composable
fun Answers(content: @Composable RowScope.() -> Unit) = Row(Modifier.fillMaxWidth().padding(top = 6.dp), horizontalArrangement = Arrangement.spacedBy(8.dp, Alignment.End), verticalAlignment = Alignment.CenterVertically, content = content)

@Composable
fun Confirm(title: String, text: String?, action: String, onClose: () -> Unit, danger: Boolean = true, onYes: () -> Unit) = Ask(title, onClose) {
    if (text != null) Text(text)
    Answers {
        Button("Cancel", onClose, kind = Btn.QUIET)
        Button(action, { onClose(); onYes() }, kind = if (danger) Btn.DANGER else Btn.PRIMARY)
    }
}

/** Asks for a name. [onSave] says what went wrong, or null. */
@Composable
fun NameAsk(title: String, action: String, was: String = "", onClose: () -> Unit, onSave: suspend (String) -> String?) {
    var name by remember { mutableStateOf(was) }
    var error by remember { mutableStateOf<String?>(null) }
    val run = rememberRun()
    val save = { if (name.isNotBlank()) run.go { error = onSave(name.trim()); if (error == null) onClose() } }
    Ask(title, onClose) {
        Field(name, { name = it; error = null }, name = "Name", example = "Name", error = error, below = "", modifier = Modifier.then(remembersFocus()), actions = KeyboardActions(onDone = { save() }))
        Answers {
            Button("Cancel", onClose, kind = Btn.QUIET)
            Button(action, save, kind = Btn.PRIMARY, enabled = name.isNotBlank() && name.trim() != was, busy = run.busy)
        }
    }
}
