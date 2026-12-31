import XCTest
@testable import Alma

/// The silent push of the inbox: what it says, whose notifications it takes
/// off the phone, and the number on the icon over several computers.
@MainActor
final class InboxPushTests: XCTestCase {
    private func defaults() -> UserDefaults {
        let name = "InboxPushTests.\(UUID().uuidString)"
        let d = UserDefaults(suiteName: name)!
        addTeardownBlock { d.removePersistentDomain(forName: name) }
        return d
    }

    func testReadsWhatTheComputerSends() {
        let push = InboxPush([
            "aps": ["badge": 2, "content-available": 1],
            "alma": ["kind": "inbox", "count": "2", "mac": "mac1", "gone": "alma:t1@5000 herdr:w1:p2@7500"],
        ])
        XCTAssertEqual(push?.count, 2)
        XCTAssertEqual(push?.mac, "mac1")
        XCTAssertEqual(push?.gone, [
            .init(chat: .thread("t1"), at: Date(timeIntervalSince1970: 5)),
            .init(chat: .pane("w1:p2"), at: Date(timeIntervalSince1970: 7.5)),
        ])
    }

    func testLeavesOutWhatItCannotRead() {
        XCTAssertNil(InboxPush(["alma": ["threadId": "t1", "kind": "reply"]]), "a reply's")
        XCTAssertNil(InboxPush(["alma": ["kind": "inbox"]]), "no number")
        XCTAssertNil(InboxPush(["alma": ["kind": "inbox", "count": "-1"]]))
        XCTAssertNil(InboxPush(["aps": ["badge": 1]]))
        XCTAssertEqual(InboxPush(["alma": ["kind": "inbox", "count": "0"]])?.gone, [])
        XCTAssertEqual(InboxPush(["alma": ["kind": "inbox", "count": "0", "gone": "alma:t1 mail:x@5 herdr:@5 alma:t2@9"]])?.gone,
                       [.init(chat: .thread("t2"), at: Date(timeIntervalSince1970: 0.009))])
    }

    private func info(_ alma: [String: Any]) -> PushInfo { PushInfo(["alma": alma])! }

    func testWhoseNotificationsGo() {
        let reply = info(["threadId": "t1", "kind": "reply", "mac": "m1"])
        XCTAssertTrue(PushCenter.Of.thread("t1").isOf(reply, mac: "m1"))
        XCTAssertFalse(PushCenter.Of.thread("t2").isOf(reply, mac: "m1"))
        let agent = info(["threadId": "t1", "kind": "agent", "paneId": "w1:p2", "mac": "m1"])
        XCTAssertTrue(PushCenter.Of.pane("w1:p2").isOf(agent, mac: "m1"))
        XCTAssertFalse(PushCenter.Of.thread("t1").isOf(agent, mac: "m1"), "an agent's, not the chat it has")
        XCTAssertFalse(PushCenter.Of.pane("w1:p2").isOf(agent, mac: "m2"), "another computer's pane of the same id")
        XCTAssertTrue(PushCenter.Of.pane("w1:p2").isOf(agent, mac: nil))
        XCTAssertFalse(PushCenter.Of.pane("w1:p2").isOf(info(["threadId": "t1", "kind": "agent", "paneId": "w1:p2", "digest": "3"]), mac: nil), "a summary of several")
        XCTAssertFalse(PushCenter.Of.thread("t1").isOf(info(["threadId": "t1", "kind": "legion", "legionOp": "op"]), mac: nil))
    }

    func testTheIconCountsEveryComputer() {
        let d = defaults()
        XCTAssertEqual(InboxCounts.badge(of: ["a", "b"], level: .all, d), 0)
        InboxCounts.set(2, for: "a", d)
        InboxCounts.set(3, for: "b", d)
        InboxCounts.set(9, for: "gone", d)
        XCTAssertEqual(InboxCounts.badge(of: ["a", "b"], level: .all, d), 5)
        XCTAssertEqual(InboxCounts.badge(of: ["a", "b"], level: .needs, d), 5)
        XCTAssertEqual(InboxCounts.badge(of: ["a", "b"], level: .off, d), 0, "no notifications, no number")
        InboxCounts.set(nil, for: "b", d)
        XCTAssertEqual(InboxCounts.badge(of: ["a", "b"], level: .all, d), 2)
        XCTAssertEqual(InboxCounts.all(d), ["a": 2, "gone": 9])
    }

    func testHowAComputerKeepsThePhoneUp() {
        typealias Inbox = NotifyPrefs.Inbox
        XCTAssertEqual(Inbox.of(computers: 1, shown: true), .count)
        XCTAssertEqual(Inbox.of(computers: 2, shown: true), .wake, "neither knows the other's number")
        XCTAssertNil(Inbox.of(computers: 1, shown: false))
        XCTAssertNil(Inbox.of(computers: 0, shown: true))
        let body = { (i: Inbox?) in NotifyPrefs.body(.init(), mirrors: [], lang: "en", inbox: i) }
        XCTAssertEqual(body(.count)["inbox"]?.string, "count")
        XCTAssertEqual(body(.wake)["inbox"]?.string, "wake")
        XCTAssertNil(body(nil)["inbox"])
    }
}
