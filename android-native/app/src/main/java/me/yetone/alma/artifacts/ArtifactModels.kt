// Wire models for the workspace panel: the file tree, one file's content,
// and the writes an agent made during a thread.

package me.yetone.alma.artifacts

import java.text.Collator
import java.time.Instant
import me.yetone.alma.chat.ChatThread
import me.yetone.alma.support.Iso
import me.yetone.alma.support.JsonValue

data class FileNode(
    val name: String,
    /** Relative to the workspace root, forward slashes. */
    val path: String,
    val isDirectory: Boolean,
    val size: Int?,
    val modifiedAt: Instant?,
    val children: List<FileNode>,
) {
    val id: String get() = path

    companion object {
        /**
         * A Windows Alma sends `src\app\main.ts`: [find] steps into a folder
         * on "/", so a folder two levels down was never found and showed as
         * empty (X: @LinChristi58144; iOS since 772b9f6d3).
         */
        fun slashed(path: String): String = path.replace('\\', '/')

        fun from(json: JsonValue): FileNode? {
            val name = json["name"]?.string ?: return null
            val path = json["path"]?.string ?: return null
            return FileNode(
                name = name,
                path = slashed(path),
                isDirectory = json["type"]?.string == "directory",
                size = json["size"]?.int,
                modifiedAt = Iso.parse(json["modifiedAt"]?.string),
                children = sorted((json["children"]?.array ?: emptyList()).mapNotNull { from(it) }),
            )
        }

        /** Folders first, then Finder-style name order. */
        fun sorted(nodes: List<FileNode>): List<FileNode> =
            nodes.sortedWith { a, b ->
                if (a.isDirectory != b.isDirectory) (if (a.isDirectory) -1 else 1)
                else localizedStandardCompare(a.name, b.name)
            }

        /** Depth-first lookup by relative path. */
        fun find(path: String, nodes: List<FileNode>): FileNode? {
            for (n in nodes) {
                if (n.path == path) return n
                if (n.isDirectory && path.startsWith(n.path + "/")) find(path, n.children)?.let { return it }
            }
            return null
        }
    }
}

// Reuse one Collator per thread to avoid allocating one per character comparison.
private val fileNameCollator = ThreadLocal.withInitial {
    Collator.getInstance().apply { strength = Collator.SECONDARY }
}

/** Finder's order (`localizedStandardCompare`): case-insensitive, with runs
 *  of digits compared by value. */
internal fun localizedStandardCompare(a: String, b: String): Int {
    val collator = fileNameCollator.get()
    var i = 0
    var j = 0
    while (i < a.length && j < b.length) {
        val ca = a[i]
        val cb = b[j]
        if (ca.isDigit() && cb.isDigit()) {
            var ie = i
            while (ie < a.length && a[ie].isDigit()) ie++
            var je = j
            while (je < b.length && b[je].isDigit()) je++
            val na = a.substring(i, ie).trimStart('0')
            val nb = b.substring(j, je).trimStart('0')
            if (na.length != nb.length) return na.length - nb.length
            val c = na.compareTo(nb)
            if (c != 0) return c
            i = ie
            j = je
        } else {
            val c = collator.compare(ca.toString(), cb.toString())
            if (c != 0) return c
            i++
            j++
        }
    }
    return (a.length - i) - (b.length - j)
}

data class FileContent(
    var content: String,
    var language: String,
    var size: Int,
    var tooLarge: Boolean,
    var truncated: Boolean,
) {
    companion object {
        fun from(json: JsonValue): FileContent {
            val content = json["content"]?.string ?: ""
            return FileContent(
                content = content,
                language = json["language"]?.string ?: "",
                size = json["size"]?.int ?: content.toByteArray(Charsets.UTF_8).size,
                tooLarge = json["tooLarge"]?.bool ?: false,
                truncated = json["truncated"]?.bool ?: false,
            )
        }
    }
}

