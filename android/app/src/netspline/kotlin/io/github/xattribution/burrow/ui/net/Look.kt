package io.github.xattribution.burrow.ui.net

import android.content.Context
import androidx.activity.compose.LocalActivity
import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.LocalContentColor
import androidx.compose.material3.LocalTextStyle
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Shapes
import androidx.compose.material3.Typography
import androidx.compose.material3.darkColorScheme
import androidx.compose.material3.lightColorScheme
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.SideEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.StrokeJoin
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.graphics.vector.addPathNodes
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalView
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.Font
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.em
import androidx.compose.ui.unit.sp
import androidx.core.view.WindowCompat
import io.github.xattribution.burrow.R

/** The colors of web/app/tokens.css, under the same names: every hue has one job, and yellow is folders. */
class Look(
    val dark: Boolean,
    val page: Color, val surface: Color, val fill: Color, val fill2: Color, val field: Color, val fieldLine: Color,
    val ink: Color, val ink2: Color, val rule: Color, val accent: Color, val accentInk: Color, val folder: Color, val folder2: Color,
    val ok: Color, val warn: Color, val bad: Color,
    /** The chosen part of a segmented control. */
    val thumb: Color,
    val google: Color, val googleInk: Color, val googleLine: Color?,
) {
    val onAccent = Color.White
    /** A switch that is off. */
    val off = Color(0xFF878F9D)
}

private val Light = Look(
    false, page = Color(0xFFEFF1F5), surface = Color(0xFFFFFFFF), fill = Color(0xFFF2F4F7), fill2 = Color(0xFFE1E5EC), field = Color(0xFFEAEEF5), fieldLine = Color(0xFFCCD3DF),
    ink = Color(0xFF252932), ink2 = Color(0xFF5A616E), rule = Color(0xFFE4E7ED), accent = Color(0xFF4A73BB), accentInk = Color(0xFF3161B1), folder = Color(0xFFFFDC82), folder2 = Color(0xFFF5C860),
    ok = Color(0xFF2C7A45), warn = Color(0xFFB04F1C), bad = Color(0xFFBF3B35), thumb = Color(0xFFFFFFFF), google = Color(0xFFF2F2F2), googleInk = Color(0xFF1F1F1F), googleLine = null,
)
private val Dark = Look(
    true, page = Color(0xFF16181C), surface = Color(0xFF212429), fill = Color(0xFF2A2E35), fill2 = Color(0xFF3A3F49), field = Color(0xFF2B2F37), fieldLine = Color(0xFF4A505C),
    ink = Color(0xFFE6E8EC), ink2 = Color(0xFFA6ADB9), rule = Color(0xFF30343C), accent = Color(0xFF4A73BB), accentInk = Color(0xFF9CBCF4), folder = Color(0xFFFBE09A), folder2 = Color(0xFFEBC674),
    ok = Color(0xFF7CC793), warn = Color(0xFFF0935F), bad = Color(0xFFF08A84), thumb = Color(0xFF596070), google = Color(0xFF131314), googleInk = Color(0xFFE3E3E3), googleLine = Color(0xFF8E918F),
)

val LocalLook = staticCompositionLocalOf { Light }
val look: Look @Composable get() = LocalLook.current

/** The app's own type, the same as in the browser. License: FONT-LICENSE.txt beside this source set. */
val Nunito = FontFamily(Font(R.font.nunito_sans_regular, FontWeight.Normal), Font(R.font.nunito_sans_medium, FontWeight.Medium), Font(R.font.nunito_sans_bold, FontWeight.SemiBold))

