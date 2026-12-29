// REST calls behind the workspace panel. Paths are workspace-relative and
// percent-encoded one segment at a time, the way the desktop client does.

package me.yetone.alma.artifacts

import me.yetone.alma.chat.Workspace
import me.yetone.alma.networking.AlmaApi
import me.yetone.alma.networking.ApiError
import me.yetone.alma.networking.DownloadProgress
import me.yetone.alma.support.JsonValue
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext

/** `.urlPathAllowed` minus `/?#%`: unreserved plus the path sub-delims. */
private const val PATH_ALLOWED = "-._~!$&'()*+,;=:@"

fun AlmaApi.Companion.encodePath(relative: String): String =
    relative.split('/').filter { it.isNotEmpty() }.joinToString("/") { seg ->
        val sb = StringBuilder()
        for (b in seg.toByteArray(Charsets.UTF_8)) {
            val c = (b.toInt() and 0xFF)
            val ch = c.toChar()
            if (c < 0x80 && (ch.isLetterOrDigit() || PATH_ALLOWED.indexOf(ch) >= 0)) sb.append(ch)
            else sb.append('%').append(String.format("%02X", c))
        }
        sb.toString()
    }

suspend fun AlmaApi.workspace(id: String): Workspace {
    val r = check(backend.get("/api/workspaces/$id"))
    return Workspace.from(r.json) ?: throw ApiError(r.status, "Bad workspace payload")
}

suspend fun AlmaApi.workspaceFiles(id: String, showHidden: Boolean): List<FileNode> {
    val r = check(backend.get("/api/workspaces/$id/files?showHiddenFiles=$showHidden"))
    // A body that is not {files: [...]} is a failure, not an empty project:
    // reading it as [] showed "Empty folder" for a tree that never arrived.
    // Parsed and sorted off the main thread: a project's whole tree is
    // megabytes of JSON, and doing it on main froze the Files button.
    return withContext(Dispatchers.Default) {
        val list = r.json?.get("files")?.array ?: throw ApiError(r.status, "Bad file list payload (${r.body.size} bytes)")
        FileNode.sorted(list.mapNotNull { FileNode.from(it) })
    }
}

suspend fun AlmaApi.fileContent(workspaceId: String, path: String, maxBytes: Int = 400_000): FileContent {
    val r = check(backend.get("/api/workspaces/$workspaceId/files/${AlmaApi.encodePath(path)}?maxBytes=$maxBytes"))
    val j = r.json ?: throw ApiError(r.status, "Bad file payload")
    return FileContent.from(j)
}

/** [version] (the file's size and modification time, when known) lets the disk cache answer for a file that hasn't changed since. */
suspend fun AlmaApi.fileBytes(workspaceId: String, path: String, version: String? = null, onProgress: ((DownloadProgress) -> Unit)? = null): ByteArray =
    cachedBody("/api/workspaces/$workspaceId/files-binary/${AlmaApi.encodePath(path)}", version, onProgress)

/** A file outside any workspace, by its absolute path on the computer (a reply's link to an agent's output). */
suspend fun AlmaApi.absoluteFileContent(path: String, maxBytes: Int = 400_000): FileContent {
    val r = check(backend.get("/api/files-abs" + AlmaApi.query("path" to path, "maxBytes" to maxBytes.toString())))
    val j = r.json ?: throw ApiError(r.status, "Bad file payload")
    return FileContent.from(j)
}

suspend fun AlmaApi.absoluteFileBytes(path: String, onProgress: ((DownloadProgress) -> Unit)? = null): ByteArray =
    check(backend.get("/api/files-abs-binary" + AlmaApi.query("path" to path), onProgress)).body

/** [path] of workspace [workspaceId], or the computer's own file when [path] is absolute. */
suspend fun AlmaApi.anyFileBytes(workspaceId: String?, path: String, version: String? = null, onProgress: ((DownloadProgress) -> Unit)? = null): ByteArray =
    if (WorkspaceLinks.isAbsolute(path) || workspaceId == null) absoluteFileBytes(path, onProgress) else fileBytes(workspaceId, path, version, onProgress)

