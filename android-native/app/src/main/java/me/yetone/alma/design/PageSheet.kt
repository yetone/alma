package me.yetone.alma.design

import android.view.ViewGroup
import androidx.activity.compose.PredictiveBackHandler
import androidx.compose.animation.animateColorAsState
import androidx.compose.animation.core.AnimationSpec
import androidx.compose.animation.core.CubicBezierEasing
import androidx.compose.animation.core.TargetBasedAnimation
import androidx.compose.animation.core.VectorConverter
import androidx.compose.animation.core.animate
import androidx.compose.animation.core.animateDpAsState
import androidx.compose.animation.core.spring
import androidx.compose.animation.core.tween
import androidx.compose.foundation.clickable
import androidx.compose.foundation.gestures.Orientation
import androidx.compose.foundation.gestures.draggable
import androidx.compose.foundation.gestures.rememberDraggableState
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ColumnScope
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.consumeWindowInsets
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.ime
import androidx.compose.foundation.layout.statusBars
import androidx.compose.foundation.layout.union
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.SheetState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.SideEffect
import androidx.compose.runtime.Stable
import androidx.compose.runtime.State
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableFloatStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCompositionContext
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.runtime.withFrameNanos
import androidx.compose.ui.Modifier
import androidx.compose.ui.MotionDurationScale
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.RoundRect
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Outline
import androidx.compose.ui.graphics.Shape
import androidx.compose.ui.graphics.TransformOrigin
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.input.nestedscroll.NestedScrollConnection
import androidx.compose.ui.input.nestedscroll.NestedScrollSource
import androidx.compose.ui.input.nestedscroll.nestedScroll
import androidx.compose.ui.layout.SubcomposeLayout
import androidx.compose.ui.layout.layout
import androidx.compose.ui.platform.LocalView
import androidx.compose.ui.unit.Constraints
import androidx.compose.ui.unit.Density
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.LayoutDirection
import androidx.compose.ui.unit.Velocity
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlin.math.abs
import kotlin.math.roundToInt

/** What a caller holds of an [IosSheet]: a way to slide it off before it is
 *  taken out. The sheet itself is a layer of the page ([SheetMotion]) or,
 *  where only a window will do, Material's. */
@OptIn(ExperimentalMaterial3Api::class)
@Stable
class IosSheetState internal constructor(internal val skipPartial: Boolean, internal val mayClose: () -> Boolean) {
    internal var layer: SheetMotion? = null
    internal var window: SheetState? = null

    suspend fun hide() {
        layer?.let { return it.hide() }
        window?.hide()
    }
}

/** [skipPartiallyExpanded] false: `[.medium, .large]`, with
 *  `IosSheet(twoDetents = true)`. [mayClose]: `.interactiveDismissDisabled`,
 *  asked as a finger, Back or a tap beside the sheet would close it. */
@Composable
fun rememberSheetState(skipPartiallyExpanded: Boolean = true, mayClose: () -> Boolean = { true }): IosSheetState {
    val may by rememberUpdatedState(mayClose)
    return remember(skipPartiallyExpanded) { IosSheetState(skipPartiallyExpanded) { may() } }
}

/**
 * Where a sheet's card is, and what moves it: one number, the card's top
 * edge, that the finger, the way in, the way out and the keyboard all set.
 *
 * The way in is under way in the frame that first draws the sheet. A late
 * frame doesn't eat it either: the clock takes at most two frames at a time,
 * so a sheet slow to build comes up a moment later, not in a jump.
 */
@Stable
internal class SheetMotion(val skipPartial: Boolean, private val mayClose: () -> Boolean) {
    enum class At { Large, Medium, Hidden }

    /** The card's top edge in the page, px. */
    var top by mutableFloatStateOf(Float.NaN)
        private set
    /** Where it rests, or is going: under a finger, where it would go. */
    var target by mutableStateOf(if (skipPartial) At.Large else At.Medium)
        private set
    /** Well on its way by itself: a touch then takes hold of it at once. In
     *  the last of it a touch is for what lies under the finger. */
    var flying by mutableStateOf(true)
        private set

    /** One frame of this screen. */
    var frame = 8_333_333L
    /** px of a decided pull and px/s of a flick; Material's 56dp and 125dp/s. */
    var far = 0f
    var fast = 0f
    /** The sheet is going: its keyboard goes with it. */
    var letGo: () -> Unit = {}

