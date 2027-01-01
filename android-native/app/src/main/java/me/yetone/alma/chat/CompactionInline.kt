package me.yetone.alma.chat

/**
 * A compaction in the middle of a turn is stored when the turn ends: its
 * indicator row comes after the whole reply, so "Context compacted" sat
 * under the reply, right above the composer, turn after turn (Discord:
 * tangcuyu). The indicator names its reply (`liveTurnMessageId`) and the
 * reply says where the kept tail starts (`compactedPartsBefore`): the seam
 * draws inside the reply at that step, and the indicator's own row draws
 * nothing. A compaction that kept the whole reply stores no
 * `compactedPartsBefore` (the server writes it only when > 0): its seam
 * opens the reply, not a row under it (Discord: tangcuyu, 0.4.1412).
 * Mirrors iOS CompactionInline.swift.
 */
object CompactionInline {
    data class Placement(
        /** Reply id → the compaction inside it. */
        val byReply: Map<String, ChatMessage> = emptyMap(),
        /** Indicators drawn inside their reply. */
        val inlined: Set<String> = emptySet(),
    )

    fun place(messages: List<ChatMessage>): Placement {
        val replies = messages.filter { it.role == MessageRole.Assistant }.map { it.id }.toSet()
        if (replies.isEmpty()) return Placement()
        val byReply = HashMap<String, ChatMessage>()
        val inlined = HashSet<String>()
        for (m in messages) {
            if (!m.metadata.isCompactionIndicator) continue
            val id = m.metadata.raw["liveTurnMessageId"]?.string ?: continue
            if (id !in replies) continue
            byReply[id] = m
            inlined.add(m.id)
        }
        return Placement(byReply, inlined)
    }

    /** The running indicator goes before the first message still waiting for
     *  the model. Only the rows since the last reply can be queued. */
    fun beforeQueued(messages: List<ChatMessage>, states: Map<String, SteeringDeliveryState>, compacting: Boolean): Int? {
        if (!compacting) return null
        var first: Int? = null
        for (i in messages.lastIndex downTo 0) {
            if (messages[i].role == MessageRole.Assistant) break
            if (states[messages[i].id] == SteeringDeliveryState.Queued) first = i
        }
        return first
    }

    /** The part a mid-turn compaction kept the reply from; 0: the whole reply. */
    fun cut(m: ChatMessage): Int {
        val k = m.metadata.raw["compactedPartsBefore"]?.int ?: return 0
        return if (k > 0) minOf(k, m.parts.size) else 0
    }
}
