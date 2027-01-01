// Port of shared/lib/threadStateLedger.ts (via Chat/ThreadLedger.swift). The
// invariant: a snapshot may only remove a message it can prove is outdated
// (tombstoned, or fetched after the message's last live write). Everything
// else is merge-only.

package me.yetone.alma.chat

import java.time.Instant

class ThreadLedger {
    private val liveWrites = HashMap<String, Instant>()
    private val tombstones = HashMap<String, Instant>()
    private val pathDropped = HashMap<String, Instant>()

    fun markLiveWrite(id: String, now: Instant = Instant.now()) {
        liveWrites[id] = now
        pathDropped.remove(id)
        trim(liveWrites)
    }

    fun addTombstone(id: String, now: Instant = Instant.now()) {
        tombstones[id] = now
        trim(tombstones)
    }

    fun markPathDropped(id: String, now: Instant = Instant.now()) {
        pathDropped[id] = now
        trim(pathDropped)
    }

    fun isTombstoned(id: String) = tombstones.containsKey(id)
    private fun trim(map: HashMap<String, Instant>) {
        if (map.size <= BOUND) return
        map.entries.sortedBy { it.value }.take(map.size - BOUND).map { it.key }.forEach { map.remove(it) }
    }

    /** Merge a live message into the list; same precedence as mergeMessageIntoThread(). */
    fun merge(incoming: ChatMessage, list: MutableList<ChatMessage>) {
        var m = incoming
        fun keepSlot(i: Int) {
            if (m.metadata.slotId == null) m = m.copy(metadata = m.metadata.withSlot(list[i].metadata.slotId))
        }
        var i = list.indexOfFirst { it.id == m.id }
        if (i >= 0) { keepSlot(i); list[i] = m; return }
        val opt = m.metadata.optimisticId
        if (opt != null) {
            i = list.indexOfFirst { it.id == opt && it.isOptimistic }
            if (i >= 0) { keepSlot(i); list[i] = m; return }
        }
        val depth = m.metadata.depth
        if (depth != null) {
            i = list.indexOfFirst { it.isOptimistic && it.metadata.depth == depth && it.role == m.role }
            if (i >= 0) { keepSlot(i); list[i] = m; return }
        }
        val slot = m.metadata.slotId
        if (!slot.isNullOrEmpty()) {
            i = list.indexOfFirst { it.slotId == slot && it.id != m.id }
            if (i >= 0) {
                for (d in list.subList(i, list.size)) markPathDropped(d.id)
                while (list.size > i) list.removeAt(list.size - 1)
                list.add(m)
                return
            }
        }
        list.add(m)
    }

    data class Reconciled(val messages: List<ChatMessage>, val dropped: List<String>)

    // Fetches. A thread's GET can take seconds over the relay (a long
    // thread is megabytes), and several can be in flight at once: a
    // resync, a version switch, an unacknowledged send's check. Whichever
    // landed last used to win, so an older snapshot could undo a newer one.

    /** One server fetch: its place in line and when it was requested. */
    data class FetchTicket(val seq: Long, val requestedAt: Instant)

    private var fetchSeq = 0L
    private var appliedSeq = 0L

    /** Call before the request goes out; [FetchTicket.requestedAt] is the recency fence. */
    fun beginFetch(now: Instant = Instant.now()) = FetchTicket(++fetchSeq, now)

    /** What a landed fetch makes of the list, or null when it is stale. */
    data class Applied(val messages: List<ChatMessage>, val activePath: List<String>, val dropped: List<String>)

    /**
     * Fold a landed fetch into [prev], the live list. A fetch that started
     * before one that already applied is stale and changes nothing. The
     * rest reconcile (never replace), and the list takes the server's
     * [snapshotPath] order, kept as the path along with [livePath] ids the
     * snapshot is too old to know.
     */
    fun applyFetch(ticket: FetchTicket, prev: List<ChatMessage>, snapshot: List<ChatMessage>, snapshotPath: List<String>, livePath: List<String>): Applied? {
        if (ticket.seq <= appliedSeq) return null
        appliedSeq = ticket.seq
        val r = reconcile(prev, snapshot, ticket.requestedAt)
        // A server without paths: the snapshot's own order, as before.
        if (snapshotPath.isEmpty()) return Applied(r.messages, snapshotPath, r.dropped)
        val ids = r.messages.map { it.id }.toHashSet()
        val known = snapshotPath.toHashSet()
        val path = withLiveIds(snapshotPath, livePath, livePath.filter { it !in known && it in ids }.toHashSet())
        return Applied(orderedKeepingExtras(r.messages, path), path, r.dropped)
    }

    /** A tail window as a snapshot: the window, plus the [held] rows before it. */
    data class Windowed(val snapshot: List<ChatMessage>, val earlier: Int)

