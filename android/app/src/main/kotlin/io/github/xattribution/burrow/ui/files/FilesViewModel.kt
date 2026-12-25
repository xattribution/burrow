package io.github.xattribution.burrow.ui.files

import androidx.lifecycle.ViewModel
import androidx.lifecycle.viewModelScope
import io.github.xattribution.burrow.core.Entry
import io.github.xattribution.burrow.core.Listing
import io.github.xattribution.burrow.core.SearchResult
import io.github.xattribution.burrow.data.BurrowFs
import io.github.xattribution.burrow.data.NoPhoneAccessException
import io.github.xattribution.burrow.data.PlaceFs
import io.github.xattribution.burrow.ui.common.Load
import io.github.xattribution.burrow.ui.common.friendly
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.launch

/**
 * One folder pane's state. Opening a folder never blanks the screen: the folder
 * on screen stays until the next one has loaded, a folder seen before shows at
 * once from memory and is checked again behind the scenes, and going back up
 * returns to where the list was scrolled.
 */
class FilesViewModel(val fs: PlaceFs) : ViewModel() {
    private val burrow = fs as? BurrowFs

    /** The folder on screen. [listing] is null only before the first one has loaded. */
    data class Shown(val path: String = "", val listing: Listing? = null, val error: String? = null)

    private val _shown = MutableStateFlow(Shown())
    val shown: StateFlow<Shown> = _shown

    /** The folder being opened or reloaded, while that takes time; null when idle. */
    private val _loading = MutableStateFlow<String?>("")
    val loading: StateFlow<String?> = _loading

    /** True when the last move was into a folder, false when it was back up: which way the list slides. */
    var forward = true
        private set

    private val _path = MutableStateFlow("")
    val path: StateFlow<String> = _path
    private val _query = MutableStateFlow("")
    val query: StateFlow<String> = _query
    val searching = MutableStateFlow(false)
    private val _results = MutableStateFlow<Load<SearchResult>?>(null)
    val results: StateFlow<Load<SearchResult>?> = _results
    private val _favorites = MutableStateFlow<List<Entry>>(emptyList())
    val favorites: StateFlow<List<Entry>> = _favorites
    val grid = MutableStateFlow(false)

    /** The person chose between list and grid themselves: then no folder changes it. */
    var viewChosen = false
    val message = MutableStateFlow<String?>(null)

    /** The phone's storage was opened before Burrow had access to all files. */
    val needsAccess = MutableStateFlow(false)

    /** Paths picked for an action on several at once; empty when not selecting. */
    val picked = MutableStateFlow<Set<String>>(emptySet())

    /** Folders seen in this pane, newest last, so going back is instant. */
    private val seen = object : LinkedHashMap<String, Listing>(32, 0.75f, true) {
        override fun removeEldestEntry(eldest: MutableMap.MutableEntry<String, Listing>?) = size > 48
    }

    /** Where each folder's list was scrolled: first visible item and its offset. */
    private val scroll = HashMap<String, Pair<Int, Int>>()

    fun scrollOf(path: String): Pair<Int, Int> = scroll[path] ?: (0 to 0)

    fun keepScroll(path: String, index: Int, offset: Int) {
        scroll[path] = index to offset
    }

    /** What this pane last saw in [path], for the list that is sliding away. */
    fun seen(path: String): Listing? = synchronized(seen) { seen[path] }

    /** Something was added to [dir], or taken from it, outside this pane: forget what was seen, reload if it's on screen. */
    fun changed(dir: String) {
        synchronized(seen) { seen.remove(dir) }
        if (_shown.value.path == dir && _shown.value.listing != null) refresh()
    }

    fun pick(path: String) {
        picked.value = if (path in picked.value) picked.value - path else picked.value + path
    }

    private var loadJob: Job? = null
    private var searchJob: Job? = null

    init {
        load("", show = true)
    }

