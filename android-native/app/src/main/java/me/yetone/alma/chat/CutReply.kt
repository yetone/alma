package me.yetone.alma.chat

import androidx.compose.runtime.Composable
import kotlinx.coroutines.launch
import me.yetone.alma.app.AppModel
import me.yetone.alma.support.Haptics
import me.yetone.alma.support.L10n

/**
 * The chat ends on a reply a failure cut off. The error itself comes once,
 * over the live socket: a phone that was asleep then, or opens the chat
 * later, only has `turnEndReason` to go by. In her conversation and in a
 * bot's, a reply of steps alone draws no bubble, so without this the
 * person's message had nothing under it, for as long as they waited
 * (postmortem/882). Mirrors iOS's CutReply.swift.
 */
enum class CutReply {
    /** A step of it finished: go on from there, never do it twice. */
    GoOn,

    /** Nothing was done yet: answer again. */
    Again,

    /** A room has no turn to run again; whoever takes the floor speaks next. */
    RoomTurn;

    companion object {
        /** Her own rows after the cut reply don't count: the hourly "nothing
         *  to report" answers nobody, and would have taken the notice away. */
        fun of(messages: List<ChatMessage>, generating: Boolean, lastError: String?, room: Boolean): CutReply? {
            if (generating || lastError != null) return null
            val i = messages.indexOfLast { it.wasCut || !(it.role == MessageRole.System || BotIMChat.hidden(it)) }
            val last = messages.getOrNull(i)?.takeIf { it.wasCut } ?: return null
            if (room) return RoomTurn
            // `retryLast` answers the last row again, so it has to be this one.
            if (i < messages.lastIndex) return GoOn
            return if (last.parts.any { it.isTool && it.state == "output-available" }) GoOn else Again
        }
    }
}

/** The error row for a reply that was cut off and whose error this phone never heard. */
@Composable
fun CutReplyRow(cut: CutReply, model: ThreadModel, app: AppModel) {
    when (cut) {
        CutReply.GoOn -> ErrorRow("Reply interrupted", action = "Continue") {
            Haptics.selection()
            app.scope.launch { model.send(L10n.tr("Continue"), emptyList()) }
        }
        CutReply.Again -> ErrorRow("Reply interrupted") { app.scope.launch { model.retryLast() } }
        CutReply.RoomTurn -> ErrorRow("Reply interrupted", retry = null)
    }
}