object Type {
    private fun t(size: Int, line: Double, w: FontWeight = FontWeight.Normal, space: Double = 0.0) = TextStyle(fontFamily = Nunito, fontSize = size.sp, lineHeight = (size * line).sp, fontWeight = w, letterSpacing = space.em)
    val s = t(13, 1.45)
    val sBold = t(13, 1.45, FontWeight.SemiBold)
    val m = t(15, 1.45)
    val mBold = t(15, 1.45, FontWeight.SemiBold)
    val l = t(17, 1.4)
    val lBold = t(17, 1.4, FontWeight.SemiBold)
    val xl = t(22, 1.25, FontWeight.SemiBold)
    val xxl = t(28, 1.2, FontWeight.SemiBold, -0.01)
    val mono = TextStyle(fontFamily = FontFamily.Monospace, fontSize = 15.sp, lineHeight = 22.sp)
}

object Round {
    val sheet = RoundedCornerShape(24.dp)
    val notice = RoundedCornerShape(20.dp)
    val fill = RoundedCornerShape(12.dp)
    val small = RoundedCornerShape(8.dp)
    val full = CircleShape
}

/** Light, dark or as the phone is. */
enum class Appearance(val label: String) { SYSTEM("Same as system"), LIGHT("Light"), DARK("Dark");
    companion object {
        private fun prefs(ctx: Context) = ctx.getSharedPreferences("look", Context.MODE_PRIVATE)
        private var now by mutableStateOf<Appearance?>(null)
        fun of(ctx: Context): Appearance = now ?: (entries.firstOrNull { it.name == prefs(ctx).getString("appearance", null) } ?: SYSTEM)
        fun set(ctx: Context, a: Appearance) {
            prefs(ctx).edit().putString("appearance", a.name).apply()
            now = a
        }
        /** Another run of the app reads it afresh; tests share one process. */
        fun forget() { now = null }
    }
}

@Composable
fun NetTheme(content: @Composable () -> Unit) {
    val ctx = LocalContext.current
    val dark = when (Appearance.of(ctx)) { Appearance.LIGHT -> false; Appearance.DARK -> true; else -> isSystemInDarkTheme() }
    val k = if (dark) Dark else Light
    val view = LocalView.current
    val activity = LocalActivity.current
    if (!view.isInEditMode) SideEffect {
        activity?.window?.let { w -> WindowCompat.getInsetsController(w, view).apply { isAppearanceLightStatusBars = !dark; isAppearanceLightNavigationBars = !dark } }
    }
    // the few system pieces used as they are (the share sheet, a date picker) take the same colors
    val scheme = remember(dark) {
        // text buttons take the accent as text, so where that is another color than the filled one it is the one that can be read
        val primary = if (dark) k.accentInk else k.accent
        (if (dark) darkColorScheme() else lightColorScheme()).copy(
            primary = primary, onPrimary = if (dark) Color(0xFF1B1D21) else Color.White, primaryContainer = k.fill2, onPrimaryContainer = k.ink,
            secondary = k.ink2, onSecondary = k.surface, secondaryContainer = k.fill2, onSecondaryContainer = k.ink, tertiary = k.ink2, tertiaryContainer = k.fill2, onTertiaryContainer = k.ink,
            background = k.surface, onBackground = k.ink, surface = k.surface, onSurface = k.ink, surfaceVariant = k.fill, onSurfaceVariant = k.ink2, surfaceTint = Color.Transparent,
            surfaceBright = k.surface, surfaceDim = k.page, surfaceContainerLowest = k.surface, surfaceContainerLow = k.surface, surfaceContainer = k.surface, surfaceContainerHigh = k.surface, surfaceContainerHighest = k.field,
            outline = k.fieldLine, outlineVariant = k.fieldLine, error = k.bad, onError = if (dark) Color(0xFF1B1D21) else Color.White,
        )
    }
    MaterialTheme(colorScheme = scheme, shapes = Shapes(Round.small, Round.small, Round.fill, Round.notice, Round.sheet), typography = typography) {
        CompositionLocalProvider(LocalLook provides k, LocalContentColor provides k.ink, LocalTextStyle provides Type.m, content = content)
    }
}

