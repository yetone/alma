// The inbox on the phone (docs/inbox.md): what every paired computer has
// waiting for the user, in one list, and the card being dealt with. The
// computers decide what is in it; this puts their lists together, keeps the
// place in them, and sends back what the user did.
// Port of Inbox/InboxModel.swift.

package me.yetone.alma.inbox

import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateMapOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import java.time.Instant
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import me.yetone.alma.agents.LaterChoice
import me.yetone.alma.agents.UndoNote
import me.yetone.alma.lead.LeadAskDraft
import me.yetone.alma.lead.LeadL
import me.yetone.alma.networking.InboxApi
import me.yetone.alma.networking.InboxAsk
import me.yetone.alma.networking.InboxBoardCard
import me.yetone.alma.networking.InboxDetail
import me.yetone.alma.networking.InboxItem
import me.yetone.alma.networking.InboxList
import me.yetone.alma.networking.InboxRefused
import me.yetone.alma.networking.LeadAskAnswer
import me.yetone.alma.support.Defaults
import me.yetone.alma.support.ErrorText

/** A chat's row, and the computer it is on. */
data class InboxRow(val computer: String, val item: InboxItem) {
    val id: String get() = "$computer|${item.key}"
    /** Its place on screen: an agent's chat keeps it when another computer
     *  shows it (InboxMerge). */
    val chat: String get() = item.open.mesh.ifEmpty { id }
    /** A question's place on the card, which it keeps the same way: its ref
     *  is the computer's own name for the chat. */
    fun place(k: InboxAsk?): String = when {
        k == null -> chat
        item.open.mesh.isEmpty() -> "$chat|${k.id}"
        else -> (listOf(chat) + k.from + k.askId).joinToString("|")
    }
}

/** What the segment wears: how many wait for a decision, or that there is
 *  only something to read. */
data class InboxBadge(val count: Int = 0, val dot: Boolean = false)

enum class InboxPart { Decide, Review, Older, Later, Past }

/** Every computer's rows in the order they are dealt with. */
data class InboxParts(
    val decide: List<InboxRow> = emptyList(),
    val review: List<InboxRow> = emptyList(),
    /** Unread for more than a week. */
    val older: List<InboxRow> = emptyList(),
    val later: List<InboxRow> = emptyList(),
    /** Read, or dealt with: not in [all], as none of it waits. */
    val past: List<InboxRow> = emptyList(),
) {
    operator fun get(p: InboxPart) = when (p) {
        InboxPart.Decide -> decide
        InboxPart.Review -> review
        InboxPart.Older -> older
        InboxPart.Later -> later
        InboxPart.Past -> past
    }

    val isEmpty: Boolean get() = decide.isEmpty() && review.isEmpty() && older.isEmpty() && later.isEmpty()
    val all: List<InboxRow> get() = decide + review + older + later

    companion object {
        const val OLD_AFTER = 7L * 24 * 3600 * 1000

        /** What was looked at and waits on comes after what is new. */
        private val NEWEST = compareBy<InboxRow> { it.item.seen }.thenByDescending { it.item.at }

        /** What has waited longest first, then the newest replies. Two of the
         *  same moment keep their order: it never flickers. */
        fun of(rows: List<InboxRow>, now: Long, past: List<InboxRow> = emptyList()): InboxParts {
            val live = rows.mapTo(HashSet()) { it.id }
            val (put, here) = rows.partition { it.item.later > 0 }
            val (decide, read) = here.partition { it.item.group == InboxItem.Group.Decide }
            val (older, review) = read.partition { now - it.item.at > OLD_AFTER }
            return InboxParts(
                decide.sortedBy { it.item.at }, review.sortedWith(NEWEST),
                older.sortedWith(NEWEST), put.sortedBy { it.item.later },
                past.filter { it.id !in live }.sortedByDescending { it.item.readAt },
            )
        }
    }
}

