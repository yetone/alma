import XCTest
@testable import Alma

/// The inbox on the phone (docs/inbox.md): several computers' lists as one,
/// and the cards that follow each other.
@MainActor
final class InboxModelTests: XCTestCase {
    /// A computer with an inbox: it answers with the list it has, and does
    /// to it what is sent.
    private final class Mac: Backend, @unchecked Sendable {
        let displayName = "Mac"
        let isEncrypted = true
        private let lock = NSLock()
        private var _rows: [JSONValue]
        private var _rev = 1.0
        private var _sent: [(path: String, body: JSONValue)] = []
        private var _refuse: Int?
        private var _none = false
        private var _deaf = false

        init(_ rows: [JSONValue]) { _rows = rows }

        var sent: [(path: String, body: JSONValue)] { lock.withLock { _sent } }
        /// The next write is refused with this status.
        func refuse(_ status: Int) { lock.withLock { _refuse = status } }
        /// An Alma from before the inbox.
        func hasNone() { lock.withLock { _none = true } }
        /// No socket comes up.
        func hangsUp() { lock.withLock { _deaf = true } }
        func set(_ rows: [JSONValue]) { lock.withLock { _rows = rows; _rev += 1 } }

        private var list: JSONValue { ["rev": .number(_rev), "items": .array(_rows)] }

        func request(_ method: String, _ path: String, headers: [String: String], body: Data?) async throws -> HTTPResponse {
            lock.withLock {
                func answer(_ status: Int, _ j: JSONValue) -> HTTPResponse { HTTPResponse(status: status, headers: [:], body: j.encoded()) }
                if _none { return HTTPResponse(status: 200, headers: [:], body: Data("<!doctype html>".utf8)) }
                if method == "GET" {
                    return path == "/api/inbox" ? answer(200, list) : answer(200, ["you": "you", "says": "says"])
                }
                let b = body.flatMap { JSONValue.parse($0) } ?? .null
                _sent.append((path, b))
                if let s = _refuse {
                    _refuse = nil
                    return answer(s, list)
                }
                let keys = Set((b["keys"]?.array ?? []).compactMap(\.string))
                switch path {
                case "/api/inbox/read" where b["unread"]?.bool != true: _rows.removeAll { keys.contains($0["key"]?.string ?? "") }
                case "/api/inbox/answer", "/api/inbox/dismiss": _rows.removeAll { $0["key"]?.string == b["ref"]?.string }
                default: break
                }
                _rev += 1
                return answer(200, list)
            }
        }

        func stream(_ method: String, _ path: String, headers: [String: String], body: Data?) async throws -> (RelayResponseHead, AsyncThrowingStream<Data, Error>) { throw CancellationError() }
        func socket(path: String) async throws -> any BackendSocket {
            if lock.withLock({ _deaf }) { throw CancellationError() }
            return Line(says: ["type": "inbox_changed", "data": ["rev": .number(lock.withLock { _rev })]])
        }
        func shutdown() async {}
    }

    /// Open for as long as it is kept: the computer is there.
    private final class Line: BackendSocket, @unchecked Sendable {
        let messages: AsyncStream<SocketMessage>
        private let end: AsyncStream<SocketMessage>.Continuation
        init(says first: JSONValue) {
            (messages, end) = AsyncStream.makeStream()
            end.yield(.text(String(decoding: first.encoded(), as: UTF8.self)))
        }
        func send(text: String) async throws {}
        func close() async { end.finish() }
    }

    private static func ask(_ id: String, ref: String, from: [String] = []) -> JSONValue {
        ["id": .string(id), "ref": .string(ref), "from": .array(from.map { .string($0) }), "at": 1, "ask": .null]
    }

    private static func item(_ key: String, _ group: String = "review", at: Double, later: Double = 0, asks: [JSONValue] = []) -> JSONValue {
        ["key": .string(key), "group": .string(group), "title": .string(key), "at": .number(at), "later": .number(later),
         "asks": .array(asks.isEmpty && group == "decide" ? [ask("a-" + key, ref: key)] : asks)]
    }

