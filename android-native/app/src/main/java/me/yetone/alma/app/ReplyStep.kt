// What a reply under way is doing right now, for its notification and the
// status-bar chip (ColorOS's 流体云 takes the Live Update's): thinking,
// looking something up, running a command, writing. Read from the reply
// itself as it streams in, so it is the real step and never a made-up
// progress (Discord: fan). A conversation with no page open this session
// has no reply to read, and keeps "Replying…".

package me.yetone.alma.app

import me.yetone.alma.chat.ChatMessage
import me.yetone.alma.chat.MessageRole
import me.yetone.alma.chat.Part
import me.yetone.alma.chat.PartKind
import me.yetone.alma.chat.ToolRowLabel
import me.yetone.alma.support.L10n

/** The step a reply is on. [detail]: what it acts on (a file's name, the
 *  words searched for), empty when there is nothing short to say. */
internal data class ReplyStep(val kind: Kind, val detail: String = "") {
    enum class Kind { Thinking, Searching, Reading, Editing, Running, Delegating, Tool, Writing }

    /** The chip's few letters: it has room for about four Chinese characters. */
    fun chip(zh: Boolean = L10n.chinese): String = when (kind) {
        Kind.Thinking -> if (zh) "思考中" else "Thinking"
        Kind.Searching -> if (zh) L10n.zh("查资料") else "Searching"
        Kind.Reading -> if (zh) L10n.zh("读取中") else "Reading"
        Kind.Editing -> if (zh) L10n.zh("改文件") else "Editing"
        Kind.Running -> if (zh) L10n.zh("执行中") else "Running"
        Kind.Delegating -> if (zh) "分派中" else "Delegating"
        Kind.Tool -> if (zh) "用工具" else "Using tool"
        Kind.Writing -> if (zh) L10n.zh("撰写中") else "Writing"
    }

    fun line(zh: Boolean = L10n.chinese): String {
        val verb = when (kind) {
            Kind.Thinking -> return if (zh) "正在思考…" else "Thinking…"
            Kind.Writing -> return if (zh) L10n.zh("正在写回复…") else "Writing the reply…"
            Kind.Searching -> if (zh) L10n.zh("正在查资料") else "Searching"
            Kind.Reading -> if (zh) L10n.zh("正在读取") else "Reading"
            Kind.Editing -> if (zh) "正在修改" else "Editing"
            Kind.Running -> if (zh) L10n.zh("正在执行") else "Running"
            Kind.Delegating -> if (zh) L10n.zh("正在分派任务") else "Delegating"
            Kind.Tool -> if (zh) "正在使用" else "Using"
        }
        // A command's description is a phrase of its own ("Run the tests").
        if (kind == Kind.Running && detail.isNotEmpty()) return detail
        if (detail.isNotEmpty()) return if (zh && kind in setOf(Kind.Searching, Kind.Delegating)) "$verb：$detail" else "$verb $detail"
        return when (kind) {
            Kind.Reading -> if (zh) L10n.zh("正在读取文件…") else "Reading a file…"
            Kind.Editing -> if (zh) L10n.zh("正在修改文件…") else "Editing a file…"
            Kind.Running -> if (zh) L10n.zh("正在执行命令…") else "Running a command…"
            Kind.Tool -> if (zh) "正在使用工具…" else "Using a tool…"
            else -> "$verb…"
        }
    }

    companion object {
        private const val DETAIL_MAX = 60
        private val done = setOf("output-available", "output-error", "output-denied")
        private val spaces = Regex("\\s+")

        /** The step of the reply under way in [messages]. Null: not known
         *  (nothing loaded). */
        fun of(messages: List<ChatMessage>): ReplyStep? {
            if (messages.isEmpty()) return null
            val i = messages.indexOfLast { it.role == MessageRole.Assistant && !it.metadata.isCompactionSummary && !it.metadata.isCompactionIndicator }
            // Nothing of this turn's yet: the last word is the user's.
            if (i < 0 || messages.drop(i + 1).any { it.role == MessageRole.User }) return ReplyStep(Kind.Thinking)
            return ofParts(messages[i].parts)
        }

        fun ofParts(parts: List<Part>): ReplyStep {
            // Of several calls at once, the last one still going. One that is
            // over is behind the reply (it reads what came back), and so is
            // one it has written on past.
            val said = parts.indexOfLast { it.kind == PartKind.Text && it.text.isNotBlank() }
            for (k in parts.indices.reversed()) {
                if (k <= said) break
                val p = parts[k]
                if (p.kind != PartKind.Tool || p.state in done) continue
                return if (p.isCompletion) ReplyStep(Kind.Writing) else ofTool(p)
            }
            val last = parts.lastOrNull { it.kind == PartKind.Tool || it.kind == PartKind.Reasoning || (it.kind == PartKind.Text && it.text.isNotBlank()) }
            return ReplyStep(if (last?.kind == PartKind.Text) Kind.Writing else Kind.Thinking)
        }

        private fun ofTool(p: Part): ReplyStep {
            val name = p.toolName ?: ""
            val label = ToolRowLabel.from(p)
            // A command without words of its own stays off the lock screen.
            fun words(s: String) = s.replace(spaces, " ").trim().let { if (it.length > DETAIL_MAX) it.take(DETAIL_MAX - 1) + "…" else it }
            return when (name) {
                "WebSearch", "Grep", "Glob" -> ReplyStep(Kind.Searching, words(label.`object`))
                "WebFetch" -> ReplyStep(Kind.Reading, host(label.`object`))
                "Read" -> ReplyStep(Kind.Reading, words(label.`object`.substringAfterLast('/')))
                "Edit", "MultiEdit", "Write", "NotebookEdit" -> ReplyStep(Kind.Editing, words(label.`object`.substringAfterLast('/')))
                "Bash", "run_script" -> ReplyStep(Kind.Running, if (label.mono || label.`object` == "code script") "" else words(label.`object`))
                "BashOutput", "KillShell" -> ReplyStep(Kind.Running)
                "Task", "Agent", "TaskOutput" -> ReplyStep(Kind.Delegating, if (name == "TaskOutput") "" else words(label.`object`))
                "" -> ReplyStep(Kind.Tool)
                else -> ReplyStep(Kind.Tool, words(label.verb))
            }
        }

        private fun host(url: String): String =
            url.substringAfter("://", url).substringBefore('/').substringBefore('?').removePrefix("www.").take(DETAIL_MAX)
    }
}
