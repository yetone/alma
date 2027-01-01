package me.yetone.alma.artifacts

import android.view.InputDevice
import android.view.KeyEvent
import android.view.MotionEvent
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.core.tween
import androidx.compose.foundation.background
import androidx.compose.foundation.gestures.awaitEachGesture
import androidx.compose.foundation.gestures.awaitFirstDown
import androidx.compose.foundation.gestures.waitForUpOrCancellation
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.offset
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.scale
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.unit.dp
import me.yetone.alma.design.IosFont
import me.yetone.alma.design.Sym
import me.yetone.alma.design.T
import me.yetone.alma.design.Theme
import me.yetone.alma.design.semibold
import me.yetone.alma.support.Defaults
import me.yetone.alma.support.Haptics
import kotlin.math.abs
import kotlin.math.atan2
import kotlin.math.hypot
import me.yetone.alma.support.sharedStateOf

// Games on the computer, from the phone (Yosei's 游戏: 关 / 按键 / 控制器), as
// on iOS (ScreenGamePad.swift): every key is held for as long as the finger
// or the controller's button is, its down and up sent apart.

enum class ScreenGameMode(val raw: String, val title: String, val hint: String) {
    Off("off", "Off", ""),
    Keys("keys", "Keys", "A pad of arrow keys and buttons over the picture, held as long as your fingers are."),
    Controller("controller", "Controller", "A connected game controller plays as the keyboard: the pad and stick are the arrows, A is Space.");

    companion object {
        const val KEY = "screen.gameMode"
        private const val ARROWS_KEY = "screen.gameArrows"
        var current by sharedStateOf(entries.firstOrNull { it.raw == Defaults.string(KEY) } ?: Off)
            private set

        fun choose(m: ScreenGameMode) {
            current = m
            Defaults.set(KEY, m.raw)
        }

        /** The directions are W A S D rather than the arrows. */
        var wasd by sharedStateOf(Defaults.string(ARROWS_KEY) == "wasd")
            private set

        fun toggleArrows() {
            wasd = !wasd
            Defaults.set(ARROWS_KEY, if (wasd) "wasd" else "arrows")
        }
    }
}

/** Which keys are down, by who holds them: a touch and a controller holding
 *  the same key never let it go early. */
class ScreenHeldKeys(private val send: (String, Boolean) -> Unit) {
    private val held = mutableMapOf<String, Int>()
    private val bySource = mutableMapOf<String, Set<String>>()

    fun set(source: String, keys: Set<String>) {
        val was = bySource[source] ?: emptySet()
        if (was == keys) return
        bySource[source] = keys
        for (k in keys - was) {
            val n = (held[k] ?: 0) + 1
            held[k] = n
            if (n == 1) { send(k, true); Haptics.impact(Haptics.Impact.Light) }
        }
        for (k in was - keys) {
            val n = (held[k] ?: 1) - 1
            if (n <= 0) { held.remove(k); send(k, false) } else held[k] = n
        }
    }

    fun releaseAll() {
        for (s in bySource.keys.toList()) set(s, emptySet())
    }

    companion object {
        /** The keys for a lean of (x, y) from the middle (y down): 45° each
         *  way, so a diagonal holds both of its keys. */
        fun dpadKeys(x: Float, y: Float, dead: Float, wasd: Boolean): Set<String> {
            if (hypot(x, y) <= dead) return emptySet()
            val a = Math.toDegrees(atan2(-y, x).toDouble())
            val out = mutableSetOf<String>()
            if (a > 22.5 && a < 157.5) out.add(if (wasd) "w" else "up")
            if (a < -22.5 && a > -157.5) out.add(if (wasd) "s" else "down")
            if (abs(a) < 67.5) out.add(if (wasd) "d" else "right")
            if (abs(a) > 112.5) out.add(if (wasd) "a" else "left")
            return out
        }
    }
}

private val GameSecondaryInk: Color @Composable get() = Theme.P.fg2.value

