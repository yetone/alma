package me.yetone.alma.agents

import me.yetone.alma.support.JsonValue
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.time.Instant
import java.time.ZoneId
import java.util.Locale

/** A long Agents list is found by time and project: settled chats fall into
 *  Today / Yesterday / Previous 7 Days / Earlier, and the scrubber's grid
 *  counts them by stretch of time × project (2026-11-26, a list of 150 tabs).
 *  Port of AlmaTests/AgentTimelineTests.swift. */
class AgentTimelineTest {
    private val utc = ZoneId.of("UTC")
    /** Thursday 2026-11-26 15:00 UTC. */
    private val now = Instant.ofEpochSecond(1_795_705_200)

    private fun ago(days: Double, hours: Double = 0.0): Instant = now.minusSeconds((days * 86400 + hours * 3600).toLong())

    @Test fun sectionsByDay() {
        assertEquals(AgentTimeSection.Today, AgentTimeSection.of(ago(0.0, 2.0), now, utc))
        assertEquals(AgentTimeSection.Yesterday, AgentTimeSection.of(ago(1.0), now, utc))
        assertEquals(AgentTimeSection.Week, AgentTimeSection.of(ago(4.0), now, utc))
        assertEquals(AgentTimeSection.Week, AgentTimeSection.of(ago(6.0), now, utc))
        assertEquals(AgentTimeSection.Earlier, AgentTimeSection.of(ago(9.0), now, utc))
        // No time (a shell, an older Mac): Earlier.
        assertEquals(AgentTimeSection.Earlier, AgentTimeSection.of(null, now, utc))
        // Just after midnight is still today; just before is yesterday.
        assertEquals(AgentTimeSection.Today, AgentTimeSection.of(Instant.parse("2026-11-26T00:00:00Z"), now, utc))
        assertEquals(AgentTimeSection.Yesterday, AgentTimeSection.of(Instant.parse("2026-11-25T23:59:59Z"), now, utc))
    }

    @Test fun eachSectionFoldsOnItsOwnKey() {
        assertEquals(listOf("settled", "yesterday", "week", "earlier"), AgentTimeSection.entries.map { it.foldKey })
    }

    @Test fun rowTimeGetsCoarserWithAge() {
        val us = Locale.US
        assertEquals("13:00", AgentTimeSection.rowTime(ago(0.0, 2.0), now, utc, us, hour24 = true))
        assertEquals("1:00 PM", AgentTimeSection.rowTime(ago(0.0, 2.0), now, utc, us, hour24 = false))
        assertEquals("Yesterday", AgentTimeSection.rowTime(ago(1.0), now, utc, us))
        // Sunday 2026-11-22.
        assertEquals("Sun", AgentTimeSection.rowTime(ago(4.0), now, utc, us))
        assertEquals("11/17", AgentTimeSection.rowTime(ago(9.0), now, utc, us))
        // Another year: the whole date.
        assertEquals("11/26/25", AgentTimeSection.rowTime(ago(365.0), now, utc, us))
        assertEquals("11月17日", AgentTimeSection.rowTime(ago(9.0), now, utc, Locale.SIMPLIFIED_CHINESE))
    }

    @Test fun gridCountsTimeByProject() {
        val items = listOf(
            AgentScrubGrid.Item("a", "w1", ago(0.0, 1.0)),
            AgentScrubGrid.Item("b", "w1", ago(0.0, 3.0)),
            AgentScrubGrid.Item("c", "w2", ago(0.0, 2.0)),
            AgentScrubGrid.Item("d", "w1", ago(40.0)),
            AgentScrubGrid.Item("e", "w2", null),
        )
        val spaces = listOf(HerdrWorkspace("w1", "alma", 0), HerdrWorkspace("w2", "magpie", 0))
        val grid = AgentScrubGrid.of(items, spaces, now = now, zone = utc, locale = Locale.US)
        // All, then the busiest project first.
        assertEquals(listOf(null, "w1", "w2"), grid.columns.map { it.workspaceID })
        assertEquals(listOf("All", "alma", "magpie"), grid.columns.map { it.title })
        // Only stretches holding a chat: today, October, and the undated.
        assertEquals(listOf("today", "undated"), listOf(grid.rows.first().id, grid.rows.last().id))
        assertEquals(3, grid.rows.size)
        assertEquals("October", grid.rows[1].title)
        assertEquals(listOf(3, 2, 1), grid.counts[0].toList())
        // Each cell lands on its newest chat.
        assertEquals("a", grid.first[0][0])
        assertEquals("c", grid.first[0][2])
        assertEquals("e", grid.first[2][2])
        assertNull(grid.first[2][1])
        assertEquals(items.size, grid.counts.sumOf { it[0] })
        assertEquals(3, grid.maxCount)
    }

