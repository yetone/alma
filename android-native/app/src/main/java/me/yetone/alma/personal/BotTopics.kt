package me.yetone.alma.personal

import kotlinx.coroutines.launch
import me.yetone.alma.app.AppModel
import me.yetone.alma.chat.ChatThread
import me.yetone.alma.chat.ComposerDrafts
import me.yetone.alma.design.MenuItem
import me.yetone.alma.networking.ApiError
import me.yetone.alma.support.Haptics
import me.yetone.alma.support.L10n

/*
 * A bot's several open chats, one for each thing it is on
 * (X: @huangqiqiqiqiqi), as under its row on the desktop
 * (desktop-native/internal/app/bots_topics.go). Its face opens its main
 * chat; the others, its topics, are in the menu held on the face and on the
 * title of any of its chats, and out of the chat list. An archived topic is
 * among the bot's Past Chats. Alma herself has none: her other chats are
 * ordinary chats.
 */

val BotProfile.hasTopics: Boolean get() = enabled && !isDefault

/** The bot one of whose topics this chat is. */
fun BotsModel.topicBot(threadId: String): BotProfile? {
    val id = chatBot[threadId] ?: return null
    return bots.firstOrNull { it.id == id && it.hasTopics && it.dmThreadId != threadId }
}

/** The ids of the bot's topics, in no order. */
fun BotsModel.topicIds(bot: BotProfile): List<String> =
    if (!bot.hasTopics) emptyList() else chatBot.mapNotNull { (id, of) -> id.takeIf { of == bot.id && id != bot.dmThreadId } }

/** The bot's topics, the newest first. */
fun BotsModel.topics(bot: BotProfile, threads: List<ChatThread>): List<ChatThread> {
    val ids = topicIds(bot).toSet()
    return if (ids.isEmpty()) emptyList() else threads.filter { it.id in ids }.sortedByDescending { it.updatedAt }
}

object BotTopics {
    /** Opens a topic with the bot beside its other chats, or in the place of
     *  [replacing] (/new in it), with [draft] in its composer. Returns the
     *  chat to show; throws what the user is to be told. */
    suspend fun start(app: AppModel, bot: BotProfile, replacing: String? = null, draft: String = ""): String {
        val api = app.api?.takeIf { app.status.isOnline } ?: throw ApiError(0, L10n.tr("Your computer is offline"))
        val pairing = app.pairing?.id
        val tid = try {
            api.openBotChat(bot.id, replacing)
        } catch (e: ApiError) {
            if (e.status == 404) throw ApiError(404, L10n.tr("Update Alma on your computer to open several chats with a bot."))
            throw e
        }
        if (draft.isNotEmpty()) {
            ComposerDrafts.save(pairing, tid, draft)
            ComposerDrafts.flush()
        }
        Haptics.selection()
        app.bots.adoptTopic(tid, bot.id)
        return tid
    }

    /** What a topic's row in a menu leads with: that it waits for you, is
     *  worked on or has news, else a plain bubble. */
    fun symbol(app: AppModel, id: String): String = when {
        app.waitingKind(id) != null -> "exclamationmark.bubble"
        id in app.generatingIds -> "ellipsis.bubble"
        id in app.newReplies.unseen -> "bubble.left.fill"
        else -> "bubble.left"
    }

    /** The bot's chat its face opens: the main one, or the topic its mark is
     *  about when the main one has nothing new. */
    fun behindFace(app: AppModel, bot: BotProfile): String? {
        fun news(id: String) = app.waitingKind(id) != null || id in app.newReplies.unseen
        val dm = bot.dmThreadId
        if (dm != null && news(dm)) return dm
        return app.bots.topicIds(bot).filter(::news).minOrNull() ?: dm
    }

    /** A bot's open chats in the menu of any of them, the current one
     *  ticked: the main one by the bot's name, then its topics, New Topic
     *  and, in a topic, Archive. */
    fun menu(app: AppModel, bot: BotProfile, current: String, failed: (String) -> Unit): List<MenuItem> = buildList {
        if (!bot.hasTopics) return@buildList
        val topics = app.bots.topics(bot, app.threads)
        val chats = listOfNotNull(bot.dmThreadId?.let { it to bot.name }) + topics.map { it.id to it.displayTitle }
        val online = app.status.isOnline
        if (chats.size > 1) for ((id, title) in chats) {
            add(MenuItem(title, checked = id == current) { if (id != current) { Haptics.selection(); app.requestedThreadId = id } })
        }
        add(MenuItem("New Topic", "plus.bubble", enabled = online) {
            app.scope.launch {
                try { app.requestedThreadId = start(app, bot) }
                catch (e: kotlinx.coroutines.CancellationException) { throw e }
                catch (e: Exception) { failed(e.message ?: "Request failed") }
            }
        })
        if (current != bot.dmThreadId) {
            val topic = topics.firstOrNull { it.id == current }
            add(MenuItem("Archive", "archivebox", enabled = online && topic != null && app.canArchive(topic)) {
                Haptics.selection()
                bot.dmThreadId?.let { app.requestedThreadId = it }
                app.scope.launch { app.archiveThread(current) }
            })
        }
    }
}
