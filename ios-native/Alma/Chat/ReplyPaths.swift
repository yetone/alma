// The files an agent's reply names by where they are. In a terminal a whole
// path is the only way to point at a file; on a page it is a line and a half
// nobody reads. So the words say the file's name with its icon, a tap opens
// it, and the file itself stands under the reply (ReplySheets.swift). The
// path is still what a copy of the reply gives. Source files keep their path:
// where they are is what is being said. The desktop's hdc_filename.go,
// hdc_filecards.go and out_links.go; Android's twin is chat/ReplyPaths.kt.

import Foundation
import UIKit

struct ReplyPaths: Equatable {
    /// The reply, its files' paths written as their names.
    var text: String
    /// The files it hands over, in the order it names them.
    var files: [String] = []
    /// Pictures whose path has a space in it, which HerdrMedia.imagePaths
    /// can't tell the end of in running words.
    var pictures: [String] = []

    /// `cwd`: the agent's folder. A document in it is one the agent works on,
    /// one outside it was made for the person.
    static func read(_ text: String, cwd: String?) -> ReplyPaths {
        guard text.utf8.contains(UInt8(ascii: "/")) else { return ReplyPaths(text: text) }
        let key = "\(cwd ?? "")\n\(text)" as NSString
        if let hit = kept.object(forKey: key) { return hit.value }
        var reader = Reader(cwd: cwd)
        let value = reader.read(text)
        kept.setObject(Kept(value), forKey: key)
        return value
    }

    private final class Kept {
        let value: ReplyPaths
        init(_ value: ReplyPaths) { self.value = value }
    }

    nonisolated(unsafe) private static let kept: NSCache<NSString, Kept> = {
        let cache = NSCache<NSString, Kept>()
        cache.countLimit = 256
        return cache
    }()

    // MARK: What a path is

    /// Whether `s` reads as a whole absolute path, whatever its name has in
    /// it: spaces, Chinese, brackets (hdcLoosePath).
    static func loose(_ s: String) -> Bool {
        let n = s.utf8.count
        guard n >= 3, n <= 1024, !s.contains("://"), !s.hasPrefix("//"),
              !s.contains(where: { "\n`<>|*?\"".contains($0) }) else { return false }
        if s.hasPrefix("/") || s.hasPrefix("~/") { return !s.hasSuffix("/") }
        return s.hasPrefix("~\\") && !s.hasSuffix("\\")
    }

    /// The path a line is, when it is nothing else: perhaps a list item,
    /// perhaps ending in a full stop.
    static func bare(_ line: String) -> String? {
        var t = Substring(line.trimmingCharacters(in: .whitespaces))
        for lead in ["- ", "* ", "+ "] where t.hasPrefix(lead) { t = t.dropFirst(2) }
        while let c = t.last, " 。.,，:：;；".contains(c) { t.removeLast() }
        let s = String(t)
        // "/a/one.pdf and /a/two.pdf" are words with two paths in them.
        guard loose(s), !rooted(s.dropFirst()), !ended(s) else { return nil }
        return s
    }

    /// Whether another path starts in `s`.
    private static func rooted(_ s: Substring) -> Bool {
        var space = false
        for c in s {
            if space, c == "/" || c == "~" { return true }
            space = c.isWhitespace
        }
        return false
    }

    /// Whether a file's name ends before `s` does: "/a/one.pdf 已生成".
    private static func ended(_ s: String) -> Bool {
        nameEnd.firstMatch(in: s, range: NSRange(s.startIndex..., in: s)) != nil
    }

    private static let handed: Set<String> = [
        "pdf", "doc", "docx", "csv", "tsv", "xls", "xlsm", "xlsx", "ppt", "pptx", "ipynb",
        "zip", "gz", "tgz", "tar", "7z", "rar", "bz2", "xz",
        "mp4", "mov", "m4v", "webm", "mkv", "mp3", "m4a", "wav", "aac", "flac", "ogg", "opus",
        "dmg", "pkg", "apk", "aab", "ipa", "exe", "msi", "deb", "rpm", "appimage",
        "epub", "key", "pages", "numbers", "odt", "ods", "odp", "sketch", "fig", "psd", "ai", "eps",
    ]
    private static let written: Set<String> = [
        "md", "mdx", "markdown", "mkd", "mdown", "txt", "rtf", "html", "htm", "json", "jsonc", "yaml", "yml", "toml", "xml",
    ]
    private static let drawn: Set<String> = ["png", "jpg", "jpeg", "gif", "webp", "heic", "bmp", "svg", "avif", "tiff", "tif"]
    private static let projects: Set<String> = ["package.json", "package-lock.json", "tsconfig.json", "jsconfig.json", "skill.md"]

