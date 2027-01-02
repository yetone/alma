import UIKit
import XCTest

/// The header's title capsule beside its circle buttons (one height, one
/// line), and the capsule held down, lifted for its menu and put back,
/// which must not lose its top and bottom. PNGs and the elements' frames (`frames.txt`)
/// go to DESIGN_SHOTS_DIR, to look over; skipped without it. The frames
/// alone can't settle the heights: a toolbar button's accessibility frame
/// is its label, not the glass drawn around it.
final class HeaderCapsuleShotsUITests: XCTestCase {
    override func setUp() { continueAfterFailure = true }
    override func tearDown() { XCUIDevice.shared.orientation = .portrait }

    private var dir: String? { ProcessInfo.processInfo.environment["DESIGN_SHOTS_DIR"] }
    private var suffix: String { ProcessInfo.processInfo.environment["DESIGN_SHOTS_SUFFIX"] ?? "" }

    private func shot(_ name: String) {
        guard let dir else { return }
        try? FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
        try? XCUIScreen.main.screenshot().pngRepresentation
            .write(to: URL(fileURLWithPath: dir).appendingPathComponent("\(name)\(suffix).png"))
    }

    private func note(_ line: String) {
        print(line)
        guard let dir else { return }
        let url = URL(fileURLWithPath: dir).appendingPathComponent("frames\(suffix).txt")
        let old = (try? String(contentsOf: url, encoding: .utf8)) ?? ""
        try? (old + line + "\n").write(to: url, atomically: true, encoding: .utf8)
    }

    /// The bar's widest button is the title capsule.
    private func capsule(_ app: XCUIApplication) -> XCUIElement {
        let bar = app.navigationBars.firstMatch
        XCTAssertTrue(bar.waitForExistence(timeout: 30))
        var best: XCUIElement?
        for b in bar.buttons.allElementsBoundByIndex where b.frame.width > (best?.frame.width ?? 0) { best = b }
        return best ?? bar.buttons.firstMatch
    }

    /// The glass of a chat's title, which is words and no button: their box
    /// and the capsule's inset either side. `capsule` takes the bar's widest
    /// button, and in a chat that is the Subagents circle: a test that
    /// looked for the title there measured the circle against itself.
    private func chatCapsule(_ app: XCUIApplication) -> CGRect {
        let screen = app.windows.firstMatch.frame
        let words = chatTitles(app).map { $0.frame }.filter { screen.intersects($0) }.min { $0.width < $1.width }
        guard let words else {
            XCTFail("no chat title in the bar: \(barTexts(app))")
            return .zero
        }
        return words.insetBy(dx: -14, dy: (words.height - 44) / 2)
    }

    /// The bars' elements that read as the long title the tests give a chat:
    /// the words as they show, and the whole run of them behind the
    /// capsule's ends. Not the bar's own title, a point wide and unseen.
    private func chatTitles(_ app: XCUIApplication) -> [XCUIElement] {
        app.navigationBars.descendants(matching: .any)
            .matching(NSPredicate(format: "label BEGINSWITH '魔兽永恒术士'"))
            .allElementsBoundByIndex.filter { $0.exists && $0.frame.width > 4 }
    }

    private func check(_ app: XCUIApplication, _ name: String, circle: XCUIElement) {
        let cap = capsule(app)
        XCTAssertTrue(circle.waitForExistence(timeout: 10))
        note("\(name): capsule \(cap.frame) circle \(circle.frame)")
        shot("\(name)-rest")
    }

    func testChatHeader() throws {
        try XCTSkipIf(dir == nil, "DESIGN_SHOTS_DIR not set")
        let app = XCUIApplication()
        app.launchEnvironment = ["ALMA_DEV_SCREEN": "design", "ALMA_DEV_NO_SAFE_MODE": "1", "ALMA_DEV_DESIGN_IDLE": "1", "ALMA_DEV_DESIGN_LONG": "12"]
        app.launch()
        sleep(3)
        let circle = app.navigationBars.firstMatch.buttons.matching(NSPredicate(format: "label IN {'Workspace', '工作区'}")).firstMatch
        check(app, "chat", circle: circle)
        capsule(app).press(forDuration: 1.2)
        sleep(1)
        shot("chat-held")
    }

    /// A long title in a chat that has delegated, pushed over the list (a
    /// back button on the left, the capsule centred): the bar's trailing
    /// glass holds two circles (Subagents, Workspace), and the capsule must
    /// end short of it, not run under it (Been, iPhone 17 Pro Max). Runs
    /// without DESIGN_SHOTS_DIR.
    func testChatHeaderLongTitleClearsSubagents() throws {
        let app = XCUIApplication()
        app.launchArguments = ["-AppleLanguages", "(zh-Hans)", "-AppleLocale", "zh_CN"]
        app.launchEnvironment = ["ALMA_DEV_SCREEN": "threads", "ALMA_DEV_NO_SAFE_MODE": "1", "ALMA_DEV_THREADS_OPEN": "c2",
                                 "ALMA_DEV_THREADS_SUBAGENT": "1",
                                 "ALMA_DEV_THREADS_TITLE": "魔兽永恒术士转职建议以及天赋和装备的完整搭配方案"]
        app.launch()
        sleep(4)
        let bar = app.navigationBars.firstMatch
        let subagents = bar.buttons.matching(NSPredicate(format: "label IN {'Subagents', '子 Agent'}")).firstMatch
        XCTAssertTrue(subagents.waitForExistence(timeout: 15))
        let cap = chatCapsule(app)
        let back = bar.buttons.element(boundBy: 0)
        note("long-title: capsule \(cap) back \(back.frame) subagents \(subagents.frame) window \(app.windows.firstMatch.frame)")
        shot("chat-long-title")
        // The button's frame is its symbol; the trailing glass starts ~4pt
        // left of it.
        XCTAssertLessThanOrEqual(cap.maxX, subagents.frame.minX - 8, "title capsule runs under the trailing glass")
        XCTAssertGreaterThan(cap.minX, back.frame.maxX, "title capsule runs under the back button")
    }

    /// A chat with a project and a long title, the back swipe started and
    /// let go halfway so the page springs back: the bar must come back as
    /// it was — one capsule, between the back button and the trailing
    /// glass (Been, iPhone 17 Pro Max: "右滑一半回弹，项目名字出来，产生重叠").
    /// Runs without DESIGN_SHOTS_DIR; with it, shots before, mid-swipe and
    /// after.
    func testChatHeaderAfterCancelledBackSwipe() throws {
        try cancelledBackSwipe(under: nil, name: "list")
    }

    /// The same, over another chat (a thread link followed): the page
    /// under it has a capsule of its own, which the half swipe brings in.
    func testChatHeaderAfterCancelledBackSwipeOverChat() throws {
        try cancelledBackSwipe(under: "c3", name: "chat")
    }

