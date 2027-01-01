package me.yetone.alma.personal

import java.time.Instant
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import me.yetone.alma.chat.ChatThread
import me.yetone.alma.support.JsonValue
import me.yetone.alma.threads.BotsSidebar
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

/** A bot's several open chats (BotTopics.kt). */
class BotTopicsTest {
    private fun bot(id: String, dm: String, main: Boolean = false, on: Boolean = true) =
        BotProfile.from(JsonValue.parse("""{"id":"$id","slug":"$id","name":"$id","enabled":$on,"isDefault":$main,"dmThreadId":"$dm"}""")!!)!!

    private fun thread(id: String, bot: String?, at: String = "2026-12-22T10:00:00.000Z", archived: Boolean = false): ChatThread {
        val put = if (archived) ""","gtdStatus":"archived"""" else ""
        val meta = if (bot == null) "{}" else """{"botDm":{"botId":"$bot","slug":"$bot"}$put}"""
        return ChatThread.from(JsonValue.parse("""{"id":"$id","title":"$id","updatedAt":"$at","metadata":$meta}""")!!)!!
    }

    private val mia = bot("mia", "main")

    @Test fun openChatsOfABotAreItsTopics() {
        val m = BotsModel(CoroutineScope(Dispatchers.Unconfined)).apply { devSeedBots(listOf(bot("alma", "home", main = true), mia, bot("off", "o", on = false))) }
        val threads = listOf(
            thread("main", "mia"), thread("trip", "mia", "2026-12-23T10:00:00.000Z"), thread("tax", "mia"),
            thread("old", "mia", archived = true), thread("home2", "alma"), thread("o2", "off"), thread("mine", null),
        )
        m.noteChats(threads)
        assertEquals(setOf("trip", "tax"), m.topicIds(mia).toSet())
        assertEquals(listOf("trip", "tax"), m.topics(mia, threads).map { it.id })
        assertEquals("mia", m.topicBot("trip")?.id)
        assertEquals("mia", m.dmBot("trip")?.id)
        assertEquals("mia", m.dmBot("main")?.id)
        // Not the main chat, an archived one, Alma's, a bot's that is off, nor your own.
        for (id in listOf("main", "old", "home2", "o2", "mine")) assertNull(id, m.topicBot(id))
        assertEquals(setOf("main", "trip", "tax"), BotsSidebar.cardThreadIds(m.bots, emptyList(), m.chatBot))
    }

    @Test fun aTopicMadeHereIsTheBotsAtOnce() {
        val m = BotsModel(CoroutineScope(Dispatchers.Unconfined)).apply { devSeedBots(listOf(mia)) }
        m.noteChats(listOf(thread("main", "mia")))
        m.adoptTopic("new", "mia")
        assertEquals(listOf("new"), m.topicIds(mia))
        m.noteChats(listOf(thread("main", "mia"))) // a list asked for before it was made
        assertEquals(listOf("new"), m.topicIds(mia))
        m.noteChats(listOf(thread("main", "mia"), thread("new", "mia", archived = true)))
        assertEquals(emptyList<String>(), m.topicIds(mia))
        m.noteChats(listOf(thread("main", "mia"), thread("new", "mia")))
        assertEquals(listOf("new"), m.topicIds(mia))
        m.noteChats(listOf(thread("main", "mia"))) // deleted
        assertEquals(emptyList<String>(), m.topicIds(mia))
    }

    @Test fun aBotSpokeLastWhereAnyOfItsChatsDid() {
        val leo = bot("leo", "leo1")
        fun at(s: String) = Instant.parse("2026-12-2${s}T10:00:00Z")
        val spoke = mapOf("main" to at("0"), "trip" to at("4"), "leo1" to at("2"))
        fun order(of: Map<String, String>) = BotsSidebar.faces(listOf(leo, mia), emptyList(), spoke, chatBot = of).map { it.key }
        assertEquals(listOf("bot-leo", "bot-mia"), order(emptyMap()))
        assertEquals(listOf("bot-mia", "bot-leo"), order(mapOf("main" to "mia", "trip" to "mia", "leo1" to "leo")))
    }
}