class InboxModel(private val scope: CoroutineScope, private val clock: () -> Long = System::currentTimeMillis) {
    var parts by mutableStateOf(InboxParts()); private set
    var badge by mutableStateOf(InboxBadge()); private set
    /** A paired computer keeps an inbox: the segment is there. As it was last
     *  time until one has said, so it doesn't come in late. */
    var available by mutableStateOf(runCatching { Defaults.bool(AVAILABLE) }.getOrDefault(false)); private set
    /** Computers that can't be reached: their rows can only be looked at. */
    var offline by mutableStateOf<Set<String>>(emptySet()); private set
    /** Computers that can say once a day what waits: older ones have nothing
     *  to set. */
    var daily by mutableStateOf<Set<String>>(emptySet()); private set
    /** A list came, from a computer or from disk; until then there is no
     *  saying that nothing waits. */
    var loaded by mutableStateOf(false); private set
    /** Earlier and Later start folded. */
    var unfolded by mutableStateOf<Set<InboxPart>>(emptySet()); private set

    // The card on show.
    var current by mutableStateOf<InboxRow?>(null); private set
    /** Which of its asks. */
    var askAt by mutableStateOf(0); private set
    /** The row left the list without this phone: its card stays, and says so. */
    var elsewhere by mutableStateOf(false); private set
    /** The answer on its way: whose, and the option (0 for Send, [NO_ANSWER]). */
    var sending by mutableStateOf<Sending?>(null); private set
    var failure by mutableStateOf<String?>(null); private set
    var undo by mutableStateOf<UndoNote?>(null); private set
    private val details = mutableStateMapOf<String, Detail>()

    data class Sending(val ask: String, val option: Int)
    data class Detail(val at: Long, val value: InboxDetail? = null, val failed: String? = null, val busy: Boolean = false)

    val feeds = LinkedHashMap<String, InboxFeed>()
    /** Rows out of the list before their computer has said so. */
    private val gone = HashMap<String, Int>()
    /** The same chats on other computers (InboxMerge). */
    private var copies = emptyMap<String, List<InboxRow>>()
    private var stands = emptyMap<String, String>()
    private val kept = HashSet<String>()
    /** What a row was when it was told as looked at. */
    private val looked = HashMap<String, String>()
    /** What is being written for a card sent back, by its row. */
    private val lacks = HashMap<String, String>()
    private var place = 0
    private var shownAt = Long.MIN_VALUE / 2
    private var want: String? = null
    private val drafts = HashMap<String, LeadAskDraft>()
    private var undoEnds: Job? = null
    /** A coding agent's round was read here: its own list hears of it. */
    var paneRead: (computer: String, pane: String) -> Unit = { _, _ -> }
    /** Rows that left: what announced them can go. */
    var left: (List<InboxRow>) -> Unit = {}

    // ---- The computers ----

    /** The computers there are now, in the order they are shown. */
    fun use(want: List<InboxFeed>) {
        for ((id, f) in feeds.toMap()) if (want.none { it === f }) {
            f.changed = {}
            f.stop()
            feeds.remove(id)
        }
        for (f in want) if (f.computer !in feeds) {
            feeds[f.computer] = f
            f.changed = ::rebuild
            f.start()
        }
        rebuild()
    }

    fun resume(proved: (String) -> Boolean) {
        for ((id, f) in feeds) {
            f.recheck()
            if (proved(id)) f.redialNow() else f.kick()
        }
        rebuild()
    }

    suspend fun refresh() = coroutineScope { for (f in feeds.values.toList()) launch { f.refreshed() } }

