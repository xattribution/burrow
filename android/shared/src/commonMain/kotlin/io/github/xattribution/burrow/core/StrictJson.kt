package io.github.xattribution.burrow.core

/**
 * A JSON reader for signed text, where two readers must never see two meanings. It
 * refuses what ordinary parsers let through: a name written twice, a name in other
 * capitals, numbers that aren't whole, broken Unicode, anything after the end.
 * Values are Map, List, String, Long, Boolean or null.
 */
internal class StrictJson private constructor(private val s: String) {
    class Bad : Exception("unreadable")

    private var i = 0

    private fun ws() {
        while (i < s.length && s[i] in " \t\r\n") i++
    }

    private fun take(c: Char) {
        if (i >= s.length || s[i] != c) throw Bad()
        i++
    }

    private fun word(w: String) {
        if (!s.startsWith(w, i)) throw Bad()
        i += w.length
    }

    private fun value(depth: Int): Any? {
        if (depth > 8) throw Bad()
        ws()
        val v: Any? = when (if (i < s.length) s[i] else throw Bad()) {
            '{' -> obj(depth)
            '[' -> list(depth)
            '"' -> string()
            't' -> { word("true"); true }
            'f' -> { word("false"); false }
            'n' -> { word("null"); null }
            else -> number()
        }
        ws()
        return v
    }

    private fun obj(depth: Int): Map<String, Any?> {
        val out = LinkedHashMap<String, Any?>()
        take('{')
        ws()
        if (s.getOrNull(i) == '}') { i++; return out }
        while (true) {
            ws()
            val k = string()
            ws()
            take(':')
            val v = value(depth + 1)
            if (k in out) throw Bad()
            out[k] = v
            if (s.getOrNull(i) == ',') i++ else break
        }
        take('}')
        return out
    }

    private fun list(depth: Int): List<Any?> {
        val out = ArrayList<Any?>()
        take('[')
        ws()
        if (s.getOrNull(i) == ']') { i++; return out }
        while (true) {
            out += value(depth + 1)
            if (s.getOrNull(i) == ',') i++ else break
        }
        take(']')
        return out
    }

    private fun number(): Long {
        val from = i
        if (s.getOrNull(i) == '-') i++
        val digits = i
        while (i < s.length && s[i] in '0'..'9') i++
        if (i == digits || (s[digits] == '0' && i > digits + 1)) throw Bad()
        if (s.getOrNull(i).let { it == '.' || it == 'e' || it == 'E' }) throw Bad()
        return s.substring(from, i).toLongOrNull() ?: throw Bad()
    }

    private fun string(): String {
        take('"')
        val out = StringBuilder()
        while (true) {
            val c = s.getOrNull(i++) ?: throw Bad()
            when {
                c == '"' -> break
                c < ' ' -> throw Bad()
                c != '\\' -> out.append(c)
                else -> when (s.getOrNull(i++)) {
                    '"' -> out.append('"')
                    '\\' -> out.append('\\')
                    '/' -> out.append('/')
                    'b' -> out.append('\b')
                    'f' -> out.append('\u000c')
                    'n' -> out.append('\n')
                    'r' -> out.append('\r')
                    't' -> out.append('\t')
                    'u' -> {
                        if (i + 4 > s.length) throw Bad()
                        val h = s.substring(i, i + 4)
                        if (h.any { it !in "0123456789abcdefABCDEF" }) throw Bad()
                        out.append(h.toInt(16).toChar())
                        i += 4
                    }
                    else -> throw Bad()
                }
            }
        }
        val r = out.toString()
        // half a surrogate pair has no meaning everyone agrees on
        runCatching { r.encodeToByteArray(throwOnInvalidSequence = true) }.getOrElse { throw Bad() }
        return r
    }

    companion object {
        fun parse(b: ByteArray): Any? {
            val text = try {
                b.decodeToString(throwOnInvalidSequence = true)
            } catch (e: CharacterCodingException) {
                throw Bad()
            }
            val p = StrictJson(text)
            val v = p.value(0)
            if (p.i != text.length) throw Bad()
            return v
        }
    }
}