    private var hidden = 0f
    private var medium = Float.NaN
    private var large = 0f
    private var at = At.Hidden
    private var away = 0f
    private var held = false
    private var moving = true
    private var run = 0

    val hasMedium get() = !medium.isNaN()
    /** Slid off. */
    val closed get() = at == At.Hidden && target == At.Hidden
    /** Pulled off its top place by the finger. */
    val pulled get() = held && top > large
    val expanded get() = at == At.Large
    /** How much of its full height is below the screen as it rests at medium,
     *  px: less as it is pulled up, and no more on its way off, where what
     *  sits at the bottom of the card goes with it. */
    val cut: Float get() = if (top.isNaN() || !hasMedium) 0f else (minOf(top, medium) - large).coerceAtLeast(0f)

    /** How much of the sheet is up, 0…1: the page dims by it. */
    val risen: Float get() {
        val rest = if (hasMedium) medium else large
        return if (top.isNaN() || hidden <= rest) 0f else ((hidden - top) / (hidden - rest)).coerceIn(0f, 1f)
    }

    private fun spot(a: At) = when (a) { At.Large -> large; At.Medium -> if (hasMedium) medium else large; At.Hidden -> hidden }

    /** Called with every layout: the card follows its resting place. */
    fun rests(hidden: Float, medium: Float, large: Float) {
        this.hidden = hidden; this.medium = medium; this.large = large
        if (top.isNaN()) away = (hidden - spot(target)) * (1f - Motion.enter.transform(frame / (OPEN_MS * 1e6f)))
        if (!held) top = (spot(target) + away).coerceIn(large, maxOf(large, hidden))
    }

    /** The rest of the way in; its first step went out with the first frame. */
    suspend fun open() = glide(target, tween(OPEN_MS, easing = Motion.enter), opening = true)
    suspend fun show() = glide(if (hasMedium) At.Medium else At.Large, tween(OPEN_MS, easing = Motion.enter))
    suspend fun hide() {
        while (target == At.Hidden && moving) withFrameNanos { }
        if (closed) return
        letGo()
        glide(At.Hidden, tween(OFF_MS, easing = Motion.enter), past = 0.06f)
    }
    suspend fun toMedium() = glide(At.Medium, tween(CLOSE_MS, easing = Motion.enter))

    /** The finger moves the card; how much of it the card took. */
    fun drag(delta: Float): Float {
        if (top.isNaN()) return 0f
        val next = (top + delta).coerceIn(large, maxOf(large, hidden))
        val used = next - top
        if (used == 0f) return 0f
        if (!held) {
            held = true; run++; moving = false; flying = false
            if (at == At.Hidden) at = target.takeIf { it != At.Hidden } ?: if (hasMedium) At.Medium else At.Large
        }
        top = next
        target = aim(0f)
        return used
    }

    /** Pulled all the way up and still scrolling: the rest is the list's. */
    fun land() {
        if (!held || top > large) return
        held = false; at = At.Large; target = At.Large; away = 0f
    }

    /** The finger is off; true once the card has gone. */
    suspend fun settle(velocity: Float): Boolean {
        if (!held) return false
        val to = aim(velocity)
        if (to == At.Hidden) letGo()
        glide(to, spring(dampingRatio = 1f, stiffness = 420f, visibilityThreshold = 0.5f), velocity, past = 0.15f)
        return closed
    }

    /** A flick goes the way it points, a pull past [far] to the next place,
     *  anything less back to where it was. */
    private fun aim(velocity: Float): At {
        val places = buildList { add(At.Large); if (hasMedium) add(At.Medium); if (mayClose()) add(At.Hidden) }
        val below = places.firstOrNull { spot(it) >= top } ?: places.last()
        val above = places.lastOrNull { spot(it) <= top } ?: places.first()
        val moved = top - spot(at)
        return when {
            velocity >= fast -> below
            velocity <= -fast -> above
            abs(moved) < far -> if (at in places) at else places.last()
            moved > 0 -> below
            else -> above
        }
    }

