// What a chat shows between its words has one look, a row: one line, on a
// surface of its own or together with the others of its kind. The herdr
// chats a reply handed work to (PersonalHerdrCard.kt), the files it sent and
// the pages it names (EndResourceCards.kt, AgentSentFiles.kt), an agent's
// background jobs, its commands and its teammates' messages
// (AgentChatItems.kt). A row says what the thing is on the left and how it
// stands on the right. Port of Chat/ReplyRows.swift.

package me.yetone.alma.chat

import androidx.compose.animation.animateContentSize
import androidx.compose.animation.core.Animatable
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.core.tween
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.interaction.PressInteraction
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.RowScope
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.wrapContentHeight
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.ReadOnlyComposable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.remember
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.composed
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.draw.rotate
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.text.withStyle
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import kotlinx.coroutines.launch
import me.yetone.alma.design.IosFont
import me.yetone.alma.design.LocalDark
import me.yetone.alma.design.Motion
import me.yetone.alma.design.Sym
import me.yetone.alma.design.T
import me.yetone.alma.design.Theme
import me.yetone.alma.design.dyn
import me.yetone.alma.design.medium
import me.yetone.alma.design.monospaced
import me.yetone.alma.design.semibold
import me.yetone.alma.design.tabular

internal object ReplyRow {
    val pad = 14.dp
    val gap = 12.dp
    val height = 44.dp
    val shape = RoundedCornerShape(16.dp)
    private const val LINE = 20

    /** A line of a row, and its mark, as large as the reader's text. */
    val line: Dp @Composable @ReadOnlyComposable get() = with(LocalDensity.current) { LINE.sp.toDp() }
    val mark: Dp @Composable @ReadOnlyComposable get() = with(LocalDensity.current) { 16.sp.toDp() }

    private val ruleP = dyn(0xdcdce2, 0x3a3a41)
    /** Between a row's names and the one under it, and over what a row
     *  opened to. */
    val rule: Color @Composable @ReadOnlyComposable get() = ruleP.value

    class Run<T>(val items: List<T>, val rows: Boolean)

    /** Cuts a list into runs: neighbours that are rows share a surface,
     *  anything else (a picture, a widget) stands alone. */
    fun <T> runs(items: List<T>, isRow: (T) -> Boolean): List<Run<T>> {
        val out = mutableListOf<Run<T>>()
        for (item in items) {
            val row = isRow(item)
            val last = out.lastOrNull()
            if (row && last != null && last.rows) out[out.lastIndex] = Run(last.items + item, true)
            else out += Run(listOf(item), row)
        }
        return out
    }
}

/** What a row does when tapped, said by the glyph at its end. */
internal sealed interface ReplyEnd {
    data object None : ReplyEnd
    /** It opens a page of the app. */
    data object Go : ReplyEnd
    /** It leaves for the browser. */
    data object Out : ReplyEnd
    /** It opens in place. */
    data class Fold(val open: Boolean) : ReplyEnd
}

/** What rows sit on, also a longer text of the same family (a recap). */
@Composable
internal fun Modifier.replySurface(): Modifier {
    val m = fillMaxWidth().clip(ReplyRow.shape).background(Theme.Surface.card)
    // Light only: on the dark page the card's own colour is enough.
    return if (LocalDark.current) m else m.border(1.dp, Color.Black.copy(alpha = 0.05f), ReplyRow.shape)
}

/** Rows of one kind on one surface, a hairline from the names on between two. */
@Composable
internal fun <T> ReplyRows(items: List<T>, id: (T) -> Any, modifier: Modifier = Modifier, row: @Composable (T) -> Unit) {
    if (items.isEmpty()) return
    val inset = ReplyRow.pad + ReplyRow.mark + ReplyRow.gap
    Column(modifier.replySurface()) {
        items.forEachIndexed { i, item ->
            key(id(item)) {
                if (i == 0) row(item)
                else Box {
                    row(item)
                    ReplyRule(inset)
                }
            }
        }
    }
}

