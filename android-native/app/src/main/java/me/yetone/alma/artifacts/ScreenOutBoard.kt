// Where a computer's picture is shown outside its page: one outing per
// computer, in the system's Picture in Picture or in a window of its own.
// The bookkeeping alone, with no Android in it (ScreenOutBoardTest); the
// live picture and the windows are ScreenOut's and ScreenWindowActivity's.

package me.yetone.alma.artifacts

import androidx.compose.runtime.getValue
import androidx.compose.runtime.setValue
import java.util.UUID
import me.yetone.alma.support.sharedStateMapOf
import me.yetone.alma.support.sharedStateOf

enum class ScreenPlace { Pip, Window }

/**
 * [hold] and [letGo] keep the picture's stream up and let it end; `later`:
 * its page is about to take it, so it stays up until that has come.
 * [ended]: an outing is over, whoever ended it.
 */
class ScreenOutBoard<L : Any>(
    private val hold: (L) -> Unit,
    private val letGo: (live: L, later: Boolean) -> Unit,
    private val ended: (Out<L>) -> Unit = {},
) {
    class Out<L : Any> internal constructor(val key: String, val live: L, place: ScreenPlace) {
        /** Never one of an earlier run of the app: a window the system brings
         *  back after the process died finds no outing, and goes. */
        val id: String = UUID.randomUUID().toString()
        var place by sharedStateOf(place)
            internal set
        /** Its window is up. Until then the page keeps the picture, so its
         *  note never shows before there is something to bring back. */
        var arrived by sharedStateOf(false)
            internal set
        var over by sharedStateOf(false)
            internal set
        /** It has been a window of its own: what Picture in Picture grows back into. */
        internal var windowed = place == ScreenPlace.Window
        internal var holding = false
    }

    private val outs = sharedStateMapOf<String, Out<L>>()
    private val pages = HashMap<String, Int>()

    fun of(key: String): Out<L>? = outs[key]
    fun find(id: String?): Out<L>? = outs.values.firstOrNull { it.id == id }

    /** The computer's page is on show somewhere in Alma. */
    fun pageOpened(key: String) { pages[key] = (pages[key] ?: 0) + 1 }
    fun pageClosed(key: String) { pages[key]?.let { if (it > 1) pages[key] = it - 1 else pages.remove(key) } }

    fun start(key: String, live: L, place: ScreenPlace): Out<L> {
        outs[key]?.let { end(it) }
        return Out(key, live, place).also {
            outs[key] = it
            wake(it)
        }
    }

    fun arrived(out: Out<L>) { if (!out.over) out.arrived = true }

    /** A window of its own shrinks into Picture in Picture, or couldn't. */
    fun move(out: Out<L>, place: ScreenPlace) { if (!out.over) out.place = place }

    /**
     * Picture in Picture was opened up. True: the page it came from is still
     * there and takes the picture back. Otherwise it goes on as a window of
     * its own, and stays one.
     */
    fun expanded(out: Out<L>): Boolean {
        if (out.over) return false
        if (!out.windowed && (pages[out.key] ?: 0) > 0) {
            end(out, later = true)
            return true
        }
        out.windowed = true
        out.place = ScreenPlace.Window
        return false
    }

    /** Nobody has seen it for a while: the stream may end, the window stays. */
    fun rest(out: Out<L>) {
        if (out.over || !out.holding) return
        out.holding = false
        letGo(out.live, false)
    }

    fun wake(out: Out<L>) {
        if (out.over || out.holding) return
        out.holding = true
        hold(out.live)
    }

    /** Its window was closed. [seen]: Alma is in sight, so its page, if it is
     *  still open, goes on with the picture. Otherwise nothing shows it, and
     *  nothing should be heard of it either. */
    fun close(out: Out<L>, seen: Boolean) = end(out, later = seen && (pages[out.key] ?: 0) > 0)

    /** By identity: a window closed late never ends the outing after its own. */
    fun end(out: Out<L>, later: Boolean = false) {
        if (out.over) return
        out.over = true
        if (outs[out.key] === out) outs.remove(out.key)
        if (out.holding) {
            out.holding = false
            letGo(out.live, later)
        }
        ended(out)
    }
}

/** Picture in Picture's shape: the picture's own, within what Android takes
 *  (1:2.39 to 2.39:1). */
object ScreenPipShape {
    fun of(aspect: Float): Pair<Int, Int> = when {
        !aspect.isFinite() || aspect <= 0f -> 16 to 9
        aspect >= 2.39f -> 239 to 100
        aspect <= 1 / 2.39f -> 100 to 239
        else -> Math.round(aspect * 1000) to 1000
    }
}