    fun open(p: String) {
        val from = _shown.value.path
        if (p == from && _shown.value.listing != null) return refresh()
        forward = p.length > from.length && (from.isEmpty() || p.startsWith("$from/"))
        // a folder opened afresh starts at its top; one returned to keeps its place
        if (forward) scroll.remove(p)
        val known = seen(p)
        if (known != null) show(p, known)
        load(p, show = known == null)
    }

    fun up(): Boolean {
        // still waiting for a folder to open: stay where we are
        if (_loading.value != null && _loading.value != _shown.value.path) {
            loadJob?.cancel()
            _loading.value = null
            return true
        }
        val p = _shown.value.path
        if (p.isEmpty()) return false
        open(p.substringBeforeLast('/', ""))
        return true
    }

    fun refresh() = load(_shown.value.path, show = true)

    private fun show(p: String, l: Listing) {
        if (p != _shown.value.path) picked.value = emptySet()
        else if (picked.value.isNotEmpty()) picked.value = picked.value intersect l.entries.map { it.path }.toSet()
        // folders of mostly photos open as a grid
        val media = l.entries.count { it.kind == "image" || it.kind == "video" }
        if (viewChosen) Unit
        else if (l.entries.isNotEmpty() && media * 2 > l.entries.size) grid.value = true
        else if (media == 0) grid.value = false
        _shown.value = Shown(p, l)
        _path.value = p
    }

    /** Reads [p]. With [show] the pane switches to it when it arrives; without, a folder already on screen is only brought up to date. */
    private fun load(p: String, show: Boolean) {
        loadJob?.cancel()
        _loading.value = p
        loadJob = viewModelScope.launch {
            try {
                needsAccess.value = false
                val l = fs.ls(p)
                synchronized(seen) { seen[p] = l }
                if (show || _shown.value.path == p) show(p, l)
                if (p.isEmpty() && burrow != null) _favorites.value = runCatching { burrow.conn.use { it.favorites() } }.getOrDefault(emptyList())
            } catch (e: Exception) {
                if (e is kotlinx.coroutines.CancellationException) throw e
                if (e is NoPhoneAccessException) needsAccess.value = true
                val now = _shown.value
                if (now.listing == null) {
                    // nothing to fall back to: the pane itself says what went wrong
                    _shown.value = Shown(p, null, friendly(e))
                    _path.value = p
                } else if (now.path == p) {
                    // it went away, or the connection did: what was on screen stays, with a note
                    message.value = friendly(e)
                } else {
                    message.value = "Can't open ${p.substringAfterLast('/')}: ${friendly(e)}"
                }
            }
            _loading.value = null
        }
    }

    fun search(q: String) {
        _query.value = q
        searchJob?.cancel()
        if (q.isBlank()) {
            _results.value = null
            return
        }
        searchJob = viewModelScope.launch {
            delay(250) // wait for typing to pause
            _results.value = Load.Loading
            _results.value = try {
                if (burrow != null) Load.Ready(burrow.conn.use { it.search(q.trim(), root = _path.value.ifEmpty { null }) })
                else Load.Ready(SearchResult(fs.find(_path.value, q.trim())))
            } catch (e: Exception) {
                if (e is kotlinx.coroutines.CancellationException) throw e
                Load.Failed(friendly(e))
            }
        }
    }

    fun stopSearch() {
        searching.value = false
        search("")
    }

    /** Runs an action, then reloads the folder; failures become a message. */
    fun act(done: String? = null, block: suspend (PlaceFs) -> Unit) {
        viewModelScope.launch {
            try {
                block(fs)
                if (done != null) message.value = done
            } catch (e: Exception) {
                if (e is kotlinx.coroutines.CancellationException) throw e
                message.value = friendly(e)
            }
            // what moved or went may sit in folders seen earlier
            synchronized(seen) { seen.clear() }
            refresh()
            if (_query.value.isNotBlank()) search(_query.value)
        }
    }
}
