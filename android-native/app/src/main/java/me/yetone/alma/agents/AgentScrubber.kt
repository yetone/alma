// The scrubber at the Agents list's right edge: hold its handle and a grid
// of time × project opens under the finger. Up and down picks a stretch of
// time, left picks a project; letting go lands the list there.
// Port of Agents/AgentScrubber.swift.

package me.yetone.alma.agents

import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.core.snap
import androidx.compose.animation.core.tween
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.scaleIn
import androidx.compose.animation.scaleOut
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.gestures.awaitEachGesture
import androidx.compose.foundation.gestures.awaitFirstDown
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.offset
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.wrapContentHeight
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.composed
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Shape
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.TransformOrigin
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.layout.layout
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import me.yetone.alma.design.IosFont
import me.yetone.alma.design.LocalReduceMotion
import me.yetone.alma.design.Motion
import me.yetone.alma.design.T
import me.yetone.alma.design.Theme
import me.yetone.alma.design.LocalDark
import me.yetone.alma.design.LocalHaze
import me.yetone.alma.design.hasSource
import me.yetone.alma.design.softShadow
import dev.chrisbanes.haze.HazeStyle
import dev.chrisbanes.haze.HazeTint
import dev.chrisbanes.haze.hazeEffect
import me.yetone.alma.design.semibold
import me.yetone.alma.design.medium
import me.yetone.alma.support.Haptics
import me.yetone.alma.support.L10n
import kotlin.math.floor
import kotlin.math.max
import kotlin.math.min

private val AllWidth = 128.dp
private val ColumnWidth = 30.dp
private val Gap = 4.dp
private val Pad = 6.dp
/** As tall as a row, so the logos keep the squares' step. */
private val HeaderHeight = 28.dp
private val LogoSize = 18.dp
private val Radius = 20.dp

/**
 * Liquid Glass for the scrubber, lighter than `floatingChrome`: the list
 * shows through, blurred, under a thin tint, with a bright rim along the
 * top and a soft lift, so it floats over the page rather than sitting on it
 * as a slab. With nothing to blur (no source, or Android before 12) a pane
 * of the same tone stands in.
 */
private fun Modifier.scrubGlass(shape: Shape): Modifier = composed {
    val dark = LocalDark.current
    val state = LocalHaze.current
    val base = if (dark) Color(0xFF1B1E23) else Color.White
    // Light casts no shadow; a --line hairline parts it from the page.
    val lifted = this.softShadow(shape, if (dark) 0.3f else 0f, 24.dp, 8.dp)
        .then(if (dark) Modifier else Modifier.border(me.yetone.alma.design.hairlineWidth, Theme.Palette.border, shape)).clip(shape)
    val pane = if (state != null && state.hasSource) lifted.hazeEffect(
        state,
        HazeStyle(
            backgroundColor = if (dark) Theme.Surface.background else base,
            tints = listOf(HazeTint(base.copy(alpha = if (dark) 0.42f else 0.5f))),
            blurRadius = 20.dp,
            noiseFactor = 0f,
        ),
    ) { inputScale = me.yetone.alma.design.WideBlurInput } else lifted.background(base.copy(alpha = 0.94f))
    pane.border(
        1.dp,
        Brush.verticalGradient(
            if (dark) listOf(Color.White.copy(alpha = 0.2f), Color.White.copy(alpha = 0.05f))
            else listOf(Color.White.copy(alpha = 0.9f), Color.Black.copy(alpha = 0.05f)),
        ),
        shape,
    )
}

/** The projects' logos over their columns; none when the times are the only
 *  column. */
private fun scrubHead(grid: AgentScrubGrid): Dp = if (grid.columns.size > 1) HeaderHeight else 0.dp

private data class ScrubCell(val row: Int, val column: Int)

/** The scrubber over the list: a thin handle at the right edge, vertically
 *  centred; pressed and dragged, the grid. `pick` gets the chat to land
 *  on, the stretch of time and the project (null id: every project);
 *  `logo` is a project's logo, null for one without. */