    /// "There is an inbox" is kept: left behind, the next test's phone would
    /// have its tab.
    override func setUp() async throws {
        let kept = UserDefaults.standard.object(forKey: "inbox.available")
        addTeardownBlock { UserDefaults.standard.set(kept, forKey: "inbox.available") }
    }

    /// The time the phone goes by; a test moves it on.
    private var now = Date(timeIntervalSince1970: 1_000_000)
    private var ms: Double { now.timeIntervalSince1970 * 1000 }

    private func model(_ macs: [(String, Mac)]) async -> InboxModel {
        let m = InboxModel()
        m.clock = { [unowned self] in now }
        m.use(macs.map { InboxFeed(computer: $0.0, backend: $0.1, store: nil) })
        addTeardownBlock { @MainActor in m.use([]) }
        await wait { macs.allSatisfy { m.feeds[$0.0]?.said == true } }
        return m
    }

    private func wait(_ what: @MainActor () -> Bool, file: StaticString = #filePath, line: UInt = #line) async {
        for _ in 0 ..< 400 {
            if what() { return }
            try? await Task.sleep(for: .milliseconds(10))
        }
        XCTFail("never came", file: file, line: line)
    }

    private func keys(_ rows: [InboxRow]) -> [String] { rows.map(\.item.key) }

    // MARK: The list

    func testOneListOfEveryComputer() async {
        let day = 24 * 3600 * 1000.0
        let m = await model([
            ("a", Mac([Self.item("alma:q2", "decide", at: ms - 10), Self.item("alma:r1", at: ms - 50), Self.item("alma:old", at: ms - 8 * day)])),
            ("b", Mac([Self.item("herdr:q1", "decide", at: ms - 90), Self.item("alma:r2", at: ms - 5), Self.item("alma:l", at: ms, later: ms + day)])),
        ])
        XCTAssertEqual(keys(m.parts.decide), ["herdr:q1", "alma:q2"], "what has waited longest first")
        XCTAssertEqual(keys(m.parts.review), ["alma:r2", "alma:r1"], "the newest first")
        XCTAssertEqual(keys(m.parts.older), ["alma:old"])
        XCTAssertEqual(keys(m.parts.later), ["alma:l"])
        XCTAssertEqual(m.badge, .count(2), "only what waits for a decision")
        XCTAssertTrue(m.available)
    }

    func testAScheduledTasksClockIsNotInItsName() {
        func item(_ title: String) -> InboxItem { InboxItem(["key": "alma:a", "group": "review", "title": .string(title)])! }
        XCTAssertEqual(item("⏰ Cron: Check the inventory").name, "Check the inventory")
        XCTAssertTrue(item("⏰ Cron: Check the inventory").scheduled)
        XCTAssertEqual(item("Alarm clock").name, "Alarm clock")
        XCTAssertFalse(item("Alarm clock").scheduled)
        XCTAssertFalse(item("⏰ Cron:").scheduled)
    }

    func testAQuestionIsNeverFoldedAway() async {
        let m = await model([("a", Mac([Self.item("alma:q", "decide", at: ms - 30 * 24 * 3600 * 1000)]))])
        XCTAssertEqual(keys(m.parts.decide), ["alma:q"])
        XCTAssertTrue(m.isOpen(.decide))
    }

    func testOnlyToReadIsADot() async {
        let m = await model([("a", Mac([Self.item("alma:r", at: ms)]))])
        XCTAssertEqual(m.badge, .dot)
        XCTAssertEqual(m.badge.count, 0)
    }

    func testAnOldAlmaHasNoInbox() async {
        let mac = Mac([])
        mac.hasNone()
        let m = await model([("a", mac)])
        XCTAssertFalse(m.available)
        XCTAssertEqual(m.badge, .none)
    }