private val typography = Typography(
    displayLarge = Type.xxl, displayMedium = Type.xxl, displaySmall = Type.xxl, headlineLarge = Type.xxl, headlineMedium = Type.xxl, headlineSmall = Type.xl,
    titleLarge = Type.xl, titleMedium = Type.mBold, titleSmall = Type.mBold, bodyLarge = Type.m, bodyMedium = Type.m, bodySmall = Type.s, labelLarge = Type.mBold, labelMedium = Type.sBold, labelSmall = Type.sBold,
)

// ---- icons: the set of web/app/util.js, 24 px, 1.75 px lines ----

private fun line(name: String, d: String) = ImageVector.Builder(name, 24.dp, 24.dp, 24f, 24f).addPath(addPathNodes(d), stroke = SolidColor(Color.Black), strokeLineWidth = 1.75f, strokeLineCap = StrokeCap.Round, strokeLineJoin = StrokeJoin.Round).build()
private fun solid(name: String, d: String) = ImageVector.Builder(name, 24.dp, 24.dp, 24f, 24f).addPath(addPathNodes(d), fill = SolidColor(Color.Black)).build()

object Ic {
    val files = line("files", "M3.5 17V7A1.5 1.5 0 0 1 5 5.5h4l2 2h8A1.5 1.5 0 0 1 20.5 9v8a1.5 1.5 0 0 1-1.5 1.5H5A1.5 1.5 0 0 1 3.5 17z")
    val menu = line("menu", "M4.5 7h15M4.5 12h15M4.5 17h15")
    val look = line("look", "M12 20.5a8.5 8.5 0 1 0 0-17 8.5 8.5 0 0 0 0 17zM12 3.5v17M15 5v14M18 7.5v9")
    val swap = line("swap", "M7.5 4.5v15M4 16l3.5 3.5L11 16M16.5 19.5v-15M13 8l3.5-3.5L20 8")
    val bell = line("bell", "M6.5 16.5V11a5.5 5.5 0 0 1 11 0v5.5l1.5 1.5H5zM10 20.5h4")
    val clock = line("clock", "M12 20.5a8.5 8.5 0 1 0 0-17 8.5 8.5 0 0 0 0 17zM12 7.5V12l3 2")
    val person = line("person", "M12 11.5A3.75 3.75 0 1 0 12 4a3.75 3.75 0 0 0 0 7.5zM5 20c.4-3.6 3.2-5.5 7-5.5s6.6 1.9 7 5.5")
    val star = line("star", "M12 4l2.5 5.1 5.5.8-4 3.9.95 5.6L12 16.7l-4.95 2.7L8 13.8 4 9.9l5.5-.8z")
    val inbox = line("inbox", "M4 13.5l2.3-7.4A1.5 1.5 0 0 1 7.7 5h8.6a1.5 1.5 0 0 1 1.4 1.1l2.3 7.4V18a1.5 1.5 0 0 1-1.5 1.5h-13A1.5 1.5 0 0 1 4 18zM4 13.5h4.5a3.5 3.5 0 0 0 7 0H20")
    val server = line("server", "M5.5 4.5h13A1.5 1.5 0 0 1 20 6v3.5a1.5 1.5 0 0 1-1.5 1.5h-13A1.5 1.5 0 0 1 4 9.5V6a1.5 1.5 0 0 1 1.5-1.5zM5.5 13h13a1.5 1.5 0 0 1 1.5 1.5V18a1.5 1.5 0 0 1-1.5 1.5h-13A1.5 1.5 0 0 1 4 18v-3.5A1.5 1.5 0 0 1 5.5 13zM7.5 7.75h.01M7.5 16.25h.01")
    val shield = line("shield", "M12 3.5l7 2.8v5.2c0 4.3-2.9 7.5-7 9-4.1-1.5-7-4.7-7-9V6.3z")
    val chart = line("chart", "M5 19.5V13M10 19.5V5M15 19.5V9.5M20 19.5V15")
    val pause = line("pause", "M9 6v12M15 6v12")
    val play = line("play", "M8.5 5.5l9.5 6.5-9.5 6.5z")
    val file = line("file", "M7 3.5h6.5L18.5 8.5V19a1.5 1.5 0 0 1-1.5 1.5H7A1.5 1.5 0 0 1 5.5 19V5A1.5 1.5 0 0 1 7 3.5zM13.5 3.5v5h5")
    val image = line("image", "M5.5 4.5h13a1.5 1.5 0 0 1 1.5 1.5v12a1.5 1.5 0 0 1-1.5 1.5h-13A1.5 1.5 0 0 1 4 18V6a1.5 1.5 0 0 1 1.5-1.5zM4 16l4.5-4.5 4 4 2.5-2.5 5 4.5M15.2 9h.01")
    val video = line("video", "M4.5 6h10A1.5 1.5 0 0 1 16 7.5v9a1.5 1.5 0 0 1-1.5 1.5h-10A1.5 1.5 0 0 1 3 16.5v-9A1.5 1.5 0 0 1 4.5 6zM16 10.5l5-2.5v8l-5-2.5")
    val audio = line("audio", "M9 17.5V6l10-2v11.5M9 17.5a2.5 2.5 0 1 1-5 0 2.5 2.5 0 0 1 5 0zM19 15.5a2.5 2.5 0 1 1-5 0 2.5 2.5 0 0 1 5 0z")
    val doc = line("doc", "M7 3.5h6.5L18.5 8.5V19a1.5 1.5 0 0 1-1.5 1.5H7A1.5 1.5 0 0 1 5.5 19V5A1.5 1.5 0 0 1 7 3.5zM13.5 3.5v5h5M9 12.5h6M9 16h4")
    val archive = line("archive", "M4 5h16v4H4zM5.5 9v9A1.5 1.5 0 0 0 7 19.5h10a1.5 1.5 0 0 0 1.5-1.5V9M10 12.5h4")
    val code = line("code", "M8.5 7.5L4 12l4.5 4.5M15.5 7.5L20 12l-4.5 4.5")
    val solid3 = line("solid3", "M12 3.5l7.5 4.25v8.5L12 20.5l-7.5-4.25v-8.5zM4.5 7.75L12 12l7.5-4.25M12 12v8.5")
    val search = line("search", "M10.75 17a6.25 6.25 0 1 0 0-12.5 6.25 6.25 0 0 0 0 12.5zM15.3 15.3L20 20")
    val link = line("link", "M10 14.2a4 4 0 0 0 5.7 0l3-3a4 4 0 0 0-5.7-5.7l-1 1M14 9.8a4 4 0 0 0-5.7 0l-3 3A4 4 0 0 0 11 18.5l1-1")
    val devices = line("devices", "M4.5 5h12A1.5 1.5 0 0 1 18 6.5V9M12 16H4.5A1.5 1.5 0 0 1 3 14.5v-8A1.5 1.5 0 0 1 4.5 5M7 19.5h5M16.5 11.5h3A1.5 1.5 0 0 1 21 13v5.5a1.5 1.5 0 0 1-1.5 1.5h-3a1.5 1.5 0 0 1-1.5-1.5V13a1.5 1.5 0 0 1 1.5-1.5z")
    val key = line("key", "M8 19.5a4 4 0 1 0 0-8 4 4 0 0 0 0 8zM10.9 12.6L19.5 4M15.5 8l3 3")
    val gear = line("gear", "M12 15.2a3.2 3.2 0 1 0 0-6.4 3.2 3.2 0 0 0 0 6.4zM10.3 3.5h3.4l.5 2.4 1.7 1 2.3-.8 1.7 2.9-1.8 1.6v2l1.8 1.6-1.7 2.9-2.3-.8-1.7 1-.5 2.4h-3.4l-.5-2.4-1.7-1-2.3.8-1.7-2.9 1.8-1.6v-2L4.1 9l1.7-2.9 2.3.8 1.7-1z")
    val chevron = line("chevron", "M9.5 6l6 6-6 6")
    val back = line("back", "M14.5 6l-6 6 6 6")
    val up = line("up", "M12 19V5.5M6.5 11L12 5.5l5.5 5.5")
    val down = line("down", "M6 9.5l6 6 6-6")
    val x = line("x", "M6.5 6.5l11 11M17.5 6.5l-11 11")
    val check = line("check", "M5 12.5l4.5 4.5L19 7.5")
    val download = line("download", "M12 4v11M7.5 10.5L12 15l4.5-4.5M5 19.5h14")
    val upload = line("upload", "M12 15V4M7.5 8.5L12 4l4.5 4.5M5 19.5h14")
    val copy = line("copy", "M10 8.5h8.5A1.5 1.5 0 0 1 20 10v8.5a1.5 1.5 0 0 1-1.5 1.5H10a1.5 1.5 0 0 1-1.5-1.5V10A1.5 1.5 0 0 1 10 8.5zM5.5 15.5A1.5 1.5 0 0 1 4 14V5.5A1.5 1.5 0 0 1 5.5 4H14a1.5 1.5 0 0 1 1.5 1.5")
    val trash = line("trash", "M4.5 7h15M9.5 7V5A1.5 1.5 0 0 1 11 3.5h2A1.5 1.5 0 0 1 14.5 5v2M6.5 7l.8 12a1.5 1.5 0 0 0 1.5 1.5h6.4a1.5 1.5 0 0 0 1.5-1.5l.8-12M10.3 11v5.5M13.7 11v5.5")
    val edit = line("edit", "M4.5 19.5l.8-3.8L16 5l3 3L8.3 18.7zM13.5 7.5l3 3")
    val move = line("move", "M3.5 17V7A1.5 1.5 0 0 1 5 5.5h4l2 2h8A1.5 1.5 0 0 1 20.5 9v8a1.5 1.5 0 0 1-1.5 1.5H5A1.5 1.5 0 0 1 3.5 17zM9 13h6M12.5 10.5L15 13l-2.5 2.5")
    val plus = line("plus", "M12 5v14M5 12h14")
    val newfolder = line("newfolder", "M3.5 17V7A1.5 1.5 0 0 1 5 5.5h4l2 2h8A1.5 1.5 0 0 1 20.5 9v8a1.5 1.5 0 0 1-1.5 1.5H5A1.5 1.5 0 0 1 3.5 17zM12 10.5v5M9.5 13h5")
    val more = solid("more", "M12 7.5a1.6 1.6 0 1 0 0-3.2 1.6 1.6 0 0 0 0 3.2zM12 13.6a1.6 1.6 0 1 0 0-3.2 1.6 1.6 0 0 0 0 3.2zM12 19.7a1.6 1.6 0 1 0 0-3.2 1.6 1.6 0 0 0 0 3.2z")
    val list = line("list", "M8.5 6.5H20M8.5 12H20M8.5 17.5H20M4.5 6.5h.01M4.5 12h.01M4.5 17.5h.01")
    val grid = line("grid", "M5 4.5h4.5V9H5zM14.5 4.5H19V9h-4.5zM5 14.5h4.5V19H5zM14.5 14.5H19V19h-4.5z")
    val help = line("help", "M12 20.5a8.5 8.5 0 1 0 0-17 8.5 8.5 0 0 0 0 17zM9.6 9.7a2.4 2.4 0 1 1 3.4 2.2c-.7.3-1 .8-1 1.6M12 16.4h.01")
    val sort = line("sort", "M8 5v14M4.5 15.5L8 19l3.5-3.5M16 19V5M12.5 8.5L16 5l3.5 3.5")
    val lock = line("lock", "M7 10.5h10A1.5 1.5 0 0 1 18.5 12v6.5A1.5 1.5 0 0 1 17 20H7a1.5 1.5 0 0 1-1.5-1.5V12A1.5 1.5 0 0 1 7 10.5zM8.5 10.5V7.5a3.5 3.5 0 0 1 7 0v3")
    val warn = line("warn", "M12 4.5l8.5 15h-17zM12 10.5v4M12 17h.01")
    val open = line("open", "M13.5 4.5h6v6M19.5 4.5L11 13M17.5 13.5V18a1.5 1.5 0 0 1-1.5 1.5H6A1.5 1.5 0 0 1 4.5 18V8A1.5 1.5 0 0 1 6 6.5h4.5")
    val retry = line("retry", "M19 5v4.5h-4.5M19 9.5A7.5 7.5 0 1 0 19.5 13")
    val restore = line("restore", "M5 5v4.5h4.5M5 9.5A7.5 7.5 0 1 1 4.5 13")
    val desk = line("desk", "M5 4.5h14A1.5 1.5 0 0 1 20.5 6v8.5A1.5 1.5 0 0 1 19 16H5a1.5 1.5 0 0 1-1.5-1.5V6A1.5 1.5 0 0 1 5 4.5zM12 16v3.5M8.5 19.5h7")
    val laptop = line("laptop", "M6.5 5.5h11A1.5 1.5 0 0 1 19 7v8.5H5V7a1.5 1.5 0 0 1 1.5-1.5zM2.5 18.5h19")
    val phone = line("phone", "M8.5 3.5h7A1.5 1.5 0 0 1 17 5v14a1.5 1.5 0 0 1-1.5 1.5h-7A1.5 1.5 0 0 1 7 19V5a1.5 1.5 0 0 1 1.5-1.5zM10.8 17.7h2.4")
    val nas = line("nas", "M6 3.5h12A1.5 1.5 0 0 1 19.5 5v14a1.5 1.5 0 0 1-1.5 1.5H6A1.5 1.5 0 0 1 4.5 19V5A1.5 1.5 0 0 1 6 3.5zM8.5 7v7M12 7v7M15.5 7v7M8.5 17.3h.01")
    val drive = line("drive", "M4.5 13.5h15V18a1.5 1.5 0 0 1-1.5 1.5H6A1.5 1.5 0 0 1 4.5 18zM4.5 13.5l2.2-8h10.6l2.2 8M16.2 16.5h.01")
    val globe = line("globe", "M12 20.5a8.5 8.5 0 1 0 0-17 8.5 8.5 0 0 0 0 17zM3.5 12h17M12 3.5c5 5 5 12 0 17M12 3.5c-5 5-5 12 0 17")
    val send = line("send", "M20 4.5L10.5 14M20 4.5l-6 15.5-3.5-6L4.5 10.5z")
    val scan = line("scan", "M4.5 8.5v-2a2 2 0 0 1 2-2h2M15.5 4.5h2a2 2 0 0 1 2 2v2M19.5 15.5v2a2 2 0 0 1-2 2h-2M8.5 19.5h-2a2 2 0 0 1-2-2v-2M8 12h8")
    internal const val FOLDER_BACK = "M2.5 6.7c0-1.2.9-2.1 2.1-2.1h4c.6 0 1.1.2 1.5.6l1.5 1.5h7.8c1.2 0 2.1.9 2.1 2.1V14h-19z"
    internal const val FOLDER_FRONT = "M2.5 10.5c0-1.1.8-1.9 1.9-1.9h15.2c1.1 0 1.9.8 1.9 1.9v6.8c0 1.2-.9 2.1-2.1 2.1H4.6c-1.2 0-2.1-.9-2.1-2.1z"

    fun device(kind: String) = when (kind) { "mac" -> laptop; "nas" -> nas; "android", "ios" -> phone; "web" -> globe; else -> desk }
    fun kind(kind: String) = when (kind) { "image" -> image; "video" -> video; "audio" -> audio; "doc" -> doc; "archive" -> archive; "code" -> code; "3d" -> solid3; else -> file }
}

fun folderVector(k: Look) = ImageVector.Builder("folder", 24.dp, 24.dp, 24f, 24f)
    .addPath(addPathNodes(Ic.FOLDER_BACK), fill = SolidColor(k.folder2)).addPath(addPathNodes(Ic.FOLDER_FRONT), fill = SolidColor(k.folder)).build()
