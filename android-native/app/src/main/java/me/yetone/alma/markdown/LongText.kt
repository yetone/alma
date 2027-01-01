package me.yetone.alma.markdown

import android.text.format.Formatter
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.runtime.Composable
import androidx.compose.runtime.compositionLocalOf
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextDecoration
import androidx.compose.ui.unit.dp
import me.yetone.alma.chat.copyToClipboard
import me.yetone.alma.design.IosFont
import me.yetone.alma.design.IosSheet
import me.yetone.alma.design.NavBar
import me.yetone.alma.design.NavTextButton
import me.yetone.alma.design.NavTitle
import me.yetone.alma.design.Sys
import me.yetone.alma.design.T
import me.yetone.alma.design.Theme
import me.yetone.alma.design.pressable
import me.yetone.alma.support.Haptics

/**
 * A message of tens of thousands of characters. A chat row composes all of
 * its blocks at once, so entering a chat with a 13k- or 36k-character reply
 * froze the phone (Discord: Taichi94). Past [CAP] bytes a message shows its
 * head and a note with Open full text, which reads all of it in a sheet laid
 * out lazily ([MarkdownDocument]) — as iOS (LongText.swift) and the desktop.
 */
object LongText {
    /** UTF-8 bytes shown in a chat row: some 8,000 CJK characters, 24,000 Latin ones. */
    const val CAP = 24_000

    /** The head of [text] shown in its row, or null when all of it fits. It
     *  ends at a paragraph, else a line, past half the cap where it can. */
    fun head(text: String, cap: Int = CAP): String? {
        if (text.length * 3 <= cap) return null
        var bytes = 0
        var end = text.length
        var i = 0
        while (i < text.length) {
            val c = text[i]
            val w = when {
                c.code < 0x80 -> 1
                c.code < 0x800 -> 2
                Character.isHighSurrogate(c) -> 4
                Character.isLowSurrogate(c) -> 0
                else -> 3
            }
            if (bytes + w > cap) { end = i; break }
            bytes += w
            i++
        }
        if (end == text.length) return null
        if (end > 0 && Character.isHighSurrogate(text[end - 1])) end--
        val half = end / 2
        var cut = end
        val nl = text.lastIndexOf('\n', end - 1)
        if (nl >= half) {
            cut = nl
            if (nl - 1 > half && text[nl - 1] == '\n') cut = nl - 1
        }
        return text.substring(0, cut).trim('\n')
    }

    /** About the size of a piece of a long reply (as iOS's LongText.piece). */
    const val PIECE = 4_000

    private fun bytes(s: CharSequence): Int {
        var n = 0
        var i = 0
        while (i < s.length) {
            val c = s[i]
            n += when {
                c.code < 0x80 -> 1
                c.code < 0x800 -> 2
                Character.isHighSurrogate(c) -> 4
                Character.isLowSurrogate(c) -> 0
                else -> 3
            }
            i++
        }
        return n
    }

    /** The run of ``` or ~~~ (three or more) that opens or closes a fence. */
    private fun fenceMark(line: String): String? {
        val t = line.trimStart(' ')
        val c = t.firstOrNull() ?: return null
        if (c != '`' && c != '~') return null
        val run = t.takeWhile { it == c }
        return if (run.length >= 3) run else null
    }

    /** A line longer than [max] bytes, cut at characters. */
    private fun splitLine(line: String, max: Int): List<String> {
        if (bytes(line) <= max) return listOf(line)
        val parts = mutableListOf<String>()
        var start = 0
        var n = 0
        var i = 0
        while (i < line.length) {
            val c = line[i]
            val w = if (Character.isHighSurrogate(c)) 4 else if (Character.isLowSurrogate(c)) 0 else if (c.code < 0x80) 1 else if (c.code < 0x800) 2 else 3
            if (n + w > max && i > start && !Character.isLowSurrogate(c)) {
                parts.add(line.substring(start, i)); start = i; n = 0
            }
            n += w
            i++
        }
        if (start < line.length) parts.add(line.substring(start))
        return parts
    }