/** The pad over the picture: a D-pad bottom left, buttons bottom right. */
@Composable
fun ScreenGamePad(live: ScreenLiveModel, modifier: Modifier = Modifier) {
    val held = remember(live) { ScreenHeldKeys { k, d -> live.keyPhase(k, d) } }
    DisposableEffect(held) { onDispose { held.releaseAll() } }
    val wasd = ScreenGameMode.wasd
    Row(modifier.fillMaxWidth().padding(start = 20.dp, end = 20.dp, bottom = 24.dp).testTag("screen.game.pad"), verticalAlignment = Alignment.Bottom) {
        Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
            Box(
                Modifier.height(26.dp).quickGlass(CircleShape).pressable {
                    Haptics.selection()
                    held.releaseAll()
                    ScreenGameMode.toggleArrows()
                }.padding(horizontal = 10.dp).testTag("screen.game.arrows"),
                contentAlignment = Alignment.Center,
            ) { T(if (wasd) "WASD" else "↑↓←→", IosFont.caption2.semibold, GameSecondaryInk) }
            GameDPad(wasd) { held.set("dpad", it) }
        }
        Spacer(Modifier.weight(1f))
        Column(horizontalAlignment = Alignment.End, verticalArrangement = Arrangement.spacedBy(12.dp)) {
            Row(horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                GameButton("Z") { held.set("btn.z", if (it) setOf("z") else emptySet()) }
                GameButton("X") { held.set("btn.x", if (it) setOf("x") else emptySet()) }
            }
            GameButton("Space", wide = true) { held.set("btn.space", if (it) setOf("space") else emptySet()) }
        }
    }
}

private fun Modifier.pressable(onClick: () -> Unit): Modifier = this.pointerInput(onClick) {
    awaitEachGesture {
        awaitFirstDown()
        val up = waitForUpOrCancellation()
        if (up != null) onClick()
    }
}

@Composable
private fun GameButton(title: String, wide: Boolean = false, onHold: (Boolean) -> Unit) {
    var down by remember { mutableStateOf(false) }
    val s by animateFloatAsState(if (down) 0.94f else 1f, tween(120, easing = androidx.compose.animation.core.CubicBezierEasing(0.23f, 1f, 0.32f, 1f)), label = "press")
    Box(
        Modifier.scale(s).size(width = if (wide) 132.dp else 60.dp, height = 60.dp)
            .quickGlass(CircleShape)
            .background(Color.White.copy(alpha = if (down) 0.24f else 0f), CircleShape)
            .pointerInput(Unit) {
                awaitEachGesture {
                    awaitFirstDown()
                    down = true
                    onHold(true)
                    waitForUpOrCancellation()
                    down = false
                    onHold(false)
                }
            }
            .testTag("screen.game.${title.lowercase()}"),
        contentAlignment = Alignment.Center,
    ) { T(title, IosFont.subheadline.semibold, Theme.Text.primary) }
}

@Composable
private fun GameDPad(wasd: Boolean, onKeys: (Set<String>) -> Unit) {
    val side = 132.dp
    var lean by remember { mutableStateOf<Offset?>(null) }
    Box(
        Modifier.size(side).quickGlass(CircleShape)
            .pointerInput(wasd) {
                val r = size.width / 2f
                fun at(p: Offset) {
                    val c = Offset(p.x - r, p.y - r)
                    val d = maxOf(hypot(c.x, c.y), r)
                    lean = Offset(c.x / d, c.y / d)
                    onKeys(ScreenHeldKeys.dpadKeys(c.x, c.y, 10.dp.toPx(), wasd))
                }
                awaitEachGesture {
                    val first = awaitFirstDown()
                    at(first.position)
                    while (true) {
                        val ev = awaitPointerEvent()
                        val ch = ev.changes.firstOrNull { it.id == first.id } ?: break
                        if (!ch.pressed) break
                        at(ch.position)
                        ch.consume()
                    }
                    lean = null
                    onKeys(emptySet())
                }
            }
            .testTag("screen.game.dpad"),
        contentAlignment = Alignment.Center,
    ) {
        val lit = lean?.let { ScreenHeldKeys.dpadKeys(it.x * 40, it.y * 40, 10f, false) } ?: emptySet()
        listOf("up" to Offset(0f, -1f), "right" to Offset(1f, 0f), "down" to Offset(0f, 1f), "left" to Offset(-1f, 0f)).forEach { (k, o) ->
            Sym("chevron.$k", IosFont.footnote.semibold, if (k in lit) Theme.Text.primary else GameSecondaryInk,
                Modifier.offset(x = side * 0.33f * o.x, y = side * 0.33f * o.y))
        }
        val l = lean ?: Offset.Zero
        Box(
            Modifier.offset(x = side * 0.22f * l.x, y = side * 0.22f * l.y).size(44.dp).clip(CircleShape)
                .background(Color.White.copy(alpha = if (lean == null) 0.20f else 0.38f)),
        )
    }
}

// MARK: - A game controller