@Composable
internal fun AgentScrubber(
    grid: AgentScrubGrid,
    modifier: Modifier = Modifier,
    logo: (workspaceID: String) -> ImageBitmap? = { null },
    pick: (tabID: String, row: AgentScrubGrid.Row, column: AgentScrubGrid.Column) -> Unit,
) {
    var active by remember { mutableStateOf(false) }
    var cell by remember { mutableStateOf<ScrubCell?>(null) }
    val reduceMotion = LocalReduceMotion.current
    val currentGrid by rememberUpdatedState(grid)
    val currentPick by rememberUpdatedState(pick)
    // A tick for each cell the finger crosses.
    LaunchedEffect(cell) { if (cell != null) Haptics.selection() }
    // ALMA_DEV_HERDR_SCRUB=<row>,<column>: the panel open on that cell.
    LaunchedEffect(Unit) {
        val v = me.yetone.alma.support.DevFlags.env("ALMA_DEV_HERDR_SCRUB")?.split(",")?.mapNotNull { it.trim().toIntOrNull() } ?: return@LaunchedEffect
        if (v.size != 2 || v[0] !in grid.rows.indices || v[1] !in grid.columns.indices) return@LaunchedEffect
        active = true
        cell = grid.nearestFilled(v[0], v[1])?.let { ScrubCell(it, v[1]) }
    }

    BoxWithConstraints(modifier.fillMaxSize()) {
        val density = LocalDensity.current
        val w = maxWidth
        val h = maxHeight
        val rows = max(grid.rows.size, 1)
        val head = scrubHead(grid)
        val projects = grid.columns.size - 1
        val panelWidth = Pad * 2 + AllWidth + if (projects > 0) Gap + ColumnWidth * projects else 0.dp
        val rowHeight = ((h - 80.dp - head) / rows).coerceIn(18.dp, 30.dp)
        val fullHeight = Pad * 2 + head + rowHeight * grid.rows.size
        val panelHeight = min(fullHeight.value, (h - 16.dp).value).dp
        val panelX = w - panelWidth - 6.dp
        val panelY = max(8f, ((h - fullHeight) / 2).value).dp

        /** The column's left edge inside the panel: the times at the edge
         *  (every project), then each project, the busiest nearest. */
        fun columnX(c: Int): Dp = if (c == 0) panelWidth - Pad - AllWidth else panelWidth - Pad - AllWidth - Gap - ColumnWidth * c

        /** The cell under the finger (in this box's pixels): the row by
         *  height, the column by how far left of the edge; an empty cell
         *  gives way to the nearest one filled. */
        fun hit(p: Offset): ScrubCell? = with(density) {
            val g = currentGrid
            val row = floor((p.y - (panelY + Pad + scrubHead(g)).toPx()) / rowHeight.toPx()).toInt()
            val beyond = (panelX + panelWidth - Pad - AllWidth - Gap).toPx() - p.x
            val column = if (beyond < 0 || g.columns.size < 2) 0
            else min(g.columns.size - 1, 1 + floor(beyond / ColumnWidth.toPx()).toInt())
            g.nearestFilled(row, column)?.let { ScrubCell(it, column) }
        }

        val enter = tween<Float>(200, easing = Motion.enter)
        AnimatedVisibility(
            active,
            Modifier.offset(panelX, panelY),
            enter = fadeIn(enter) + scaleIn(enter, initialScale = 0.95f, transformOrigin = TransformOrigin(1f, 0.5f)),
            exit = fadeOut(tween(150, easing = Motion.enter)) + scaleOut(tween(150, easing = Motion.enter), targetScale = 0.95f, transformOrigin = TransformOrigin(1f, 0.5f)),
        ) {
            ScrubPanel(grid, cell, logo, panelWidth, panelHeight, rowHeight, reduceMotion, ::columnX)
        }

        // On a project, the bubble left of the panel names it in full (its
        // header holds only a logo) with how many; on the times the row
        // says it all.
        var lastCell by remember { mutableStateOf<ScrubCell?>(null) }
        cell?.let { lastCell = it }
        val shownCell = lastCell
        if (shownCell != null && shownCell.column > 0 && shownCell.row in grid.rows.indices && shownCell.column in grid.columns.indices) {
            val centerY = panelY + Pad + head + rowHeight * (shownCell.row + 0.5f)
            val y by animateFloatAsState(centerY.value, if (reduceMotion) snap() else tween(120, easing = Motion.move), label = "scrub-bubble")
            AnimatedVisibility(
                active && cell != null && cell!!.column > 0,
                Modifier.offset(0.dp, y.dp - 20.dp).fillMaxWidth().height(40.dp),
                enter = fadeIn(tween(150, easing = Motion.enter)),
                exit = fadeOut(tween(120, easing = Motion.enter)),
            ) {
                Box(Modifier.fillMaxSize()) {
                    val col = grid.columns[shownCell.column]
                    val n = grid.counts[shownCell.row][shownCell.column]
                    T(
                        L10n.tr("${col.title} · $n chats"),
                        IosFont.subheadline.medium, Theme.Text.primary,
                        // Ends just left of the panel; a long one reaches over
                        // the panel's far edge rather than cut its words.
                        Modifier.layout { m, c ->
                            val p = m.measure(c.copy(minWidth = 0, maxWidth = (w - 24.dp).roundToPx().coerceAtLeast(0)))
                            val x = max(12.dp.roundToPx(), (panelX - 10.dp).roundToPx() - p.width)
                            layout(c.maxWidth, c.maxHeight) { p.place(x, (c.maxHeight - p.height) / 2) }
                        }
                            .scrubGlass(CircleShape)
                            .padding(horizontal = 12.dp, vertical = 7.dp),
                        maxLines = 1,
                    )
                }
            }
        }

        // The handle: a thin capsule in a finger-wide strip.
        val handleOrigin = with(density) { Offset((w - 22.dp).toPx(), (h / 2 - 36.dp).toPx()) }
        val handleAlpha by animateFloatAsState(if (active) 0f else 0.45f, tween(150, easing = Motion.enter), label = "scrub-handle")
        Box(
            Modifier.offset(w - 22.dp, h / 2 - 36.dp).size(22.dp, 72.dp)
                .semantics { contentDescription = L10n.tr("Jump by Time and Project") }
                .pointerInput(Unit) {
                    awaitEachGesture {
                        val down = awaitFirstDown(requireUnconsumed = false)
                        down.consume()
                        active = true
                        cell = hit(down.position + handleOrigin)
                        try {
                            while (true) {
                                val e = awaitPointerEvent()
                                val ch = e.changes.firstOrNull { it.id == down.id } ?: break
                                ch.consume()
                                val p = ch.position + handleOrigin
                                if (!ch.pressed) {
                                    val at = hit(p)
                                    active = false
                                    cell = null
                                    val g = currentGrid
                                    val tab = at?.let { g.first.getOrNull(it.row)?.getOrNull(it.column) }
                                    if (at != null && tab != null) currentPick(tab, g.rows[at.row], g.columns[at.column])
                                    break
                                }
                                cell = hit(p)
                            }
                        } finally {
                            active = false
                            cell = null
                        }
                    }
                },
            contentAlignment = Alignment.Center,
        ) {
            Box(Modifier.size(4.dp, 40.dp).background(Theme.Text.secondary.copy(alpha = handleAlpha), CircleShape))
        }
    }
}

