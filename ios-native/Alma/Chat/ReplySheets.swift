// A file in a reply shows itself: its own first page as a small sheet of
// paper, as large beside another as the two are on a desk. One file has its
// name and what it was said to be at its side; several stand on a shelf,
// their bottom edges level, each over its name. The computer that has the
// file draws the page (GET /api/files-abs-face, server-go/internal/fileface);
// a note's page is set here from its first lines. A file without a face (an
// archive, a kind that computer can't draw) is a quiet line after the others
// (ReplyRows.swift). The desktop's reply_sheets.go.

import SwiftUI
import UIKit

/// A file a reply hands over.
struct ReplyFile: Identifiable, Equatable {
    var id: String { route }
    /// The file's own name: what it opens and is kept as.
    let name: String
    /// The computer's route that serves it.
    let route: String
    /// Where it is on the paired computer, which draws its face; nil on a
    /// machine that computer only reaches.
    var path: String?
    /// What it was called, when that isn't its name.
    var title: String?
    var caption = ""
    /// Read from the reply's words: shown once the computer says it is there.
    var guessed = false

    /// The name without its kind, which the line under it says.
    var shown: String {
        let name = title ?? name
        let ext = (name as NSString).pathExtension
        guard !ext.isEmpty, ext.lowercased() == kind else { return name }
        return (name as NSString).deletingPathExtension
    }

    var kind: String { (name as NSString).pathExtension.lowercased() }
}

// MARK: - Faces

/// One file's face, as far as it is known.
@MainActor
@Observable
final class FileFace {
    enum Standing { case unknown, drawn, none }

    fileprivate(set) var standing = Standing.unknown
    fileprivate(set) var image: UIImage?
    /// Its width over its height; kept when the picture is let go.
    fileprivate(set) var ratio: CGFloat?
    fileprivate(set) var bytes: Int64 = 0
    /// Whether the computer has such a file, once it was asked.
    fileprivate(set) var there: Bool?
    @ObservationIgnored fileprivate var asked = Date.distantPast
    @ObservationIgnored fileprivate var asking: Task<Void, Never>?
    /// The answer it was drawn from: the same again changes nothing.
    @ObservationIgnored fileprivate var blob: Data?
}

/// The faces of files on the paired computers. One is kept on the phone and
/// shown at once when its chat is opened again, while the computer is asked
/// what the file looks like now. Android's twin is chat/ReplySheets.kt.
@MainActor
final class FileFaces {
    static let shared = FileFaces()

    /// What the computers draw a page of (sheetPages, fileface.go).
    static let pages: Set<String> = ["pdf", "doc", "docx", "xls", "xlsx", "ppt", "pptx", "key", "pages", "numbers", "rtf", "odt", "csv", "tsv",
                                     "epub", "psd", "ai", "eps", "mp4", "mov", "m4v"]
    static let notes: Set<String> = ["md", "markdown", "txt", "json", "yaml", "yml", "toml"]
    static let wide: Set<String> = ["ppt", "pptx", "key", "mp4", "mov", "m4v"]
    nonisolated static let a4: CGFloat = 210 / 297

    private var faces: [String: FileFace] = [:]
    /// Kinds of file a computer had no page for: such a file is a line from
    /// the start, not a blank sheet that then folds up.
    private var faceless: Set<String>
    /// Computers whose Alma is from before faces.
    private var before: Set<String> = []
    private let disk: DiskCache
    private let defaults: UserDefaults
    private static let facelessKey = "files.faceless"

    init(disk: DiskCache = .shared, defaults: UserDefaults = .standard) {
        self.disk = disk
        self.defaults = defaults
        faceless = Set(defaults.stringArray(forKey: Self.facelessKey) ?? [])
        NotificationCenter.default.addObserver(forName: UIApplication.didReceiveMemoryWarningNotification, object: nil, queue: .main) { [weak self] _ in
            MainActor.assumeIsolated { self?.letGo() }
        }
    }

