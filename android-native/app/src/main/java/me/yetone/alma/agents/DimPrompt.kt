package me.yetone.alma.agents

import me.yetone.alma.support.L10n

/** Dim (dima) asks in a box of its own, over its message field:
 *
 *      ╭─ Permission required [local] ──────────────────────────╮
 *      │ # Write outside the folder                             │
 *      │ $ echo out > ../outside.txt                            │
 *      │ › Allow once     Reject     Permissions                │
 *      ╰──────────────── y allow · n reject · ←→/Tab move ──────╯
 *
 *      ╭────────────────────────────────────────────────────────╮
 *      │ › ✓ Toppings       Size     Confirm                    │
 *      │ Which toppings should the pizza have?                  │
 *      │   1 [x] Cheese                                         │
 *      │ › 2 [ ] Olives                                         │
 *      │   3 [ ] Type your own answer                           │
 *      ╰──────────────────── ↑↓ move · Space toggle · … ────────╯
 *
 *  It speaks ten languages, so the boxes are read by their shape: the choices
 *  in a row or the marks, never by the words. server-go's
 *  herdr/dimprompt.go, desktop-native's herdr/prompt_dim.go and iOS's
 *  DimPrompt.swift are the same. */
internal object DimPrompt {
    /** "Type your own answer" in Dim's languages: the one row that takes
     *  words, which looks like any other choice. */
    private val ownWords = listOf(
        "Type your own answer", "Eigene Antwort eingeben", "Escribe tu respuesta", "Saisir votre réponse",
        "Ketik jawaban sendiri", "自由回答を入力", "직접 답변 입력", "Digite sua resposta", "Escreva a sua resposta",
        "输入自定义回答", "自行輸入回答",
    )

    private val optionRe = Regex("""^(› |  ) ?(\d{1,2}) (\[x]|\[ ]|\(•\)|\( \)) (.+)$""")
    private val answerRe = Regex("""^ {2,3}(\d{1,2}) (\S.*)$""")
    private val countRe = Regex("""^(.*) (\d{1,2})/(\d{1,2})$""")

    /** The box Dim has open, without its frame. */
    private class Box(val title: String, val rows: List<String>, val foot: String)

    /** What a frame's top or bottom line says between its rules. */
    private fun edge(t: String) = t.trim { it in "╭╮╰╯─━ " }

    private fun box(lines: List<String>): Box? {
        var end = -1
        var under = 0
        var i = lines.size - 1
        while (i >= 0 && under <= 4) {
            val t = lines[i].trim()
            if (t.startsWith("╰─")) { end = i; break }
            if (t.isNotEmpty()) under++
            i--
        }
        if (end < 0) return null
        val rows = mutableListOf<String>()
        for (k in end - 1 downTo 0) {
            val t = lines[k].trim()
            if (t.startsWith("╭─")) return Box(edge(t), rows.asReversed(), edge(lines[end].trim()))
            if (!t.startsWith("│")) return null
            rows += t.drop(1).removeSuffix("│").removePrefix(" ").trimEnd(' ')
        }
        return null
    }

    /** Splits a row of choices, "› Allow once     Reject", and says which one
     *  is picked (-1 for none); null for no such row. */
    private fun choices(row: String): Pair<List<String>, Int>? {
        var picked = -1
        val out = mutableListOf<String>()
        var rest = row
        while (true) {
            if (rest.startsWith("› ")) {
                if (picked >= 0) return null
                picked = out.size
            } else if (!rest.startsWith("  ")) {
                return null
            }
            rest = rest.drop(2)
            // Three columns stand between two choices, before the next one's
            // mark. A question not answered yet starts with two blanks in its
            // tick's place.
            val cut = (2 until rest.length).firstOrNull { rest.startsWith("   › ", it) || rest.startsWith("     ", it) }
            if (cut == null) {
                out += rest.trimEnd(' ')
                return out to picked
            }
            out += rest.take(cut).trimEnd(' ')
            rest = rest.drop(cut + 3)
        }
    }

    /** The box Dim has open; null for none. */
    fun read(lines: List<String>): PendingPrompt? {
        val b = box(lines) ?: return null
        val p = approval(b) ?: question(b)?.let {
            // Esc turns the questions down; out of the field for the user's
            // words it only closes that.
            it.copy(cancel = it.options.size == 1 || !fieldOpen(b, it.options))
        } ?: return null
        return p.copy(cursor = p.options.indexOfLast { it.selected }.takeIf { it >= 0 })
    }

    /** The field for the user's words is open and takes every key. Only then
     *  is Tab not among the keys under the box. */
    private fun fieldOpen(b: Box, options: List<PendingPrompt.Option>): Boolean {
        val own = options.last()
        return own.write != null && own.selected && "Esc" in b.foot && "Tab" !in b.foot
    }