    static func kind(_ path: String) -> String {
        let name = base(path)
        guard let dot = name.lastIndex(of: "."), dot > name.startIndex else { return "" }
        return name[name.index(after: dot)...].lowercased()
    }

    static func base(_ path: String) -> String {
        path.split(whereSeparator: { $0 == "/" || $0 == "\\" }).last.map(String.init) ?? path
    }

    /// Whether the file is handed to the person, not a source file the reply
    /// cites (hdcDeliverable). A picture is shown as one already.
    static func deliverable(_ path: String, cwd: String?) -> Bool {
        let kind = kind(path)
        if handed.contains(kind) { return true }
        guard written.contains(kind), !projects.contains(base(path).lowercased()) else { return false }
        guard let cwd, !cwd.isEmpty else { return true }
        return !(path == cwd || path.hasPrefix(cwd.hasSuffix("/") ? cwd : cwd + "/"))
    }

    /// Whether the words call the file by its name.
    private static func named(_ path: String) -> Bool {
        guard path.hasPrefix("/") || path.hasPrefix("~") else { return false } // docs/plan.md is a place in the project
        return drawn.contains(kind(path)) || deliverable(path, cwd: nil)
    }

    static func label(_ path: String) -> String {
        let name = base(path)
        let stem = name.lastIndex(of: ".").map { String(name[..<$0]) } ?? name
        guard ["readme", "index", "skill", "changelog", "main"].contains(stem.lowercased()) else { return name }
        // Says nothing by itself.
        let parts = path.split(whereSeparator: { $0 == "/" || $0 == "\\" })
        return parts.count > 1 && parts[parts.count - 2] != "~" ? "\(parts[parts.count - 2])/\(name)" : name
    }

    /// `path` as a link's address; FileLink.path is the way back.
    static func address(_ path: String) -> String {
        let allowed = CharacterSet.urlPathAllowed.subtracting(CharacterSet(charactersIn: "()<>#?%;"))
        return "file://" + (path.hasPrefix("~") ? "/" : "") + (path.addingPercentEncoding(withAllowedCharacters: allowed) ?? path)
    }

    // MARK: Reading

