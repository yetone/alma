package me.yetone.alma.agents

import kotlinx.coroutines.runBlocking
import me.yetone.alma.artifacts.GitFile
import me.yetone.alma.artifacts.LineDiff
import me.yetone.alma.artifacts.UnifiedDiff
import me.yetone.alma.networking.Backend
import me.yetone.alma.networking.BackendSocket
import me.yetone.alma.networking.HttpResponse
import me.yetone.alma.relay.RelayError
import me.yetone.alma.relay.RelayResponseHead
import me.yetone.alma.relay.TunnelBody
import me.yetone.alma.support.JsonValue
import me.yetone.alma.support.L10n
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.io.File
import java.time.Instant
import java.time.LocalDate
import java.time.ZoneOffset

/** The herdr chat's dock (AgentDockModel): its pure parts, and that every
 *  call goes to the pane's own computer with the pane's own id. Mirrors
 *  AlmaTests/AgentDockTests.swift. */
class AgentDockTest {
    // MARK: - git's unified diff

    private val diff = """
        diff --git a/a.txt b/a.txt
        index 1..2 100644
        --- a/a.txt
        +++ b/a.txt
        @@ -3,4 +3,4 @@ fun x()
         three
        -four
        +FOUR
         five
        @@ -20,2 +20,3 @@
         twenty
        +new
        \ No newline at end of file
    """.trimIndent() + "\n"

    @Test fun unifiedDiffRows() {
        val rows = UnifiedDiff.rows(diff)
        val gaps = rows.filterIsInstance<LineDiff.Row.Gap>()
        // Lines 1–2 before the first hunk, then 6–19 between the two.
        assertEquals(2, gaps.size)
        val lines = rows.filterIsInstance<LineDiff.Row.LineRow>().map { it.line }
        assertEquals(listOf("three", "four", "FOUR", "five", "twenty", "new"), lines.map { it.text })
        assertEquals(LineDiff.Op.Delete, lines[1].op)
        assertEquals(4, lines[1].oldNumber)
        assertNull(lines[1].newNumber)
        assertEquals(LineDiff.Op.Insert, lines[2].op)
        assertEquals(4, lines[2].newNumber)
        assertEquals(21, lines[5].newNumber)
        val c = UnifiedDiff.counts(diff)
        assertEquals(2, c.added)
        assertEquals(1, c.removed)
    }

    @Test fun unifiedDiffHeader() {
        assertEquals(3 to 5, UnifiedDiff.header("@@ -3,4 +5,6 @@ ctx"))
        // A new file: nothing on the old side.
        assertEquals(1 to 1, UnifiedDiff.header("@@ -0,0 +1,2 @@"))
        assertNull(UnifiedDiff.header("@@ nonsense"))
        assertEquals(emptyList<LineDiff.Row>(), UnifiedDiff.rows(""))
    }

    @Test fun gitFile() {
        val f = GitFile.from(JsonValue.parse("""{"path":"src/a/b.kt","status":"untracked"}""".toByteArray())!!, false)!!
        assertEquals("u:src/a/b.kt", f.id)
        assertEquals("b.kt", f.name)
        assertEquals("src/a", f.folder)
        assertEquals("U", f.letter)
        assertEquals("s:x", GitFile("x", GitFile.Status.Modified, true).id)
    }

    // MARK: - Paths

    @Test fun paths() {
        val cwd = "/Users/me/alma"
        assertEquals("/Users/me/alma/out/a.png", AgentDockPaths.resolve("./out/a.png", cwd))
        assertEquals("/Users/me/alma/out/a.png", AgentDockPaths.resolve("~/alma/out/a.png", cwd))
        assertEquals("/tmp/x", AgentDockPaths.resolve("/tmp/x", cwd))
        assertEquals("C:\\x", AgentDockPaths.resolve("C:\\x", cwd))
        assertEquals("rel", AgentDockPaths.resolve("rel", null))
        assertEquals("/home/me", AgentDockPaths.home("/home/me/src"))
        assertNull(AgentDockPaths.home("/opt/src"))
        assertEquals("out/a.png", AgentDockPaths.relative("/Users/me/alma/out/a.png", "$cwd/"))
        assertEquals("", AgentDockPaths.relative(cwd, cwd))
        assertEquals("/Users/me/almanac/a", AgentDockPaths.relative("/Users/me/almanac/a", cwd))
        assertTrue(AgentDockPaths.isInside("/Users/me/alma/a", cwd))
        assertFalse(AgentDockPaths.isInside("/Users/me/almanac/a", cwd))
        assertFalse(AgentDockPaths.isInside("/x", null))
        assertEquals("/Users/me", AgentDockPaths.parent("/Users/me/a"))
        assertEquals("/", AgentDockPaths.parent("/a"))
        assertEquals("", AgentDockPaths.parent("a"))
        assertEquals("hd:local:p 1", AgentDockPaths.terminalThread("p 1"))
    }

    // MARK: - Transcript and outputs

