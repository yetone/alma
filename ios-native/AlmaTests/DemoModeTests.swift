import XCTest
@testable import Alma

/// The demo for someone without a computer (Demo/): its link, the made-up
/// computer's answers read by the app's own parsers, and that it leaves
/// nothing behind.
final class DemoModeTests: XCTestCase {
    private func api() -> AlmaAPI { AlmaAPI(backend: DemoBackend(), scope: nil) }

    private func json(_ c: DemoComputer, _ method: String, _ path: String, _ body: JSONValue? = nil) async -> JSONValue? {
        await c.answer(method, path, body: body)?.json
    }

    private func rpc(_ c: DemoComputer, _ method: String, _ params: JSONValue) async -> JSONValue? {
        await json(c, "POST", "/api/herdr/rpc", ["method": .string(method), "params": params])
    }

    // MARK: The way in

    func testOnlyTheDemoLinkOpensIt() {
        for s in ["alma://demo", "alma://demo/", " alma://demo\n", "ALMA://Demo"] { XCTAssertTrue(DemoMode.isLink(s), s) }
        for s in ["", "demo", "alma://", "alma://share", "alma://demo/x", "https://demo", "https://relay.alma.now/c/demo", "alma://demon"] {
            XCTAssertFalse(DemoMode.isLink(s), s)
        }
    }

    /// The demo is not a pairing link, and a pairing link is not the demo.
    func testItIsNoPairingLink() {
        XCTAssertNil(PairingLink.parse(DemoMode.link))
        XCTAssertTrue(DemoMode.pairing().isDemo)
        XCTAssertEqual(DemoMode.pairing().link.target.host(), "demo.invalid")
        XCTAssertEqual(DemoMode.pairing().link.code, "")
    }

    // MARK: What the pages read

    func testChatsReadAsTheAppReadsThem() async throws {
        let api = api()
        let ok = try await api.health()
        XCTAssertTrue(ok)
        let threads = try await api.threads()
        XCTAssertEqual(threads.count, DemoData.chats.count)
        let models = try await api.models(), workspaces = try await api.workspaces()
        XCTAssertFalse(models.isEmpty)
        XCTAssertFalse(workspaces.isEmpty)
        _ = try await api.settings()
        for t in threads {
            let page = try await api.threadPage(t.id)
            XCTAssertFalse(page.messages.isEmpty, t.id)
        }
    }

    func testAgentsReadAsTheAppReadsThem() async throws {
        let snap = HerdrSnapshot(DemoData.snapshot(DemoData.agents))
        XCTAssertEqual(snap.panes.count, DemoData.agents.count)
        XCTAssertEqual(Set(snap.panes.map(\.tabID)), Set(snap.tabs.map(\.id)))
        XCTAssertEqual(Set(snap.tabs.map(\.workspaceID)), Set(snap.workspaces.map(\.id)))
        let c = DemoComputer()
        for a in DemoData.agents {
            let page = await json(c, "GET", "/api/herdr/chat?pane=\(a.pane)&limit=50")
            XCTAssertFalse(page?["page"]?["items"]?.array?.isEmpty ?? true, a.pane)
        }
    }

    /// The card over the composer is read off the agent's screen.
    func testBlockedAgentsAskInAWayTheAppReads() async {
        let c = DemoComputer()
        for (pane, options) in [("p1", 2), ("p2", 3)] {
            let read = await rpc(c, "pane.read", ["pane_id": .string(pane)])
            let text = read?["result"]?["read"]?["text"]?.string ?? ""
            let prompt = PendingPrompt.parse(text)
            XCTAssertEqual(prompt?.options.count, options, pane)
            XCTAssertEqual(prompt?.options.first?.selected, true, pane)
        }
    }

    // MARK: What it does

