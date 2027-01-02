// Quick-reply chips above the chat composer, backed by `metadata.suggestions`
// that alma-server attaches to finished assistant messages (`message_updated`).
// Matches the agent pane's reply chip look and interactions: tap sends as is,
// long press offers Send or Edit.

package me.yetone.alma.chat

import androidx.compose.foundation.background
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.testTag
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import me.yetone.alma.design.IosContextMenu
import me.yetone.alma.design.IosFont
import me.yetone.alma.design.MenuItem
import me.yetone.alma.design.Sym
import me.yetone.alma.design.T
import me.yetone.alma.design.Theme
import me.yetone.alma.design.contextMenuAnchor
import me.yetone.alma.design.floatingChrome
import me.yetone.alma.design.pressable
import me.yetone.alma.design.rememberContextMenuAnchor
import me.yetone.alma.support.Haptics
import me.yetone.alma.support.L10n

object ReplySuggestions {
    const val LIMIT = 3

    private const val OPEN_REPLY = "<reply_suggestion>"
    private const val OPEN_BOT = "<bot_suggest>"

    // Complete inline suggestion tags, matching BaoCode's <reply_suggestion> / <bot_suggest>.
    private val tagRe = Regex("""<(reply_suggestion|bot_suggest)>([\s\S]*?)</\1>""", RegexOption.IGNORE_CASE)
    // Unclosed opening tag at the end of a streaming reply (e.g. "<reply_suggestion>Run te").
    private val openTailRe = Regex("""<(reply_suggestion|bot_suggest)(?:\s[^>]*)?>?[\s\S]*$""", RegexOption.IGNORE_CASE)
    // Code spans/fences are left untouched so examples inside code are neither extracted nor stripped.
    private val codeRe = Regex("""```[\s\S]*?```|`[^`\n]*`""")

    /** Suggestions for the last assistant turn: inline tags first (0ms), then metadata.suggestions. */
    fun forMessages(messages: List<ChatMessage>, limit: Int = LIMIT): List<String> {
        val lastAssistantIdx = messages.indexOfLast {
            it.role == MessageRole.Assistant && !it.metadata.isCompactionIndicator
        }
        if (lastAssistantIdx < 0) return emptyList()
        if (messages.indexOfLast { it.role == MessageRole.User } > lastAssistantIdx) return emptyList()
        val msg = messages[lastAssistantIdx]
        val raw = msg.parts.mapNotNull {
            when {
                it.kind == PartKind.Text -> it.text
                it.completionResult != null -> it.completionResult
                else -> null
            }
        }.joinToString("\n")
        val inline = extractInline(raw, limit)
        return inline.ifEmpty { msg.metadata.suggestions.take(limit) }
    }

    /** Extract inline <reply_suggestion> / <bot_suggest> entries, skipping code blocks. */
    fun extractInline(text: String, limit: Int = LIMIT): List<String> {
        if (!text.contains('<')) return emptyList()
        if (!text.contains("suggestion", ignoreCase = true) && !text.contains("bot_suggest", ignoreCase = true)) {
            return emptyList()
        }
        val clean = if (text.contains('`')) text.replace(codeRe, "\n") else text
        val out = mutableListOf<String>()
        val seen = HashSet<String>()
        for (m in tagRe.findAll(clean)) {
            for (line in m.groupValues[2].split('\n', '\r')) {
                val s = line.trim()
                if (s.isNotEmpty() && seen.add(s.lowercase())) {
                    out += s
                    if (out.size >= limit) return out
                }
            }
        }
        return out
    }

    /** Strip complete inline suggestion tags (and an unclosed streaming tail), skipping code blocks. */
    fun stripInline(text: String): String {
        if (!text.contains('<')) return text
        val lower = text.lowercase()
        val maybeTag = lower.contains("reply_suggestion") || lower.contains("bot_suggest")
        val tailPrefix = hasOpenTagPrefix(lower)
        if (!maybeTag && !tailPrefix) return text

        var changed = false
        val out = StringBuilder(text.length)
        var cursor = 0
        for (code in codeRe.findAll(text)) {
            val chunk = text.substring(cursor, code.range.first)
            val stripped = stripChunk(chunk, isTail = false)
            if (stripped !== chunk) changed = true
            out.append(stripped)
            out.append(code.value)
            cursor = code.range.last + 1
        }
        val tail = text.substring(cursor)
        val strippedTail = stripChunk(tail, isTail = true)
        if (strippedTail !== tail) changed = true
        out.append(strippedTail)
        return if (changed) out.toString().trimEnd() else text
    }