    /// Which computer's files these are: what draws a face and what asks for
    /// it name it the same way.
    static func scope(_ app: AppModel?, on computer: String?) -> String? {
        app?.api(on: computer)?.scope ?? computer ?? app?.pairing?.id
    }

    static func canHave(_ kind: String) -> Bool { pages.contains(kind) || notes.contains(kind) }

    func face(_ path: String, scope: String?) -> FileFace {
        let key = (scope ?? "") + "\n" + path
        if let face = faces[key] { return face }
        let face = FileFace()
        // It was there the last time: a chat opened again has it from the start.
        if disk.has(Self.diskKey(path, scope: scope)) { face.there = true }
        faces[key] = face
        return face
    }

    private static func diskKey(_ path: String, scope: String?) -> String { DiskCache.key(scope ?? "", path, "face") }

    /// Whether to show it: a path read from words may name nothing.
    func isThere(_ file: ReplyFile, scope: String?) -> Bool {
        !file.guessed || file.path.map { face($0, scope: scope).there == true } ?? false
    }

    /// Whether the file is a sheet, or will be as soon as its page is here.
    func isSheet(_ file: ReplyFile, scope: String?) -> Bool {
        guard let path = file.path, Self.canHave(file.kind) else { return false }
        switch face(path, scope: scope).standing {
        case .drawn: return true
        case .none: return false
        case .unknown:
            if Self.notes.contains(file.kind) { return true }
            return !before.contains(scope ?? "") && !faceless.contains(Self.kindKey(file.kind, scope))
        }
    }

    /// Shows what is kept of the file's face, then asks for it as it is now.
    /// `guessed`: the path was read from words, so whether there is such a
    /// file is asked too, of any kind of file.
    func load(_ path: String, kind: String, guessed: Bool = false, scope: String?, api: AlmaAPI) async {
        guard guessed || Self.canHave(kind) else { return }
        let face = face(path, scope: scope)
        if let asking = face.asking { return await asking.value }
        guard Self.due(face, guessed: guessed) else { return }
        let task = Task { await self.fetch(path, kind: kind, guessed: guessed, face: face, scope: scope, api: api) }
        face.asking = task
        await task.value
        face.asking = nil
    }

    /// Whether to ask: not again what was answered a moment ago, but soon
    /// for a file that wasn't there (an agent may name it before writing it).
    private static func due(_ face: FileFace, guessed: Bool) -> Bool {
        if guessed, face.there == nil { return true }
        if face.there == false { return face.asked < .now - 4 }
        return (face.image == nil && face.standing != .none) || face.asked < .now - 60
    }

    private enum Answer {
        case page(Data)
        /// It is there, for all that is known, and has no face.
        case faceless
        case gone
        /// Busy or broken, which is not "has none".
        case unknown
    }

    private func fetch(_ path: String, kind: String, guessed: Bool, face: FileFace, scope: String?, api: AlmaAPI) async {
        let key = Self.diskKey(path, scope: scope)
        let disk = disk
        if face.image == nil, let blob = await Task.detached(operation: { disk.data(for: key) }).value {
            if await !take(blob, face: face) { face.bytes = Self.bytes(blob) }
            face.there = true
        }
        // Asked a moment ago: only its picture had been let go.
        guard Self.due(face, guessed: guessed) else { return }
        var answer = Self.canHave(kind) ? await ask(path, kind: kind, scope: scope, api: api) : .faceless
        if guessed, case .faceless = answer { answer = await look(path, kind: kind, api: api) }
        switch answer {
        case .unknown:
            return
        case .page(let blob):
            face.asked = .now
            if await !take(blob, face: face) {
                face.bytes = Self.bytes(blob)
                face.image = nil
                face.blob = nil
                face.standing = .none
            }
            face.there = true
            Task.detached(priority: .utility) { disk.store(blob, for: key) }
        case .faceless, .gone:
            face.asked = .now
            face.image = nil
            face.blob = nil
            face.standing = .none
            if case .gone = answer { face.there = false }
            disk.remove(key)
        }
    }

