package me.yetone.alma.app

import kotlinx.coroutines.delay
import me.yetone.alma.chat.ChatMessage
import me.yetone.alma.networking.Backend
import me.yetone.alma.networking.BackendSocket
import me.yetone.alma.networking.HttpResponse
import me.yetone.alma.relay.RelayResponseHead
import me.yetone.alma.relay.TunnelBody
import me.yetone.alma.support.DevFlags
import me.yetone.alma.support.JsonValue
import java.time.Instant

/**
 * ALMA_DEV_CHAT_BROWSER_GUIDE (with ALMA_DEV_SCREEN=chat): the dev chat's
 * last turn needed the user's browser, and a stand-in computer answers its
 * guide. =install: the extension connects some seconds after its page was
 * opened; =stay: it never does; =away, =outdated, =ready; =paste: a computer
 * whose browsers take their page's address only by hand; =nobrowser;
 * =failing: a press doesn't get through; =nostore: an Alma from before the
 * store, with the steps by hand only; =old: one that can't press the buttons.
 */
internal object DevBrowserGuide {
    private val mode get() = DevFlags.env("ALMA_DEV_CHAT_BROWSER_GUIDE").orEmpty()

    fun turn(app: AppModel, threadId: String, now: Instant): List<ChatMessage> {
        if (mode.isEmpty()) return emptyList()
        app.devUseBackend(Computer(mode))
        val said = when (mode) {
            "away" -> "EXTENSION_AWAY: Alma's browser extension is in a browser that isn't open."
            "outdated" -> "EXTENSION_OUTDATED: Alma's browser extension is an old one."
            else -> "EXTENSION_NOT_INSTALLED: Alma's browser extension isn't in a browser yet."
        }
        fun msg(id: String, role: String, at: Long, vararg parts: Map<String, Any>) = ChatMessage.from(JsonValue.of(
            "id" to id, "threadId" to threadId, "createdAt" to now.minusSeconds(at).toString(),
            "message" to mapOf("role" to role, "parts" to parts.toList()),
        ))!!
        return listOf(
            msg("bg-u", "user", 20, mapOf("type" to "text", "text" to "Open my calendar and move the 3 o'clock to Friday.")),
            msg(
                "bg-a", "assistant", 10,
                mapOf(
                    "type" to "tool-Bash", "toolCallId" to "bg-t", "state" to "output-available",
                    "input" to mapOf("command" to "alma browser open https://calendar.example.com"),
                    "output" to mapOf("stdout" to "", "stderr" to "$said\nThe chat shows the user how.", "exitCode" to 1),
                ),
                mapOf("type" to "text", "text" to "I need your browser for this, and it isn't connected yet. The steps are below. Once it's connected I'll go on."),
            ),
        )
    }

    private class Computer(private val mode: String) : Backend {
        @Volatile private var openedAt = 0L
        override val displayName = "Mac mini"
        override val isEncrypted = true

        override suspend fun request(method: String, path: String, headers: Map<String, String>, body: ByteArray?): HttpResponse {
            delay(150)
            val (status, json) = answer(method, path, body)
            return HttpResponse(status, mapOf("content-type" to "application/json"), JsonValue.wrap(json).encoded())
        }

        private fun answer(method: String, path: String, body: ByteArray?): Pair<Int, Map<String, Any>> {
            val opened = openedAt > 0 && System.currentTimeMillis() - openedAt > 8000
            return when ("$method $path") {
                "GET /api/chrome-relay/status" -> 200 to buildMap {
                    put("connected", false)
                    put("attachedTabs", 0)
                    if (mode != "old") put("desktop", true)
                    if (mode == "ready" || opened && mode in listOf("install", "paste", "nostore", "away", "outdated")) {
                        put("connected", true); put("browser", "Google Chrome")
                    } else if (mode == "outdated") {
                        put("connected", true); put("outdated", true); put("browser", "Google Chrome")
                    } else if (mode == "away") {
                        put("seen", true); put("browser", "Google Chrome")
                    }
                }
                "POST /api/chrome-relay/guide" -> 200 to when (body?.let { JsonValue.parse(it.decodeToString()) }?.get("action")?.string) {
                    "look" -> if (mode == "nobrowser") {
                        mapOf("success" to false, "store" to true, "code" to "no_browser", "error" to "No browser the extension can go into")
                    } else {
                        fun b(id: String, name: String) = mapOf("id" to id, "name" to name) + if (mode == "paste" && id != "arc") mapOf("page" to "$id://extensions") else emptyMap()
                        mapOf("success" to true, "store" to (mode != "nostore"), "browsers" to listOf(b("chrome", "Chrome"), b("edge", "Edge"), b("arc", "Arc")))
                    }
                    "store", "extensions", "browser" -> if (mode == "failing") {
                        mapOf("success" to false, "code" to "busy", "error" to "Alma on your computer is busy. Try again.")
                    } else {
                        openedAt = System.currentTimeMillis()
                        mapOf("success" to true, "browser" to "Chrome")
                    }
                    else -> mapOf("success" to true)
                }
                else -> 404 to mapOf("error" to "Not found")
            }
        }

        override suspend fun stream(method: String, path: String, headers: Map<String, String>, body: ByteArray?): Pair<RelayResponseHead, TunnelBody> =
            throw java.io.IOException("no stream in this fixture")
        override suspend fun socket(path: String): BackendSocket = throw java.io.IOException("no socket in this fixture")
        override suspend fun shutdown() {}
    }
}
