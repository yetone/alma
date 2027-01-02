import SwiftUI
import UIKit
import XCTest
@testable import Alma

/// What a chat shows between its words is a line of the page
/// (ReplyRows.swift): a herdr chat, a page, a background job, a command, a
/// file without a face. A file with one is its own first page
/// (ReplySheetsTests).
@MainActor
final class ReplyRowsTests: XCTestCase {
    private struct Thing: Identifiable { let id: String; var row = true }

    func testNeighboursStandTogetherAndPicturesAlone() {
        let runs = ReplyRow.runs([Thing(id: "a"), Thing(id: "b"), Thing(id: "p", row: false), Thing(id: "q", row: false), Thing(id: "c")], isRow: \.row)
        XCTAssertEqual(runs.map { $0.items.map(\.id) }, [["a", "b"], ["p"], ["q"], ["c"]])
        XCTAssertEqual(runs.map(\.rows), [true, false, false, true])
        // One more file leaves the run where it was.
        XCTAssertEqual(ReplyRow.runs([Thing(id: "a")], isRow: \.row).map(\.id), ReplyRow.runs([Thing(id: "a"), Thing(id: "b")], isRow: \.row).map(\.id))
        XCTAssertTrue(ReplyRow.runs([Thing](), isRow: \.row).isEmpty)
    }

    // MARK: every kind, for the eye and for its height

    private static func pane(_ id: String, _ agent: String, _ status: String, _ title: String, cwd: String = "/Users/me/workspace/projects/alma") -> HerdrPane? {
        HerdrPane(.object([
            "pane_id": .string(id), "workspace_id": "w1", "tab_id": "t1", "cwd": .string(cwd), "agent": .string(agent),
            "turn_title": .string(title), "agent_status": .string(status),
            "last_active": .number((Date.now.timeIntervalSince1970 - 7200) * 1000),
        ]))
    }

    private static func herdr(_ agent: String, _ status: String, _ title: String, workspace: String = "alma", cwd: String = "/Users/me/workspace/projects/alma",
                              gone: Bool = false) -> HerdrCardFace {
        HerdrCardFace(made: HerdrChatMade(paneID: "w1:\(title)", agent: agent, workspace: workspace, reused: false),
                      pane: gone ? nil : pane("w1:\(title)", agent, status, title, cwd: cwd), gone: gone)
    }

    private static func job(_ input: [String: JSONValue], result: String, seconds: Double) -> HerdrToolCall? {
        HerdrToolCall(.object([
            "id": "j", "name": "Bash", "input": .object(input), "result": .string(result), "done": true,
            "started_at": .string(ISO8601DateFormatter().string(from: Date(timeIntervalSince1970: 1_798_700_000 - seconds))),
        ]))
    }
    private static let ended = Date(timeIntervalSince1970: 1_798_700_000)

    private struct Face: Identifiable { let id: Int; let view: HerdrCardFace }