    /// The file's page, or a note's first lines.
    private func ask(_ path: String, kind: String, scope: String?, api: AlmaAPI) async -> Answer {
        let note = Self.notes.contains(kind)
        let q = AlmaAPI.query([("path", path)])
        guard let r = try? await api.backend.get(note ? "/api/files-abs\(q)&maxBytes=4096" : "/api/files-abs-face\(q)") else { return .unknown }
        guard r.isOK else {
            let said = r.json?["error"]?.string ?? ""
            if said == "Route not found" {
                before.insert(scope ?? "")
                return .faceless
            }
            if said.hasPrefix("No preview") {
                remember(kind, scope: scope, none: true)
                return .faceless
            }
            return [400, 403, 404].contains(r.status) ? .gone : .unknown
        }
        if note {
            guard let json = r.json, let text = json["content"]?.string else { return .unknown }
            return .page(Self.pack(Data(text.utf8), kind: kind, note: true, bytes: Int64(json["size"]?.double ?? 0)))
        }
        before.remove(scope ?? "")
        remember(kind, scope: scope, none: false)
        let size = r.headers.first { $0.key.caseInsensitiveCompare("x-alma-file-size") == .orderedSame }?.value
        return .page(Self.pack(r.body, kind: kind, note: false, bytes: size.flatMap { Int64($0) } ?? 0))
    }

    /// Whether there is such a file: its size alone, kept like a page, so the
    /// chat opened again has the file's line at once.
    private func look(_ path: String, kind: String, api: AlmaAPI) async -> Answer {
        guard let r = try? await api.backend.get("/api/files-abs\(AlmaAPI.query([("path", path)]))&maxBytes=1") else { return .unknown }
        guard r.isOK else { return [400, 403, 404].contains(r.status) ? .gone : .unknown }
        return .page(Self.pack(Data(), kind: kind, note: false, bytes: Int64(r.json?["size"]?.double ?? 0)))
    }

    /// Draws an answer, or one kept from before. False when it is no picture.
    @discardableResult
    private func take(_ blob: Data, face: FileFace) async -> Bool {
        if face.image != nil, face.blob == blob { return true }
        guard let (image, bytes) = await Task.detached(priority: .userInitiated, operation: { Self.draw(blob) }).value else { return false }
        face.blob = blob
        face.bytes = bytes
        face.ratio = image.size.width / max(image.size.height, 1)
        face.image = image
        face.standing = .drawn
        return true
    }

    private func remember(_ kind: String, scope: String?, none: Bool) {
        let key = Self.kindKey(kind, scope)
        guard none ? faceless.insert(key).inserted : faceless.remove(key) != nil else { return }
        defaults.set(faceless.sorted(), forKey: Self.facelessKey)
    }

    private static func kindKey(_ kind: String, _ scope: String?) -> String { (scope ?? "") + "|" + kind }

    /// The pictures go, the shapes stay; those on screen load again as they
    /// are asked for.
    private func letGo() {
        for face in faces.values where face.image != nil {
            face.image = nil
            face.blob = nil
        }
    }

    // What is kept: how large the file is, whether the rest is a note's
    // first lines or a picture, the kind of file, and the rest.
    nonisolated static func pack(_ body: Data, kind: String, note: Bool, bytes: Int64) -> Data {
        var out = Data(capacity: body.count + 24)
        withUnsafeBytes(of: bytes.littleEndian) { out.append(contentsOf: $0) }
        out.append(note ? 1 : 0)
        let name = Data(kind.utf8.prefix(255))
        out.append(UInt8(name.count))
        out.append(name)
        out.append(body)
        return out
    }

    nonisolated private static func bytes(_ blob: Data) -> Int64 {
        blob.prefix(8).enumerated().reduce(Int64(0)) { $0 | Int64($1.element) << (8 * Int64($1.offset)) }
    }

    nonisolated static func draw(_ blob: Data) -> (UIImage, Int64)? {
        guard blob.count > 10 else { return nil }
        let blob = Data(blob)
        let bytes = bytes(blob)
        let start = 10 + Int(blob[9])
        guard blob.count >= start else { return nil }
        let body = blob.dropFirst(start)
        let kind = String(decoding: blob[10 ..< start], as: UTF8.self)
        if blob[8] == 1 {
            return (NotePage.draw(String(decoding: body, as: UTF8.self), kind: kind), bytes)
        }
        guard let image = ImageCache.decode(Data(body), maxPixels: 900) else { return nil }
        return (image, bytes)
    }