    private fun item(id: String, tool: HerdrToolCall? = null, time: Instant? = null, text: String? = null) =
        HerdrChatItem(id, if (tool != null) HerdrChatItem.Kind.Tool else HerdrChatItem.Kind.Assistant, text, emptyList(), tool, false, time = time)

    private fun tool(id: String, name: String, vararg input: Pair<String, String>, done: Boolean = true, isError: Boolean = false, result: String? = null) =
        HerdrToolCall(id, name, null, input.associate { it.first to JsonValue.Str(it.second) as JsonValue }, result, emptyList(), isError, done)

    @Test fun transcriptMerge() {
        val full = listOf(item("a", text = "1"), item("b", tool("t", "Bash", done = false)))
        val live = listOf(item("b", tool("t", "Bash", done = true)), item("c", text = "3"))
        val merged = AgentDockTranscript.merge(full, live)
        assertEquals(listOf("a", "b", "c"), merged.map { it.id })
        // The live chat's newer copy of a call wins.
        assertEquals(true, merged[1].tool?.done)
        assertEquals(live, AgentDockTranscript.merge(emptyList(), live))
        assertEquals(full, AgentDockTranscript.merge(full, emptyList()))
    }

    @Test fun outputs() {
        val t0 = Instant.parse("2026-12-01T10:00:00Z")
        val t1 = Instant.parse("2026-12-02T09:00:00Z")
        val items = listOf(
            item("1", tool("w", "Write", "file_path" to "out/a.txt", "content" to "x\ny\n"), t0),
            item("2", tool("s", "Bash", "command" to "alma send file ~/Downloads/r.pdf"), t0),
            item("3", tool("sub", "Agent", "description" to "Find tests", "subagent_type" to "Explore", done = false), t1),
            // The same file edited again later moves it up.
            item("4", tool("e", "Edit", "file_path" to "/Users/me/alma/out/a.txt", "old_string" to "x", "new_string" to "z"), t1),
            // A failed send sent nothing.
            item("5", tool("f", "Bash", "command" to "alma send file /tmp/no.pdf", isError = true), t1),
        )
        val out = HerdrOutputs(items, "/Users/me/alma")
        assertEquals(listOf("/Users/me/alma/out/a.txt", "/Users/me/Downloads/r.pdf"), out.files.map { it.path })
        val a = out.files[0]
        assertTrue(a.changed)
        assertFalse(a.sent)
        assertEquals(t1, a.at)
        assertEquals(3, a.added)
        assertEquals(1, a.removed)
        assertTrue(out.files[1].sent)
        assertEquals(1, out.subagents.size)
        assertEquals("Find tests", out.subagents[0].title)
        assertEquals("Explore", out.subagents[0].kind)
        assertTrue(out.subagents[0].running)

        val days = HerdrOutputs.days(out.files, ZoneOffset.UTC)
        assertEquals(listOf(LocalDate.of(2026, 12, 2), LocalDate.of(2026, 12, 1)), days.map { it.first })
        // A file with no time goes last.
        val undated = HerdrOutputs(listOf(item("x", tool("w", "Write", "file_path" to "/tmp/n", "content" to "1"))), null)
        assertEquals(listOf<LocalDate?>(LocalDate.of(2026, 12, 2), LocalDate.of(2026, 12, 1), null),
            HerdrOutputs.days(out.files + undated.files, ZoneOffset.UTC).map { it.first })
    }

    @Test fun routes() {
        val id = AgentDockRoutes.changes("/a/b|c.txt", "tool_1")
        assertEquals("/a/b|c.txt" to "tool_1", AgentDockRoutes.parseChanges(id))
        assertEquals("/x" to null, AgentDockRoutes.parseChanges(AgentDockRoutes.changes("/x", null)))
        assertEquals(AgentDockTab.Git, AgentDockTab.of("git"))
        assertNull(AgentDockTab.of("boards"))
    }

    // MARK: - The pane's computer

    /** A second computer: answers what the dock asks and keeps every call. */
    private class Computer : Backend {
        val calls = ArrayList<Pair<String, String>>()
        val bodies = ArrayList<JsonValue?>()
        override val displayName = "studio"
        override val isEncrypted = true

        override suspend fun request(method: String, path: String, headers: Map<String, String>, body: ByteArray?): HttpResponse {
            calls.add(method to path)
            bodies.add(body?.let { JsonValue.parse(it) })
            val route = path.substringBefore('?')
            val json = when {
                route == "/api/workspaces/resolve-path" ->
                    """{"id":"ws9","name":"alma","path":"/Users/me/alma","isTemporary":false,"isSession":false,"isWorktree":false,"threadCount":0}"""
                route.endsWith("/git/status") ->
                    """{"isGitRepo":true,"branch":"main","upstream":"origin/main","ahead":1,"behind":0,"staged":[{"path":"a.kt","status":"modified"}],"unstaged":[{"path":"b.kt","status":"untracked"}],"conflicted":[]}"""
                route.endsWith("/git/log") -> """{"commits":[{"hash":"abcdef123","shortHash":"abcdef1","message":"Fix\n\nbody","author":"me","date":"2026-12-01T10:00:00Z"}]}"""
                route.endsWith("/git/generate-commit-message") -> """{"message":"Add the dock"}"""
                route == "/api/terminal/sessions" -> """{"sessions":[]}"""
                route == "/api/terminal/create" -> """{"sessionId":"term1"}"""
                route == "/api/herdr/chat" -> """{"page":{"start":0,"end":1,"items":[{"id":"i1","kind":"assistant","text":"hi"}]}}"""
                else -> "{}"
            }
            return HttpResponse(200, mapOf("content-type" to "application/json"), json.toByteArray())
        }
        override suspend fun stream(method: String, path: String, headers: Map<String, String>, body: ByteArray?): Pair<RelayResponseHead, TunnelBody> =
            throw RelayError.NotConnected()
        override suspend fun socket(path: String): BackendSocket = throw RelayError.NotConnected()
        override suspend fun shutdown() {}
    }

