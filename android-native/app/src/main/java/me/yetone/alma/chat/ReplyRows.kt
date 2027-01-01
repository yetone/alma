// What a chat shows between its words has one look, a line in the text's own
// column: a mark, what it is, and how it stands, with nothing behind it. The
// herdr chats a reply handed work to (PersonalHerdrCard.kt), the files it
// sent that have no face (ReplySheets.kt) and the pages it names
// (EndResourceCards.kt, AgentSentFiles.kt), an agent's background jobs, its
// commands and its teammates' messages (AgentChatItems.kt). Port of
// Chat/ReplyRows.swift.

package me.yetone.alma.chat

import androidx.compose.animation.animateContentSize
import androidx.compose.animation.core.Animatable
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.core.tween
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
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.draw.rotate
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.layout.Layout
import androidx.compose.ui.layout.layout
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.text.withStyle
import androidx.compose.ui.unit.Constraints
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.offset
import androidx.compose.ui.unit.sp
import kotlinx.coroutines.launch
import me.yetone.alma.design.IosFont
import me.yetone.alma.design.LocalDark
import me.yetone.alma.design.Motion
import me.yetone.alma.design.Sym
import me.yetone.alma.design.T
import me.yetone.alma.design.Theme
import me.yetone.alma.design.medium
import me.yetone.alma.design.monospaced
import me.yetone.alma.design.semibold
import me.yetone.alma.design.tabular

internal object ReplyRow {
    val gap = 10.dp
    /** Over and under a line's words. */
    val air = 10.dp
    /** How far a line's answer to a finger reaches past the text's edges. */
    val out = 10.dp
    val shape = RoundedCornerShape(11.dp)
    /** What only happened is no louder than the steps' words. */
    const val QUIET = 0.72f
    private const val LINE = 20

    /** A line's height, and its mark, as large as the reader's text. */
    val line: Dp @Composable @ReadOnlyComposable get() = with(LocalDensity.current) { LINE.sp.toDp() }
    val mark: Dp @Composable @ReadOnlyComposable get() = with(LocalDensity.current) { 16.sp.toDp() }

    class Run<T>(val items: List<T>, val rows: Boolean)

