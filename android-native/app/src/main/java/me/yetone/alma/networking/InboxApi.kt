// The inbox (docs/inbox.md): every chat that waits for the user's answer or
// has something to read, one row a chat. Each computer works out its own;
// the phone puts them together (inbox/InboxModel.kt).
// Port of Networking/InboxAPI.swift.

package me.yetone.alma.networking

import me.yetone.alma.agents.HerdrPR
import me.yetone.alma.lead.Lead
import me.yetone.alma.support.JsonValue

/** GET /api/inbox, and what every write answers with. [json]: as it came,
 *  for the copy on disk (InboxFeed). */
class InboxList private constructor(
    val rev: Double, val items: List<InboxItem>, val json: JsonValue,
    /** What was read or dealt with, for looking at it again; not in [items]. */
    val read: List<InboxItem>,
    /** Which computer's agents these are: [InboxItem.Open.mesh] begins with
     *  it. Empty from an Alma that doesn't say. */
    val core: String,
    /** This Alma can say once a day what waits ([AppSettings.inboxReminder]). */
    val daily: Boolean,
) {
    override fun equals(other: Any?) =
        other is InboxList && other.rev == rev && other.items == items && other.read == read && other.core == core && other.daily == daily
    override fun hashCode() = 31 * (31 * rev.hashCode() + items.hashCode()) + read.hashCode()

    companion object {
        /** Null when it isn't an inbox: an older Alma answers a route it
         *  doesn't know with its web page. */
        fun from(j: JsonValue?): InboxList? {
            val items = j?.get("items")?.array ?: return null
            val rev = j["rev"]?.double ?: return null
            return InboxList(rev, items.mapNotNull { InboxItem.from(it) }, j, j["read"]?.array.orEmpty().mapNotNull { InboxItem.from(it) },
                j["core"]?.string ?: "", j["daily"]?.bool == true)
        }
    }
}

/** One chat's row. */
data class InboxItem(
    /** `alma:<thread>` or `herdr:<pane>`. */
    val key: String,
    val group: Group,
    val source: Source = Source.Alma,
    val kind: Kind = if (group == Group.Decide) Kind.Question else Kind.Reply,
    val title: String = "",
    val project: String = "",
    val agent: String = "",
    /** The ask, or how the reply begins. */
    val preview: String = "",
    /** Since when it waits, Unix ms. */
    val at: Long = 0,
    /** Hidden until then, Unix ms; 0 when it isn't put off. */
    val later: Long = 0,
    /** It leads threads: theirs are in [asks] too. */
    val lead: Boolean = false,
    val asks: List<InboxAsk> = emptyList(),
    val open: Open = Open(),
    /** The board card this chat finished, for the user to accept. */
    val card: InboxBoardCard? = null,
    /** Its pull request, waiting for the user. */
    val pr: InboxPR? = null,
    /** Looked at, and still waiting: quiet until something changes. */
    val seen: Boolean = false,
    /** When it was read or dealt with, Unix ms; 0 while it waits. */
    val readAt: Long = 0,
    /** Read, and can go back to the list. */
    val back: Boolean = false,
) {
    /** [Read] is kept for looking at it again: none of it waits. */
    enum class Group { Decide, Review, Read }
    enum class Source { Alma, Bot, Herdr, Board }
    enum class Kind { Question, Approval, Screen, Expired, Legion, Run, Reply, Failed, Card, Pr }

    data class Open(
        val threadId: String = "", val pane: String = "", val tab: String = "", val workspace: String = "",
        /** A card with no chat of its own opens on its board. */
        val boardId: String = "", val cardId: String = "",
        /** An agent's chat, the same on every computer that shows it. */
        val mesh: String = "",
    )

    val scheduled: Boolean get() = title.startsWith(CRON) && title.length > CRON.length

    /** The title as it is shown. */
    val name: String get() = Lead.titleOf(if (scheduled) title.substring(CRON.length) else title)

    /** Reading a reply is the end of it; a card or a pull request waits on,
     *  so it is put away or dealt with. */
    val stays: Boolean get() = card != null || pr != null
    val doneTitle: String get() = if (card == null) "Done" else "Keep in Review"
    val openTitle: String get() = if (open.cardId.isEmpty()) "Open Chat" else "Open Card"
    /** What was looked at: the same one again is no news. */
    val sign: String get() = "$kind@$at|${card?.id ?: ""}|${pr?.let { it.url + " " + it.need } ?: ""}"

    companion object {
        /** How the server names a scheduled task's own chat. The clock is
         *  the row's mark, not two more things before the name. */
        private const val CRON = "⏰ Cron:"

        private inline fun <reified T : Enum<T>> named(s: String?): T? = enumValues<T>().firstOrNull { it.name.equals(s, ignoreCase = true) }

        fun from(j: JsonValue): InboxItem? {
            val key = j["key"]?.string?.takeIf { it.isNotEmpty() } ?: return null
            val group = named<Group>(j["group"]?.string) ?: return null
            fun words(k: String) = j[k]?.string?.trim() ?: ""
            val o = j["open"]
            return InboxItem(
                key, group,
                named<Source>(j["source"]?.string) ?: Source.Alma,
                named<Kind>(j["kind"]?.string) ?: if (group == Group.Decide) Kind.Question else Kind.Reply,
                words("title"), words("project"), words("agent"), words("preview"),
                j["at"]?.double?.toLong() ?: 0, j["later"]?.double?.toLong() ?: 0, j["lead"]?.bool ?: false,
                (j["asks"]?.array ?: emptyList()).mapNotNull { InboxAsk.from(it) },
                Open(o?.get("threadId")?.string ?: "", o?.get("pane")?.string ?: "", o?.get("tab")?.string ?: "", o?.get("workspace")?.string ?: "",
                    o?.get("boardId")?.string ?: "", o?.get("cardId")?.string ?: "", o?.get("mesh")?.string ?: ""),
                InboxBoardCard.from(j["card"]), InboxPR.from(j["pr"]), j["seen"]?.bool ?: false,
                j["readAt"]?.double?.toLong() ?: 0, j["back"]?.bool ?: false,
            )
        }
    }
}