    // X: flower55277: the folder was looked up on the computer itself.
    @Test fun aPaneOnAnotherMachineHasItsGitThere() = runBlocking {
        val mac = Computer()
        val m = AgentDockModel("hc:lab/t1", "/home/me/项目", mac, machine = "lab")
        m.resolve()
        assertEquals("machine~bGFiAC9ob21lL21lL-mhueebrg", m.workspaceId)
        assertFalse(m.workspaceMissing)
        m.refreshGit()
        assertEquals("main", m.status?.branch)
        assertEquals("/api/workspaces/${m.workspaceId}/git/status", mac.calls.first().second)
    }

    @Test fun everyCallGoesToThePanesComputer() {
        // New shells are named in the UI language, and a JVM has no app
        // assets to translate from.
        val was = java.util.Locale.getDefault()
        java.util.Locale.setDefault(java.util.Locale.US)
        try { callsGoToThePanesComputer() } finally { java.util.Locale.setDefault(was) }
    }

    private fun callsGoToThePanesComputer() = runBlocking {
        val mac = Computer()
        val m = AgentDockModel("p 1", "/Users/me/alma", mac)
        m.resolve()
        assertEquals("ws9", m.workspaceId)
        assertEquals("/Users/me/alma", mac.bodies[0]?.get("path")?.string)

        m.refreshGit()
        assertEquals("main", m.status?.branch)
        assertEquals(listOf("a.kt"), m.status?.staged?.map { it.path })
        assertEquals("Fix", m.commits.single().subject)
        assertTrue(m.canCommit.not()) // no message yet

        m.generateMessage()
        assertEquals("Add the dock", m.message)
        assertTrue(m.canCommit)
        assertTrue(m.commit())
        assertEquals("", m.message)

        m.stage(m.status!!.unstaged[0])
        m.loadTerminals()
        m.createTerminal()
        assertEquals("term1", m.activeTerminalId)

        m.loadHistory()
        assertEquals(listOf("i1"), m.items.map { it.id })
        assertTrue(m.historyLoaded)

        val paths = mac.calls.map { it.second }
        assertTrue(paths.contains("/api/workspaces/ws9/git/status"))
        assertTrue(paths.contains("/api/workspaces/ws9/git/commit"))
        assertTrue(paths.contains("/api/workspaces/ws9/git/stage"))
        // The shells are the desktop's own list for the chat, encoded.
        assertTrue(paths.toString(), paths.contains("/api/terminal/sessions?threadId=hd%3Alocal%3Ap%201"))
        val create = mac.bodies[mac.calls.indexOfFirst { it.second == "/api/terminal/create" }]!!
        assertEquals("hd:local:p 1", create["threadId"]?.string)
        assertEquals("ws9", create["workspaceId"]?.string)
        assertEquals("/Users/me/alma", create["cwd"]?.string)
        // The pane's own (unscoped) id.
        assertTrue(paths.toString(), paths.any { it.startsWith("/api/herdr/chat?pane=p%201&limit=400") })
        assertNull(m.failure)
    }

    @Test fun noFolderMeansNoWorkspace() = runBlocking {
        val mac = Computer()
        val m = AgentDockModel("p1", null, mac)
        m.resolve()
        assertTrue(m.resolved)
        assertTrue(m.workspaceMissing)
        m.refreshGit()
        assertTrue(mac.calls.isEmpty())
    }

    @Test fun stringsTranslated() {
        val t = L10n.Table().apply {
            for (f in listOf("zh-Hans.strings", "zh-Hans.android.strings")) load(File("src/main/assets/l10n/$f").readText())
        }
        for (s in listOf(
            "Files", "Changes", "Git", "Terminal", "Outputs", "Commit", "Commit message", "Stage changes to commit",
            "Generate commit message with AI", "Staged Changes", "Stage All", "Unstage All", "Discard Changes",
            "No uncommitted changes", "Not a git repository", "Push and Set Upstream", "Pull", "Push", "Fetch",
            "Main", "No files yet", "No changes yet", "Today", "Yesterday", "Earlier", "Couldn't do that",
        )) {
            assertNotNull("untranslated: $s", t.lookup(s))
        }
    }
}
