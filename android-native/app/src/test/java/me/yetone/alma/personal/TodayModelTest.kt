package me.yetone.alma.personal

import me.yetone.alma.support.JsonValue
import org.junit.Assert.*
import org.junit.Test
import java.time.LocalDate
import java.time.ZoneOffset

/** /api/personal/today as the phone reads it, and the windows it asks for. */
class TodayModelTest {
    @Test fun readsThePage() {
        val page = TodayPage.from(JsonValue.parse(
            """{"date":"2026-11-25","days":1,"running":2,
               "attention":[{"id":"approval:a1","kind":"approval","title":"Pay invoice","status":"pending","summary":"Pay ${'$'}40","at":"2026-11-25T10:31:00.000Z","messageId":"m9","threadId":"main","runThreadId":"t9"}],
               "items":[{"id":"h","kind":"dispatch","title":"herdr · hunch","status":"done","summary":"Clips","at":"2026-11-25T11:30:00.000Z","herdrPaneId":"p1",
                         "files":[{"path":"/x/01.mp4","title":"01.mp4"},{"path":"/x/02.mp4"},{"title":"no path"}]}],
               "quiet":[{"id":"hb","kind":"routine","title":"Heartbeat","status":"done","summary":"","at":"2026-11-25T09:00:00.000Z"}]}""",
        ))
        assertEquals(2, page.running)
        assertFalse(page.isEmpty)
        val ap = page.attention.single()
        assertEquals("m9", ap.messageId)
        assertEquals("main", ap.threadId)
        assertEquals("t9", ap.runThreadId)
        assertFalse(ap.isFailure)
        val h = page.items.single()
        assertEquals(listOf("01.mp4", "02.mp4"), h.files.map { it.name })
        assertEquals("p1", h.herdrPaneId)
        assertNull(h.messageId)
        assertEquals(1, page.quiet.size)
    }

    @Test fun aFailureIsSaidInWordsNotItsRawError() {
        fun row(json: String) = TodayRow.from(requireNotNull(JsonValue.parse(json)))!!
        val limited = row("""{"id":"f","status":"failed","summary":"Too Many Requests","failure":"rateLimit","retries":3}""")
        assertEquals(3, limited.retries)
        assertEquals("Rate limited", limited.detail)
        assertEquals("Failed", limited.statusLabel)
        // Its own reason in a sentence of its own stays; an English error the computer can't place doesn't.
        assertEquals("网关没有响应", row("""{"id":"f","status":"failed","summary":"网关没有响应"}""").detail)
        assertEquals("Still failing after 2 retries", row("""{"id":"f","status":"failed","summary":"ZodError: bad","retries":2}""").detail)
        assertEquals("Didn't finish", row("""{"id":"f","status":"failed","summary":"ZodError: bad"}""").detail)
        // A finished run says what came of it, and nothing about itself.
        val done = row("""{"id":"d","kind":"inbound","status":"done","summary":""}""")
        assertNull(done.statusLabel)
        assertEquals("Message", done.detail)
    }

    @Test fun onlyQuietRunsIsEmpty() {
        val page = TodayPage.from(JsonValue.parse("""{"attention":[],"items":[],"quiet":[{"id":"q","title":"Heartbeat","at":"2026-11-25T09:00:00Z"}]}"""))
        assertTrue(page.isEmpty)
        assertEquals("routine", page.quiet.single().kind)
    }

    @Test fun readsActiveRunsAndKeepsTheLegacyCount() {
        val page = TodayPage.from(JsonValue.parse(
            """{"running":1,
               "active":[{"id":"live","kind":"routine","title":"Evening sweep","status":"running","summary":"Three sites checked, two to go","at":"2026-11-25T11:55:00.000Z","startedAt":"2026-11-25T11:55:00.000Z","runThreadId":"t-live"}],
               "attention":[],"items":[],"quiet":[]}""",
        ))
        assertFalse(page.isEmpty)
        assertEquals(1, page.running)
        val live = page.active.single()
        assertEquals("live", live.id)
        assertEquals("running", live.status)
        assertEquals("In progress", live.statusLabel)
        assertEquals("Three sites checked, two to go", live.detail)
        assertEquals("t-live", live.runThreadId)
        // A computer on the old contract still has its running count and no rows.
        val old = TodayPage.from(JsonValue.parse("""{"running":2,"attention":[],"items":[],"quiet":[]}"""))
        assertEquals(2, old.running)
        assertTrue(old.active.isEmpty())
        assertTrue(old.isEmpty)
    }

    @Test fun windows() {
        val d = LocalDate.of(2026, 11, 25)
        assertEquals(d to 1, TodaySpan.Today.window(d))
        assertEquals(LocalDate.of(2026, 11, 24) to 1, TodaySpan.Yesterday.window(d))
        // Earlier: the week before yesterday, ending the day before it.
        assertEquals(LocalDate.of(2026, 11, 23) to 7, TodaySpan.Earlier.window(d))
    }

    @Test fun earlierGroupsByDayNewestFirst() {
        val rows = TodayPage.from(JsonValue.parse(
            """{"items":[
                {"id":"a","at":"2026-11-23T08:00:00Z"},
                {"id":"b","at":"2026-11-21T15:00:00Z"},
                {"id":"c","at":"2026-11-21T08:00:00Z"},
                {"id":"d","at":"2026-11-22T23:30:00Z"}]}""",
        )).items
        // At +08:00, 11-22 23:30Z is already the 23rd.
        val days = TodayModel.byDay(rows, ZoneOffset.ofHours(8))
        assertEquals(listOf(LocalDate.of(2026, 11, 23), LocalDate.of(2026, 11, 21)), days.map { it.first })
        assertEquals(listOf("a", "d"), days[0].second.map { it.id })
        assertEquals(listOf("b", "c"), days[1].second.map { it.id })
    }
}