    #if DEBUG
    /// For tests: a face without a computer.
    func put(_ image: UIImage?, bytes: Int64 = 0, path: String, scope: String?) {
        let face = face(path, scope: scope)
        face.image = image
        face.ratio = image.map { $0.size.width / $0.size.height }
        face.bytes = bytes
        face.standing = image == nil ? .none : .drawn
        face.there = true
        face.asked = .distantFuture
    }
    #endif
}

/// A note's first lines, printed on a page.
enum NotePage {
    struct Line: Equatable {
        var text: String
        var size: CGFloat = 4.6
        var bold = false
        var mono = false
        var indent: CGFloat = 0
        var gap: CGFloat = 0
    }

    private static let page = CGSize(width: 160 * 210 / 297, height: 160)

    static func draw(_ text: String, kind: String) -> UIImage {
        let format = UIGraphicsImageRendererFormat()
        format.scale = 3
        format.opaque = true
        format.preferredRange = .standard
        return UIGraphicsImageRenderer(size: page, format: format).image { context in
            UIColor.white.setFill()
            context.fill(CGRect(origin: .zero, size: page))
            let ink = UIColor(red: 28 / 255, green: 28 / 255, blue: 30 / 255, alpha: 1)
            var y: CGFloat = 10
            for line in lines(text, kind: kind) {
                y += line.gap
                guard y < page.height else { break }
                let font = line.mono ? UIFont.monospacedSystemFont(ofSize: line.size, weight: .regular)
                    : UIFont.systemFont(ofSize: line.size, weight: line.bold ? .semibold : .regular)
                let style = NSMutableParagraphStyle()
                style.minimumLineHeight = line.size * (line.bold ? 1.25 : 1.5)
                style.maximumLineHeight = style.minimumLineHeight
                style.lineBreakMode = line.mono ? .byClipping : .byWordWrapping
                let words = NSAttributedString(string: line.text, attributes: [
                    .font: font, .paragraphStyle: style, .foregroundColor: line.bold ? ink : ink.withAlphaComponent(0.82),
                ])
                let room = CGSize(width: page.width - 20 - line.indent, height: line.mono ? style.minimumLineHeight : 1000)
                let box = words.boundingRect(with: room, options: [.usesLineFragmentOrigin], context: nil)
                words.draw(with: CGRect(x: 10 + line.indent, y: y, width: room.width, height: ceil(box.height)), options: [.usesLineFragmentOrigin], context: nil)
                y += box.height
            }
        }
    }

    /// The desktop's sheetLines: enough Markdown for a page this small.
    static func lines(_ source: String, kind: String) -> [Line] {
        var text = Substring(source.replacingOccurrences(of: "\r\n", with: "\n"))
        if text.first == "\u{FEFF}" { text.removeFirst() }
        // Cut in the middle of a line, or of a letter.
        if source.utf8.count >= 4096, let cut = text.lastIndex(of: "\n"), cut > text.startIndex { text = text[..<cut] }
        let md = kind == "md" || kind == "markdown"
        let mono = ["json", "yaml", "yml", "toml"].contains(kind)
        var rows = text.split(separator: "\n", omittingEmptySubsequences: false)[...]
        let bare = { (s: Substring) in s.trimmingCharacters(in: .whitespaces) }
        if md, rows.count > 2, bare(rows[0]) == "---", let end = rows.dropFirst().firstIndex(where: { bare($0) == "---" }) {
            rows = rows[(end + 1)...]
        }
        var out: [Line] = []
        var code = false
        var gap: CGFloat = 0
        for row in rows {
            guard out.count < 24 else { break }
            let t = bare(row)
            if t.isEmpty {
                if !out.isEmpty { gap = 3 }
                continue
            }
            if md, t.hasPrefix("```") || t.hasPrefix("~~~") {
                code.toggle()
                continue
            }
            var line = Line(text: t, gap: gap)
            gap = 0
            let lead = row.prefix { $0 == " " || $0 == "\t" }.count
            if mono || code {
                line.size = 4.1
                line.mono = true
                line.indent = CGFloat(min(lead, 12)) * 1.6
            } else if md {
                mark(&line, lead: lead)
                if line.text.isEmpty { continue }
            }
            line.text = String(line.text.prefix(320))
            if out.isEmpty { line.gap = 0 }
            out.append(line)
        }
        return out
    }

