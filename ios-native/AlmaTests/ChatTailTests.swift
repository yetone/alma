import XCTest
@testable import Alma

final class ChatTailTests: XCTestCase {
    /// ChatView takes the stamp set once per render and hands it to every
    /// row; this pins what that one walk yields.
    func testStampsOpenTheConversationAndFollowAQuietHalfHour() {
        func at(_ id: String, _ minutes: Int, _ role: MessageRole = .user) -> ChatMessage {
            let iso = ISO8601DateFormatter().string(from: Date(timeIntervalSince1970: 1_800_000_000 + Double(minutes) * 60))
            return ChatMessage(.object(["id": .string(id), "createdAt": .string(iso), "message": .object(["role": .string(role.rawValue), "parts": [["type": "text", "text": "hi"]]])]))!
        }
        let m = [at("a", 0), at("b", 5, .assistant), at("c", 40), at("d", 69, .assistant), at("e", 100)]
        XCTAssertEqual(PersonalStamp.stamped(m), ["a", "c", "e"])
        XCTAssertEqual(PersonalStamp.stamped([ChatMessage]()), [])
    }

    /// The personal conversation keeps its newest message on the composer
    /// after a send: no hold, so putting the keyboard away leaves no blank
    /// under it. Agent chats keep the held exchange.
    func testOnlyAgentChatsHoldTheSentExchange() {
        XCTAssertFalse(ChatView.holdsSentExchange(personal: true))
        XCTAssertTrue(ChatView.holdsSentExchange(personal: false))
    }

    func testSendPinsOnceAfterApplyingItsOwnRows() throws {
        let chat = URL(fileURLWithPath: #filePath)
            .deletingLastPathComponent().deletingLastPathComponent()
            .appendingPathComponent("Alma/Chat")
        let view = try String(contentsOf: chat.appendingPathComponent("ChatView.swift"), encoding: .utf8)
        let list = try String(contentsOf: chat.appendingPathComponent("ChatCollectionView.swift"), encoding: .utf8)
        XCTAssertTrue(view.contains("sendTick: model.sendTick"))
        XCTAssertFalse(view.contains("listController.onSend("))
        XCTAssertFalse(list.contains("pendingHoldAfterSend"))
        XCTAssertTrue(list.contains("guard !applyingSend else { return }"))
        XCTAssertEqual(list.components(separatedBy: "handleSend(holdsExchange:").count - 1, 2) // declaration and one call

        let start = try XCTUnwrap(list.range(of: "func apply(from view: ChatCollectionView)"))
        let end = try XCTUnwrap(list[start.upperBound...].range(of: "private func syncTouchRipplesAttachment"))
        var apply = list[start.upperBound..<end.lowerBound]
        for step in ["if lastSendTick == nil || switchedThread", "lastSendTick = view.sendTick",
                     "refreshDerivedMetadata(", "guard isViewLoaded",
                     "applyingSend = !nextItems.isEmpty && lastSendTick != view.sendTick",
                     "appliedItems = nextItems", "if applyingSend {", "lastSendTick = view.sendTick",
                     "handleSend(holdsExchange: ChatView.holdsSentExchange(personal: view.env.personalChat))",
                     "} else if !hasInitiallyPositioned", "followActiveTarget("] {
            let match = try XCTUnwrap(apply.range(of: step), "Missing or out of order: \(step)")
            apply = apply[match.upperBound...]
        }
    }

    /// ChatView must stay backed by the flat UICollectionView list and never
    /// regress to SwiftUI's LazyVStack + eager-tail split.
    func testChatViewUsesFlatCollectionView() throws {
        let url = URL(fileURLWithPath: #filePath)
            .deletingLastPathComponent().deletingLastPathComponent()
            .appendingPathComponent("Alma/Chat/ChatView.swift")
        let src = try String(contentsOf: url, encoding: .utf8)
        XCTAssertTrue(src.contains("ChatCollectionView("))
        XCTAssertFalse(src.contains("LazyVStack("), "ChatView must not regress to SwiftUI LazyVStack")
        XCTAssertFalse(src.contains("rescueBlankRows"), "ChatView must not tear down and recreate the list to hide blank rows")
    }
}
