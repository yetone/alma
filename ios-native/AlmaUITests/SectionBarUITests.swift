import XCTest

/// The dock's sections (Design/SectionBar.swift) stand in the navigation bar
/// where they fit, and the page takes the room they left.
@MainActor
final class SectionBarUITests: XCTestCase {
    override func setUp() async throws { continueAfterFailure = true }

    private func dock(_ tab: String, language: String, _ env: [String: String] = [:]) -> XCUIApplication {
        let app = XCUIApplication()
        app.launchArguments = ["-AppleLanguages", "(\(language))"]
        app.launchEnvironment = ["ALMA_DEV_SCREEN": "herdr", "ALMA_DEV_NO_SAFE_MODE": "1",
                                 "ALMA_DEV_HERDR_OPEN": "p1", "ALMA_DEV_DOCK": tab].merging(env) { $1 }
        app.launch()
        XCTAssertTrue(app.segmentedControls.firstMatch.waitForExistence(timeout: 40), "no sections")
        sleep(3)
        return app
    }

    private func shot(_ name: String) {
        let png = XCUIScreen.main.screenshot()
        let a = XCTAttachment(screenshot: png); a.name = name; a.lifetime = .keepAlways; add(a)
        guard let dir = ProcessInfo.processInfo.environment["DESIGN_SHOTS_DIR"] else { return }
        try? FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
        try? png.pngRepresentation.write(to: URL(fileURLWithPath: dir).appendingPathComponent("\(name).png"))
    }

    /// Level with the bar's two buttons and clear of both.
    private func assertInBar(_ app: XCUIApplication, file: StaticString = #filePath, line: UInt = #line) {
        let bar = app.segmentedControls.firstMatch.frame
        // A sheet leaves the chat's own bar under it: the panel's is the one with Done.
        let done = NSPredicate(format: "label IN %@", ["Done", "完成"])
        let nav = app.navigationBars.allElementsBoundByIndex.last { $0.buttons.matching(done).count > 0 }
        let buttons = (nav?.buttons.allElementsBoundByIndex ?? []).map(\.frame)
            .filter { !bar.contains(CGPoint(x: $0.midX, y: $0.midY)) }
        XCTAssertGreaterThanOrEqual(buttons.count, 2, "no buttons in the bar", file: file, line: line)
        for b in buttons {
            XCTAssertEqual(b.midY, bar.midY, accuracy: 8, "the sections are not in the bar", file: file, line: line)
            XCTAssertFalse(b.intersects(bar), "\(bar) runs into \(b)", file: file, line: line)
        }
        XCTAssertGreaterThan(bar.width, 200, "the sections are squeezed", file: file, line: line)
    }

    /// An iPad held upright stands in for an iPhone Duo opened out.
    func testOpenedOut() throws {
        try XCTSkipIf(UIDevice.current.userInterfaceIdiom != .pad, "a wide screen")
        XCUIDevice.shared.orientation = .portrait
        for lang in ["zh-Hans", "en"] {
            let app = dock("terminal", language: lang, ["ALMA_DEV_DUO": "1"])
            shot("wide-terminal-\(lang)")
            assertInBar(app)
            // The page is the whole screen: no strip of the chat above it.
            XCTAssertLessThan(app.segmentedControls.firstMatch.frame.minY, 60)
            app.terminate()
        }
    }

    func testPhone() throws {
        try XCTSkipIf(UIDevice.current.userInterfaceIdiom == .pad, "a phone")
        var app = dock("terminal", language: "zh-Hans")
        try XCTSkipIf(isShutDuo(app), "a phone with its bar on top")
        shot("phone-terminal-zh")
        assertInBar(app)
        app.terminate()
        // Longer words keep a row of their own, and the title above them.
        app = dock("terminal", language: "en")
        shot("phone-terminal-en")
        let sections = app.segmentedControls.firstMatch.frame
        XCTAssertGreaterThan(sections.minY, app.buttons["Done"].firstMatch.frame.maxY - 6)
        XCTAssertGreaterThan(sections.width, 300)
    }

    /// A page pushed and popped gives the sections their width back.
    func testBackFromAFile() throws {
        let pad = UIDevice.current.userInterfaceIdiom == .pad
        let app = dock("files", language: "zh-Hans", pad ? ["ALMA_DEV_DUO": "1"] : [:])
        XCTAssertTrue(app.staticTexts["NOTES.md"].firstMatch.waitForExistence(timeout: 20))
        shot("files-\(pad ? "wide" : "phone")")
        let before = app.segmentedControls.firstMatch.frame
        assertInBar(app)
        app.staticTexts["NOTES.md"].firstMatch.tap()
        sleep(2)
        shot("file-\(pad ? "wide" : "phone")")
        app.navigationBars.buttons.element(boundBy: 0).tap()
        sleep(2)
        shot("files-back-\(pad ? "wide" : "phone")")
        assertInBar(app)
        XCTAssertEqual(app.segmentedControls.firstMatch.frame.width, before.width, accuracy: 1)
        // And every section still answers.
        app.segmentedControls.firstMatch.buttons.element(boundBy: 2).tap()
        XCTAssertTrue(app.staticTexts["project.yml"].firstMatch.waitForExistence(timeout: 10))
        shot("git-\(pad ? "wide" : "phone")")
    }

