// The SF Symbols the laptop deck (artifacts/ScreenLaptopDeck.kt and
// ScreenLaptopKeyboard.kt) uses that the main map in Sym.kt has no glyph
// for. Same recipe as SimulatorSymbols.kt: Lucide outlines (rects and
// circles written out as paths), 24-unit viewport, SYM_STROKE round-capped;
// the media keys' transport symbols are drawn solid. `symbol()` falls back
// here before its question mark.

package me.yetone.alma.design

import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.StrokeJoin
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.graphics.vector.addPathNodes
import androidx.compose.ui.unit.dp

internal object DeckSymbols {
    private val ink = SolidColor(Color.Black)

    private fun icon(name: String, strokes: List<String>, fills: List<String> = emptyList(), mirrored: Boolean = false): ImageVector =
        ImageVector.Builder(name, 24.dp, 24.dp, 24f, 24f).apply {
            if (mirrored) addGroup(scaleX = -1f, pivotX = 12f)
            for (d in fills) addPath(addPathNodes(d), fill = ink)
            for (d in strokes) addPath(addPathNodes(d), stroke = ink, strokeLineWidth = SYM_STROKE, strokeLineCap = StrokeCap.Round, strokeLineJoin = StrokeJoin.Round)
            if (mirrored) clearGroup()
        }.build()

    private fun rect(x: Float, y: Float, w: Float, h: Float, r: Float) =
        "M${x + r} ${y}H${x + w - r}A$r $r 0 0 1 ${x + w} ${y + r}V${y + h - r}A$r $r 0 0 1 ${x + w - r} ${y + h}" +
            "H${x + r}A$r $r 0 0 1 $x ${y + h - r}V${y + r}A$r $r 0 0 1 ${x + r} ${y}Z"

    private fun circle(cx: Float, cy: Float, r: Float) =
        "M${cx - r} ${cy}A$r $r 0 1 0 ${cx + r} ${cy}A$r $r 0 1 0 ${cx - r} ${cy}Z"

    private const val SPEAKER = "M11 4.702a.705.705 0 0 0-1.203-.498L6.413 7.587A1.4 1.4 0 0 1 5.416 8H3a1 1 0 0 0-1 1v6a1 1 0 0 0 1 1h2.416a1.4 1.4 0 0 1 .997.413l3.383 3.384A.705.705 0 0 0 11 19.298z"

    private val Smile by lazy { icon("smile", listOf(circle(12f, 12f, 10f), "M8 14s1.5 2 4 2 4-2 4-2", "M9 9h.01", "M15 9h.01")) }
    /** Half filled: the deck's light or dark look. */
    private val HalfCircle by lazy { icon("circle-half", listOf(circle(12f, 12f, 10f)), listOf("M12 2a10 10 0 0 0 0 20z")) }
    private val ZoomIn by lazy { icon("zoom-in", listOf(circle(11f, 11f, 8f), "M21 21l-4.35-4.35", "M11 8v6", "M8 11h6")) }
    private val Touchpad by lazy { icon("touchpad", listOf(rect(2f, 4f, 20f, 16f, 2f), "M2 14h20", "M12 20v-6")) }
    /** Lucide's wrap-text. */
    private val WrapLines by lazy { icon("wrap-lines", listOf("M3 6h18", "M3 12h15a3 3 0 1 1 0 6h-4", "M16 16l-2 2l2 2", "M3 18h7")) }
    private val Portrait by lazy { icon("rectangle-portrait", listOf(rect(6f, 2f, 12f, 20f, 2f))) }
    /** Mission Control: a window over two, as rectangle.3.group. */
    private val Mission by lazy {
        icon("rectangle-3-group", listOf(rect(5f, 3f, 14f, 9f, 1.5f), rect(2f, 15f, 9f, 6f, 1.5f), rect(13f, 15f, 9f, 6f, 1.5f)))
    }
    private val Grid by lazy {
        icon("layout-grid", listOf(rect(3f, 3f, 7f, 7f, 1f), rect(14f, 3f, 7f, 7f, 1f), rect(14f, 14f, 7f, 7f, 1f), rect(3f, 14f, 7f, 7f, 1f)))
    }
    private val Viewfinder by lazy {
        icon("scan", listOf("M3 7V5a2 2 0 0 1 2-2h2", "M17 3h2a2 2 0 0 1 2 2v2", "M21 17v2a2 2 0 0 1-2 2h-2", "M7 21H5a2 2 0 0 1-2-2v-2", circle(12f, 12f, 3f)))
    }
    private val Backward by lazy { icon("backward", emptyList(), listOf("M11 18.5L2.5 12L11 5.5Z", "M21.5 18.5L13 12L21.5 5.5Z")) }
    private val Forward by lazy { icon("forward", emptyList(), listOf("M13 18.5L21.5 12L13 5.5Z", "M2.5 18.5L11 12L2.5 5.5Z")) }
    private val PlayPause by lazy {
        icon("playpause", emptyList(), listOf("M2.5 5.5L12 12L2.5 18.5Z", rect(14f, 5.5f, 3f, 13f, 1f), rect(19f, 5.5f, 3f, 13f, 1f)))
    }
    // Outlined, as SimulatorSymbols draws speaker.wave.2.fill and speaker.slash.fill.
    private val SpeakerWave1 by lazy { icon("volume-1", listOf(SPEAKER, "M16 9a5 5 0 0 1 0 6")) }
    private val SpeakerWave3 by lazy { icon("volume-2", listOf(SPEAKER, "M16 9a5 5 0 0 1 0 6", "M19.364 18.364a9 9 0 0 0 0-12.728")) }
    /** ⌦: delete.left, mirrored. */
    private val DeleteRight by lazy {
        icon("delete-right", listOf("M10 5A2 2 0 0 0 8.656 5.519L2.328 11.259A1 1 0 0 0 2.328 12.74L8.656 18.481A2 2 0 0 0 10 19L20 19A2 2 0 0 0 22 17L22 7A2 2 0 0 0 20 5ZM12 9L18 15M18 9L12 15"), mirrored = true)
    }
    private val TriLeft by lazy { icon("tri-left", emptyList(), listOf("M7 12L17 6V18Z")) }
    private val TriRight by lazy { icon("tri-right", emptyList(), listOf("M17 12L7 6V18Z")) }
    private val TriUp by lazy { icon("tri-up", emptyList(), listOf("M12 7L18 17H6Z")) }
    private val TriDown by lazy { icon("tri-down", emptyList(), listOf("M12 17L18 7H6Z")) }