    /** Cuts a list into runs: neighbours that are lines stand together,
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

/** What a line does when tapped, said by the glyph after its words. */
internal sealed interface ReplyEnd {
    data object None : ReplyEnd
    /** It opens a page of the app. */
    data object Go : ReplyEnd
    /** It leaves for the browser. */
    data object Out : ReplyEnd
    /** It opens in place. */
    data class Fold(val open: Boolean) : ReplyEnd
}

/** Lines of one kind, one under the other. */
@Composable
internal fun <T> ReplyRows(items: List<T>, id: (T) -> Any, modifier: Modifier = Modifier, row: @Composable (T) -> Unit) {
    if (items.isEmpty()) return
    Column(modifier.fillMaxWidth()) {
        for (item in items) key(id(item)) { row(item) }
    }
}

/** A line that opens in place: [label] is the line, [detail] what is under
 *  it, from the title's edge on, along a hairline that comes down from its
 *  mark. [toggle] null: there is nothing to open. */
@Composable
internal fun ReplyFold(open: Boolean, toggle: (() -> Unit)?, modifier: Modifier = Modifier, label: @Composable () -> Unit, detail: @Composable () -> Unit) {
    // Its changing height cuts what is past its edges: they are as far out
    // as a pressed line reaches.
    Column(modifier.fillMaxWidth().reach(ReplyRow.out).animateContentSize(Motion.settleSize).padding(horizontal = ReplyRow.out)) {
        Box(Modifier.rowPress(toggle != null) { toggle?.invoke() }) { label() }
        if (open) ReplyUnder { detail() }
    }
}

/** [by] wider than its place, on both sides. */
private fun Modifier.reach(by: Dp): Modifier = layout { m, c ->
    val px = by.roundToPx()
    val p = m.measure(if (c.hasBoundedWidth) c.copy(minWidth = c.minWidth + px * 2, maxWidth = c.maxWidth + px * 2) else c)
    layout(p.width - px * 2, p.height) { p.place(-px, 0) }
}

/** What hangs under a line: from the title's edge on, along the hairline. */
@Composable
internal fun ReplyUnder(content: @Composable () -> Unit) {
    // At the largest text sizes the marks are wide, and the words need the
    // room more.
    val tall = tallType
    val mark = ReplyRow.mark
    val hair = if (LocalDark.current) Color.White.copy(alpha = 0.14f) else Color.Black.copy(alpha = 0.12f)
    Box(
        Modifier.fillMaxWidth().padding(top = 2.dp, bottom = 8.dp)
            .drawBehind { drawRect(hair, Offset(if (tall) 0f else (mark / 2 - 0.5.dp).toPx(), 0f), Size(1.dp.toPx(), size.height)) }
            .padding(start = if (tall) 14.dp else mark + ReplyRow.gap),
    ) { content() }
}

/** Prose that is not the conversation's own words (a recap, a long notice):
 *  a quiet line that names it, when it has a name, and the words along the
 *  hairline a fold has. */
@Composable
internal fun ReplyAside(title: String = "", symbol: String = "", modifier: Modifier = Modifier, words: @Composable () -> Unit) {
    Column(modifier.fillMaxWidth()) {
        if (title.isNotEmpty()) ReplyRowLabel(title, quiet = true) { ReplySymbol(symbol) }
        ReplyUnder { words() }
    }
}

/** The line's answer to a finger: a quiet fill, at once, that reaches a
 *  little past the text's edges, and no motion. */
internal fun Modifier.rowPress(enabled: Boolean = true, onClick: () -> Unit): Modifier = composed {
    val source = remember { MutableInteractionSource() }
    val fill = remember { Animatable(0f) }
    val ink = Theme.Text.primary
    LaunchedEffect(source) {
        source.interactions.collect { i ->
            when (i) {
                is PressInteraction.Press -> launch { fill.snapTo(0.07f) }
                // A quick tap tells its press and its release together: the
                // fill still shows, going.
                is PressInteraction.Release, is PressInteraction.Cancel -> launch { fill.animateTo(0f, tween(200, easing = Motion.enter)) }
            }
        }
    }
    drawBehind {
        if (fill.value > 0f) {
            val out = ReplyRow.out.toPx()
            drawRoundRect(ink, Offset(-out, 0f), Size(size.width + out * 2, size.height), CornerRadius(11.dp.toPx()), alpha = fill.value)
        }
    }.clickable(source, null, enabled, onClick = onClick)
}

/**
 * One line's look. It is as wide as what it says.
 *
 * [place]: where the thing is or what kind, after the title; it gives way
 * first. [fault]: what went wrong, before that, in red. [caption]: what was
 * said it is, in full under the title. [voice]: an agent, whose standing and
 * place are a line of their own under the title, so that several can be
 * compared down one edge. [quiet]: it only happened, and its title is no
 * louder than the steps'. [code]: a command's name, in the code face.
 * [isFile]: a name that keeps its end when it is cut. [closed]: gone,
 * nothing to open. [standing]: how it stands.
 */
@Composable
internal fun ReplyRowLabel(
    title: String,
    modifier: Modifier = Modifier,
    place: String = "",
    fault: String = "",
    caption: String = "",
    end: ReplyEnd = ReplyEnd.None,
    voice: Boolean = false,
    quiet: Boolean = false,
    code: Boolean = false,
    isFile: Boolean = false,
    closed: Boolean = false,
    standing: (@Composable RowScope.() -> Unit)? = null,
    mark: @Composable () -> Unit,
) {
    val line = ReplyRow.line
    val open = end == ReplyEnd.Fold(true)
    // At the largest text sizes a line holds a few words: the title takes
    // two, and what the line says beside it goes under it.
    val tall = tallType
    // What failed is not quiet.
    val calm = fault.isEmpty()
    val cut = if (isFile) TextOverflow.MiddleEllipsis else TextOverflow.Ellipsis
    val words = @Composable { title: String, place: String, fault: String -> words(title, place, fault, code, quiet && calm, open) }
    Row(
        modifier.alpha(if (closed) 0.5f else 1f).padding(vertical = if (voice) ReplyRow.air - 2.dp else ReplyRow.air),
        horizontalArrangement = Arrangement.spacedBy(ReplyRow.gap),
        verticalAlignment = Alignment.Top,
    ) {
        Box(Modifier.height(line), contentAlignment = Alignment.Center) {
            Box(Modifier.size(ReplyRow.mark), contentAlignment = Alignment.Center) { mark() }
        }
        Column(Modifier.weight(1f, fill = false), verticalArrangement = Arrangement.spacedBy(if (voice) 1.dp else 2.dp)) {
            Row(verticalAlignment = Alignment.Top) {
                val m = Modifier.weight(1f, fill = false)
                when {
                    tall || voice -> Box(m.heightIn(min = line), contentAlignment = Alignment.CenterStart) {
                        RowWords(words(title, "", ""), if (open) Int.MAX_VALUE else if (tall) 2 else 1, overflow = cut)
                    }
                    open -> Box(m.heightIn(min = line), contentAlignment = Alignment.CenterStart) { RowWords(words(title, place, fault), Int.MAX_VALUE) }
                    // The place whole or not at all, and only then a shorter name.
                    isFile && place.isNotEmpty() -> FirstThatFits(m.height(line)) {
                        RowWords(words(title, place, fault), 1)
                        RowWords(words(title, "", fault), 1, overflow = cut)
                    }
                    // What went wrong whole or not at all: the mark says that it did.
                    fault.isNotEmpty() -> FirstThatFits(m.height(line)) {
                        if (place.isNotEmpty()) RowWords(words(title, place, fault), 1)
                        RowWords(words(title, "", fault), 1)
                        RowWords(words(title, "", ""), 1, overflow = cut)
                    }
                    // One text, so all of the place goes before the title loses a letter.
                    else -> Box(m.height(line), contentAlignment = Alignment.CenterStart) { RowWords(words(title, place, ""), 1, overflow = cut) }
                }
                if (standing != null && !tall && !voice) {
                    Row(Modifier.height(line).led(8.dp), Arrangement.spacedBy(6.dp), Alignment.CenterVertically) { standing() }
                }
                if (end != ReplyEnd.None) Box(Modifier.height(line).padding(start = 8.dp), contentAlignment = Alignment.Center) { RowEnd(end) }
            }
            // Under the title: how it stands, then where it is.
            val more = place.isNotEmpty() || fault.isNotEmpty()
            if ((tall || voice) && (standing != null || more)) {
                // As high whatever it says, so the line stays put when an agent stops.
                val under = with(LocalDensity.current) { IosFont.footnote.lineHeight.toDp() }
                Row(Modifier.heightIn(min = under), Arrangement.spacedBy(6.dp), Alignment.CenterVertically) {
                    standing?.invoke(this)
                    if (more) RowWords(
                        words("", place, fault), 1,
                        Modifier.weight(1f, fill = false).padding(start = if (voice && standing != null) 2.dp else 0.dp),
                    )
                }
            }
            if (caption.isNotEmpty()) T(caption, IosFont.footnote, Theme.Text.secondary)
        }
    }
}

/** What a tap does, right after the words. */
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
            // as large as the one of a line that opens a page.
            Sym("chevron.down", with(LocalDensity.current) { (font.fontSize * 0.76f).toDp() }, Theme.Text.tertiary, Modifier.rotate(angle))
        }
    }
}