    /// A chat swiped all the way back to the list over Alma's home: the
    /// list's back button, gear and title come in as one leading group
    /// (Discord: Been, "< 键貌似被分离出来了，体感上应该跟着标题一起走"),
    /// in that order, the title clear of the trailing glass. With
    /// DESIGN_SHOTS_DIR, `swiping` marks the finger down for a host-side
    /// screenshot loop.
    func testListHeaderAfterSwipeBack() throws {
        let app = XCUIApplication()
        app.launchArguments = ["-AppleLanguages", "(zh-Hans)", "-AppleLocale", "zh_CN"]
        // Been's way in: Alma's home, its Chats button, a chat from the list.
        app.launchEnvironment = ["ALMA_DEV_SCREEN": "threads", "ALMA_DEV_NO_SAFE_MODE": "1", "ALMA_DEV_THREADS_PERSONAL": "1"]
        app.launch()
        let chats = app.buttons.matching(NSPredicate(format: "label IN {'Chats and search', '对话和搜索'}")).firstMatch
        XCTAssertTrue(chats.waitForExistence(timeout: 15), "no Chats button on Alma's home")
        chats.tap()
        let row = app.staticTexts["Why is Friday's TestFlight build missing"].firstMatch
        XCTAssertTrue(row.waitForExistence(timeout: 10), "the list didn't open")
        row.tap()
        sleep(3)
        note("swipe-back before texts: \(barTexts(app))")
        let window = app.windows.firstMatch
        let marker = dir.map { URL(fileURLWithPath: $0).appendingPathComponent("swiping") }
        if let marker { FileManager.default.createFile(atPath: marker.path, contents: Data("back-1".utf8)) }
        window.coordinate(withNormalizedOffset: CGVector(dx: 0.005, dy: 0.5))
            .press(forDuration: 0.05, thenDragTo: window.coordinate(withNormalizedOffset: CGVector(dx: 0.7, dy: 0.5)),
                   withVelocity: .slow, thenHoldForDuration: 2)
        if let marker { try? FileManager.default.removeItem(at: marker) }
        sleep(3)
        // The header is the page's own, its bar hidden: it moves with the
        // rows on a swipe instead of trailing them (Discord: Been, "只有这组
        // 元素慢半拍").
        let gear = app.buttons.matching(NSPredicate(format: "label IN {'Settings', '设置'}")).firstMatch
        XCTAssertTrue(gear.waitForExistence(timeout: 10), "not back on the list")
        let back = app.buttons.matching(NSPredicate(format: "label IN {'Back', '返回'}")).firstMatch
        XCTAssertTrue(back.exists && back.isHittable, "no back button on the list")
        let screen = window.frame
        let gearY = gear.frame.midY
        var header: [(label: String, frame: CGRect)] = []
        for b in app.buttons.allElementsBoundByIndex where b.exists {
            let f = b.frame
            if screen.intersects(f) && abs(f.midY - gearY) < 12 { header.append((b.label, f)) }
        }
        let described = header.map { h -> String in "\(h.label)@\(Int(h.frame.minX))-\(Int(h.frame.maxX))" }
        note("swipe-back after: bars \(app.navigationBars.count) back \(back.frame) gear \(gear.frame) header \(described)")
        shot("list-after-swipe-back")
        XCTAssertFalse(app.navigationBars.firstMatch.exists && app.navigationBars.firstMatch.frame.height > 20 && app.navigationBars.firstMatch.isHittable,
                       "the list still shows the system bar")
        let gearMax = gear.frame.maxX
        let titles = header.filter { h -> Bool in h.frame.minX > gearMax - 1 && h.frame.width > 30 }
        guard let title = titles.max(by: { a, b -> Bool in a.frame.width < b.frame.width }) else { return XCTFail("no title in the list's header") }
        let titleMax = title.frame.maxX
        let after: [CGFloat] = header.filter { h -> Bool in h.frame.minX > titleMax }.map { h -> CGFloat in h.frame.minX }
        let trailing = after.min() ?? screen.maxX
        XCTAssertGreaterThan(back.frame.maxX, 0)
        XCTAssertLessThan(back.frame.maxX, gear.frame.minX + 1, "the back button is not first")
        XCTAssertLessThan(gear.frame.maxX, title.frame.minX + 1, "the title is not after the gear")
        XCTAssertLessThan(title.frame.minX - gear.frame.maxX, 32, "the title stands apart from back and gear")
        XCTAssertLessThan(title.frame.maxX, trailing, "the title runs under the trailing buttons")
        XCTAssertEqual(title.frame.midY, gear.frame.midY, accuracy: 3, "the title is off the gear's line")

        // With the bar hidden, the edge swipe still goes back to the home.
        if let marker { FileManager.default.createFile(atPath: marker.path, contents: Data("home".utf8)) }
        window.coordinate(withNormalizedOffset: CGVector(dx: 0.005, dy: 0.5))
            .press(forDuration: 0.05, thenDragTo: window.coordinate(withNormalizedOffset: CGVector(dx: 0.7, dy: 0.5)),
                   withVelocity: .slow, thenHoldForDuration: 2)
        if let marker { try? FileManager.default.removeItem(at: marker) }
        XCTAssertTrue(chats.waitForExistence(timeout: 5) && chats.isHittable, "the edge swipe didn't go back to Alma's home")
        shot("home-after-swipe-back")
        // And the back button does too.
        chats.tap()
        XCTAssertTrue(back.waitForExistence(timeout: 5), "the list didn't open again")
        sleep(1)
        back.tap()
        XCTAssertTrue(chats.waitForExistence(timeout: 5), "Back didn't return to Alma's home")
        sleep(1)
        XCTAssertTrue(chats.isHittable, "Back didn't return to Alma's home")
    }

    /// A chat opened over Alma's home draws its header in the page too, its
    /// bar hidden: back, the title capsule and the trailing circles on one
    /// line that moves with the messages on a back swipe instead of half a
    /// beat behind them (Discord: Been, "对话页的顶栏也慢半拍"). A swipe let go
    /// halfway leaves it where it was; a full one goes back to the list.
    /// With DESIGN_SHOTS_DIR, `swiping` marks the finger down for a
    /// host-side screenshot loop.
    func testChatHeaderInPageOverHome() throws {
        let app = XCUIApplication()
        app.launchArguments = ["-AppleLanguages", "(zh-Hans)", "-AppleLocale", "zh_CN"]
        app.launchEnvironment = ["ALMA_DEV_SCREEN": "threads", "ALMA_DEV_NO_SAFE_MODE": "1", "ALMA_DEV_THREADS_PERSONAL": "1", "ALMA_DEV_THREADS_SUBAGENT": "1"]
        app.launch()
        let chats = app.buttons.matching(NSPredicate(format: "label IN {'Chats and search', '对话和搜索'}")).firstMatch
        XCTAssertTrue(chats.waitForExistence(timeout: 15), "no Chats button on Alma's home")
        chats.tap()
        let row = app.staticTexts["Why is Friday's TestFlight build missing"].firstMatch
        XCTAssertTrue(row.waitForExistence(timeout: 10), "the list didn't open")
        row.tap()
        sleep(3)
        let window = app.windows.firstMatch
        let screen = window.frame
        func header(_ when: String) -> (back: CGRect, title: CGRect, trailing: [CGRect])? {
            let back = app.buttons.matching(NSPredicate(format: "label IN {'Back', '返回'}")).allElementsBoundByIndex
                .filter { $0.exists && $0.isHittable && screen.intersects($0.frame) }.first
            guard let back else { XCTFail("\(when): no back button in the chat"); return nil }
            let line = app.buttons.allElementsBoundByIndex
                .filter { $0.exists && screen.intersects($0.frame) && abs($0.frame.midY - back.frame.midY) < 12 }
            note("chat-in-page \(when): bars \(app.navigationBars.count) \(line.map { "\($0.label)@\(Int($0.frame.minX))-\(Int($0.frame.maxX)),\(Int($0.frame.minY))h\(Int($0.frame.height))" })")
            shot("chat-in-page-\(when)")
            guard let title = line.filter({ $0.frame.minX > back.frame.maxX && $0.frame.width > 90 }).max(by: { $0.frame.width < $1.frame.width })
            else { XCTFail("\(when): no title capsule beside the back button"); return nil }
            let trailing = line.filter { $0.frame.minX >= title.frame.maxX }.map { $0.frame }
            XCTAssertFalse(app.navigationBars.firstMatch.exists && app.navigationBars.firstMatch.isHittable
                           && app.navigationBars.firstMatch.frame.height > 20, "\(when): the chat still shows the system bar")
            XCTAssertEqual(title.frame.midY, back.frame.midY, accuracy: 3, "\(when): the title is off the back button's line")
            XCTAssertLessThan(title.frame.minX - back.frame.maxX, 24, "\(when): the title stands apart from the back button")
            XCTAssertFalse(trailing.isEmpty, "\(when): no subagents/workspace circle")
            // The header never widens the page: the row and the composer
            // stay inside the window (Discord: QC, both ran off the edges).
            for b in line where b.frame.width > 0 {
                XCTAssertGreaterThanOrEqual(b.frame.minX, screen.minX - 0.5, "\(when): \(b.label) starts off the window")
                XCTAssertLessThanOrEqual(b.frame.maxX, screen.maxX + 0.5, "\(when): \(b.label) ends off the window")
            }
            let field = app.descendants(matching: .any)["composerField"].firstMatch
            if field.exists {
                note("chat-in-page \(when): composer \(Int(field.frame.minX))-\(Int(field.frame.maxX)) window \(Int(screen.width))")
                XCTAssertGreaterThanOrEqual(field.frame.minX, screen.minX, "\(when): the composer starts off the window")
                XCTAssertLessThanOrEqual(field.frame.maxX, screen.maxX, "\(when): the composer ends off the window")
            }
            if let first = trailing.map(\.minX).min() {
                XCTAssertLessThanOrEqual(title.frame.maxX, first - 8, "\(when): the title runs under the trailing circles")
            }
            return (back.frame, title.frame, trailing)
        }
        guard let before = header("opened") else { return }
        let marker = dir.map { URL(fileURLWithPath: $0).appendingPathComponent("swiping") }
        for (round, (reach, hold)) in zip(1..., [(0.36, 0.3), (0.4, 2.0)] as [(CGFloat, TimeInterval)]) {
            if let marker { FileManager.default.createFile(atPath: marker.path, contents: Data("chat-\(round)".utf8)) }
            window.coordinate(withNormalizedOffset: CGVector(dx: 0.005, dy: 0.5))
                .press(forDuration: 0.05, thenDragTo: window.coordinate(withNormalizedOffset: CGVector(dx: reach, dy: 0.5)),
                       withVelocity: .slow, thenHoldForDuration: hold)
            if let marker { try? FileManager.default.removeItem(at: marker) }
            sleep(3)
            guard let after = header("cancelled-\(round)") else { return }
            XCTAssertEqual(after.back.minX, before.back.minX, accuracy: 1, "round \(round): the back button moved")
            XCTAssertEqual(after.title.minX, before.title.minX, accuracy: 1, "round \(round): the title moved")
            XCTAssertEqual(after.title.width, before.title.width, accuracy: 1, "round \(round): the title came back another size")
        }
        // The edge swipe, its bar hidden, still goes back to the list.
        if let marker { FileManager.default.createFile(atPath: marker.path, contents: Data("chat-back".utf8)) }
        window.coordinate(withNormalizedOffset: CGVector(dx: 0.005, dy: 0.5))
            .press(forDuration: 0.05, thenDragTo: window.coordinate(withNormalizedOffset: CGVector(dx: 0.7, dy: 0.5)),
                   withVelocity: .slow, thenHoldForDuration: 2)
        if let marker { try? FileManager.default.removeItem(at: marker) }
        let gear = app.buttons.matching(NSPredicate(format: "label IN {'Settings', '设置'}")).firstMatch
        XCTAssertTrue(gear.waitForExistence(timeout: 5) && gear.isHittable, "the edge swipe didn't go back to the list")
        // And the back circle does too.
        row.tap()
        sleep(2)
        let back = app.buttons.matching(NSPredicate(format: "label IN {'Back', '返回'}")).allElementsBoundByIndex
            .filter { $0.exists && $0.isHittable && screen.intersects($0.frame) }.first
        XCTAssertNotNil(back, "no back button in the chat again")
        back?.tap()
        XCTAssertTrue(gear.waitForExistence(timeout: 5), "Back didn't return to the list")
        sleep(1)
        XCTAssertTrue(gear.isHittable, "Back didn't return to the list")
        shot("chat-in-page-back-to-list")
    }

