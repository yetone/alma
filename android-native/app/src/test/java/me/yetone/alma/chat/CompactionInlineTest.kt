package me.yetone.alma.chat

import me.yetone.alma.support.JsonValue
import org.junit.Assert.*
import org.junit.Test
import java.time.Instant

/** A mid-turn compaction's indicator draws inside its reply where the kept tail starts (Discord: tangcuyu). */
class CompactionInlineTest {
    private fun msg(id: String, meta: String = "{}", parts: List<Part> = emptyList(), role: MessageRole = MessageRole.Assistant) = ChatMessage(
        id = id,
        threadId = "t1",
        role = role,
        parts = parts,
        metadata = MessageMetadata(JsonValue.parse(meta)!!),
        createdAt = Instant.EPOCH,
    )

    private val parts = (0 until 6).map { Part(index = it, kind = if (it % 2 == 0) PartKind.StepStart else PartKind.Tool) }

    @Test fun midTurnCompactionDrawsInsideItsReply() {
        val reply = msg("t1--r1", """{"compactedPartsBefore":2}""", parts)
        val ind = msg("t1--compaction-1", """{"isCompactionIndicator":true,"liveTurnMessageId":"t1--r1"}""")
        val placed = CompactionInline.place(listOf(msg("t1--u1", role = MessageRole.User), reply, ind))
        assertEquals(ind.id, placed.byReply["t1--r1"]?.id)
        assertEquals(setOf(ind.id), placed.inlined)
        assertEquals(2, CompactionInline.cut(reply))
    }

    /** Kept the whole reply: no compactedPartsBefore, the seam opens the reply (Discord: tangcuyu, 0.4.1412). */
    @Test fun compactionThatKeptTheWholeReplyOpensIt() {
        val reply = msg("t1--r1", parts = parts)
        val ind = msg("t1--compaction-1", """{"isCompactionIndicator":true,"liveTurnMessageId":"t1--r1"}""")
        val placed = CompactionInline.place(listOf(msg("t1--u1", role = MessageRole.User), reply, ind))
        assertEquals(ind.id, placed.byReply["t1--r1"]?.id)
        assertEquals(setOf(ind.id), placed.inlined)
        assertEquals(0, CompactionInline.cut(reply))
    }

    @Test fun runningCompactionPrecedesOnlyMessagesStillWaitingForTheModel() {
        val reply = msg("reply")
        val sent = msg("sent", """{"steering":true,"steeringState":"delivered"}""", role = MessageRole.User)
        val first = msg("first", """{"steering":true,"steeringState":"queued"}""", role = MessageRole.User)
        val second = msg("second", """{"steering":true}""", role = MessageRole.User)
        fun position(messages: List<ChatMessage>, compacting: Boolean = true): Int? {
            val states = SteeringDeliveryState.states(messages, generating = true)
            return CompactionInline.beforeQueued(messages, states, compacting)
        }

        assertEquals(1, position(listOf(reply, first)))
        assertEquals(2, position(listOf(reply, sent, first, second)))
        assertEquals(0, position(listOf(second)))
        assertNull(position(listOf(reply, first), compacting = false))
        assertNull(position(listOf(first, reply, sent)))
        assertNull(position(listOf(msg("ordinary", role = MessageRole.User))))
        assertNull(position(emptyList()))
    }

    @Test fun preRequestIndicatorKeepsItsRow() {
        val reply = msg("t1--r1", parts = parts)
        val pre = msg("t1--compaction-0", """{"isCompactionIndicator":true}""")
        val gone = msg("t1--compaction-1", """{"isCompactionIndicator":true,"liveTurnMessageId":"t1--nope"}""")
        val placed = CompactionInline.place(listOf(pre, reply, gone))
        assertTrue(placed.byReply.isEmpty())
        assertTrue(placed.inlined.isEmpty())
    }
}
