// The files an agent's reply names by where they are. In a terminal a whole
// path is the only way to point at a file; on a page it is a line and a half
// nobody reads. So the words say the file's name with its icon, a tap opens
// it, and the file itself stands under the reply (ReplySheets.kt). The path
// is still what a copy of the reply gives. Source files keep their path:
// where they are is what is being said. Port of Chat/ReplyPaths.swift.

package me.yetone.alma.chat

import me.yetone.alma.agents.HerdrMedia
import me.yetone.alma.artifacts.FileKind
import me.yetone.alma.networking.AlmaApi

/**
 * [text]: the reply, its files' paths written as their names. [files]: the
 * files it hands over, in the order it names them. [pictures]: those whose
 * path has a space in it, which HerdrMedia.imagePaths can't tell the end of
 * in running words.
 */
internal data class ReplyPaths(val text: String, val files: List<String> = emptyList(), val pictures: List<String> = emptyList()) {
    companion object {
        /** [cwd]: the agent's folder. A document in it is one the agent works
         *  on, one outside it was made for the person. */
        fun read(text: String, cwd: String?): ReplyPaths {
            if ('/' !in text) return ReplyPaths(text)
            val key = cwd.orEmpty() to text
            synchronized(kept) { kept[key] }?.let { return it }
            val value = Reader(cwd).read(text)
            synchronized(kept) { kept[key] = value }
            return value
        }

        private val kept = object : LinkedHashMap<Pair<String, String>, ReplyPaths>(64, 0.75f, true) {
            override fun removeEldestEntry(eldest: MutableMap.MutableEntry<Pair<String, String>, ReplyPaths>?) = size > 256
        }

        // What a path is

        /** Whether [s] reads as a whole absolute path, whatever its name has
         *  in it: spaces, Chinese, brackets (hdcLoosePath). */
        fun loose(s: String): Boolean {
            if (s.length !in 3..1024 || s.toByteArray().size > 1024 || "://" in s || s.startsWith("//")) return false
            if (s.any { it in "\n`<>|*?\"" }) return false
            if (s.startsWith("/") || s.startsWith("~/")) return !s.endsWith("/")
            return s.startsWith("~\\") && !s.endsWith("\\")
        }

        /** The path a line is, when it is nothing else: perhaps a list item,
         *  perhaps ending in a full stop. */
        fun bare(line: String): String? {
            var t = line.trim()
            for (lead in listOf("- ", "* ", "+ ")) t = t.removePrefix(lead)
            t = t.trimEnd { it in " 。.,，:：;；" }
            // "/a/one.pdf and /a/two.pdf" are words with two paths in them.
            return t.takeIf { loose(it) && !rooted(it.drop(1)) && !nameEnd.containsMatchIn(it) }
        }

        /** Whether another path starts in [s]. */
        private fun rooted(s: String): Boolean {
            var space = false
            for (c in s) {
                if (space && (c == '/' || c == '~')) return true
                space = c.isWhitespace()
            }
            return false
        }

        private val handed = setOf(
            "pdf", "doc", "docx", "csv", "tsv", "xls", "xlsm", "xlsx", "ppt", "pptx", "ipynb",
            "zip", "gz", "tgz", "tar", "7z", "rar", "bz2", "xz",
            "mp4", "mov", "m4v", "webm", "mkv", "mp3", "m4a", "wav", "aac", "flac", "ogg", "opus",
            "dmg", "pkg", "apk", "aab", "ipa", "exe", "msi", "deb", "rpm", "appimage",
            "epub", "key", "pages", "numbers", "odt", "ods", "odp", "sketch", "fig", "psd", "ai", "eps",
        )
        private val written = setOf(
            "md", "mdx", "markdown", "mkd", "mdown", "txt", "rtf", "html", "htm", "json", "jsonc", "yaml", "yml", "toml", "xml",
        )
        private val drawn = setOf("png", "jpg", "jpeg", "gif", "webp", "heic", "bmp", "svg", "avif", "tiff", "tif")
        private val projects = setOf("package.json", "package-lock.json", "tsconfig.json", "jsconfig.json", "skill.md")

        fun kind(path: String): String {
            val name = base(path)
            val dot = name.lastIndexOf('.')
            return if (dot > 0) name.substring(dot + 1).lowercase() else ""
        }

        private fun parts(path: String): List<String> = path.split('/', '\\').filter { it.isNotEmpty() }

        fun base(path: String): String = parts(path).lastOrNull() ?: path

        /** Whether the file is handed to the person, not a source file the
         *  reply cites (hdcDeliverable). A picture is shown as one already. */
        fun deliverable(path: String, cwd: String?): Boolean {
            val kind = kind(path)
            if (kind in handed) return true
            if (kind !in written || base(path).lowercase() in projects) return false
            if (cwd.isNullOrEmpty()) return true
            return path != cwd && !path.startsWith(if (cwd.endsWith("/")) cwd else "$cwd/")
        }

        /** Whether the words call the file by its name. */
        private fun named(path: String): Boolean {
            if (!path.startsWith("/") && !path.startsWith("~")) return false // docs/plan.md is a place in the project
            return kind(path) in drawn || deliverable(path, null)
        }

        fun label(path: String): String {
            val name = base(path)
            if (name.substringBeforeLast('.').lowercase() !in setOf("readme", "index", "skill", "changelog", "main")) return name
            // Says nothing by itself.
            val folder = parts(path).let { it.getOrNull(it.size - 2) }
            return if (folder != null && folder != "~") "$folder/$name" else name
        }

        /** [path] as a link's address; FileViewer.linkPath is the way back. */
        fun address(path: String): String = buildString {
            append("file://")
            if (path.startsWith("~")) append('/')
            for (b in path.toByteArray()) {
                val c = (b.toInt() and 0xff).toChar()
                if (c in 'a'..'z' || c in 'A'..'Z' || c in '0'..'9' || c in "/-._~!$&'*+,=:@") append(c)
                else append('%').append("0123456789ABCDEF"[c.code shr 4]).append("0123456789ABCDEF"[c.code and 15])
            }
        }

        // Reading

        /** `\w` of any script: Android's says so by itself, a test's JVM doesn't. */
        private const val W = """\p{L}\p{M}\p{N}_"""

        /** A path written as code, one that may have a line at its end. */
        private val code = Regex("""^(~?[$W@.+-]*(?:/[$W@.+-]+)+|[$W@+-][$W@.+-]*\.[A-Za-z][A-Za-z0-9]{0,7})(?::(\d+)(?::(\d+))?)?$""")
        private val line = Regex(""":\d+(?::\d+)?$|#L\d+.*$""")
        private val placed = Regex("""(:\d+|#L\d+[^/]*)$""")

        /** Code, a Markdown link or picture, an <autolink>, a web address. */
        private val marks = Regex(
            """(`+)(?!`)([^\n]*?)(?<!`)\1(?!`)|(!?)\[((?:[^\[\]\n]++|\[[^\[\]\n]*+\])*+)\]\(\s*(?:<([^<>\n]+)>|((?:[^()<>\s]++|\([^()\s]*+\))++))(?:\s+"[^"]*")?\s*\)|<[^>\n]+>|[A-Za-z][A-Za-z0-9+.-]*://\S+""",
        )
        private val quoted = Regex(""""((?:~?/|~\\)[^"\n<>|*?`]+)"""")
        private val plain = Regex("""(?:^|[\s(（:：，、])((?:~?/|~\\)[^\s`<>()\[\]{}"'，。；、！？）」》*|]+)""")
        private val listItem = Regex("""^\s*(?:[-*+]|\d{1,9}[.)])\s""")
        private val definition = Regex("""^\s{0,3}\[[^\]]+\]:""")

        /** Where a file's name ends before the text does: "/a/one.pdf 已生成". */
        private val nameEnd = Regex("""\.(?:${(handed + written + drawn).sorted().joinToString("|")})[\s，。；、！？：:,;)）]""", RegexOption.IGNORE_CASE)

        // The icon

        private const val ICON_HOST = ".file.alma"

        /** Whose icon stands before a link to the computer's file: its own
         *  kind's, through the same door as a site's (WebLinks.kt), so every
         *  way a reply is drawn has it. Null for a source file. */
        fun host(link: String): String? {
            if (!link.startsWith("file:", ignoreCase = true)) return null
            val path = AlmaApi.macFilePath(link.substringBefore('#').substringBefore('?')) ?: return null
            return if (named(path)) kind(path) + ICON_HOST else null
        }

        /** The symbol an icon's host stands for, or null for a site. */
        fun symbol(host: String): String? {
            if (!host.endsWith(ICON_HOST)) return null
            val name = "x." + host.removeSuffix(ICON_HOST)
            return if (ChatFileParts.isVideo(name, null)) "film" else FileKind.of(name, false).symbol
        }
    }

    private class Reader(private val cwd: String?) {
        private val files = LinkedHashSet<String>()
        private val pictures = LinkedHashSet<String>()

        fun read(text: String): ReplyPaths {
            val out = ArrayList<String>()
            var fence = ""
            val block = ArrayList<String>()
            var inList = false
            for (line in text.split("\n")) {
                val t = line.trim()
                if (fence.isNotEmpty()) {
                    if (t.length >= fence.length && t.all { it == fence[0] }) {
                        // A block that is one path hands that file over.
                        block.singleOrNull()?.takeIf(::loose)?.let(::take)
                        fence = ""
                    } else if (t.isNotEmpty()) block += t
                    out += line
                    continue
                }
                val c = t.firstOrNull()
                if (c == '`' || c == '~') {
                    val run = t.takeWhile { it == c }
                    if (run.length >= 3 && (c == '~' || '`' !in t.drop(run.length))) {
                        fence = run
                        block.clear()
                        out += line
                        continue
                    }
                }
                val deep = line.startsWith("    ") || line.startsWith("\t")
                if (listItem.containsMatchIn(line)) inList = true
                else if (t.isNotEmpty() && !line[0].isWhitespace()) inList = false
                // An indented block is code.
                out += if ('/' !in t || (deep && !inList) || definition.containsMatchIn(line)) line else line(line)
            }
            return ReplyPaths(out.joinToString("\n"), files.toList(), pictures.toList())
        }

        private fun line(line: String): String {
            bare(line)?.let { path ->
                val at = line.indexOf(path)
                return line.substring(0, at) + (name(path) ?: path) + line.substring(at + path.length)
            }
            return buildString {
                var cursor = 0
                for (m in marks.findAll(line)) {
                    append(prose(line.substring(cursor, m.range.first)))
                    cursor = m.range.last + 1
                    val code = m.groups[2]?.value
                    val target = m.groups[5]?.value ?: m.groups[6]?.value
                    append(
                        when {
                            code != null -> span(code)
                            target != null && m.groups[3]?.value == "" -> link(m.groupValues[4], target)
                            else -> null
                        } ?: m.value,
                    )
                }
                append(prose(line.substring(cursor)))
            }
        }

        /** A code span that is one path, by its name. */
        private fun span(code: String): String? {
            var s = code.trim()
            if (s.length > 2 && (s[0] == '"' || s[0] == '\'') && s.last() == s[0]) s = s.substring(1, s.length - 1)
            if (!loose(s) && !ReplyPaths.code.containsMatchIn(s)) return null
            val at = line.find(s) ?: return name(s)
            // A line in it: a place in a file, to be read as such.
            take(s.substring(0, at.range.first))
            return null
        }

        private fun link(label: String, target: String): String? {
            var path = when {
                target.startsWith("file:", ignoreCase = true) || target.startsWith("/") ->
                    AlmaApi.macFilePath(target.substringBefore('#').substringBefore('?')) ?: return null
                "://" in target || target.startsWith("#") || target.startsWith("mailto:") -> return null
                else -> AlmaApi.percentDecoded(target)
            }
            line.find(path)?.let { path = path.substring(0, it.range.first) }
            val known = if (placed.containsMatchIn(target)) null else name(path)
            if (known == null) {
                take(path)
                return null
            }
            // The agent's own words for it stay.
            val said = label.replace("`", "")
            if (('/' in said || '\\' in said) && base(said) == base(path)) return known
            return "[$label](<${address(path)}>)"
        }

        /** Paths in running words, quoted ones with their spaces. */
        private fun prose(text: String): String {
            if ('/' !in text) return text
            return buildString {
                var cursor = 0
                for (m in quoted.findAll(text)) {
                    val named = name(m.groupValues[1]) ?: continue
                    append(words(text.substring(cursor, m.range.first))).append(named)
                    cursor = m.range.last + 1
                }
                append(words(text.substring(cursor)))
            }
        }

        private fun words(text: String): String {
            if ('/' !in text) return text
            return buildString {
                var cursor = 0
                for (m in plain.findAll(text)) {
                    val at = m.groups[1] ?: continue
                    val path = at.value.trimEnd { it in ".,:;!?" }
                    if (!loose(path)) continue
                    val named = name(path) ?: continue
                    append(text, cursor, at.range.first).append(named)
                    cursor = at.range.first + path.length
                }
                append(text, cursor, text.length)
            }
        }

        /** The path as its file's name, a link to it, when it is one to call so. */
        private fun name(path: String): String? {
            take(path)
            if (!named(path)) return null
            return buildString {
                append('[')
                for (c in label(path)) {
                    if (c in "\\_*[]~`<&$") append('\\')
                    append(c)
                }
                append("](<").append(address(path)).append(">)")
            }
        }

        private fun take(path: String) {
            val whole = whole(path) ?: return
            if (kind(whole) in drawn) {
                if (' ' in whole && kind(whole) in HerdrMedia.extensions) pictures += whole
            } else if (deliverable(whole, cwd)) files += whole
        }

        /** Where the path is: one from the agent's folder is under it. */
        private fun whole(path: String): String? {
            if (path.startsWith("~")) return path
            val full = when {
                path.startsWith("/") -> path
                cwd?.startsWith("/") == true -> "$cwd/$path"
                else -> return null
            }
            val parts = ArrayList<String>()
            for (part in full.split('/')) when (part) {
                "", "." -> {}
                ".." -> parts.removeLastOrNull()
                else -> parts += part
            }
            return parts.joinToString("/", "/")
        }
    }
}