@Composable
private fun ReplyRule(inset: Dp, modifier: Modifier = Modifier) {
    Box(modifier.padding(start = inset).fillMaxWidth().height(0.5.dp).background(ReplyRow.rule))
}

/** A row that opens in place, on its own surface: [label] is the row,
 *  [detail] what is under it. [toggle] null: there is nothing to open. */
@Composable
internal fun ReplyFold(open: Boolean, toggle: (() -> Unit)?, modifier: Modifier = Modifier, label: @Composable () -> Unit, detail: @Composable () -> Unit) {
    Column(modifier.replySurface().animateContentSize(Motion.settleSize)) {
        Box(Modifier.rowPress(toggle != null) { toggle?.invoke() }) { label() }
        if (open) {
            ReplyRule(ReplyRow.pad)
            Box(Modifier.fillMaxWidth().padding(ReplyRow.pad)) { detail() }
        }
    }
}

/** The row's answer to a finger: a quiet fill, at once, and no motion. */
internal fun Modifier.rowPress(enabled: Boolean = true, onClick: () -> Unit): Modifier = composed {
    val source = remember { MutableInteractionSource() }
    val fill = remember { Animatable(0f) }
    val ink = Theme.Text.primary
    LaunchedEffect(source) {
        source.interactions.collect { i ->
            when (i) {
                is PressInteraction.Press -> launch { fill.snapTo(0.06f) }
                // A quick tap tells its press and its release together: the
                // fill still shows, going.
                is PressInteraction.Release, is PressInteraction.Cancel -> launch { fill.animateTo(0f, tween(200, easing = Motion.enter)) }
            }
        }
    }
    drawBehind { if (fill.value > 0f) drawRect(ink, alpha = fill.value) }.clickable(source, null, enabled, onClick = onClick)
}

/**
 * One row's look.
 *
 * [place]: where the thing is or what kind, after the title; it gives way
 * first. [fault]: what went wrong, before that, in red. [caption]: what was
 * said it is, in full under the title. [code]: a command's name, in the code
 * face. [isFile]: a name that keeps its end when it is cut. [closed]: gone,
 * nothing to open. [standing]: how it stands, on the right.
 */
@Composable
internal fun ReplyRowLabel(
    title: String,
    modifier: Modifier = Modifier,
    place: String = "",
    fault: String = "",
    caption: String = "",
    end: ReplyEnd = ReplyEnd.None,
    code: Boolean = false,
    isFile: Boolean = false,
    closed: Boolean = false,
    standing: (@Composable RowScope.() -> Unit)? = null,
    mark: @Composable () -> Unit,
) {
    val line = ReplyRow.line
    val open = end == ReplyEnd.Fold(true)
    // At the largest text sizes a line holds a few words: the title takes
    // two, and what the row says beside it goes under it.
    val tall = LocalDensity.current.fontScale > 1.5f
    Row(
        modifier.fillMaxWidth().alpha(if (closed) 0.5f else 1f).heightIn(min = ReplyRow.height)
            .padding(horizontal = ReplyRow.pad, vertical = (ReplyRow.height - 20.dp) / 2),
        horizontalArrangement = Arrangement.spacedBy(ReplyRow.gap),
        verticalAlignment = Alignment.Top,
    ) {
        Box(Modifier.height(line), contentAlignment = Alignment.Center) {
            Box(Modifier.size(ReplyRow.mark), contentAlignment = Alignment.Center) { mark() }
        }
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
            when {
                tall -> {
                    RowWords(words(title, "", "", code, open), if (open) Int.MAX_VALUE else 2)
                    val more = place.isNotEmpty() || fault.isNotEmpty()
                    if (standing != null || more) Row(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalAlignment = Alignment.CenterVertically) {
                        standing?.invoke(this)
                        if (more) RowWords(words("", place, fault, code, open), 1, Modifier.weight(1f, fill = false))
                    }
                }
                open -> Box(Modifier.heightIn(min = line), contentAlignment = Alignment.CenterStart) {
                    RowWords(words(title, place, fault, code, true), Int.MAX_VALUE)
                }
                // The name gives way in its middle, what follows it whole.
                isFile -> Row(Modifier.height(line), Arrangement.spacedBy(6.dp), Alignment.CenterVertically) {
                    RowWords(words(title, "", "", code, false), 1, Modifier.weight(1f, fill = false), TextOverflow.MiddleEllipsis)
                    if (place.isNotEmpty() || fault.isNotEmpty()) RowWords(words("", place, fault, code, false), 1)
                }
                // One text, so all of the place goes before the title loses a letter.
                else -> Box(Modifier.height(line), contentAlignment = Alignment.CenterStart) { RowWords(words(title, place, fault, code, false), 1) }
            }
            if (caption.isNotEmpty()) T(caption, IosFont.footnote, Theme.Text.secondary, Modifier.fillMaxWidth())
        }
        if (end != ReplyEnd.None || (standing != null && !tall)) {
            Row(Modifier.height(line), Arrangement.spacedBy(8.dp), Alignment.CenterVertically) {
                if (standing != null && !tall) Row(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalAlignment = Alignment.CenterVertically) { standing() }
                RowEnd(end)
            }
        }
    }
}

