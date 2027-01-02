import QuartzCore
import SwiftUI
import UIKit
import XCTest
@testable import Alma

/// PM-884: a folded Duo's tabs, switched. One home was moved between them and
/// built again every time: herdr's list came up in the sidebar's layout and
/// then moved up beside the rail, and the search field stood 18pt too high
/// and slid down. Each tab keeps its home now, and a page comes in where it
/// stays. Needs a Duo: an iPhone Duo simulator, or TEST_RUNNER_ALMA_DEV_DUO=1.
@MainActor
final class DuoTabSwitchTests: XCTestCase {
    private var app: AppModel!
    private var window: UIWindow!
    private var saved: [String: Any?] = [:]

    private func settle(_ s: Double) { RunLoop.main.run(until: Date().addingTimeInterval(s)) }

    override func setUp() async throws {
        try XCTSkipUnless(OrientationLock.isDuo, "a Duo's tabs only")
        let keys = ["home.personal", "threads.layout", PhoneUse.key, "agents.sortChats", "agents.groupByWorkspace", "inbox.available"]
        for k in keys { saved[k] = UserDefaults.standard.object(forKey: k) }
        UserDefaults.standard.set(false, forKey: "home.personal")
        UserDefaults.standard.set("recents", forKey: "threads.layout")
        UserDefaults.standard.set(true, forKey: "inbox.available")
        UserDefaults.standard.set(PhoneUse.both.rawValue, forKey: PhoneUse.key)
        app = AppModel()
        app.devSeedThreads((0..<100).map { i in
            let at = Date(timeIntervalSince1970: 1_800_000_000 - Double(i) * 60).ISO8601Format()
            return ChatThread(.object(["id": .string("t\(i)"), "title": .string("Chat \(i)"),
                                       "createdAt": .string(at), "updatedAt": .string(at)]))!
        }, workspaces: [], labels: [])
        let snap = DuoSideSwitchCostTests.bigSnapshot(tabs: 120)
        let backend = FakeHerdrBackend(reachable: true, snapshot: snap)
        app.useBackendForTesting(backend)
        app.devUseAgents(AgentsModel(backend: backend), snapshot: snap)
        let scene = try XCTUnwrap(UIApplication.shared.connectedScenes.first as? UIWindowScene)
        window = UIWindow(windowScene: scene)
        window.rootViewController = UIHostingController(rootView: ThreadsView().environment(app))
        window.makeKeyAndVisible()
        window.layoutIfNeeded()
        settle(1.5)
    }

    override func tearDown() async throws {
        window?.isHidden = true
        window?.rootViewController = nil
        window = nil
        app = nil
        for (k, v) in saved { UserDefaults.standard.set(v, forKey: k) }
    }

    private func home() throws -> DuoHomeController { try XCTUnwrap(DuoHomeController.current) }

    private func show(_ side: SidebarSide) { app.devSideRequest = side; settle(0.9) }

    private static func all<T: UIView>(_ type: T.Type, in view: UIView) -> [T] {
        (view as? T).map { [$0] } ?? [] + view.subviews.flatMap { all(type, in: $0) }
    }

    /// Where the list's first rows and its search field are drawn, whole points.
    private func places() -> [Int]? {
        guard let list = DuoHomeController.current?.listHost.view, list.window === window else { return nil }
        func y(_ v: UIView) -> Int? {
            let layer = v.layer.presentation() ?? v.layer
            return Int((layer.superlayer.map { $0.convert(layer.frame, to: window.layer.presentation() ?? window.layer) } ?? layer.frame).minY.rounded())
        }
        guard let rows = Self.all(UICollectionView.self, in: list).first(where: { $0.bounds.height > 200 }) else { return nil }
        let cells = rows.visibleCells.compactMap(y).sorted().prefix(4)
        guard !cells.isEmpty, let field = Self.all(UITextField.self, in: list).first.flatMap(y) else { return nil }
        return Array(cells) + [field]
    }

    private final class Ticks: NSObject {
        var each: () -> Void = {}
        @objc func tick(_ link: CADisplayLink) { each() }
    }

