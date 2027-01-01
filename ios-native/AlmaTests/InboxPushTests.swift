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

    /// Once a day, what waits: of no chat, so nothing that takes a chat's
    /// notifications off, or opens one, sees it.
    func testTheDailyReminder() {
        let push: [AnyHashable: Any] = ["aps": ["alert": ["title": "Inbox", "body": "3 waiting for you"]], "alma": ["kind": "reminder", "mac": "m1"]]
        XCTAssertEqual(InboxReminder(push)?.quiet, false)
        XCTAssertEqual(InboxReminder(["alma": ["kind": "reminder", "quiet": "1"]])?.quiet, true)
        XCTAssertNil(PushInfo(push))
        XCTAssertNil(InboxPush(push))
        XCTAssertNil(InboxReminder(["alma": ["kind": "reply", "threadId": "t1"]]))
        XCTAssertNil(InboxReminder(["aps": ["badge": 1]]))
    }

    func testTheReminderTimes() {
        XCTAssertEqual(InboxReminder.times(with: "").count, 24)
        XCTAssertEqual(InboxReminder.times(with: "09:00").count, 24)
        XCTAssertEqual(Array(InboxReminder.times(with: "08:30")[7...10]), ["07:00", "08:00", "08:30", "09:00"], "set on the computer")
        XCTAssertTrue(InboxReminder.shown("08:30").contains("8:30"))
        XCTAssertEqual(InboxReminder.shown("soon"), "soon")
        XCTAssertEqual(AppSettings(JSONValue.parse(#"{"general":{"inboxReminder":"08:30"}}"#)).inboxReminder, "08:30")
        XCTAssertEqual(AppSettings(JSONValue.parse("{}")).inboxReminder, "")
        XCTAssertEqual(InboxList(["rev": 1, "items": .array([])])?.daily, false, "an Alma from before it")
        XCTAssertEqual(InboxList(["rev": 1, "items": .array([]), "daily": true])?.daily, true)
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

    /// A chat that two paired computers list is one on the icon too.
    func testAChatOfTwoComputersCountsOnce() {
        let d = defaults()
        XCTAssertEqual(InboxPush(["alma": ["kind": "inbox", "count": "3", "far": "c2:2 c3:1 x :4 c4:0"]])?.far, ["c2": 2, "c3": 1])
        XCTAssertEqual(InboxPush(["alma": ["kind": "inbox", "count": "3"]])?.far, [:])

        InboxCounts.set(4, far: ["c2": 2, "c9": 1], for: "a", d)
        InboxCounts.set(core: "c1", for: "a", d)
        XCTAssertEqual(InboxCounts.badge(of: ["a", "b"], level: .all, d), 4, "the other hasn't said a thing")
        InboxCounts.set(core: "c2", for: "b", d)
        InboxCounts.set(3, far: ["c9": 1], for: "b", d)
        XCTAssertEqual(InboxCounts.badge(of: ["a", "b"], level: .all, d), 1 + 2 + 1, "c9 isn't paired, and both list its chat")
        InboxCounts.set(0, for: "b", d)
        XCTAssertEqual(InboxCounts.badge(of: ["a", "b"], level: .all, d), 1 + 1, "answered there: its own word counts")
        XCTAssertEqual(InboxCounts.badge(of: ["a"], level: .all, d), 4)
        InboxCounts.set(nil, for: "b", d)
        XCTAssertEqual(InboxCounts.badge(of: ["a", "b"], level: .all, d), 4, "forgotten")
    }
}