suspend fun AlmaApi.anyFileContent(workspaceId: String?, path: String): FileContent =
    if (WorkspaceLinks.isAbsolute(path) || workspaceId == null) absoluteFileContent(path) else fileContent(workspaceId, path)

suspend fun AlmaApi.threadFileWrites(threadId: String): List<FileWrite> {
    val r = check(backend.get("/api/threads/$threadId/file-writes"))
    // Whole-file contents and their line diffs, worked out off the main
    // thread so the Changes count doesn't diff every write during a frame.
    return withContext(Dispatchers.Default) {
        (r.json?.get("fileWrites")?.array ?: emptyList()).withIndex().mapNotNull { (i, j) -> FileWrite.from(j, i) }
            .onEach { it.counts }
    }
}

suspend fun AlmaApi.threadDiffStats(threadId: String): DiffStats {
    val r = check(backend.get("/api/threads/$threadId/diff-stats"))
    val j = r.json ?: throw ApiError(r.status, "Bad stats payload")
    return DiffStats.from(j)
}

// MARK: - Terminals (the Mac's PTYs for this thread; the phone mirrors them)

data class TerminalSessionInfo(
    val id: String,
    val name: String,
    val createdAt: String,
    /** The Mac's grid; the phone lays its emulator out to the same size. */
    val cols: Int,
    val rows: Int,
) {
    companion object {
        fun from(j: JsonValue): TerminalSessionInfo? {
            val id = j["id"]?.string ?: return null
            return TerminalSessionInfo(
                id = id,
                name = j["name"]?.string ?: "Terminal",
                createdAt = j["createdAt"]?.string ?: "",
                cols = maxOf(2, j["cols"]?.int ?: 80),
                rows = maxOf(1, j["rows"]?.int ?: 24),
            )
        }
    }
}

suspend fun AlmaApi.terminalSessions(threadId: String): List<TerminalSessionInfo> {
    // A herdr chat's shells live under "hd:local:<pane>", whose colons and
    // a pane id's own characters go encoded.
    val r = check(backend.get("/api/terminal/sessions" + AlmaApi.query("threadId" to threadId)))
    return (r.json?.get("sessions")?.array ?: emptyList()).mapNotNull { TerminalSessionInfo.from(it) }
}

/** Returns the new session's id. [cwd] starts the shell there rather than at the workspace's root. */
suspend fun AlmaApi.createTerminal(workspaceId: String, threadId: String, name: String, cwd: String? = null): String {
    val fields = mutableMapOf<String, JsonValue>(
        "workspaceId" to JsonValue.Str(workspaceId), "threadId" to JsonValue.Str(threadId), "name" to JsonValue.Str(name),
    )
    if (!cwd.isNullOrEmpty()) fields["cwd"] = JsonValue.Str(cwd)
    val body = JsonValue.Obj(fields)
    val r = check(backend.post("/api/terminal/create", body))
    return r.json?.get("sessionId")?.string ?: throw ApiError(r.status, "No session id")
}

/** Serves the workspace's folder on the computer (the desktop's "Open in
 *  built-in browser") and returns the page's address there, e.g.
 *  http://localhost:PORT/site/index.html, for the computer's browser. */
suspend fun AlmaApi.startStaticPreview(workspaceId: String, entryFile: String): String {
    val body = JsonValue.Obj(mutableMapOf("staticOnly" to JsonValue.Bool(true), "entryFile" to JsonValue.Str(entryFile)))
    val r = check(backend.post("/api/workspaces/$workspaceId/preview/start", body))
    return r.json?.get("url")?.string?.takeIf { it.isNotEmpty() }
        ?: throw ApiError(r.status, r.json?.get("lastError")?.string ?: "No preview address")
}

suspend fun AlmaApi.killTerminal(id: String) {
    check(backend.delete("/api/terminal/$id"))
}