    /// herdr's list and a conversation pushed over Alma's home draw their
    /// headers in the page, as the chats list does: iOS 26's bar moved its
    /// items in a layer of their own, half a beat behind the page on a
    /// swipe (Discord: Been, "herdr 的介面也不是整塊的"). The edge swipe
    /// still goes back.
    func testHerdrHeaderInPageOverHome() throws {
        let app = XCUIApplication()
        // The stand-in Mac sends no settings, and a simulator that never saw
        // herdr keeps its tab away until they are in.
        app.launchArguments = ["-AppleLanguages", "(zh-Hans)", "-AppleLocale", "zh_CN", "-phone.use", "both"]
        app.launchEnvironment = ["ALMA_DEV_SCREEN": "threads", "ALMA_DEV_NO_SAFE_MODE": "1", "ALMA_DEV_THREADS_PERSONAL": "1",
                                 "ALMA_DEV_THREADS_HERDR": "1"]
        app.launch()
        let chats = app.buttons.matching(NSPredicate(format: "label IN {'Chats and search', '对话和搜索'}")).firstMatch
        XCTAssertTrue(chats.waitForExistence(timeout: 15), "no Chats button on Alma's home")
        chats.tap()
        // herdr is a tab under the list; its button left the list's header.
        let herdrTab = app.tabBars.buttons["herdr"].firstMatch
        XCTAssertTrue(herdrTab.waitForExistence(timeout: 10), "no herdr tab under the list")
        herdrTab.tap()
        sleep(3)
        let window = app.windows.firstMatch
        let screen = window.frame
        func noBar(_ when: String) {
            let bar = app.navigationBars.firstMatch
            XCTAssertFalse(bar.exists && bar.isHittable && bar.frame.height > 20, "\(when): the system bar still shows")
        }
        func backButton() -> XCUIElement? {
            app.buttons.matching(NSPredicate(format: "label IN {'Back', '返回'}")).allElementsBoundByIndex
                .filter { $0.exists && $0.isHittable && screen.intersects($0.frame) }.first
        }
        func line(_ when: String) -> [XCUIElement] {
            guard let back = backButton() else { XCTFail("\(when): no back button"); return [] }
            let row = app.buttons.allElementsBoundByIndex
                .filter { $0.exists && screen.intersects($0.frame) && abs($0.frame.midY - back.frame.midY) < 12 }
            note("herdr-in-page \(when): bars \(app.navigationBars.count) \(row.map { "\($0.label)@\(Int($0.frame.minX))-\(Int($0.frame.maxX)),\(Int($0.frame.minY))h\(Int($0.frame.height))" })")
            shot("herdr-in-page-\(when)")
            return row
        }
        noBar("list")
        let list = line("list")
        XCTAssertTrue(list.contains { ["More", "更多"].contains($0.label) }, "list: no More circle in the header")
        XCTAssertTrue(list.contains { ["New Tab", "新标签页"].contains($0.label) }, "list: no New Tab circle in the header")
        if let more = list.first(where: { ["More", "更多"].contains($0.label) }) {
            XCTAssertEqual(more.frame.height, 44, accuracy: 2, "list: More isn't a 44pt circle")
            XCTAssertLessThanOrEqual(more.frame.maxX, screen.maxX - 8, "list: More runs off the screen")
        }
        // A conversation over it.
        let rows = ["Settings redesign", "Release notes", "Landing page copy", "Migrate the KV store"]
        guard let row = rows.lazy.map({ app.staticTexts[$0].firstMatch }).first(where: { $0.exists && $0.isHittable }) else {
            XCTFail("no chat row to open"); return
        }
        row.tap()
        sleep(3)
        noBar("pane")
        let pane = line("pane")
        let title = app.buttons["agentTitleMenu"].firstMatch
        if let back = backButton(), title.exists {
            XCTAssertEqual(title.frame.midY, back.frame.midY, accuracy: 3, "pane: the title is off the back button's line")
            XCTAssertLessThan(title.frame.minX - back.frame.maxX, 24, "pane: the title stands apart from the back button")
            if let first = pane.filter({ $0.frame.minX > title.frame.maxX - 1 }).map({ $0.frame.minX }).min() {
                XCTAssertLessThanOrEqual(title.frame.maxX, first - 4, "pane: the title runs under the trailing circles")
            }
        }
        XCTAssertTrue(pane.contains { ["More", "更多"].contains($0.label) }, "pane: no More circle in the header")
        // The edge swipe back, its bar hidden, from the conversation and from the list.
        window.coordinate(withNormalizedOffset: CGVector(dx: 0.005, dy: 0.5))
            .press(forDuration: 0.05, thenDragTo: window.coordinate(withNormalizedOffset: CGVector(dx: 0.7, dy: 0.5)),
                   withVelocity: .slow, thenHoldForDuration: 1)
        sleep(2)
        let more = app.buttons.matching(NSPredicate(format: "label IN {'More', '更多'}")).firstMatch
        XCTAssertTrue(row.waitForExistence(timeout: 5) && row.isHittable, "the edge swipe didn't go back to the herdr list")
        _ = line("list-again")
        XCTAssertTrue(more.exists, "back on the list: no More circle")
        backButton()?.tap()
        XCTAssertTrue(chats.waitForExistence(timeout: 5), "Back didn't return to Alma's home")
        sleep(1)
        XCTAssertTrue(chats.isHittable, "Back didn't return to Alma's home")
        shot("herdr-in-page-back-home")
    }

