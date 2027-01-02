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
        /// What was read, the newest first; nil on an Alma that keeps none.
        private var _past: [JSONValue]?
        private var _rev = 1.0
        private var _sent: [(path: String, body: JSONValue)] = []
        private var _refuse: Int?
        private var _none = false
        private var _deaf = false

        /// Which computer's agents it lists; nil on an Alma that doesn't say.
        private let core: String?
        private var _lines: [Line] = []

        init(_ rows: [JSONValue], past: [JSONValue]? = nil, core: String? = nil) {
            _rows = rows
            _past = past
            self.core = core
        }

        var sent: [(path: String, body: JSONValue)] { lock.withLock { _sent } }
        /// The next write is refused with this status.
        func refuse(_ status: Int) { lock.withLock { _refuse = status } }
        /// An Alma from before the inbox.
        func hasNone() { lock.withLock { _none = true } }
        /// No socket comes up.
        func hangsUp() { lock.withLock { _deaf = true } }
        /// It is there no more.
        func cut() async {
            hangsUp()
            for l in lock.withLock({ _lines }) { await l.close() }
        }
        func comesBack() { lock.withLock { _deaf = false } }
        func set(_ rows: [JSONValue]) { lock.withLock { _rows = rows; _rev += 1 } }

        private var list: JSONValue {
            var j: JSONValue = ["rev": .number(_rev), "items": .array(_rows)]
            if let core { j = j.with("core", .string(core)) }
            return _past.map { j.with("read", .array($0)) } ?? j
        }

        /// Between what waits and what was read.
        private func putBack(_ keys: Set<String>) {
            guard let past = _past else { return }
            _rows += past.filter { keys.contains($0["key"]?.string ?? "") }.map { $0.with("group", "review") }
            _past = past.filter { !keys.contains($0["key"]?.string ?? "") }
        }
        private func putAway(_ keys: Set<String>) {
            guard let past = _past else { return }
            _past = _rows.filter { keys.contains($0["key"]?.string ?? "") }.map(InboxModelTests.past) + past
        }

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
                case "/api/inbox/read" where b["seen"]?.bool == true: _rows = _rows.map { keys.contains($0["key"]?.string ?? "") ? $0.with("seen", true) : $0 }
                case "/api/inbox/read" where b["unread"]?.bool == true:
                    _rows = _rows.map { keys.contains($0["key"]?.string ?? "") ? $0.with("seen", false) : $0 }
                    putBack(keys)
                case "/api/inbox/card":
                    // The card goes; a pull request in the same row doesn't.
                    _rows = _rows.compactMap { row in
                        guard row["card"]?["id"]?.string == b["id"]?.string else { return row }
                        return row["pr"]?["number"] == nil ? nil : row.with("card", .null).with("kind", "pr")
                    }
                case "/api/inbox/read" where b["unread"]?.bool != true:
                    putAway(keys)
                    _rows.removeAll { keys.contains($0["key"]?.string ?? "") }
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
            let l = Line(says: ["type": "inbox_changed", "data": ["rev": .number(lock.withLock { _rev })]])
            lock.withLock { _lines.append(l) }
            return l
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

    /// A row with work in it: a card waiting to be accepted, a pull request,
    /// or both.
    private static func work(_ key: String, at: Double, card: String = "", pr: Int = 0, seen: Bool = false) -> JSONValue {
        var row = item(key, at: at).with("kind", .string(card.isEmpty ? "pr" : "card")).with("seen", .bool(seen))
        if !card.isEmpty { row = row.with("card", ["id": .string(card), "boardId": "b1", "board": "Release", "title": .string(key)]) }
        if pr > 0 { row = row.with("pr", ["number": .number(Double(pr)), "url": "https://github.com/x/y/pull/1", "title": "Title", "need": "review"]) }
        return row
    }

    /// The same row, read.
    private nonisolated static func past(_ row: JSONValue) -> JSONValue { read(row, at: 5000) }
    private nonisolated static func read(_ row: JSONValue, at: Double, back: Bool = true) -> JSONValue {
        row.with("group", "read").with("asks", .array([])).with("readAt", .number(at)).with("back", .bool(back))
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

    // MARK: Several computers that show the same agents

    /// An agent's chat: `mesh` is the same on every computer that shows it.
    private static func agent(_ key: String, _ group: String = "review", at: Double, _ mesh: String) -> JSONValue {
        item(key, group, at: at, asks: group == "decide" ? [ask("a-" + mesh, ref: key)] : [])
            .with("open", ["pane": .string(key), "mesh": .string(mesh)])
    }

    /// The desktop's table (TestIbxMergeListsAChatOnce).
    func testAChatIsListedOnce() {
        func list(_ core: String, _ rows: [JSONValue] = [], read: [JSONValue] = []) -> InboxList {
            InboxList(["rev": 1, "core": .string(core), "items": .array(rows), "read": .array(read)])!
        }
        let own = Self.agent("own", at: 1, "B|t1"), copy = Self.agent("copy", at: 2, "B|t1")
        let x = Self.item("x", at: 1), y = Self.item("y", at: 2)
        typealias S = InboxMerge.Source
        let cases: [(String, [S], rows: [String], past: [String])] = [
            ("the owner answers", [S(computer: "a", list: list("A", [copy]), away: false), S(computer: "b", list: list("B", [own]), away: false)], ["own"], []),
            ("the owner answers and has nothing to say", [S(computer: "a", list: list("A", [copy]), away: false), S(computer: "b", list: list("B"), away: false)], [], []),
            ("the owner is away", [S(computer: "a", list: list("A", [copy]), away: false), S(computer: "b", list: list("B", [own]), away: true)], ["copy"], []),
            ("the owner is not connected", [S(computer: "a", list: list("A", [copy]), away: false)], ["copy"], []),
            ("only the owner, away", [S(computer: "a", list: list("A"), away: false), S(computer: "b", list: list("B", [own]), away: true)], ["own"], []),
            ("two that show it", [S(computer: "c", list: list("C", [copy]), away: false), S(computer: "d", list: list("D", [Self.agent("copy2", at: 3, "B|t1")]), away: false)], ["copy"], []),
            ("all away: the owner's", [S(computer: "a", list: list("A", [copy]), away: true), S(computer: "b", list: list("B", [own]), away: true)], ["own"], []),
            ("servers from before", [S(computer: "a", list: list("", [x]), away: false), S(computer: "b", list: list("", [y]), away: false)], ["x", "y"], []),
            ("read there, still new here", [S(computer: "a", list: list("A", [copy]), away: false), S(computer: "b", list: list("B", read: [Self.read(own, at: 5)]), away: false)], [], ["own"]),
        ]
        for c in cases {
            let m = InboxMerge(c.1)
            XCTAssertEqual(keys(m.rows), c.rows, c.0)
            XCTAssertEqual(keys(m.past), c.past, c.0)
        }
        let m = InboxMerge(cases[0].1)
        XCTAssertEqual(m.copies["B|t1"]?.map(\.id), ["a|copy"])
        XCTAssertEqual(m.stands, ["a|copy": "b|own"])
    }

    func testDoneWithAChatIsDoneOnEveryComputer() async {
        let a = Mac([Self.agent("herdr:hc:b/t1", at: ms - 5, "B|t1")], core: "A"), b = Mac([Self.agent("herdr:w1:p1", at: ms, "B|t1")], core: "B")
        let m = await model([("a", a), ("b", b)])
        XCTAssertEqual(m.parts.all.map(\.id), ["b|herdr:w1:p1"])
        a.refuse(500)
        m.done(m.parts.review[0])
        XCTAssertTrue(m.parts.all.isEmpty)
        await wait { a.sent.count == 1 && b.sent.count == 1 }
        XCTAssertEqual(a.sent[0].body["keys"]?.array?.compactMap(\.string), ["herdr:hc:b/t1"])
        XCTAssertEqual(a.sent[0].body["at"]?.double, ms - 5, "up to what that computer has")
        XCTAssertEqual(b.sent[0].body["keys"]?.array?.compactMap(\.string), ["herdr:w1:p1"])
        XCTAssertEqual(b.sent[0].body["at"]?.double, ms)
        await m.refresh()
        XCTAssertTrue(m.parts.all.isEmpty, "the copy doesn't come up in its place")
        XCTAssertNil(m.failure, "that a copy wasn't told is not the user's")
    }

    func testTheCardStaysWhenItsComputerGoes() async {
        let a = Mac([Self.agent("herdr:hc:b/t1", "decide", at: 1, "B|t1")], core: "A"), b = Mac([Self.agent("herdr:w1:p1", "decide", at: 1, "B|t1")], core: "B")
        let m = await model([("a", a), ("b", b)])
        var left: [String] = []
        m.left = { left += $0.map(\.id) }
        m.open(m.parts.decide[0])
        await wait { m.detail?.value != nil }
        var d = LeadAskDraft(LeadAsk(["id": "x", "questions": [["question": "Which?"]]])!)
        d.texts = ["half an answer"]
        m.keep(d, of: m.ask!, on: m.current!)
        await b.cut()
        await wait { m.offline == ["b"] }
        XCTAssertEqual(m.current?.id, "a|herdr:hc:b/t1", "the one that can be answered")
        XCTAssertFalse(m.elsewhere)
        XCTAssertNotNil(m.detail?.value, "the words stay on show")
        XCTAssertEqual(m.draft(m.ask!, on: m.current!)?.texts, ["half an answer"])
        b.comesBack()
        await wait { m.offline.isEmpty }
        XCTAssertEqual(m.current?.id, "b|herdr:w1:p1")
        XCTAssertEqual(m.draft(m.ask!, on: m.current!)?.texts, ["half an answer"])
        XCTAssertEqual(left, [], "its notifications stay")
        b.set([])
        await m.refresh()
        XCTAssertTrue(m.elsewhere)
        XCTAssertEqual(left.sorted(), ["a|herdr:hc:b/t1", "b|herdr:w1:p1"], "of both computers")
    }

    func testANotificationFromACopyOpensTheChat() async {
        let a = Mac([Self.agent("herdr:hc:b/t1", "decide", at: 1, "B|t1")], core: "A"), b = Mac([Self.agent("herdr:w1:p1", "decide", at: 1, "B|t1")], core: "B")
        let m = await model([("a", a), ("b", b)])
        XCTAssertTrue(m.open(computer: "a", ref: "herdr:hc:b/t1"))
        XCTAssertEqual(m.current?.id, "b|herdr:w1:p1")
        XCTAssertEqual(m.ask?.askID, "a-B|t1")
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

    // MARK: Cards and pull requests

    func testWorkThatWasLookedAtStaysAndIsQuiet() async {
        let mac = Mac([Self.work("alma:c", at: ms, card: "k1"), Self.item("alma:r", at: ms - 1)])
        let m = await model([("a", mac)])
        XCTAssertEqual(m.news(.review), 2)
        m.open(m.parts.review[0])
        await wait { m.detail?.value != nil }
        now += 2
        m.move(1)
        XCTAssertEqual(m.current?.item.key, "alma:r")
        await wait { m.parts.review.contains { $0.item.seen } }
        XCTAssertEqual(mac.sent.map(\.path), ["/api/inbox/read"])
        XCTAssertEqual(mac.sent[0].body["seen"]?.bool, true)
        XCTAssertEqual(keys(m.parts.review), ["alma:r", "alma:c"], "what is new comes first")
        XCTAssertEqual(m.news(.review), 1)
        XCTAssertEqual(m.badge, .dot)
        XCTAssertNil(m.undo, "nothing left, so there is nothing to take back")
    }

    func testOnlyLookedAtWorkIsNoDot() async {
        let m = await model([("a", Mac([Self.work("alma:p", at: ms, pr: 7, seen: true)]))])
        XCTAssertEqual(keys(m.parts.review), ["alma:p"])
        XCTAssertEqual(m.badge, .none)
        XCTAssertEqual(m.news(.review), 0)
    }

    func testMarkAllReadLeavesTheWork() async {
        let mac = Mac([Self.work("alma:p", at: ms, pr: 7), Self.item("alma:r", at: ms - 1)])
        let m = await model([("a", mac)])
        m.readAll()
        await wait { mac.sent.count == 2 && m.parts.review.count == 1 && m.parts.review[0].item.seen }
        XCTAssertEqual(keys(m.parts.review), ["alma:p"])
        m.readAll()
        try? await Task.sleep(for: .milliseconds(50))
        XCTAssertEqual(mac.sent.count, 2, "told once")
    }

    func testALookThatDidNotArriveIsToldAgain() async {
        let mac = Mac([Self.work("alma:p", at: ms, pr: 7)])
        let m = await model([("a", mac)])
        mac.refuse(500)
        m.seen(computer: "a", key: "alma:p")
        await wait { mac.sent.count == 1 }
        try? await Task.sleep(for: .milliseconds(50))
        XCTAssertFalse(m.parts.review[0].item.seen)
        m.seen(computer: "a", key: "alma:p")
        await wait { m.parts.review[0].item.seen }
        XCTAssertEqual(mac.sent.count, 2)
    }

    func testPuttingWorkAwayTakesItOut() async {
        let mac = Mac([Self.work("alma:c", at: ms, card: "k1")])
        let m = await model([("a", mac)])
        m.done(m.parts.review[0])
        XCTAssertTrue(m.parts.review.isEmpty)
        await wait { mac.sent.count == 1 }
        XCTAssertNil(mac.sent[0].body["seen"], "not only looked at")
        XCTAssertNotNil(m.undo)
    }

    func testKeptUnreadIsNewAgain() async {
        let mac = Mac([Self.work("alma:c", at: ms, card: "k1", seen: true)])
        let m = await model([("a", mac)])
        m.keepUnread(m.parts.review[0])
        await wait { m.parts.review.first?.item.seen == false }
        XCTAssertEqual(mac.sent[0].body["unread"]?.bool, true)
    }

    func testAcceptingACardGoesOnToTheNext() async throws {
        let mac = Mac([Self.work("alma:c", at: ms, card: "k1"), Self.item("alma:r", at: ms - 1)])
        let m = await model([("a", mac)])
        m.open(m.parts.review[0])
        let card = try XCTUnwrap(m.current?.item.card)
        let early = await m.accept(card)
        XCTAssertFalse(early, "a tap meant for the card before")
        now += 1
        let ok = await m.accept(card)
        XCTAssertTrue(ok)
        XCTAssertEqual(mac.sent.map(\.path), ["/api/inbox/card"])
        XCTAssertEqual(mac.sent[0].body["do"]?.string, "done")
        XCTAssertEqual(m.current?.item.key, "alma:r")
        XCTAssertNil(m.sending)
    }

    func testSentBackWithWordsItsPullRequestStays() async throws {
        let mac = Mac([Self.work("alma:c", at: ms, card: "k1", pr: 7), Self.item("alma:r", at: ms - 1)])
        let m = await model([("a", mac)])
        let r = m.parts.review[0]
        m.open(r)
        now += 1
        let card = try XCTUnwrap(r.item.card)
        m.keep(missing: "Dark mode", on: r)
        XCTAssertEqual(m.missing(on: r), "Dark mode")
        mac.refuse(409)
        let refused = await m.sendBack(card, "Dark mode")
        XCTAssertFalse(refused)
        XCTAssertNotNil(m.failure)
        XCTAssertEqual(m.missing(on: r), "Dark mode", "not lost")
        XCTAssertEqual(m.current?.id, r.id)
        let ok = await m.sendBack(card, "Dark mode")
        XCTAssertTrue(ok)
        XCTAssertEqual(mac.sent[1].body["do"]?.string, "send")
        XCTAssertEqual(mac.sent[1].body["text"]?.string, "Dark mode")
        XCTAssertEqual(m.missing(on: r), "")
        XCTAssertEqual(m.current?.item.key, "alma:r", "on to the next, though the row is still there")
        XCTAssertTrue(keys(m.parts.review).contains("alma:c"))
        XCTAssertNil(m.parts.review.first { $0.item.key == "alma:c" }?.item.card)
    }

    func testTheLastCardAcceptedGoesBackToTheList() async throws {
        let m = await model([("a", Mac([Self.work("card:k1", at: ms, card: "k1")]))])
        m.open(m.parts.review[0])
        now += 1
        let ok = await m.accept(try XCTUnwrap(m.current?.item.card))
        XCTAssertTrue(ok)
        XCTAssertNil(m.current)
    }

    // MARK: What was read

    func testWhatWasReadIsKeptUnderTheList() async {
        let mac = Mac([Self.item("alma:r1", at: ms)], past: [Self.read(Self.item("alma:p1", at: ms), at: 1), Self.read(Self.item("alma:p2", at: 1), at: 2)])
        let m = await model([("a", mac), ("b", Mac([], past: [Self.read(Self.item("alma:p3", at: 1), at: 3)]))])
        XCTAssertEqual(keys(m.parts.past), ["alma:p3", "alma:p2", "alma:p1"], "of every computer, the last read first")
        XCTAssertEqual(keys(m.parts.all), ["alma:r1"], "none of it waits")
        XCTAssertFalse(m.isOpen(.past))
        XCTAssertEqual(keys(m.deck), ["alma:r1"])
        XCTAssertEqual(m.news(.past), 0)
        m.done(m.parts.review[0])
        await wait { m.parts.past.count == 4 }
        XCTAssertEqual(m.badge, .none)
        XCTAssertTrue(m.parts.isEmpty)
    }

    func testReadAgainAndPutBack() async {
        let mac = Mac([Self.item("alma:r1", at: ms)], past: [Self.read(Self.item("alma:p1", at: ms), at: 2), Self.read(Self.item("alma:p2", at: ms), at: 1, back: false)])
        let m = await model([("a", mac)])
        m.fold(.past)
        m.open(m.parts.past[0])
        await wait { m.detail?.value != nil }
        XCTAssertEqual(m.position?.at, 1)
        XCTAssertFalse(m.canMove(-1), "what waits isn't come upon from here")
        XCTAssertTrue(m.canMove(1))
        now += 5
        m.later(m.parts.past[0], until: now)
        m.done(m.parts.past[0])
        m.putBack(m.parts.past[1])
        m.move(1)
        XCTAssertEqual(m.current?.item.key, "alma:p2")
        XCTAssertTrue(mac.sent.isEmpty, "looking at it again changes nothing")
        m.open(m.parts.past[0])
        m.putBack(m.parts.past[0])
        await wait { m.parts.review.count == 2 }
        XCTAssertEqual(mac.sent.map(\.path), ["/api/inbox/read"])
        XCTAssertEqual(mac.sent.last?.body["unread"]?.bool, true)
        XCTAssertEqual(m.current?.item.key, "alma:p1", "the card stays")
        XCTAssertEqual(m.current?.item.group, .review, "as one that waits")
        XCTAssertFalse(m.elsewhere)
        now += 5
        m.close()
        XCTAssertEqual(mac.sent.count, 1, "and leaving it doesn't read it again")
    }

    func testAReadChatDoesNotComeUpByItself() async {
        let mac = Mac([Self.item("alma:r1", at: ms), Self.item("alma:r2", at: ms - 1)], past: [Self.read(Self.item("alma:p1", at: ms), at: 2)])
        let m = await model([("a", mac)])
        m.fold(.past)
        m.open(m.parts.review[1])
        XCTAssertFalse(m.canMove(1), "the last that waits is the last")
        m.done(m.parts.review[1])
        XCTAssertEqual(m.current?.item.key, "alma:r1")
        XCTAssertFalse(m.hasMore)
        m.done(m.parts.review[0])
        XCTAssertNil(m.current)
    }
}

private extension JSONValue {
    func with(_ key: String, _ value: JSONValue) -> JSONValue {
        guard case .object(var o) = self else { return self }
        o[key] = value
        return .object(o)
    }
}
