package me.yetone.alma.app

/** Main thread only. Android replaces a card per chat, but only two
 * deliveries of the same event should share an alert. */
internal class ReplyAlerts {
    enum class Action { Alert, Upgrade, Skip }

    private val requests = linkedMapOf<String, Action>()
    private val latest = mutableMapOf<String, String>()
    private val replies = linkedMapOf<String, Pair<Long, String>>()

    fun question(chat: String, id: String?, approval: Boolean): Action {
        if (id.isNullOrBlank()) return Action.Alert
        val previous = requests[id]
        if (previous != null) {
            // Only a socket approval can add buttons to the FCM card.
            if (!approval || previous != Action.Alert || latest[chat] != id) return Action.Skip
            requests[id] = Action.Upgrade
            return Action.Upgrade
        }
        latest[chat] = id
        requests[id] = if (approval) Action.Upgrade else Action.Alert
        trim()
        return Action.Alert
    }

    fun answered(id: String) {
        requests[id] = Action.Skip
        trim()
    }

    private fun trim() {
        if (requests.size <= 128) return
        val expired = requests.keys.first()
        requests.remove(expired)
        latest.values.remove(expired)
    }

    // Current reply pushes have no message ID. Pair a socket reply with
    // at most one matching FCM preview. FCM first already ends generation
    // in AppModel, so a later socket stop has wasGenerating == false.
    fun reply(chat: String, body: String, remote: Boolean, now: Long): Action {
        val preview = body.take(512).trim().substringBefore("\n\n").replace(whitespace, " ")
        if (!remote) {
            replies[chat] = now to preview
            if (replies.size > 128) replies.remove(replies.keys.first())
            return Action.Alert
        }
        val (at, text) = replies.remove(chat) ?: return Action.Alert
        val matches = text == preview || (preview.endsWith('…') && preview.length >= 100 &&
            text.startsWith(preview.dropLast(1)))
        return if (now - at in 0L..30_000L && preview.isNotEmpty() && matches)
            Action.Skip else Action.Alert
    }

    private val whitespace = Regex("\\s+")
}
