@testable import Alma
import SwiftUI
import UIKit
import XCTest

/// The chat ends on a reply a failure cut off (postmortem/882): a reply of
/// steps alone draws no bubble in a messenger transcript, so the list itself
/// says the reply was cut.
final class CutReplyTests: XCTestCase {
    private func message(_ id: String, role: String = "assistant", parts: [JSONValue], metadata: [String: JSONValue] = [:]) -> ChatMessage {
        ChatMessage(.object([
            "id": .string(id), "threadId": "th_main",
            "message": ["role": .string(role), "parts": .array(parts)],
            "metadata": .object(metadata),
            "createdAt": "2027-01-02T04:29:00Z",
        ]))!
    }

    private func text(_ s: String) -> JSONValue { ["type": "text", "text": .string(s)] }
    private let thought: JSONValue = ["type": "reasoning", "text": "hm"]
    private func bash(_ state: String) -> JSONValue {
        ["type": "tool-Bash", "toolCallId": "c1", "state": .string(state), "input": ["command": "alma herdr new"]]
    }

    private var asked: ChatMessage { message("u1", role: "user", parts: [text("去修一下")]) }
    private var cut: ChatMessage { message("b1", parts: [thought, bash("output-available")], metadata: ["turnEndReason": "error"]) }

    private func of(_ messages: [ChatMessage], generating: Bool = false, lastError: String? = nil, room: Bool = false) -> CutReply? {
        CutReply.of(messages, generating: generating, lastError: lastError, room: room)
    }

    func testAReplyOfStepsAloneIsSaidToBeCut() {
        XCTAssertFalse(BotIMLayout.draws(cut), "no bubble: the row is the only word of it")
        XCTAssertEqual(of([asked, cut]), .goOn, "its step is done, so go on rather than do it twice")
        XCTAssertEqual(of([asked, cut], room: true), .roomTurn)
    }

    func testAReplyThatDidNothingIsAnsweredAgain() {
        XCTAssertEqual(of([asked, message("b1", parts: [thought], metadata: ["turnEndReason": "error"])]), .again)
        XCTAssertEqual(of([asked, message("b1", parts: [bash("input-available")], metadata: ["turnEndReason": "error"])]), .again)
        XCTAssertEqual(of([asked, message("b1", parts: [text("half an ans")], metadata: ["turnEndReason": "error"])]), .again)
    }

    func testSaysItOnceAndOnlyOfAFailure() {
        XCTAssertNil(of([asked, cut], generating: true), "the next attempt is running")
        XCTAssertNil(of([asked, cut], lastError: "terminated"), "the error's own row is up")
        for end in ["stop", "length", "abort"] {
            XCTAssertNil(of([asked, message("b1", parts: [bash("output-available")], metadata: ["turnEndReason": .string(end)])]), end)
        }
        XCTAssertNil(of([asked, message("b1", parts: [bash("output-available")], metadata: ["turnEndReason": "error", "stopped": true])]), "the person stopped it")
        XCTAssertNil(of([asked, message("genfail-1", parts: [text("rate limited")], metadata: ["turnEndReason": "error"])]), "the row is the error")
        XCTAssertNil(of([]))
    }

    func testGoesWhenTheChatGoesOn() {
        XCTAssertNil(of([asked, cut, message("b2", parts: [text("修好了")])]))
        XCTAssertNil(of([asked, cut, message("u2", role: "user", parts: [text("?")])]))
    }

    /// Her hourly look around finds nothing to say: the person still waits.
    func testASilentTurnAfterItIsNoAnswer() {
        let nudge = message("n1", role: "user", parts: [text("[System: look around]")], metadata: ["personalNudge": true])
        let silent = message("s1", parts: [text("(no output)")], metadata: ["turnEndReason": "stop"])
        XCTAssertEqual(of([asked, cut, nudge, silent]), .goOn)
        let untouched = message("b1", parts: [thought], metadata: ["turnEndReason": "error"])
        XCTAssertEqual(of([asked, untouched, nudge, silent]), .goOn, "answering the last row again would answer the nudge")
    }