    /// Every frame of the page a switch brings in, from its first on.
    private func frames(to side: SidebarSide) throws -> [[Int]] {
        let old = try home()
        var seen: [[Int]] = []
        let ticks = Ticks()
        ticks.each = { [unowned self] in
            guard DuoHomeController.current !== old, let now = places() else { return }
            seen.append(now)
        }
        let link = CADisplayLink(target: ticks, selector: #selector(Ticks.tick(_:)))
        link.add(to: .main, forMode: .common)
        app.devSideRequest = side
        // A busy machine takes its time; what counts is the frames after.
        let end = Date().addingTimeInterval(8)
        while seen.isEmpty, Date() < end { settle(0.05) }
        settle(0.9)
        link.invalidate()
        return seen
    }

    func testAPageComesInWhereItStays() throws {
        for (round, side) in [SidebarSide.herdr, .alma, .herdr, .alma, .inbox, .alma].enumerated() {
            if side == .inbox { show(.inbox); continue }
            let seen = try frames(to: side)
            let last = try XCTUnwrap(seen.last, "\(side) never came in (switch \(round))")
            let moved = seen.filter { zip($0, last).contains { abs($0 - $1) > 1 } }
            print("DUOTAB \(round) \(side) frames \(seen.count) moved \(moved.count) first \(seen[0]) last \(last)")
            XCTAssertTrue(moved.isEmpty, "\(side), switch \(round): \(moved.count) frames out of place, the first \(seen[0]), settled \(last)")
        }
    }

    func testEachTabKeepsItsHome() throws {
        let alma = try home()
        show(.herdr)
        let herdr = try home()
        XCTAssertFalse(herdr === alma, "herdr's tab has no home of its own")
        show(.alma)
        XCTAssertTrue(try home() === alma, "Alma's home was built again")
        let live = BodyStats.agentsListLive, idle = BodyStats.agentsListIdle, changed = BodyStats.agentsListChanged
        for _ in 0..<3 {
            show(.herdr)
            XCTAssertTrue(try home() === herdr, "herdr's home was built again")
            show(.alma)
            XCTAssertTrue(try home() === alma, "Alma's home was built again")
        }
        XCTAssertEqual(BodyStats.agentsListIdle - idle, 0, "leaving herdr's tab built its list again")
        XCTAssertLessThanOrEqual(BodyStats.agentsListLive - live, BodyStats.agentsListChanged - changed + 1,
                                 "coming back to herdr's tab built its list with nothing changed")
    }

    /// A chat open when its tab is left: the tab comes back as its list, and
    /// its rows open again.
    func testAnOpenChatIsClosedWhileItsTabIsAway() throws {
        let alma = try home()
        for round in 0..<2 {
            app.requestedThreadId = "t3"
            settle(1)
            let stack = try XCTUnwrap(alma.listHost.navigationController)
            XCTAssertEqual(stack.viewControllers.count, 2, "the chat didn't open (round \(round))")
            show(.herdr)
            XCTAssertFalse(try home() === alma)
            XCTAssertEqual(stack.viewControllers.count, 1, "the chat is still open under the list (round \(round))")
            show(.alma)
            XCTAssertTrue(try home() === alma)
            XCTAssertTrue(stack.topViewController === alma.listHost, "Alma's tab came back on the chat (round \(round))")
        }
    }

    /// Shared into Alma with herdr's tab up: the sheet is the chat list's, and
    /// that list is out of sight now instead of not built.
    func testAShareOnHerdrsTabStillAsksForAChat() throws {
        show(.herdr)
        show(.alma)
        show(.herdr)
        app.pendingShare = ShareInbox.Payload(id: "s", text: "Shared", files: [], at: .now)
        settle(0.8)
        show(.alma)
        settle(0.8)
        var top = window.rootViewController
        while let next = top?.presentedViewController { top = next }
        XCTAssertFalse(top === window.rootViewController, "the share was lost")
        app.pendingShare = nil
        settle(0.8)
    }
}