/** One Write or Edit the agent made, from GET /api/threads/:id/file-writes. */
data class FileWrite(
    val id: String,
    /** Absolute path on the Mac. */
    val filePath: String,
    val kind: Kind,
    val timestamp: Instant,
) {
    sealed class Kind {
        data class Write(val content: String, val previous: String?) : Kind()
        data class Edit(val old: String, val new: String, val replaceAll: Boolean) : Kind()
    }

    val isEdit: Boolean get() = kind is Kind.Edit

    /** Lines added / removed by this one change; diffed once, not on every
     *  look at the change list (it is regrouped on each recomposition). */
    val counts: LineDiff.Counts by lazy {
        when (val k = kind) {
            is Kind.Write -> k.previous?.let { LineDiff.counts(it, k.content) } ?: LineDiff.Counts(LineDiff.lines(k.content).size, 0)
            is Kind.Edit -> LineDiff.counts(k.old, k.new)
        }
    }

    companion object {
        fun from(json: JsonValue, index: Int): FileWrite? {
            val p = json["filePath"]?.string ?: return null
            val type = json["type"]?.string ?: return null
            val kind = when (type) {
                "write" -> Kind.Write(json["content"]?.string ?: "", json["previousContent"]?.string)
                "edit" -> Kind.Edit(json["oldString"]?.string ?: "", json["newString"]?.string ?: "", json["replaceAll"]?.bool ?: false)
                else -> return null
            }
            return FileWrite(
                id = (json["toolCallId"]?.string ?: "") + "#$index",
                filePath = p,
                kind = kind,
                timestamp = Iso.parse(json["timestamp"]?.string) ?: Instant.now(),
            )
        }
    }
}

data class DiffStats(
    var additions: Int,
    var deletions: Int,
    var filesChanged: Int,
) {
    companion object {
        fun from(json: JsonValue) = DiffStats(
            additions = json["additions"]?.int ?: 0,
            deletions = json["deletions"]?.int ?: 0,
            filesChanged = json["filesChanged"]?.int ?: 0,
        )
    }
}

/** Every change to one path, oldest first. */
class FileChangeGroup(
    val filePath: String,
    /** Path inside the workspace when the file lives there, else null. */
    val relativePath: String?,
    val writes: List<FileWrite>,
    val added: Int,
    val removed: Int,
) {
    val id: String get() = filePath
    val name: String get() = filePath.substringAfterLast('/')
    /** Folder shown under the name: relative when possible, else the
     *  absolute folder. */
    val folder: String
        get() {
            val p = relativePath ?: filePath
            val trimmed = p.trimEnd('/')
            val slash = trimmed.lastIndexOf('/')
            return when {
                slash < 0 -> ""
                slash == 0 -> "/"
                else -> trimmed.substring(0, slash)
            }
        }
    val lastChangedAt: Instant get() = writes.lastOrNull()?.timestamp ?: Instant.now()

    override fun equals(other: Any?): Boolean =
        other is FileChangeGroup && filePath == other.filePath && writes.map { it.id } == other.writes.map { it.id }

    override fun hashCode(): Int = 31 * filePath.hashCode() + writes.size

    companion object {
        fun group(writes: List<FileWrite>, workspacePath: String?): List<FileChangeGroup> {
            val order = ArrayList<String>()
            val byPath = LinkedHashMap<String, MutableList<FileWrite>>()
            for (w in writes) {
                if (byPath[w.filePath] == null) order.add(w.filePath)
                byPath.getOrPut(w.filePath) { mutableListOf() }.add(w)
            }
            val root = workspacePath?.let { if (it.endsWith("/")) it else "$it/" }
            return order.map { p ->
                val ws = byPath[p] ?: emptyList<FileWrite>()
                val rel = root?.let { if (p.startsWith(it)) p.drop(it.length) else null }
                var added = 0
                var removed = 0
                for (w in ws) { val n = w.counts; added += n.added; removed += n.removed }
                FileChangeGroup(p, rel, ws, added, removed)
            }
                // Most recently touched first, like the desktop Changes list.
                .sortedByDescending { it.lastChangedAt }
        }
    }
}

/** Where the workspace navigation stack can go. */
sealed class WorkspaceRoute {
    data class Folder(val path: String) : WorkspaceRoute()
    data class File(val path: String) : WorkspaceRoute()
    data class Changes(val path: String) : WorkspaceRoute()
}

/** Icons and grouping by file name, shared by the tree and the change list. */
enum class FileKind {
    Folder, Code, Markdown, Image, Data, Style, Text, Other;

    val symbol: String
        get() = when (this) {
            Folder -> "folder.fill"
            Code -> "chevron.left.forwardslash.chevron.right"
            Markdown -> "text.alignleft"
            Image -> "photo"
            Data -> "curlybraces"
            Style -> "paintbrush"
            Text -> "doc.text"
            Other -> "doc"
        }

