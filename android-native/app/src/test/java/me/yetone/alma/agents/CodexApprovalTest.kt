package me.yetone.alma.agents

import me.yetone.alma.support.JsonValue
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.io.File

/** Real Codex panes in desktop-native/internal/herdr/testdata/codex-screens;
 *  approvals.json there says what each asks. Desktop's
 *  prompt_codexapproval_test.go and iOS's CodexApprovalTests read the same. */
class CodexApprovalTest {
    private val dir: File = generateSequence(File("").absoluteFile) { it.parentFile }
        .map { File(it, "desktop-native/internal/herdr/testdata/codex-screens") }
        .first { it.isDirectory }

    private fun fixture(name: String) = File(dir, name).readText()

    private fun words(v: JsonValue?) = v?.array?.mapNotNull { it.string }

    @Test fun readsRealScreens() {
        val screens = (JsonValue.parse(fixture("approvals.json")) as JsonValue.Obj).value
        assertTrue(screens.size >= 8)
        for ((name, want) in screens) {
            val p = PendingPrompt.parse(fixture("$name.txt"))!!
            val c = p.context!!
            assertEquals(name, want["question"]?.string, p.question)
            assertEquals(name, words(want["detail"]), c.detail)
            assertEquals(name, want["command"]?.string, c.command)
            assertEquals(name, words(want["files"])?.joinToString("\n"), c.raw)
            assertEquals(name, words(want["options"]), p.options.map { it.label })
            assertTrue(name, c.untitled && !c.clipped && c.title.isEmpty())
            assertEquals(name, 0, p.cursor)
            assertTrue(name, p.cancel)
        }
    }

    /** A panel taller than the screen: what is left of it is the command. */
    @Test fun tallerThanTheScreen() {
        val rows = fixture("approve-long.txt").split("\n")
        val at = rows.indexOfFirst { it.startsWith("  $ ") }
        val cut = PendingPrompt.parse(rows.drop(at + 1).joinToString("\n"))!!
        assertNull(cut.question)
        assertEquals(
            PendingPrompt.Context("", command = "chmod +x /tmp/script.sh && /tmp/script.sh --prefix /usr/local --with-everything", clipped = true),
            cut.context,
        )
        // Only the question is off the top.
        val whole = PendingPrompt.parse(rows.drop(at).joinToString("\n"))!!.context!!
        assertFalse(whole.clipped)
        assertTrue(whole.command!!.startsWith("curl -s https://"))
    }

    private val choices = "\n\n› 1. Yes, just this once (y)\n  2. Yes, and allow this host for this conversation (a)\n  3. No, and tell Codex what to do differently (esc)\n\n  Press enter to confirm or esc to cancel\n"

    @Test fun otherQuestions() {
        val net = PendingPrompt.parse("• Working on it\n\n  Do you want to approve network access to\n  \"example.com\"?\n\n  Reason: 下载依赖需要访问\n  外网，沙箱里没有网络。\n\n  Thread: helper$choices")!!
        assertEquals("Do you want to approve network access to \"example.com\"?", net.question)
        assertEquals(listOf("下载依赖需要访问外网，沙箱里没有网络。", "Thread: helper"), net.context!!.detail)
        // One not heard of is read by its shape alone, as before.
        val other = PendingPrompt.parse("• Working on it\n\n  Foo needs your approval.\n\n  Reason: because$choices")!!
        assertEquals("Reason: because", other.question)
        assertTrue(other.context!!.raw!!.contains("Foo needs your approval."))
        // Claude Code's is not Codex's, whatever its command says.
        val claude = PendingPrompt.parse("  Would you like to run the following command?\n\n  $ ls\n\n Do you want to proceed?\n ❯ 1. Yes\n   2. No, and tell Claude what to do differently (esc)\n")!!
        assertEquals("Do you want to proceed?", claude.question)
    }

    /** The transcript's own call adds no heading under a question that
     *  already names the command. */
    @Test fun aligned() {
        val run = "rm -rf build && pnpm build:server 2>&1 | tail -20"
        val call = HerdrToolCall.from(
            JsonValue.Obj(
                mapOf("id" to JsonValue.Str("1"), "name" to JsonValue.Str("Bash"), "input" to JsonValue.Obj(mapOf("command" to JsonValue.Str(run)))),
            ),
        )!!
        val p = PendingPrompt.parse(fixture("approve-run.txt"))!!.aligned(listOf(call))
        assertEquals("", p.context!!.title)
        assertEquals(run, p.context!!.command)
    }
}
