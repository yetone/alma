package me.yetone.alma.app

/** The notification group survives process death in Android's active notifications.
 * Lengths keep thread ids containing colons distinct. Older senders have no message id. */
internal data class ReplyChat(val mac: String?, val threadId: String) {
    val group = "replies:${mac.orEmpty()}:${threadId.length}:$threadId:"
    val legacy = "reply:$threadId"

    fun tag(messageId: String?): String =
        messageId?.trim()?.takeIf { it.isNotEmpty() }?.let { group + it } ?: legacy

    fun owns(tag: String?) = tag == legacy || tag?.startsWith(group) == true
}

/** Called on the main thread by both the live socket and FCM. A retry after a
 * read should not put the reply back in New Replies or ring again. */
internal class ReplyAlerts {
    private val recent = linkedSetOf<String>()

    fun first(chat: ReplyChat, messageId: String?): Boolean {
        if (messageId.isNullOrBlank()) return true
        if (!recent.add(chat.tag(messageId))) return false
        if (recent.size > 256) recent.remove(recent.first())
        return true
    }
}
