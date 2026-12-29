package me.yetone.alma.agents

import me.yetone.alma.support.JsonValue
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

class TodayBoardTest {
    private fun card(id: String, manual: Boolean, column: String = "todo", date: String? = "2026-12-28", project: String? = null) =
        BoardCard.from(
            JsonValue.of(
                "id" to id, "boardId" to "b1", "title" to id, "column" to column,
                "manual" to manual, "plan" to date?.let { JsonValue.of("date" to it, "project" to project) },
            ),
        )!!

    @Test fun filtersOnlyTodayManualCardsOnPlanningBoards() {
        val board = Board("b1", "Alma", supportsPlanning = true)
        val cards = listOf(
            card("manual-today", true),
            card("agent-today", false),
            card("manual-tomorrow", true, date = "2026-12-29"),
            card("manual-done", true, column = "done"),
            card("manual-no-date", true, date = null),
        )
        assertEquals(listOf("manual-today"), todayCards(board, cards, "2026-12-28").map { it.id })
        assertTrue(todayCards(board.copy(supportsPlanning = false), cards, "2026-12-28").isEmpty())
    }

    @Test fun limitsColorsToFiveStableUtf8Buckets() {
        val board = Board("b1", "Alma", supportsPlanning = true)
        val cards = (0 until 10).map { card("c$it", true, project = "项目") }
        assertEquals(10, todayCards(board, cards, "2026-12-28").size)
        assertEquals(4, todayColorIndex(cards[0]))
        assertEquals(todayColorIndex(cards[0]), todayColorIndex(cards[0]))
        assertTrue(cards.all { todayColorIndex(it) in 0..4 })
    }
}