    /** A tool waiting for a yes. */
    private fun approval(b: Box): PendingPrompt? {
        val last = b.rows.indexOfLast { it.isNotEmpty() }
        if (last < 0 || b.title.isEmpty()) return null
        val (all, picked) = choices(b.rows[last]) ?: return null
        if (picked < 0 || all.size < 2) return null
        // The last choice opens Dim's permission settings, and its name is the
        // same in every language. A subagent's request has none, and says
        // whose it is instead.
        val settings = all.last() == "Permissions"
        val above = b.rows.take(last).filter { it.isNotEmpty() }
        if (!settings && above.none { it.startsWith("Leader branch: ") }) return null
        val bracket = b.title.lastIndexOf(" [")
        var title = ""
        var command: String? = null
        val detail = mutableListOf<String>()
        val notes = mutableListOf<String>()
        for (r in above) {
            when {
                r.startsWith("$ ") && command == null -> command = r.drop(2)
                command != null -> notes += r.trim()
                title.isEmpty() -> title = r.removePrefix("# ")
                else -> detail += r.removePrefix("# ")
            }
        }
        return PendingPrompt(
            question = if (bracket > 0 && b.title.endsWith("]")) b.title.take(bracket) else b.title,
            options = (if (settings) all.dropLast(1) else all).mapIndexed { i, label ->
                val move = List(kotlin.math.abs(i - picked)) { if (i > picked) "right" else "left" }
                PendingPrompt.Option(number = "${i + 1}", label = label, selected = i == picked, keys = listOf(move + "enter"))
            },
            context = PendingPrompt.Context(title = title, detail = detail, command = command, notes = notes),
        )
    }

    /** ask_user: a page for each question, then one that sends the answers. */
    private fun question(b: Box): PendingPrompt? {
        if (b.rows.size < 3 || b.title.isNotEmpty()) return null
        // The row of pages ends in "1/3", if there is room. Where the pages
        // don't fit, it has only the one that is up.
        val count = countRe.find(b.rows[0])?.groupValues
        val (tabs, picked) = choices(count?.get(1)?.trimEnd(' ') ?: b.rows[0]) ?: (emptyList<String>() to -1)
        val at = if (count != null) count[2].toInt() - 1 else picked
        val pages = count?.get(3)?.toInt() ?: tabs.size
        if (at < 0 || at >= pages || pages < 2) return null
        var others = pages == 2 // every other question is answered
        var sent = ""
        if (tabs.size == pages && picked == at) {
            val asked = tabs.dropLast(1)
            if (asked.any { !it.startsWith("✓ ") && !it.startsWith("  ") }) return null
            others = asked.withIndex().all { (i, t) -> i == at || t.startsWith("✓ ") }
            sent = tabs.last()
        } else if (picked != 0 || tabs.size != 1) {
            return null
        }
        if (at == pages - 1) return review(b, sent)

        // What sends the answers after this one.
        val finish = if (others && at == pages - 2) listOf(listOf("enter")) else emptyList()
        val options = mutableListOf<PendingPrompt.Option>()
        var question = ""
        var multi = false
        for ((i, r) in b.rows.drop(1).withIndex()) {
            val m = optionRe.find(r)?.groupValues
            if (m == null) {
                val t = r.trim()
                if (t.isEmpty()) continue
                val above = options.lastOrNull()
                when {
                    above == null -> question = PendingPrompt.join(question, t)
                    !r.startsWith("       ") -> return null
                    above.write != null ->
                        options[options.size - 1] = above.copy(label = t, write = above.write.copy(erase = t.codePointCount(0, t.length)))
                    else -> options[options.size - 1] = above.copy(detail = PendingPrompt.join(above.detail ?: "", t))
                }
                continue
            }
            if (i == 0 || m[2] != "${options.size + 1}") return null
            val ticks = m[3].startsWith("[")
            multi = multi || ticks
            val own = ownWords.firstOrNull { m[4] == it || m[4].startsWith("$it: ") }
            val said = own?.let { m[4].drop(it.length + 2) }
            options += PendingPrompt.Option(
                number = m[2],
                label = when {
                    said == null -> m[4]
                    said.isEmpty() -> "Type something"
                    else -> said
                },
                selected = m[1] == "› ",
                checked = if (ticks) m[3] == "[x]" else null,
                keys = listOf(listOf(m[2])) + if (said != null || ticks) emptyList() else finish,
                write = said?.let { PendingPrompt.Write(it.codePointCount(0, it.length), listOf(listOf("enter")) + finish) },
            )
        }
        if (options.isEmpty() || question.isEmpty()) return null
        // An open field is closed before any other key.
        val open = fieldOpen(b, options)
        val first = if (open) listOf(listOf("esc")) else emptyList()
        return PendingPrompt(
            question = question,
            options = if (open) options.map { it.copy(keys = if (it.write != null) null else first + it.keys.orEmpty()) } else options,
            submit = if (multi) (if (finish.isEmpty()) "Next" else "Submit") to options.size else null,
            submitKeys = if (multi) first + listOf(listOf("tab")) + finish else null,
        )
    }

    /** The last page: the answers, and Enter to send them. */
    private fun review(b: Box, sent: String): PendingPrompt? {
        var question = ""
        val answers = mutableListOf<String>()
        for (r in b.rows.drop(1)) {
            val t = r.trim()
            if (t.isEmpty()) continue
            val m = answerRe.find(r)?.groupValues
            when {
                m != null && m[1] == "${answers.size + 1}" -> answers += m[2]
                answers.isEmpty() -> question = PendingPrompt.join(question, t)
                else -> answers[answers.size - 1] += ": $t"
            }
        }
        if (question.isEmpty() || answers.isEmpty()) return null
        return PendingPrompt(
            question = question,
            options = listOf(PendingPrompt.Option("1", sent.ifEmpty { "Submit answers" }, selected = true, keys = listOf(listOf("enter")))),
            context = PendingPrompt.Context(title = "", detail = answers),
        )
    }
}

/** What the button that submits it says: the row's own words, or Alma's where
 *  the screen has none. */
internal val PendingPrompt.submitLabel: String?
    get() {
        val label = submit?.first?.takeIf { cursor != null } ?: return null
        if (submitKeys == null) return label
        return L10n.tr(if (label == "Next") "Next question" else "Submit")
    }