    /** [past]: on its way off it aims this much of its height below the
     *  screen, and is gone as it crosses the edge. Aimed at the edge itself,
     *  its last few points took as long as all the rest. */
    private suspend fun glide(to: At, how: AnimationSpec<Float>, velocity: Float = 0f, opening: Boolean = false, past: Float = 0f) {
        val mine = ++run
        held = false
        target = to
        if (!top.isNaN()) away = top - spot(to)
        val scale = currentCoroutineContext()[MotionDurationScale]?.scaleFactor ?: 1f
        moving = true
        flying = true
        try {
            var way: TargetBasedAnimation<Float, *>? = null
            var play = if (opening) frame else 0L
            var last = 0L
            while (scale > 0f && way?.isFinishedFromNanos(play) != true) {
                withFrameNanos { now ->
                    // Not laid out yet: it doesn't know where from.
                    if (mine != run || top.isNaN()) return@withFrameNanos
                    val w = way ?: TargetBasedAnimation(how, Float.VectorConverter, if (opening) hidden - spot(to) else away, if (to == At.Hidden) (hidden - large) * past else 0f, velocity).also { way = it }
                    play += ((if (last == 0L) frame else (now - last).coerceIn(0L, frame * 2)) / scale).toLong()
                    last = now
                    away = w.getValueFromNanos(play)
                    top = (spot(to) + away).coerceIn(large, maxOf(large, hidden))
                    flying = to == At.Hidden || abs(away) > far / 2
                }
                if (mine != run) return
                if (to == At.Hidden && !top.isNaN() && top >= hidden - 1f) break
            }
            if (mine != run) return
            away = 0f
            if (!top.isNaN()) top = spot(to)
            at = to
        } finally {
            if (mine == run) { moving = false; flying = false }
        }
    }

    companion object {
        const val OPEN_MS = 340
        const val CLOSE_MS = 220
        /** Off the screen in under half of it: see [glide]. */
        const val OFF_MS = 360
    }
}

/** The part of a list's own scrolling that is the sheet's: up, the sheet
 *  grows first; down, it follows once the list is at its top. */
private class SheetScroll(private val motion: SheetMotion, private val release: suspend (Float) -> Unit) : NestedScrollConnection {
    override fun onPreScroll(available: Offset, source: NestedScrollSource) =
        if (available.y < 0 && source == NestedScrollSource.UserInput) Offset(0f, motion.drag(available.y)) else Offset.Zero
    override fun onPostScroll(consumed: Offset, available: Offset, source: NestedScrollSource) =
        if (source == NestedScrollSource.UserInput) Offset(0f, motion.drag(available.y)) else Offset.Zero
    override suspend fun onPreFling(available: Velocity): Velocity {
        if (available.y >= 0 || !motion.pulled) { motion.land(); return Velocity.Zero }
        release(available.y)
        return available
    }
    override suspend fun onPostFling(consumed: Velocity, available: Velocity): Velocity {
        release(available.y)
        return available
    }
}

/** A card cut off at [height]: every corner the same, which the GPU clips by
 *  itself; corners of their own are a path, drawn as a mask every frame. */
private data class CutCard(val height: Float, val radius: Float) : Shape {
    override fun createOutline(size: Size, layoutDirection: LayoutDirection, density: Density): Outline =
        Outline.Rounded(RoundRect(0f, 0f, size.width, minOf(size.height, height), CornerRadius(radius)))
}

/** `.sheet` in the page's own window. A window of its own is added, sized,
 *  given a surface and the focus before it can show anything, and Material
 *  waited for its first layout to know where to slide to: three or four
 *  frames of nothing, then a curve that starts at a crawl. Here the page,
 *  the sheet and the first step of its way up are one frame. */