    /** The lists put together again; what is on screen is told only of what
     *  changed. */
    fun rebuild() {
        val had = parts
        val hadCopies = copies
        val lists = InboxMerge(feeds.entries.sortedBy { it.key }.mapNotNull { (id, f) -> f.list?.let { InboxMerge.Source(id, it, f.offline) } })
        copies = lists.copies
        stands = lists.stands
        val now = InboxParts.of(lists.rows.filter { it.id !in gone }, clock(), lists.past.filter { it.id !in gone })
        if (now != parts) parts = now
        offline = feeds.values.filter { it.offline }.map { it.computer }.toSet()
        daily = feeds.values.filter { it.list?.daily == true }.map { it.computer }.toSet()
        if (!loaded && feeds.values.any { it.list != null }) loaded = true
        if (feeds.values.any { it.supported == true }) keep(true)
        else if (feeds.isNotEmpty() && feeds.values.all { it.supported == false }) keep(false)
        badge = InboxBadge(now.decide.size, now.decide.isEmpty() && now.review.any { !it.item.seen })
        settle()
        // One whose chat another computer shows now is still there.
        val still = now.all.flatMapTo(HashSet()) { listOf(it.id, it.chat) }
        val went = had.all.filter { it.id !in still && it.chat !in still && it.computer in feeds }
        if (went.isNotEmpty()) left(went + went.flatMap { hadCopies[it.item.open.mesh].orEmpty() })
    }

    private fun keep(now: Boolean) {
        if (available == now) return
        available = now
        runCatching { Defaults.set(AVAILABLE, now) }
    }

    // ---- The rows ----

    fun isOpen(p: InboxPart) = p == InboxPart.Decide || p == InboxPart.Review || p in unfolded

    /** How many of a part are new: what was looked at waits on, uncounted. */
    fun news(p: InboxPart): Int = if (p == InboxPart.Past) 0 else parts[p].count { !it.item.seen }

    fun fold(p: InboxPart) { unfolded = if (p in unfolded) unfolded - p else unfolded + p }

    /** The rows on show, in the order the cards follow each other. */
    val deck: List<InboxRow> get() = InboxPart.entries.filter(::isOpen).flatMap { parts[it] }

    /** Those of them that wait: what was read never comes up by itself. */
    val waiting: List<InboxRow> get() = deck.filter { it.item.group != InboxItem.Group.Read }

    /** Where the card is among those of its part, from 1, and how many. */
    val position: Pair<Int, Int>? get() {
        val cur = current?.takeIf { !elsewhere } ?: return null
        for (p in InboxPart.entries) {
            val i = parts[p].indexOfFirst { it.id == cur.id }
            if (i >= 0) return i + 1 to parts[p].size
        }
        return null
    }

    /** The row, or the one that stands for it: the same chat from another
     *  computer. */
    private fun row(id: String) = find(id, parts.all)

    /** The same, one that was read too. */
    private fun anyRow(id: String) = row(id) ?: find(id, parts.past)
    private fun find(id: String, rows: List<InboxRow>) =
        rows.firstOrNull { it.id == id } ?: stands[id]?.let { other -> rows.firstOrNull { it.id == other } }

    /** The rows and the same chats on the other computers there are: what is
     *  done with one is done with all. */
    private fun everywhere(rows: List<InboxRow>): List<InboxRow> {
        val ids = rows.mapTo(HashSet()) { it.id }
        return rows + rows.flatMap { copies[it.item.open.mesh].orEmpty() }.filter { it.id !in ids && canAct(it) }
    }

    fun canAct(r: InboxRow) = r.computer !in offline

    // ---- The card ----

    fun open(r: InboxRow) {
        if (r.id != current?.id) leaveCard()
        show(anyRow(r.id) ?: r)
    }

    /** By the chat a notification is of, or by a thread it leads that asks.
     *  False when it isn't in the list (yet). */
    fun open(computer: String, ref: String): Boolean {
        row("$computer|$ref")?.let { open(it); return true }
        for (r in parts.all + copies.values.flatten()) if (r.computer == computer) {
            val k = r.item.asks.firstOrNull { it.ref == ref } ?: continue
            val shown = row(r.id) ?: continue
            open(shown)
            pickAsk(shown.item.asks.indexOfFirst { shown.place(it) == r.place(k) }.coerceAtLeast(0))
            return true
        }
        return false
    }

