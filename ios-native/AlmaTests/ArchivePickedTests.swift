import Observation
import XCTest
@testable import Alma

@MainActor
final class ArchivePickedTests: XCTestCase {
    private func chat(_ id: String, _ meta: String = "{}", gen: Bool = false) -> ChatThread {
        ChatThread(JSONValue.parse(#"{"id":"\#(id)","title":"\#(id)","createdAt":"2026-01-01T00:00:00Z","updatedAt":"2026-01-01T00:00:00Z","isGenerating":\#(gen),"metadata":\#(meta)}"#)!)!
    }
    func testUnknownLeadMenuIgnoresUnrelatedListChanges() {
        let app = AppModel()
        let top = chat("top"), kid = chat("kid", #"{"leadParentId":"top"}"#)
        app.seedThreadsForTesting([top, kid])
        withObservationTracking {
            XCTAssertFalse(app.canArchive(top))
        } onChange: {
            XCTFail("Unchanged Lead membership invalidated the row menu")
        }
        app.seedThreadsForTesting([top, kid, chat("other")])
        app.handleForTesting(ThreadEvent(.object(["type": .string("thread_updated"), "data": chat("other", #"{"leadParentId":"top"}"#).raw]))!)
        XCTAssertFalse(app.canArchive(top))
    }

    func testUnknownLeadMenuTracksTheLastChild() {
        let app = AppModel()
        let top = chat("top"), kid = chat("kid", #"{"leadParentId":"top"}"#)
        app.seedThreadsForTesting([top])
        XCTAssertTrue(app.canArchive(top))
        app.handleForTesting(ThreadEvent(.object(["type": .string("thread_created"), "data": kid.raw]))!)
        XCTAssertFalse(app.canArchive(top))
        app.handleForTesting(ThreadEvent(.object(["type": .string("thread_deleted"), "data": .object(["id": .string("kid")])]))!)
        XCTAssertTrue(app.canArchive(top))
    }

    func testBusyChildHoldsItsLeadsUntilTheTurnEnds() async {
        let backend = ArchiveBackend(leads: #"{"leads":[{"ref":"alma:lead","counts":{"working":0,"needs_you":1},"children":["alma:kid"]}]}"#)
        let app = AppModel()
        app.useBackendForTesting(backend)
        let top = chat("top"), lead = chat("lead", #"{"leadParentId":"top"}"#)
        let kid = chat("kid", #"{"leadParentId":"lead"}"#, gen: true)
        app.seedThreadsForTesting([top, lead, kid, chat("idle")])
        await app.refreshActiveLeads()
        await app.setThreadStatus("top", to: "archived")
        let done = await app.archiveThreads(["top", "lead", "kid", "idle"])
        XCTAssertEqual(done.undo, ["idle"])
        XCTAssertEqual(backend.puts, ["/api/threads/idle"])
        func snapshot(_ ids: [String], subagents: [String] = []) {
            app.handleForTesting(ThreadEvent(.object(["type": .string("generating_snapshot"), "data": .object([
                "ids": .array(ids.map(JSONValue.string)), "subagents": .array(subagents.map(JSONValue.string))
            ])]))!)
        }
        snapshot([])
        XCTAssertTrue(app.canArchive(top), "A CI failure alone can need attention")
        snapshot([], subagents: ["kid"])
        XCTAssertFalse(app.canArchive(top))
        snapshot(["kid"])
        app.seedThreadsForTesting([top, lead, chat("kid")])
        XCTAssertFalse(app.canArchive(top), "The live child link and generation outlast a stale list")
        app.useBackendForTesting(ArchiveBackend(leads: "{}"))
        await app.refreshActiveLeads()
        XCTAssertTrue(app.canArchive(top))
        app.handleForTesting(ThreadEvent(.object(["type": .string("thread_updated"), "data": kid.raw]))!)
        XCTAssertFalse(app.canArchive(top), "The list can change before the Lead summary")
        snapshot([])
        XCTAssertTrue(app.canArchive(top))
        for on in [true, false] {
            app.handleForTesting(ThreadEvent(.object(["type": .string("thread_generating"), "data": .object([
                "id": .string("kid"), "isGenerating": .bool(on)
            ])]))!)
            XCTAssertEqual(app.canArchive(top), !on)
        }
    }

    func testArchivePicked() async {
        let tree = [chat("g", #"{"gtdStatus":"done","leadParentId":"k"}"#), chat("k", #"{"gtdStatus":"in_progress","leadParentId":"l"}"#), chat("l", #"{"gtdStatus":"todo"}"#)]
        XCTAssertEqual(AppModel.leadsFirst(tree, ["g", "l"]), ["l", "g"]); XCTAssertEqual(AppModel.leadsFirst(tree, ["g", "k", "l"]), ["l", "k", "g"])
        let backend = ArchiveBackend(refuses: "/api/threads/fail", leads: "{}"); let app = AppModel(); app.useBackendForTesting(backend)
        app.seedThreadsForTesting(tree + [chat("loose"), chat("fail"), chat("old", #"{"gtdStatus":"archived","archivedFrom":"done"}"#), chat("busy", gen: true)])
        await app.refreshActiveLeads()
        XCTAssertTrue(app.canArchive(chat("ok"))); XCTAssertFalse(app.canArchive(chat("old", #"{"gtdStatus":"archived"}"#))); XCTAssertFalse(app.canArchive(chat("busy", gen: true)))
        let done = await app.archiveThreads(["g", "l", "loose", "fail", "old", "busy"])
        XCTAssertEqual(Set(done.undo), ["l", "loose"]); XCTAssertEqual(done.count, 3); XCTAssertEqual(Set(backend.puts), ["/api/threads/l", "/api/threads/loose"])
        XCTAssertEqual(app.threads.first { $0.id == "fail" }?.gtdStatus, "inbox"); XCTAssertEqual(app.threads.first { $0.id == "busy" }?.gtdStatus, "inbox")
        for id in done.undo { await app.unarchiveThread(id) }
        for (id, was) in ["g": "done", "k": "in_progress", "l": "todo", "loose": "inbox", "old": "archived"] { XCTAssertEqual(app.threads.first { $0.id == id }?.gtdStatus, was, id) }
    }

    /// A Lead whose chats still work stays: the chats it leads would go with it.
    func testAWorkingLeadStays() async {
        let backend = ArchiveBackend(leads: #"{"leads":[{"ref":"alma:l","active":true,"counts":{"total":1,"working":1}},{"ref":"alma:idle","active":true,"counts":{"total":1}}]}"#)
        let app = AppModel(); app.useBackendForTesting(backend)
        app.seedThreadsForTesting([chat("top"), chat("l", #"{"leadParentId":"top"}"#), chat("idle")])
        await app.refreshActiveLeads()
        XCTAssertFalse(app.canArchive(chat("l"))); XCTAssertFalse(app.canArchive(chat("top"))); XCTAssertTrue(app.canArchive(chat("idle")))
        for id in ["l", "top"] { await app.setThreadStatus(id, to: "archived") }
        let done = await app.archiveThreads(["top", "l", "idle"])
        XCTAssertEqual(done.undo, ["idle"]); XCTAssertEqual(backend.puts, ["/api/threads/idle"])
        await app.setThreadStatus("top", to: "done")
        XCTAssertEqual(app.threads.first { $0.id == "top" }?.gtdStatus, "done")
    }

    /// Until the computer has told which Leads work, one that leads chats waits; an older Alma has none to tell of.
    func testALeadWaitsUntilItsWorkIsKnown() async {
        for (status, waits) in [(500, true), (404, false), (200, false)] {
            let backend = ArchiveBackend(leads: "{}", leadStatus: status)
            let app = AppModel(); app.useBackendForTesting(backend)
            app.seedThreadsForTesting([chat("top"), chat("kid", #"{"leadParentId":"top"}"#), chat("loose")])
            XCTAssertFalse(app.canArchive(chat("top"))); XCTAssertTrue(app.canArchive(chat("loose")))
            await app.refreshActiveLeads()
            XCTAssertEqual(app.canArchive(chat("top")), !waits, "\(status)")
            await app.setThreadStatus("top", to: "archived")
            XCTAssertEqual(backend.puts, waits ? [] : ["/api/threads/top"], "\(status)")
        }
    }
}
private final class ArchiveBackend: Backend, @unchecked Sendable {
    private let lock = NSLock(); private var sent: [String] = []; private let refused: String?; private let leads: String?; private let leadStatus: Int
    var puts: [String] { lock.withLock { sent } }; var displayName: String { "Test" }; var isEncrypted: Bool { false }
    init(refuses: String? = nil, leads: String? = nil, leadStatus: Int = 200) { refused = refuses; self.leads = leads; self.leadStatus = leadStatus }
    func request(_ m: String, _ p: String, headers: [String: String], body: Data?) async throws -> HTTPResponse {
        if m == "GET", p == "/api/lead/all", let leads { return HTTPResponse(status: leadStatus, headers: ["content-type": "application/json"], body: Data(leads.utf8)) }
        guard m == "PUT", p != refused else { throw URLError(.timedOut) }; lock.withLock { sent.append(p) }
        return HTTPResponse(status: 200, headers: ["content-type": "application/json"], body: Data("{}".utf8))
    }
    func stream(_ m: String, _ p: String, headers: [String: String], body: Data?) async throws -> (RelayResponseHead, AsyncThrowingStream<Data, Error>) { throw URLError(.timedOut) }
    func socket(path: String) async throws -> any BackendSocket { throw URLError(.timedOut) }; func shutdown() async {}
}
