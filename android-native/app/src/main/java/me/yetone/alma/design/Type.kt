// Typography. iOS text styles at the default Dynamic Type size (Large),
// in sp so Android's font scale applies the way Dynamic Type does. Inter
// stands in for SF Pro (same metrics class, and freely licensed); SF's
// per-size tracking is carried over.

package me.yetone.alma.design

import androidx.compose.runtime.getValue
import androidx.compose.runtime.setValue
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.Font
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.LineHeightStyle
import androidx.compose.ui.unit.TextUnit
import androidx.compose.ui.unit.em
import androidx.compose.ui.unit.sp
import me.yetone.alma.R
import me.yetone.alma.support.Defaults
import me.yetone.alma.support.sharedStateOf

/**
 * Text in the phone's own font instead of the bundled Inter (Discord: jym):
 * a skin's font (MiSans, OPPO Sans, one the user picked) for Latin and CJK
 * alike. SF's tracking is Inter's to carry, so the system font sets with
 * none.
 */
object SystemFont {
    const val KEY = "text.systemFont"
    // Unit tests have no app context to read it from: Inter there.
    var on by sharedStateOf(runCatching { Defaults.bool(KEY) }.getOrDefault(false))
        private set

    fun set(v: Boolean) { on = v; Defaults.set(KEY, v) }
}

// The bundled Inter files carry SF Pro's vertical metrics: ascender 1950
// (hhea and OS/2 typo; Inter ships 1984), descender -494 as both. With
// Inter's own, every line laid out a pixel taller than SwiftUI's at 3x and
// its baseline 0.25pt lower, which piled up down a transcript.
private val InterFace = FontFamily(
    Font(R.font.inter_regular, FontWeight.Normal),
    Font(R.font.inter_italic, FontWeight.Normal, FontStyle.Italic),
    Font(R.font.inter_medium, FontWeight.Medium),
    Font(R.font.inter_semibold, FontWeight.SemiBold),
    Font(R.font.inter_bold, FontWeight.Bold),
)

/** The text face: Inter, or the phone's own with [SystemFont] on. */
val Inter: FontFamily get() = if (SystemFont.on) FontFamily.Default else InterFace

/** Code: SF Mono's role. JetBrains Mono (Nerd Font build) also covers glyphs. */
/**
 * SF Mono advances 0.618em, JetBrains Mono 0.6em: measured 9.89pt vs 9.52dp a
 * column at 16, so code ran ~4% narrower and long lines drifted. The tracking
 * closes it for every size.
 */
val MonoTracking = 0.02.em

val Mono = FontFamily(
    Font(R.font.jetbrainsmononerdfontmono_regular, FontWeight.Normal),
    Font(R.font.jetbrainsmononerdfontmono_bold, FontWeight.Bold),
)

private val tight = LineHeightStyle(LineHeightStyle.Alignment.Center, LineHeightStyle.Trim.None)

/** SF tracking at a point size (Apple's published table), as em. */
private fun tracking(size: Int): TextUnit = when {
    size <= 11 -> 0.06f / 11
    size == 12 -> 0f
    // Inter at 13 sets ~2% wider than SF Text, which moved footers' line
    // breaks. Fitted to four iOS footer lines (Settings, Color Scheme):
    // -0.13..-0.16pt a glyph; -0.135 keeps both footers breaking where iOS
    // does (-0.12..-0.15 does). 15 and 17 measure within 1% as they are.
    size == 13 -> -0.135f / 13
    size == 14 -> -0.15f / 14
    size == 15 -> -0.23f / 15
    size == 16 -> -0.31f / 16
    size == 17 -> -0.43f / 17
    size == 18 -> -0.44f / 18
    size == 19 -> -0.45f / 19
    size == 20 -> -0.45f / 20
    size == 22 -> -0.26f / 22
    size == 28 -> 0.38f / 28
    size == 34 -> 0.40f / 34
    else -> 0f
}.em

/**
 * The line height SwiftUI's `Text` actually lays out: SF Pro's natural
 * ascender+descender (≈1.193em), not the Dynamic Type "leading" table —
 * measured on the iOS 26 simulator, a body+subheadline list row is 63.5pt.
 */
private fun leading(size: Int): Float = size * 1.193f

/** `Font.system(size:weight:)`. */
fun sysFont(size: Int, weight: FontWeight = FontWeight.Normal, mono: Boolean = false, system: Boolean = SystemFont.on) = TextStyle(
    fontFamily = if (mono) Mono else if (system) FontFamily.Default else InterFace,
    fontSize = size.sp,
    lineHeight = leading(size).sp,
    letterSpacing = if (mono) MonoTracking else if (system) 0.em else tracking(size),
    fontWeight = weight,
    lineHeightStyle = tight,
)

/**
 * A Dynamic Type text style. A one-line `Text` is as tall as the font
 * (≈1.193em, as [sysFont]), but wrapped lines step by the style's leading
 * from Apple's table — measured on iOS 26: footnote 18pt apart, body 22,
 * subheadline 20. `Font.system(size:)` has no leading, so [sysFont] keeps
 * the natural pitch. Trimming the first line's top and the last line's
 * bottom leaves one line at the font's own height.
 */
