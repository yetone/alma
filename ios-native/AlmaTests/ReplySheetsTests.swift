import SwiftUI
import UIKit
import XCTest
@testable import Alma

/// A file in a reply is its own first page (ReplySheets.swift).
@MainActor
final class ReplySheetsTests: XCTestCase {
    // MARK: shapes

    /// Sheets are as large as one another, whatever their shape.
    func testSheetsHaveOneSize() {
        let a4 = SheetShape.fit(FileFaces.a4, tall: 132)
        XCTAssertEqual(a4.height, 132)
        for ratio in [0.71, 1, 4.0 / 3, 16.0 / 9] as [CGFloat] {
            let s = SheetShape.fit(ratio, tall: 132)
            XCTAssertEqual(s.width * s.height, a4.width * a4.height, accuracy: a4.width * a4.height * 0.03, "\(ratio)")
            XCTAssertLessThanOrEqual(s.height, 132)
        }
    }

    func testAShelfFitsItsWidth() {
        for width in [288, 361, 398, 700] as [CGFloat] {
            for n in 1 ... 8 {
                let ratios = (0 ..< n).map { $0 % 3 == 1 ? 16.0 / 9 : FileFaces.a4 }
                let plan = ReplyShelf.rows(ratios, width: width)
                XCTAssertEqual(plan.rows.flatMap { $0 }, Array(0 ..< n), "all of them, in order")
                for row in plan.rows {
                    let w = row.reduce(0) { $0 + ReplyShelf.cell(ratios[$1], tall: plan.tall) } + plan.gap * CGFloat(row.count - 1)
                    XCTAssertLessThanOrEqual(w, width + 0.5, "\(n) in \(width)")
                }
            }
        }
        XCTAssertEqual(ReplyShelf.rows([FileFaces.a4, FileFaces.a4, FileFaces.a4], width: 361).rows.count, 1, "three pages stand in one row on a phone")
    }

    /// What was said of a file has room under its sheet.
    func testWordsHaveRoomUnderTheSheet() {
        func rows(_ n: Int, _ width: CGFloat, said: Bool = false, large: Bool = false) -> [[Int]] {
            ReplyShelf.rows(Array(repeating: FileFaces.a4, count: n), width: width, words: ReplyShelf.words(n, said: said, large: large)).rows
        }
        XCTAssertEqual(rows(1, 361), [[0]])
        XCTAssertEqual(rows(3, 361, said: true), [[0, 1], [2]], "two with a caption stand side by side on a phone")
        XCTAssertEqual(rows(2, 288, said: true), [[0], [1]])
        XCTAssertEqual(rows(2, 361, large: true), [[0], [1]], "large words have a row each")
        XCTAssertEqual(ReplyShelf.rows([FileFaces.a4], width: 361, words: .infinity).tall, ReplyShelf.tallest)
    }

    // MARK: a note's page

    func testANotesFirstLines() {
        let lines = NotePage.lines("---\ntitle: x\n---\n# Plan\n\n- **one**\n- two\n\n```\n  code\n```\n---\nEnd", kind: "md")
        XCTAssertEqual(lines.map(\.text).filter { !$0.isEmpty }, ["Plan", "•  one", "•  two", "  code", "End"].map { $0.trimmingCharacters(in: .whitespaces) })
        XCTAssertTrue(lines.first { $0.text == "Plan" }?.bold == true)
        XCTAssertTrue(lines.first { $0.text == "code" }?.mono == true)
        XCTAssertLessThanOrEqual(NotePage.lines(String(repeating: "a\n", count: 400), kind: "txt").count, 24)
    }

    // MARK: what is kept

    func testAFaceIsKeptAndDrawnAgain() throws {
        let page = Self.page(.white, CGSize(width: 210, height: 297))
        let blob = FileFaces.pack(try XCTUnwrap(page.pngData()), kind: "pdf", note: false, bytes: 1_234_567)
        let (image, bytes) = try XCTUnwrap(FileFaces.draw(blob))
        XCTAssertEqual(bytes, 1_234_567)
        XCTAssertEqual(image.size.width / image.size.height, 210 / 297, accuracy: 0.01)
        XCTAssertNotNil(FileFaces.draw(FileFaces.pack(Data("# Hi".utf8), kind: "md", note: true, bytes: 4)))
        XCTAssertNil(FileFaces.draw(FileFaces.pack(Data(), kind: "zip", note: false, bytes: 9)), "a file without a face is its size")
        XCTAssertNil(FileFaces.draw(Data([1, 2, 3])))
    }

    /// A path read from words is shown once the computer has said it is there,
    /// and at once when its chat is opened again.
    func testAGuessWaitsForTheComputer() throws {
        let dir = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        defer { try? FileManager.default.removeItem(at: dir) }
        let disk = DiskCache(directory: dir, capacity: 1 << 20)
        let defaults = try XCTUnwrap(UserDefaults(suiteName: "faces-\(UUID().uuidString)"))
        let guess = ReplyFile(name: "a.zip", route: AlmaAPI.fileRoute("/tmp/a.zip"), path: "/tmp/a.zip", guessed: true)
        let sent = ReplyFile(name: "a.zip", route: AlmaAPI.fileRoute("/tmp/a.zip"), path: "/tmp/a.zip")
        let faces = FileFaces(disk: disk, defaults: defaults)
        XCTAssertFalse(faces.isThere(guess, scope: "mac"))
        XCTAssertTrue(faces.isThere(sent, scope: "mac"), "one the agent sent is there")
        disk.store(FileFaces.pack(Data(), kind: "zip", note: false, bytes: 9), for: DiskCache.key("mac", "/tmp/a.zip", "face"))
        let again = FileFaces(disk: disk, defaults: defaults)
        XCTAssertTrue(again.isThere(guess, scope: "mac"))
        XCTAssertFalse(again.isThere(guess, scope: "other"), "another computer's is another file")
        XCTAssertFalse(again.isSheet(guess, scope: "mac"))
    }

