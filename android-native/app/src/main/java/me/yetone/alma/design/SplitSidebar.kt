// A split view's list, beside the open page. On a foldable held upright or a
// small tablet in portrait the column is as good as half the window, and the
// page beside it is what the reader is looking at, so the list can be put
// away. Put away, the page draws the button that brings it back in its
// leading slot (iOS's `.sidebarToggle`); on show, its own bar puts it away:
// the chats' list and the agents' alike (X: @Orz_C).

package me.yetone.alma.design

import androidx.compose.animation.core.Animatable
import androidx.compose.foundation.gestures.awaitEachGesture
import androidx.compose.foundation.gestures.awaitFirstDown
import androidx.compose.runtime.Stable
import androidx.compose.runtime.compositionLocalOf
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.input.pointer.PointerEventPass
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.input.pointer.util.VelocityTracker
import androidx.compose.ui.unit.dp
import kotlin.math.abs
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.CoroutineStart
import kotlinx.coroutines.launch

/** A split view's list as it stands beside a page (null on a phone, where
 *  the list is a page of its own). */
class SplitSidebar(
    /** The list is put away: the page has the window to itself. */
    val hidden: Boolean,
    /** Given to the list itself, not to the page beside it. */
    val list: Boolean = false,
    /** Show the list, or put it away. */
    val toggle: () -> Unit,
)

val LocalSplitSidebar = compositionLocalOf<SplitSidebar?> { null }

/**
 * Whether the list is actually off screen. Put away, it still stands when no
 * page is open beside it: a window of nothing but its own margin is not a
 * state a reader can do anything with, and the list's toggle would be gone
 * with it.
 */
fun splitListHidden(putAway: Boolean, pageOpen: Boolean): Boolean = putAway && pageOpen

/**
 * The page's way back to a put-away list, for a page's bar to draw before
 * whatever else it has there. Nothing when the list stands beside it.
 */
@androidx.compose.runtime.Composable
fun SidebarBackButton() {
    val sidebar = LocalSplitSidebar.current ?: return
    if (!sidebar.hidden) return
    NavCircleButton("sidebar.left", "Show Sidebar") { sidebar.toggle() }
}

/**
 * The list's own way to step aside, for its bar to draw: only in the list,
 * and only with a page beside it to give the room to.
 */
@androidx.compose.runtime.Composable
fun SidebarHideButton() {
    val sidebar = LocalSplitSidebar.current ?: return
    if (!sidebar.list || sidebar.hidden) return
    NavCircleButton("sidebar.left", "Hide Sidebar") {
        me.yetone.alma.support.Haptics.selection()
        sidebar.toggle()
    }
}

/**
 * Whether Back puts the list away before it does anything else: a page stands
 * beside it in a window where the list takes close to half (a foldable opened
 * out, a small tablet held upright). On a wider one both have room, and Back
 * leaves as it did (alma-releases#1194).
 */
fun backPutsListAway(windowWidth: Float, putAway: Boolean, pageOpen: Boolean): Boolean =
    windowWidth < SPLIT_ROOMY && pageOpen && !putAway

/** From here up the list has a width of its own, not a share of the window. */
const val SPLIT_ROOMY = 820f

/**
 * A put-away list drawn over the page for one look: a finger brings it in
 * from the left, and a pick, a touch on the page, a drag back or Back sends
 * it away. The button in the page's bar is the other way to it, and brings
 * it to stay.
 */
@Stable
class SidebarPeek(private val scope: CoroutineScope) {
    /** 0: away, 1: over the page. */
    val at = Animatable(0f)
    /** Where it stands or is going, once the finger is up. */
    var open by mutableStateOf(false)
        private set
    /** Any of it is on screen. */
    val showing: Boolean get() = at.value > 0f

    fun settle(open: Boolean, velocity: Float = 0f) {
        this.open = open
        scope.launch {
            at.animateTo(if (open) 1f else 0f, iosSpring(if (open) 0.32 else 0.26, 1.0), initialVelocity = velocity)
        }
    }

    fun close() { if (open || showing) settle(false) }

    /** The list stands beside the page now: nothing is over it. */
    fun drop() {
        open = false
        scope.launch { at.snapTo(0f) }
    }

    internal fun follow(to: Float) {
        scope.launch(start = CoroutineStart.UNDISPATCHED) { at.snapTo(to.coerceIn(0f, 1f)) }
    }
}

/** Where a let-go drawer goes: with a flick, else to the nearer side.
 *  [velocity] in dp a second, positive when it opens. */
internal fun peekOpens(at: Float, velocity: Float): Boolean = when {
    velocity > 400f -> true
    velocity < -400f -> false
    else -> at > 0.5f
}

/**
 * The drawer under a finger: rightwards over the page while it is away,
 * leftwards once it is over it. Only what nothing below took: a code block
 * that scrolls sideways and a row's own swipe keep their drags.
 */
fun Modifier.peekDrag(peek: SidebarPeek, width: Float, opens: Boolean, enabled: Boolean = true): Modifier =
    if (!enabled) this else pointerInput(peek, width, opens) {
        val slop = viewConfiguration.touchSlop
        val side = if (opens) 1f else -1f
        awaitEachGesture {
            val down = awaitFirstDown(requireUnconsumed = false, pass = PointerEventPass.Final)
            val tracker = VelocityTracker()
            tracker.addPosition(down.uptimeMillis, down.position)
            val from = if (opens) 0f else 1f
            var dragging = false
            while (true) {
                val event = awaitPointerEvent(PointerEventPass.Final)
                if (event.changes.size > 1) { if (dragging) break else return@awaitEachGesture }
                val change = event.changes.firstOrNull { it.id == down.id } ?: break
                if (!change.pressed) break
                tracker.addPosition(change.uptimeMillis, change.position)
                val x = (change.position.x - down.position.x) * side
                val y = abs(change.position.y - down.position.y)
                if (!dragging) {
                    if (change.isConsumed || (y > slop && y > abs(x)) || x < -slop) return@awaitEachGesture
                    if (x <= slop || x <= y * 1.5f) continue
                    dragging = true
                }
                change.consume()
                peek.follow(from + side * (x - slop).coerceAtLeast(0f) / width.coerceAtLeast(1f))
            }
            if (!dragging) return@awaitEachGesture
            val v = tracker.calculateVelocity().x
            val opening = peekOpens(peek.at.value, v / 1.dp.toPx())
            if (opening && opens) me.yetone.alma.support.Haptics.selection()
            peek.settle(opening, (v / width.coerceAtLeast(1f)).coerceIn(-12f, 12f))
        }
    }
