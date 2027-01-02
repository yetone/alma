package me.yetone.alma.agents

import me.yetone.alma.support.JsonValue
import org.junit.Assert.*
import org.junit.Test

class PendingPromptAlignTest {
    private val permission = """
╭──────────────────────────────────────────────────────────╮
│ Bash command                                             │
│                                                          │
│   rm -rf build                                           │
│   Remove the build folder                                │
│                                                          │
│ Do you want to proceed?                                  │
│ ❯ 1. Yes                                                 │
│   2. Yes, and don't ask again for rm commands in ~/x     │
│   3. No, and tell Claude what to do differently (esc)    │
╰──────────────────────────────────────────────────────────╯
"""
    private fun call(json: String) = HerdrToolCall.from(JsonValue.parse(json)!!)!!

    @Test fun questionTakesTheTranscriptsWords() {
        val screen = """
 ←  ☐ Home screen  ☐ Dark mode  ✔ Submit  →

In the mockup the iOS home screen is one continuous    Run `git add :/android
conversation with Alma. How should the real app work?  counts.

❯ 1. Personal thread on top (Recommended)   ┌────────────────
  2. Restyle only                           │ In the mockup
  3. Fully replace                     s/AgentComposerField.kt
  4. Type something.                   Run `git
  5. Chat about this
"""
        val ask = call("""
        {"id":"t1","name":"AskUserQuestion","done":false,"input":{"questions":[
          {"question":"Today the app opens on a list of threads. How should the real app work?","header":"Home screen",
           "options":[{"label":"Personal thread on top (Recommended)","description":"Pin it above the list"},
                      {"label":"Restyle only","description":"Keep the list"},
                      {"label":"Fully replace","description":"One conversation"}]},
          {"question":"Dark mode?","header":"Dark mode","options":[{"label":"Follow the system"},{"label":"Always dark"}]}]}}
        """)
        val p = PendingPrompt.parse(screen)!!.aligned(listOf(ask))
        assertEquals("Today the app opens on a list of threads. How should the real app work?", p.question)
        assertEquals("Home screen", p.header)
        assertEquals(listOf("Personal thread on top (Recommended)", "Restyle only", "Fully replace", "Type something.", "Chat about this"), p.options.map { it.label })
        assertEquals(listOf("Pin it above the list", "Keep the list", "One conversation", null, null), p.options.map { it.detail })
        assertNull(p.context)
        assertEquals(0, p.cursor)
        assertTrue(p.isFreeText(3))
        val moved = screen.replace("❯ 1.", "  1.").replace("  2. Restyle only   ", "❯ 2. Restyle only   ")
            .replace("s/AgentComposerField.kt", "  something else here")
        val q = PendingPrompt.parse(moved)!!.aligned(listOf(ask))
        assertEquals(1, q.cursor)
        assertTrue(q.isSameQuestion(p))
    }

    /** pi's ask_user_question (rpiv), which the phone left unseen (GitHub: alma-releases#566). */
    @Test fun piQuestionTakesTheTranscriptsWords() {
        val screen = " 选哪个方案？\n ❯ 1. 方案甲\n   2. 方案乙\n\n ↑↓ navigate · enter to select · esc to cancel"
        val ask = call("""{"id":"t1","name":"ask_user_question","done":false,"input":{"questions":[{"question":"选哪个方案？","header":"方案","options":[{"label":"方案甲","description":"快"},"方案乙"]}]}}""")
        val p = PendingPrompt.parse(screen)!!.aligned(listOf(ask))
        assertEquals("方案", p.header)
        assertEquals(listOf("方案甲", "方案乙"), p.options.map { it.label })
        assertEquals(listOf("快", null), p.options.map { it.detail })
        assertEquals(0, p.cursor)
    }

    @Test fun theNextQuestionMatchesItsChoices() {
        val screen = "Dark mode?\n❯ 1. Follow the system      x\n  2. Always dark     y\n  3. Type something."
        val ask = call("""{"id":"t1","name":"AskUserQuestion","input":{"questions":[
          {"question":"Home?","header":"Home","options":[{"label":"A"},{"label":"B"}]},
          {"question":"Dark mode?","header":"Dark mode","options":[{"label":"Follow the system"},{"label":"Always dark"}]}]}}""")
        val p = PendingPrompt.parse(screen)!!.aligned(listOf(ask))
        assertEquals("Dark mode", p.header)
        assertEquals(listOf("Follow the system", "Always dark", "Type something."), p.options.map { it.label })
    }

    @Test fun unrelatedCallLeavesTheScreen() {
        val ask = call("""{"id":"t1","name":"AskUserQuestion","input":{"questions":[{"question":"Q","options":[{"label":"Red"},{"label":"Green"}]}]}}""")
        val raw = PendingPrompt.parse(permission)!!
        assertEquals(raw, raw.aligned(listOf(ask)))
    }