    private fun show(r: InboxRow) {
        val rows = deck
        place = rows.indexOfFirst { it.id == r.id }.takeIf { it >= 0 } ?: minOf(place, rows.size)
        current = r
        askAt = 0
        elsewhere = false
        failure = null
        shownAt = clock()
        loadDetail(r, ask)
        // The next one is there before it is asked for.
        rows.getOrNull(place + 1)?.let { loadDetail(it, it.item.asks.firstOrNull()) }
    }

    /** The card's page went away. */
    fun close() {
        leaveCard()
        current = null
        elsewhere = false
        failure = null
        askAt = 0
        place = 0
    }

    /** [n] cards on from this one. */
    fun move(n: Int) {
        val to = target(n) ?: return
        val at = place
        leaveCard()
        // The one just read is out of the list: the next is in its place.
        val r = anyRow(to.id) ?: return
        show(r)
        if (n > 0 && place > at + n) place = at + n
    }

    fun canMove(n: Int) = target(n) != null

    /** Something comes up once this one is dealt with. */
    val hasMore: Boolean get() = waiting.any { it.id != current?.id } || (current?.item?.asks?.size ?: 0) > 1

    fun partOf(r: InboxRow): InboxPart? = InboxPart.entries.firstOrNull { p -> parts[p].any { it.id == r.id } }

    private fun target(n: Int): InboxRow? {
        var to = place + n
        if (elsewhere && n > 0) to -= 1 // the row below is in its place already
        val r = deck.getOrNull(to)?.takeIf { it.id != current?.id } ?: return null
        // What waits and what was read are looked through each for itself.
        return r.takeIf { (it.item.group == InboxItem.Group.Read) == (current?.item?.group == InboxItem.Group.Read) }
    }

    /** On to the card now in the place of the one dealt with, else the last;
     *  with none left the list is empty. */
    /** The next card. [past]: the row just dealt with, which may stay for
     *  another reason: it isn't the next one. */
    private fun advance(past: String = "") {
        val rows = waiting
        val at = place
        current = null
        elsewhere = false
        failure = null
        if (rows.isEmpty()) {
            askAt = 0
            place = 0
            return
        }
        var to = at.coerceIn(0, rows.size - 1)
        if (rows[to].id == past && to + 1 < rows.size) to++
        show(rows[to])
    }

    /** Goes past a card that was dealt with elsewhere. */
    fun skip() { if (elsewhere) advance() }

    /** A reply that was looked at, and not kept, is read. */
    private fun leaveCard() {
        val r = current ?: return
        if (elsewhere || r.item.group != InboxItem.Group.Review || r.item.later != 0L || r.id in kept) return
        if (clock() - shownAt < SEEN_AFTER || details[detailId(r, null)]?.value == null) return
        if (r.item.stays) look(listOf(r)) else read(listOf(r))
    }

    /** Follows the card through a change of the list: nothing moves under
     *  the user's eyes. */
    private fun settle() {
        want?.let { w ->
            val r = row(w) ?: return@let
            want = null
            partOf(r)?.let { if (!isOpen(it)) unfolded = unfolded + it }
            show(r)
            return
        }
        val cur = current ?: return
        // One that waited and was read somewhere else stays as it is; one that
        // was opened as read is still that.
        val r = if (cur.item.group == InboxItem.Group.Read) anyRow(cur.id) else row(cur.id)
        if (r != null) {
            if (r.id != cur.id) {
                // An answer on its way is its own computer's.
                if (sending != null) return
                carry(cur, r)
            }
            deck.indexOfFirst { it.id == r.id }.let { if (it >= 0) place = it }
            elsewhere = false
            if (r != cur) {
                current = r
                if (askAt >= r.item.asks.size) askAt = 0
                loadDetail(r, ask)
            }
        } else if (sending == null && cur.id !in gone) {
            elsewhere = true
            place = minOf(place, deck.size)
        }
    }

