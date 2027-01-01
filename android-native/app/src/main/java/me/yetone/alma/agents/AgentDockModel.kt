// A herdr chat's dock on the phone: the desktop's right-hand panel for an
// agent pane (desktop-native/internal/app/hd_art.go) as one sheet. Files,
// the whole chat's Changes, the folder's git (Commit), shells in the
// folder (Terminal), and the files the chat made (Outputs).
//
// Every call goes to the computer the pane is on ([backend]), with the
// pane's own id: a second paired computer's agent answers from its own
// computer, never from the one on screen. Port of Agents/AgentDockModel.swift.

package me.yetone.alma.agents

import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import kotlinx.coroutines.CancellationException
import me.yetone.alma.artifacts.GitCommit
import me.yetone.alma.artifacts.GitFile
import me.yetone.alma.artifacts.GitStatus
import me.yetone.alma.artifacts.TerminalSessionInfo
import me.yetone.alma.artifacts.TerminalSource
import me.yetone.alma.artifacts.createTerminal
import me.yetone.alma.artifacts.gitCommit
import me.yetone.alma.artifacts.gitDiff
import me.yetone.alma.artifacts.gitDiscard
import me.yetone.alma.artifacts.gitFetch
import me.yetone.alma.artifacts.gitGenerateCommitMessage
import me.yetone.alma.artifacts.gitLog
import me.yetone.alma.artifacts.gitPull
import me.yetone.alma.artifacts.gitPush
import me.yetone.alma.artifacts.gitStage
import me.yetone.alma.artifacts.gitStageAll
import me.yetone.alma.artifacts.gitStatus
import me.yetone.alma.artifacts.gitUnstage
import me.yetone.alma.artifacts.gitUnstageAll
import me.yetone.alma.artifacts.killTerminal
import me.yetone.alma.artifacts.resolveWorkspace
import me.yetone.alma.artifacts.terminalSessions
import me.yetone.alma.chat.Workspace
import me.yetone.alma.networking.AlmaApi
import me.yetone.alma.networking.ApiError
import me.yetone.alma.networking.Backend
import me.yetone.alma.networking.isLinkDrop
import me.yetone.alma.support.L10n
import java.time.Instant
import java.time.LocalDate
import java.time.ZoneId

object AgentDockPaths {
    /** The terminal list a pane's shells live under, the desktop's own
     *  (artHdOwner: "hd:" + host + ":" + pane). The computer the pane is on
     *  is "local" to itself, so a shell opened on the phone is the one its
     *  desktop shows for the chat, and the other way round. */
    fun terminalThread(pane: String): String = "hd:local:$pane"

    private val winDriveRe = Regex("^[A-Za-z]:[\\\\/]")

    fun isAbsolute(p: String): Boolean =
        p.startsWith("/") || p.startsWith("~/") || winDriveRe.containsMatchIn(p)

    /** `p` as a path on the computer: absolute as it is, `~/…` in the home
     *  the folder sits in, any other against the chat's folder. */
    fun resolve(p: String, cwd: String?): String {
        if (p.startsWith("~/")) home(cwd)?.let { return it + p.substring(1) }
        if (p.isEmpty() || isAbsolute(p)) return p
        if (cwd.isNullOrEmpty()) return p
        var rel = p
        while (rel.startsWith("./")) rel = rel.substring(2)
        return (if (cwd.endsWith("/")) cwd else "$cwd/") + rel
    }

    /** The home folder a chat's folder sits in (`/Users/me`, `/home/me`),
     *  so `~/alma/out/a.png` an agent sent reads as inside `/Users/me/alma`. */
    fun home(cwd: String?): String? {
        val parts = cwd?.split('/') ?: return null
        if (parts.size < 3 || parts[0].isNotEmpty() || (parts[1] != "Users" && parts[1] != "home") || parts[2].isEmpty()) return null
        return "/${parts[1]}/${parts[2]}"
    }

    /** `p` relative to `root` when inside it ("" for root itself), else `p`. */
    fun relative(p: String, root: String?): String {
        if (root.isNullOrEmpty()) return p
        val r = root.removeSuffix("/")
        if (p == r) return ""
        if (p.startsWith("$r/")) return p.substring(r.length + 1)
        return p
    }

    /** Whether `p` (already resolved) is inside `root`. */
    fun isInside(p: String, root: String?): Boolean = !root.isNullOrEmpty() && relative(p, root) != p

    fun parent(p: String): String = if (p.contains('/')) p.substringBeforeLast('/').ifEmpty { "/" } else ""
}