/** A connected controller as the computer's keyboard while the game mode
 *  is Controller (MainActivity hands its key and stick events here): the
 *  D-pad and left stick are the directions, A Space, B X, X Z, Y C, the
 *  shoulders Q and E, Start Esc, Select Tab. */
object ScreenGameController {
    private var held: ScreenHeldKeys? = null
    private val buttons = mutableSetOf<String>()
    private var stick = emptySet<String>()
    var connected by sharedStateOf(false)
        private set

    /** The page playing: one that gives the picture to another window goes
     *  after the other has started, and must not stop it. */
    private var page: Any? = null

    fun start(live: ScreenLiveModel, by: Any? = null) {
        stop(page)
        page = by
        held = ScreenHeldKeys { k, d -> live.keyPhase(k, d) }
        connected = gamepadConnected()
    }

    fun stop(by: Any? = null) {
        if (by !== page) return
        page = null
        held?.releaseAll()
        held = null
        buttons.clear()
        stick = emptySet()
    }

    private fun gamepadConnected(): Boolean = InputDevice.getDeviceIds().any { id ->
        val d = InputDevice.getDevice(id) ?: return@any false
        d.sources and InputDevice.SOURCE_GAMEPAD == InputDevice.SOURCE_GAMEPAD ||
            d.sources and InputDevice.SOURCE_JOYSTICK == InputDevice.SOURCE_JOYSTICK
    }

    private fun keyFor(code: Int): String? = when (code) {
        KeyEvent.KEYCODE_DPAD_UP -> "up"
        KeyEvent.KEYCODE_DPAD_DOWN -> "down"
        KeyEvent.KEYCODE_DPAD_LEFT -> "left"
        KeyEvent.KEYCODE_DPAD_RIGHT -> "right"
        KeyEvent.KEYCODE_BUTTON_A -> "space"
        KeyEvent.KEYCODE_BUTTON_B -> "x"
        KeyEvent.KEYCODE_BUTTON_X -> "z"
        KeyEvent.KEYCODE_BUTTON_Y -> "c"
        KeyEvent.KEYCODE_BUTTON_L1 -> "q"
        KeyEvent.KEYCODE_BUTTON_R1 -> "e"
        KeyEvent.KEYCODE_BUTTON_START -> "escape"
        KeyEvent.KEYCODE_BUTTON_SELECT -> "tab"
        else -> null
    }

    /** A controller's button; true when it was taken. */
    fun onKey(e: KeyEvent): Boolean {
        val h = held ?: return false
        val fromPad = e.source and InputDevice.SOURCE_GAMEPAD == InputDevice.SOURCE_GAMEPAD ||
            e.source and InputDevice.SOURCE_JOYSTICK == InputDevice.SOURCE_JOYSTICK ||
            (e.source and InputDevice.SOURCE_DPAD == InputDevice.SOURCE_DPAD && KeyEvent.isGamepadButton(e.keyCode))
        if (!fromPad) return false
        val k = keyFor(e.keyCode) ?: return false
        connected = true
        when (e.action) {
            KeyEvent.ACTION_DOWN -> buttons.add(k)
            KeyEvent.ACTION_UP -> buttons.remove(k)
        }
        h.set("buttons", buttons.toSet())
        return true
    }

    /** The left stick and a hat D-pad; true when it was taken. */
    fun onMotion(e: MotionEvent): Boolean {
        val h = held ?: return false
        if (e.source and InputDevice.SOURCE_JOYSTICK != InputDevice.SOURCE_JOYSTICK || e.action != MotionEvent.ACTION_MOVE) return false
        connected = true
        val x = e.getAxisValue(MotionEvent.AXIS_X) + e.getAxisValue(MotionEvent.AXIS_HAT_X)
        val y = e.getAxisValue(MotionEvent.AXIS_Y) + e.getAxisValue(MotionEvent.AXIS_HAT_Y)
        val out = mutableSetOf<String>()
        if (y < -0.4f) out.add("up")
        if (y > 0.4f) out.add("down")
        if (x > 0.4f) out.add("right")
        if (x < -0.4f) out.add("left")
        if (out != stick) { stick = out; h.set("stick", out) }
        return true
    }
}

/** The controller mode's note while none is connected. */
@Composable
fun ScreenGameControllerChip(modifier: Modifier = Modifier) {
    Row(
        modifier.height(32.dp).quickGlass(CircleShape).padding(horizontal = 14.dp).testTag("screen.game.controller"),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        Sym("gamecontroller", IosFont.footnote, Theme.Text.primary)
        T("Connect a game controller", IosFont.footnote.semibold, Theme.Text.primary)
    }
}