    @Test fun gridHasDaysThenMonths() {
        val items = (0 until 7).map { AgentScrubGrid.Item("d$it", "w1", ago(it.toDouble(), 1.0)) } +
            AgentScrubGrid.Item("old", "w1", Instant.parse("2025-12-03T10:00:00Z"))
        val grid = AgentScrubGrid.of(items, emptyList(), now = now, zone = utc, locale = Locale.US)
        // One project: no columns but All.
        assertEquals(1, grid.columns.size)
        assertEquals(
            listOf("Today", "Yesterday", "Tuesday", "Monday", "Sunday", "Saturday", "Friday", "Dec 2025"),
            grid.rows.map { it.title },
        )
    }

    @Test fun gridColumnsAreCapped() {
        val items = (1..9).flatMap { w -> (0 until w).map { AgentScrubGrid.Item("t$w-$it", "w$w", ago(0.0, it.toDouble() / 10)) } }
        val grid = AgentScrubGrid.of(items, emptyList(), maxColumns = 4, now = now, zone = utc, locale = Locale.US)
        assertEquals(listOf(null, "w9", "w8", "w7", "w6"), grid.columns.map { it.workspaceID })
        // All still counts every chat.
        assertEquals(items.size, grid.counts[0][0])
    }

    @Test fun emptyCellGivesWayToNearestFilled() {
        val items = listOf(
            AgentScrubGrid.Item("a", "w1", ago(0.0, 1.0)),
            AgentScrubGrid.Item("b", "w2", ago(1.0)),
            AgentScrubGrid.Item("c", "w1", ago(3.0)),
        )
        val grid = AgentScrubGrid.of(items, emptyList(), now = now, zone = utc, locale = Locale.US)
        val w1 = grid.columns.indexOfFirst { it.workspaceID == "w1" }
        // Yesterday holds nothing of w1: the finger there lands on a row that does.
        assertNotNull(grid.nearestFilled(1, w1))
        assertNotEquals(1, grid.nearestFilled(1, w1))
        assertEquals(grid.rows.size - 1, grid.nearestFilled(99, 0))
        assertEquals(0, grid.nearestFilled(-5, 0))
        assertNull(grid.nearestFilled(0, 99))
    }

    @Test fun shortNames() {
        assertEquals("Alm", scrubShortName("alma"))
        assertEquals("网站", scrubShortName("网站后台"))
        assertEquals("Go", scrubShortName("go"))
    }

    private fun snap(vararg panes: JsonValue): HerdrSnapshot = HerdrSnapshot.from(
        JsonValue.of(
            "workspaces" to JsonValue.Arr(listOf(JsonValue.of("workspace_id" to "w1", "label" to "alma"))),
            "tabs" to JsonValue.Arr(
                listOf(
                    JsonValue.of("tab_id" to "t1", "workspace_id" to "w1", "number" to 146, "label" to "146"),
                    JsonValue.of("tab_id" to "t2", "workspace_id" to "w1", "number" to 2, "label" to "Release"),
                    JsonValue.of("tab_id" to "t3", "workspace_id" to "w1", "number" to 3, "label" to "3"),
                ),
            ),
            "panes" to JsonValue.Arr(panes.toList()),
        ),
    )