private fun textStyle(size: Int, leading: Int, weight: FontWeight = FontWeight.Normal, system: Boolean = SystemFont.on) =
    sysFont(size, weight, system = system).copy(
        lineHeight = maxOf(leading.toFloat(), leading(size)).sp,
        lineHeightStyle = LineHeightStyle(LineHeightStyle.Alignment.Center, LineHeightStyle.Trim.Both),
    )

private class TextStyles(system: Boolean) {
    val largeTitle = textStyle(34, 41, system = system)
    val title = textStyle(28, 34, system = system)
    val title2 = textStyle(22, 28, system = system)
    val title3 = textStyle(20, 25, system = system)
    val headline = textStyle(17, 22, FontWeight.SemiBold, system)
    val body = textStyle(17, 22, system = system)
    val callout = textStyle(16, 21, system = system)
    val subheadline = textStyle(15, 20, system = system)
    val footnote = textStyle(13, 18, system = system)
    val caption = textStyle(12, 16, system = system)
    val caption2 = textStyle(11, 13, system = system)
}

/** SwiftUI's text styles (`Font.body`, `.headline`, …), in the face [SystemFont] picks. */
object IosFont {
    private val bundled by lazy { TextStyles(false) }
    private val system by lazy { TextStyles(true) }
    private val s: TextStyles get() = if (SystemFont.on) system else bundled

    val largeTitle: TextStyle get() = s.largeTitle
    val title: TextStyle get() = s.title
    val title2: TextStyle get() = s.title2
    val title3: TextStyle get() = s.title3
    val headline: TextStyle get() = s.headline
    val body: TextStyle get() = s.body
    val callout: TextStyle get() = s.callout
    val subheadline: TextStyle get() = s.subheadline
    val footnote: TextStyle get() = s.footnote
    val caption: TextStyle get() = s.caption
    val caption2: TextStyle get() = s.caption2

    /** Theme `Font.message` / `Font.code`. */
    val message: TextStyle get() = body
    // SF Mono 16 sets lines 19.33pt apart (measured: 11 source lines over 580px at 3x).
    val code = sysFont(16, mono = true).copy(lineHeight = 19.33.sp)
}

fun TextStyle.weight(w: FontWeight) = copy(fontWeight = w)
val TextStyle.semibold get() = weight(FontWeight.SemiBold)
val TextStyle.medium get() = weight(FontWeight.Medium)
val TextStyle.bold get() = weight(FontWeight.Bold)
val TextStyle.monospaced get() = copy(fontFamily = Mono, letterSpacing = MonoTracking)
val TextStyle.italic get() = copy(fontStyle = FontStyle.Italic)
/** Digits of one width, for a number that changes in place. */
val TextStyle.tabular get() = copy(fontFeatureSettings = "tnum")

/** Lines [lh] apart, each line box whole (no trim) — the hand-measured pitches. */
fun TextStyle.pitch(lh: TextUnit) = copy(lineHeight = lh, lineHeightStyle = tight)

/**
 * SF's tracking belongs to SF: on iOS a CJK run falls back to PingFang at its
 * full advance. Here the style's letterSpacing reached the fallback CJK glyphs
 * too, so at 17 (-0.43pt a glyph) Chinese characters ran into each other in
 * text mixed with English (X: @Oxidane1). Latin keeps its tracking; CJK
 * characters and their punctuation get none, as on iOS.
 */
fun AnnotatedString.untrackedCjk(): AnnotatedString {
    val runs = CjkRuns.of(text)
    if (runs.isEmpty()) return this
    return AnnotatedString.Builder(this).apply {
        for (r in runs) addStyle(SpanStyle(letterSpacing = 0.em), r.first, r.last + 1)
    }.toAnnotatedString()
}

object CjkRuns {
    /** The char ranges of [text] set in a CJK face: Han, kana, Hangul,
     *  Bopomofo, CJK and fullwidth punctuation. */
    fun of(text: String): List<IntRange> {
        val out = ArrayList<IntRange>(0)
        var start = -1
        var i = 0
        while (i < text.length) {
            val cp = text.codePointAt(i)
            val n = Character.charCount(cp)
            if (isCjk(cp)) {
                if (start < 0) start = i
            } else if (start >= 0) {
                out.add(start until i)
                start = -1
            }
            i += n
        }
        if (start >= 0) out.add(start until text.length)
        return out
    }

    fun isCjk(cp: Int): Boolean {
        if (cp < 0x1100) return false
        if (cp in 0x3000..0x30FF || cp in 0xFF00..0xFFEF || cp in 0xFE30..0xFE4F) return true
        return when (Character.UnicodeScript.of(cp)) {
            Character.UnicodeScript.HAN, Character.UnicodeScript.HIRAGANA, Character.UnicodeScript.KATAKANA,
            Character.UnicodeScript.HANGUL, Character.UnicodeScript.BOPOMOFO -> true
            else -> false
        }
    }
}
