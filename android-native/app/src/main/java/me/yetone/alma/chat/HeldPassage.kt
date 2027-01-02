package me.yetone.alma.chat

import android.view.MotionEvent
import android.view.View
import android.view.ViewGroup
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Rect
import androidx.compose.ui.node.RootForTest
import androidx.compose.ui.semantics.SemanticsActions
import androidx.compose.ui.semantics.SemanticsNode
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.semantics.getOrNull
import androidx.compose.ui.text.TextLayoutResult
import java.lang.ref.WeakReference

/**
 * The paragraph a hold landed on, so Select Text opens with it already
 * selected: what you held is mostly what you want, and picking it out of
 * the whole message again was the long way round (X: @heyiwei5). iOS's
 * HeldPassage.
 *
 * Which words were under the finger is read from what the screen says to a
 * screen reader, and only once Select Text is chosen: no row keeps track of
 * anything for it. Main thread only.
 */
object HeldPassage {
    /** The lifted message of an open menu: the same words as the chat's, in other places. */
    const val LIFTED = "liftedMessage"

    /** How far from any words a hold still means them. */
    private const val REACH_DP = 24f

    /** Words on screen, and their place in the window. */
    class Seen(val frame: Rect, val text: String, val layout: TextLayoutResult? = null)

    private var window = WeakReference<View>(null)
    private var down = Offset.Zero
    private var held: Offset? = null
    /** For the sheet about to open, the likeliest first. */
    private var found = emptyList<String>()

    /** Every touch of the window [root] passes here first. */
    fun touched(ev: MotionEvent, root: View) {
        if (ev.actionMasked != MotionEvent.ACTION_DOWN) return
        down = Offset(ev.x, ev.y)
        if (window.get() !== root) window = WeakReference(root)
    }

    /** The finger that is down has held long enough for a message's menu. */
    fun hold() { held = down }

    /** Select Text was chosen in that menu: finds what was held. */
    fun find() {
        found = emptyList()
        val at = held ?: return
        held = null
        val root = window.get() ?: return
        found = nearest(seen(root), at, REACH_DP * root.resources.displayMetrics.density)
    }

    /** The held passage in the sheet's text, asked for once. */
    fun take(shown: String): IntRange? {
        val all = found
        found = emptyList()
        return all.firstNotNullOfOrNull { range(it, shown) }
    }

    // MARK: Finding

    private fun seen(root: View): List<Seen> {
        val out = ArrayList<Seen>()
        fun node(n: SemanticsNode) {
            val said = n.config
            if (said.getOrNull(SemanticsProperties.TestTag) == LIFTED) return
            val text = said.getOrNull(SemanticsProperties.Text)?.joinToString("\n") { it.text }
            if (!text.isNullOrBlank()) {
                val laid = ArrayList<TextLayoutResult>(1)
                said.getOrNull(SemanticsActions.GetTextLayoutResult)?.action?.invoke(laid)
                out += Seen(n.boundsInWindow, text, laid.firstOrNull())
            }
            n.children.forEach(::node)
        }
        fun view(v: View) {
            if (!v.isShown) return
            if (v is RootForTest) runCatching { node(v.semanticsOwner.unmergedRootSemanticsNode) }
            if (v is ViewGroup) for (i in 0 until v.childCount) view(v.getChildAt(i))
        }
        view(root)
        return out
    }

    /** The passages under [at] and next to it. What lies within a larger
     *  one says more than that: the smaller comes first. */
    internal fun nearest(seen: List<Seen>, at: Offset, reach: Float): List<String> {
        fun off(f: Rect) = maxOf(f.top - at.y, at.y - f.bottom, 0f)
        return seen
            // A short line ends with its words: to the right of it counts.
            .filter { it.frame.height > 0f && off(it.frame) <= reach && it.frame.left - reach <= at.x }
            .sortedWith(compareBy({ off(it.frame) }, { it.frame.height }))
            .take(6)
            .map { passage(it, at) }
            .filter { it.isNotBlank() }
    }

    /** Words with a line of their own in [one], where the finger was. Code
     *  and a table's row come whole. */
    internal fun passage(one: Seen, at: Offset): String {
        val laid = one.layout ?: return one.text
        val all = laid.layoutInput.text.text
        if ('\n' !in all) return all
        val i = laid.getOffsetForPosition(Offset(at.x - one.frame.left, (at.y - one.frame.top).coerceIn(0f, laid.size.height - 1f)))
        return line(all, i)
    }

    /** The line [i] is on; from an empty one, the line before it. */
    internal fun line(all: String, i: Int): String {
        var end = i.coerceIn(0, all.length)
        while (true) {
            val from = all.lastIndexOf('\n', end - 1) + 1
            val until = all.indexOf('\n', end).let { if (it < 0) all.length else it }
            val line = all.substring(from, until)
            if (line.isNotBlank() || from == 0) return line.trim()
            end = from - 1
        }
    }

    /**
     * Where [passage] is in [shown], going by the letters alone: lines that
     * wrap in the source are one paragraph in the chat and several here. A
     * passage with a paragraph to itself comes before the same words within
     * another.
     */
    internal fun range(passage: String, shown: String): IntRange? {
        val (needle, _) = letters(passage)
        val (hay, at) = letters(shown)
        if (needle.isEmpty()) return null
        var first: IntRange? = null
        var i = hay.indexOf(needle)
        while (i >= 0) {
            val r = at[i]..at[i + needle.length - 1]
            if (first == null) first = r
            if (stands(r, shown)) return r
            i = hay.indexOf(needle, i + 1)
        }
        return first
    }

    /** Nothing but a list's or a quote's marker before it on its line, and nothing after. */
    private fun stands(r: IntRange, shown: String): Boolean {
        val from = shown.lastIndexOf('\n', r.first - 1) + 1
        val until = shown.indexOf('\n', r.last).let { if (it < 0) shown.length else it }
        return shown.substring(r.last + 1, until).isBlank() &&
            shown.substring(from, r.first).all { it.isWhitespace() || it.isDigit() || it in "-*+•>.)[]x#|" }
    }

    /** [text] without its spaces, and where each letter was. */
    private fun letters(text: String): Pair<String, IntArray> {
        val out = StringBuilder(text.length)
        val at = IntArray(text.length)
        for (i in text.indices) {
            val c = text[i]
            // U+FFFC: the place of an icon; zero-width characters aren't whitespace to Kotlin.
            if (c.isWhitespace() || c == '\uFFFC' || c == '\uFEFF' || c in '\u200B'..'\u200D') continue
            at[out.length] = i
            out.append(c)
        }
        return out.toString() to at
    }
}