/** The first of its children that fits in one line, else the last, cut. */
@Composable
private fun FirstThatFits(modifier: Modifier, content: @Composable () -> Unit) {
    Layout(content, modifier) { all, limits ->
        val pick = all.firstOrNull { it.maxIntrinsicWidth(Constraints.Infinity) <= limits.maxWidth } ?: all.last()
        val p = pick.measure(limits.copy(minWidth = 0, minHeight = 0))
        val high = p.height.coerceIn(limits.minHeight, limits.maxHeight)
        layout(p.width.coerceAtLeast(limits.minWidth), high) { p.place(0, (high - p.height) / 2) }
    }
}

/** [by] before what is there; nothing before nothing. */
private fun Modifier.led(by: Dp): Modifier = layout { m, c ->
    val p = m.measure(c.offset(horizontal = -by.roundToPx()))
    val lead = if (p.width == 0) 0 else by.roundToPx()
    layout(p.width + lead, p.height) { p.place(lead, 0) }
}

private val lineBreaks = Regex("""\s*\n\s*""")

@Composable
private fun words(title: String, place: String, fault: String, code: Boolean, quiet: Boolean, open: Boolean): AnnotatedString {
    val face: TextStyle = if (code) IosFont.subheadline.monospaced else IosFont.subheadline
    val name = if (quiet) face else face.medium
    val rest = IosFont.footnote
    val ink = Theme.Text.primary.let { if (quiet) it.copy(alpha = it.alpha * ReplyRow.QUIET) else it }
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

/** One line keeps the line's height whatever its script: Chinese type stands
 *  taller than its line (as `T` does it). */
@Composable
private fun RowWords(text: AnnotatedString, maxLines: Int, modifier: Modifier = Modifier, overflow: TextOverflow = TextOverflow.Ellipsis) {
    val m = if (maxLines == 1) modifier.heightIn(max = ReplyRow.line).wrapContentHeight(Alignment.CenterVertically, unbounded = true) else modifier
    Text(text, m, style = IosFont.subheadline, maxLines = maxLines, overflow = overflow)
}

/** A line's mark drawn from a symbol. */
@Composable
internal fun ReplySymbol(name: String, tint: Color = Theme.Text.secondary) {
    Sym(name, with(LocalDensity.current) { 14.sp.toDp() }, tint)
}

/** A word on how it stands. */
@Composable
internal fun ReplyWord(text: String) {
    T(text, IosFont.footnote.tabular, Theme.Text.secondary, maxLines = 1)
}