    private static func mark(_ line: inout Line, lead: Int) {
        let t = line.text
        if t.hasPrefix("#") {
            let level = t.prefix { $0 == "#" }.count
            line.text = t.dropFirst(level).trimmingCharacters(in: .whitespaces)
            line.bold = true
            (line.size, line.gap) = level == 1 ? (8.5, max(line.gap, 5)) : level == 2 ? (6, max(line.gap, 5)) : (5, max(line.gap, 3))
        } else if t.hasPrefix("- ") || t.hasPrefix("* ") || t.hasPrefix("+ ") {
            line.text = "•  " + t.dropFirst(2)
            line.indent = CGFloat(min(lead, 8)) * 1.5
            line.gap = max(line.gap, 1)
        } else if t.hasPrefix(">") {
            line.text = String(t.drop { $0 == ">" || $0 == " " })
            line.indent = 5
        } else if t.hasPrefix("|") {
            line.text = t.allSatisfy({ "|-: ".contains($0) }) ? "" : t.split(separator: "|").joined(separator: "  ")
        } else if t.allSatisfy({ "-*_ ".contains($0) }) {
            line.text = ""
        }
        line.text = line.text.replacing("**", with: "").replacing("__", with: "").replacing("`", with: "").trimmingCharacters(in: .whitespaces)
    }
}

// MARK: - On the page

/// The files of a reply: those with a face as sheets, the others as lines.
struct ReplyFiles: View {
    let files: [ReplyFile]
    /// More than these are lines: a shelf is a look, not a folder.
    static let most = 8
    /// The space over them, when there are any.
    var above: CGFloat = 0

    @Environment(AppModel.self) private var app: AppModel?
    @Environment(\.herdrComputer) private var computer
    @Environment(\.dynamicTypeSize) private var size

    var body: some View {
        let api = app?.api(on: computer)
        let scope = FileFaces.scope(app, on: computer)
        let given = files
        let files = given.filter { FileFaces.shared.isThere($0, scope: scope) }
        let sheets = Array(files.filter { FileFaces.shared.isSheet($0, scope: scope) }.prefix(Self.most))
        let lines = files.filter { file in !sheets.contains { $0.id == file.id } }
        // What was said of a file, and large words, need a side of their own.
        let beside = sheets.count == 1 || size.isAccessibilitySize || sheets.contains { !$0.caption.isEmpty }
        VStack(alignment: .leading, spacing: 10) {
            if beside {
                VStack(alignment: .leading, spacing: 16) {
                    ForEach(sheets) { cell($0, beside: true, scope: scope) }
                }
            } else if !sheets.isEmpty {
                ReplyShelf { ForEach(sheets) { cell($0, beside: false, scope: scope) } }
            }
            if !lines.isEmpty {
                ReplyRows(lines) { file in
                    SentFileCard(file: file, bytes: file.path.map { FileFaces.shared.face($0, scope: scope).bytes } ?? 0)
                }
            }
        }
        .padding(.vertical, sheets.isEmpty ? 0 : 6)
        .padding(.top, files.isEmpty ? 0 : above)
        .frame(maxWidth: .infinity, alignment: .leading)
        .task(id: "\(scope ?? "")\n\(link)\n\(given.map(\.route))") {
            guard let api else { return }
            // A file just named may be written a moment later.
            for wait in [0, 5, 20] {
                if wait > 0 {
                    guard given.contains(where: { !FileFaces.shared.isThere($0, scope: scope) }) else { return }
                    try? await Task.sleep(for: .seconds(wait))
                    if Task.isCancelled { return }
                }
                await withTaskGroup(of: Void.self) { group in
                    for file in given {
                        guard let path = file.path else { continue }
                        group.addTask { await FileFaces.shared.load(path, kind: file.kind, guessed: file.guessed, scope: scope, api: api) }
                    }
                }
            }
        }
    }

