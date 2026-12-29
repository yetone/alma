// Visual progress indicators for Android file downloads: a determinate arc
// ring (matching ComposerContextRing), a slim bar (matching DesktopUpdate and
// VoiceInputSettings), and a centered full-page loader for file previews.

package me.yetone.alma.design

import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.core.tween
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import me.yetone.alma.networking.DownloadProgress

/**
 * Determinate circular arc when [progress] has a known fraction (`0f..1f`);
 * falls back to [Spinner] while waiting for headers or on chunked transfers.
 */
@Composable
fun DownloadRing(
    progress: DownloadProgress?,
    modifier: Modifier = Modifier,
    size: Dp = 16.dp,
    color: Color = Theme.accent,
    trackColor: Color = color.copy(alpha = 0.22f),
    indeterminateColor: Color = Sys.secondaryLabel,
) {
    val fraction = progress?.fraction
    if (fraction == null) {
        Spinner(size, indeterminateColor, modifier)
        return
    }
    val reduce = LocalReduceMotion.current
    val animated by animateFloatAsState(
        targetValue = fraction.coerceIn(0f, 1f),
        animationSpec = tween(if (reduce) 0 else 120, easing = Motion.move),
        label = "download-ring",
    )
    Canvas(modifier.size(size)) {
        val stroke = maxOf(1.5.dp.toPx(), this.size.minDimension * 0.13f)
        val inset = stroke / 2f
        val box = Size(this.size.width - stroke, this.size.height - stroke)
        drawArc(trackColor, 0f, 360f, false, Offset(inset, inset), box, style = Stroke(stroke))
        val sweep = animated * 360f
        if (sweep > 0f) {
            drawArc(color, -90f, sweep, false, Offset(inset, inset), box, style = Stroke(stroke, cap = StrokeCap.Round))
        }
    }
}

/** Slim horizontal fill bar rendered only while transfer fraction is determinate. */
@Composable
fun DownloadBar(
    progress: DownloadProgress?,
    modifier: Modifier = Modifier,
    color: Color = Theme.accent,
    trackColor: Color = Sys.gray5,
    height: Dp = 2.5.dp,
) {
    val fraction = progress?.fraction ?: return
    val reduce = LocalReduceMotion.current
    val animated by animateFloatAsState(
        targetValue = fraction.coerceIn(0f, 1f),
        animationSpec = tween(if (reduce) 0 else 120, easing = Motion.move),
        label = "download-bar",
    )
    Box(
        modifier
            .fillMaxWidth()
            .height(height)
            .clip(RoundedCornerShape(height / 2))
            .background(trackColor),
    ) {
        Box(
            Modifier
                .fillMaxWidth(animated)
                .fillMaxHeight()
                .background(color),
        )
    }
}

/** Full-page centered loader for file previews and in-app document readers. */
@Composable
fun DownloadLoadingView(progress: DownloadProgress?, modifier: Modifier = Modifier) {
    Column(
        modifier,
        horizontalAlignment = Alignment.CenterHorizontally,
        verticalArrangement = Arrangement.spacedBy(10.dp),
    ) {
        DownloadRing(progress, size = 34.dp)
        if (progress != null) {
            T(progress.label(), IosFont.footnote.copy(fontFeatureSettings = "tnum"), Theme.Text.secondary, maxLines = 1)
            if (progress.fraction != null) {
                DownloadBar(progress, height = 3.dp, modifier = Modifier.width(160.dp))
            }
        }
    }
}