    // The herdr chat's Ship menu and apps popover (agents/AgentPaneView.kt).
    private val Diff by lazy { icon("diff", listOf("M12 3v14", "M5 10h14", "M5 21h14")) }
    private val Eye by lazy {
        icon("eye", listOf("M2.062 12.348a1 1 0 0 1 0-.696 10.75 10.75 0 0 1 19.876 0 1 1 0 0 1 0 .696 10.75 10.75 0 0 1-19.876 0", circle(12f, 12f, 3f)))
    }
    private val ArrowUpToLine by lazy { icon("arrow-up-to-line", listOf("M5 3h14", "M18 13l-6-6-6 6", "M12 7v14")) }

    // The full-screen keys row (artifacts/ScreenQuickRow.kt).
    /** Tab: Lucide arrow-right-to-line. */
    private val ArrowRightToLine by lazy { icon("arrow-right-to-line", listOf("M17 12H3", "M11 18l6-6-6-6", "M21 5v14")) }
    /** New tab: Lucide copy-plus. */
    private val CopyPlus by lazy {
        icon("copy-plus", listOf("M15 12v6", "M12 15h6", rect(8f, 8f, 14f, 14f, 2f), "M4 16c-1.1 0-2-.9-2-2V4c0-1.1.9-2 2-2h10c1.1 0 2 .9 2 2"))
    }
    /** Display mode / aspect ratio: rounded frame with opposing corner brackets. */
    private val AspectRatio by lazy {
        icon("aspectratio", listOf(rect(2f, 4f, 20f, 16f, 2.5f), "M6.5 11V8.5H9", "M17.5 13v2.5H15"))
    }

    operator fun get(name: String): ImageVector? = when (name) {
        "aspectratio" -> AspectRatio
        "square.grid.2x2" -> Grid
        "wrap.lines" -> WrapLines
        "plus.forwardslash.minus" -> Diff
        "eye" -> Eye
        "arrow.up.to.line" -> ArrowUpToLine
        "arrow.right.to.line" -> ArrowRightToLine
        "plus.square.on.square" -> CopyPlus
        "gearshape.fill" -> SymIcons.Settings
        "macwindow.on.rectangle" -> SymIcons.MacWindow
        "face.smiling" -> Smile
        "circle.lefthalf.filled" -> HalfCircle
        "plus.magnifyingglass" -> ZoomIn
        "rectangle.and.hand.point.up.left" -> Touchpad
        "rectangle.portrait" -> Portrait
        "rectangle.3.group" -> Mission
        "square.grid.3x3" -> Grid
        "camera.viewfinder" -> Viewfinder
        "backward.fill" -> Backward
        "forward.fill" -> Forward
        "playpause.fill" -> PlayPause
        "speaker.wave.1.fill" -> SpeakerWave1
        "speaker.wave.3.fill" -> SpeakerWave3
        "delete.right" -> DeleteRight
        "arrowtriangle.left.fill" -> TriLeft
        "arrowtriangle.right.fill" -> TriRight
        "arrowtriangle.up.fill" -> TriUp
        "arrowtriangle.down.fill" -> TriDown
        else -> null
    }
}