    private func cell(_ file: ReplyFile, beside: Bool, scope: String?) -> some View {
        SentFileCard(file: file, look: .sheet(beside: beside))
            .layoutValue(key: SheetShape.self, value: Self.ratio(file, scope: scope))
    }

    /// Its shape, or its kind's until its page is here, so that what is under
    /// it hardly moves.
    static func ratio(_ file: ReplyFile, scope: String?) -> CGFloat {
        let known = file.path.flatMap { FileFaces.shared.face($0, scope: scope).ratio }
        return min(max(known ?? (FileFaces.wide.contains(file.kind) ? 16 / 9 : FileFaces.a4), 0.4), 2.6)
    }

    /// Changes when the computer can be asked again.
    private var link: String {
        if let computer { return app?.agents(on: computer)?.connected == true ? "1" : "0" }
        return "\(app?.api != nil) \(app?.status == .online)"
    }
}

/// A sheet's width over its height, for the shelf it stands on.
struct SheetShape: LayoutValueKey {
    static let defaultValue: CGFloat = FileFaces.a4

    /// Every sheet is as large as an A4 page `tall` high: a slide is wide and
    /// low, as it is on a desk.
    static func fit(_ ratio: CGFloat, tall: CGFloat) -> CGSize {
        var h = (tall * tall * FileFaces.a4 / ratio).squareRoot()
        h = min(h, tall, 1.6 * tall / ratio)
        return CGSize(width: (h * ratio).rounded(), height: h.rounded())
    }
}

/// Sheets side by side over their names, bottom edges level. They are as
/// large as lets them all stand in one row; past that they go on in another.
struct ReplyShelf: Layout {
    static let tallest: CGFloat = 132
    static let lowest: CGFloat = 108
    /// Room for a name under a narrow sheet.
    static let narrowest: CGFloat = 76
    static let under: CGFloat = 8

    struct Plan {
        var tall: CGFloat = 0
        var cells: [CGRect] = []
        var height: CGFloat = 0
    }

    /// How tall a page stands on a shelf `width` wide, and the rows.
    static func rows(_ ratios: [CGFloat], width: CGFloat) -> (tall: CGFloat, gap: CGFloat, rows: [[Int]]) {
        var best: (tall: CGFloat, gap: CGFloat, rows: [[Int]])?
        for tall in stride(from: tallest, through: lowest, by: -4) {
            let gap: CGFloat = tall > 124 ? 20 : 16
            var rows: [[Int]] = [[]]
            var x: CGFloat = 0
            for (i, ratio) in ratios.enumerated() {
                let w = cell(ratio, tall: tall)
                if x > 0, x + gap + w > width + 0.5 {
                    rows.append([])
                    x = 0
                }
                x += (x > 0 ? gap : 0) + w
                rows[rows.count - 1].append(i)
            }
            if best == nil || rows.count < best!.rows.count { best = (tall, gap, rows) }
            if rows.count == 1 { break }
        }
        return best ?? (tallest, 20, [])
    }

    static func cell(_ ratio: CGFloat, tall: CGFloat) -> CGFloat { max(SheetShape.fit(ratio, tall: tall).width, narrowest) }