    @Test fun permissionTakesTheWholeCommand() {
        val screen = """
──────────────────────────────────────────
 Bash command
 Clone it
╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌
 │ cd ~/magpie-wt/ && git clone -q https://gi   │ 170 -  var
 │ plugins-rr && git log      │ 171 +
╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌

 Do you want to proceed?
 ❯ 1. Yes
   2. No
"""
        val bash = call("""{"id":"t2","name":"Bash","input":{"command":"cd ~/magpie-wt/ && git clone -q https://github.com/a/plugins plugins-rr && git log --oneline -1","description":"Clone plugins repo"}}""")
        val other = call("""{"id":"t3","name":"Bash","input":{"command":"ls -la"}}""")
        val p = PendingPrompt.parse(screen)!!.aligned(listOf(bash, other))
        assertEquals("cd ~/magpie-wt/ && git clone -q https://github.com/a/plugins plugins-rr && git log --oneline -1", p.context?.command)
        assertEquals(listOf("Clone plugins repo"), p.context?.detail)
        assertEquals("Bash command", p.context?.title)
    }

    /** Left padded out to Claude Code's main column, then the /diff panel's
     *  text, which newer versions draw by its background alone. */
    private fun bgRow(left: String, panel: String = "") =
        if (panel.isEmpty()) left else left + " ".repeat(maxOf(1, 88 - left.length)) + panel

    // A subagent's permission beside a /diff panel with no edge: the panel's
    // rows ran into the title, command and notes.
    @Test fun panelWithNoEdgeIsCutOff() {
        val screen = listOf(
            bgRow("✻ Waiting for 2 background agents to finish", "2 tests/generated (show)"),
            bgRow("", "38517.port (untracked)"),
            bgRow("", "agy_s.txt"),
            bgRow("", "autogroup-kinds/"),
            bgRow("", "devin/config.json"),
            bgRow("─".repeat(86), "─".repeat(40)),
            bgRow(" Bash command · from the general-purpose agent", "New file not yet staged."),
            bgRow(" Run shell command", "Run `git add :/38517.port` to see line counts."),
            bgRow("╌".repeat(86), "─".repeat(40)),
            bgRow(" │ cd ~/dev/wt/magpie-acct-weight && F=(\$(cat", "agy_s.txt (untracked)"),
            bgRow(" │ ../magpie-acct-weight-scratch/files.txt)); timeout 3000", "New file not yet staged."),
            bgRow("╌".repeat(86), "─".repeat(40)),
            bgRow(" │ Dangerous rm operation not ruled out", "Run `git add :/autogroup-kinds/` to see line counts."),
            "",
            " Do you want to proceed?",
            " ❯ 1. Yes",
            "   2. No",
            "",
            " Esc to cancel · Tab to amend",
        ).joinToString("\n")
        val p = PendingPrompt.parse(screen)!!
        assertEquals("Do you want to proceed?", p.question)
        assertEquals(listOf("Yes", "No"), p.options.map { it.label })
        assertEquals("Bash command · from the general-purpose agent", p.context?.title)
        assertEquals(listOf("Run shell command"), p.context?.detail)
        assertEquals("cd ~/dev/wt/magpie-acct-weight && F=(\$(cat ../magpie-acct-weight-scratch/files.txt)); timeout 3000", p.context?.command)
        assertEquals(listOf("Dangerous rm operation not ruled out"), p.context?.notes)
        // The subagent's transcript has it whole.
        val whole = "cd ~/dev/wt/magpie-acct-weight && F=(\$(cat ../magpie-acct-weight-scratch/files.txt)); timeout 3000 mac-run node --test \$F"
        val bash = call("""{"id":"s1","name":"Bash","input":{"command":"$whole"}}""")
        assertEquals(whole, p.aligned(listOf(bash)).context?.command)
    }

    @Test fun noPanelInProse() {
        val rows = (0 until 12).map { "word ".repeat(10 + it % 5) + "end of a line that wraps somewhere" }
        assertNull(PendingPrompt.panelColumn(rows))
    }

    /** The screen not read (a phone's link dropping) or making no sense:
     *  the question comes from the transcript, numbered as Claude Code
     *  numbers its rows, rather than a bare "Waiting for you". */
    @Test fun questionFromTheCallAlone() {
        val ask = call("""{"id":"t1","name":"AskUserQuestion","input":{"questions":[{"question":"Which license?","header":"License","options":[{"label":"MIT","description":"Most permissive"},{"label":"Apache-2.0"}]},{"question":"How far should this cleanup go?","header":"Scope","options":[{"label":"Scrub only"},{"label":"Survey only"}]}]}}""")
        val p = PendingPrompt.fromCall(listOf(ask))!!
        assertTrue(p.fromCall)
        assertEquals("Which license?", p.question)
        assertEquals("License", p.header)
        assertEquals(listOf("1", "2", "3", "4"), p.options.map { it.number })
        assertEquals(listOf("MIT", "Apache-2.0", "Type something.", "Chat about this"), p.options.map { it.label })
        assertEquals(listOf("Most permissive", null, null, null), p.options.map { it.detail })
        assertNull(p.cursor)
        assertNull(p.steps(1))
        assertTrue(p.isFreeText(2))
        // The screen shows the second question: that one.
        assertEquals("Scope", PendingPrompt.fromCall(listOf(ask), "│ How far should this\n│ cleanup go?\n❯ 1. Scrub only")!!.header)
        // Read off the screen once it comes through: the same question, its
        // rows found by their words.
        val screen = "Which license?\n❯ 1. MIT\n  2. Apache-2.0\n  3. Type something.\n  4. Chat about this\nEnter to select · Esc to cancel"
        val now = PendingPrompt.parse(screen)!!.aligned(listOf(ask))
        assertFalse(now.fromCall)
        assertEquals(p.question, now.question)
        assertEquals(2, p.indexIn(now, 2))
        assertTrue(p.shownOn(screen))
        // The answer's line repeats the question, with no choices under it.
        assertFalse(p.shownOn("⏺ User answered Claude's questions:\n  · Which license? → MIT"))
    }

