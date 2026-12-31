// One computer's inbox, kept as it is there: the list is fetched again
// whenever the computer says it changed (/ws/inbox), and what it last was
// stays on disk, so the segment has its count and its rows before the link is
// up and while the computer is away.
// Port of Inbox/InboxFeed.swift.

package me.yetone.alma.inbox

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.delay
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import me.yetone.alma.agents.AgentCache
import me.yetone.alma.networking.Backend
import me.yetone.alma.networking.BackendSocket
import me.yetone.alma.networking.InboxApi
import me.yetone.alma.networking.InboxList
import me.yetone.alma.relay.AppPresence
import me.yetone.alma.relay.SocketMessage
import me.yetone.alma.support.JsonValue

/** [list]: what another link to the same computer had. [scope]'s thread is
 *  the only one that touches any of it. */
class InboxFeed(
    val computer: String,
    val backend: Backend,
    private val store: AgentCache?,
    private val scope: CoroutineScope,
    list: InboxList? = null,
) {
    var list: InboxList? = list
        private set
    /** Null until the computer has said; false on an Alma from before the inbox. */
    var supported: Boolean? = if (list != null) true else null
        private set
    /** The computer itself has said while this ran: what is here is not only
     *  what was kept from last time. */
    var said = false
        private set
    /** A dial failed and none has worked since: the rows are what was seen
     *  last, and can only be looked at. */
    var offline = false
        private set
    /** Something above changed. */
    var changed: () -> Unit = {}

    val api = InboxApi(backend)

    private var loop: Job? = null
    private var backoff: Job? = null
    private var socket: BackendSocket? = null
    private var redial = false
    private var fetch: Job? = null
    private var fetchAgain = false
    /** The newest list taken from the computer as it runs now: its count
     *  starts over with it. */
    private var rev = -1.0

    fun start() {
        if (loop == null) loop = scope.launch { run() }
    }

    fun stop() {
        loop?.cancel()
        loop = null
        backoff?.cancel()
        fetch?.cancel()
        fetch = null
        hangUp()
    }

    private fun hangUp() {
        val s = socket ?: return
        socket = null
        scope.launch { runCatching { s.close() } }
    }

    /** The link is up again, or may be: no waiting for the next try. */
    fun redialNow() {
        redial = true
        backoff?.cancel()
    }

    /** Foreground, with nothing to prove a socket alive: it is dialled anew. */
    fun kick() {
        redialNow()
        hangUp()
    }

    /** An Alma that had no inbox may have been updated since. */
    fun recheck() {
        if (supported != false) return
        stop()
        supported = null
        start()
    }

    /** A list the computer sent, unless a newer one is here already. */
    fun take(v: InboxList?) {
        if (v == null || v.rev < rev) return
        rev = v.rev
        val new = list != v
        val told = new || supported != true || offline || !said
        list = v
        supported = true
        said = true
        offline = false
        if (new) store?.saveInbox(v.json)
        if (told) changed()
    }

    /** Asks for the list; once more when it changed while the answer was on
     *  its way. */
    fun refresh() {
        if (fetch?.isActive == true) {
            fetchAgain = true
            return
        }
        fetchAgain = false
        fetch = scope.launch {
            do {
                fetchAgain = false
                val v = attempt { api.list() }
                take(v)
            } while (fetchAgain)
        }
    }

    /** The same, for a pull of the list. */
    suspend fun refreshed() {
        refresh()
        fetch?.join()
    }

    private suspend fun run() {
        // As it was last time, until the computer says.
        if (list == null && store != null) {
            val kept = InboxList.from(store.inbox().await())
            if (list == null && kept != null) {
                list = kept
                supported = true
                changed()
            }
        }
        // Only a definite no hides the inbox; a hiccup is asked again.
        while (true) {
            try {
                val v = api.list()
                if (v == null) {
                    supported = false
                    said = true
                    list = null
                    store?.saveInbox(JsonValue.Null)
                    changed()
                    return
                }
                take(v)
                break
            } catch (e: CancellationException) {
                currentCoroutineContext().ensureActive()
            } catch (_: Throwable) {
            }
            away()
            pause(3_000)
        }
        var wait = 1_000L
        // The list asked for just now; after a link that dropped it is asked
        // for again whatever the count says, which starts over with the
        // computer.
        var fresh = true
        while (currentCoroutineContext().isActive) {
            var heard = false
            val s = attempt { backend.socket("/ws/inbox") }
            if (s != null) {
                socket = s
                try {
                    for (m in s.messages) {
                        val j = (m as? SocketMessage.Text)?.text?.let { JsonValue.parse(it) } ?: continue
                        if (j["type"]?.string != "inbox_changed") continue
                        val now = j["data"]?.get("rev")?.double ?: continue
                        if (!heard) { // said once on connecting
                            heard = true
                            wait = 1_000
                            if (offline) {
                                offline = false
                                changed()
                            }
                            if (!fresh || now < rev) rev = -1.0
                        }
                        if (now != rev) refresh()
                    }
                } catch (e: CancellationException) {
                    currentCoroutineContext().ensureActive()
                } catch (_: Throwable) {
                }
                if (socket === s) socket = null
                if (heard) fresh = false
            }
            if (AppPresence.inBackground) {
                // Coming back says so ([redialNow], [kick]).
                pause(60_000)
                wait = 1_000
                redial = true
                continue
            }
            if (heard) {
                // A tunnel that moved is back at once.
                redial = true
                pause(200)
                continue
            }
            if (redial) {
                redial = false
                pause(300)
                continue
            }
            away()
            pause(wait)
            wait = minOf(wait * 2, 8_000)
        }
    }

    /** What [f] gives, null when it failed; a backend that was shut down ends
     *  in a cancellation of its own, which is a failure here too. */
    private suspend fun <T> attempt(f: suspend () -> T?): T? = try {
        f()
    } catch (e: CancellationException) {
        currentCoroutineContext().ensureActive()
        null
    } catch (_: Throwable) {
        null
    }

    private fun away() {
        if (offline || AppPresence.inBackground) return
        offline = true
        changed()
    }

    /** Waits, or less when the link says it is back. */
    private suspend fun pause(ms: Long) {
        val j = scope.launch { delay(ms) }
        backoff = j
        try { j.join() } finally {
            j.cancel()
            if (backoff === j) backoff = null
        }
    }
}
