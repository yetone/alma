package me.yetone.alma.agents

import me.yetone.alma.support.JsonValue
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.io.File

/** The screens in desktop-native/internal/herdr/testdata/permission-screens
 *  are real panes (see its README); every client reads them the same way.
 *  The same cases as desktop-native/internal/herdr/prompt_screens_test.go. */
class PendingPromptScreensTest {
    private val dir: File = generateSequence(File("").absoluteFile) { it.parentFile }
        .map { File(it, "desktop-native/internal/herdr/testdata/permission-screens") }
        .first { it.isDirectory }

    private fun fixture(name: String) = File(dir, name).readText()

    private fun command(name: String) = fixture(name).removeSuffix("\n")

    private fun parsed(screen: String): Pair<PendingPrompt, PendingPrompt.Context> {
        val p = PendingPrompt.parse(ANSIText.strip(screen))
        assertNotNull("no prompt", p)
        val ctx = p!!.context
        assertNotNull("prompt $p, no context", ctx)
        return p to ctx!!
    }

    private fun bash(command: String, description: String? = null): HerdrToolCall {
        val input = mutableMapOf<String, JsonValue>("command" to JsonValue.Str(command))
        if (description != null) input["description"] = JsonValue.Str(description)
        return HerdrToolCall.from(
            JsonValue.Obj(mapOf("id" to JsonValue.Str("b1"), "name" to JsonValue.Str("Bash"), "input" to JsonValue.Obj(input))),
        )!!
    }

    /** The command on screen is the end of the whole one, row for row (the
     *  screen's start is cut off), and holds at least `min` rows. */
    private fun endsLike(got: String, whole: String, min: Int) {
        val g = got.split("\n")
        val w = whole.split("\n").map { it.trimEnd(' ') }
        assertTrue("command has ${g.size} rows, want $min..${w.size}:\n$got", g.size >= min && g.size <= w.size)
        val tail = w.takeLast(g.size)
        // The first row on screen may be the end of a row the terminal wrapped.
        assertTrue("first row \"${g[0]}\" is not the end of \"${tail[0]}\"", tail[0].endsWith(g[0]))
        assertEquals(tail.drop(1).joinToString("\n"), g.drop(1).joinToString("\n"))
    }

    @Test fun screenFromReport() {
        // The 2026-11-30 report: a heredoc taller than the pane, its title off
        // the top; the card showed the question alone.
        val (p, ctx) = parsed(fixture("screenshot-2026-11-30-112x33.txt"))
        assertEquals("Do you want to proceed?", p.question)
        assertEquals(listOf("Yes", "No"), p.options.map { it.label })
        assertTrue(ctx.clipped)
        assertEquals("", ctx.title)
        assertNull(ctx.raw)
        val cmd = ctx.command!!
        val whole = command("heredoc.command")
        endsLike(cmd, whole, 20)
        assertTrue(cmd, cmd.contains("""grep -n "^  const draw = () => {" internal/gui/assets/app.js | awk -F: '${'$'}1>11700'"""))
        assertTrue(cmd, cmd.contains("    const mt = pick.modelPicker && modelTag(tagFor(o.ref, o.tag));"))
        val note = "Claude Code can't be sure it read this command the way the shell will, so it can't rule out a dangerous removal. Read the command, and don't go ahead if you can't tell what it does."
        assertEquals(listOf(note), ctx.notes)
        assertEquals("Esc to cancel · Tab to amend · ctrl+x ctrl+k twice to stop background agents", p.hints)
        // The transcript's call has the whole command, its start included.
        val a = p.aligned(listOf(bash(whole, "Patch app.js"))).context!!
        assertEquals(whole, a.command)
        assertTrue(a.fromCall)
        assertEquals("Bash command", a.title)
        assertEquals(listOf(note), a.notes)
        assertEquals(listOf("Patch app.js"), a.detail)
        // A call whose command the screen's isn't part of stays out.
        val b = p.aligned(listOf(bash("ls -la"))).context!!
        assertFalse(b.fromCall)
        assertEquals(cmd, b.command)
    }

    @Test fun screenLongNarrow() {
        // 50 columns: words cut at the edge, Chinese, a tab, past the top.
        val (p, ctx) = parsed(fixture("long-narrow-50x30.ansi"))
        assertEquals(4, p.options.size)
        assertTrue(ctx.clipped)
        val cmd = ctx.command!!
        val whole = command("long.command")
        // A word cut at the right edge is one word again.
        for (w in listOf("a-very-long-directory-name/with/many/nested/levels/and/a/file-name-that-goes-on.txt", "'s/说明/描述/g'", "rm -f /tmp/claude-501/long-out.tsv")) {
            assertTrue("$w not in:\n$cmd", cmd.contains(w))
        }
        // The terminal shows the tab as a space; else row for row.
        endsLike(cmd, whole.replace("\t", " "), 3)
        assertEquals(listOf("sed command contains operations that require explicit approval (e.g., write commands, execute commands)"), ctx.notes)
        assertEquals("Esc to cancel · Tab to amend", p.hints)
        val a = p.aligned(listOf(bash(whole))).context!!
        assertEquals(whole, a.command)
        assertTrue(a.fromCall)
    }

