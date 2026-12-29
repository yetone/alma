package me.yetone.alma.personal

import me.yetone.alma.chat.ChatMessage
import me.yetone.alma.support.JsonValue
import org.junit.Assert.*
import org.junit.Test
import java.time.Instant

/**
 * The personal conversation's time stamps: one opens each run of messages
 * no more than half an hour apart, whatever the messages are. (yetone,
 * 2026-11-25: a herdr card, its reply and three files sent in a row each
 * showed a time of their own.) Mirrors iOS PersonalStampTests.
 */
class PersonalStampTest {
    private fun at(id: String, minutes: Double, role: String = "assistant", text: String? = "hi", meta: String = "{}"): ChatMessage {
        val iso = Instant.ofEpochSecond(1_800_000_000L + (minutes * 60).toLong()).toString()
        val parts = if (text == null) "[]" else """[{"type":"text","text":${JsonValue.of("t" to text)["t"]!!.text}}]"""
        return ChatMessage.from(JsonValue.parse(
            """{"id":"$id","createdAt":"$iso","metadata":$meta,"message":{"role":"$role","parts":$parts}}""",
        ))!!
    }

    private fun file(path: String, title: String) = """{"endResources":[{"type":"file","path":"$path","title":"$title"}]}"""

    @Test fun messagesInARowShareOneStamp() {
        val m = listOf(at("u", 0.0, "user"), at("a", 1.0), at("b", 2.0), at("c", 2.5), at("d", 29.0))
        assertEquals(setOf("u"), PersonalStamp.stamped(m))
    }

    @Test fun aQuietHalfHourOpensANewStamp() {
        val m = listOf(at("a", 0.0), at("b", 20.0), at("c", 40.0), at("d", 71.0), at("e", 80.0), at("f", 200.0, "user"))
        assertEquals(setOf("a", "d", "f"), PersonalStamp.stamped(m))
    }

    @Test fun cardsAndFilesBetweenRepliesTakeNoStampOfTheirOwn() {
        val herdr = """{"personal":{"type":"message","kind":"dispatch","status":"done","title":"herdr · hunch"}}"""
        val m = listOf(
            at("reply", 0.0),
            at("card", 4.5, meta = herdr),
            at("f1", 5.0, text = null, meta = file("/Users/me/hunch/01-guess.mp4", "01-guess.mp4")),
            at("f2", 5.1, text = null, meta = file("/Users/me/hunch/02-scan-menu.mp4", "02-scan-menu.mp4")),
            at("f3", 5.1, text = null, meta = file("/Users/me/hunch/03-progress.mp4", "03-progress.mp4")),
            at("u", 6.0, "user"),
        )
        assertEquals(setOf("reply"), PersonalStamp.stamped(m))
        assertEquals(setOf("reply", "f4"), PersonalStamp.stamped(m + at("f4", 70.0, text = null, meta = file("/Users/me/x.pdf", "x.pdf"))))
    }

    @Test fun blankRowsTakeNoStampAndDontMoveTheClock() {
        val m = listOf(
            at("a", 0.0),
            at("nudge", 40.0, "user", meta = """{"personalNudge":true}"""),
            at("empty", 45.0, text = null),
            at("blank", 50.0, text = "  \n"),
            at("b", 55.0),
        )
        assertEquals(setOf("a", "b"), PersonalStamp.stamped(m))
        assertTrue(m[1].isBlankInPersonalChat)
        assertTrue(m[2].isBlankInPersonalChat)
        assertFalse(m[4].isBlankInPersonalChat)
        assertEquals(emptySet<String>(), PersonalStamp.stamped(emptyList()))
    }

    @Test fun endResourcesReadAsTheDesktopWritesThem() {
        val m = at("f", 0.0, text = null, meta = """{"endResources":[
            {"type":"file","path":"/Users/me/hunch/01-guess.mp4","title":"01-guess.mp4","description":"01 猜词流程"},
            {"type":"file","path":"/Users/me/hunch/01-guess.mp4"},
            {"type":"file","path":"relative/nope.txt"},
            {"type":"file","path":"/Users/me/shot.png"},
            {"type":"website","target":"https://alma.now/docs"},
            {"type":"website","target":"http://localhost:5173"}]}""")
        val r = m.endResources
        assertEquals(listOf("/Users/me/hunch/01-guess.mp4", "/Users/me/shot.png", "https://alma.now/docs", "http://localhost:5173"), r.map { it.target })
        assertEquals("01-guess.mp4", r[0].name)
        assertEquals("01 猜词流程", r[0].about)
        assertTrue(r[0].route!!.startsWith("/api/files-abs-binary?path="))
        assertFalse(r[0].isImage)
        assertTrue(r[0].isVideo)
        assertTrue(r[1].isImage)
        assertFalse(r[1].isVideo)
        assertEquals("https://alma.now/docs", r[2].webUrl)
        assertNull(r[3].webUrl)
        assertFalse(m.isBlankInPersonalChat)
        assertEquals(emptyList<Any>(), at("u", 0.0, "user", meta = file("/a/b.pdf", "b.pdf")).endResources)
    }
}
