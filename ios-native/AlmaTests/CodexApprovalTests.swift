@testable import Alma
import XCTest

/// Real Codex panes in desktop-native/internal/herdr/testdata/codex-screens;
/// approvals.json there says what each asks. Desktop's
/// prompt_codexapproval_test.go and Android's CodexApprovalTest read the same.
@MainActor
final class CodexApprovalTests: XCTestCase {
    private struct Want: Decodable {
        var question: String
        var detail: [String]
        var command: String?
        var files: [String]?
        var options: [String]
    }

    private func fixture(_ name: String) throws -> String {
        try String(contentsOf: URL(fileURLWithPath: #filePath)
            .deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()
            .appendingPathComponent("desktop-native/internal/herdr/testdata/codex-screens/\(name)"), encoding: .utf8)
    }

    func testReadsRealScreens() throws {
        let screens = try JSONDecoder().decode([String: Want].self, from: Data(fixture("approvals.json").utf8))
        XCTAssertGreaterThanOrEqual(screens.count, 8)
        for (name, want) in screens {
            let p = try XCTUnwrap(PendingPrompt.parse(fixture("\(name).txt")), name)
            let c = try XCTUnwrap(p.context, name)
            XCTAssertEqual(p.question, want.question, name)
            XCTAssertEqual(c.detail, want.detail, name)
            XCTAssertEqual(c.command, want.command, name)
            XCTAssertEqual(c.raw, want.files?.joined(separator: "\n"), name)
            XCTAssertEqual(p.options.map(\.label), want.options, name)
            XCTAssertTrue(c.untitled && !c.clipped && c.title.isEmpty, name)
            XCTAssertEqual(p.cursor, 0, name)
            XCTAssertTrue(p.cancel, name)
        }
    }

    /// A panel taller than the screen: what is left of it is the command.
    func testTallerThanTheScreen() throws {
        let rows = try fixture("approve-long.txt").components(separatedBy: "\n")
        let at = try XCTUnwrap(rows.firstIndex { $0.hasPrefix("  $ ") })
        let cut = try XCTUnwrap(PendingPrompt.parse(rows[(at + 1)...].joined(separator: "\n")))
        XCTAssertNil(cut.question)
        XCTAssertEqual(cut.context, .init(title: "", command: "chmod +x /tmp/script.sh && /tmp/script.sh --prefix /usr/local --with-everything", clipped: true))
        // Only the question is off the top.
        let whole = try XCTUnwrap(PendingPrompt.parse(rows[at...].joined(separator: "\n"))?.context)
        XCTAssertFalse(whole.clipped)
        XCTAssertEqual(whole.command?.hasPrefix("curl -s https://"), true)
    }

    private let choices = "\n\n› 1. Yes, just this once (y)\n  2. Yes, and allow this host for this conversation (a)\n  3. No, and tell Codex what to do differently (esc)\n\n  Press enter to confirm or esc to cancel\n"

    func testOtherQuestions() throws {
        let net = try XCTUnwrap(PendingPrompt.parse("• Working on it\n\n  Do you want to approve network access to\n  \"example.com\"?\n\n  Reason: 下载依赖需要访问\n  外网，沙箱里没有网络。\n\n  Thread: helper" + choices))
        XCTAssertEqual(net.question, "Do you want to approve network access to \"example.com\"?")
        XCTAssertEqual(net.context?.detail, ["下载依赖需要访问外网，沙箱里没有网络。", "Thread: helper"])
        // One not heard of is read by its shape alone, as before.
        let other = try XCTUnwrap(PendingPrompt.parse("• Working on it\n\n  Foo needs your approval.\n\n  Reason: because" + choices))
        XCTAssertEqual(other.question, "Reason: because")
        XCTAssertEqual(other.context?.raw?.contains("Foo needs your approval."), true)
        // Claude Code's is not Codex's, whatever its command says.
        let claude = try XCTUnwrap(PendingPrompt.parse("  Would you like to run the following command?\n\n  $ ls\n\n Do you want to proceed?\n ❯ 1. Yes\n   2. No, and tell Claude what to do differently (esc)\n"))
        XCTAssertEqual(claude.question, "Do you want to proceed?")
    }

    /// The transcript's own call adds no heading under a question that
    /// already names the command.
    func testAligned() throws {
        let run = "rm -rf build && pnpm build:server 2>&1 | tail -20"
        let call = try XCTUnwrap(HerdrToolCall(.object(["id": .string("1"), "name": .string("Bash"), "input": .object(["command": .string(run)])])))
        let p = try XCTUnwrap(PendingPrompt.parse(fixture("approve-run.txt"))).aligned(with: [call])
        XCTAssertEqual(p.context?.title, "")
        XCTAssertEqual(p.context?.command, run)
    }
}
