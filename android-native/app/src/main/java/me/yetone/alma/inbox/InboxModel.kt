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
}

/** What the segment wears: how many wait for a decision, or that there is
 *  only something to read. */
data class InboxBadge(val count: Int = 0, val dot: Boolean = false)

enum class InboxPart { Decide, Review, Older, Later }

/** Every computer's rows in the order they are dealt with. */
data class InboxParts(
    val decide: List<InboxRow> = emptyList(),
    val review: List<InboxRow> = emptyList(),
    /** Unread for more than a week. */
    val older: List<InboxRow> = emptyList(),
    val later: List<InboxRow> = emptyList(),
) {
    operator fun get(p: InboxPart) = when (p) {
        InboxPart.Decide -> decide
        InboxPart.Review -> review
        InboxPart.Older -> older
        InboxPart.Later -> later
    }

    val isEmpty: Boolean get() = decide.isEmpty() && review.isEmpty() && older.isEmpty() && later.isEmpty()
    val all: List<InboxRow> get() = decide + review + older + later

    companion object {
        const val OLD_AFTER = 7L * 24 * 3600 * 1000

        /** What has waited longest first, then the newest replies. Two of the
         *  same moment keep their order: it never flickers. */
        fun of(rows: List<InboxRow>, now: Long): InboxParts {
            val (put, here) = rows.partition { it.item.later > 0 }
            val (decide, read) = here.partition { it.item.group == InboxItem.Group.Decide }
            val (older, review) = read.partition { now - it.item.at > OLD_AFTER }
            return InboxParts(
                decide.sortedBy { it.item.at }, review.sortedByDescending { it.item.at },
                older.sortedByDescending { it.item.at }, put.sortedBy { it.item.later },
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
    private val kept = HashSet<String>()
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
        val rows = feeds.entries.sortedBy { it.key }.flatMap { (id, f) ->
            f.list?.items.orEmpty().map { InboxRow(id, it) }.filter { it.id !in gone }
        }
        val now = InboxParts.of(rows, clock())
        if (now != parts) parts = now
        offline = feeds.values.filter { it.offline }.map { it.computer }.toSet()
        if (!loaded && feeds.values.any { it.list != null }) loaded = true
        if (feeds.values.any { it.supported == true }) keep(true)
        else if (feeds.isNotEmpty() && feeds.values.all { it.supported == false }) keep(false)
        badge = InboxBadge(now.decide.size, now.decide.isEmpty() && now.review.isNotEmpty())
        settle()
        val still = now.all.mapTo(HashSet()) { it.id }
        val went = had.all.filter { it.id !in still && it.computer in feeds }
        if (went.isNotEmpty()) left(went)
    }

    private fun keep(now: Boolean) {
        if (available == now) return
        available = now
        runCatching { Defaults.set(AVAILABLE, now) }
    }

    // ---- The rows ----

    fun isOpen(p: InboxPart) = p == InboxPart.Decide || p == InboxPart.Review || p in unfolded

    fun fold(p: InboxPart) { unfolded = if (p in unfolded) unfolded - p else unfolded + p }

    /** The rows on show, in the order the cards follow each other. */
    val deck: List<InboxRow> get() = InboxPart.entries.filter(::isOpen).flatMap { parts[it] }

    /** Where the card is among those of its part, from 1, and how many. */
    val position: Pair<Int, Int>? get() {
        val cur = current?.takeIf { !elsewhere } ?: return null
        for (p in InboxPart.entries) {
            val i = parts[p].indexOfFirst { it.id == cur.id }
            if (i >= 0) return i + 1 to parts[p].size
        }
        return null
    }

    private fun row(id: String) = parts.all.firstOrNull { it.id == id }

    fun canAct(r: InboxRow) = r.computer !in offline

    // ---- The card ----

    fun open(r: InboxRow) {
        if (r.id != current?.id) leaveCard()
        show(row(r.id) ?: r)
    }

    /** By the chat a notification is of, or by a thread it leads that asks.
     *  False when it isn't in the list (yet). */
    fun open(computer: String, ref: String): Boolean {
        row("$computer|$ref")?.let { open(it); return true }
        for (r in parts.all) if (r.computer == computer) {
            val i = r.item.asks.indexOfFirst { it.ref == ref }
            if (i < 0) continue
            open(r)
            pickAsk(i)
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
        val r = row(to.id) ?: return
        show(r)
        if (n > 0 && place > at + n) place = at + n
    }

    fun canMove(n: Int) = target(n) != null

    /** Something comes up once this one is dealt with. */
    val hasMore: Boolean get() = deck.any { it.id != current?.id } || (current?.item?.asks?.size ?: 0) > 1

    fun partOf(r: InboxRow): InboxPart? = InboxPart.entries.firstOrNull { p -> parts[p].any { it.id == r.id } }

    private fun target(n: Int): InboxRow? {
        var to = place + n
        if (elsewhere && n > 0) to -= 1 // the row below is in its place already
        return deck.getOrNull(to)?.takeIf { it.id != current?.id }
    }

    /** On to the card now in the place of the one dealt with, else the last;
     *  with none left the list is empty. */
    private fun advance() {
        val rows = deck
        val at = place
        current = null
        elsewhere = false
        failure = null
        if (rows.isEmpty()) {
            askAt = 0
            place = 0
            return
        }
        show(rows[at.coerceIn(0, rows.size - 1)])
    }

    /** Goes past a card that was dealt with elsewhere. */
    fun skip() { if (elsewhere) advance() }

    /** A reply that was looked at, and not kept, is read. */
    private fun leaveCard() {
        val r = current ?: return
        if (elsewhere || r.item.group != InboxItem.Group.Review || r.item.later != 0L || r.id in kept) return
        if (clock() - shownAt < SEEN_AFTER || details[detailId(r, null)]?.value == null) return
        read(listOf(r))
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
        val r = row(cur.id)
        if (r != null) {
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
            val shown = parts.all.map { it.id + "|" }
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

    /** Rows that leave the list at once, and what tells their computers. */
    private fun act(rows: List<InboxRow>, hide: Boolean = true, send: suspend (InboxApi, List<String>) -> InboxList?) {
        if (hide) {
            for (r in rows) gone[r.id] = (gone[r.id] ?: 0) + 1
            rebuild()
        }
        for ((computer, mine) in rows.groupBy { it.computer }) {
            val feed = feeds[computer]
            scope.launch {
                var why: Throwable? = null
                try {
                    if (feed != null) feed.take(send(feed.api, mine.map { it.item.key }))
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
                why?.let { say(words(it)) }
            }
        }
    }

    /** Marks replies as read. */
    private fun read(rows: List<InboxRow>) {
        if (rows.isEmpty()) return
        for (r in rows) {
            kept.remove(r.id)
            if (r.item.open.pane.isNotEmpty()) paneRead(r.computer, r.item.open.pane)
        }
        val at = rows.maxOf { it.item.at }
        val back = current?.id
        act(rows) { api, keys -> api.read(keys, at = at) }
        say(if (rows.size == 1) InboxL.read(short(rows[0].item.name)) else InboxL.read(rows.size)) {
            for (r in rows) kept.add(r.id)
            if (back != null && rows.size == 1) want = rows[0].id
            act(rows, hide = false) { api, keys -> api.read(keys, unread = true) }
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
    fun readAll() = read((parts.review + if (isOpen(InboxPart.Older)) parts.older else emptyList()).filter(::canAct))

    /** Leaving the card won't read it. */
    fun keepUnread(r: InboxRow) {
        kept.add(r.id)
        if (r.id == current?.id && canMove(1)) move(1)
    }

    fun later(r: InboxRow, until: Instant) {
        if (!canAct(r)) return
        val onCard = r.id == current?.id
        act(listOf(r)) { api, keys -> api.later(keys, until.toEpochMilli()) }
        say(InboxL.movedToLater(LaterChoice.`when`(until, Instant.ofEpochMilli(clock())))) {
            if (onCard) want = r.id
            wake(r)
        }
        if (onCard) advance()
    }

    /** Back from Later. */
    fun wake(r: InboxRow) = act(listOf(r), hide = false) { api, keys -> api.later(keys, null) }

    /** The card has been up long enough for a tap to be meant for it. */
    val armed: Boolean get() = clock() - shownAt >= ARMED_AFTER

    /** Sends the answer to [k]. The card stays until the computer has it. */
    suspend fun answer(k: InboxAsk, answers: List<LeadAskAnswer>, option: Int): Boolean =
        settleAsk(k, option) { it.answer(k.ref, k.askId, answers) }

    /** Leaves [k] without an answer. */
    suspend fun dismiss(k: InboxAsk): Boolean = settleAsk(k, NO_ANSWER) { it.dismiss(k.ref, k.askId) }

    private suspend fun settleAsk(k: InboxAsk, option: Int, send: suspend (InboxApi) -> InboxList?): Boolean {
        val r = current ?: return false
        val feed = feeds[r.computer] ?: return false
        if (sending != null || !armed || !canAct(r)) return false
        sending = Sending(k.id, option)
        failure = null
        try {
            val v = send(feed.api)
            drafts.remove(r.computer + "|" + k.id)
            // Still `sending`: the row leaving isn't "elsewhere".
            feed.take(v)
            sending = null
            if (current?.id != r.id) return true
            // The same chat's next question comes in its place.
            val now = row(r.id)
            if (now != null && now.item.group == InboxItem.Group.Decide && now.item.later == 0L) show(now) else advance()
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
        act(listOf(r)) { api, keys -> api.read(keys, at = r.item.at) }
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