/** The chat's transcript for the dock: every page the computer has, with
 *  what the live chat holds laid over it (a call that finished since, the
 *  newest turns). */
object AgentDockTranscript {
    fun merge(full: List<HerdrChatItem>, live: List<HerdrChatItem>): List<HerdrChatItem> {
        if (full.isEmpty()) return live
        if (live.isEmpty()) return full
        val newer = LinkedHashMap<String, HerdrChatItem>()
        for (it in live) newer[it.id] = it
        val out = ArrayList<HerdrChatItem>(full.size + live.size)
        for (it in full) out.add(newer.remove(it.id) ?: it)
        for (it in live) if (newer.containsKey(it.id)) out.add(it)
        return out
    }
}

/** The files a chat made: what its calls wrote or edited and what it sent
 *  with `alma send`, newest first, each once; and its subagents, newest
 *  first. desktop-native/internal/app/out_panel.go (hdcCollect). */
class HerdrOutputs(items: List<HerdrChatItem>, cwd: String?) {
    class File(
        /** On the computer, resolved against the chat's folder. */
        val path: String,
    ) {
        var at: Instant? = null
        var added = 0
        var removed = 0
        /** Sent with `alma send` (served by /api/herdr/sent). */
        var sent = false
        /** Written or edited by a call (its diffs are in Changes). */
        var changed = false
        val name: String get() = HerdrSent.name(path)
    }

    class Subagent(val tool: HerdrToolCall, val title: String, val kind: String?, val at: Instant?) {
        val id: String get() = tool.id
        val running: Boolean get() = !tool.done
        val failed: Boolean get() = tool.isError
    }

    val files: List<File>
    val subagents: List<Subagent>

    init {
        val made = ArrayList<File>()
        val subs = ArrayList<Subagent>()
        val at = HashMap<String, Int>()
        fun slot(raw: String): File {
            val key = AgentDockPaths.resolve(raw, cwd)
            at[key]?.let { return made[it] }
            made.add(File(key))
            at[key] = made.size - 1
            return made.last()
        }
        for (item in items) {
            val tool = item.tool
            if (item.kind != HerdrChatItem.Kind.Tool || tool == null) continue
            for (path in HerdrSent.files(tool)) {
                val f = slot(path)
                f.sent = true
                if (f.at == null) f.at = item.time
            }
            if (isSubagent(tool)) {
                val title = tool.string("description") ?: tool.summary?.takeIf { it.isNotEmpty() } ?: L10n.tr("Subagent")
                subs.add(Subagent(tool, title, tool.string("subagent_type"), item.time))
                continue
            }
            for (file in AgentTurnChanges(listOf(tool)).files) {
                val f = slot(file.path)
                f.added += file.added
                f.removed += file.removed
                f.changed = true
                // A later call moves the file up.
                item.time?.let { f.at = it }
            }
        }
        // Newest first; the order made breaks ties (the later one first).
        files = made.withIndex().sortedWith { a, b ->
            val ta = a.value.at ?: Instant.MIN
            val tb = b.value.at ?: Instant.MIN
            if (ta != tb) tb.compareTo(ta) else b.index.compareTo(a.index)
        }.map { it.value }
        subagents = subs.reversed()
    }

    companion object {
        fun isSubagent(tool: HerdrToolCall): Boolean = tool.name == "Agent" || tool.name == "Task"

        /** The files by the day they were last touched, newest day first;
         *  files with no time go last, under null. */
        fun days(files: List<File>, zone: ZoneId = ZoneId.systemDefault()): List<Pair<LocalDate?, List<File>>> {
            val out = ArrayList<Pair<LocalDate?, MutableList<File>>>()
            for (f in files) {
                val day = f.at?.atZone(zone)?.toLocalDate()
                val i = out.indexOfFirst { it.first == day }
                if (i >= 0) out[i].second.add(f) else out.add(day to mutableListOf(f))
            }
            return out.sortedWith { a, b ->
                val da = a.first ?: LocalDate.MIN
                val db = b.first ?: LocalDate.MIN
                db.compareTo(da)
            }
        }
    }
}

