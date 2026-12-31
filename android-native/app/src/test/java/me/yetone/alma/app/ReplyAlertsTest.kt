package me.yetone.alma.app

import org.junit.Assert.*
import org.junit.Test

class ReplyAlertsTest {
    @Test fun separateMessagesButOneAlertPerLocalAndRemotePair() {
        val alerts = ReplyAlerts()
        val chat = ReplyChat("mac", "chat")
        val first = chat.tag("m1")
        assertNotEquals(first, chat.tag("m2"))
        assertTrue(alerts.first(chat, "m1"))
        assertTrue(alerts.first(chat, "m2"))
        assertFalse(alerts.first(chat, " m1 "))
        assertFalse(alerts.first(chat, "m2"))
        assertTrue(alerts.first(ReplyChat("other", "chat"), "m1"))
        assertTrue(alerts.first(ReplyChat("mac", "other"), "m1"))
    }

    @Test fun readClearsOnlyTheRepliesOfThisChatEvenAfterARestart() {
        val chat = ReplyChat("mac", "t")
        val tags = listOf(chat.tag("1"), chat.tag("2"), ReplyChat("mac", "t:1").tag("2"),
            ReplyChat("other", "t").tag("1"), "digest", "question:t", "reply:t", null)
        assertEquals(listOf(tags[0], tags[1], "reply:t"), tags.filter(ReplyChat("mac", "t")::owns))
    }

    @Test fun oldPhonesAndMissingIds() {
        val chat = ReplyChat(null, "t")
        val alerts = ReplyAlerts()
        assertEquals("reply:t", chat.tag(null))
        assertEquals("reply:t", chat.tag("  "))
        assertTrue(alerts.first(chat, null))
        assertTrue(alerts.first(chat, null))
        assertTrue(chat.owns(chat.tag("m")))
        assertFalse(chat.owns("reply:t2"))
    }
}
