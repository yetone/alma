package me.yetone.alma.agents

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import me.yetone.alma.design.IosFont
import me.yetone.alma.design.Sym
import me.yetone.alma.design.Sys
import me.yetone.alma.design.T
import me.yetone.alma.design.Theme
import me.yetone.alma.support.L10n
import java.time.LocalDate
import java.time.ZoneId

internal const val TodayBoardMaxRows = 7

internal fun todayDate(zone: ZoneId = ZoneId.systemDefault()): String = LocalDate.now(zone).toString()

internal fun todayCards(board: Board, cards: List<BoardCard>, date: String): List<BoardCard> =
    if (!board.supportsPlanning) emptyList()
    else cards.filter { it.manual && it.column != BoardColumn.Done && it.plan?.date == date }
        .sortedWith(compareBy<BoardCard> { it.order }.thenBy { it.id })

/** Stable color from the task's project, with the card id as the fallback. */
internal fun todayColorIndex(card: BoardCard): Int {
    val seed = card.plan?.project?.trim().takeUnless { it.isNullOrEmpty() } ?: card.id
    var n = 0
    for (byte in seed.toByteArray(Charsets.UTF_8)) n = (n * 31 + (byte.toInt() and 0xFF)) % 5
    return if (n < 0) n + 5 else n
}

internal val TodayDotColors = listOf(
    Color(0xFF90B9A7),
    Color(0xFF31B7EE),
    Color(0xFF9CCD64),
    Color(0xFF606AC4),
    Color(0xFF2F9FAA),
)

@Composable
internal fun TodayBoardPanel(
    cards: List<BoardCard>,
    open: (BoardCard) -> Unit,
    complete: (BoardCard) -> Unit,
    add: () -> Unit,
    modifier: Modifier = Modifier,
) {
    var expanded by remember { mutableStateOf(false) }
    val shown = if (expanded) cards else cards.take(TodayBoardMaxRows)
    val hidden = (cards.size - shown.size).coerceAtLeast(0)
    Column(
        modifier
            .fillMaxWidth()
            .clip(RoundedCornerShape(20.dp))
            .background(Theme.Surface.card)
            .padding(horizontal = 14.dp, vertical = 10.dp),
    ) {
        Row(
            Modifier.fillMaxWidth().height(48.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Box(Modifier.size(30.dp).clip(CircleShape).background(Color(0xFFA64BC4)), contentAlignment = Alignment.Center) {
                Sym("checkmark", 16.dp, Color(0xFF202124))
            }
            Spacer(Modifier.width(12.dp))
            T("Today", IosFont.title2.copy(fontWeight = FontWeight.Bold), Theme.Text.primary, maxLines = 1)
            Spacer(Modifier.weight(1f))
            Box(
                Modifier.size(34.dp).clip(CircleShape).clickable { add() },
                contentAlignment = Alignment.Center,
            ) { Sym("plus", 17.dp, Theme.accent, contentDescription = L10n.tr("Add a to-do")) }
        }
        Box(Modifier.fillMaxWidth().height(1.dp).background(Sys.separator))
        Column(
            Modifier
                .fillMaxWidth()
                .heightIn(max = 430.dp)
                .then(if (expanded) Modifier.verticalScroll(rememberScrollState()) else Modifier),
        ) {
            if (shown.isEmpty()) {
                T("No to-dos for today", IosFont.body, Theme.Text.secondary, Modifier.padding(start = 76.dp, top = 14.dp, bottom = 14.dp), maxLines = 1)
            } else {
                shown.forEach { card ->
                    TodayBoardRow(card, open, complete)
                }
            }
        }
        if (hidden > 0 || expanded && cards.size > TodayBoardMaxRows) {
            val label = if (expanded) L10n.tr("Show less") else L10n.tr("+%lld more").replace("%lld", hidden.toString())
            Text(
                label,
                Modifier
                    .fillMaxWidth()
                    .clickable { expanded = !expanded }
                    .padding(start = 76.dp, top = 8.dp, bottom = 8.dp)
                    .semantics { contentDescription = label },
                color = Theme.Text.secondary,
                style = IosFont.body,
                maxLines = 1,
            )
        }
    }
}

@Composable
private fun TodayBoardRow(card: BoardCard, open: (BoardCard) -> Unit, complete: (BoardCard) -> Unit) {
    Row(
        Modifier.fillMaxWidth().height(48.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(10.dp),
    ) {
        Box(
            Modifier.size(28.dp).clip(CircleShape).clickable { complete(card) }
                .semantics { contentDescription = L10n.tr("Mark as done") },
            contentAlignment = Alignment.Center,
        ) {
            Box(Modifier.size(22.dp).border(2.dp, Theme.Text.secondary, CircleShape))
        }
        Box(Modifier.size(9.dp).clip(CircleShape).background(TodayDotColors[todayColorIndex(card)]))
        Text(
            card.title.ifBlank { L10n.tr("Untitled") },
            Modifier.weight(1f).clickable { open(card) },
            color = Theme.Text.primary,
            style = IosFont.body.copy(fontWeight = FontWeight.SemiBold),
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
        )
    }
}