class AgentDockModel(
    val paneID: String,
    /** The pane's folder on its computer. */
    val cwd: String?,
    val backend: Backend,
    /** The live chat, laid over the transcript read here. */
    private val chat: AgentChatModel? = null,
    /** The other machine (`hc machine`) the pane runs on, null for the
     *  computer itself. The computer runs git there; it has no shell there. */
    machine: String? = null,
) : TerminalSource {
    val machine = machine?.ifEmpty { null }
    private val client = AlmaApi(backend)
    override val api: AlmaApi get() = client
    // Built on first use: it reads the hidden-files setting from Defaults.
    val files by lazy { AgentFilesModel(paneID, backend) }

    // MARK: - Workspace

    /** The folder's workspace on the computer (its git top level), which
     *  Commit and Terminal work in. */
    var workspace by mutableStateOf<Workspace?>(null); private set
    var resolved by mutableStateOf(false); private set
    override var workspaceMissing by mutableStateOf(false); private set
    override val workspaceId: String? get() = workspace?.id

    suspend fun resolve() {
        if (resolved && workspace != null) return
        if (cwd.isNullOrEmpty()) {
            workspaceMissing = true
            resolved = true
            return
        }
        machine?.let {
            workspace = Workspace.onMachine(it, cwd)
            resolved = true
            return
        }
        try {
            workspace = client.resolveWorkspace(cwd)
            workspaceMissing = false
        } catch (e: CancellationException) {
            throw e
        } catch (_: Throwable) {
            workspaceMissing = true
        }
        resolved = true
    }

    // MARK: - Transcript

    var history by mutableStateOf<List<HerdrChatItem>>(emptyList()); private set
    var historyLoaded by mutableStateOf(false); private set

    /** The whole chat: every page the computer keeps, then what the live
     *  chat has on top. */
    val items: List<HerdrChatItem> get() = AgentDockTranscript.merge(history, chat?.items ?: emptyList())

    suspend fun loadHistory() {
        val pages = ArrayList<List<HerdrChatItem>>()
        var before: Long? = null
        for (i in 0 until MAX_PAGES) {
            var path = "/api/herdr/chat?pane=${queryEncode(paneID)}&limit=$PAGE_SIZE"
            if (before != null) path += "&before=$before"
            val r = try { backend.get(path) } catch (e: CancellationException) { throw e } catch (_: Throwable) { null }
            val page = HerdrChatPage.from(r?.json?.get("page")) ?: break
            pages.add(0, page.items)
            if (page.start <= 0 || page.items.isEmpty()) break
            before = page.start
        }
        if (pages.isNotEmpty() || history.isEmpty()) history = pages.flatten()
        historyLoaded = true
    }

    // Worked out again only when the calls they come from change.
    private var changesMemo: Pair<String, AgentTurnChanges>? = null
    private var outputsMemo: Pair<String, HerdrOutputs>? = null

    fun changes(items: List<HerdrChatItem>): AgentTurnChanges {
        val tools = items.mapNotNull { it.tool }.filter { AgentTurnChanges.counts(it) }
        val key = tools.joinToString("|") { it.id }
        changesMemo?.let { if (it.first == key) return it.second }
        return AgentTurnChanges(tools).also { changesMemo = key to it }
    }

    fun outputs(items: List<HerdrChatItem>): HerdrOutputs {
        val key = items.mapNotNull { it.tool }.joinToString("|") { "${it.id}:${if (it.done) 1 else 0}${if (it.isError) 1 else 0}" }
        outputsMemo?.let { if (it.first == key) return it.second }
        return HerdrOutputs(items, cwd).also { outputsMemo = key to it }
    }

    // MARK: - Outputs

    /** The subagent (its call's id) whose outputs Outputs shows; null, the main chat's. */
    var pickedSubagent by mutableStateOf<String?>(null); private set
    /** That subagent's own transcript, read from its computer. */
    var subagent by mutableStateOf<AgentSubagentModel?>(null); private set

    fun pick(toolID: String?) {
        if (toolID == pickedSubagent) return
        pickedSubagent = toolID
        subagent = toolID?.let { AgentSubagentModel(paneID, it) }
    }

    // MARK: - Git

    var status by mutableStateOf<GitStatus?>(null); private set
    var statusError by mutableStateOf<String?>(null); private set
    var commits by mutableStateOf<List<GitCommit>>(emptyList()); private set
    var message by mutableStateOf("")
    /** What is under way: file ids, and "commit", "generate", "push",
     *  "pull", "fetch", "all". */
    var busy by mutableStateOf<Set<String>>(emptySet()); private set
    /** The last thing that failed, for an alert. */
    var failure by mutableStateOf<String?>(null)

    suspend fun refreshGit() {
        val ws = workspaceId ?: return
        try {
            val s = client.gitStatus(ws)
            if (s != status) status = s
            statusError = null
            if (s.isRepo) {
                val log = try { client.gitLog(ws, 10) } catch (e: CancellationException) { throw e } catch (_: Throwable) { null }
                if (log != null && log != commits) commits = log
            }
        } catch (e: CancellationException) {
            throw e
        } catch (e: Throwable) {
            if (e.isLinkDrop) return
            if (status != null) return
            statusError = if (machine != null && (e as? ApiError)?.status == 404) {
                // An Alma from before it ran git on other machines.
                L10n.tr("Update Alma on the computer that connects to $machine to see its git here.")
            } else {
                e.message ?: e.toString()
            }
        }
    }

    /** Runs [op] with [key] marked busy, then reads the status again. */
    private suspend fun run(key: String, op: suspend (AlmaApi, String) -> Unit) {
        val ws = workspaceId ?: return
        if (key in busy) return
        busy = busy + key
        try {
            op(client, ws)
        } catch (e: CancellationException) {
            busy = busy - key
            throw e
        } catch (e: Throwable) {
            failure = e.message ?: e.toString()
        }
        busy = busy - key
        refreshGit()
    }

    suspend fun stage(f: GitFile) = run(f.id) { a, ws -> a.gitStage(ws, listOf(f.path)) }
    suspend fun unstage(f: GitFile) = run(f.id) { a, ws -> a.gitUnstage(ws, listOf(f.path)) }
    suspend fun discard(f: GitFile) = run(f.id) { a, ws -> a.gitDiscard(ws, listOf(f.path)) }
    suspend fun stageAll() = run("all") { a, ws -> a.gitStageAll(ws) }
    suspend fun unstageAll() = run("all") { a, ws -> a.gitUnstageAll(ws) }
    suspend fun pull() = run("pull") { a, ws -> a.gitPull(ws) }
    suspend fun fetch() = run("fetch") { a, ws -> a.gitFetch(ws) }

    suspend fun push() {
        val upstream = status?.upstream == null
        run("push") { a, ws -> a.gitPush(ws, upstream) }
    }

    val canCommit: Boolean
        get() = status?.staged?.isNotEmpty() == true && message.isNotBlank() && "commit" !in busy

    /** Commits what is staged; true when it went in. */
    suspend fun commit(): Boolean {
        if (!canCommit) return false
        val msg = message.trim()
        var ok = false
        run("commit") { a, ws ->
            a.gitCommit(ws, msg)
            ok = true
        }
        if (ok) message = ""
        return ok
    }

    suspend fun generateMessage() = run("generate") { a, ws ->
        val text = a.gitGenerateCommitMessage(ws)
        if (text.isNotEmpty()) message = text
    }

    suspend fun diff(f: GitFile): String {
        val ws = workspaceId ?: return ""
        return client.gitDiff(ws, f.path, f.staged)
    }

    // MARK: - Terminals

    override var terminals by mutableStateOf<List<TerminalSessionInfo>>(emptyList()); private set
    override var terminalsLoaded by mutableStateOf(false); private set
    override var activeTerminalId by mutableStateOf<String?>(null)
    override val activeTerminal: TerminalSessionInfo?
        get() = terminals.firstOrNull { it.id == activeTerminalId } ?: terminals.lastOrNull()

    val terminalThread: String get() = AgentDockPaths.terminalThread(paneID)

    override suspend fun loadTerminals() {
        if (workspaceId == null) { terminalsLoaded = true; return }
        val list = try { client.terminalSessions(terminalThread) } catch (e: CancellationException) { throw e } catch (_: Throwable) { null }
        if (list != null) {
            terminals = list
            if (activeTerminalId == null || list.none { it.id == activeTerminalId }) activeTerminalId = list.lastOrNull()?.id
        }
        terminalsLoaded = true
    }

    /** A shell in the pane's folder, listed under the chat on the desktop too. */
    override suspend fun createTerminal() {
        val ws = workspaceId ?: return
        val name = L10n.tr("Terminal ${terminals.size + 1}")
        try {
            val id = client.createTerminal(ws, terminalThread, name, cwd)
            loadTerminals()
            // A list read before the new one was filed still shows it.
            if (terminals.none { it.id == id }) terminals = terminals + TerminalSessionInfo(id, name, "", 80, 24)
            activeTerminalId = id
        } catch (e: CancellationException) {
            throw e
        } catch (e: Throwable) {
            failure = e.message ?: e.toString()
        }
    }

    override suspend fun closeTerminal(id: String) {
        try { client.killTerminal(id) } catch (e: CancellationException) { throw e } catch (_: Throwable) {}
        terminals = terminals.filter { it.id != id }
        if (activeTerminalId == id) activeTerminalId = terminals.lastOrNull()?.id
    }

    companion object {
        /** Pages read back from the newest; past [MAX_PAGES] the oldest stay out. */
        const val PAGE_SIZE = 400
        const val MAX_PAGES = 20
    }
}