    /// The list over Alma's home titled with a computer's name, the road's
    /// globe beside it, and herdr on the Mac: the leading group (back, gear,
    /// name) leaves the trailing buttons their room, before and after swipes
    /// back that are let go halfway and one from a chat. They were folded into
    /// a "…" that opened nothing (Discord: Been, "会把 桌面 和 Herdr 图标给打包
    /// 起来，但是点击它却不会解包").
    func testListHeaderKeepsTrailingButtons() throws {
        let app = XCUIApplication()
        app.launchArguments = ["-AppleLanguages", "(zh-Hans)", "-AppleLocale", "zh_CN"]
        app.launchEnvironment = ["ALMA_DEV_SCREEN": "threads", "ALMA_DEV_NO_SAFE_MODE": "1", "ALMA_DEV_THREADS_PERSONAL": "1",
                                 "ALMA_DEV_THREADS_HERDR": "1", "ALMA_DEV_ROUTE": "relay",
                                 "ALMA_DEV_SWITCHER_TITLE": ProcessInfo.processInfo.environment["SWITCHER_TITLE"] ?? "deen的 Mac mini"]
        app.launch()
        let chats = app.buttons.matching(NSPredicate(format: "label IN {'Chats and search', '对话和搜索'}")).firstMatch
        XCTAssertTrue(chats.waitForExistence(timeout: 15), "no Chats button on Alma's home")
        chats.tap()
        let row = app.staticTexts["Why is Friday's TestFlight build missing"].firstMatch
        XCTAssertTrue(row.waitForExistence(timeout: 10), "the list didn't open")
        sleep(2)
        func check(_ when: String) {
            // The list's header is the page's own (its bar hidden).
            let bar = app
            let agents = bar.buttons.matching(NSPredicate(format: "label IN {'Agents', '智能体', 'Agent'}")).firstMatch
            let screen = bar.buttons.matching(NSPredicate(format: "label IN {'Control Computer', '控制电脑'}")).firstMatch
            XCTAssertTrue(agents.waitForExistence(timeout: 5) && agents.isHittable, "\(when): the Agents button is folded away")
            XCTAssertTrue(screen.exists && screen.isHittable, "\(when): the Control Computer button is folded away")
            let header = bar.buttons.allElementsBoundByIndex.filter { $0.exists && abs($0.frame.midY - agents.frame.midY) < 12 }
            note("trailing \(when): \(header.map { "\($0.label)@\(Int($0.frame.minX))-\(Int($0.frame.maxX))" })")
            shot("list-trailing-\(when)")
            let title = header.filter { $0.label.contains("Mac") }.first
            XCTAssertNotNil(title, "\(when): no computer name in the header")
            if let title { XCTAssertLessThan(title.frame.maxX, screen.frame.minX, "\(when): the title runs under the trailing buttons") }
        }
        check("opened")
        let window = app.windows.firstMatch
        let marker = dir.map { URL(fileURLWithPath: $0).appendingPathComponent("swiping") }
        for (round, (reach, hold)) in zip(1..., [(0.36, 0.3), (0.4, 2.0)] as [(CGFloat, TimeInterval)]) {
            if let marker { FileManager.default.createFile(atPath: marker.path, contents: Data("home-\(round)".utf8)) }
            window.coordinate(withNormalizedOffset: CGVector(dx: 0.005, dy: 0.5))
                .press(forDuration: 0.05, thenDragTo: window.coordinate(withNormalizedOffset: CGVector(dx: reach, dy: 0.5)),
                       withVelocity: .slow, thenHoldForDuration: hold)
            if let marker { try? FileManager.default.removeItem(at: marker) }
            sleep(3)
            XCTAssertTrue(row.waitForExistence(timeout: 5), "the swipe went through to home")
            check("cancelled-\(round)")
        }
        row.tap()
        sleep(3)
        if let marker { FileManager.default.createFile(atPath: marker.path, contents: Data("chat".utf8)) }
        window.coordinate(withNormalizedOffset: CGVector(dx: 0.005, dy: 0.5))
            .press(forDuration: 0.05, thenDragTo: window.coordinate(withNormalizedOffset: CGVector(dx: 0.7, dy: 0.5)),
                   withVelocity: .slow, thenHoldForDuration: 2)
        if let marker { try? FileManager.default.removeItem(at: marker) }
        sleep(3)
        check("back-from-chat")
    }

    private func cancelledBackSwipe(under: String?, name: String) throws {
        let app = XCUIApplication()
        app.launchArguments = ["-AppleLanguages", "(zh-Hans)", "-AppleLocale", "zh_CN"]
        app.launchEnvironment = ["ALMA_DEV_SCREEN": "threads", "ALMA_DEV_NO_SAFE_MODE": "1", "ALMA_DEV_THREADS_OPEN": "c2",
                                 "ALMA_DEV_THREADS_SUBAGENT": "1",
                                 "ALMA_DEV_THREADS_TITLE": "魔兽永恒术士转职建议以及天赋和装备的完整搭配方案"]
        app.launchEnvironment["ALMA_DEV_THREADS_LONG_META"] = "1"
        if let under { app.launchEnvironment["ALMA_DEV_THREADS_UNDER"] = under }
        app.launch()
        if under != nil { sleep(2) }
        sleep(4)
        let bar = app.navigationBars.firstMatch
        let subagents = bar.buttons.matching(NSPredicate(format: "label IN {'Subagents', '子 Agent'}")).firstMatch
        XCTAssertTrue(subagents.waitForExistence(timeout: 15))
        let before = chatCapsule(app)
        let titles = titleCount(app)
        note("swipe \(name) before: capsule \(before) bars \(app.navigationBars.count) titles \(titleCount(app))")
        shot("chat-swipe-\(name)-before")

        note("swipe \(name) before texts: \(barTexts(app)) glass \(glassHeight(app))")
        // (how far, how long held): a short hold and a long one, the
        // second longer than the capsule's probe follows an animation.
        let swipes: [(CGFloat, TimeInterval)] = [(0.36, 0.3), (0.36, 2), (0.4, 3)]
        for (round, (reach, hold)) in zip(1..., swipes) {
            // From the left edge to under half the width, held there, then
            // let go with no speed: the pop is cancelled.
            let window = app.windows.firstMatch
            let start = window.coordinate(withNormalizedOffset: CGVector(dx: 0.005, dy: 0.5))
            let mid = window.coordinate(withNormalizedOffset: CGVector(dx: reach, dy: 0.5))
            // DESIGN_SHOTS_DIR/swiping is there while the finger is down:
            // a host-side loop (simctl io screenshot) can catch the bar
            // mid-swipe, which XCUIScreen can't while the press runs.
            let marker = dir.map { URL(fileURLWithPath: $0).appendingPathComponent("swiping") }
            if let marker { FileManager.default.createFile(atPath: marker.path, contents: Data("\(name)-\(round)".utf8)) }
            start.press(forDuration: 0.05, thenDragTo: mid, withVelocity: .slow, thenHoldForDuration: hold)
            if let marker { try? FileManager.default.removeItem(at: marker) }
            shot("chat-swipe-\(name)-released-\(round)")
            sleep(3)
            let bar = app.navigationBars.firstMatch
            XCTAssertTrue(subagents.waitForExistence(timeout: 5), "the chat is gone: the swipe went through")
            let cap = chatCapsule(app)
            let back = bar.buttons.element(boundBy: 0)
            note("swipe \(name) after \(round): capsule \(cap) back \(back.frame) subagents \(subagents.frame) bars \(app.navigationBars.count) titles \(titleCount(app))")
            note("swipe \(name) after \(round) texts: \(barTexts(app))")
            shot("chat-swipe-\(name)-after-\(round)")
            XCTAssertEqual(titleCount(app), titles, "the title is drawn more than once")
            XCTAssertEqual(capsuleCount(app), 1, "more than one title capsule in the bar")
            XCTAssertLessThanOrEqual(cap.maxX, subagents.frame.minX - 8, "title capsule runs under the trailing glass")
            XCTAssertGreaterThan(cap.minX, back.frame.maxX, "title capsule runs under the back button")
            XCTAssertEqual(cap.width, before.width, accuracy: 1, "the capsule came back another size")
            XCTAssertEqual(cap.midX, before.midX, accuracy: 1, "the capsule came back somewhere else")
            // Nothing clips this phone's bar: the glass is as tall as the
            // circles either side. Shorter, it kept a clip it met mid-swipe
            // and fell back to the smaller, tighter lines a clip calls for.
            XCTAssertEqual(glassHeight(app), 44, accuracy: 0.5, "the capsule kept a clip from the swipe")
        }
    }

    /// The bars' texts on screen, with where they are.
    private func barTexts(_ app: XCUIApplication) -> String {
        let screen = app.windows.firstMatch.frame
        return app.navigationBars.staticTexts.allElementsBoundByIndex
            .filter { $0.exists && screen.intersects($0.frame) }
            .map { "\($0.label)@\(Int($0.frame.minX)),\(Int($0.frame.minY)),\(Int($0.frame.width))x\(Int($0.frame.height))" }
            .joined(separator: " | ")
    }

    /// The title capsule's glass as drawn, rim to rim.
    private func glassHeight(_ app: XCUIApplication) -> CGFloat {
        let cap = chatCapsule(app)
        guard let px = Pixels(XCUIScreen.main.screenshot().image, points: app.windows.firstMatch.frame.size) else { return 0 }
        return glassSpan(px, midX: cap.midX, half: 3, midY: cap.midY)
    }

    /// How many title capsules the bars show on screen, side by side.
    private func capsuleCount(_ app: XCUIApplication) -> Int {
        let screen = app.windows.firstMatch.frame
        var apart: [CGRect] = []
        for f in chatTitles(app).map({ $0.frame }).sorted(by: { $0.width < $1.width })
        where screen.intersects(f) && !apart.contains(where: { $0.intersects(f) }) {
            apart.append(f)
        }
        return apart.count
    }

    /// How many of the bars' texts on screen read as the chat's title.
    private func titleCount(_ app: XCUIApplication) -> Int {
        let screen = app.windows.firstMatch.frame
        let texts = app.navigationBars.staticTexts.matching(NSPredicate(format: "label BEGINSWITH '魔兽永恒术士'"))
        return texts.allElementsBoundByIndex.filter { $0.exists && $0.isHittable && screen.intersects($0.frame) }.count
    }