@Composable
internal fun PageSheet(
    host: ViewGroup, state: IosSheetState, onDismiss: () -> Unit, background: Color, floatingFill: Color, mediumHeight: Dp,
    medium: Boolean, twoDetent: Boolean, grabber: Boolean, nested: Boolean, covered: State<Float>,
    content: @Composable ColumnScope.() -> Unit,
) {
    val view = LocalView.current
    val dark = LocalDark.current
    val scope = rememberCoroutineScope()
    val dismiss by rememberUpdatedState(onDismiss)
    val motion = remember {
        SheetMotion(skipPartial = !twoDetent || state.skipPartial, state.mayClose).apply {
            val screen = view.resources.displayMetrics.density
            far = 56f * screen; fast = 125f * screen
            frame = (1e9f / (view.display?.refreshRate?.takeIf { it > 1f } ?: 60f)).toLong()
        }
    }
    val floating = twoDetent && motion.target != SheetMotion.At.Large
    val inset = animateDpAsState(if (floating) 8.dp else 0.dp, label = "sheet-inset")
    val fill = animateColorAsState(if (floating) floatingFill else background, label = "sheet-fill")
    val look = SheetLook(background, fill, inset, if (nested) 0f else sheetDim(dark), dark, mediumHeight, medium, twoDetent, grabber, nested, floating, floatingFill, covered)
    val back = remember { mutableFloatStateOf(0f) }
    // Slid off, and then let go of. Still here a moment later: the caller
    // wouldn't have it (something is being saved), so it comes back up.
    val gone: suspend () -> Unit = {
        dismiss()
        delay(400)
        back.floatValue = 0f
        motion.show()
    }
    fun close() {
        if (!state.mayClose() || motion.target == SheetMotion.At.Hidden) return
        scope.launch { motion.hide(); if (motion.closed) gone() }
    }
    // Ahead of the content's own: the last one in is asked first.
    PredictiveBackHandler { events ->
        try {
            events.collect { back.floatValue = BACK_EASE.transform(it.progress) }
            if (motion.expanded && motion.hasMedium) scope.launch {
                launch { motion.toMedium() }
                animate(back.floatValue, 0f, animationSpec = tween(SheetMotion.CLOSE_MS, easing = Motion.enter)) { v, _ -> back.floatValue = v }
            } else if (state.mayClose()) close()
            else back.floatValue = 0f
        } catch (e: CancellationException) {
            scope.launch { animate(back.floatValue, 0f, animationSpec = tween(150, easing = Motion.enter)) { v, _ -> back.floatValue = v } }
            throw e
        }
    }
    val parent = rememberCompositionContext()
    val inner = remember { arrayOfNulls<CoroutineScope>(1) }
    val body by rememberUpdatedState<@Composable () -> Unit> {
        inner[0] = rememberCoroutineScope()
        SheetPage(motion, look, back, ::close, { if (motion.settle(it)) scope.launch { gone() } }, content)
    }
    val layer = remember(host) { PageLayerView(host, parent, modal = true, leaveMs = 150, beside = {}, typesInto = true) { body() } }
    DisposableEffect(layer) {
        state.layer = motion
        motion.letGo = { layer.dropKeyboard() }
        layer.arrive()
        onDispose {
            if (state.layer === motion) state.layer = null
            // Taken out while it was up (a choice made in it): it slides off as the page goes on.
            layer.leave { done -> (inner[0] ?: scope).launch { motion.hide() }.invokeOnCompletion { done() } }
        }
    }
    SideEffect { layer.show() }
}

/** How a sheet looks; what of it moves is a State, read where it is drawn. */
private data class SheetLook(
    val background: Color, val fill: State<Color>, val inset: State<Dp>, val dim: Float, val dark: Boolean, val mediumHeight: Dp,
    val medium: Boolean, val twoDetent: Boolean, val grabber: Boolean, val nested: Boolean, val floating: Boolean, val floatingFill: Color,
    val covered: State<Float>,
)

@Composable
private fun SheetPage(
    motion: SheetMotion, look: SheetLook, back: State<Float>, close: () -> Unit, release: suspend (Float) -> Unit, content: @Composable ColumnScope.() -> Unit,
) {
    val status = WindowInsets.statusBars
    val keyboard = WindowInsets.ime
    KeyboardAsLeft()
    LaunchedEffect(Unit) { motion.open() }
    Box(Modifier.fillMaxSize()) {
        // The page dims as the sheet comes up and clears as a finger takes it down.
        Box(
            Modifier.fillMaxSize()
                .drawBehind { val a = look.dim * motion.risen; if (a > 0f) drawRect(Color.Black, alpha = a) }
                .clickable(remember { MutableInteractionSource() }, null) { close() },
        )
        SubcomposeLayout(Modifier.fillMaxSize()) { room ->
            val w = room.maxWidth
            val h = room.maxHeight
            val float = 8.dp.roundToPx()
            val keys = keyboard.getBottom(this)
            val foot = if (look.medium) float else 0
            val head = status.getTop(this) + if (look.nested) 10.dp.roundToPx() else 0
            val cardW = minOf(w - 2 * (if (look.medium) float else look.inset.value.roundToPx()), 640.dp.roundToPx()).coerceAtLeast(0)
            // A docked card goes on past the bottom of the screen, and its lower corners with it.
            val over = if (look.medium) 0 else RADIUS.roundToPx()
            val card = subcompose(Unit) { SheetCard(motion, look, release, h, over, content) }
                .first().measure(Constraints(cardW, cardW, 0, (h - keys - foot - head).coerceAtLeast(0) + over))
            val large = maxOf(head, h - keys - foot - (card.height - over)).toFloat()
            val mid = h * (1f - 0.516f) - float - keys
            motion.rests(h.toFloat(), if (!motion.skipPartial && mid > large + 1f) mid else Float.NaN, large)
            layout(w, h) {
                card.placeWithLayer((w - cardW) / 2, 0) {
                    translationY = motion.top.roundToInt().toFloat()
                    val b = back.value
                    if (b > 0f) {
                        val s = 1f - BACK_IN.toPx() * b / w
                        scaleX = s; scaleY = s
                        transformOrigin = TransformOrigin(0.5f, 1f)
                    }
                }
            }
        }
    }
}