    /**
     * A refetch asks only for the end of the path; the rows held before
     * that window come along in front of it, so the window never reads as
     * the computer removing them (merge-only for what it does not cover).
     * They are kept only as far back as they run along the server's
     * [serverPath] up to the window: a retry, an edit or a version switch
     * while the phone was not listening changed the path there, and the
     * held rows past that point would leave a hole. The fetch is the proof
     * for dropping them, unless a row was written live after it was
     * requested. Whatever is dropped is paged back in ([Windowed.earlier]).
     * No overlap with the window: the window alone.
     */
    fun withHeldPrefix(held: List<ChatMessage>, window: List<ChatMessage>, offset: Int?, serverPath: List<String>, requestedAt: Instant): Windowed {
        if (offset == null) return Windowed(window, 0)
        if (offset <= 0 || held.isEmpty()) return Windowed(window, maxOf(0, offset))
        val inWindow = window.mapTo(HashSet()) { it.id }
        val k = held.indexOfFirst { it.id in inWindow }
        if (k <= 0) return Windowed(window, offset)
        // A path that does not line up with the window (an older server,
        // rows missing from the table) cannot vouch for anything: keep all.
        if (serverPath.getOrNull(offset) != window.firstOrNull()?.id) {
            val prefix = held.subList(0, k).filter { !isTombstoned(it.id) }
            return Windowed(prefix + window, maxOf(0, offset - prefix.size))
        }
        val prefix = ArrayList<ChatMessage>()
        var i = offset - 1
        for (j in k - 1 downTo 0) {
            val m = held[j]
            if (isTombstoned(m.id)) continue
            when {
                i >= 0 && serverPath[i] == m.id -> { prefix.add(m); i-- }
                !snapshotIsCurrent(m.id, requestedAt) -> prefix.add(m)
                else -> break
            }
        }
        prefix.reverse()
        return Windowed(prefix + window, i + 1)
    }

    /** Whether a fetch requested at [requestedAt] may stand in for [id]'s content. */
    fun snapshotIsCurrent(id: String, requestedAt: Instant) = liveWrites[id]?.isAfter(requestedAt) != true

    /** Reconcile a server snapshot requested at [requestedAt] against the live list. */
    fun reconcile(prev: List<ChatMessage>?, snapshot: List<ChatMessage>, requestedAt: Instant): Reconciled {
        if (prev == null) return Reconciled(snapshot.filter { !isTombstoned(it.id) }, emptyList())
        val prevById = prev.associateBy { it.id }
        val base = mutableListOf<ChatMessage>()
        for (s in snapshot) {
            if (isTombstoned(s.id)) continue
            val live = prevById[s.id]
            if (live != null) {
                var chosen = if (liveWrites[s.id]?.isAfter(requestedAt) == true) live else s
                live.metadata.slotId?.let { chosen = chosen.copy(metadata = chosen.metadata.withSlot(it)) }
                base.add(chosen)
            } else {
                base.add(s)
            }
        }
        val dropped = mutableListOf<String>()
        val baseIds = base.map { it.id }.toHashSet()
        val baseOptimistic = base.mapNotNull { it.metadata.optimisticId }.toHashSet()
        val baseSlots = base.map { it.slotId }.toHashSet()
        for ((k, p) in prev.withIndex()) {
            if (p.id in baseIds || isTombstoned(p.id)) continue
            if (p.isOptimistic) {
                if (p.id in baseOptimistic || p.slotId in baseSlots) continue
                mergeHeld(p, k, prev, base)
                continue
            }
            if (liveWrites[p.id]?.isAfter(requestedAt) == true) {
                mergeHeld(p, k, prev, base)
            } else {
                dropped.add(p.id)
                markPathDropped(p.id)
            }
        }
        return Reconciled(base, dropped)
    }

    /**
     * [merge] for prev[k], a message the list already held that a snapshot
     * lacks. merge's last resort is the end of the list: right for a
     * message new to the thread, wrong for one that had rows after it. A
     * user message a fetch did not have went below the reply streaming to
     * it, and that reply, no longer last, read as the end of the answer
     * before it (X: @JonahFu). It goes back before the first row that
     * followed it in prev and is still in the list; with none (it was
     * last), at the end as before.
     */
    private fun mergeHeld(m: ChatMessage, k: Int, prev: List<ChatMessage>, list: MutableList<ChatMessage>) {
        val n = list.size
        merge(m, list)
        if (list.size != n + 1 || list.last().id != m.id) return
        for (after in prev.subList(k + 1, prev.size)) {
            val i = (0 until list.size - 1).firstOrNull { list[it].id == after.id || (after.isOptimistic && list[it].metadata.optimisticId == after.id) }
            if (i != null) {
                list.add(i, list.removeAt(list.size - 1))
                return
            }
        }
    }