    func testAComputerThatIsAwayCanOnlyBeLookedAt() async {
        let mac = Mac([Self.item("alma:r", at: ms)])
        mac.hangsUp()
        let m = await model([("a", mac)])
        await wait { m.offline == ["a"] }
        XCTAssertEqual(keys(m.parts.review), ["alma:r"], "as it was seen last")
        m.done(m.parts.review[0])
        XCTAssertTrue(mac.sent.isEmpty)
        XCTAssertEqual(keys(m.parts.review), ["alma:r"])
    }

    // MARK: The number on the icon

    func testEachComputerIsCountedForItself() async {
        let m = InboxModel()
        var told: [String] = []
        m.counted = { told.append("\($0):\($1)") }
        let a = Mac([Self.item("alma:q", "decide", at: ms), Self.item("alma:r", at: ms)])
        let kept = InboxList(["rev": 7, "items": .array([Self.item("alma:x", "decide", at: ms)])])
        let feed = InboxFeed(computer: "a", backend: a, store: nil, list: kept)
        m.use([feed, InboxFeed(computer: "b", backend: Mac([]), store: nil)])
        addTeardownBlock { @MainActor in m.use([]) }
        XCTAssertEqual(told, [], "what was kept from last time says nothing: a push may know better")
        await wait { feed.said && m.feeds["b"]?.said == true }
        XCTAssertEqual(told.sorted(), ["a:1", "b:0"])
        m.rebuild()
        XCTAssertEqual(told.count, 2, "said once")
    }

    // MARK: The cards

    func testAnAnswerBringsUpTheNextCard() async {
        let mac = Mac([Self.item("alma:q1", "decide", at: 1), Self.item("alma:q2", "decide", at: 2), Self.item("alma:r", at: ms)])
        let m = await model([("a", mac)])
        m.open(m.parts.decide[0])
        XCTAssertEqual(m.position?.at, 1)
        XCTAssertEqual(m.position?.of, 2)
        now += 1
        let ok = await m.answer(m.ask!, [], option: 1)
        XCTAssertTrue(ok)
        XCTAssertEqual(m.current?.item.key, "alma:q2")
        XCTAssertEqual(mac.sent.last?.path, "/api/inbox/answer")
        XCTAssertEqual(mac.sent.last?.body["ref"]?.string, "alma:q1")
        now += 1
        _ = await m.dismiss(m.ask!)
        XCTAssertEqual(m.current?.item.key, "alma:r", "on to what there is to read")
        XCTAssertEqual(m.badge, .dot)
    }

    func testTheSecondTapOfADoubleTapAnswersNothing() async {
        let mac = Mac([Self.item("alma:q1", "decide", at: 1), Self.item("alma:q2", "decide", at: 2)])
        let m = await model([("a", mac)])
        m.open(m.parts.decide[0])
        now += 1
        _ = await m.answer(m.ask!, [], option: 1)
        let again = await m.answer(m.ask!, [], option: 1)
        XCTAssertFalse(again)
        XCTAssertEqual(mac.sent.count, 1)
        XCTAssertEqual(m.current?.item.key, "alma:q2")
    }

    func testARefusedAnswerStaysAndSaysWhy() async {
        let mac = Mac([Self.item("alma:q1", "decide", at: 1)])
        let m = await model([("a", mac)])
        m.open(m.parts.decide[0])
        now += 1
        mac.refuse(409)
        let ok = await m.answer(m.ask!, [], option: 1)
        XCTAssertFalse(ok)
        XCTAssertEqual(m.current?.item.key, "alma:q1")
        XCTAssertNotNil(m.failure)
        XCTAssertNil(m.sending)
    }

    func testAnsweredElsewhereTheCardStays() async {
        let mac = Mac([Self.item("alma:q1", "decide", at: 1), Self.item("alma:q2", "decide", at: 2)])
        let m = await model([("a", mac)])
        m.open(m.parts.decide[0])
        mac.set([Self.item("alma:q2", "decide", at: 2)])
        await m.refresh()
        XCTAssertEqual(m.current?.item.key, "alma:q1", "nothing moves under the user's eyes")
        XCTAssertTrue(m.elsewhere)
        m.skip()
        XCTAssertEqual(m.current?.item.key, "alma:q2")
        XCTAssertFalse(m.elsewhere)
    }

