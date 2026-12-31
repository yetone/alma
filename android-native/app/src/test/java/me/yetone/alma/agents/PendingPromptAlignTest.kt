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

    @Test fun ompAskDialogUsesCursorKeysAndCheckboxes() {
        val single = """
╭──────────────────────────────╮
│ Which approach?              │
├──────────────────────────────┤
│ ❯ ○ Direct implementation    │
│   ○ Plan first               │
│                              │
│ Enter select · n note · ↑/↓ move · Esc cancel │
╰──────────────────────────────╯
"""
        val p = PendingPrompt.parse(single)!!
        assertEquals(listOf("Direct implementation", "Plan first"), p.options.map { it.label })
        assertEquals(0, p.cursor)
        assertTrue(p.bare)
        assertFalse(p.spaceToggles)

        val multi = """
╭──────────────────────────────╮
│ Pick areas                   │
├──────────────────────────────┤
│ ❯ ☐ Android                  │
│   ☑ Backend                  │
│   ☐ Other (type your own)    │
│                              │
│ Space toggle · Enter submit · ↑/↓ move · Esc cancel │
╰──────────────────────────────╯
"""
        val m = PendingPrompt.parse(multi)!!
        assertEquals(listOf("Android", "Backend", "Type something."), m.options.map { it.label })
        assertEquals(listOf(false, true, false), m.options.map { it.checked })
        assertTrue(m.isFreeText(2))
        assertEquals(0, m.cursor)
        assertTrue(m.spaceToggles)
    }

    @Test fun ompFormDialogUsesActiveFieldAndSubmitRow() {
        val screen = """
╭─ Ask · 2 of 3 answered ──────────────────────────────────────╮
│ 背景：选清楚边界再定。                                        │
│                                                              │
│ ✓ 这个 agent 需要哪些能力？（可多选）                         │
│    读屏/写字   发送任务   +2                                  │
│                                                              │
│ 部署与环境约束（可多选）                                      │
│   ☐ 必须能脱离 Alma.app 独立运行                             │
│ ❯ ☐ 希望单个可执行文件/小工具                                │
│   ☐ 可以依赖 Alma server 在运行                              │
│   ☐ 需要跨平台（macOS/Linux/Windows）                        │
│   ☐ 只在本机 macOS 用                                        │
│   ☐ Other: type your own                                     │
│                                                              │
│ ✓ 倾向的实现方案                                              │
│    ✓ alma_cli   apis   +1                                    │
│                                                              │
│   Submit                                                     │
╰──────────────────────────────────────────────────────────────╯
"""
        val ask = call("""{"id":"t1","name":"ask_user_question","input":{"questions":[
          {"question":"这个 agent 需要哪些能力？","multi":true,"options":[{"label":"读屏/写字"},{"label":"发送任务"},{"label":"新建任务"},{"label":"远程电脑"}]},
          {"question":"部署与环境约束","multi":true,"options":[
            {"label":"必须能脱离 Alma.app 独立运行"},{"label":"希望单个可执行文件/小工具"},
            {"label":"可以依赖 Alma server 在运行"},{"label":"需要跨平台（macOS/Linux/Windows）"},
            {"label":"只在本机 macOS 用"}]},
          {"question":"倾向的实现方案","options":[{"label":"alma_cli"},{"label":"apis"},{"label":"standalone"}]}
        ]}}""")
        val p = PendingPrompt.parse(screen)!!.aligned(listOf(ask))
        assertTrue(p.ompForm)
        assertFalse(p.ompSubmit)
        assertEquals(3, p.ompFormTotal)
        assertEquals(1, p.callIndex)
        assertEquals("部署与环境约束", p.question)
        assertEquals(listOf(
            "必须能脱离 Alma.app 独立运行",
            "希望单个可执行文件/小工具",
            "可以依赖 Alma server 在运行",
            "需要跨平台（macOS/Linux/Windows）",
            "只在本机 macOS 用",
            "Type something.",
        ), p.options.map { it.label })
        assertEquals(listOf(false, false, false, false, false, false), p.options.map { it.checked })
        assertEquals(1, p.cursor)
        assertTrue(p.spaceToggles)
        assertTrue(p.isFreeText(5))

        val submitScreen = """
╭─ Ask · 2 of 3 answered ──────────────────────────────────────╮
│ ✓ 这个 agent 需要哪些能力？（可多选）                         │
│    读屏/写字   发送任务   +2                                  │
│                                                              │
│ ○ 部署与环境约束（可多选）                                    │
│    必须能脱离 Alma.app…   希望单个可执行文件/…   +3          │
│                                                              │
│ ✓ 倾向的实现方案                                              │
│    ✓ alma_cli   apis   +1                                    │
│                                                              │
│ ❯ Submit                                                     │
╰──────────────────────────────────────────────────────────────╯
"""
        val s = PendingPrompt.parse(submitScreen)!!
        assertTrue(s.ompForm)
        assertTrue(s.ompSubmit)
        assertEquals(3, s.ompFormTotal)
        assertTrue(s.options.isEmpty())
    }

    @Test fun inlineHcMentionDoesNotBlankTheOmpForm() {
        val screen = """
 User injected via <hc from="t199">: create a test form.
 Just call ask with form. Only form.
╭─ Ask · 1 of 2 answered ──────────────────────────────╮
│ 测试多选                                             │
│ ❯ ☐ 甲                                               │
│   ☐ 乙                                               │
│   ☐ Other: type your own                             │
│                                                      │
│ ✓ 测试单选                                           │
│    ✓ A   B                                           │
│                                                      │
│   Submit                                             │
╰──────────────────────────────────────────────────────╯
"""
        val p = PendingPrompt.parse(screen)
        assertTrue(p?.ompForm == true)
        assertEquals("测试多选", p?.question)
        assertEquals(listOf("甲", "乙", "Type something."), p?.options?.map { it.label })
    }

    @Test fun ompAlignedBreaksIdenticalOptionTiesByQuestion() {
        val screen = """
╭─ Ask · 0 of 2 answered ──────────────────────────────╮
│ Second question                                      │
│ ❯ ○ Yes                                              │
│   ○ No                                               │
│   Submit                                             │
╰──────────────────────────────────────────────────────╯
"""
        val ask = call("""{"id":"t1","name":"ask_user_question","input":{"questions":[
          {"question":"First question","options":[{"label":"Yes"},{"label":"No"}]},
          {"question":"Second question","options":[{"label":"Yes"},{"label":"No"}]}
        ]}}""")
        val p = PendingPrompt.parse(screen)!!.aligned(listOf(ask))
        assertEquals(1, p.callIndex)
        assertEquals("Second question", p.question)
    }

    @Test fun ompParsersIgnoreDialogsAboveTheInputBox() {
        val oldAsk = """
╭──────────────────────────────╮
│ Which approach?              │
├──────────────────────────────┤
│ ❯ ○ Direct implementation    │
│   ○ Plan first               │
│ Enter select · ↑/↓ move · Esc cancel │
╰──────────────────────────────╯
╭──────────────────────────────╮
│ ❯                            │
│                              │
╰──────────────────────────────╯
"""
        assertFalse(PendingPrompt.screenDialog(oldAsk))
        val form = """
╭─ Ask ────────────────────────────────────────────────╮
│ Old question                                         │
│ ❯ ☐ A                                                │
│   ☐ B                                                │
│   Submit                                             │
╰──────────────────────────────────────────────────────╯
╭──────────────────────────────────────────────────────╮
│ ❯ type a message                                     │
│                                                      │
╰──────────────────────────────────────────────────────╯
"""
        assertFalse(PendingPrompt.screenDialog(form))
        assertNull(PendingPrompt.parse(form))
    }

    @Test fun ompPromptKeysRequireAReadCursor() {
        val p = PendingPrompt(
            question = "Which?",
            options = listOf(
                PendingPrompt.Option("1", "A", selected = false),
                PendingPrompt.Option("2", "B", selected = false),
            ),
            bare = true,
        )
        assertEquals(listOf("down", "enter"), ompPromptKeys(1, p.copy(cursor = 0), "enter"))
        assertEquals(listOf("up", "space"), ompPromptKeys(0, p.copy(cursor = 1), "space"))
        assertNull(ompPromptKeys(1, p, "space"))
    }

    @Test fun choicesOfOtherKindsFromTheCall() {
        val multi = PendingPrompt.fromCall(
            listOf(call("""{"id":"t1","name":"ask_user_question","input":{"questions":[{"question":"Which?","multi":true,"options":[{"label":"A"},{"label":"B"}] }]}}""")),
            omp = true,
        )!!
        assertEquals(listOf("A", "B"), multi.options.map { it.label })
        assertEquals(listOf(false, false), multi.options.map { it.checked })
        assertTrue(multi.spaceToggles)
        val normalized = PendingPrompt.fromCall(
            listOf(call("""{"id":"t1","name":"ask_user_question","input":{"questions":[{"question":"Which?","multiSelect":true,"options":[{"label":"A"},{"label":"B"}] }]}}""")),
            omp = true,
        )!!
        assertEquals(listOf(false, false), normalized.options.map { it.checked })
        assertTrue(normalized.spaceToggles)
        val pi = PendingPrompt.fromCall(listOf(call("""{"id":"t1","name":"ask_user_question","input":{"questions":[{"question":"选哪个？","options":["甲","乙"]}]}}""")))!!
        assertEquals(listOf("甲", "乙"), pi.options.map { it.label })
        assertNull(PendingPrompt.fromCall(listOf(call("""{"id":"t1","name":"Bash","input":{"command":"ls"}}"""))))
        assertNull(PendingPrompt.fromCall(emptyList()))
    }

    @Test fun shownOnAcceptsSingleCharacterQuestionAndOption() {
        val prompt = PendingPrompt(
            question = "?",
            options = listOf(PendingPrompt.Option("1", "A", selected = false)),
        )
        assertTrue(prompt.shownOn("?\n1. A"))
    }
}