    private func plan(_ width: CGFloat?, _ subviews: Subviews) -> Plan {
        let width = width.map { $0.isFinite && $0 > 0 ? $0 : 361 } ?? 361
        let ratios = subviews.map { $0[SheetShape.self] }
        let (tall, gap, rows) = Self.rows(ratios, width: width)
        var plan = Plan(tall: tall, cells: Array(repeating: .zero, count: subviews.count))
        for (n, row) in rows.enumerated() {
            if n > 0 { plan.height += 20 }
            let stand = row.map { SheetShape.fit(ratios[$0], tall: tall).height }.max() ?? 0
            var x: CGFloat = 0, low: CGFloat = 0
            for i in row {
                let sheet = SheetShape.fit(ratios[i], tall: tall)
                let w = min(Self.cell(ratios[i], tall: tall), width)
                let h = subviews[i].sizeThatFits(ProposedViewSize(width: w, height: tall)).height
                plan.cells[i] = CGRect(x: x, y: plan.height + stand - sheet.height, width: w, height: h)
                low = max(low, stand - sheet.height + h)
                x += w + gap
            }
            plan.height += low
        }
        return plan
    }

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        let plan = plan(proposal.width, subviews)
        return CGSize(width: plan.cells.map(\.maxX).max() ?? 0, height: plan.height)
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        let plan = plan(proposal.width, subviews)
        for (view, cell) in zip(subviews, plan.cells) {
            view.place(at: CGPoint(x: bounds.minX + cell.minX, y: bounds.minY + cell.minY),
                       proposal: ProposedViewSize(width: cell.width, height: plan.tall))
        }
    }
}

/// A sheet over its name. The height offered is how tall a page stands on
/// this shelf (ReplyShelf), not how much room there is.
private struct SheetCell: Layout {
    let ratio: CGFloat

    private func sheet(_ proposal: ProposedViewSize) -> CGSize {
        let tall = proposal.height.map { min(max($0, ReplyShelf.lowest), ReplyShelf.tallest) } ?? ReplyShelf.tallest
        return SheetShape.fit(ratio, tall: tall)
    }

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        let sheet = sheet(proposal)
        let width = proposal.width ?? max(sheet.width, ReplyShelf.narrowest)
        let words = subviews.count > 1 ? subviews[1].sizeThatFits(ProposedViewSize(width: width, height: nil)).height : 0
        return CGSize(width: width, height: sheet.height + ReplyShelf.under + words)
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        let sheet = sheet(proposal)
        subviews[0].place(at: bounds.origin, proposal: ProposedViewSize(sheet))
        guard subviews.count > 1 else { return }
        subviews[1].place(at: CGPoint(x: bounds.minX, y: bounds.minY + sheet.height + ReplyShelf.under),
                          proposal: ProposedViewSize(width: bounds.width, height: nil))
    }
}

/// A file as its sheet, with its name under it or at its side.
struct SheetLabel: View {
    let file: ReplyFile
    let beside: Bool
    var loading = false
    /// How far the file has come, in place of its kind and size.
    var note: String?
    var zoom: Namespace.ID?

    @Environment(AppModel.self) private var app: AppModel?
    @Environment(\.herdrComputer) private var computer

    var body: some View {
        let scope = FileFaces.scope(app, on: computer)
        let ratio = ReplyFiles.ratio(file, scope: scope)
        let face = file.path.map { FileFaces.shared.face($0, scope: scope) }
        if beside {
            let sheet = SheetShape.fit(ratio, tall: 124)
            HStack(alignment: .top, spacing: 14) {
                paper(face).frame(width: sheet.width, height: sheet.height)
                VStack(alignment: .leading, spacing: 3) {
                    name(.subheadline, lines: 3)
                    meta(face)
                    if !file.caption.isEmpty {
                        Text(file.caption)
                            .font(.footnote)
                            .foregroundStyle(Theme.Text.secondary)
                            .fixedSize(horizontal: false, vertical: true)
                            .padding(.top, 3)
                    }
                }
                .multilineTextAlignment(.leading)
                .frame(maxWidth: .infinity, minHeight: sheet.height, alignment: .bottomLeading)
            }
            .contentShape(Rectangle())
        } else {
            SheetCell(ratio: ratio) {
                paper(face)
                VStack(alignment: .leading, spacing: 1) {
                    name(.footnote, lines: 3)
                    meta(face)
                }
                .multilineTextAlignment(.leading)
            }
            .contentShape(Rectangle())
        }
    }

