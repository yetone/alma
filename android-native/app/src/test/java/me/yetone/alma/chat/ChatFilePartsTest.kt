package me.yetone.alma.chat

import me.yetone.alma.agents.HerdrSent
import me.yetone.alma.networking.AlmaApi
import me.yetone.alma.support.JsonValue
import org.junit.Assert.*
import org.junit.Test
import java.time.Instant

/**
 * A reply that sends a video or a document (`alma send video|file`) shows it.
 * Grouping kept only picture file parts, so a video Alma sent never showed
 * on the phone at all (yetone, 2026-12-21).
 */
class ChatFilePartsTest {
    private val clip = "http://localhost:23001/api/gallery/cache/inline-98fabcb7ba6c2dc7.mp4"

    private fun part(json: String, index: Int = 0) = Part.from(JsonValue.parse(json)!!, index)

    private fun reply(vararg parts: String) = ChatMessage(
        id = "a1", threadId = "t1", role = MessageRole.Assistant,
        parts = parts.mapIndexed { i, p -> part(p, i) },
        metadata = MessageMetadata(JsonValue.parse("{}")!!),
        createdAt = Instant.EPOCH,
    )

    @Test fun aReplyKeepsItsVideoAndFileParts() {
        val groups = groupedParts(reply(
            """{"type":"text","text":"Here is the clip."}""",
            """{"type":"file","mediaType":"video/mp4","url":"$clip"}""",
            """{"type":"file","filename":"report.pdf","mediaType":"application/pdf","url":"http://localhost:23001/api/gallery/cache/r.pdf"}""",
            """{"type":"file","mediaType":"image/png","url":"http://localhost:23001/api/gallery/cache/x.png"}""",
        ))
        assertEquals(listOf("Text", "File", "File", "Image"), groups.map { it::class.simpleName })
        assertEquals(listOf("p0", "p1", "p2", "p3"), groups.map { it.id })
        assertEquals(1, groups[1].start)
    }

    @Test fun videoIsWhatThePhonePlays() {
        assertTrue(ChatFileParts.isVideo(part("""{"type":"file","mediaType":"video/mp4","url":"$clip"}""")))
        assertTrue(ChatFileParts.isVideo(part("""{"type":"file","mediaType":"video/quicktime","filename":"a.mov"}""")))
        assertTrue("by extension", ChatFileParts.isVideo(part("""{"type":"file","mediaType":"application/octet-stream","filename":"a.M4V"}""")))
        assertTrue("query ignored", ChatFileParts.isVideo(part("""{"type":"file","url":"https://x.test/a.mp4?t=1"}""")))
        assertFalse(ChatFileParts.isVideo(part("""{"type":"file","mediaType":"video/webm","filename":"a.webm"}""")))
        assertFalse(ChatFileParts.isVideo(part("""{"type":"file","mediaType":"video/x-matroska","filename":"a.mkv"}""")))
        assertFalse(ChatFileParts.isVideo(part("""{"type":"file","mediaType":"application/pdf","filename":"a.pdf"}""")))
    }

    @Test fun nameFallsBackToTheUrlAndTheType() {
        assertEquals("inline-98fabcb7ba6c2dc7.mp4", ChatFileParts.name(null, clip, "video/mp4"))
        assertEquals("clip.mp4", ChatFileParts.name("clip", clip, "video/mp4"))
        assertEquals("报告.pdf", ChatFileParts.name(null, "http://localhost:23001/api/gallery/cache/%E6%8A%A5%E5%91%8A", "application/pdf"))
        assertEquals("File.pdf", ChatFileParts.name(null, "data:application/pdf;base64,AAAA", "application/pdf"))
        assertEquals("File", ChatFileParts.name("  ", null, null))
        assertEquals("x.txt", ChatFileParts.name("../../x.txt", null, null))
    }

    @Test fun aComputersVideoComesOverTheLinkAWebOneStreams() {
        assertFalse(ChatFileParts.streamsDirectly(clip))
        assertFalse(ChatFileParts.streamsDirectly("file:///Users/me/out/a.mp4"))
        assertFalse(ChatFileParts.streamsDirectly("data:video/mp4;base64,AAAA"))
        assertTrue(ChatFileParts.streamsDirectly("https://example.com/a.mp4"))
    }

    @Test fun aDataUrlIsReadOnThePhone() {
        assertArrayEquals(byteArrayOf(0, 1, 2), ChatFileParts.dataBytes("data:video/mp4;base64,AAEC"))
        assertEquals("a b", ChatFileParts.dataBytes("data:text/plain,a%20b")?.toString(Charsets.UTF_8))
        assertNull(ChatFileParts.dataBytes("data:video/mp4;base64"))
    }

    @Test fun videoPreviewPathAndClampedAspect() {
        assertEquals("/api/gallery/cache/clip.mp4?preview=780", AlmaApi.previewPath("http://localhost:23001/api/gallery/cache/clip.mp4", 780))
        val sent = HerdrSent.url("w1:p1", "/Users/me/clip.mp4")
        assertEquals("$sent&preview=780", AlmaApi.previewPath(sent, 780))
        assertTrue(AlmaApi.previewPath("/Users/me/clip.mp4", 780)?.endsWith("&preview=780") == true)
        assertNull(AlmaApi.previewPath("https://example.com/clip.mp4", 780))
        assertNull(AlmaApi.previewPath("data:video/mp4;base64,AAAA", 780))
        assertNull(AlmaApi.previewPath("http://localhost:23001/api/gallery/cache/clip.mp4", 0))

        assertEquals(16f / 9f, ChatFileParts.clampedAspect(1920f, 1080f)!!, 0.001f)
        assertEquals(9f / 16f, ChatFileParts.clampedAspect(1080f, 1920f)!!, 0.001f)
        assertEquals(0.4f, ChatFileParts.clampedAspect(100f, 1000f)!!, 0.0001f)
        assertEquals(2.5f, ChatFileParts.clampedAspect(1000f, 100f)!!, 0.0001f)
        assertNull(ChatFileParts.clampedAspect(0f, 100f))
    }
}