    /** The chat on the card is shown from another computer now, the one it
     *  runs on back or gone: what was begun, and what is on show, go along. */
    private fun carry(a: InboxRow, b: InboxRow) {
        for (k in b.item.asks) {
            val was = a.item.asks.firstOrNull { a.place(it) == b.place(k) } ?: continue
            drafts.remove(a.computer + "|" + was.id)?.let { drafts[b.computer + "|" + k.id] = it }
            lend(detailId(a, was), detailId(b, k))
        }
        lend(detailId(a, null), detailId(b, null))
        lacks.remove(a.id)?.let { lacks[b.id] = it }
        if (kept.remove(a.id)) kept.add(b.id)
    }

    /** The words are the same: they stay on show until its own are read. */
    private fun lend(a: String, b: String) {
        val v = details[a]?.value ?: return
        if (details[b] == null) details[b] = Detail(-1, v)
    }

    /** The ask on the card. */
    val ask: InboxAsk? get() = current?.item?.asks?.getOrNull(askAt)

    fun pickAsk(i: Int) {
        val r = current ?: return
        if (i !in r.item.asks.indices || i == askAt) return
        askAt = i
        failure = null
        loadDetail(r, ask)
    }

    fun draft(k: InboxAsk, on: InboxRow): LeadAskDraft? = drafts[on.computer + "|" + k.id]
    fun keep(d: LeadAskDraft, of: InboxAsk, on: InboxRow) { drafts[on.computer + "|" + of.id] = d }

    // ---- What a row's chat said ----

    /** What the card shows of its chat. */
    val detail: Detail? get() = current?.let { details[detailId(it, ask)] }

    /** What [k] of [r] shows, as far as it is here; a card on its way out
     *  still reads its own. */
    fun detail(r: InboxRow, k: InboxAsk?): Detail? = details[detailId(r, k)]

    fun loadDetail(r: InboxRow, k: InboxAsk?, again: Boolean = false) {
        val id = detailId(r, k)
        val had = details[id]
        if (had?.busy == true || (had?.at == r.item.at && !again)) return
        val api = feeds[r.computer]?.api ?: return
        if (details.size >= 60) {
            val shown = (parts.all + parts.past + r).map { it.id + "|" }
            details.keys.filter { d -> shown.none { d.startsWith(it) } }.forEach { details.remove(it) }
        }
        details[id] = Detail(r.item.at, had?.value, busy = true)
        scope.launch {
            details[id] = try {
                Detail(r.item.at, api.item(r.item.key, k?.ref))
            } catch (e: Throwable) {
                Detail(r.item.at, details[id]?.value, failed = ErrorText.of(e, e.message ?: e.toString()))
            }
        }
    }

    // ---- What the user does ----

    /** Rows that leave the list at once, and what tells their computers: the
     *  keys there, and the newest of them. That another computer didn't hear
     *  of a chat it only shows is not told. */
    private fun act(own: List<InboxRow>, hide: Boolean = true, send: suspend (InboxApi, List<String>, Long) -> InboxList?) {
        val rows = everywhere(own)
        val told = own.mapTo(HashSet()) { it.computer }
        if (hide) {
            for (r in rows) gone[r.id] = (gone[r.id] ?: 0) + 1
            rebuild()
        }
        for ((computer, mine) in rows.groupBy { it.computer }) {
            val feed = feeds[computer]
            scope.launch {
                var why: Throwable? = null
                try {
                    if (feed != null) feed.take(send(feed.api, mine.map { it.item.key }, mine.maxOf { it.item.at }))
                } catch (e: Throwable) {
                    why = e
                    feed?.take((e as? InboxRefused)?.list)
                } finally {
                    if (hide) for (r in mine) {
                        val n = (gone[r.id] ?: 1) - 1
                        if (n <= 0) gone.remove(r.id) else gone[r.id] = n
                    }
                }
                rebuild()
                why?.takeIf { computer in told }?.let {
                    want = null
                    say(words(it))
                }
            }
        }
    }