    companion object {
        val imageExtensions = setOf("png", "jpg", "jpeg", "gif", "webp", "heic", "heif", "bmp", "tiff", "tif")
        val codeExtensions = setOf("swift", "ts", "tsx", "js", "jsx", "mjs", "cjs", "py", "rb", "go", "rs", "java", "kt", "c", "cc", "cpp", "h", "hpp", "m", "mm", "cs", "php", "sh", "zsh", "bash", "fish", "lua", "sql", "html", "vue", "svelte", "dart", "scala", "ex", "exs", "zig")
        val dataExtensions = setOf("json", "yaml", "yml", "toml", "xml", "plist", "csv", "lock", "env", "ini", "cfg")

        /** `NSString.pathExtension`: after the last dot of the last component,
         *  empty for none or a leading-dot-only name. */
        fun pathExtension(name: String): String {
            val last = name.substringAfterLast('/')
            val dot = last.lastIndexOf('.')
            return if (dot <= 0) "" else last.substring(dot + 1)
        }

        fun of(name: String, isDirectory: Boolean): FileKind {
            if (isDirectory) return Folder
            val ext = pathExtension(name).lowercase()
            if (ext in imageExtensions || ext == "svg") return Image
            if (ext == "md" || ext == "markdown" || ext == "mdx") return Markdown
            if (ext in codeExtensions) return Code
            if (ext in dataExtensions) return Data
            if (ext == "css" || ext == "scss" || ext == "less") return Style
            if (ext == "txt" || ext == "log" || ext.isEmpty()) return Text
            return Other
        }

        fun isImage(name: String): Boolean = pathExtension(name).lowercase() in imageExtensions
        fun isMarkdown(name: String): Boolean = of(name, false) == Markdown
        fun isHTML(name: String): Boolean = pathExtension(name).lowercase().let { it == "html" || it == "htm" }
        fun isSVG(name: String): Boolean = pathExtension(name).lowercase() == "svg"
        /** Files shown as a page (WebView), with their source one tap away. */
        fun isPage(name: String): Boolean = isHTML(name) || isSVG(name)

        /** Binary documents the phone renders natively (PdfRenderer / a viewer app). */
        val documentExtensions = setOf("pdf", "doc", "docx", "xls", "xlsx", "ppt", "pptx", "key", "pages", "numbers", "rtf")
        fun isDocument(name: String): Boolean = pathExtension(name).lowercase() in documentExtensions
        fun isPDF(name: String): Boolean = pathExtension(name).lowercase() == "pdf"

        /** Archives, packages and other bytes with no text in them: fetched
         *  whole and handed on (Open / Share) like a document. Read through
         *  the text endpoint, a zip came back decoded as UTF-8 and the shared
         *  copy was empty or broken (Discord: jym). */
        val binaryExtensions = setOf(
            "zip", "tar", "gz", "tgz", "bz2", "xz", "zst", "7z", "rar", "jar", "war",
            "apk", "aab", "ipa", "dmg", "pkg", "exe", "msi", "deb", "rpm", "iso", "img",
            "bin", "dat", "wasm", "so", "dylib", "dll", "o", "a", "class", "pyc",
            "sqlite", "sqlite3", "db", "parquet", "npy", "npz", "pt", "onnx", "safetensors",
            "ttf", "otf", "woff", "woff2", "epub", "mp4", "m4v", "mov", "mp3", "m4a", "wav",
            "aac", "aif", "aiff", "caf", "flac", "ogg", "opus", "webm", "mkv", "avi", "psd", "sketch", "fig",
        )
        fun isBinary(name: String): Boolean = pathExtension(name).lowercase() in binaryExtensions
        /** A file the text endpoint read that is not text: a NUL never
         *  appears in a text file, and every zip or executable has one. */
        fun looksBinary(text: String): Boolean = text.indexOf('\u0000') >= 0
    }
}

/** The workspace the desktop artifact sidebar would show for this thread. */
val ChatThread.artifactWorkspace: String?
    get() {
        val a = artifactWorkspaceId
        if (enableArtifacts && !a.isNullOrEmpty()) return a
        return workspaceId
    }

/**
 * Links in a reply that name a file on the computer rather than a web page,
 * resolved the way the desktop's chat resolves them (ts_fileref.go):
 * a workspace-relative path as written, else the one file in the tree it
 * is the tail of (an agent linking `report.html` for `out/report.html`),
 * else the same ignoring case; a `:12` / `:12:3` line suffix and a `#L12`
 * fragment dropped; an absolute path outside the workspace opened as the
 * computer's own file. A link resolved only by its spelling answered "File
 * not found" on the phone while the desktop opened it (Discord: Lifesign).
 */