    @Test fun titleIsWhatTheChatIsAbout() {
        val s = snap(
            JsonValue.of("pane_id" to "p1", "tab_id" to "t1", "workspace_id" to "w1", "agent" to "claude", "turn_title" to "Fix the login redirect", "last_active" to 1_795_705_000_000L),
            JsonValue.of("pane_id" to "p2", "tab_id" to "t2", "workspace_id" to "w1", "agent" to "claude", "turn_title" to "Draft notes"),
        )
        // A tab herdr only numbered is called by what its chat is about.
        assertEquals("Fix the login redirect", s.title(s.tab("t1")!!))
        // A name someone gave stays.
        assertEquals("Release", s.title(s.tab("t2")!!))
        // Nothing to go by: its number.
        assertEquals("Tab 3", s.title(s.tab("t3")!!))
        assertTrue(s.knowsTimes)
        assertEquals(Instant.ofEpochSecond(1_795_705_000), s.lastActive(s.tab("t1")!!))
        assertNull(s.lastActive(s.tab("t2")!!))
        // The subtitle doesn't say the title twice.
        val p1 = s.pane("p1")!!
        assertEquals(false, tabSubtitle(s.tab("t1")!!, p1, 1, s.title(s.tab("t1")!!)).contains("Fix the login redirect"))
        assertEquals(true, tabSubtitle(s.tab("t2")!!, s.pane("p2")!!, 1, "Release").contains("Draft notes"))
    }

    @Test fun anOlderMacSaysNoTimes() {
        val s = snap(JsonValue.of("pane_id" to "p1", "tab_id" to "t1", "workspace_id" to "w1", "agent" to "claude"))
        assertEquals(false, s.knowsTimes)
    }

    @Test fun queueIsNeedsYouThenFinishedUnread() {
        val s = snap(
            JsonValue.of("pane_id" to "p1", "tab_id" to "t1", "workspace_id" to "w1", "agent" to "claude", "agent_status" to "blocked"),
            JsonValue.of("pane_id" to "p2", "tab_id" to "t2", "workspace_id" to "w1", "agent" to "claude", "agent_status" to "done", "last_active" to 1_795_700_000_000L),
            JsonValue.of("pane_id" to "p3", "tab_id" to "t3", "workspace_id" to "w1", "agent" to "codex", "agent_status" to "done", "last_active" to 1_795_705_000_000L),
            JsonValue.of("pane_id" to "p4", "tab_id" to "t3", "workspace_id" to "w1", "agent_status" to "done"),
        )
        // Finished, newest first; a shell is no agent; a read one is out.
        assertEquals(listOf("p3", "p2"), AgentsModel.doneUnread(s, emptySet()).map { it.id })
        assertEquals(listOf("p3"), AgentsModel.doneUnread(s, setOf("p2")).map { it.id })
        val needs = listOf(s.pane("p1")!!)
        val queue = AgentsModel.queue(needs, AgentsModel.doneUnread(s, emptySet()))
        assertEquals(listOf("p1", "p3", "p2"), queue.map { it.id })
        // One each tab.
        assertEquals(listOf("p1"), AgentsModel.queue(needs, needs).map { it.id })
    }

    @Test fun contentHitsByPane() {
        val json = JsonValue.of(
            "hits" to JsonValue.Arr(
                listOf(
                    JsonValue.of("pane" to "p1", "snippet" to "…the login redirect…"),
                    JsonValue.of("pane" to "p1", "snippet" to "later"),
                    JsonValue.of("pane" to "p2"),
                    JsonValue.of("pane" to "p3", "snippet" to "redirect loop", "apart" to true),
                ),
            ),
        )
        assertEquals(mapOf("p1" to AgentSearch.Said("…the login redirect…"), "p3" to AgentSearch.Said("redirect loop", apart = true)), AgentsModel.searchHits(json))
        assertEquals(listOf("p1", "p3"), AgentsModel.searchHits(json).keys.toList())
        // An older Mac: 404, no body.
        assertEquals(emptyMap<String, AgentSearch.Said>(), AgentsModel.searchHits(null))
    }

    @Test fun snippetMarksEveryQueryWord() {
        val text = "Fix the Login redirect; login again"
        assertEquals(listOf(8..12, 14..21, 24..28), AgentSearch.ranges(text, "login redirect"))
        assertEquals(emptyList<IntRange>(), AgentSearch.ranges(text, ""))
    }
}
