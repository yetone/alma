// A chat filed under another (a Lead's, a fork, a routine's run you wrote in)
// hangs off it by a hairline, as an agent's helpers do in the Agents list:
// │ from under the chat above, ├ to each one under it, └ to the last.
// Mirrors iOS ChatNest.swift.

package me.yetone.alma.threads

import androidx.compose.runtime.Immutable
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.drawWithCache
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.StrokeJoin
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.LayoutDirection
import androidx.compose.ui.unit.dp
import me.yetone.alma.threads.ThreadGrouping.NestedThread
import kotlin.math.floor
import kotlin.math.roundToInt

/** The lines at the left of one chat, worked out from the rows over and
 *  under it. */
@Immutable
internal data class ChatNest(
    /** Steps in from the chat at the top. Past [MAX_DEPTH] rows stand there. */
    val depth: Int = 0,
    /** The last one under its chat: its line ends here. */
    val last: Boolean = false,
    /** Chats under it are in the list: their line starts at its foot. */
    val opens: Boolean = false,
    /** The steps above its own whose chats go on below this row. */
    val through: List<Int> = emptyList(),
) {
    val draws get() = depth > 0 || opens

    companion object {
        const val MAX_DEPTH = 3
        private val none = ChatNest()

        /** Each row's lines. They are for what the list shows: a fold, a cut
         *  or a day's end leaves rows out, and a line must not run to one of
         *  those. */
        fun of(rows: List<GroupedRow>): List<ChatNest> {
            val out = MutableList(rows.size) { none }
            // From the foot up: the steps a chat below still hangs on, a bit each.
            var below = 0
            var under = 0
            for (i in rows.indices.reversed()) {
                val row = rows[i]
                if (row !is GroupedRow.Thread) {
                    below = 0
                    under = 0
                    continue
                }
                val d = row.item.depth.coerceAtMost(MAX_DEPTH)
                if (d > 0 || under > 0) out[i] = ChatNest(
                    d,
                    last = d > 0 && below and (1 shl d) == 0,
                    opens = under > d,
                    through = (1 until d).filter { below and (1 shl it) != 0 },
                )
                // What hangs deeper under this row is its own, not the rows' above.
                below = if (d == 0) 0 else below and ((1 shl d) - 1) or (1 shl d)
                under = d
            }
            return out
        }
    }
}

/** [kept], some of [all] in its order, each chat one step in from the nearest
 *  chat above it that was kept too, and at the top when none was: left at its
 *  old depth it reads as the one's that happens to stand over it. */
internal fun releveled(kept: List<NestedThread>, all: List<NestedThread>): List<NestedThread> {
    if (kept.size == all.size || kept.none { it.depth > 0 }) return kept
    val out = ArrayList<NestedThread>(kept.size)
    // The chats over this one: their depth, and the one they are shown at (a
    // chat left out passes on the one over it).
    val over = ArrayList<Pair<Int, Int>>()
    for (n in all) {
        if (out.size == kept.size) break
        while (over.isNotEmpty() && over.last().first >= n.depth) over.removeAt(over.size - 1)
        var shown = over.lastOrNull()?.second ?: -1
        val it = kept[out.size]
        if (n.thread.id == it.thread.id) {
            shown += 1
            out += if (it.depth == shown) it else it.copy(depth = shown)
        }
        over += n.depth to shown
    }
    return out
}

/** Where the lines stand, from the left edge of the topmost chat's title. */
internal object ChatNestMetrics {
    /** One step in. */
    val step = 22.dp
    /** A chat under a thread group's heading. */
    val group = 16.dp
    /** The line's middle under a title: below its first letter. */
    val trunk = 5.5.dp
    /** From a branch's end to the title it points at. */
    val gap = 6.dp
    val radius = 6.dp
    /** Under a title, clear of its descenders. */
    val stem = 7.dp

    /** How far in a chat's title stands. */
    fun indent(nest: ChatNest, grouped: Boolean): Dp = (if (grouped) group else 0.dp) + step * nest.depth
}

/**
 * The lines themselves, over the whole row, so that those of the rows over
 * and under it meet. One path: where a branch leaves the trunk the ink is
 * laid once, not twice. [leading]: where the topmost chat's title stands;
 * [trunk]: the line's middle from there.
 */
internal fun Modifier.chatNestLines(nest: ChatNest, leading: Dp, ink: Color, trunk: Dp = ChatNestMetrics.trunk): Modifier =
    if (!nest.draws) this else drawWithCache {
        val m = ChatNestMetrics
        val w = 1.dp.toPx().roundToInt().coerceAtLeast(1).toFloat()
        val rtl = layoutDirection == LayoutDirection.Rtl
        fun at(x: Float) = if (rtl) size.width - x else x
        // On whole pixels: a hairline between two is a grey smear.
        fun line(step: Int) = at(floor((leading + m.step * step + trunk).toPx() - w / 2) + w / 2)
        val path = Path()
        for (d in nest.through) {
            path.moveTo(line(d - 1), 0f)
            path.lineTo(line(d - 1), size.height)
        }
        if (nest.depth > 0) {
            val x = line(nest.depth - 1)
            val end = at((leading + m.step * nest.depth - m.gap).toPx())
            val y = floor(size.height / 2 - w / 2) + w / 2
            val r = m.radius.toPx().coerceAtMost(kotlin.math.abs(end - x))
            path.moveTo(x, 0f)
            if (nest.last) path.lineTo(x, y - r) else {
                path.lineTo(x, size.height)
                path.moveTo(x, y - r)
            }
            path.quadraticTo(x, y, if (rtl) x - r else x + r, y)
            path.lineTo(end, y)
        }
        if (nest.opens) {
            path.moveTo(line(nest.depth), size.height - m.stem.toPx())
            path.lineTo(line(nest.depth), size.height)
        }
        val stroke = Stroke(w, cap = StrokeCap.Butt, join = StrokeJoin.Round)
        onDrawWithContent {
            drawContent()
            drawPath(path, ink, style = stroke)
        }
    }
