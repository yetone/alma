package me.yetone.alma.support

import androidx.compose.runtime.getValue
import androidx.compose.runtime.setValue
import java.util.Locale

/**
 * The app's UI language — SwiftUI's `LocalizedStringKey`, done at render time.
 *
 * The app's strings are English literals, as on iOS, and the translations
 * are iOS's own: `assets/l10n/zh-Hans.strings` is a copy of
 * `ios-native/Alma/Resources/zh-Hans.lproj/Localizable.strings`, keyed by the
 * English text; `zh-Hans.android.strings` adds what only Android says. `ko.strings` and
 * `ko.android.strings` are the same in Korean.
 * Interpolated strings match the keys' `%@`/`%lld` slots ("3 chats" →
 * "%lld chats"), so call sites keep building their text with Kotlin
 * templates. `T` translates everything it draws, which covers the design
 * system's rows, headers, buttons and menus.
 */
object L10n {
    const val KEY = "appLanguage"
    const val SYSTEM = "system"
    const val EN = "en"
    const val ZH = "zh-Hans"
    const val KO = "ko"

    /** The picker's choice: [SYSTEM], [EN], [ZH] or [KO]. */
    var choice by sharedStateOf(runCatching { Defaults.string(KEY) }.getOrNull() ?: SYSTEM)
        private set

    fun set(v: String) {
        choice = v
        Defaults.set(KEY, if (v == SYSTEM) null else v)
    }

    /** The UI's language, "en", "zh" or "ko": the choice, or the system's ("ja", "fr"… read in English). */
    val lang: String get() = when (choice) {
        ZH -> "zh"
        EN -> "en"
        KO -> "ko"
        else -> Locale.getDefault().language
    }

    val chinese: Boolean get() = lang == "zh"
    val korean: Boolean get() = lang == "ko"

    /** `text` in the UI language; unchanged when English or untranslated. */
    fun tr(text: String): String {
        val words = when (lang) {
            "zh" -> zhWords
            "ko" -> koWords
            else -> return text
        }
        if (text.isEmpty() || !text.any { it in 'A'..'Z' || it in 'a'..'z' }) return text
        return words.tr(text)
    }

    /** A format string's translation, for `String.format` call sites. */
    fun format(key: String, vararg args: Any?): String = tr(String.format(key, *args))

    private val zhWords = Words("l10n/zh-Hans.strings", "l10n/zh-Hans.android.strings")
    private val koWords = Words("l10n/ko.strings", "l10n/ko.android.strings")

    private class Words(vararg files: String) {
        private val cache = HashMap<String, String>()
        private val table: Table by lazy {
            val t = Table()
            for (f in files) {
                runCatching { Platform.context.assets.open(f).use { t.load(it.readBytes().toString(Charsets.UTF_8)) } }
                    .onFailure { Log.app.error("l10n: couldn't read $f: ${it.message}") }
            }
            t
        }

        fun tr(text: String): String {
            cache[text]?.let { return it }
            val out = table.lookup(text) ?: text
            if (cache.size > 4096) cache.clear()
            cache[text] = out
            return out
        }
    }

    private val blockCommentRe = Regex("/\\*.*?\\*/", RegexOption.DOT_MATCHES_ALL)

    internal class Table {
        private val exact = HashMap<String, String>()
        private class Pattern(val rx: Regex, val value: String, val words: Int)
        private val patterns = ArrayList<Pattern>()

        fun load(src: String) {
            val body = src.replace(blockCommentRe, "")
            for (m in ENTRY.findAll(body)) add(unescape(m.groupValues[1]), unescape(m.groupValues[2]))
            // "Every %lld minutes" before "Every %@", which would take the minutes for its slot.
            patterns.sortByDescending { it.words }
        }

        fun add(key: String, value: String) {
            val k = norm(key)
            if (!SPEC.containsMatchIn(k)) { exact[k] = value; return }
            // A key that is mostly slots ("%@ · %@") would match anything.
            val words = SPEC.replace(k, "").count { it.isLetter() }
            if (words < 4) return
            val rx = StringBuilder("^")
            var last = 0
            var slot = 0
            val order = ArrayList<Int>()
            for (s in SPEC.findAll(k)) {
                rx.append(Regex.escape(k.substring(last, s.range.first)))
                rx.append("(.+?)")
                slot++
                order += s.groupValues[1].toIntOrNull() ?: slot
                last = s.range.last + 1
            }
            rx.append(Regex.escape(k.substring(last))).append("$")
            // The value's slots, positional ("%2$lld") or in order ("%@").
            var n = 0
            val v = SPEC.replace(value.replace("%%", "\u0000")) { s ->
                n++
                val idx = s.groupValues[1].toIntOrNull() ?: n
                "\u0001${idx}\u0002"
            }.replace("\u0000", "%")
            patterns += Pattern(Regex(rx.toString(), RegexOption.DOT_MATCHES_ALL), v, words)
        }

        fun lookup(text: String): String? {
            val k = norm(text)
            exact[k]?.let { return it }
            for (p in patterns) {
                val m = p.rx.matchEntire(k) ?: continue
                return SLOT.replace(p.value) { s -> m.groupValues.getOrNull(s.groupValues[1].toInt()) ?: "" }
            }
            return null
        }

        private fun norm(s: String) = s.replace('\u2019', '\'').replace('\u2018', '\'')

        companion object {
            private val ENTRY = Regex("\"((?:[^\"\\\\]|\\\\.)*)\"\\s*=\\s*\"((?:[^\"\\\\]|\\\\.)*)\"\\s*;")
            private val SPEC = Regex("%(?:(\\d+)\\$)?(?:lld|ld|lu|d|@|s|\\.?\\d*f)")
            private val SLOT = Regex("\u0001(\\d+)\u0002")

            private fun unescape(s: String): String {
                if ('\\' !in s) return s
                val b = StringBuilder()
                var i = 0
                while (i < s.length) {
                    val c = s[i]
                    if (c == '\\' && i + 1 < s.length) {
                        when (val e = s[i + 1]) {
                            'n' -> b.append('\n'); 't' -> b.append('\t')
                            else -> b.append(e)
                        }
                        i += 2
                    } else { b.append(c); i++ }
                }
                return b.toString()
            }
        }
    }
}
