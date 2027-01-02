package me.yetone.alma.personal

import me.yetone.alma.chat.ChatThread
import me.yetone.alma.support.JsonValue
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

/** /new in a bot's chat, and the past chats in its menu (port of BotNewChatTests.swift). */
class BotNewChatTest {
    @Test fun command() {
        assertEquals("", BotNewChat.command("/new"))
        assertEquals("", BotNewChat.command("  /New \n"))
        assertEquals("plan the trip", BotNewChat.command("/new plan the trip"))
        assertEquals("plan", BotNewChat.command("/new\nplan"))
        for (other in listOf("", "new", "/news", "/new-page", "say /new", "/ne")) assertNull(other, BotNewChat.command(other))
    }

    private fun thread(id: String, bot: String?, title: String, at: String, archived: Boolean = false): ChatThread {
        val put = if (archived) ""","gtdStatus":"archived"""" else ""
        val meta = if (bot == null) "{}" else """{"botDm":{"botId":"$bot","slug":"$bot"}$put}"""
        return ChatThread.from(JsonValue.parse("""{"id":"$id","title":"$title","updatedAt":"$at","metadata":$meta}""")!!)!!
    }

    @Test fun pastChatsAreTheBotsOwnWithoutTheCurrentOne() {
        val mia = BotProfile.from(JsonValue.parse("""{"id":"mia","slug":"mia","name":"Mia","enabled":true,"dmThreadId":"now"}""")!!)!!
        val threads = listOf(
            thread("old", "mia", "Mia · Trip", "2026-12-20T10:00:00.000Z", archived = true),
            thread("now", "mia", "Mia", "2026-12-23T10:00:00.000Z"),
            thread("newer", "mia", "Books", "2026-12-22T10:00:00.000Z", archived = true),
            thread("topic", "mia", "Taxes", "2026-12-24T10:00:00.000Z"),
            thread("leo", "leo", "Leo", "2026-12-22T10:00:00.000Z"),
            thread("mine", null, "Mia", "2026-12-22T10:00:00.000Z"),
        )
        assertEquals(listOf("newer", "old"), BotNewChat.past(mia, threads).map { it.id })
        assertEquals("Trip", BotNewChat.title("Mia · Trip", mia))
        assertEquals("Books", BotNewChat.title("Books", mia))
    }
}
