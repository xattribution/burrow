package io.github.xattribution.burrow

import androidx.compose.ui.test.isRoot
import androidx.compose.ui.test.junit4.ComposeTestRule
import androidx.test.core.app.ApplicationProvider
import java.io.File

/** Leaves where everything on the screen is, so the wiki's pictures can point at it (internal/help/shoot.mjs). Only while recording. */
fun ComposeTestRule.places(file: String) {
    if (System.getProperty("roborazzi.test.record") != "true") return
    val nodes = org.json.JSONArray()
    fun add(n: androidx.compose.ui.semantics.SemanticsNode) {
        val r = n.boundsInRoot
        val at = n.positionOnScreen - n.positionInRoot // a sheet or dialog is a window of its own
        val p = androidx.compose.ui.semantics.SemanticsProperties.Text
        val lines = org.json.JSONArray() // the words themselves: a text's box is often wider
        val laid = mutableListOf<androidx.compose.ui.text.TextLayoutResult>()
        if (androidx.compose.ui.semantics.SemanticsActions.OnClick !in n.config) n.config.getOrElseNullable(androidx.compose.ui.semantics.SemanticsActions.GetTextLayoutResult) { null }?.action?.invoke(laid)
        for (l in laid) for (i in 0 until l.lineCount) lines.put(org.json.JSONArray(listOf(r.left + at.x + l.getLineLeft(i), r.top + at.y + l.getLineTop(i), l.getLineRight(i) - l.getLineLeft(i), l.getLineBottom(i) - l.getLineTop(i))))
        nodes.put(org.json.JSONObject().put("lines", lines).put("text", n.config.getOrElseNullable(p) { null }.orEmpty().joinToString(" ") { it.text })
            .put("desc", n.config.getOrElseNullable(androidx.compose.ui.semantics.SemanticsProperties.ContentDescription) { null }.orEmpty().joinToString(" "))
            .put("click", androidx.compose.ui.semantics.SemanticsActions.OnClick in n.config || androidx.compose.ui.semantics.SemanticsActions.SetText in n.config)
            .put("x", r.left + at.x).put("y", r.top + at.y).put("w", r.width).put("h", r.height))
        n.children.forEach(::add)
    }
    val roots = onAllNodes(isRoot()).fetchSemanticsNodes()
    (if (roots.size > 1) roots.takeLast(1) else roots).forEach(::add) // what is on top
    File(file).writeText(org.json.JSONObject().put("scale", ApplicationProvider.getApplicationContext<android.content.Context>().resources.displayMetrics.density.toDouble()).put("nodes", nodes).toString(1))
}