    @Test fun choicesOfOtherKindsFromTheCall() {
        val multi = PendingPrompt.fromCall(listOf(call("""{"id":"t1","name":"AskUserQuestion","input":{"questions":[{"question":"Which?","multiSelect":true,"options":[{"label":"A"},{"label":"B"}]}]}}""")))!!
        assertEquals(listOf("A", "B"), multi.options.map { it.label })
        assertEquals(listOf(false, false), multi.options.map { it.checked })
        val pi = PendingPrompt.fromCall(listOf(call("""{"id":"t1","name":"ask_user_question","input":{"questions":[{"question":"选哪个？","options":["甲","乙"]}]}}""")))!!
        assertEquals(listOf("甲", "乙"), pi.options.map { it.label })
        assertNull(PendingPrompt.fromCall(listOf(call("""{"id":"t1","name":"Bash","input":{"command":"ls"}}"""))))
        assertNull(PendingPrompt.fromCall(emptyList()))
    }

    @Test fun codexQueuedQuestionsAndAlign() {
        val single = listOf(
            "• Working on deployment…",
            "",
            "• Queued follow-up inputs",
            "  ? 1 question",
            "    ⇧← to answer",
            "",
            "› ",
            "  ? for shortcuts",
        ).joinToString("\n")
        assertTrue(PendingPrompt.screenDialog(single))
        assertTrue(PendingPrompt.screenAsks(single))
        assertFalse(PendingPrompt.inputBoxShows(single))
        val p = PendingPrompt.parse(single)!!
        assertEquals("1 question waiting", p.question)
        assertEquals(listOf("Answer question (⇧←)"), p.options.map { it.label })
        assertEquals(listOf(listOf("shift+left")), p.options[0].keys)
        assertEquals("⇧← to answer", p.hints)

        // A numbered list in Codex's reply above the collapsed indicator must
        // not be mistaken for the prompt.
        val withNumberedReply = listOf(
            "Here are the next steps:",
            "1. Build the project",
            "2. Run the unit tests",
            "",
            "• Queued follow-up inputs",
            "  ? 2 questions",
            "    ⇧← to answer",
            "",
            "› ",
            "  ? for shortcuts",
        ).joinToString("\n")
        assertTrue(PendingPrompt.screenDialog(withNumberedReply))
        assertFalse(PendingPrompt.inputBoxShows(withNumberedReply))
        val pm = PendingPrompt.parse(withNumberedReply)!!
        assertEquals("2 questions waiting", pm.question)
        assertEquals(listOf("Answer questions (⇧←)"), pm.options.map { it.label })
        assertEquals(listOf(listOf("shift+left")), pm.options[0].keys)

        // Normal queued user message without "? N question" / "⇧← to answer"
        // must not parse as a prompt.
        val plainQueued = listOf(
            "• Queued follow-up inputs",
            "  fix the lint error next",
            "  ↑ to edit last queued message",
        ).joinToString("\n")
        assertNull(PendingPrompt.parse(plainQueued))

        // Aligning with a multi-question ask_user_question surfaces the first
        // unanswered question and advances after a partial reply.
        val q1 = "Which mode do you prefer?"
        val q2 = "Enter a verification word."
        val ask1 = call("""{"id":"call_async_1","name":"ask_user_question","done":false,"input":{"questions":[{"question":"$q1","options":[{"label":"Option A"},{"label":"Option B"}]},{"question":"$q2","options":[]}]}}""")
        val a1 = pm.aligned(listOf(ask1))
        assertEquals(q1, a1.question)
        assertEquals("Question 1/2", a1.header)
        assertEquals(listOf("• Option A", "• Option B", "Next: $q2"), a1.context?.detail)

        val ask2 = call("""{"id":"call_async_1","name":"ask_user_question","done":false,"result":"Your questions have been answered: \"$q1\"=\"Option A\". You can now continue with these answers in mind.","input":{"questions":[{"question":"$q1","options":[{"label":"Option A"},{"label":"Option B"}]},{"question":"$q2","options":[]}]}}""")
        val a2 = pm.aligned(listOf(ask2))
        assertEquals(q2, a2.question)
        assertEquals("Question 2/2", a2.header)
    }
}