/** A board card whose work waits for the user. */
data class InboxBoardCard(val id: String, val boardId: String = "", val board: String = "", val title: String = "") {
    companion object {
        fun from(j: JsonValue?): InboxBoardCard? {
            val id = j?.get("id")?.string?.takeIf { it.isNotEmpty() } ?: return null
            return InboxBoardCard(id, j["boardId"]?.string ?: "", j["board"]?.string?.trim() ?: "", j["title"]?.string?.trim() ?: "")
        }
    }
}

/** A chat's pull request that waits for the user, and what for. */
data class InboxPR(val number: Int, val url: String, val title: String = "", val need: Need = Need.Review) {
    enum class Need { Fail, Conflict, Changes, Review, Merge }

    val broken: Boolean get() = need == Need.Fail || need == Need.Conflict
    val line: String get() = if (number > 0) "#$number $title".trim() else title

    companion object {
        fun from(j: JsonValue?): InboxPR? {
            val url = j?.get("url")?.string?.takeIf { it.isNotEmpty() } ?: return null
            val need = j["need"]?.string
            return InboxPR(
                j["number"]?.double?.toInt() ?: 0, url, j["title"]?.string?.trim() ?: "",
                Need.entries.firstOrNull { it.name.equals(need, ignoreCase = true) } ?: Need.Review,
            )
        }
    }
}

/** One thing a row's chat, or a thread of its lead's, waits for. */
data class InboxAsk(
    val askId: String,
    /** The chat that asks: the row's, or a thread it leads. */
    val ref: String,
    /** The names on the way to that thread. */
    val from: List<String> = emptyList(),
    val at: Long = 0,
    /** Its turn is over: the answer goes to the chat as a new message. */
    val expired: Boolean = false,
    /** Can only be looked at. */
    val readOnly: Boolean = false,
    /** Null for a screen that could not be read. */
    val ask: LeadAsk? = null,
) {
    val id: String get() = "$ref|$askId"

    /** Allowed or denied: it can't be left without an answer. */
    val isApproval: Boolean get() = ask?.source == LeadAsk.Source.Approval

    companion object {
        fun from(j: JsonValue): InboxAsk? {
            val id = j["id"]?.string ?: return null
            val ref = j["ref"]?.string?.takeIf { it.isNotEmpty() } ?: return null
            return InboxAsk(
                id, ref, (j["from"]?.array ?: emptyList()).mapNotNull { it.string?.takeIf(String::isNotEmpty) },
                j["at"]?.double?.toLong() ?: 0, j["expired"]?.bool ?: false, j["readOnly"]?.bool ?: false, LeadJson.ask(j["ask"]),
            )
        }
    }
}

