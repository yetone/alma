package me.yetone.alma.inbox

import me.yetone.alma.networking.AppSettings
import me.yetone.alma.networking.InboxList
import me.yetone.alma.support.JsonValue
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class InboxPushTest {
    @Test fun readsWhatTheComputerSends() = assertEquals(
        listOf(InboxGone("alma:t1", 5), InboxGone("herdr:w1:p2", 7)),
        InboxGone.parse("alma:t1@5 herdr:w1:p2@7"),
    )

    @Test fun leavesOutWhatItCannotRead() {
        assertEquals(listOf(InboxGone("alma:t2", 9)), InboxGone.parse("alma:t1 mail:x@5 herdr:@5 alma:t2@9"))
        assertEquals(emptyList<InboxGone>(), InboxGone.parse(null))
        assertEquals(emptyList<InboxGone>(), InboxGone.parse(""))
    }

    @Test fun whoseNotificationsGo() {
        val g = InboxGone("herdr:w1:p2", 100)
        assertTrue(g.settles(NoteOf("herdr:w1:p2", "mac1"), 100, "mac1"))
        assertFalse("something new since", g.settles(NoteOf("herdr:w1:p2", "mac1"), 101, "mac1"))
        assertFalse("another chat", g.settles(NoteOf("herdr:w1:p3", "mac1"), 50, "mac1"))
        assertFalse("the other computer's pane of that id", g.settles(NoteOf("herdr:w1:p2", "mac2"), 50, "mac1"))
        assertTrue("which computer isn't known", g.settles(NoteOf("herdr:w1:p2", null), 50, "mac1"))
        assertTrue(g.settles(NoteOf("herdr:w1:p2", "mac2"), 50, null))
    }

    @Test fun aChatsRef() {
        assertEquals("alma:t1", NoteOf.ref("t1", null))
        assertEquals("alma:t1", NoteOf.ref("t1", ""))
        assertEquals("herdr:w1:p2", NoteOf.ref("", "w1:p2"))
    }

    @Test
    fun theReminderTimes() {
        assertEquals(24, InboxReminder.times("").size)
        assertEquals(24, InboxReminder.times("09:00").size)
        assertEquals("set on the computer", listOf("07:00", "08:00", "08:30", "09:00"), InboxReminder.times("08:30").subList(7, 11))
        assertEquals(8, InboxReminder.at("08:30")?.hours)
        assertEquals(30, InboxReminder.at("08:30")?.minutes)
        assertEquals(null, InboxReminder.at("soon"))
        assertEquals("08:30", AppSettings.from(JsonValue.parse("""{"general":{"inboxReminder":"08:30"}}""")).inboxReminder)
        assertEquals("", AppSettings.from(JsonValue.parse("{}")).inboxReminder)
        assertEquals("an Alma from before it", false, InboxList.from(JsonValue.parse("""{"rev":1,"items":[]}"""))?.daily)
        assertEquals(true, InboxList.from(JsonValue.parse("""{"rev":1,"items":[],"daily":true}"""))?.daily)
    }
}
