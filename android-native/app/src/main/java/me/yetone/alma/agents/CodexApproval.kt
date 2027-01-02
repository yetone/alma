package me.yetone.alma.agents

import me.yetone.alma.agents.PendingPrompt.Companion.PanelRow
import me.yetone.alma.agents.PendingPrompt.Companion.cellsOf
import me.yetone.alma.agents.PendingPrompt.Companion.firstWordCells
import me.yetone.alma.agents.PendingPrompt.Companion.join
import me.yetone.alma.agents.PendingPrompt.Companion.lastWordCells
import me.yetone.alma.agents.PendingPrompt.Companion.trimFrame
import me.yetone.alma.agents.PendingPrompt.Companion.unwrapRows

/** Codex asks before a command, or an edit outside its sandbox, like this:
 *
 *        Would you like to run the following command?
 *
 *        Environment: local
 *
 *        Reason: Do you want to rebuild the server from a
 *        clean folder?
 *
 *        $ rm -rf build && pnpm build:server 2>&1 | tail
 *        -20
 *
 *
 *      › 1. Yes, proceed (y)
 *        2. Yes, and don't ask again for commands that start
 *           with `rm -rf build && pnpm build:server 2>&1 |
 *           tail -20` (p)
 *        3. No, and tell Codex what to do differently (esc)
 *
 *  Its question is at the top, not right over the choices as Claude Code's
 *  is, so the card asked "-20" (the command's last row), or the end of a
 *  file's name, with the rest in grey under it (GitHub: #1183). Port of
 *  desktop-native/internal/herdr/prompt_codexapproval.go; iOS's
 *  CodexApproval.swift is the same. */
internal object CodexApproval {
    private val option = Regex("""^([❯›>]\s*)?(\d{1,2})[.)]\s+(.+)$""")
    private const val FILE = "Destination:"

    /** [p], read by its shape alone so far, with what Codex asks: the
     *  choices start on row [one] of [rows]. Another agent's stays as it is. */
    fun read(rows: List<String>, one: Int, p: PendingPrompt): PendingPrompt {
        val labels = choices(rows.subList(one, rows.size))
        if (labels.size != p.options.size || labels.lastOrNull()?.startsWith("No, and tell Codex ") != true) return p
        val head = (one - 1 downTo 0).firstOrNull { i ->
            val t = rows[i].trim()
            (t.startsWith("Would you like to ") || t.startsWith("Do you want to approve ")) && (i == 0 || rows[i - 1].isBlank())
        }
        val about = rows.subList(head ?: 0, one).map { it.trimEnd(' ') }
        var inCommand = false
        if (head == null) {
            // Taller than the screen: it starts somewhere above. A row of
            // the chat in it: that is not what this is.
            if (about.any(::isTranscript)) return p
            inCommand = about.none { isCommand(it) || it.trim().startsWith(FILE) }
        }
        val clipped = inCommand

        // Its rows end two columns short of the screen's edge, which the
        // choices reach.
        val widest = { l: List<String> -> l.maxOfOrNull { cellsOf(it.trimEnd(' ')) } ?: 0 }
        val width = maxOf(widest(about), widest(rows) - 2) - 1
        val detail = ArrayList<String>()
        val command = ArrayList<PanelRow>()
        val files = ArrayList<String>()
        var question = ""
        var indent = 2
        var inFile = false
        var inQuestion = head != null
        var open = false // the row before is the same paragraph's
        for (row in about) {
            val t = row.trim()
            val lead = row.length - row.trimStart(' ').length
            when {
                inCommand -> command += PanelRow(row.drop(minOf(indent, lead)), cellsOf(row))
                t.isEmpty() -> {
                    open = false
                    inFile = false
                    inQuestion = inQuestion && question.isEmpty()
                }
                inQuestion -> question = if (question.isEmpty()) t else join(question, t)
                isCommand(row) -> {
                    inCommand = true
                    indent = lead
                    command += PanelRow(t.drop(2), cellsOf(row))
                }
                t.startsWith(FILE) -> {
                    files += t.removePrefix(FILE).trim()
                    inFile = true
                    open = false
                }
                inFile -> files[files.size - 1] = path(files.last(), t, width)
                // Goes without saying: the command runs here, edits are edits.
                t == "Environment: local" || t == "Description: Apply proposed file edits" -> open = false
                open -> detail[detail.size - 1] = join(detail.last(), t)
                else -> {
                    detail += t.removePrefix("Reason: ")
                    open = true
                }
            }
        }
        while (command.lastOrNull()?.text?.isBlank() == true) command.removeAt(command.size - 1)
        while (command.firstOrNull()?.text?.isBlank() == true) command.removeAt(0)
        val context = PendingPrompt.Context(
            title = "",
            detail = detail,
            command = if (command.isEmpty()) null else unwrapRows(command, width).joinToString("\n"),
            clipped = clipped,
            raw = if (command.isEmpty() && files.isNotEmpty()) files.joinToString("\n") else null,
            untitled = question.isNotEmpty(),
        )
        return p.copy(
            question = question.ifEmpty { null },
            options = p.options.mapIndexed { i, o -> o.copy(label = labels[i]) },
            context = if (context.detail.isEmpty() && context.command == null && context.raw == null) null else context,
        )
    }

    private fun isCommand(row: String) = row.trimStart(' ').startsWith("$ ")

    /** A row of the chat above Codex's panel. */
    private fun isTranscript(row: String): Boolean {
        val lead = row.length - row.trimStart().length
        return lead <= 2 && lead < row.length && row[lead] in "›•■✔✗⚠└╭─"
    }

    /** The choices from the first row on, each with the rows it wraps onto,
     *  up to the blank row that ends them. */
    private fun choices(rows: List<String>): List<String> {
        val out = ArrayList<String>()
        for (row in rows) {
            val t = trimFrame(row)
            if (t.isEmpty()) break
            val m = option.matchEntire(t)
            if (m != null && m.groupValues[2] == (out.size + 1).toString()) {
                out += m.groupValues[3]
                continue
            }
            val last = out.lastOrNull() ?: return emptyList()
            // Codex also breaks a command after a "/" and a word's "-".
            val cut = last.endsWith("/") || last.length > 1 && last.endsWith("-") && last[last.length - 2] !in " -"
            out[out.size - 1] = if (cut) last + t else join(last, t)
        }
        return out
    }

    /** A path with the row it goes on with: cut at the screen's edge, or at
     *  a space of its own. */
    private fun path(path: String, more: String, width: Int): String =
        if (path.isEmpty() || lastWordCells(path) + firstWordCells(more) > width - 4) path + more else "$path $more"
}