    /// White pictures scrolled under the capsule in dark, black ones in
    /// light: its words keep enough contrast with the glass, and the glass
    /// is still the bar's own: as bright as the circle's beside it, taking
    /// on what is behind it (a tint held it at one colour; postmortem/829).
    /// Runs without DESIGN_SHOTS_DIR.
    func testCapsuleReadsOverWhitePicturesInDark() throws { try readsOverPaper("white", dark: true) }
    func testCapsuleReadsOverBlackPicturesInLight() throws { try readsOverPaper("black", dark: false) }

    private func readsOverPaper(_ paper: String, dark: Bool) throws {
        // The phone in the other look than the one picked in the app: Back
        // took its colour from the phone's.
        let phone = XCUIDevice.shared.appearance
        XCUIDevice.shared.appearance = dark ? .light : .dark
        defer { XCUIDevice.shared.appearance = phone }
        let app = XCUIApplication()
        app.launchArguments = ["-AppleLanguages", "(en)", "-AppleLocale", "en_US", "-appearance", dark ? "dark" : "light"]
        app.launchEnvironment = ["ALMA_DEV_SCREEN": "herdr", "ALMA_DEV_NO_SAFE_MODE": "1", "ALMA_DEV_HERDR_OPEN": "p3",
                                 "ALMA_DEV_HERDR_PAPER": paper]
        app.launch()
        defer { app.terminate() }
        let cap = capsule(app).frame
        let window = app.windows.firstMatch.frame.size
        // The pictures load after the page is up.
        var pixels: Pixels?
        var under = 0.0
        for _ in 0..<15 {
            sleep(1)
            guard let px = Pixels(XCUIScreen.main.screenshot().image, points: window) else { continue }
            pixels = px
            // Below the bar, where nothing dims the pictures.
            let lumas = stride(from: cap.maxY + 30, to: cap.maxY + 150, by: 4)
                .map { px.luma(Int(cap.midX * px.scale), Int($0 * px.scale)) }.sorted()
            under = lumas[lumas.count / 2]
            if dark ? under > 240 : under < 15 { break }
        }
        shot("paper-\(paper)")
        let px = try XCTUnwrap(pixels)
        XCTAssertTrue(dark ? under > 240 : under < 15, "no \(paper) picture under the bar (luma \(Int(under)))")

        // The words cover well under half of the glass, so its middle value
        // is the glass itself.
        func middle(_ box: CGRect) -> UInt32 {
            let all = px.colors(in: box).sorted { Pixels.luminance($0) < Pixels.luminance($1) }
            return all[all.count / 2]
        }
        let box = cap.insetBy(dx: cap.height / 2, dy: 6)
        let glass = middle(box)
        // The inks as drawn: the strongest few pixels of each line, and the
        // side of the glass the title is on, light or dark: iOS 26's glass
        // turns over with the picture, its words with it.
        func contrast(_ a: Double, _ b: Double) -> Double { (max(a, b) + 0.05) / (min(a, b) + 0.05) }
        func ends(_ box: CGRect, _ share: Int) -> (dark: Double, light: Double) {
            let lums = px.colors(in: box).map(Pixels.luminance).sorted()
            return (lums[lums.count * share / 1000], lums[lums.count * (1000 - share) / 1000])
        }
        let back = Pixels.luminance(glass)
        let titleEnds = ends(CGRect(x: box.minX, y: box.minY, width: box.width, height: box.height * 0.55), 30)
        let lightInk = contrast(titleEnds.light, back) > contrast(titleEnds.dark, back)
        let lines: [(String, CGRect, Double)] = [
            ("title", CGRect(x: box.minX, y: box.minY, width: box.width, height: box.height * 0.55), 4.5),
            ("meta", CGRect(x: box.minX, y: box.minY + box.height * 0.62, width: box.width, height: box.height * 0.38), 3),
        ]
        for (name, line, floor) in lines {
            let found = ends(line, 30)
            let ratio = contrast(lightInk ? found.light : found.dark, back)
            note("paper-\(paper) \(name): \(String(format: "%.2f", ratio)):1 on glass \(String(format: "%06x", glass))")
            XCTAssertGreaterThanOrEqual(ratio, floor, "the capsule's \(name) is lost over \(paper) pictures")
        }
        // Back and More, at the bar's ends: before iOS 26 they stand on the
        // bar itself, and lost their picture-bare symbols.
        let buttons = app.navigationBars.firstMatch.buttons.allElementsBoundByIndex.map { $0.frame }
            .filter { !$0.intersects(cap) && window.width > $0.maxX }.sorted { $0.minX < $1.minX }
        for (name, frame) in [("back", buttons.first), ("more", buttons.last)] {
            let at = try XCTUnwrap(frame, "no \(name) button").insetBy(dx: 6, dy: 6)
            let under = Pixels.luminance(middle(at)), found = ends(at, 10)
            let ratio = max(contrast(found.light, under), contrast(found.dark, under))
            note("paper-\(paper) \(name): \(String(format: "%.2f", ratio)):1 on \(String(format: "%06x", middle(at))) at \(at)")
            XCTAssertGreaterThanOrEqual(ratio, 3, "the \(name) button is lost over \(paper) pictures")
        }
        guard #available(iOS 26, *) else { return }
        // The same glass as the back button's, in the same light.
        let circle = app.navigationBars.firstMatch.buttons.element(boundBy: 0).frame
        let beside = middle(circle.insetBy(dx: circle.width * 0.25, dy: circle.height * 0.25))
        let gap = Int(glass >> 8 & 0xff) - Int(beside >> 8 & 0xff)
        note("paper-\(paper) glass \(String(format: "%06x", glass)) circle \(String(format: "%06x", beside)): rim at \(gap)")
        XCTAssertLessThanOrEqual(abs(gap), 16, "the capsule's glass isn't the circles'")
    }

    func testHerdrHeader() throws {
        try XCTSkipIf(dir == nil, "DESIGN_SHOTS_DIR not set")
        let app = XCUIApplication()
        app.launchEnvironment = ["ALMA_DEV_SCREEN": "herdr", "ALMA_DEV_NO_SAFE_MODE": "1", "ALMA_DEV_HERDR_OPEN": "p1"]
        app.launch()
        sleep(4)
        let bar = app.navigationBars.firstMatch
        XCTAssertTrue(bar.waitForExistence(timeout: 30))
        // Back sits left of the capsule.
        check(app, "herdr", circle: bar.buttons.element(boundBy: 0))
        capsule(app).tap()
        sleep(1)
        shot("herdr-menu")
    }

    /// The bar stood up along the right edge (iPhone Duo), stood in for by
    /// a phone turned sideways: the title is alone in the top strip, and
    /// its glass must keep its rounded top and bottom there, at the top of
    /// the conversation and at its foot.
    func testHerdrHeaderRail() throws {
        try XCTSkipIf(dir == nil, "DESIGN_SHOTS_DIR not set")
        let app = XCUIApplication()
        app.launchEnvironment = ["ALMA_DEV_SCREEN": "herdr", "ALMA_DEV_NO_SAFE_MODE": "1", "ALMA_DEV_HERDR_OPEN": "p1",
                                 "ALMA_DEV_RAIL": "1"]
        // The Duo's title strip clips the slot (~33pt); the simulator's
        // doesn't, so DESIGN_BAR_CLIP stands it in (and _NOFIT shows the
        // glass as it was, unfitted).
        let env = ProcessInfo.processInfo.environment
        if let clip = env["DESIGN_BAR_CLIP"], !clip.isEmpty { app.launchEnvironment["ALMA_DEV_BAR_CLIP"] = clip }
        if env["DESIGN_BAR_CLIP_NOFIT"]?.isEmpty == false { app.launchEnvironment["ALMA_DEV_BAR_CLIP_NOFIT"] = "1" }
        XCUIDevice.shared.orientation = .landscapeLeft
        app.launch()
        sleep(5)
        note("rail: capsule \(capsule(app).frame) window \(app.windows.firstMatch.frame)")
        shot("herdr-rail-rest")
        let list = app.scrollViews.firstMatch.exists ? app.scrollViews.firstMatch : app.collectionViews.firstMatch
        list.swipeDown(velocity: .fast); list.swipeDown(velocity: .fast)
        sleep(2)
        shot("herdr-rail-top")
        list.swipeUp(velocity: .fast); list.swipeUp(velocity: .fast); list.swipeUp(velocity: .fast)
        sleep(2)
        shot("herdr-rail-bottom")
    }

