package me.yetone.alma.agents

import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.FilterQuality
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.unit.Dp
import me.yetone.alma.design.LocalDark
import java.util.Collections
import java.util.WeakHashMap

/** How a project's logo stands on the page. Most are drawn as they are; a
 *  black mark with nothing behind it is gone on a dark page, and a white one
 *  on a light page, so there it gets a plate. The desktop (hds_logo_tone.go)
 *  and iOS (LogoTone.swift) decide the same way. */
internal enum class LogoTone {
    /** Reads on either. */
    Plain,
    /** Needs a light page. */
    Black,
    /** Needs a dark page. */
    White;

    /** The ground a logo of this tone needs on a dark or light page. */
    fun plate(dark: Boolean): Color? = when {
        this == Black && dark -> Color.White
        this == White && !dark -> Color(0xFF1C1C1E)
        else -> null
    }

    companion object {
        /** Worked out once for each picture. */
        private val known = Collections.synchronizedMap(WeakHashMap<ImageBitmap, LogoTone>())

        fun of(icon: ImageBitmap): LogoTone = known[icon] ?: run {
            val px = IntArray(icon.width * icon.height)
            // A picture that can't be read is drawn as it is.
            val tone = try { icon.readPixels(px); of(px) } catch (_: RuntimeException) { Plain }
            known[icon] = tone
            tone
        }

        /** Of ARGB pixels. A logo that covers its square brings its own
         *  ground. Of the others, one with next to nothing (3%) lighter than
         *  a dark grey is black, one with next to nothing darker than a light
         *  grey is white. */
        fun of(px: IntArray): LogoTone {
            var cover = 0.0
            var light = 0.0
            var dark = 0.0
            for (p in px) {
                val a = (p ushr 24) / 255.0
                if (a == 0.0) continue
                val l = (0.2126 * (p shr 16 and 0xFF) + 0.7152 * (p shr 8 and 0xFF) + 0.0722 * (p and 0xFF)) / 255
                cover += a
                if (l > 0.35) light += a
                if (l < 0.65) dark += a
            }
            return when {
                cover == 0.0 || cover > 0.9 * px.size -> Plain
                light < 0.03 * cover -> Black
                dark < 0.03 * cover -> White
                else -> Plain
            }
        }
    }
}

/** A project's logo in a square of [size], on a plate where the page would
 *  swallow it. */
@Composable
internal fun LogoPicture(icon: ImageBitmap, contentDescription: String?, size: Dp, radius: Dp, modifier: Modifier = Modifier) {
    val plate = LogoTone.of(icon).plate(LocalDark.current)
    Image(
        icon, contentDescription = contentDescription,
        modifier = modifier.size(size).clip(RoundedCornerShape(radius))
            .then(if (plate != null) Modifier.background(plate).padding(size * 0.12f) else Modifier),
        contentScale = ContentScale.Fit, filterQuality = FilterQuality.High,
    )
}