    /// A shut iPhone Duo stands its bar down the right edge: the sections
    /// are the only row over the page, and everything else is on the rail
    /// (yetone: "没觉得顶部这么大块空间也被浪费了吗？").
    private func rail(_ app: XCUIApplication) -> [XCUIElement] {
        let window = app.windows.firstMatch.frame
        return app.buttons.allElementsBoundByIndex.filter {
            $0.exists && $0.isHittable && $0.frame.minX >= window.maxX - 90 && $0.frame.maxX <= window.maxX + 1
        }
    }

    private func isShutDuo(_ app: XCUIApplication) -> Bool {
        let size = app.windows.firstMatch.frame.size
        return size.width > 450 && size.height < 700
    }

    private func onlyRow(_ app: XCUIApplication, _ name: String, line: UInt = #line) {
        shot("duo-\(name)")
        let sections = app.segmentedControls.firstMatch.frame
        XCTAssertLessThan(sections.minY, 40, "\(name): something stands over the sections", line: line)
        XCTAssertGreaterThan(sections.width, 300, "\(name): the sections are squeezed", line: line)
        let labels = rail(app).map(\.label)
        print("SECTIONRAIL \(name) sections=\(sections) rail=\(rail(app).map { "\($0.label)@\(Int($0.frame.minY))" })")
        XCTAssertTrue(labels.contains { ["Done", "完成"].contains($0) }, "\(name): no way out on the rail: \(labels)", line: line)
    }

    func testShutDuoTerminal() throws {
        let app = dock("terminal", language: "en")
        try XCTSkipUnless(isShutDuo(app), "an iPhone Duo's rail")
        onlyRow(app, "terminal-en")
        XCTAssertFalse(app.buttons["New"].firstMatch.exists, "the terminals still have a row of their own")

        // The terminals, from the rail: a second one, and back to the first.
        func terminals() -> XCUIElement { rail(app).first { $0.label == "Terminal" } ?? app.buttons["no terminals on the rail"] }
        terminals().tap()
        sleep(1)
        shot("duo-terminals-menu")
        XCTAssertTrue(app.buttons["Close Terminal 1"].firstMatch.exists)
        app.buttons["New Terminal"].firstMatch.tap()
        sleep(2)
        terminals().tap()
        sleep(1)
        shot("duo-terminals-menu-2")
        XCTAssertTrue(app.buttons["Close Terminal 2"].firstMatch.waitForExistence(timeout: 5), "the new terminal isn't the one shown")
        app.buttons["Terminal 1"].firstMatch.tap()
        sleep(1)
        terminals().tap()
        XCTAssertTrue(app.buttons["Close Terminal 1"].firstMatch.waitForExistence(timeout: 5), "the first terminal isn't back")
        app.windows.firstMatch.coordinate(withNormalizedOffset: CGVector(dx: 0.3, dy: 0.8)).tap()
        sleep(1)

        // Typing: the keyboard takes the rail's lower part, never the way out.
        app.windows.firstMatch.coordinate(withNormalizedOffset: CGVector(dx: 0.3, dy: 0.5)).tap()
        sleep(3)
        XCTAssertTrue(app.keyboards.firstMatch.exists, "no keyboard")
        onlyRow(app, "terminal-typing")
        rail(app).first { $0.label == "Done" }?.tap()
        sleep(2)
        XCTAssertFalse(app.segmentedControls.firstMatch.exists, "Done left the panel open")
    }

    func testShutDuoSections() throws {
        let app = dock("files", language: "zh-Hans")
        try XCTSkipUnless(isShutDuo(app), "an iPhone Duo's rail")
        for (i, name) in ["files", "changes", "git", "terminal", "outputs"].enumerated() {
            app.segmentedControls.firstMatch.buttons.element(boundBy: i).tap()
            sleep(2)
            onlyRow(app, "\(name)-zh")
        }
        // A page pushed has its own title and its way back.
        app.segmentedControls.firstMatch.buttons.element(boundBy: 0).tap()
        app.staticTexts["NOTES.md"].firstMatch.tap()
        sleep(2)
        shot("duo-file")
        rail(app).first?.tap()
        sleep(2)
        onlyRow(app, "files-back-zh")
    }

    /// A chat's workspace has the same bar, and a browser with tabs.
    func testShutDuoWorkspace() throws {
        let app = XCUIApplication()
        app.launchArguments = ["-AppleLanguages", "(en)"]
        app.launchEnvironment = ["ALMA_DEV_SCREEN": "threads", "ALMA_DEV_NO_SAFE_MODE": "1", "ALMA_DEV_THREADS_OPEN": "c2",
                                 "ALMA_DEV_BROWSER_TABS": "1"]
        app.launch()
        let folder = app.buttons["Workspace"].firstMatch
        XCTAssertTrue(folder.waitForExistence(timeout: 40), "no Workspace button")
        try XCTSkipUnless(isShutDuo(app), "an iPhone Duo's rail")
        folder.tap()
        XCTAssertTrue(app.segmentedControls.firstMatch.waitForExistence(timeout: 10), "no sections")
        sleep(2)
        onlyRow(app, "ws-files")
        app.segmentedControls.firstMatch.buttons["Browser"].tap()
        sleep(2)
        onlyRow(app, "ws-browser")
        XCTAssertFalse(app.buttons["New"].firstMatch.exists, "the browser's tabs still have a row of their own")
        rail(app).first { $0.label == "Browser" }?.tap()
        sleep(1)
        shot("duo-ws-browser-menu")
        for name in ["Alma", "Docs", "New Tab", "Close Alma"] {
            XCTAssertTrue(app.buttons[name].firstMatch.exists, "\(name) is not in the menu")
        }
    }
}