    /// The title strip clipping the slot at 33, 31, 29 and 26pt: at every
    /// height the glass sits inside the clip with its rim, top and bottom,
    /// drawn — never cut flat by it. Read off the pixels: the row just
    /// inside each clip edge must still be what's behind the bar (nothing
    /// drawn up to the edge), and the glass, further in, must arrive over
    /// a rim brighter than the glass inside it. At rest and mid-scroll.
    /// Runs without DESIGN_SHOTS_DIR; with it, the shots are kept.
    func testHerdrHeaderRailClipsNoHardEdge() throws {
        for clip in [33, 31, 29, 26] {
            let app = XCUIApplication()
            app.launchArguments = ["-AppleLanguages", "(en)", "-AppleLocale", "en_US", "-appearance", "dark"]
            app.launchEnvironment = ["ALMA_DEV_SCREEN": "herdr", "ALMA_DEV_NO_SAFE_MODE": "1", "ALMA_DEV_HERDR_OPEN": "p1",
                                     "ALMA_DEV_RAIL": "1", "ALMA_DEV_BAR_CLIP": "\(clip)"]
            XCUIDevice.shared.orientation = .landscapeLeft
            app.launch()
            sleep(5)
            assertNoHardEdge(app, clip: CGFloat(clip), "clip\(clip)-rest")
            let list = app.scrollViews.firstMatch.exists ? app.scrollViews.firstMatch : app.collectionViews.firstMatch
            if list.exists {
                // Held mid-drag, the bar's edge effect is half in.
                let from = list.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.7))
                let to = list.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.45))
                from.press(forDuration: 0.1, thenDragTo: to, withVelocity: .slow, thenHoldForDuration: 0.6)
                assertNoHardEdge(app, clip: CGFloat(clip), "clip\(clip)-scrolled")
            }
            app.terminate()
        }
    }

    /// The capsule's menu, opened and put away three times: the capsule is
    /// 44pt, as tall as the circle buttons either side, and its glass keeps
    /// its rim, top and bottom, the whole way — pressed, while the menu
    /// comes up, stands open, goes and after.
    ///
    /// It was the label of a SwiftUI Menu, whose button the bar holds at
    /// 36pt: around every open and close the system showed the 44pt glass
    /// through that button, cut flat, and fitting the glass into it made a
    /// squat 32pt bar. Now it is a UIKit button as tall as the capsule
    /// whose tap opens the system menu (`CapsuleMenuButton`).
    ///
    /// Here: the heights, and the rim at rest and after, from
    /// screenshots. A screenshot takes about a second and every tap waits
    /// for the app to go idle, so the test also prints RIMMARK lines (the
    /// capsule's frame, when it rested, opened and closed the menu) and
    /// `scripts/capsule-rim-check.sh` records the simulator meanwhile and
    /// judges every frame of the recording. Runs without DESIGN_SHOTS_DIR.
    func testHerdrHeaderMenuKeepsRim() throws { try menuKeepsRim(rail: false) }
    func testHerdrHeaderRailMenuKeepsRim() throws { try menuKeepsRim(rail: true) }

    private func menuKeepsRim(rail: Bool) throws {
        let name = rail ? "menu-rail" : "menu"
        let app = XCUIApplication()
        app.launchArguments = ["-AppleLanguages", "(en)", "-AppleLocale", "en_US", "-appearance", "dark"]
        app.launchEnvironment = ["ALMA_DEV_SCREEN": "herdr", "ALMA_DEV_NO_SAFE_MODE": "1", "ALMA_DEV_HERDR_OPEN": "p1"]
        if rail { app.launchEnvironment["ALMA_DEV_RAIL"] = "1" }
        XCUIDevice.shared.orientation = rail ? .landscapeLeft : .portrait
        app.launch()
        defer { app.terminate() }
        sleep(5)
        let cap = capsule(app)
        let frame = cap.frame
        let screen = app.windows.firstMatch.frame.size
        note("\(name): capsule \(frame)")
        // The capsule's frame is its glass: 44pt, never the 32pt bar.
        XCTAssertEqual(frame.height, 44, accuracy: 0.5, "\(name): the capsule is \(frame.height)pt, not 44")
        assertHeights(app, capsule: frame, circle: rail ? nil : app.navigationBars.firstMatch.buttons.element(boundBy: 0).frame, name)

        mark("screen \(screen.width) \(screen.height)")
        mark("cap \(frame.minX) \(frame.minY) \(frame.maxX) \(frame.maxY)")
        mark("rest")
        sleep(2)
        assertRim(app, button: frame, "\(name)-rest")

        let restart = app.buttons.matching(NSPredicate(format: "label BEGINSWITH 'Restart'")).firstMatch
        for _ in 0..<3 {
            mark("open")
            cap.tap()
            XCTAssertTrue(restart.waitForExistence(timeout: 3), "\(name): the menu didn't open")
            // No rim to read while it is open: a system menu lifts out of
            // the capsule and stands over it, as it did when the capsule was
            // a Menu's label. The recording's judge tells its frames apart.
            mark("close")
            // Away from the menu: only closes it.
            app.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.92)).tap()
            XCTAssertTrue(restart.waitForNonExistence(timeout: 3), "\(name): the menu didn't close")
            sleep(2)
        }
        mark("end")
        assertRim(app, button: frame, "\(name)-after")
        XCTAssertEqual(capsule(app).frame.height, 44, accuracy: 0.5, "\(name): the capsule came back another height")
    }

    /// The capsule is Liquid Glass, the same glass as the bar's circle
    /// buttons: in dark and in light, at rest and after its menu has opened
    /// and closed, both pass one check (`glassReading`) — a bright rim at
    /// the top and bottom edge and the glass's shading running in from it.
    func testHerdrHeaderCapsuleIsGlass() throws {
        for look in ["dark", "light"] { try glassCheck(look: look) }
    }

    /// The same on the iPhone Duo's rail, its title strip clipping the bar
    /// to 33pt (as the device does): the capsule fitted inside the clip is
    /// still glass, rim and all — not the flat body of one cut top and bottom.
    func testHerdrHeaderRailCapsuleIsGlass() throws {
        for look in ["dark", "light"] { try glassCheck(look: look, clip: 33) }
    }

    /// The check's control: the capsule drawn as flat material (a dev
    /// flag) must fail it, or the check proves nothing.
    func testHerdrHeaderGlassCheckCatchesFlat() throws {
        for look in ["dark", "light"] { try glassCheck(look: look, flat: true) }
    }

    /// The title capsule's press, as the old Menu label's was: held 300ms
    /// and let go, twice, its menu closed after each. A screenshot can't be
    /// taken while a press is held, so this prints RIMMARK lines;
    /// `scripts/capsule-press-check.sh` records the simulator and
    /// `capsule-press-feel.swift` judges it frame by frame: the whole capsule
    /// answers the finger as much as it did then, and the menu rises. Runs in
    /// dark and light (DESIGN_LOOK), on the herdr title or the chat's
    /// (FEEL_SCREEN=chat).
    func testTitleCapsulePressFeel() throws {
        let env = ProcessInfo.processInfo.environment
        let app = XCUIApplication()
        app.launchArguments = ["-AppleLanguages", "(en)", "-AppleLocale", "en_US", "-appearance", env["DESIGN_LOOK"] ?? "dark"]
        app.launchEnvironment = env["FEEL_SCREEN"] == "chat"
            ? ["ALMA_DEV_SCREEN": "design", "ALMA_DEV_NO_SAFE_MODE": "1", "ALMA_DEV_DESIGN_IDLE": "1"]
            : ["ALMA_DEV_SCREEN": "herdr", "ALMA_DEV_NO_SAFE_MODE": "1", "ALMA_DEV_HERDR_OPEN": "p1"]
        app.launch()
        defer { app.terminate() }
        sleep(5)
        let id = app.descendants(matching: .any).matching(identifier: "agentTitleMenu").firstMatch
        let cap = id.exists ? id : capsule(app)
        let f = cap.frame
        let screen = app.windows.firstMatch.frame.size
        mark("screen \(screen.width) \(screen.height)")
        mark("cap \(f.minX) \(f.minY) \(f.maxX) \(f.maxY)")
        mark("rest")
        sleep(1)
        for i in 0..<2 {
            mark("down\(i)")
            cap.press(forDuration: 0.3)
            mark("up\(i)")
            sleep(2)
            mark("close\(i)")
            // The chat's title opens its model sheet, whose search field
            // sits low: closed above it, over the dimmed page.
            app.coordinate(withNormalizedOffset: CGVector(dx: 0.3, dy: env["FEEL_SCREEN"] == "chat" ? 0.2 : 0.92)).tap()
            sleep(2)
        }
        mark("end")
    }

    private func glassCheck(look: String, flat: Bool = false, clip: Int? = nil) throws {
        let name = "glass-\(look)\(flat ? "-flat" : "")\(clip.map { "-rail\($0)" } ?? "")"
        let app = XCUIApplication()
        app.launchArguments = ["-AppleLanguages", "(en)", "-AppleLocale", "en_US", "-appearance", look]
        app.launchEnvironment = ["ALMA_DEV_SCREEN": "herdr", "ALMA_DEV_NO_SAFE_MODE": "1", "ALMA_DEV_HERDR_OPEN": "p1"]
        if flat { app.launchEnvironment["ALMA_DEV_FLAT_CAPSULE"] = "1" }
        if let clip {
            app.launchEnvironment["ALMA_DEV_RAIL"] = "1"
            app.launchEnvironment["ALMA_DEV_BAR_CLIP"] = "\(clip)"
            XCUIDevice.shared.orientation = .landscapeLeft
        }
        app.launch()
        defer {
            app.terminate()
            XCUIDevice.shared.orientation = .portrait
        }
        sleep(5)
        let cap = capsule(app)
        let circle = try XCTUnwrap(backCircle(app), "\(name): no circle button")
        note("\(name): capsule \(cap.frame) circle \(circle)")
        judgeGlass(app, capsule: cap.frame, circle: circle, flat: flat, "\(name)-rest")
        let restart = app.buttons.matching(NSPredicate(format: "label BEGINSWITH 'Restart'")).firstMatch
        cap.tap()
        XCTAssertTrue(restart.waitForExistence(timeout: 3), "\(name): the menu didn't open")
        app.coordinate(withNormalizedOffset: CGVector(dx: 0.3, dy: 0.92)).tap()
        XCTAssertTrue(restart.waitForNonExistence(timeout: 3), "\(name): the menu didn't close")
        sleep(2)
        judgeGlass(app, capsule: capsule(app).frame, circle: circle, flat: flat, "\(name)-after")
        if clip == nil {
            XCTAssertEqual(capsule(app).frame.height, 44, accuracy: 0.5, "\(name): the capsule is not 44pt")
        }
    }

    /// The bar's first glass circle (the back button), wherever the bar
    /// stands: along the top (44pt), or a rail down the side (iPhone Duo,
    /// a little larger, and not under `navigationBars` there).
    private func backCircle(_ app: XCUIApplication) -> CGRect? {
        func round(_ r: CGRect) -> Bool { abs(r.width - r.height) < 3 && (36...60).contains(r.width) }
        let back = app.buttons["BackButton"]
        if back.exists, round(back.frame) { return back.frame }
        let found = app.navigationBars.firstMatch.buttons.allElementsBoundByIndex
            .map { $0.frame }
            .filter(round)
            .sorted { ($0.minY, $0.minX) < ($1.minY, $1.minX) }
            .first
        if found == nil {
            for b in app.buttons.allElementsBoundByIndex { note("button \(b.identifier) '\(b.label)' \(b.frame)") }
        }
        return found
    }

    private func judgeGlass(_ app: XCUIApplication, capsule: CGRect, circle: CGRect, flat: Bool, _ name: String) {
        let shot = XCUIScreen.main.screenshot()
        if let dir {
            try? FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
            try? shot.pngRepresentation.write(to: URL(fileURLWithPath: dir).appendingPathComponent("\(name)\(suffix).png"))
        }
        guard let px = Pixels(shot.image, points: app.windows.firstMatch.frame.size) else {
            return XCTFail("\(name): no pixels")
        }
        let readings = [
            ("circle", glassReading(px, midX: circle.midX, half: 3, midY: circle.midY)),
            ("capsule", glassReading(px, midX: capsule.midX, half: capsule.width / 4, midY: capsule.midY)),
        ]
        for (what, r) in readings {
            note("GLASS \(name) \(what): \(r.text)\(r.whiteBackdrop ? " (white backdrop)" : "")")
            // A highlight reads only over something darker: on a white
            // strip (the Duo's rail, light) the system's own glass shows
            // its edge as a faint grey line instead. The capsule is never
            // excused.
            if what == "circle" && r.whiteBackdrop { continue }
            if what == "circle" || !flat {
                XCTAssertTrue(r.isGlass, "\(name): the \(what) doesn't read as glass — \(r.text)")
            } else {
                XCTAssertFalse(r.isGlass, "\(name): flat material passed the glass check — \(r.text)")
            }
        }
    }

    /// One edge of a glass shape read down a band of columns: `rim`, the
    /// brightest row near where the edge should be, over the body 4–8px
    /// further in; `lift`, the rim over the row 2px further out; `shade`,
    /// how much the body changes from just inside the rim to 3pt in (the
    /// glass's lensing; flat material is one tone).
    struct GlassEdge {
        let rim: Double, lift: Double, shade: Double
        var text: String { "rim \(Int(rim)) lift \(Int(lift)) shade \(String(format: "%.1f", shade))" }
    }
    struct GlassReading {
        let top: GlassEdge, bottom: GlassEdge
        /// The page 30pt above and below the middle is white.
        var whiteBackdrop = false
        /// Both edges: a highlight that stands over what is outside it
        /// (`lift`) and over the glass it falls off into (`rim`). Flat
        /// material is a step at most — over the outside or not at all,
        /// never over its own body. `shade` is reported, not judged: over
        /// a light page the real glass's body is near white too.
        var isGlass: Bool {
            [top, bottom].allSatisfy { $0.rim >= GlassCheck.rim && $0.lift >= GlassCheck.lift }
        }
        var text: String { "top \(top.text); bottom \(bottom.text)" }
    }
    /// Measured on iPhone 17 Pro and iPhone Duo, iOS 27.2: the bar's real
    /// glass, at its faintest (light), reads rim 4, lift 23; flat material
    /// rim −6 with lift 21, or rim 11 with lift 8 (dark), 0 and 0 (light).
    enum GlassCheck {
        static let rim: Double = 2
        static let lift: Double = 15
    }

    private func glassReading(_ px: Pixels, midX: CGFloat, half: CGFloat, midY: CGFloat) -> GlassReading {
        let s = px.scale
        let xs = Array(Int(((midX - half) * s).rounded())...Int(((midX + half) * s).rounded()))
        func row(_ y: Int) -> Double { xs.map { px.luma($0, y) }.reduce(0, +) / Double(max(1, xs.count)) }
        func edge(from: CGFloat, to: CGFloat, inward: Int) -> GlassEdge {
            let ys = Array(Int((from * s).rounded())..<Int((to * s).rounded()))
            let k = ys.max { row($0) < row($1) } ?? 0
            let body = (4...8).map { row(k + inward * $0) }
            let rim = row(k) - body.reduce(0, +) / Double(body.count)
            let lift = row(k) - row(k - inward * 2)
            let inside = (2...Int((3 * s).rounded())).map { row(k + inward * $0) }
            return GlassEdge(rim: rim, lift: lift, shade: (inside.max() ?? 0) - (inside.min() ?? 0))
        }
        return GlassReading(top: edge(from: midY - 30, to: midY - 12, inward: 1),
                            bottom: edge(from: midY + 12, to: midY + 30, inward: -1),
                            whiteBackdrop: min(row(Int(((midY - 30) * s).rounded())), row(Int(((midY + 30) * s).rounded()))) >= 250)
    }

    /// The glass's height read off the pixels, rim to rim (the brightest
    /// row 13–30pt above the middle and below it, where the type and the
    /// marks are not), for the capsule and, beside it, the back button's
    /// circle: the capsule's must be 44pt and the circle's.
    private func assertHeights(_ app: XCUIApplication, capsule: CGRect, circle: CGRect?, _ name: String) {
        let shot = XCUIScreen.main.screenshot()
        guard let px = Pixels(shot.image, points: app.windows.firstMatch.frame.size) else {
            return XCTFail("\(name): no pixels")
        }
        let glass = glassSpan(px, midX: capsule.midX, half: capsule.width / 4, midY: capsule.midY)
        note("\(name): capsule glass \(glass)pt")
        XCTAssertEqual(glass, 44, accuracy: 1.5, "\(name): the capsule's glass is \(glass)pt, not 44")
        if let circle {
            let round = glassSpan(px, midX: circle.midX, half: 3, midY: circle.midY)
            note("\(name): circle glass \(round)pt")
            XCTAssertEqual(glass, round, accuracy: 1, "\(name): the capsule (\(glass)pt) isn't as tall as the circle beside it (\(round)pt)")
        }
    }

    private func glassSpan(_ px: Pixels, midX: CGFloat, half: CGFloat, midY: CGFloat) -> CGFloat {
        let s = px.scale
        let xs = Array(Int(((midX - half) * s).rounded())...Int(((midX + half) * s).rounded()))
        func row(_ y: Int) -> Double { xs.map { px.luma($0, y) }.reduce(0, +) / Double(max(1, xs.count)) }
        func brightest(_ from: CGFloat, _ to: CGFloat) -> Int {
            let ys = Array(Int((from * s).rounded())..<Int((to * s).rounded()))
            return ys.max { row($0) < row($1) } ?? 0
        }
        // 17–25pt either side of the middle: a 44pt glass's rim (22pt out)
        // and a 36pt one's (18pt out), clear of the title and the marks,
        // which a still glass's rim doesn't outshine.
        let top = brightest(midY - 25, midY - 17), bottom = brightest(midY + 17, midY + 25)
        return CGFloat(bottom - top + 1) / s
    }

    /// A line for capsule-rim-video.swift: `RIMMARK <what> <args> <epoch>`
    /// (the simulator's clock is the Mac's).
    private func mark(_ what: String) {
        let line = "RIMMARK \(what) \(String(format: "%.3f", Date().timeIntervalSince1970))"
        print(line)
        if let path = ProcessInfo.processInfo.environment["RIM_MARKS"],
           let h = FileHandle(forWritingAtPath: path) ?? (FileManager.default.createFile(atPath: path, contents: nil) ? FileHandle(forWritingAtPath: path) : nil) {
            h.seekToEndOfFile(); h.write((line + "\n").data(using: .utf8)!); try? h.close()
        }
    }

    /// The glass's rim at the top and bottom of the capsule (window
    /// points): each edge read across the capsule's middle half, from 6pt
    /// outside the button to 7pt inside. The rim is the brightest row in
    /// the first 9pt and must stand 10 above the glass 4–8px further in and
    /// 6 above the row 2px further out. Glass cut flat at a clip has no
    /// such line (its body runs up to the cut); a shadow or hairline
    /// outside the glass is darker than the rim. capsule-rim-video.swift
    /// applies the same rule to the recording.
    private func assertRim(_ app: XCUIApplication, button: CGRect, _ name: String) {
        let shot = XCUIScreen.main.screenshot()
        if let dir {
            try? FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
            try? shot.pngRepresentation.write(to: URL(fileURLWithPath: dir).appendingPathComponent("\(name)\(suffix).png"))
        }
        guard let px = Pixels(shot.image, points: app.windows.firstMatch.frame.size) else {
            return XCTFail("\(name): no pixels")
        }
        let s = px.scale, S = Int(s.rounded())
        let top = Int((button.minY * s).rounded()), bottom = Int((button.maxY * s).rounded())
        let x0 = Int(((button.minX + button.width / 4) * s).rounded())
        let x1 = Int(((button.maxX - button.width / 4) * s).rounded())
        let xs = Array(stride(from: x0, to: x1, by: 3))
        func row(_ y: Int) -> Double { xs.map { px.luma($0, y) }.reduce(0, +) / Double(max(1, xs.count)) }
        let sides: [(String, [Int])] = [
            ("top", Array((top - 6 * S)..<(top + 7 * S))),
            ("bottom", Array(stride(from: bottom + 6 * S - 1, to: bottom - 7 * S - 1, by: -1))),
        ]
        for (side, ys) in sides {
            let p = ys.map(row)
            let k = (0..<(9 * S)).max { p[$0] < p[$1] }!
            let inner = p[(k + 4)..<(k + 9)]
            let rim = p[k] - inner.reduce(0, +) / Double(inner.count)
            let lift = p[k] - p[max(0, k - 2)]
            let line = "\(name) \(side): rim at y=\(ys[k]) (\(String(format: "%.1f", Double(ys[k]) / s))pt) \(Int(rim)) over the glass, \(Int(lift)) over outside; profile \(p.map { Int($0) })"
            note(line)
            XCTAssertGreaterThanOrEqual(rim, 10, "\(line) — no rim at the glass's edge (cut flat)")
            XCTAssertGreaterThanOrEqual(lift, 6, "\(line) — no rim at the glass's edge (cut flat)")
        }
    }

    private func assertNoHardEdge(_ app: XCUIApplication, clip: CGFloat, _ name: String) {
        let cap = capsule(app)
        let shot = XCUIScreen.main.screenshot()
        if let dir {
            try? FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
            try? shot.pngRepresentation.write(to: URL(fileURLWithPath: dir).appendingPathComponent("\(name)\(suffix).png"))
        }
        guard let px = Pixels(shot.image, points: app.windows.firstMatch.frame.size) else {
            return XCTFail("\(name): no pixels")
        }
        let s = px.scale
        // The dev clip is a band `clip` tall centred on the capsule.
        let mid = cap.frame.midY
        let top = Int(((mid - clip / 2) * s).rounded())
        let bottom = Int(((mid + clip / 2) * s).rounded()) - 1
        // Columns across the capsule's middle half, where its glass is.
        let x0 = Int((cap.frame.minX + cap.frame.width * 0.25) * s)
        let x1 = Int((cap.frame.maxX - cap.frame.width * 0.25) * s)
        let xs = Array(stride(from: x0, to: x1, by: max(1, (x1 - x0) / 40)))
        func row(_ y: Int) -> [Double] { xs.map { px.luma($0, y) } }
        func diff(_ a: [Double], _ b: [Double]) -> Double {
            zip(a, b).map { abs($0 - $1) }.reduce(0, +) / Double(max(1, a.count))
        }
        let edges: [(String, Int, Int)] = [("top", top, 1), ("bottom", bottom, -1)]
        for (side, edge, inward) in edges {
            // Behind the bar: just outside the clip, where nothing of the slot is drawn.
            let behind = row(edge - inward * 2)
            let profile = (0..<Int(clip * s / 2)).map { diff(row(edge + inward * $0), behind) }
            let line = "\(name) \(side): edge y=\(edge) profile \(profile.prefix(14).map { Int($0) })"
            note(line)
            // Nothing drawn up to the clip: the row inside it is still what's behind.
            XCTAssertLessThan(profile[0], 6, "\(line) — the glass reaches the clip edge (cut flat)")
            guard let first = profile.firstIndex(where: { $0 >= 6 }) else {
                XCTFail("\(line) — no glass found inside the clip"); continue
            }
            XCTAssertGreaterThanOrEqual(first, 1, "\(line) — glass starts at the edge")
            // The glass's first row is its rim: brighter than the glass
            // body further in (a cut edge would be body all the way out).
            let body = profile.dropFirst(first + 2).prefix(6).max() ?? 0
            XCTAssertGreaterThan(profile[first], body + 1, "\(line) — no rim highlight at the glass edge")
        }
    }
}

