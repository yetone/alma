import SwiftUI
import UIKit
import XCTest
@testable import Alma

/// What a chat waits on can be allowed in it, whichever tool asked
/// (postmortem/540): an ACP agent's request in the personal chat, which
/// draws no steps, and one whose call is on no row of an ordinary chat.
@MainActor
final class ComposerApprovalsTests: XCTestCase {
    private static var apps: [AppModel] = []
    private var window: UIWindow?

    override func tearDown() {
        window?.isHidden = true
        window = nil
        super.tearDown()
    }

    private func ask(
        _ id: String,
        thread: String?,
        call: String? = nil,
        title: String = "Allow ACP Tool Permission?",
        command: String? = nil,
        description: String? = nil,
        message: String? = "ACP requested permission for tool: Write"
    ) throws -> PendingApproval {
        var meta: [String: JSONValue] = [:]
        if let call { meta["toolCallId"] = .string(call) }
        if let command { meta["command"] = .string(command) }
        if let description { meta["description"] = .string(description) }
        var o: [String: JSONValue] = [
            "requestId": .string(id), "title": .string(title), "type": "warning",
            "metadata": .object(meta),
        ]
        if let message { o["message"] = .string(message) }
        if let thread { o["threadId"] = .string(thread) }
        return try XCTUnwrap(PendingApproval(.object(o)))
    }

    func testAChatShowsAllItWaitsOnWhateverStepAsked() throws {
        let all = [try ask("a", thread: "other"), try ask("b", thread: "t"), try ask("c", thread: "t", call: "x"), try ask("d", thread: nil)]
        XCTAssertEqual(ComposerApprovals.waiting(all, threadId: "t").map(\.requestId), ["b", "c"])
        XCTAssertTrue(ComposerApprovals.waiting(all, threadId: "quiet").isEmpty)
        XCTAssertEqual(all[1].message, "ACP requested permission for tool: Write")
        XCTAssertNil(all[1].command)
    }

    func testItsOwnComeBeforeItsBackgroundRuns() throws {
        let all = [try ask("run", thread: "r"), try ask("own", thread: "main"), try ask("else", thread: "x")]
        XCTAssertEqual(ComposerApprovals.waiting(all, threadId: "main") { $0 == "r" }.map(\.requestId), ["own", "run"])
        XCTAssertEqual(ComposerApprovals.waiting(all, threadId: "main") { $0 == "main" }.map(\.requestId), ["own"], "never the same one twice")
    }

    func testAnAgentsRequestInThePersonalChat() async throws {
        try await card(personal: true, state: "input-available", call: "c1")
    }

    func testACommandInThePersonalChat() async throws {
        try await card(personal: true, state: "approval-requested", call: "c1")
    }

    func testASubagentsRequestInAChat() async throws {
        try await card(personal: false, state: "input-available", call: "not-here")
    }

    /// A long command and description: the card scrolls, clear of the header,
    /// and Deny and Allow stay over the composer.
    func testALongOneStaysOnTheScreen() async throws {
        let (app, cv, id) = try await chat(personal: true, state: "approval-requested")
        let body = (1...80).map { "echo 'line \($0) of a very long command waiting for approval'" }.joined(separator: "\n")
        app.devSeedPending(approvals: [
            try ask("long", thread: id, call: "c1", title: "Allow Bash Command?", command: body, description: "Execute: \(body)", message: nil),
        ])
        try await Task.sleep(for: .seconds(1.5))
        let window = try XCTUnwrap(window)
        let bottom = cv.adjustedContentInset.bottom
        XCTAssertGreaterThan(bottom, window.bounds.height / 2, "it takes the room there is")
        XCTAssertLessThan(bottom, window.bounds.height - cv.adjustedContentInset.top, "and no more")
    }

    /// The room over the page's end grows by the card, and goes back once
    /// it is answered.
    private func card(personal: Bool, state: String, call: String) async throws {
        let (app, cv, id) = try await chat(personal: personal, state: state)
        let before = cv.adjustedContentInset.bottom
        app.devSeedPending(approvals: [try ask("r1", thread: id, call: call)])
        try await Task.sleep(for: .seconds(1.5))
        let asking = cv.adjustedContentInset.bottom
        XCTAssertGreaterThan(asking, before + 100, "no card over the composer")
        app.devSeedPending()
        try await Task.sleep(for: .seconds(1.5))
        XCTAssertEqual(cv.adjustedContentInset.bottom, before, accuracy: 1, "gone once answered")
    }

    private func chat(personal: Bool, state: String) async throws -> (AppModel, ChatListCollectionView, String) {
        let app = AppModel()
        Self.apps.append(app)
        let id = "ask-\(personal)-\(state)-\(name.hashValue)"
        let model = app.threadModel(for: id)
        let thread = try XCTUnwrap(ChatThread(["id": .string(id), "title": "Ask", "createdAt": "2026-12-20T10:00:00.000Z",
                                               "updatedAt": "2026-12-20T10:00:00.000Z", "isGenerating": true]))
        let said = try XCTUnwrap(ChatMessage(["id": "u", "threadId": .string(id), "createdAt": "2026-12-20T10:00:00.000Z",
                                              "message": ["role": "user", "parts": .array([["type": "text", "text": "Write the file"]])]]))
        let step = try XCTUnwrap(ChatMessage(["id": "a", "threadId": .string(id), "createdAt": "2026-12-20T10:00:01.000Z",
                                              "message": ["role": "assistant", "parts": .array([[
                                                  "type": "tool-Bash", "toolCallId": "c1", "state": .string(state), "input": ["command": "ls"],
                                              ]])]]))
        model.devSeed(thread: thread, messages: [said, step], generating: true)
        let scene = try XCTUnwrap(UIApplication.shared.connectedScenes.first as? UIWindowScene)
        let window = UIWindow(windowScene: scene)
        window.rootViewController = UIHostingController(
            rootView: NavigationStack { ChatView(model: model).environment(\.personalChat, personal) }.environment(app))
        window.makeKeyAndVisible()
        self.window = window
        window.layoutIfNeeded()
        func list(in view: UIView) -> ChatListCollectionView? {
            (view as? ChatListCollectionView) ?? view.subviews.lazy.compactMap(list).first
        }
        let cv = try XCTUnwrap(list(in: window))
        try await Task.sleep(for: .seconds(2))
        return (app, cv, id)
    }
}
