package me.yetone.alma.app
import me.yetone.alma.chat.ChatThread
import me.yetone.alma.networking.ApiError
import me.yetone.alma.support.JsonValue
import org.junit.Assert.*; import org.junit.Test
class ArchivePickedTest {
    private fun chat(id: String, parent: String? = null, status: String? = null, gen: Boolean = false) = ChatThread.from(JsonValue.of(
        "id" to id, "title" to id, "createdAt" to "2026-01-01T00:00:00Z", "updatedAt" to "2026-01-01T00:00:00Z", "isGenerating" to gen,
        "metadata" to buildMap<String, Any?> { if (parent != null) put("leadParentId", parent); if (status != null) put("gtdStatus", status) },
    ))!!
    @Test fun leadsFirstAndCanArchive() {
        val tree = listOf(chat("g", "k"), chat("k", "l"), chat("l"), chat("x"))
        assertEquals(listOf("l", "g"), leadsFirst(tree, setOf("g", "l"))); assertEquals(listOf("l", "k", "g"), leadsFirst(tree, setOf("g", "k", "l")))
        assertEquals(listOf("k", "x"), leadsFirst(tree, setOf("x", "k", "gone"))); assertEquals(2, leadsFirst(listOf(chat("a", "b"), chat("b", "a")), setOf("a", "b")).size)
        assertEquals(setOf("g", "k", "l"), withLeadsAbove(tree, setOf("g"))); assertEquals(setOf("l"), withLeadsAbove(tree, setOf("l"))); assertEquals(emptySet<String>(), withLeadsAbove(tree, emptySet()))
        assertEquals(setOf("a", "b"), withLeadsAbove(listOf(chat("a", "b"), chat("b", "a")), setOf("a")))
        assertTrue(archivable(chat("ok"), false)); assertFalse(archivable(chat("ok"), true)); assertFalse(archivable(chat("arc", status = "archived"), false)); assertFalse(archivable(chat("busy", gen = true), false))
    }

    @Test fun aLeadWaitsUntilItsWorkIsKnown() {
        val tree = listOf(chat("top"), chat("kid", "top"), chat("loose"))
        assertTrue(leadUnread(tree, "top", known = false)); assertFalse(leadUnread(tree, "top", known = true))
        assertFalse(leadUnread(tree, "kid", known = false)); assertFalse(leadUnread(tree, "loose", known = false))
        assertTrue(noLeadsHere(ApiError(404, ""))); assertFalse(noLeadsHere(ApiError(500, ""))); assertFalse(noLeadsHere(java.io.IOException()))
    }
}