    @ViewBuilder
    private static var everything: some View {
        ReplyRows([
            Face(id: 0, view: herdr("claude", "working", "修复右侧竖排图标栏重叠")),
            Face(id: 1, view: herdr("codex", "blocked", "Fix the session chip opening the wrong herdr pane", cwd: "/Users/me/alma-wt-chip")),
            Face(id: 2, view: herdr("pi", "done", "Release notes")),
            Face(id: 3, view: herdr("claude", "idle", "Login timeout")),
            Face(id: 4, view: herdr("claude", "idle", "Old chat", gone: true)),
        ]) { $0.view }
        EndResourceCards(resources: [
            EndResource(["type": "file", "path": "/Users/me/report.pdf", "description": "Q3 sales by region, with the two outliers explained"]),
            EndResource(["type": "file", "path": "/Users/me/a-very-long-file-name-of-a-spreadsheet-that-does-not-fit-2026-12-31.xlsx"]),
            EndResource(["type": "file", "path": "/Users/me/logs.zip", "description": "The logs of the last run"]),
            EndResource(["type": "website", "target": "https://alma.now/docs", "title": "Alma docs"]),
        ].compactMap { $0 })
        ReplyAside(title: "Recap", symbol: "clock.arrow.circlepath") {
            Text("The card work is on main; the phones are next. Two tests were red before it.").font(.footnote)
        }
        BackgroundEventCard(event: BackgroundEvent(#"Background command "Run the phone tests" completed (exit code 0)"#)!, time: ended,
                            job: job(["command": "xcodebuild test"], result: "ok", seconds: 272))
        BackgroundEventCard(event: BackgroundEvent(#"Background command "Build the Android release and sign it" failed (exit code 1)"#)!, time: ended,
                            job: job(["command": "gradlew assembleRelease"], result: "no", seconds: 31))
        BackgroundEventCard(event: BackgroundEvent(#"Agent "Read the docs" is waiting on its own background work"#)!, time: ended,
                            job: job(["prompt": "Read them", "agent": "explore", "model": "anthropic/claude-haiku-5-5"], result: "", seconds: 0))
        BackgroundEventCard(event: BackgroundEvent(#"Background command "gh run watch" stopped"#)!, time: ended, job: nil)
        CommandCard(command: SlashCommand("/loop 5m check the deploy and tell me when all four platforms are out")!, time: ended)
        CommandCard(command: SlashCommand("/compact")!, time: ended)
        FileChip(name: "invoice-2026-12.pdf", mediaType: "application/pdf").frame(maxWidth: .infinity, alignment: .trailing)
        FileChip(name: "a-very-long-file-name-of-a-spreadsheet-that-does-not-fit.xlsx", mediaType: "", loading: true, note: "12 MB / 80 MB")
            .frame(maxWidth: .infinity, alignment: .trailing)
        // In a bot chat the bubble is the surface.
        ChatFilePart(part: Part(.object(["type": "file", "url": "/api/gallery/cache/plan.pdf", "mediaType": "application/pdf", "filename": "plan-2027.pdf"])), look: .bubble(Theme.Bubble.userText))
            .padding(.horizontal, 12).padding(.vertical, 6)
            .background(Theme.Bubble.user, in: RoundedRectangle(cornerRadius: 16, style: .continuous))
            .frame(maxWidth: .infinity, alignment: .trailing)
    }

    private func window<V: View>(_ width: CGFloat, _ height: CGFloat, _ style: UIUserInterfaceStyle, _ view: V) throws -> UIWindow {
        let scene = try XCTUnwrap(UIApplication.shared.connectedScenes.first as? UIWindowScene)
        let window = UIWindow(windowScene: scene)
        window.overrideUserInterfaceStyle = style
        window.frame = CGRect(x: 0, y: 0, width: width, height: height)
        window.rootViewController = UIHostingController(rootView: view.environment(AppModel()))
        window.makeKeyAndVisible()
        RunLoop.main.run(until: Date().addingTimeInterval(0.6))
        window.layoutIfNeeded()
        return window
    }

    /// Screenshots of every kind of row, both appearances, and the largest text.
    func testEveryKindShot() throws {
        let dir = "/tmp/reply-rows"
        try? FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
        for (width, size, name) in [(393.0, DynamicTypeSize.large, "393"), (320, .large, "320"), (393, .accessibility2, "ax2")] {
            for style in [UIUserInterfaceStyle.dark, .light] {
                let height: CGFloat = size == .large ? 1400 : 2600
                let w = try window(width, height, style, VStack(alignment: .leading, spacing: 14) {
                    Self.everything
                    Spacer(minLength: 0)
                }
                .padding(.horizontal, 16)
                .padding(.top, 20)
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                .background(Theme.Palette.background)
                .ignoresSafeArea()
                .environment(\.dynamicTypeSize, size))
                let img = UIGraphicsImageRenderer(bounds: w.bounds).image { _ in w.drawHierarchy(in: w.bounds, afterScreenUpdates: true) }
                try? img.pngData()?.write(to: URL(fileURLWithPath: "\(dir)/\(name)-\(style == .dark ? "dark" : "light").png"))
                w.isHidden = true
            }
        }
    }

    private final class Box { var heights: [String: CGFloat] = [:] }

    /// A closed line is as tall whatever its kind and however long its words;
    /// an agent says how it stands under its name.
    func testAClosedRowIsOneLine() throws {
        let box = Box()
        func measured<V: View>(_ name: String, _ view: V) -> some View {
            view.onGeometryChange(for: CGFloat.self) { $0.size.height } action: { box.heights[name] = $0 }
        }
        let long = String(repeating: "long words ", count: 20)
        let w = try window(320, 900, .light, ScrollView { VStack(alignment: .leading, spacing: 8) {
            measured("herdr", ReplyRows([Face(id: 0, view: Self.herdr("claude", "working", long))]) { $0.view })
            measured("two herdr", ReplyRows([Face(id: 0, view: Self.herdr("claude", "working", long)), Face(id: 1, view: Self.herdr("claude", "idle", "x"))]) { $0.view })
            measured("file", SentFileCard(name: long + ".pdf", route: "/api/x"))
            measured("job", BackgroundEventCard(event: BackgroundEvent("Background command \"\(long)\" failed (exit code 1)")!, time: Self.ended, job: nil))
            measured("command", CommandCard(command: SlashCommand("/loop 5m \(long)")!, time: Self.ended))
            measured("chip", FileChip(name: long + ".pdf", mediaType: ""))
        } })
        defer { w.isHidden = true }
        for name in ["file", "job", "command"] {
            XCTAssertEqual(try XCTUnwrap(box.heights[name], name), 40, accuracy: 0.6, name)
        }
        XCTAssertEqual(try XCTUnwrap(box.heights["chip"]), 44, accuracy: 0.6)
        let herdr = try XCTUnwrap(box.heights["herdr"])
        XCTAssertEqual(herdr, 54, accuracy: 3)
        XCTAssertEqual(try XCTUnwrap(box.heights["two herdr"]), herdr * 2, accuracy: 0.6)
    }
}