/// A screenshot's pixels, drawn upright (as the UI was, turned or not).
struct Pixels {
    let data: [UInt8]
    let width: Int
    let height: Int
    let scale: CGFloat

    init?(_ image: UIImage, points: CGSize) {
        let format = UIGraphicsImageRendererFormat()
        format.scale = image.scale
        let drawn = UIGraphicsImageRenderer(size: image.size, format: format).image { _ in image.draw(at: .zero) }
        guard let cg = drawn.cgImage, points.width > 0 else { return nil }
        width = cg.width
        height = cg.height
        scale = CGFloat(cg.width) / points.width
        var bytes = [UInt8](repeating: 0, count: width * height * 4)
        guard let ctx = CGContext(data: &bytes, width: width, height: height, bitsPerComponent: 8, bytesPerRow: width * 4,
                                  space: CGColorSpaceCreateDeviceRGB(),
                                  bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue) else { return nil }
        ctx.draw(cg, in: CGRect(x: 0, y: 0, width: width, height: height))
        data = bytes
    }

    func luma(_ x: Int, _ y: Int) -> Double {
        let x = min(max(0, x), width - 1), y = min(max(0, y), height - 1)
        let i = (y * width + x) * 4
        return 0.299 * Double(data[i]) + 0.587 * Double(data[i + 1]) + 0.114 * Double(data[i + 2])
    }

    /// Every pixel in `box` (points), as 0xrrggbb.
    func colors(in box: CGRect) -> [UInt32] {
        let x0 = Int(box.minX * scale), y0 = Int(box.minY * scale)
        var out: [UInt32] = []
        for y in y0..<(y0 + Int(box.height * scale)) where y >= 0 && y < height {
            for x in x0..<(x0 + Int(box.width * scale)) where x >= 0 && x < width {
                let i = (y * width + x) * 4
                out.append(UInt32(data[i]) << 16 | UInt32(data[i + 1]) << 8 | UInt32(data[i + 2]))
            }
        }
        return out
    }

    /// WCAG relative luminance, 0...1.
    static func luminance(_ hex: UInt32) -> Double {
        func linear(_ byte: UInt32) -> Double {
            let v = Double(byte & 0xff) / 255
            return v <= 0.04045 ? v / 12.92 : pow((v + 0.055) / 1.055, 2.4)
        }
        return 0.2126 * linear(hex >> 16) + 0.7152 * linear(hex >> 8) + 0.0722 * linear(hex)
    }
}