    /** Rows with a card or a pull request were looked at: they stay, quiet,
     *  until there is something new about them. */
    private fun look(rows: List<InboxRow>) {
        val fresh = rows.filter { !it.item.seen && looked[it.id] != it.item.sign }
        if (fresh.isEmpty()) return
        val all = everywhere(fresh)
        for (r in all) {
            kept.remove(r.id)
            looked[r.id] = r.item.sign
            if (r.item.open.pane.isNotEmpty()) paneRead(r.computer, r.item.open.pane)
        }
        left(all)
        for ((computer, mine) in all.groupBy { it.computer }) {
            val feed = feeds[computer] ?: continue
            scope.launch {
                try {
                    feed.take(feed.api.read(mine.map { it.item.key }, seen = true, at = mine.maxOf { it.item.at }))
                } catch (e: CancellationException) {
                    throw e
                } catch (e: Throwable) {
                    // Told again the next time.
                    for (r in mine) if (looked[r.id] == r.item.sign) looked.remove(r.id)
                    feed.take((e as? InboxRefused)?.list)
                }
                rebuild()
            }
        }
    }

    /** Marks replies as read. */
    private fun read(rows: List<InboxRow>) {
        if (rows.isEmpty()) return
        for (r in everywhere(rows)) {
            kept.remove(r.id)
            if (r.item.open.pane.isNotEmpty()) paneRead(r.computer, r.item.open.pane)
        }
        val back = current?.id
        act(rows) { api, keys, at -> api.read(keys, at = at) }
        val name = short(rows[0].item.name)
        say(if (rows.size > 1) InboxL.read(rows.size) else if (rows[0].item.stays) InboxL.putAway(name) else InboxL.read(name)) {
            for (r in rows) {
                kept.add(r.id)
                forget(r)
            }
            if (back != null && rows.size == 1) want = rows[0].id
            act(rows, hide = false) { api, keys, _ -> api.read(keys, unread = true) }
        }
    }

    /** Done: the reply on the card, or a row's. */
    fun done(r: InboxRow) {
        if (r.item.group != InboxItem.Group.Review || !canAct(r)) return
        val onCard = r.id == current?.id
        read(listOf(r))
        if (onCard) advance()
    }

    /** Everything there is to read, the older ones too when they are on show. */
    fun readAll() {
        val (stay, go) = (parts.review + if (isOpen(InboxPart.Older)) parts.older else emptyList()).filter(::canAct).partition { it.item.stays }
        look(stay)
        read(go)
    }

    /** Back in the list as something to read: the card that is up stays, now
     *  as one that waits. */
    fun putBack(r: InboxRow) {
        if (r.item.group != InboxItem.Group.Read || !r.item.back || !canAct(r)) return
        forget(r)
        if (r.id == current?.id) {
            want = r.id
            // It is being looked at: leaving it now doesn't read it again.
            kept.add(r.id)
        }
        act(listOf(r), hide = false) { api, keys, _ -> api.read(keys, unread = true) }
    }

    /** It is new again, wherever it is shown. */
    private fun forget(r: InboxRow) { for (x in everywhere(listOf(r))) looked.remove(x.id) }

    /** Leaving the card won't read it. */
    fun keepUnread(r: InboxRow) {
        if (r.item.group != InboxItem.Group.Review) return
        kept.add(r.id)
        forget(r)
        if (r.item.seen) act(listOf(r), hide = false) { api, keys, _ -> api.read(keys, unread = true) }
        if (r.id == current?.id && canMove(1)) move(1)
    }

    fun later(r: InboxRow, until: Instant) {
        if (r.item.group == InboxItem.Group.Read || !canAct(r)) return
        val onCard = r.id == current?.id
        act(listOf(r)) { api, keys, _ -> api.later(keys, until.toEpochMilli()) }
        say(InboxL.movedToLater(LaterChoice.`when`(until, Instant.ofEpochMilli(clock())))) {
            if (onCard) want = r.id
            wake(r)
        }
        if (onCard) advance()
    }

    /** Back from Later. */
    fun wake(r: InboxRow) = act(listOf(r), hide = false) { api, keys, _ -> api.later(keys, null) }

    /** The card has been up long enough for a tap to be meant for it. */
    val armed: Boolean get() = clock() - shownAt >= ARMED_AFTER