object WorkspaceLinks {
    private val scheme = Regex("^[A-Za-z][A-Za-z0-9+.-]*:")
    private val lineSuffix = Regex(":(\\d+)(?::\\d+)?$")
    private val drive = Regex("^[A-Za-z]:/")
    private val ext = Regex("\\.[A-Za-z][A-Za-z0-9]{0,7}$")
    private val nonFilename = Regex("[<>\"|?*`]")

    /** True for a path the computer reads as is (`/…`, `C:/…`), not one under the workspace. */
    fun isAbsolute(path: String): Boolean = path.startsWith("/") || drive.containsMatchIn(path)

    /** The link's path: decoded, its scheme, query, fragment and line suffix gone; null for a web link. */
    private fun cleaned(link: String): String? {
        var p = link.trim()
        if (p.isEmpty() || p.startsWith("#") || p.length > 2048) return null
        if (p.startsWith("file://", ignoreCase = true)) {
            p = p.substring(7)
            val slash = p.indexOf('/')
            if (slash > 0) p = p.substring(slash) // file://host/path
            if (p.length > 3 && p[0] == '/' && p[2] == ':') p = p.substring(1) // file:///C:/x
        } else if (scheme.containsMatchIn(p) && !drive.containsMatchIn(p.replace('\\', '/'))) {
            // A drive letter is a path; `src/a.ts:12` has no scheme either.
            // `notes.md:12` looks like a scheme; `tel:123` does too, and has no extension.
            val m = lineSuffix.find(p) ?: return null
            if (p.contains("://") || !ext.containsMatchIn(p.substring(0, m.range.first))) return null
        }
        p = p.substringBefore('#').substringBefore('?')
        p = runCatching { java.net.URLDecoder.decode(p.replace("+", "%2B"), "UTF-8") }.getOrDefault(p)
        p = p.replace('\\', '/')
        lineSuffix.find(p)?.let { p = p.substring(0, it.range.first) }
        return p.ifEmpty { null }
    }

    /** A workspace-relative path with no `.`/`..` steps, or null. */
    private fun relative(p0: String): String? {
        var p = p0
        while (p.startsWith("./")) p = p.substring(2)
        p = p.trimEnd('/')
        if (p.isEmpty() || p.split('/').any { it == ".." || it == "." || it.isEmpty() }) return null
        return p
    }

    /** The workspace-relative path a link names as written, or null for a web link or anything outside it. */
    fun relativePath(link: String, workspacePath: String?): String? {
        var p = cleaned(link) ?: return null
        if (isAbsolute(p)) {
            val root = workspacePath?.replace('\\', '/')?.trimEnd('/')?.takeIf { it.isNotEmpty() } ?: return null
            if (!p.startsWith("$root/")) return null
            p = p.substring(root.length + 1)
        }
        return relative(p)
    }

    /**
     * What a tap on [link] opens: a workspace-relative path (matched against
     * [tree], the workspace's file paths, when it is known) or an absolute
     * path for a file outside the workspace; null for a web link.
     */
    fun resolve(link: String, workspacePath: String?, tree: List<String>?): String? {
        val p = cleaned(link) ?: return null
        if (isAbsolute(p)) {
            relativePath(link, workspacePath)?.let { return it }
            // Outside the workspace (or its root not known yet): the computer's own file.
            if (p.length > 512 || nonFilename.containsMatchIn(p) || !ext.containsMatchIn(p.substringAfterLast('/').trim())) return null
            if (p.split('/').any { it == ".." }) return null
            return p
        }
        val rel = relative(p) ?: return null
        return tree?.let { match(rel, it) } ?: rel
    }

    /** [rel] in [tree]: exact, else the one path it is the tail of, else the same ignoring case and normalisation. */
    fun match(rel: String, tree: List<String>): String? {
        if (rel in tree) return rel
        fun fold(s: String) = java.text.Normalizer.normalize(s, java.text.Normalizer.Form.NFC).lowercase()
        fun unique(folded: Boolean): String? {
            val suffix = "/" + if (folded) fold(rel) else rel
            var found: String? = null
            for (p in tree) {
                val q = if (folded) "/" + fold(p) else "/$p"
                if (q.endsWith(suffix)) {
                    if (found != null) return null // ambiguous
                    found = p
                }
            }
            return found
        }
        return unique(false) ?: unique(true)
    }

    /** Every file's workspace-relative path, depth-first. */
    fun paths(nodes: List<FileNode>): List<String> {
        val out = ArrayList<String>()
        fun walk(ns: List<FileNode>) {
            for (n in ns) {
                if (!n.isDirectory) out.add(n.path.replace('\\', '/'))
                walk(n.children)
            }
        }
        walk(nodes)
        return out
    }
}
