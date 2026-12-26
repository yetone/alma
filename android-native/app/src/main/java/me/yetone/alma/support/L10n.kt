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
 * English text; `zh-Hans.android.strings` adds what only Android says.
 * Interpolated strings match the keys' `%@`/`%lld` slots ("3 chats" →
 * "%lld chats"), so call sites keep building their text with Kotlin
 * templates. `T` translates everything it draws, which covers the design
 * system's rows, headers, buttons and menus.
 *
 * Traditional Chinese has its own files (`zh-Hant.strings`,
 * `zh-Hant.android.strings`, in Taiwan's wording); a key they lack is read
 * from the Simplified ones. The Simplified Chinese written in the sources
 * (`if (zh) "…"`) goes through [zh], which reads `zh-Hant.inline.strings`.
 */
object L10n {
    const val KEY = "appLanguage"
    const val SYSTEM = "system"
    const val EN = "en"
    const val ZH = "zh-Hans"
    const val ZH_HANT = "zh-Hant"

    /** The picker's choice: [SYSTEM], [EN], [ZH] or [ZH_HANT]. */
    var choice by sharedStateOf(runCatching { Defaults.string(KEY) }.getOrNull() ?: SYSTEM)
        private set

    fun set(v: String) {
        choice = v
        Defaults.set(KEY, if (v == SYSTEM) null else v)
        cache.clear()
        cacheHant.clear()
        cacheInline.clear()
    }

    /** True while the UI is in Chinese — the choice, or a Chinese system language. */
    val chinese: Boolean get() = when (choice) {
        ZH, ZH_HANT -> true
        EN -> false
        else -> Locale.getDefault().language == "zh"
    }

    /** True while that Chinese is Traditional — the choice, or a system
     *  language written in it (Taiwan, Hong Kong, Macau). */
    val traditional: Boolean get() = when (choice) {
        ZH_HANT -> true
        ZH, EN -> false
        else -> isTraditional(Locale.getDefault())
    }

    /** `zh-Hant-*`, or a region that writes Traditional when no script is named. */
    internal fun isTraditional(l: Locale): Boolean = l.language == "zh" && when (l.script) {
        "Hant" -> true
        "" -> l.country == "TW" || l.country == "HK" || l.country == "MO"
        else -> false
    }

    /** The Chinese the UI is in, for dates and numbers. */
    val chineseLocale: Locale get() = if (traditional) Locale.TRADITIONAL_CHINESE else Locale.SIMPLIFIED_CHINESE

    /** `text` in the UI language; unchanged when English or untranslated. */
    fun tr(text: String): String {
        if (!chinese || text.isEmpty() || !text.any { it in 'A'..'Z' || it in 'a'..'z' }) return text
        val hant = traditional
        val memo = if (hant) cacheHant else cache
        memo[text]?.let { return it }
        val out = (if (hant) tableHant.lookup(text) else null) ?: table.lookup(text) ?: text
        if (memo.size > 4096) memo.clear()
        memo[text] = out
        return out
    }

    /**
     * Simplified Chinese written in the sources, in the Chinese the UI is in:
     * its Traditional form from `zh-Hant.inline.strings` (keyed by the
     * Simplified text, `%@` for an interpolated value), itself while the UI
     * is Simplified or the file has no such line.
     */
    fun zh(hans: String): String {
        if (hans.isEmpty() || !traditional) return hans
        cacheInline[hans]?.let { return it }
        val out = tableInline.lookup(hans) ?: hans
        if (cacheInline.size > 4096) cacheInline.clear()
        cacheInline[hans] = out
        return out
    }

    /** The Traditional Chinese of an English key, when the UI is in it and has one. */
    fun hant(english: String): String? = if (traditional) tableHant.lookup(english) else null

    /** A format string's translation, for `String.format` call sites. */
    fun format(key: String, vararg args: Any?): String = tr(String.format(key, *args))

    private val cache = HashMap<String, String>()
    private val cacheHant = HashMap<String, String>()
    private val cacheInline = HashMap<String, String>()
    private val table: Table by lazy { read("zh-Hans") }
    private val tableHant: Table by lazy { read("zh-Hant") }
    private val tableInline: Table by lazy {
        val t = Table()
        val f = "l10n/zh-Hant.inline.strings"
        // Its keys are whole strings of the app's own, so a short one
        // ("%@ 个") is no risk of matching someone's title.
        runCatching { Platform.context.assets.open(f).use { t.load(it.readBytes().toString(Charsets.UTF_8), minLetters = 1) } }
            .onFailure { runCatching { Log.app.error("l10n: couldn't read $f: ${it.message}") } }
        t
    }

    /** A table with nothing in it where there are no assets (a unit test's
     *  JVM); the log call is guarded because `android.util.Log` throws there. */
    private fun read(lang: String): Table {
        val t = Table()
        for (f in listOf("l10n/$lang.strings", "l10n/$lang.android.strings")) {
            runCatching { Platform.context.assets.open(f).use { t.load(it.readBytes().toString(Charsets.UTF_8)) } }
                .onFailure { runCatching { Log.app.error("l10n: couldn't read $f: ${it.message}") } }
        }
        return t
    }

    private val blockCommentRe = Regex("/\\*.*?\\*/", RegexOption.DOT_MATCHES_ALL)

    internal class Table {
        private val exact = HashMap<String, String>()
        private val patterns = ArrayList<Pair<Regex, String>>()

        fun load(src: String, minLetters: Int = 4) {
            val body = src.replace(blockCommentRe, "")
            for (m in ENTRY.findAll(body)) add(unescape(m.groupValues[1]), unescape(m.groupValues[2]), minLetters)
        }

        fun add(key: String, value: String, minLetters: Int = 4) {
            val k = norm(key)
            if (!SPEC.containsMatchIn(k)) { exact[k] = value; return }
            // A key that is mostly slots ("%@ · %@") would match anything.
            if (SPEC.replace(k, "").count { it.isLetter() } < minLetters) return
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
            patterns += Regex(rx.toString(), RegexOption.DOT_MATCHES_ALL) to v
        }

        fun lookup(text: String): String? {
            val k = norm(text)
            exact[k]?.let { return it }
            for ((rx, v) in patterns) {
                val m = rx.matchEntire(k) ?: continue
                return SLOT.replace(v) { s -> m.groupValues.getOrNull(s.groupValues[1].toInt()) ?: "" }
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