    /// A path written as code, one that may have a line at its end.
    private static let code = re(#"^(~?[\w@.+-]*(?:/[\w@.+-]+)+|[\w@+-][\w@.+-]*\.[A-Za-z][A-Za-z0-9]{0,7})(?::(\d+)(?::(\d+))?)?$"#)
    private static let line = re(#":\d+(?::\d+)?$|#L\d+.*$"#)
    /// Code, a Markdown link or picture, an <autolink>, a web address.
    private static let marks = re(
        #"(`+)(?!`)([^\n]*?)(?<!`)\1(?!`)|(!?)\[((?:[^\[\]\n]|\[[^\[\]\n]*\])*)\]\(\s*(?:<([^<>\n]+)>|((?:[^()<>\s]|\([^()\s]*\))+))(?:\s+"[^"]*")?\s*\)|<[^>\n]+>|[A-Za-z][A-Za-z0-9+.-]*://\S+"#)
    private static let quoted = re(#""((?:~?/|~\\)[^"\n<>|*?`]+)""#)
    private static let plain = re(#"(?:^|[\s(（:：，、])((?:~?/|~\\)[^\s`<>()\[\]{}"'，。；、！？）」》*|]+)"#)
    private static let listItem = re(#"^\s*(?:[-*+]|\d{1,9}[.)])\s"#)
    private static let definition = re(#"^\s{0,3}\[[^\]]+\]:"#)
    private static let nameEnd: NSRegularExpression = {
        let kinds = handed.union(written).union(drawn).sorted().joined(separator: "|")
        return re(#"\.(?:\#(kinds))[\s，。；、！？：:,;)）]"#, [.caseInsensitive])
    }()

    private static func re(_ pattern: String, _ options: NSRegularExpression.Options = []) -> NSRegularExpression {
        try! NSRegularExpression(pattern: pattern, options: options)
    }

    private struct Reader {
        let cwd: String?
        var files: [String] = []
        var pictures: [String] = []

        mutating func read(_ text: String) -> ReplyPaths {
            var out: [String] = []
            var fence = ""
            var block: [String] = []
            var inList = false
            for line in text.components(separatedBy: "\n") {
                let t = line.trimmingCharacters(in: .whitespaces)
                if !fence.isEmpty {
                    if t.count >= fence.count, t.allSatisfy({ $0 == fence.first }) {
                        // A block that is one path hands that file over.
                        if block.count == 1, ReplyPaths.loose(block[0]) { take(block[0]) }
                        fence = ""
                    } else if !t.isEmpty {
                        block.append(t)
                    }
                    out.append(line)
                    continue
                }
                if let c = t.first, c == "`" || c == "~" {
                    let run = String(t.prefix { $0 == c })
                    if run.count >= 3, c == "~" || !t.dropFirst(run.count).contains("`") {
                        (fence, block) = (run, [])
                        out.append(line)
                        continue
                    }
                }
                let item = ReplyPaths.listItem.firstMatch(in: line, range: NSRange(line.startIndex..., in: line)) != nil
                let deep = line.hasPrefix("    ") || line.hasPrefix("\t")
                if item { inList = true } else if !t.isEmpty, line.first?.isWhitespace == false { inList = false }
                guard t.contains("/"), !(deep && !inList), // an indented block is code
                      ReplyPaths.definition.firstMatch(in: line, range: NSRange(line.startIndex..., in: line)) == nil else {
                    out.append(line)
                    continue
                }
                out.append(read(line: line))
            }
            return ReplyPaths(text: out.joined(separator: "\n"), files: files, pictures: pictures)
        }

        private mutating func read(line: String) -> String {
            if let path = ReplyPaths.bare(line), let at = line.range(of: path) {
                return line[..<at.lowerBound] + (name(path) ?? path) + line[at.upperBound...]
            }
            let ns = line as NSString
            var out = ""
            var cursor = 0
            for m in ReplyPaths.marks.matches(in: line, range: NSRange(location: 0, length: ns.length)) {
                out += prose(ns.substring(with: NSRange(location: cursor, length: m.range.location - cursor)))
                cursor = m.range.location + m.range.length
                let whole = ns.substring(with: m.range)
                func group(_ i: Int) -> String? { m.range(at: i).location == NSNotFound ? nil : ns.substring(with: m.range(at: i)) }
                if let code = group(2) {
                    out += span(code) ?? whole
                } else if let label = group(4), let target = group(5) ?? group(6), group(3) == "" {
                    out += link(label, target) ?? whole
                } else {
                    out += whole
                }
            }
            return out + prose(ns.substring(from: cursor))
        }

        /// A code span that is one path, by its name.
        private mutating func span(_ code: String) -> String? {
            var s = code.trimmingCharacters(in: .whitespaces)
            if s.count > 2, let q = s.first, q == "\"" || q == "'", s.last == q { s = String(s.dropFirst().dropLast()) }
            guard ReplyPaths.loose(s) || ReplyPaths.code.firstMatch(in: s, range: NSRange(s.startIndex..., in: s)) != nil else { return nil }
            if let at = ReplyPaths.line.firstMatch(in: s, range: NSRange(s.startIndex..., in: s)).flatMap({ Range($0.range, in: s) }) {
                // A line in it: a place in a file, to be read as such.
                take(String(s[..<at.lowerBound]))
                return nil
            }
            return name(s)
        }

        private mutating func link(_ label: String, _ target: String) -> String? {
            var path = target
            if target.lowercased().hasPrefix("file:") || target.hasPrefix("/") {
                guard let url = URL(string: target) ?? target.addingPercentEncoding(withAllowedCharacters: .urlPathAllowed).flatMap({ URL(string: $0) }),
                      let p = FileLink.path(url) else { return nil }
                path = p
            } else if target.contains("://") || target.hasPrefix("#") || target.hasPrefix("mailto:") {
                return nil
            } else {
                path = target.removingPercentEncoding ?? target
            }
            if let at = path.range(of: #":\d+(?::\d+)?$|#L\d+.*$"#, options: .regularExpression) { path = String(path[..<at.lowerBound]) }
            guard target.range(of: #"(:\d+|#L\d+[^/]*)$"#, options: .regularExpression) == nil, let known = name(path) else {
                take(path)
                return nil
            }
            // The agent's own words for it stay.
            let said = label.replacing("`", with: "")
            if said.contains("/") || said.contains("\\"), ReplyPaths.base(said) == ReplyPaths.base(path) { return known }
            return ReplyPaths.icon(path) + "[" + label + "](<" + ReplyPaths.address(path) + ">)"
        }

        /// Paths in running words, quoted ones with their spaces.
        private mutating func prose(_ text: String) -> String {
            guard text.contains("/") else { return text }
            let ns = text as NSString
            var out = ""
            var cursor = 0
            for m in ReplyPaths.quoted.matches(in: text, range: NSRange(location: 0, length: ns.length)) {
                guard let named = name(ns.substring(with: m.range(at: 1))) else { continue }
                out += words(ns.substring(with: NSRange(location: cursor, length: m.range.location - cursor))) + named
                cursor = m.range.location + m.range.length
            }
            return out + words(ns.substring(from: cursor))
        }

        private mutating func words(_ text: String) -> String {
            guard text.contains("/") else { return text }
            let ns = text as NSString
            var out = ""
            var cursor = 0
            for m in ReplyPaths.plain.matches(in: text, range: NSRange(location: 0, length: ns.length)) {
                var path = ns.substring(with: m.range(at: 1))
                while let c = path.last, ".,:;!?".contains(c) { path.removeLast() }
                guard ReplyPaths.loose(path), let named = name(path) else { continue }
                out += ns.substring(with: NSRange(location: cursor, length: m.range(at: 1).location - cursor)) + named
                cursor = m.range(at: 1).location + (path as NSString).length
            }
            return out + ns.substring(from: cursor)
        }

        /// The path as its file's name, a link to it, when it is one to call so.
        private mutating func name(_ path: String) -> String? {
            take(path)
            guard ReplyPaths.named(path) else { return nil }
            var label = ""
            for c in ReplyPaths.label(path) {
                if "\\_*[]~`<&$".contains(c) { label.append("\\") }
                label.append(c)
            }
            return ReplyPaths.icon(path) + "[" + label + "](<" + ReplyPaths.address(path) + ">)"
        }

        private mutating func take(_ path: String) {
            guard let path = whole(path) else { return }
            if ReplyPaths.drawn.contains(ReplyPaths.kind(path)) {
                if path.contains(" "), HerdrMedia.extensions.contains(ReplyPaths.kind(path)), !pictures.contains(path) { pictures.append(path) }
            } else if ReplyPaths.deliverable(path, cwd: cwd), !files.contains(path) {
                files.append(path)
            }
        }

        /// Where the path is: one from the agent's folder is under it.
        private func whole(_ path: String) -> String? {
            if path.hasPrefix("~") { return path }
            var full = path
            if !path.hasPrefix("/") {
                guard let cwd, cwd.hasPrefix("/") else { return nil }
                full = cwd + "/" + path
            }
            var parts: [Substring] = []
            for part in full.split(separator: "/") where part != "." {
                if part == ".." { _ = parts.popLast() } else { parts.append(part) }
            }
            return "/" + parts.joined(separator: "/")
        }
    }

    // MARK: The icon

    /// The file's icon before its name, through the same door as a site's
    /// (WebLinks.swift), so every way a reply is drawn has it.
    static func icon(_ path: String) -> String { WebLinks.mark((kind(path).isEmpty ? "file" : kind(path)) + iconHost) }

    static let iconHost = ".file.alma"

    /// The symbol an icon's host stands for, or nil for a site.
    static func symbol(host: String) -> String? {
        guard host.hasSuffix(iconHost) else { return nil }
        let name = "x." + host.dropLast(iconHost.count)
        if ChatFilePart.isVideoName(name) { return "film" }
        return FileKind.of(name: name, isDirectory: false).symbol
    }
}
