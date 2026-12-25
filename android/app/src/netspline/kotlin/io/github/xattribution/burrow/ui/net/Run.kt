package io.github.xattribution.burrow.ui.net

import android.content.Context
import android.text.format.DateFormat
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.runtime.withFrameNanos
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.lifecycle.ViewModel
import androidx.lifecycle.viewModelScope
import androidx.lifecycle.viewmodel.compose.viewModel
import io.github.xattribution.burrow.core.ApiException
import io.github.xattribution.burrow.core.UnreachableException
import io.github.xattribution.burrow.ui.common.friendly
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.launch
import java.text.SimpleDateFormat
import java.util.Calendar
import java.util.Date
import java.util.Locale

/** One thing at a time, and what went wrong with it. */
class Run(private val scope: CoroutineScope) {
    var busy by mutableStateOf(false)
        private set
    var error by mutableStateOf<String?>(null)

    /** [who]: the device being asked, for when it doesn't answer. */
    fun go(who: String? = null, block: suspend () -> Unit) {
        if (busy) return
        busy = true
        error = null
        scope.launch {
            try {
                block()
            } catch (e: Exception) {
                if (e is CancellationException) throw e
                error = said(e, who)
            } finally {
                busy = false
            }
        }
    }
}

/** What was started goes on when its screen makes room for another one, a folder being chosen for example. */
class Runs : ViewModel()

@Composable
fun rememberRun(): Run {
    val scope = viewModel<Runs>().viewModelScope
    return remember { Run(scope) }
}

fun said(e: Throwable, who: String? = null): String = when {
    who != null && e is UnreachableException -> "$who didn’t answer."
    e is java.net.UnknownHostException -> "There is nothing at that address."
    e is java.net.ConnectException || e is java.net.NoRouteToHostException -> "Nothing answers at that address."
    e is java.net.SocketTimeoutException -> "It took too long to answer."
    e is ApiException && e.message.isNullOrEmpty() -> "That didn’t work (${e.status})."
    else -> friendly(e).replace('\'', '’')
}

/** The first field is ready to type in. */
@Composable
fun remembersFocus(): Modifier {
    val f = remember { FocusRequester() }
    LaunchedEffect(Unit) { withFrameNanos { }; runCatching { f.requestFocus() } }
    return Modifier.focusRequester(f)
}

// ---- numbers and times, in the words of the app in the browser ----

private fun grouped(n: Long) = String.format(Locale.US, "%,d", n)
fun plural(n: Long, one: String, many: String = one + "s") = "${grouped(n)} ${if (n == 1L) one else many}"
fun plural(n: Int, one: String, many: String = one + "s") = plural(n.toLong(), one, many)

fun size(n: Long): String {
    if (n < 1000) return plural(n, "byte")
    val u = listOf("KB", "MB", "GB", "TB", "PB")
    var v = n.toDouble()
    var i = -1
    do { v /= 1024; i++ } while (v >= 999.5 && i < u.size - 1)
    return String.format(Locale.US, if (v >= 99.5 || i == 0) "%.0f" else "%.1f", v) + " " + u[i]
}

private fun fmt(p: String, sec: Long) = SimpleDateFormat(p, Locale.US).format(Date(sec * 1000))
fun clock(ctx: Context, sec: Long) = fmt(if (DateFormat.is24HourFormat(ctx)) "H:mm" else "h:mm a", sec)

/** "today", "yesterday", "Dec 17", "Jun 19, 2025". */
fun day(sec: Long): String {
    val now = Calendar.getInstance()
    val then = Calendar.getInstance().apply { timeInMillis = sec * 1000 }
    fun same(a: Calendar, b: Calendar) = a.get(Calendar.YEAR) == b.get(Calendar.YEAR) && a.get(Calendar.DAY_OF_YEAR) == b.get(Calendar.DAY_OF_YEAR)
    if (same(now, then)) return "today"
    if (same(Calendar.getInstance().apply { add(Calendar.DAY_OF_YEAR, -1) }, then)) return "yesterday"
    return fmt(if (now.get(Calendar.YEAR) == then.get(Calendar.YEAR)) "MMM d" else "MMM d, yyyy", sec)
}
fun whenAt(ctx: Context, sec: Long) = "${day(sec)}, ${clock(ctx, sec)}"

/** In a list: the time for today, else the day. */
fun whenShort(ctx: Context, sec: Long) = if (sec <= 0) "" else if (day(sec) == "today") clock(ctx, sec) else day(sec).cap()

fun ago(ctx: Context, sec: Long): String {
    val s = System.currentTimeMillis() / 1000 - sec
    return when {
        s < 60 -> "Just now"
        s < 3600 -> plural(s / 60, "minute") + " ago"
        s < 6 * 3600 -> plural(s / 3600, "hour") + " ago"
        else -> whenAt(ctx, sec).cap()
    }
}
fun timeLeft(s: Long) = when {
    s <= 0 -> ""
    s < 60 -> "less than a minute left"
    s < 5400 -> "${plural(Math.round(s / 60.0), "minute")} left"
    s < 172800 -> "${plural(Math.round(s / 3600.0), "hour")} left"
    else -> "${plural(Math.round(s / 86400.0), "day")} left"
}

fun String.cap() = replaceFirstChar { it.uppercase() }
fun String.base() = substringAfterLast('/')
fun String.parent() = substringBeforeLast('/', "")
fun join(dir: String, name: String) = if (dir.isEmpty()) name else "$dir/$name"
