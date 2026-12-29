package me.yetone.alma.design

import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.Rect
import androidx.compose.ui.input.pointer.PointerEvent
import androidx.compose.ui.input.pointer.PointerEventPass
import androidx.compose.ui.input.pointer.PointerEventType
import androidx.compose.ui.layout.LayoutCoordinates
import androidx.compose.ui.layout.boundsInWindow
import androidx.compose.ui.node.CompositionLocalConsumerModifierNode
import androidx.compose.ui.node.LayoutAwareModifierNode
import androidx.compose.ui.node.ModifierNodeElement
import androidx.compose.ui.node.PointerInputModifierNode
import androidx.compose.ui.node.currentValueOf
import androidx.compose.ui.platform.InspectorInfo
import androidx.compose.ui.platform.LocalViewConfiguration
import androidx.compose.ui.unit.IntSize
import me.yetone.alma.chat.LocalListScrolling
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

/**
 * Where a `.contextMenu` source sits in the window, for its lifted preview.
 *
 * Read when the menu opens, not written as the source moves: a state written
 * from onGloballyPositioned cost every visible row a window-bounds walk and a
 * snapshot write on every frame of a scroll.
 */
class ContextMenuAnchor {
    internal var coords: LayoutCoordinates? = null
    private var last = Rect.Zero
    val bounds: Rect
        get() {
            val c = coords
            if (c != null && c.isAttached) last = c.boundsInWindow()
            return last
        }

    /** A finger rests on the source and is on its way to a long press: the
     *  menu may be made ready, out of sight (postmortem 442). */
    var nearing by mutableStateOf(false)
        internal set

    /** This touch has had its menu: closed again, it isn't made ready twice. */
    internal var spent = false
}

@Composable
fun rememberContextMenuAnchor() = remember { ContextMenuAnchor() }

fun Modifier.contextMenuAnchor(a: ContextMenuAnchor): Modifier = this then ContextMenuAnchorElement(a)

/** How long before the system's long press (400 ms, or what the user set) a
 *  resting finger has the menu made ready. A tap is over by then. */
private const val AHEAD_MS = 150L

/** Taking a menu nobody asked for away again waits until what the finger did
 *  instead, a slow tap or a scroll, has had its first frames. */
private const val DROP_MS = 400L

private data class ContextMenuAnchorElement(val anchor: ContextMenuAnchor) : ModifierNodeElement<ContextMenuAnchorNode>() {
    override fun create() = ContextMenuAnchorNode(anchor)
    override fun update(node: ContextMenuAnchorNode) = node.take(anchor)
    override fun InspectorInfo.inspectableProperties() { name = "contextMenuAnchor" }
}

/** Watches the raw touches and takes none of them, like `beforeTap`. */
private class ContextMenuAnchorNode(private var anchor: ContextMenuAnchor) :
    Modifier.Node(), LayoutAwareModifierNode, PointerInputModifierNode, CompositionLocalConsumerModifierNode {
    private var coords: LayoutCoordinates? = null
    private var finger: Resting? = null
    private var wait: Job? = null

    fun take(a: ContextMenuAnchor) {
        if (a === anchor) return
        drop()
        anchor = a
        a.coords = coords
    }

    override fun onPlaced(coordinates: LayoutCoordinates) {
        coords = coordinates
        anchor.coords = coordinates
    }

    override fun onPointerEvent(pointerEvent: PointerEvent, pass: PointerEventPass, bounds: IntSize) {
        if (pass != PointerEventPass.Initial) return
        val touch = pointerEvent.changes.firstOrNull() ?: return
        when (pointerEvent.type) {
            PointerEventType.Press -> {
                // A second finger is no long press.
                if (pointerEvent.changes.size > 1) return leave()
                drop()
                anchor.spent = false
                // This touch only stops the list.
                if (currentValueOf(LocalListScrolling)()) return
                val held = currentValueOf(LocalViewConfiguration)
                val f = finger ?: Resting(held.touchSlop).also { finger = it }
                f.down(touch.position)
                wait = coroutineScope.launch {
                    delay((held.longPressTimeoutMillis - AHEAD_MS).coerceAtLeast(0))
                    if (f.waiting && !me.yetone.alma.chat.ChildLongPress.claimed(touch.id.value, touch.uptimeMillis)) anchor.nearing = true
                }
            }
            PointerEventType.Move -> if (finger?.waiting == true && finger?.move(touch.position) == false) leave()
            PointerEventType.Release -> leave()
        }
    }

    override fun onCancelPointerInput() = leave()

    override fun onDetach() = drop()

    private fun leave() {
        finger?.cancel()
        wait?.cancel()
        wait = null
        if (!anchor.nearing) return
        wait = coroutineScope.launch { delay(DROP_MS); drop() }
    }

    private fun drop() {
        finger?.cancel()
        wait?.cancel()
        wait = null
        if (anchor.nearing) anchor.nearing = false
    }
}