    /// The whole page of it, for the eye:
    /// /tmp/alma-cut-reply/personal-{light,dark}.png on the simulator's host.
    @MainActor
    func testThePageShots() async throws {
        let dir = "/tmp/alma-cut-reply"
        try? FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
        let tid = "cut-reply-\(UUID().uuidString.prefix(8))"
        func row(_ id: String, _ role: String, _ parts: [[String: Any]], _ metadata: [String: Any] = [:]) -> [String: Any] {
            ["id": id, "threadId": tid, "metadata": metadata, "createdAt": "2027-01-02T04:29:00.000Z",
             "message": ["id": id, "role": role, "parts": parts]]
        }
        let messages = [
            row("u0", "user", [["type": "text", "text": "早"]]),
            row("b0", "assistant", [["type": "text", "text": "早，今天有什么要我做的？"]], ["turnEndReason": "stop"]),
            row("u1", "user", [["type": "text", "text": "开个新会话把这个 bug 修一下"]]),
            row("b1", "assistant", [["type": "tool-Bash", "toolCallId": "c1", "state": "output-available",
                                     "input": ["command": "alma herdr new"], "output": ["exitCode": 1]]], ["turnEndReason": "error"]),
        ]
        let body = try JSONSerialization.data(withJSONObject: [
            "id": tid, "title": "Alma", "model": "p:m", "isGenerating": false, "isFavorited": false, "isIncognito": false,
            "createdAt": "2027-01-01T00:00:00.000Z", "updatedAt": "2027-01-02T04:29:00.000Z",
            "metadata": ["activePath": messages.map { $0["id"]! }], "messages": messages,
        ] as [String: Any])
        let app = AppModel()
        app.useBackendForTesting(OneThreadBackend(body: body))
        let model = app.threadModel(for: tid)
        for _ in 0..<100 where !model.loaded { try await Task.sleep(for: .milliseconds(100)) }
        XCTAssertEqual(CutReply.of(model.messages, generating: model.isGenerating, lastError: model.lastError, room: false), .goOn)
        let scene = try XCTUnwrap(UIApplication.shared.connectedScenes.first as? UIWindowScene)
        for style in [UIUserInterfaceStyle.light, .dark] {
            let window = UIWindow(windowScene: scene)
            window.overrideUserInterfaceStyle = style
            window.rootViewController = UIHostingController(rootView: NavigationStack {
                ChatView(model: model).environment(\.personalChat, true).toolbar(.hidden, for: .navigationBar)
            }.environment(app))
            window.makeKeyAndVisible()
            try await Task.sleep(for: .seconds(2))
            let img = UIGraphicsImageRenderer(bounds: window.bounds).image { _ in window.drawHierarchy(in: window.bounds, afterScreenUpdates: true) }
            try img.pngData()?.write(to: URL(fileURLWithPath: "\(dir)/personal-\(style == .dark ? "dark" : "light").png"))
            window.isHidden = true
        }
    }

    private final class OneThreadBackend: Backend, @unchecked Sendable {
        let body: Data
        init(body: Data) { self.body = body }
        var displayName: String { "fake" }
        var isEncrypted: Bool { true }
        func request(_ method: String, _ path: String, headers: [String: String], body: Data?) async throws -> HTTPResponse {
            if method == "GET", path.hasPrefix("/api/threads/") { return HTTPResponse(status: 200, headers: [:], body: self.body) }
            return HTTPResponse(status: 404, headers: [:], body: Data(#"{"error":"nope"}"#.utf8))
        }
        func stream(_ method: String, _ path: String, headers: [String: String], body: Data?) async throws -> (RelayResponseHead, AsyncThrowingStream<Data, Error>) {
            throw RelayError.notConnected
        }
        func socket(path: String) async throws -> any BackendSocket { throw RelayError.notConnected }
        func shutdown() async {}
    }
}