    /** [text] in pieces of about [max] bytes: split at blank lines outside
     *  fenced code; a long fence is closed and reopened, and a line longer
     *  than a piece is cut at a character (iOS's LongText.pieces). */
    fun pieces(text: String, max: Int = PIECE): List<String> {
        val out = mutableListOf<String>()
        val cur = StringBuilder()
        var fence: String? = null
        var opener = ""
        fun flush() {
            val t = cur.toString().trim('\n')
            if (t.isNotEmpty()) out.add(t)
            cur.setLength(0)
        }
        for (line in text.split("\n")) {
            val mark = fenceMark(line)
            val f = fence
            if (f != null) {
                if (mark != null && mark[0] == f[0] && mark.length >= f.length && line.trimStart(' ').length == mark.length) {
                    cur.append(line).append('\n')
                    fence = null
                    continue
                }
                if (bytes(cur) >= 4 * max) {
                    cur.append(f).append('\n'); flush(); cur.append(opener).append('\n')
                }
                for (part in splitLine(line, max)) {
                    if (bytes(part) >= max && bytes(cur) > bytes(opener) + 1) {
                        cur.append(f).append('\n'); flush(); cur.append(opener).append('\n')
                    }
                    cur.append(part).append('\n')
                }
                continue
            }
            if (mark != null) {
                fence = mark
                opener = line
                cur.append(line).append('\n')
                continue
            }
            if (line.all { it == ' ' || it == '\t' }) {
                if (bytes(cur) >= max) flush() else cur.append('\n')
                continue
            }
            if (bytes(cur) >= 2 * max) flush()
            // A line cut at characters stays one line: its parts join
            // without a break, and only a piece's edge falls inside it.
            for (part in splitLine(line, max)) {
                if (bytes(cur) + bytes(part) > 3 * max) flush()
                cur.append(part)
            }
            cur.append('\n')
        }
        fence?.let { if (cur.isNotEmpty()) cur.append(it).append('\n') }
        flush()
        return out
    }

    private val rowCache = object : LinkedHashMap<String, List<String>?>(16, 0.75f, true) {
        override fun removeEldestEntry(eldest: MutableMap.MutableEntry<String, List<String>?>?) = size > 16
    }

    /**
     * A long reply in the chat list, cut into rows of at most about [cap]
     * bytes at paragraph ends (fences closed and reopened, as [pieces]): the
     * first stays in the reply's own row and each of the rest is an item of
     * its own after it, so the list lays out only those on screen. Null when
     * it fits in one (Discord: Been).
     */
    fun rows(text: String, cap: Int = CAP): List<String>? {
        if (text.length * 3 <= cap || bytes(text) <= cap) return null
        val key = "$cap:$text"
        synchronized(rowCache) { if (rowCache.containsKey(key)) return rowCache[key] }
        val out = mutableListOf<String>()
        var cur = StringBuilder()
        var curBytes = 0
        for (p in pieces(text)) {
            val pb = bytes(p)
            if (cur.isNotEmpty() && curBytes + pb + 2 > cap) { out.add(cur.toString()); cur = StringBuilder(); curBytes = 0 }
            if (cur.isNotEmpty()) { cur.append("\n\n"); curBytes += 2 }
            cur.append(p); curBytes += pb
        }
        if (cur.isNotEmpty()) out.add(cur.toString())
        val rows = if (out.size > 1) out else null
        synchronized(rowCache) { rowCache[key] = rows }
        return rows
    }
}

/** The text of a long reply whose rows after the first the chat list shows
 *  as items of their own ([LongText.rows]); its own row shows the first. */
val LocalLongReplyRows = androidx.compose.runtime.staticCompositionLocalOf<String?> { null }

/** What a long message says as it was written, when the chat draws it in
 *  other words (an agent's reply with its files' names, ReplyPaths.kt): what
 *  the whole text's Copy gives. */
val LocalLongTextSource = compositionLocalOf<String?> { null }

/** The line under a message cut to its head. */
@Composable
fun LongTextNote(full: String, shown: String) {
    val context = LocalContext.current
    var open by remember { mutableStateOf(false) }
    val size = { s: String -> Formatter.formatShortFileSize(context, s.toByteArray(Charsets.UTF_8).size.toLong()) }
    Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
        T("This message is long; showing the first ${size(shown)} of ${size(full)}.", IosFont.footnote, Sys.secondaryLabel)
        T(
            "Open full text",
            IosFont.footnote.copy(fontWeight = FontWeight.Medium, textDecoration = TextDecoration.Underline),
            Theme.accent,
            Modifier.pressable { Haptics.selection(); open = true },
        )
    }
    if (open) LongTextSheet(full) { open = false }
}

/** All of a long message, composed a block at a time as it scrolls in. */
@Composable
fun LongTextSheet(text: String, onDismiss: () -> Unit) {
    val context = LocalContext.current
    val source = LocalLongTextSource.current ?: text
    IosSheet(onDismiss, background = Theme.Surface.background, page = true) {
        NavBar(
            title = { NavTitle("Full text") },
            leading = {
                NavTextButton("Copy") {
                    copyToClipboard(context, source)
                    Haptics.impact(Haptics.Impact.Light)
                }
            },
            trailing = { NavTextButton("Done") { onDismiss() } },
        )
        MarkdownDocument(text, Modifier.fillMaxWidth().weight(1f), contentPadding = PaddingValues(horizontal = 18.dp, vertical = 12.dp))
    }
}