    companion object {
        private const val BOUND = 1000

        /**
         * The server's active path decides the order of the messages on it;
         * the rest (optimistic bubbles, live rows the path does not list
         * yet) follow, in the order they came. An empty path changes nothing.
         */
        fun orderedByPath(list: List<ChatMessage>, path: List<String>): List<ChatMessage> {
            if (path.isEmpty() || list.size < 2) return list
            val rank = HashMap<String, Int>(path.size * 2)
            path.forEachIndexed { i, id -> rank.putIfAbsent(id, i) }
            val (onPath, extras) = list.partition { it.id in rank }
            val ordered = onPath.sortedBy { rank[it.id]!! } + extras
            for (i in list.indices) if (ordered[i].id != list[i].id) return ordered
            return list
        }

        /**
         * [path] with the [live] ids the snapshot is too old to know, each
         * where [livePath] had it: before the first id that followed it
         * there and is on the path, else at the end.
         */
        fun withLiveIds(path: List<String>, livePath: List<String>, live: Set<String>): List<String> {
            if (live.isEmpty()) return path
            val out = path.toMutableList()
            for ((k, id) in livePath.withIndex()) {
                if (id !in live) continue
                val next = livePath.subList(k + 1, livePath.size).firstOrNull { it in out }
                out.add(if (next == null) out.size else out.indexOf(next), id)
            }
            return out
        }

        /**
         * [orderedByPath], with the rows the path does not list (a message
         * being sent) kept before the row that followed them rather than
         * moved to the end, where a sent message went below its own reply.
         */
        fun orderedKeepingExtras(list: List<ChatMessage>, path: List<String>): List<ChatMessage> {
            val ordered = orderedByPath(list, path)
            if (ordered === list) return list
            val rank = path.toHashSet()
            val out = ordered.filter { it.id in rank }.toMutableList()
            for ((i, m) in list.withIndex()) {
                if (m.id in rank) continue
                val next = list.subList(i + 1, list.size).firstOrNull { it.id in rank }
                val at = if (next == null) -1 else out.indexOfFirst { it.id == next.id }
                out.add(if (at < 0) out.size else at, m)
            }
            return out
        }

        /**
         * A live row just added at the end of [list]: moved up to where the
         * active path puts it if it is older than rows already shown (an
         * update to an earlier message that reached the socket before its
         * row did), else left where it came, as on iOS. The rows already
         * shown never move: re-sorting the whole list by the path sent every
         * row the path does not list yet (a reply streaming in, a message
         * being sent) below each later arrival, so results that tasks sent
         * back one after another read out of order until a reload (X: Xezn_w).
         */
        fun placedByPath(list: List<ChatMessage>, path: List<String>): List<ChatMessage> {
            if (path.isEmpty() || list.size < 2) return list
            val last = list.last()
            val r = path.indexOf(last.id)
            if (r < 0) return list
            val rank = HashMap<String, Int>(path.size * 2)
            path.forEachIndexed { i, id -> rank.putIfAbsent(id, i) }
            val at = (0 until list.size - 1).firstOrNull { (rank[list[it].id] ?: -1) > r } ?: return list
            return list.toMutableList().apply { add(at, removeAt(size - 1)) }
        }
    }
}

// Row identity (postmortem/364)

/**
 * The message's identity across the optimistic → server swap: the
 * placeholder's id, which goes out as optimisticId and which the server
 * keeps in its row's metadata, so the placeholder, its echo and every later
 * fetch agree. A row with none is its own key.
 *
 * Whatever the chat keeps per row — the list's key, a row's remembered
 * state, an appear animation — is keyed by this, never by [ChatMessage.id]:
 * the id changes when the server's row takes the placeholder's place, and a
 * row keyed by it is composed again from scratch. On the desktop that played
 * the sent bubble's float-in a second time, again and again; in herdr's chat
 * here it faded the sent row out and its echo in (ebec0e8a7).
 */
val ChatMessage.sendKey: String get() = metadata.optimisticId ?: id

object RowKeys {
    /**
     * The row keys of [messages], keyed by send. Two rows of one send (the
     * ledger never keeps both) fall back to their ids, then to id
     * and index: a LazyColumn throws
     * on a repeated key.
     */
    fun of(messages: List<ChatMessage>): List<String> {
        val seen = HashSet<String>(messages.size * 2)
        return messages.mapIndexed { i, m ->
            var k = m.sendKey
            if (!seen.add(k)) {
                k = m.id
                if (!seen.add(k)) {
                    k = "${m.id}#$i"
                    seen.add(k)
                }
            }
            k
        }
    }
}