    private fun stripChunk(chunk: String, isTail: Boolean): String {
        if (!chunk.contains('<')) return chunk
        var s = chunk
        var changed = false
        if (tagRe.containsMatchIn(s)) {
            s = tagRe.replace(s, "")
            changed = true
        }
        if (isTail) {
            val openMatch = openTailRe.find(s)
            if (openMatch != null) {
                s = s.substring(0, openMatch.range.first)
                changed = true
            } else {
                val lt = s.lastIndexOf('<')
                if (lt >= 0) {
                    val frag = s.substring(lt).lowercase()
                    if (frag.length < OPEN_REPLY.length && (OPEN_REPLY.startsWith(frag) || OPEN_BOT.startsWith(frag))) {
                        s = s.substring(0, lt)
                        changed = true
                    }
                }
            }
        }
        return if (changed) s else chunk
    }

    private fun hasOpenTagPrefix(lower: String): Boolean {
        val lt = lower.lastIndexOf('<')
        if (lt < 0) return false
        val frag = lower.substring(lt)
        return frag.length < OPEN_REPLY.length && (OPEN_REPLY.startsWith(frag) || OPEN_BOT.startsWith(frag))
    }
}

@Composable
internal fun ReplySuggestionRow(
    replies: List<String>,
    onEdit: (String) -> Unit,
    onSend: (String) -> Unit,
    modifier: Modifier = Modifier,
) {
    Row(
        modifier.fillMaxWidth()
            .horizontalScroll(rememberScrollState())
            .padding(horizontal = Theme.Spacing.gutter, vertical = 4.dp),
        horizontalArrangement = Arrangement.spacedBy(8.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        replies.forEach { reply ->
            key(reply) { ReplySuggestionChip(reply, onEdit, onSend) }
        }
    }
}

@Composable
private fun ReplySuggestionChip(
    reply: String,
    onEdit: (String) -> Unit,
    onSend: (String) -> Unit,
) {
    var menu by remember { mutableStateOf(false) }
    val anchor = rememberContextMenuAnchor()
    val sendLabel = L10n.tr("Send suggestion: %@").replace("%@", reply)
    Box {
        Row(
            Modifier.height(38.dp)
                .contextMenuAnchor(anchor)
                .floatingChrome(CircleShape)
                .pressable(onLongClick = {
                    Haptics.impact(Haptics.Impact.Medium)
                    menu = true
                }) {
                    Haptics.impact(Haptics.Impact.Light)
                    onSend(reply)
                }
                .semantics(mergeDescendants = true) {
                    contentDescription = sendLabel
                    testTag = "chatReplySuggestion"
                }
                .padding(start = 9.dp, end = 14.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(7.dp),
        ) { ReplySuggestionLabel(reply) }
        IosContextMenu(
            menu, { menu = false },
            listOf(
                MenuItem("Send", symbol = "arrow.up") { onSend(reply) },
                MenuItem("Edit", symbol = "pencil") { onEdit(reply) },
            ),
            anchor, previewShape = CircleShape,
        ) {
            Row(
                Modifier.fillMaxSize().padding(start = 9.dp, end = 14.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(7.dp),
            ) { ReplySuggestionLabel(reply) }
        }
    }
}

@Composable
private fun ReplySuggestionLabel(reply: String) {
    Box(Modifier.size(20.dp).background(Theme.accent, CircleShape), contentAlignment = Alignment.Center) {
        Sym("arrow.up", 12.dp, Theme.Palette.primaryForeground)
    }
    T(
        reply,
        IosFont.subheadline,
        Theme.Text.primary,
        Modifier.widthIn(max = 240.dp),
        maxLines = 1,
        overflow = TextOverflow.Ellipsis,
        align = TextAlign.Start,
    )
}