    // MARK: for the eye

    private static func page(_ fill: UIColor, _ size: CGSize, title: String = "Annual plan", dark: Bool = false) -> UIImage {
        let format = UIGraphicsImageRendererFormat()
        format.scale = 2
        return UIGraphicsImageRenderer(size: size, format: format).image { c in
            fill.setFill()
            c.fill(CGRect(origin: .zero, size: size))
            let ink = dark ? UIColor.white : UIColor.black, m = size.width * 0.1
            (title as NSString).draw(in: CGRect(x: m, y: m * 1.3, width: size.width - 2 * m, height: 80),
                                     withAttributes: [.font: UIFont.systemFont(ofSize: size.width * 0.085, weight: .semibold), .foregroundColor: ink])
            ink.withAlphaComponent(0.35).setFill()
            var y = m * 1.3 + size.width * 0.2, i = 0
            while y < size.height - m {
                c.fill(CGRect(x: m, y: y, width: (size.width - 2 * m) * [1, 0.94, 0.98, 0.6][i % 4], height: size.width * 0.012))
                y += size.width * (i % 4 == 3 ? 0.075 : 0.036)
                i += 1
            }
        }
    }

    private static let reply = """
    三份都导出来了，正式版按你说的把第二章提到了前面：

    - 正式版：`/Users/me/Documents/年度 计划/2027 年度计划（终稿）v2.pdf`
    - 一页摘要：`/Users/me/Documents/年度 计划/一页摘要.pdf`
    - 演示：`~/Documents/年度 计划/计划.pptx`

    数字都来自 `/Users/me/Documents/年度 计划/数据.xlsx`，改动在 `src/plan.go:42`。
    """

    private func item(_ id: String, _ text: String) throws -> HerdrChatItem {
        try XCTUnwrap(HerdrChatItem(.object(["id": .string(id), "kind": .string(HerdrChatItem.Kind.assistant.rawValue), "text": .string(text)])))
    }

    func testRepliesShot() throws {
        let dir = "/tmp/reply-rows"
        try? FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
        let at = "/Users/me/Documents/年度 计划/"
        let faces = FileFaces.shared, app = AppModel()
        let scope = app.api(on: nil)?.scope ?? app.pairing?.id
        faces.put(Self.page(.white, CGSize(width: 210, height: 297), title: "2027\n年度计划"), bytes: 1_840_000, path: at + "2027 年度计划（终稿）v2.pdf", scope: scope)
        faces.put(Self.page(UIColor(white: 0.97, alpha: 1), CGSize(width: 210, height: 297), title: "摘要"), bytes: 212_000, path: at + "一页摘要.pdf", scope: scope)
        faces.put(Self.page(UIColor(white: 0.12, alpha: 1), CGSize(width: 320, height: 180), title: "Plan", dark: true), bytes: 9_300_000, path: "~/Documents/年度 计划/计划.pptx", scope: scope)
        faces.put(Self.page(.white, CGSize(width: 297, height: 210), title: "数据"), bytes: 48_000, path: at + "数据.xlsx", scope: scope)
        faces.put(NotePage.draw("# Release notes\n\nWhat changed since the last one.\n\n- Files show their first page\n- Everything else is a quiet line\n\n## Phones\n\nBoth follow this week.", kind: "md"),
                  bytes: 1_900, path: "/Users/me/Desktop/notes.md", scope: scope)
        faces.put(nil, bytes: 4_000_000, path: "/tmp/logs.zip", scope: scope)
        let items = try [
            item("many", Self.reply),
            item("one", "写好了：`/Users/me/Desktop/notes.md`"),
            item("none", "The logs are in /tmp/logs.zip if you want them."),
        ]
        for (width, size, name) in [(393.0, DynamicTypeSize.large, "393"), (320, .large, "320"), (393, .accessibility2, "ax2")] {
            for style in [UIUserInterfaceStyle.dark, .light] {
                let scene = try XCTUnwrap(UIApplication.shared.connectedScenes.first as? UIWindowScene)
                let w = UIWindow(windowScene: scene)
                w.overrideUserInterfaceStyle = style
                w.frame = CGRect(x: 0, y: 0, width: width, height: size == .large ? 1400 : 2700)
                w.rootViewController = UIHostingController(rootView: VStack(alignment: .leading, spacing: 18) {
                    ForEach(items) { AgentChatItemView(item: $0) }
                    ReplyFiles(files: [ReplyFile(name: "notes.md", route: "/x", path: "/Users/me/Desktop/notes.md", caption: "这一版的更新说明，中英各一份")])
                    Spacer(minLength: 0)
                }
                .padding(.horizontal, 16)
                .padding(.top, 20)
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                .background(Theme.Palette.background)
                .ignoresSafeArea()
                .environment(\.dynamicTypeSize, size)
                .environment(\.herdrFolder, "/Users/me/workspace/app")
                .environment(app))
                w.makeKeyAndVisible()
                RunLoop.main.run(until: Date().addingTimeInterval(0.8))
                w.layoutIfNeeded()
                let img = UIGraphicsImageRenderer(bounds: w.bounds).image { _ in w.drawHierarchy(in: w.bounds, afterScreenUpdates: true) }
                try? img.pngData()?.write(to: URL(fileURLWithPath: "\(dir)/sheets-\(name)-\(style == .dark ? "dark" : "light").png"))
                w.isHidden = true
            }
        }
    }
}
