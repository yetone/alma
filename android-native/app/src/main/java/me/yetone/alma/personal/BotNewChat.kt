package me.yetone.alma.personal

import me.yetone.alma.app.AppModel
import me.yetone.alma.chat.ChatThread
import me.yetone.alma.chat.ComposerDrafts
import me.yetone.alma.networking.ApiError
import me.yetone.alma.support.Haptics
import me.yetone.alma.support.L10n

/**
 * A bot's new chat (Discord: stir98): /new in its chat, or New Chat held on
 * its row, puts a fresh one in the place of the current one, as on the
 * desktop. The bot stays who it is, with its model, workspace and memory;
 * the old chat goes to Archived and is listed under the bot's Past Chats.
 */
object BotNewChat {
    /** How many past chats the menu lists; the rest are in Archived and in search. */
    const val PAST_MAX = 20

    /** "/new", or "/new" and what to start the new chat with. Null for
     *  anything else ("/news", "/new-page"). */
    fun command(text: String): String? {
        val t = text.trim()
        if (!t.startsWith("/new", ignoreCase = true)) return null
        val rest = t.drop(4)
        return if (rest.isEmpty() || rest[0].isWhitespace()) rest.trim() else null
    }

    /** Starts the bot's new chat, with [draft] in its composer. Returns the
     *  chat to show; throws what the user is to be told. */
    suspend fun start(app: AppModel, bot: BotProfile, draft: String = ""): String {
        val api = app.api?.takeIf { app.status.isOnline } ?: throw ApiError(0, L10n.tr("Your computer is offline"))
        val pairing = app.pairing?.id
        val tid = try {
            api.newBotDM(bot.id)
        } catch (e: ApiError) {
            if (e.status == 404) throw ApiError(404, L10n.tr("Update Alma on your computer to start a new chat with a bot."))
            throw e
        }
        if (draft.isNotEmpty()) {
            ComposerDrafts.save(pairing, tid, draft)
            ComposerDrafts.flush()
        }
        Haptics.selection()
        app.bots.refresh(api) // /new works in it at once
        if (bot.isDefault) AlmaMain.switchTo(tid, pairing)
        return tid
    }

    /** The bot's chats that were archived, newest first. */
    fun past(bot: BotProfile, threads: List<ChatThread>): List<ChatThread> =
        threads.filter { it.botDmId == bot.id && it.isArchived && it.id != bot.dmThreadId }.sortedByDescending { it.updatedAt }.take(PAST_MAX)

    /** An archived chat is named after its bot, so the menu leaves the name
     *  off ("Mia · Trip to Kyoto"). */
    fun title(title: String, bot: BotProfile): String = title.removePrefix("${bot.name} · ").ifEmpty { "New Chat" }
}