/** Reads like a menu: a row per stretch of time with its count, the row
 *  under the finger lit across the panel, and a small heat square per
 *  project where that project had chats. Over its column a project wears its
 *  logo; one without keeps a short name: a letter's tile would read as one
 *  more square of the grid, and two projects may share a letter. */
@Composable
private fun ScrubPanel(
    grid: AgentScrubGrid,
    cell: ScrubCell?,
    logo: (workspaceID: String) -> ImageBitmap?,
    width: Dp,
    height: Dp,
    rowHeight: Dp,
    reduceMotion: Boolean,
    columnX: (Int) -> Dp,
) {
    val head = scrubHead(grid)
    val peak = max(grid.counts.maxOfOrNull { r -> r.drop(1).maxOrNull() ?: 0 } ?: 0, 1).toFloat()
    val square = min((rowHeight - 12.dp).value, (ColumnWidth - 14.dp).value).dp
    val shape = RoundedCornerShape(Radius)
    fun rowY(r: Int): Dp = Pad + head + rowHeight * r
    Box(
        Modifier.size(width, height).scrubGlass(shape),
    ) {
        val accent = Theme.accent
        val primary = Theme.Text.primary
        val secondary = Theme.Text.secondary
        if (cell != null) {
            val y by animateFloatAsState(rowY(cell.row).value, if (reduceMotion) snap() else tween(90, easing = Motion.move), label = "scrub-lit")
            Box(
                Modifier.offset(Pad, y.dp).size(width - Pad * 2, rowHeight)
                    .background(primary.copy(alpha = 0.07f), RoundedCornerShape(min((Radius - Pad).value, rowHeight.value / 2).dp)),
            )
        }
        grid.columns.forEachIndexed { c, col ->
            val x0 = columnX(c)
            val onColumn = cell?.column == c
            val mark = if (head > 0.dp) col.workspaceID?.let(logo) else null
            if (mark != null) {
                Box(Modifier.offset(x0, Pad).size(ColumnWidth, head), contentAlignment = Alignment.Center) {
                    WorkspaceTile(mark, col.title, Modifier.alpha(if (onColumn || (cell?.column ?: 0) == 0) 1f else 0.4f), LogoSize)
                }
            } else if (head > 0.dp) {
                T(
                    if (c == 0) L10n.tr(col.title) else scrubShortName(col.title),
                    if (onColumn) IosFont.caption2.semibold else IosFont.caption2,
                    if (onColumn) primary else secondary,
                    Modifier.offset(if (c == 0) x0 + 10.dp else x0, Pad).width(if (c == 0) AllWidth - 20.dp else ColumnWidth).height(head).wrapContentHeight(Alignment.CenterVertically),
                    maxLines = 1,
                    align = if (c == 0) TextAlign.Start else TextAlign.Center,
                )
            }
            grid.rows.forEachIndexed { r, row ->
                val n = grid.counts[r][c]
                val y0 = rowY(r)
                if (c == 0) {
                    Row(
                        Modifier.offset(x0, y0).size(AllWidth, rowHeight).padding(horizontal = 10.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        T(
                            L10n.tr(row.title),
                            if (cell?.row == r && onColumn) IosFont.footnote.semibold else IosFont.footnote,
                            if (n == 0) secondary else primary,
                            Modifier.weight(1f),
                            maxLines = 1,
                        )
                        if (n > 0) T("$n", IosFont.caption.copy(fontFeatureSettings = "tnum"), secondary)
                    }
                } else {
                    Box(Modifier.offset(x0, y0).size(ColumnWidth, rowHeight), contentAlignment = Alignment.Center) {
                        if (n == 0) {
                            Box(Modifier.size(3.dp).background(secondary.copy(alpha = 0.3f), CircleShape))
                        } else {
                            val sq = RoundedCornerShape(square * 0.3f)
                            Box(
                                Modifier.size(square)
                                    .background(accent.copy(alpha = 0.22f + 0.6f * n / peak), sq)
                                    .then(if (cell == ScrubCell(r, c)) Modifier.border(1.5.dp, primary, sq) else Modifier),
                            )
                        }
                    }
                }
            }
        }
    }
}