    private func paper(_ face: FileFace?) -> some View {
        SheetPaper(face: face, kind: file.kind, loading: loading).zoomSource(file.id, in: zoom)
    }

    private func name(_ font: Font, lines: Int) -> some View {
        Text(file.shown)
            .font(font.weight(.medium))
            .foregroundStyle(Theme.Text.primary)
            .lineLimit(lines)
            .truncationMode(.middle)
    }

    private func meta(_ face: FileFace?) -> some View {
        Text(note ?? Self.meta(file.kind, bytes: face?.bytes ?? 0))
            .font(.caption2.monospacedDigit())
            .foregroundStyle(Theme.Text.secondary)
            .lineLimit(1)
    }

    /// "PDF · 1.2 MB"
    static func meta(_ kind: String, bytes: Int64) -> String {
        [kind.uppercased(), bytes > 0 ? size(bytes) : ""].filter { !$0.isEmpty }.joined(separator: " · ")
    }

    static func size(_ bytes: Int64) -> String { ByteCountFormatter.string(fromByteCount: bytes, countStyle: .file) }
}

/// The sheet itself: paper, in the light the page has.
struct SheetPaper: View {
    let face: FileFace?
    let kind: String
    var loading = false

    @Environment(\.sheetPressed) private var pressed
    @Environment(\.colorScheme) private var scheme
    @PlainEffects private var plain

    var body: some View {
        let video = ChatFilePart.isVideoName("x." + kind)
        let shape = RoundedRectangle(cornerRadius: video ? 6 : 3, style: .continuous)
        let dark = scheme == .dark
        ZStack {
            // Until the page is here: the place it will lie in.
            Theme.Text.primary.opacity(0.05)
            Image(systemName: video ? "film" : FileKind.of(name: "x." + kind, isDirectory: false).symbol)
                .font(.system(size: 18, weight: .regular))
                .foregroundStyle(Theme.Text.tertiary)
                .opacity(loading ? 0 : 1)
            if let image = face?.image {
                Image(uiImage: image)
                    .resizable()
                    .overlay { Color.black.opacity(dark ? 0.1 : 0) }
                    .transition(.opacity)
                if video, !loading { PlayMark() }
            }
            if loading {
                (face?.image == nil ? Color.clear : Color.white.opacity(0.6)).overlay { Spinner(size: .small) }
                    .transition(.opacity)
            }
        }
        .animation(Motion.enter, value: face?.image == nil)
        .animation(Motion.enter, value: loading)
        .clipShape(shape)
        .overlay { shape.strokeBorder(dark ? Color.white.opacity(0.08) : Color.black.opacity(0.12), lineWidth: 0.5) }
        .background {
            // Two shadows, a sheet's own edge and the desk's: only paper
            // that is there throws them.
            if face?.image != nil {
                shape.fill(Color.white)
                    .shadow(color: .black.opacity(dark ? 0.35 : 0.06), radius: 1.5, y: 1)
                    .shadow(color: .black.opacity(dark ? 0.3 : 0.08), radius: 6, y: 3)
            }
        }
        .scaleEffect(pressed && !plain ? 0.97 : 1)
        .opacity(pressed && plain ? 0.7 : 1)
        .animation(Motion.press, value: pressed)
        .accessibilityHidden(true)
    }
}

private struct PlayMark: View {
    var body: some View {
        Circle().fill(Color.black.opacity(0.45)).frame(width: 28, height: 28).overlay {
            Image(systemName: "play.fill").font(.system(size: 11, weight: .semibold)).foregroundStyle(.white).offset(x: 1)
        }
    }
}

/// The finger lifts nothing but the sheet: its name stays put.
struct SheetStyle: ButtonStyle {
    func makeBody(configuration: Configuration) -> some View {
        configuration.label.environment(\.sheetPressed, configuration.isPressed)
    }
}

private struct SheetPressedKey: EnvironmentKey {
    static let defaultValue = false
}

extension EnvironmentValues {
    var sheetPressed: Bool {
        get { self[SheetPressedKey.self] }
        set { self[SheetPressedKey.self] = newValue }
    }
}