    @Test fun screenWholePanel() {
        // The panel's rule is 39 rows above the question: all of it is read.
        for (name in listOf("heredoc-full-120x75.txt", "heredoc-full-120x75.ansi")) {
            val (p, ctx) = parsed(fixture(name))
            assertFalse(name, ctx.clipped)
            assertEquals(name, "Bash command", ctx.title)
            assertEquals(name, command("heredoc.command"), ctx.command)
            assertEquals(name, listOf("Tip: auto mode handles these prompts for you — choose \"switch to auto mode\" below", "Run the cmd.txt script verbatim"), ctx.detail)
            assertEquals(name, listOf("This command requires approval"), ctx.notes)
            assertEquals(name, 4, p.options.size)
            assertEquals(name, "Esc to cancel · Tab to amend", p.hints)
        }
    }

    @Test fun screenOverflow() {
        val (p, ctx) = parsed(fixture("heredoc-overflow-112x33.txt"))
        assertTrue(ctx.clipped)
        assertEquals(4, p.options.size)
        endsLike(ctx.command!!, command("heredoc.command"), 20)
        assertEquals(listOf("This command requires approval"), ctx.notes)
    }

    @Test fun screenNarrowCJK() {
        val (p, ctx) = parsed(fixture("cjk-narrow-56x30.txt"))
        assertFalse(ctx.clipped)
        assertEquals("Bash command", ctx.title)
        // One line, wrapped five times, some of it mid-phrase.
        assertEquals(command("cjk.command"), ctx.command)
        assertEquals(listOf("Tip: auto mode handles these prompts for you — choose \"switch to auto mode\" below", "Run the narrow.txt command verbatim"), ctx.detail)
        assertEquals(listOf("This command requires approval"), ctx.notes)
        assertEquals("Yes, and don’t ask again for: printf *", p.options[1].label)
    }

    @Test fun screenQuotedNote() {
        val (_, ctx) = parsed(fixture("rm-note-100x40.ansi"))
        assertEquals("Bash command", ctx.title)
        assertEquals(listOf("Run the rm.txt command verbatim"), ctx.detail)
        val want = "d=\$(mktemp -d /tmp/claude-501/prx.XXXX); cat > \"\$d/a.txt\" <<EOF\nx \${HOME%/*} \$(echo '\"';)\nEOF\nrm -rf \"\$d\"/\${X:-a}.txt \"\$d\""
        assertEquals(want, ctx.command)
        val note = "Dangerous rm operation on possibly-empty variable path: \"\$d\"/\${X:-a}.txt in `rm -rf \"\$d\"/\${X:-a}.txt \"\$d\"` (use a literal path: this check cannot verify part of this target)"
        assertEquals(listOf(note), ctx.notes)
    }

    @Test fun screenRawFallback() {
        // Rows that read as no panel are kept as the screen shows them.
        var (_, ctx) = parsed("──────────────────────────────\n Quick safety check: do you trust\n this folder?\n\n   Security guide\n\n Trust it?\n ❯ 1. Yes\n   2. No")
        assertEquals("Quick safety check: do you trust\nthis folder?\n\n  Security guide", ctx.raw)
        assertNull(ctx.command)
        ctx = parsed("──────────────────────────────\n │ quoted first\n   odd   layout\n\n Do you want to proceed?\n ❯ 1. Yes\n   2. No").second
        assertEquals("│ quoted first\n  odd   layout", ctx.raw)
        assertNull(ctx.command)
        // Nothing above the question: nothing to show.
        assertNull(PendingPrompt.parse("Pick one\n❯ 1. Red\n  2. Blue")!!.context)
    }

    /** Claude Code opens a panel with a row of ▔ now (the user, 2027-01-01).
     *  It was no rule to the reader, so the chat over the usage-limit menu
     *  read as what the menu was about. */
    @Test fun screenPanelsTopEdge() {
        val limit = PendingPrompt.parse(listOf(
            "⏺ The three releases are out and checked.",
            "",
            "> Continue",
            "  ⎿  You've hit your weekly limit · resets Jan 7 at 2pm",
            "",
            "✻ Cogitated for 3s · done 6:56 PM",
            "▔".repeat(60),
            "  What do you want to do?",
            "",
            "  ❯ 1. Stop and wait for limit to reset",
            "    2. Wait here, then continue automatically at Jan 7 at 2pm",
            "    3. Switch to usage credits",
            "",
            "  enter to confirm · esc to cancel",
        ).joinToString("\n"))!!
        assertEquals("What do you want to do?", limit.question)
        assertEquals(3, limit.options.size)
        assertNull(limit.context)
        val permission = PendingPrompt.parse(listOf(
            "⏺ The three releases are out and checked.",
            "▔".repeat(60),
            " Bash command",
            " Remove the build folder",
            "╌".repeat(60),
            " │ rm -rf build",
            "╌".repeat(60),
            " Do you want to proceed?",
            " ❯ 1. Yes",
            "   2. No",
            "",
            " Esc to cancel",
        ).joinToString("\n"))!!
        assertEquals(PendingPrompt.Context("Bash command", detail = listOf("Remove the build folder"), command = "rm -rf build"), permission.context)
    }
}
