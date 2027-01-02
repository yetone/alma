// A picture file's page. Two fingers or a double tap zoom it where it is,
// one finger moves it once it is larger than the page, and a tap opens it
// full screen.

package me.yetone.alma.artifacts

import android.graphics.Bitmap
import androidx.compose.animation.core.Animatable
import androidx.compose.animation.core.AnimationSpec
import androidx.compose.animation.core.tween
import androidx.compose.foundation.gestures.awaitEachGesture
import androidx.compose.foundation.gestures.awaitFirstDown
import androidx.compose.foundation.gestures.calculateCentroid
import androidx.compose.foundation.gestures.calculatePan
import androidx.compose.foundation.gestures.calculateZoom
import androidx.compose.foundation.gestures.detectTapGestures
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.Stable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clipToBounds
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.input.pointer.PointerInputScope
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.input.pointer.positionChanged
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.onClick
import androidx.compose.ui.semantics.role
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.unit.IntSize
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.CoroutineStart
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import me.yetone.alma.design.LocalReduceMotion
import me.yetone.alma.design.Motion
import me.yetone.alma.design.Theme
import me.yetone.alma.support.Haptics
import me.yetone.alma.support.ImageCache
import me.yetone.alma.support.PlayingImage
import java.io.File
import kotlin.math.max
import kotlin.math.min

/** How large the page's picture is, times its fitted size, and how far its
 *  middle is from the page's. */
@Stable
internal class PictureZoom {
    val scale = Animatable(1f)
    val x = Animatable(0f)
    val y = Animatable(0f)
    /** From the second finger's touch until the picture is back at its fitted size. */
    var wanted by mutableStateOf(false)

    fun put(scope: CoroutineScope, s: Float, at: Offset) {
        scope.launch(start = CoroutineStart.UNDISPATCHED) { scale.snapTo(s) }
        scope.launch(start = CoroutineStart.UNDISPATCHED) { x.snapTo(at.x) }
        scope.launch(start = CoroutineStart.UNDISPATCHED) { y.snapTo(at.y) }
    }

    fun rest(scope: CoroutineScope, s: Float, at: Offset, spec: AnimationSpec<Float>) {
        wanted = s > 1f
        scope.launch { scale.animateTo(s, spec) }
        scope.launch { x.animateTo(at.x, spec) }
        scope.launch { y.animateTo(at.y, spec) }
    }

    companion object {
        /** Four times, and for a long narrow one enough to read it: twice as
         *  wide (or as tall) as the page. */
        fun largest(picture: Size, page: IntSize): Float =
            if (picture.width <= 0f || picture.height <= 0f) 4f
            else min(40f, max(4f, 2f * max(page.width / picture.width, page.height / picture.height)))

        /** Where [at] may be: the picture covers the page, or stays in its middle. */
        fun held(at: Offset, s: Float, picture: Size, page: IntSize): Offset {
            val x = max(0f, (picture.width * s - page.width) / 2)
            val y = max(0f, (picture.height * s - page.height) / 2)
            return Offset(at.x.coerceIn(-x, x), at.y.coerceIn(-y, y))
        }
    }
}

