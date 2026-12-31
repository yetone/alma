// What the Agents tab last saw of a Mac, kept on disk so a cold start
// shows the list and the open chat at once while the link comes up.
// Only a stand-in: the first live snapshot or page replaces it.
// Port of Agents/AgentCache.swift.

package me.yetone.alma.agents

import me.yetone.alma.support.JsonValue
import me.yetone.alma.support.Platform
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.Deferred
import java.io.File
import java.util.concurrent.Executors

class AgentCache(val dir: File) {
    fun snapshot(): JsonValue? = read("snapshot.json")
    fun save(snapshot: JsonValue) = write(snapshot, "snapshot.json")

    /** Finished panes the user has opened, so they stay out of Needs You
     *  after the app is closed. */
    fun readDone(): Set<String> = (read("read-done.json")?.array ?: emptyList()).mapNotNull { it.string }.toSet()
    fun save(readDone: Set<String>) = write(JsonValue.Arr(readDone.sorted().map { JsonValue.Str(it) }), "read-done.json")

    /** What the user marked handled in Needs You (`HerdrPane.attentionKey`). */
    fun handled(): Set<String> = (read("handled.json")?.array ?: emptyList()).mapNotNull { it.string }.toSet()
    fun saveHandled(handled: Set<String>) = write(JsonValue.Arr(handled.sorted().map { JsonValue.Str(it) }), "handled.json")

    /** The computer's inbox as it last was (inbox/InboxFeed.kt). Read on the
     *  cache's own thread: it is asked for among a cold start's first frames. */
    fun inbox(): Deferred<JsonValue?> {
        val d = CompletableDeferred<JsonValue?>()
        io.execute { d.complete(read("inbox.json")) }
        return d
    }
    fun saveInbox(inbox: JsonValue) = write(inbox, "inbox.json")

    fun chat(pane: String): JsonValue? = read(chatFile(pane))
    fun save(chat: JsonValue, pane: String) = write(chat, chatFile(pane))

    /** The page kept of a pane's chat, read and parsed on the cache's own
     *  thread, after the writes queued before it, with its last replies
     *  read ahead. On the main thread it was part of the frame that opens
     *  the chat (postmortem/422). */
    fun page(pane: String): Deferred<HerdrChatPage?> {
        val d = CompletableDeferred<HerdrChatPage?>()
        io.execute {
            val page = runCatching { HerdrChatPage.from(chat(pane)) }.getOrNull()
            page?.readAhead()
            d.complete(page)
        }
        return d
    }

    /** Chats of panes that are gone. */
    /** A forgotten computer's folder goes with it. */
    fun clear() { io.execute { dir.deleteRecursively() } }

    fun prune(keeping: Set<String>) {
        val keep = keeping.map { chatFile(it) }.toSet()
        io.execute {
            dir.listFiles()?.forEach { f -> if (f.name.startsWith("chat-") && f.name !in keep) f.delete() }
        }
    }

    private fun read(name: String): JsonValue? = runCatching {
        val f = File(dir, name)
        if (f.exists()) JsonValue.parse(f.readBytes()) else null
    }.getOrNull()

    /** Encoded on the IO executor, never on the caller's thread: every herdr
     *  snapshot and delta lands here from the main thread, and a computer with
     *  dozens of panes made each one a synchronous encode of the full snapshot. */
    private fun write(value: JsonValue, name: String) {
        io.execute {
            runCatching {
                val data = value.encoded()
                dir.mkdirs()
                // Atomic: a half-written file must never be read back.
                val tmp = File(dir, "$name.tmp")
                tmp.writeBytes(data)
                tmp.renameTo(File(dir, name))
            }
        }
    }

    companion object {
        private val io = Executors.newSingleThreadExecutor { r -> Thread(r, "agent-cache").apply { isDaemon = true } }

        private fun safe(s: String): String = s.map { if (it.isLetterOrDigit()) it else '_' }.joinToString("")

        fun chatFile(pane: String): String = "chat-" + safe(pane) + ".json"

        /** One folder per paired Mac. */
        fun forPairing(pairing: String?): AgentCache? {
            if (pairing == null) return null
            val base = runCatching { Platform.context.cacheDir }.getOrNull() ?: return null
            return AgentCache(File(File(base, "agents"), safe(pairing)))
        }

        /** The cache of the Mac the app is connected to: what a chat page
         *  starts from before the Mac answers. */
        @Volatile
        var current: AgentCache? = null
    }
}
