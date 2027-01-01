import XCTest
@testable import Alma

/// Dim's recorded screens, and what the server reads off them
/// (server-go/internal/herdr/dimprompt_test.go): every client reads the same.
final class DimPromptTests: XCTestCase {
    private struct Case: Decodable {
        struct Want: Decodable {
            struct Choice: Decodable {
                var number: String
                var label: String
                var detail: String?
                var selected: Bool?
                var checked: Bool?
                var keys: [[String]]?
                var erase: Int?
                var done: [[String]]?
            }
            var question: String
            var title: String?
            var detail: [String]?
            var command: String?
            var options: [Choice]
            var submit: String?
            var submitKeys: [[String]]?
        }
        var name: String
        var screen: String?
        var want: Want?
    }

    func testReadsWhatTheServerReads() throws {
        let dir = URL(fileURLWithPath: #filePath)
            .deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()
            .appendingPathComponent("server-go/internal/herdr/testdata/dimscreens")
        let list = try JSONDecoder().decode([Case].self, from: Data(contentsOf: dir.appendingPathComponent("want.json")))
        XCTAssertGreaterThan(list.count, 30)
        for c in list {
            let screen = try c.screen ?? String(contentsOf: dir.appendingPathComponent("\(c.name).txt"), encoding: .utf8)
            let p = PendingPrompt.parse(screen)
            guard let w = c.want else {
                XCTAssertNil(p, c.name)
                continue
            }
            XCTAssertTrue(PendingPrompt.screenDialog(screen), c.name)
            XCTAssertFalse(PendingPrompt.inputBoxShows(screen), c.name)
            guard let p else {
                XCTFail("\(c.name): no prompt")
                continue
            }
            XCTAssertEqual(p.question, w.question, c.name)
            XCTAssertEqual(p.context?.title ?? "", w.title ?? "", c.name)
            XCTAssertEqual(p.context?.command, w.command, c.name)
            XCTAssertEqual(p.context?.detail ?? [], w.detail ?? [], c.name)
            XCTAssertEqual(p.submit?.label, w.submit, c.name)
            XCTAssertEqual(p.submitKeys, w.submitKeys, c.name)
            let want = w.options.map { o in
                PendingPrompt.Option(
                    number: o.number, label: o.label, selected: o.selected ?? false, checked: o.checked, detail: o.detail, keys: o.keys,
                    write: o.done.map { PendingPrompt.Write(erase: o.erase ?? 0, done: $0) })
            }
            XCTAssertEqual(p.options, want, c.name)
            XCTAssertEqual(p.cursor, want.lastIndex { $0.selected }, c.name)
            for (i, o) in p.options.enumerated() { XCTAssertEqual(p.isFreeText(i), o.write != nil, "\(c.name): \(o.label)") }
        }
    }
}
