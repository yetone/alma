// Launcher shortcuts (iOS: AlmaIntents.swift, the Action Button and
// Shortcuts): long-press Alma's icon for "Start Voice Chat", which opens
// Alma's conversation listening hands-free (↑ sends, × drops), and "New
// Chat". res/xml/shortcuts.xml declares them; MainActivity hands their
// intent here, and ThreadsView opens the page.
//
// iOS's third, "Send Message" (words given by a Shortcuts automation), has
// no counterpart: Android has no Shortcuts app to supply the words, and an
// intent extra on the exported MainActivity would let any installed app
// send messages to the reader's agent.

package me.yetone.alma.app

import android.content.Intent
import android.os.SystemClock
import java.net.URI
import java.net.URLDecoder
import java.net.URLEncoder
import java.nio.charset.StandardCharsets

/** What a shortcut asked for. Stale after 30 s: a page that opens much
 *  later (pairing, a slow launch) shouldn't suddenly start listening. */
data class PendingShortcut(val action: Action, val at: Long = SystemClock.elapsedRealtime()) {
    enum class Action {
        VoiceChat,
        NewChat,
        PersonalChat,
        Agents;

        val targetsPersonal: Boolean get() = this == VoiceChat || this == PersonalChat
    }

    val expired: Boolean get() = SystemClock.elapsedRealtime() - at > 30_000
}

object AlmaShortcuts {
    const val VOICE_CHAT = "me.yetone.alma.action.VOICE_CHAT"
    const val NEW_CHAT = "me.yetone.alma.action.NEW_CHAT"

    fun parse(intent: Intent?): PendingShortcut.Action? = when (intent?.action) {
        VOICE_CHAT -> PendingShortcut.Action.VoiceChat
        NEW_CHAT -> PendingShortcut.Action.NewChat
        else -> null
    }
}

/** Deep-link routes opened from Alma's Home Screen widget (`alma://widget/<action>`). */
object AlmaWidgetRoute {
    const val NEW_CHAT = "alma://widget/new-chat"
    const val PERSONAL_CHAT = "alma://widget/personal"
    const val VOICE_CHAT = "alma://widget/voice"
    const val AGENTS = "alma://widget/agents"

    fun board(boardId: String, computer: String? = null): String = buildString {
        append("alma://widget/board?id=").append(queryValue(boardId))
        computer?.takeIf { it.isNotBlank() }?.let { append("&computer=").append(queryValue(it)) }
    }

    private fun queryValue(value: String): String =
        URLEncoder.encode(value, StandardCharsets.UTF_8.name()).replace("+", "%20")

    fun uriFor(action: PendingShortcut.Action): String = when (action) {
        PendingShortcut.Action.NewChat -> NEW_CHAT
        PendingShortcut.Action.PersonalChat -> PERSONAL_CHAT
        PendingShortcut.Action.VoiceChat -> VOICE_CHAT
        PendingShortcut.Action.Agents -> AGENTS
    }

    fun boardTarget(raw: String?): Pair<String, String?>? {
        val uri = runCatching { raw?.trim()?.let(::URI) }.getOrNull() ?: return null
        if (!uri.scheme.equals("alma", ignoreCase = true) || !uri.host.equals("widget", ignoreCase = true) || uri.path != "/board") return null
        fun query(name: String): String? = uri.rawQuery.orEmpty()
            .split('&')
            .asSequence()
            .mapNotNull { part ->
                val equals = part.indexOf('=')
                if (equals < 0 || part.substring(0, equals) != name) null
                else runCatching { URLDecoder.decode(part.substring(equals + 1), StandardCharsets.UTF_8.name()) }.getOrNull()
            }
            .firstOrNull()
        val id = query("id")?.trim()?.takeIf { it.isNotEmpty() } ?: return null
        return id to query("computer")?.trim()?.takeIf { it.isNotEmpty() }
    }

    fun parse(raw: String?): PendingShortcut.Action? {
        val trimmed = raw?.trim() ?: return null
        val prefix = "alma://widget/"
        if (!trimmed.startsWith(prefix, ignoreCase = true)) return null
        val slug = trimmed.substring(prefix.length)
            .substringBefore('?')
            .substringBefore('#')
            .trimEnd('/')
            .lowercase()
        if (slug.isEmpty() || slug.contains('/')) return null
        return when (slug) {
            "new-chat" -> PendingShortcut.Action.NewChat
            "personal" -> PendingShortcut.Action.PersonalChat
            "voice" -> PendingShortcut.Action.VoiceChat
            "agents" -> PendingShortcut.Action.Agents
            else -> null
        }
    }
}

/** What a shortcut says when it can't do its part, in Chinese or Korean when
 *  the phone is (as HoldToTalk.Words). */
object ShortcutWords {
    private fun p(en: String, zh: String, ko: String) = when (me.yetone.alma.support.L10n.lang) { "zh" -> me.yetone.alma.support.L10n.zh(zh); "ko" -> ko; else -> en }
    val connectFirst: String get() = p("Connect to your Mac first", "先连上你的 Mac", "먼저 Mac에 연결하세요")
    val connectFirstDetail: String
        get() = p("On your computer, open Alma → Settings → Remote Access and scan the pairing code.", "在电脑上打开 Alma → 设置 → 远程访问，扫描配对二维码。", "컴퓨터에서 Alma → 설정 → 원격 접속을 열고 페어링 코드를 스캔하세요.")
    val offline: String get() = p("Your Mac is offline; it sends once connected", "Mac 未连接，连上后会发出", "Mac이 오프라인이에요. 연결되면 보내요")
}