    // MARK: Read

    func testAReplyIsReadOnceItWasLookedAt() async {
        let mac = Mac([Self.item("alma:r1", at: ms), Self.item("alma:r2", at: ms - 1)])
        let m = await model([("a", mac)])
        m.open(m.parts.review[0])
        await wait { m.detail?.value != nil }
        now += 0.4
        m.move(1)
        XCTAssertEqual(mac.sent.count, 0, "passed by, not read")
        XCTAssertEqual(m.current?.item.key, "alma:r2")
        await wait { m.detail?.value != nil }
        now += 2
        m.close()
        await wait { !mac.sent.isEmpty }
        XCTAssertEqual(mac.sent.first?.path, "/api/inbox/read")
        XCTAssertEqual(mac.sent.first?.body["keys"]?.array?.compactMap(\.string), ["alma:r2"])
        await wait { m.parts.all.count == 1 }
        XCTAssertEqual(keys(m.parts.review), ["alma:r1"])
    }

    func testKeptUnreadStays() async {
        let mac = Mac([Self.item("alma:r1", at: ms), Self.item("alma:r2", at: ms - 1)])
        let m = await model([("a", mac)])
        m.open(m.parts.review[0])
        await wait { m.detail?.value != nil }
        now += 5
        m.keepUnread(m.parts.review[0])
        XCTAssertEqual(m.current?.item.key, "alma:r2", "on to the next")
        XCTAssertEqual(keys(m.parts.review), ["alma:r1", "alma:r2"])
        XCTAssertTrue(mac.sent.isEmpty)
    }

    func testDoneCanBeTakenBack() async {
        let mac = Mac([Self.item("alma:r1", at: ms), Self.item("alma:r2", at: ms - 1)])
        let m = await model([("a", mac)])
        m.done(m.parts.review[0])
        XCTAssertEqual(keys(m.parts.review), ["alma:r2"], "gone at once")
        await wait { mac.sent.count == 1 }
        m.undo?.undo()
        await wait { mac.sent.count == 2 }
        XCTAssertEqual(mac.sent.last?.body["unread"]?.bool, true)
    }

    func testAQuestionIsNotDoneByASwipe() async {
        let mac = Mac([Self.item("alma:q", "decide", at: ms)])
        let m = await model([("a", mac)])
        m.done(m.parts.decide[0])
        XCTAssertEqual(keys(m.parts.decide), ["alma:q"])
        XCTAssertTrue(mac.sent.isEmpty)
    }

    // MARK: A notification

    func testANotificationOpensItsCard() async {
        let lead = Self.item("alma:lead", "decide", at: 1, asks: [Self.ask("x", ref: "alma:kid1", from: ["One"]), Self.ask("y", ref: "herdr:w1:p2", from: ["Two"])])
        let m = await model([("a", Mac([lead])), ("b", Mac([Self.item("herdr:w1:p2", at: ms)]))])
        XCTAssertTrue(m.open(computer: "a", ref: "herdr:w1:p2"))
        XCTAssertEqual(m.current?.item.key, "alma:lead")
        XCTAssertEqual(m.ask?.askID, "y", "the thread that asks")
        XCTAssertTrue(m.open(computer: "b", ref: "herdr:w1:p2"))
        XCTAssertEqual(m.current?.computer, "b")
        XCTAssertFalse(m.open(computer: "b", ref: "alma:nowhere"))
    }

    func testWhatLeftTakesItsNotificationsAlong() async {
        let mac = Mac([Self.item("alma:q1", "decide", at: 1), Self.item("alma:q2", "decide", at: 2)])
        let m = await model([("a", mac)])
        var left: [String] = []
        m.left = { left += $0.map(\.item.key) }
        mac.set([Self.item("alma:q2", "decide", at: 2)])
        await m.refresh()
        XCTAssertEqual(left, ["alma:q1"], "answered on the computer")
        m.use([])
        XCTAssertEqual(left, ["alma:q1"], "a computer that left answered nothing")
    }
}