@Composable
internal fun PicturePage(picture: PictureFile, img: Bitmap, name: String, file: File?, onOpen: () -> Unit) {
    val page = picture.room
    LaunchedEffect(page, file) { if (file != null) picture.fill(file) }
    if (page.width <= 0 || page.height <= 0) return
    val density = LocalDensity.current
    val fitted = with(density) {
        val ratio = min((page.width - Theme.Spacing.gutter.toPx() * 2) / img.width, (page.height - 32.dp.toPx()) / img.height)
        Size(img.width * ratio, img.height * ratio)
    }
    val zoom = remember(picture) { PictureZoom() }
    val scope = rememberCoroutineScope()
    val settle: AnimationSpec<Float> = if (LocalReduceMotion.current) tween(150) else Motion.settle()
    val open by rememberUpdatedState(onOpen)
    val rest by rememberUpdatedState(fitted)

    // The pixels a zoomed one shows, let go of once it isn't.
    var sharp by remember(picture) { mutableStateOf<Bitmap?>(null) }
    LaunchedEffect(zoom.wanted, page, file, img) {
        if (zoom.wanted && file != null) {
            sharp = ImageCache.page("", null, page.width, page.height, PictureZoom.largest(fitted, page), img, file)
        } else if (sharp != null) {
            // Back at rest first: the change isn't seen there.
            delay(700)
            sharp = null
        }
    }
    // The page turned or grew under a zoomed picture.
    LaunchedEffect(page, fitted) {
        val s = zoom.scale.value.coerceIn(1f, PictureZoom.largest(fitted, page))
        zoom.put(scope, s, PictureZoom.held(Offset(zoom.x.value, zoom.y.value), s, fitted, page))
    }

    Box(
        Modifier.fillMaxSize().clipToBounds()
            .pointerInput(zoom) {
                detectTapGestures(
                    onTap = { if (zoom.scale.value <= 1.02f && on(it, rest)) open() },
                    onDoubleTap = { at ->
                        Haptics.selection()
                        if (zoom.scale.value > 1.02f) {
                            zoom.rest(scope, 1f, Offset.Zero, settle)
                        } else {
                            // A narrow one goes to the page's width, where its lines are read.
                            val s = max(2.5f, size.width / rest.width).coerceAtMost(PictureZoom.largest(rest, size))
                            val from = at - middle()
                            zoom.rest(scope, s, PictureZoom.held(from - from * s, s, rest, size), settle)
                        }
                    },
                )
            }
            .pointerInput(zoom) { zooms(zoom, scope, settle) { rest } },
        contentAlignment = Alignment.Center,
    ) {
        PlayingImage(
            sharp ?: img, picture.moving, name,
            modifier = Modifier
                .size(with(density) { fitted.width.toDp() }, with(density) { fitted.height.toDp() })
                .graphicsLayer {
                    scaleX = zoom.scale.value
                    scaleY = zoom.scale.value
                    translationX = zoom.x.value
                    translationY = zoom.y.value
                    clip = true
                    shape = RoundedCornerShape(12.dp / max(zoom.scale.value, 0.1f))
                }
                .semantics {
                    role = Role.Image
                    onClick { open(); true }
                },
        )
    }
}

private fun PointerInputScope.middle() = Offset(size.width / 2f, size.height / 2f)

private fun PointerInputScope.on(at: Offset, picture: Size): Boolean {
    val from = at - middle()
    return from.x in -picture.width / 2..picture.width / 2 && from.y in -picture.height / 2..picture.height / 2
}

/** Two fingers zoom about where they are, and one moves a zoomed picture. At
 *  rest one finger is the page's: it goes back, or pulls the sheet down. */
private suspend fun PointerInputScope.zooms(zoom: PictureZoom, scope: CoroutineScope, settle: AnimationSpec<Float>, picture: () -> Size) {
    // Less than the sheet waits for before it takes a drag.
    val slop = 6.dp.toPx()
    awaitEachGesture {
        val down = awaitFirstDown(requireUnconsumed = false)
        var pinched = false
        var moved = false
        do {
            val event = awaitPointerEvent()
            val fingers = event.changes.count { it.pressed }
            val s = zoom.scale.value
            val at = Offset(zoom.x.value, zoom.y.value)
            if (fingers >= 2) {
                pinched = true
                zoom.wanted = true
                val most = PictureZoom.largest(picture(), size)
                val next = (s * event.calculateZoom()).coerceIn(0.7f, most * 1.3f)
                val focus = event.calculateCentroid(useCurrent = false) - middle()
                zoom.put(scope, next, focus + event.calculatePan() - (focus - at) * (next / s))
                event.changes.forEach { it.consume() }
            } else if (fingers == 1 && (pinched || s > 1.02f)) {
                val change = event.changes.first { it.pressed }
                if (!moved && !pinched && (change.position - down.position).getDistance() < slop) continue
                moved = true
                if (s > 1.02f) zoom.put(scope, s, PictureZoom.held(at + event.calculatePan(), s, picture(), size))
                if (change.positionChanged()) change.consume()
            }
        } while (event.changes.any { it.pressed })
        if (!pinched) return@awaitEachGesture
        val s = zoom.scale.value.coerceIn(1f, PictureZoom.largest(picture(), size))
        if (s <= 1.02f) zoom.rest(scope, 1f, Offset.Zero, settle)
        else zoom.rest(scope, s, PictureZoom.held(Offset(zoom.x.value, zoom.y.value), s, picture(), size), settle)
    }
}