    /** Sends the answer to [k]. The card stays until the computer has it. */
    suspend fun answer(k: InboxAsk, answers: List<LeadAskAnswer>, option: Int): Boolean =
        settle(k.id, option) { it.answer(k.ref, k.askId, answers) }

    /** Leaves [k] without an answer. */
    suspend fun dismiss(k: InboxAsk): Boolean = settle(k.id, NO_ANSWER) { it.dismiss(k.ref, k.askId) }

    /** Takes the card's work: it is done on its board. */
    suspend fun accept(c: InboxBoardCard): Boolean = settle(work(c), 0) { it.accept(c.id) }

    /** Sends the card back to its agent with what is still missing. */
    suspend fun sendBack(c: InboxBoardCard, text: String): Boolean = settle(work(c), 0) { it.sendBack(c.id, text) }

    /** What is being written for a card sent back, kept while others are looked at. */
    fun missing(r: InboxRow): String = lacks[r.id] ?: ""
    fun keepMissing(text: String, r: InboxRow) { if (text.isEmpty()) lacks.remove(r.id) else lacks[r.id] = text }

    /** Sends what was decided about [id], an ask or a card of the row on show. */
    private suspend fun settle(id: String, option: Int, send: suspend (InboxApi) -> InboxList?): Boolean {
        val r = current ?: return false
        val feed = feeds[r.computer] ?: return false
        if (sending != null || !armed || !canAct(r)) return false
        sending = Sending(id, option)
        failure = null
        try {
            val v = send(feed.api)
            drafts.remove(r.computer + "|" + id)
            if (r.item.card?.let(::work) == id) lacks.remove(r.id)
            // Still `sending`: the row leaving isn't "elsewhere".
            feed.take(v)
            sending = null
            if (current?.id != r.id) return true
            // The same chat's next question comes in its place.
            val now = row(r.id)
            if (now != null && now.item.group == InboxItem.Group.Decide && now.item.later == 0L) {
                show(now)
            } else {
                leaveCard()
                advance(r.id)
            }
            return true
        } catch (e: Throwable) {
            sending = null
            if (e is CancellationException) throw e
            feed.take((e as? InboxRefused)?.list)
            rebuild()
            if (current?.id == r.id) failure = words(e) else say(words(e))
            feed.refresh()
            return false
        }
    }

    // ---- Read somewhere else in the app ----

    /** A chat opened on its own page was read there. */
    fun seen(computer: String, key: String) {
        val r = row("$computer|$key") ?: return
        if (r.item.group != InboxItem.Group.Review || r.id in gone) return
        if (r.item.stays) return look(listOf(r))
        act(listOf(r)) { api, keys, at -> api.read(keys, at = at) }
    }

    // ---- Words over the foot ----

    private fun say(text: String, way: (() -> Unit)? = null) {
        val u = UndoNote(text, way?.let { w -> { undo = null; w() } })
        undo = u
        undoEnds?.cancel()
        undoEnds = scope.launch {
            delay(4_000)
            if (undo === u) undo = null
        }
    }

    companion object {
        const val NO_ANSWER = -1
        /** A card on its way, as [Sending.ask] says it. */
        fun work(c: InboxBoardCard) = "card:" + c.id
        /** A reply counts as read once it was on screen this long (ms). */
        const val SEEN_AFTER = 1_000L
        /** What a card just come up answers to, so the second tap of a double
         *  tap doesn't allow what the next chat asks (ms). */
        const val ARMED_AFTER = 450L
        private const val AVAILABLE = "inbox.available"

        /** The row's own chat, or the thread it leads that asks. */
        fun detailId(r: InboxRow, k: InboxAsk?) = r.id + "|" + (k?.ref?.takeIf { it != r.item.key } ?: "")

        fun short(title: String) = if (title.length > 32) title.take(31) + "…" else title

        internal fun words(e: Throwable): String =
            if (e is InboxRefused && e.movedOn) LeadL.askChanged else LeadL.notSent(ErrorText.of(e, e.message ?: e.toString()))
    }
}