@Composable
private fun RowEnd(end: ReplyEnd) {
    val font = IosFont.caption2.semibold
    when (end) {
        ReplyEnd.None -> {}
        ReplyEnd.Go -> Sym("chevron.right", font, Theme.Text.tertiary)
        ReplyEnd.Out -> Sym("arrow.up.right", font, Theme.Text.tertiary)
        is ReplyEnd.Fold -> {
            val angle by animateFloatAsState(if (end.open) 180f else 0f, Motion.snappy(), label = "row-chevron")
            // Its canvas is the wider one of a menu's chevron: this size draws it
            // as large as the one of a row that opens a page.
            Sym("chevron.down", with(LocalDensity.current) { (font.fontSize * 0.76f).toDp() }, Theme.Text.tertiary, Modifier.rotate(angle))
        }
    }
}

private val lineBreaks = Regex("""\s*\n\s*""")

@Composable
private fun words(title: String, place: String, fault: String, code: Boolean, open: Boolean): AnnotatedString {
    val name: TextStyle = if (code) IosFont.subheadline.monospaced.medium else IosFont.subheadline.medium
    val rest = IosFont.footnote
    val ink = Theme.Text.primary
    val muted = Theme.Text.secondary
    val red = Theme.Status.failed
    return remember(title, place, fault, name, open, ink, muted, red) {
        buildAnnotatedString {
            // A title of several lines is one line here.
            if (title.isNotEmpty()) withStyle(name.toSpanStyle().copy(color = ink)) { append(if (open) title else title.replace(lineBreaks, " ")) }
            val gap = if (title.isEmpty()) "" else "\u2002"
            if (fault.isNotEmpty()) withStyle(rest.toSpanStyle().copy(color = red)) { append(gap + fault) }
            if (place.isNotEmpty()) withStyle(rest.toSpanStyle().copy(color = muted)) {
                append((if (fault.isEmpty()) gap else " · ") + place.replace(lineBreaks, " "))
            }
        }
    }
}

/** One line keeps the row's height whatever its script: Chinese type stands
 *  taller than its line (as `T` does it). */
@Composable
private fun RowWords(text: AnnotatedString, maxLines: Int, modifier: Modifier = Modifier, overflow: TextOverflow = TextOverflow.Ellipsis) {
    val m = if (maxLines == 1) modifier.heightIn(max = ReplyRow.line).wrapContentHeight(Alignment.CenterVertically, unbounded = true) else modifier
    Text(text, m, style = IosFont.subheadline, maxLines = maxLines, overflow = overflow)
}

/** A row's mark drawn from a symbol. */
@Composable
internal fun ReplySymbol(name: String, tint: Color = Theme.Text.secondary) {
    Sym(name, with(LocalDensity.current) { 14.sp.toDp() }, tint)
}

/** A word on the row's right side. */
@Composable
internal fun ReplyWord(text: String) {
    T(text, IosFont.footnote.tabular, Theme.Text.secondary, maxLines = 1)
}
