package me.yetone.alma.chat

/**
 * Startup recovery resumes an interrupted turn with a role:user message the
 * user never wrote: an envelope for the model, with the last tool calls'
 * JSON in it. It is never drawn as a bubble; one compaction-style chip
 * stands in its place (RecoveryRow). Mirrors shared/lib/recoveryMessage.ts and
 * ios-native/Alma/Chat/RecoveryMessage.swift.
 */
object RecoveryMessage {
    /** RECOVERY_TEXT_PREFIXES: rows from before the mark carry only these. */
    val prefixes = listOf(
        "[System: The app was restarted while you were in the middle of a task",
        "[System: The app was restarted mid-task",
    )

    fun isText(s: String): Boolean = prefixes.any { s.startsWith(it) }

    /** The ids of recoveries that follow another one: a run of them is one chip, the first. */
    fun repeats(messages: List<ChatMessage>): Set<String> {
        val out = HashSet<String>()
        var prev = false
        for (m in messages) {
            val r = m.isRecoveryInjected
            if (r && prev) out.add(m.id)
            prev = r
        }
        return out
    }
}

/** A turn Alma starts by herself ("a background task you started has
 *  finished") opens with a user message that is a system note and nothing
 *  else: nobody sent it. */
val ChatMessage.isSystemNote: Boolean
    get() = role == MessageRole.User && metadata.voice == null && parts.none { it.kind == PartKind.File } &&
        MessageText.cached(plainText).run { notes.isNotEmpty() && copy(notes = mutableListOf()).isEmpty }

/** The mark (0.4.1278+), `source: "recovery"` (2026-09+), or, for rows from before either, the envelope. */
val ChatMessage.isRecoveryInjected: Boolean
    get() {
        if (role != MessageRole.User) return false
        if (metadata.raw["isRecoveryInjected"]?.bool == true || metadata.raw["source"]?.string == "recovery") return true
        val first = parts.firstOrNull { it.kind == PartKind.Text } ?: return false
        return RecoveryMessage.isText(first.text)
    }