    func testApprovingLetsTheAgentFinish() async throws {
        let c = DemoComputer(working: .milliseconds(20))
        _ = await rpc(c, "pane.send_keys", ["pane_id": "p1", "keys": ["1"]])
        try await Task.sleep(for: .milliseconds(400))
        let items = await json(c, "GET", "/api/herdr/chat?pane=p1")?["page"]?["items"]?.array ?? []
        XCTAssertEqual(items.last?["kind"]?.string, "assistant")
        XCTAssertFalse(items.contains { $0["tool"]?["done"]?.bool == false })
        let text = await rpc(c, "pane.read", ["pane_id": "p1"])?["result"]?["read"]?["text"]?.string ?? ""
        XCTAssertNil(PendingPrompt.parse(text))
    }

    func testAMessageGetsAReplyThatSaysItIsTheDemo() async throws {
        let c = DemoComputer(gap: .milliseconds(1))
        let id = DemoData.chats[0].id
        let before = await json(c, "GET", "/api/threads/\(id)")?["messages"]?.array?.count ?? 0
        await c.receive(["type": "generate_response", "data": ["threadId": .string(id), "userMessage": ["role": "user", "parts": [["type": "text", "text": "Hello"]]]]], on: "/ws/threads")
        var row: JSONValue?
        for _ in 0..<100 {
            try await Task.sleep(for: .milliseconds(50))
            row = await json(c, "GET", "/api/threads/\(id)")
            if row?["isGenerating"]?.bool == false, row?["messages"]?.array?.count == before + 2 { break }
        }
        XCTAssertEqual(row?["messages"]?.array?.count, before + 2)
        XCTAssertEqual(row?["messages"]?.array?.last?["message"]?["parts"]?.array?.first?["text"]?.string, DemoData.reply)
    }

    func testUnknownQuestionsAreNotFound() async {
        let c = DemoComputer()
        for path in ["/api/nothing", "/api/threads/none", "/api/bots", "/elsewhere"] {
            let a = await c.answer("GET", path, body: nil)
            XCTAssertEqual(a?.status, 404, path)
        }
    }

    /// Left, it answers nobody and its links end.
    func testShutdownEndsIt() async throws {
        let b = DemoBackend()
        let socket = try await b.socket(path: "/ws/threads")
        await b.shutdown()
        for await _ in socket.messages {}
        do {
            _ = try await b.request("GET", "/api/health", headers: [:], body: nil)
            XCTFail("answered after shutdown")
        } catch { XCTAssertEqual((error as? URLError)?.code, .cancelled) }
        do {
            _ = try await b.socket(path: "/ws/threads")
            XCTFail("linked after shutdown")
        } catch {}
    }

    // MARK: Leaving

    @MainActor func testItIsStoredNowhereAndLeavesNothing() async throws {
        let stored = PairingStore.loadAll().map(\.id), active = PairingStore.activeId
        let app = AppModel()
        let was = app.pairing?.id
        app.startDemo()
        XCTAssertTrue(app.inDemo)
        XCTAssertEqual(app.pairings.map(\.id), [DemoMode.pairingId])
        XCTAssertEqual(PairingStore.loadAll().map(\.id), stored)
        XCTAssertEqual(PairingStore.activeId, active)
        for base in ["personal.thread", "threads.macProjectOrder", "boards.known"] {
            UserDefaults.standard.set("x", forKey: "\(base).\(DemoMode.pairingId)")
        }
        app.leaveDemo()
        XCTAssertFalse(app.inDemo)
        XCTAssertEqual(app.pairing?.id, was)
        XCTAssertEqual(app.pairings.map(\.id), stored)
        XCTAssertEqual(PairingStore.activeId, active)
        let left = UserDefaults.standard.dictionaryRepresentation().keys.filter { $0.hasSuffix(".\(DemoMode.pairingId)") }
        XCTAssertEqual(left, [])
    }

    /// The game page is another site's: it opens web and App Store pages,
    /// never another app by its own scheme.
    func testTheGamePageOpensNoOtherApps() {
        for s in ["https://screen.toys/", "HTTP://example.com", "itms-apps://apps.apple.com/app/id1"] {
            XCTAssertTrue(FirewoodKeeper.opensOutside(URL(string: s)!), s)
        }
        for s in ["tel:123", "alma://demo", "file:///etc/hosts", "javascript:alert(1)"] {
            XCTAssertFalse(FirewoodKeeper.opensOutside(URL(string: s)!), s)
        }
    }
}