/** What a row's chat was asked, and what it last said. */
data class InboxDetail(val you: String = "", val says: String = "", val pr: HerdrPR? = null) {
    companion object {
        fun from(j: JsonValue?) = InboxDetail(j?.get("you")?.string?.trim() ?: "", j?.get("says")?.string?.trim() ?: "", j?.get("pr")?.let { HerdrPR.from(it) })
    }
}

/** A write the computer refused, with the list as it is now. */
class InboxRefused(val status: Int, message: String, val list: InboxList?) : Exception(message) {
    /** The agent moved on, or was answered elsewhere. */
    val movedOn: Boolean get() = status == 409
}

class InboxApi(val backend: Backend) {
    private fun q(s: String) = java.net.URLEncoder.encode(s, "UTF-8").replace("+", "%20")

    /** Null from an Alma too old for the inbox: a 404, or no inbox in the
     *  answer. Any other failure throws, to be asked again. */
    suspend fun list(): InboxList? {
        val r = backend.get("/api/inbox")
        if (r.status == 404) return null
        if (!r.isOK) throw ApiError(r.status, "HTTP ${r.status}")
        return r.read(InboxList::from)
    }

    /** [ref]: a thread the row's chat leads, when it isn't the chat itself. */
    suspend fun item(key: String, ref: String? = null): InboxDetail {
        val r = backend.get("/api/inbox/item?key=" + q(key) + (ref?.takeIf { it != key }?.let { "&ref=" + q(it) } ?: ""))
        if (!r.isOK) throw ApiError(r.status, r.json?.get("error")?.string ?: "HTTP ${r.status}")
        return r.read(InboxDetail::from)
    }

    /** Keyed: a tunnel that dropped before the answer asks again, and the
     *  computer sends the agent the answer once. */
    suspend fun answer(ref: String, ask: String, answers: List<LeadAskAnswer>): InboxList? =
        write("answer", JsonValue.of("ref" to ref, "ask" to ask, "answers" to answers.map { it.json }))

    suspend fun dismiss(ref: String, ask: String): InboxList? = write("dismiss", JsonValue.of("ref" to ref, "ask" to ask))

    /** Null brings them back. */
    suspend fun later(keys: List<String>, until: Long?): InboxList? = write("later", JsonValue.of("keys" to keys, "until" to until))

    /** [at]: read up to then, Unix ms; what came after stays unread.
     *  [seen]: only looked at, so a card or a pull request stays, quiet. */
    suspend fun read(keys: List<String>, unread: Boolean = false, seen: Boolean = false, at: Long = 0): InboxList? {
        val body = buildList<Pair<String, Any?>> {
            add("keys" to keys)
            if (unread) add("unread" to true)
            if (seen) add("seen" to true)
            if (at > 0) add("at" to at)
        }
        return write("read", JsonValue.of(*body.toTypedArray()))
    }

    /** The user takes a board card's work. */
    suspend fun accept(card: String) = write("card", JsonValue.of("id" to card, "do" to "done"))

    /** Back to its agent, with what is still missing. */
    suspend fun sendBack(card: String, text: String) = write("card", JsonValue.of("id" to card, "do" to "send", "text" to text))

    private suspend fun write(what: String, body: JsonValue): InboxList? {
        val r = backend.post("/api/inbox/$what", body, Idempotency.newKey())
        val list = r.read(InboxList::from)
        if (!r.isOK) throw InboxRefused(r.status, r.json?.get("error")?.string ?: "HTTP ${r.status}", list)
        return list
    }
}