@Composable
private fun SheetCard(
    motion: SheetMotion, look: SheetLook, release: suspend (Float) -> Unit, pageHeight: Int, over: Int, content: @Composable ColumnScope.() -> Unit,
) {
    val keyboard = WindowInsets.ime
    val let by rememberUpdatedState(release)
    val scroll = remember(motion) { SheetScroll(motion) { let(it) } }
    // Where the card ends: a two-detent sheet is laid out at its full height
    // and floats 8dp short of the bottom at medium. Docking takes the lower
    // edge past the screen's.
    fun Density.cut(): Float {
        val inset = look.inset.value
        val docked = 1f - (inset / 8.dp).coerceIn(0f, 1f)
        return pageHeight - keyboard.getBottom(this) - motion.top - inset.toPx() + docked * RADIUS.toPx()
    }
    val taken = WindowInsets.statusBars.union(keyboard)
    Box(
        // What the sheet itself keeps clear of; the bar at the bottom is the content's.
        Modifier.consumeWindowInsets(taken).then(if (look.twoDetent) Modifier.graphicsLayer { clip = true; shape = CutCard(cut(), RADIUS.toPx()) } else Modifier.clip(RoundedCornerShape(RADIUS)))
            .drawBehind { drawRect(if (look.twoDetent) look.fill.value else look.background) }
            .nestedScroll(scroll)
            .draggable(rememberDraggableState { motion.drag(it) }, Orientation.Vertical, startDragImmediately = motion.flying, onDragStopped = { let(it) }),
    ) {
        Column(
            Modifier.fillMaxWidth()
                .layout { m, c ->
                    val p = m.measure(c.copy(minHeight = 0, maxHeight = (c.maxHeight - over).coerceAtLeast(0)))
                    layout(p.width, p.height + over) { p.place(0, 0) }
                }
                // A short list still rests at medium height, empty below.
                .then(if (look.twoDetent) Modifier.heightIn(min = look.mediumHeight + 16.dp) else Modifier),
        ) {
            if (look.grabber) SheetGrabber()
            SheetInside(look.grabber, look.medium, look.floating, look.floatingFill, look.background, cut = { if (motion.hasMedium) motion.cut + look.inset.value.toPx() else 0f }) {
                if (look.medium) Column(Modifier.height(look.mediumHeight - if (look.grabber) 14.dp else 0.dp)) { content() }
                else content()
            }
        }
        // Its own layer, or each step of it would record the content again.
        Box(
            Modifier.matchParentSize().graphicsLayer().drawBehind {
                // Dark glass has a 1pt light rim (measured (78,81,89) at the
                // edge); it fades as the card docks.
                val inset = look.inset.value
                if (look.twoDetent && look.dark && inset > 0.dp) drawRoundRect(
                    Color(0xFF4A4D55), size = Size(size.width, minOf(size.height, cut())), cornerRadius = CornerRadius(RADIUS.toPx()),
                    alpha = (inset / 8.dp).coerceIn(0f, 1f), style = Stroke(2.dp.toPx()),
                )
                val d = look.covered.value
                if (d > 0f) drawRect(Color.Black, alpha = d)
            },
        )
    }
}

private val RADIUS = 38.dp
private val BACK_IN = 48.dp
/** The system's own back gestures ease like this. */
private val BACK_EASE = CubicBezierEasing(0.1f, 0.1f, 0f, 1f)
