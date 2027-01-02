import XCTest

/// The browser extension's guide under a turn that needed the browser, gone
/// through by hand against a stand-in computer (DevBrowserGuideFixture).
/// With DESIGN_SHOTS_DIR set, screenshots go there.
final class BrowserGuideUITests: XCTestCase {
    override func setUp() { continueAfterFailure = false }

    private func launch(_ mode: String) -> XCUIApplication {
        let app = XCUIApplication()
        // The cards put away in an earlier run are kept in the prefs.
        app.launchArguments = ["-AppleLanguages", "(en)", "-AppleLocale", "en_US", "-browserGuide.closed", "()"]
        app.launchEnvironment = ["ALMA_DEV_SCREEN": "threads", "ALMA_DEV_NO_SAFE_MODE": "1",
                                 "ALMA_DEV_THREADS_OPEN": "c2", "ALMA_DEV_THREADS_BROWSER_GUIDE": mode]
        app.launch()
        return app
    }

    func testFromTheButtonToGoingOn() throws {
        let app = launch("install")
        let add = app.buttons["browserGuideAdd"]
        XCTAssertTrue(add.waitForExistence(timeout: 30), "no guide under the turn")
        XCTAssertTrue(add.isHittable, "the chat didn't follow the card down")
        XCTAssertEqual(add.label, "Add to Chrome")
        app.buttons["Edge"].tap()
        XCTAssertTrue(app.buttons["Add to Edge"].waitForExistence(timeout: 5))
        shot("browser-guide-picked")
        XCTAssertFalse(app.buttons["browserGuideScreen"].exists)
        add.tap()
        let screen = app.buttons["browserGuideScreen"]
        XCTAssertTrue(screen.waitForExistence(timeout: 5), "no way to the computer's screen")
        usleep(600_000)
        XCTAssertTrue(app.buttons["browserGuideNotNow"].isHittable, "the card grew under the composer")
        shot("browser-guide-opened")
        // The stand-in's extension connects a few seconds later.
        let go = app.buttons["browserGuideContinue"]
        XCTAssertTrue(go.waitForExistence(timeout: 25), "it didn't see the extension connect")
        usleep(600_000)
        shot("browser-guide-ready")
        go.tap()
        let said = app.descendants(matching: .any).matching(NSPredicate(format: "label CONTAINS 'The browser extension is connected now'")).firstMatch
        XCTAssertTrue(said.waitForExistence(timeout: 10), "Continue said nothing")
        XCTAssertTrue(go.waitForNonExistence(timeout: 5), "the card stayed after the chat went on")
        shot("browser-guide-went-on")
    }

    /// Where the store doesn't open: the steps by hand, and back.
    func testAddingByHand() throws {
        let app = launch("stay")
        let other = app.buttons["browserGuideOtherWay"]
        XCTAssertTrue(other.waitForExistence(timeout: 30))
        XCTAssertEqual(other.label, "Add by Hand")
        other.tap()
        let open = app.buttons["browserGuideOpen"]
        XCTAssertTrue(open.waitForExistence(timeout: 5), "no steps by hand")
        XCTAssertFalse(app.buttons["browserGuideAdd"].exists)
        usleep(600_000)
        shot("browser-guide-by-hand")
        open.tap()
        XCTAssertTrue(app.buttons["browserGuideScreen"].waitForExistence(timeout: 5))
        usleep(600_000)
        XCTAssertTrue(app.buttons["browserGuideNotNow"].isHittable, "the card grew under the composer")
        shot("browser-guide-by-hand-opened")
        XCTAssertEqual(other.label, "Web Store")
        other.tap()
        XCTAssertTrue(app.buttons["browserGuideAdd"].waitForExistence(timeout: 5), "no way back to the store")
    }

    /// An Alma from before the store has the steps only.
    func testAnOlderComputer() throws {
        let app = launch("nostore")
        XCTAssertTrue(app.buttons["browserGuideOpen"].waitForExistence(timeout: 30))
        XCTAssertFalse(app.buttons["browserGuideOtherWay"].exists)
        XCTAssertFalse(app.buttons["browserGuideAdd"].exists)
        shot("browser-guide-older")
    }

    func testTheComputersScreenIsATapAway() throws {
        let app = launch("stay")
        let add = app.buttons["browserGuideAdd"]
        XCTAssertTrue(add.waitForExistence(timeout: 30))
        add.tap()
        let screen = app.buttons["browserGuideScreen"]
        XCTAssertTrue(screen.waitForExistence(timeout: 5))
        usleep(600_000)
        screen.tap()
        XCTAssertTrue(screen.waitForNonHittable(timeout: 8), "the computer's screen didn't come up")
        sleep(1)
        shot("browser-guide-screen")
    }

    func testNotNowPutsItAway() throws {
        let app = launch("away")
        let not = app.buttons["browserGuideNotNow"]
        XCTAssertTrue(not.waitForExistence(timeout: 30))
        XCTAssertTrue(app.buttons["browserGuideStart"].exists)
        app.buttons["browserGuideAgain"].tap()
        XCTAssertTrue(app.buttons["browserGuideAdd"].waitForExistence(timeout: 5), "Add It Again offers the store")
        not.tap()
        XCTAssertTrue(not.waitForNonExistence(timeout: 5))
        shot("browser-guide-put-away")
    }

    private func shot(_ name: String) {
        guard let dir = ProcessInfo.processInfo.environment["DESIGN_SHOTS_DIR"] else { return }
        try? FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
        try? XCUIScreen.main.screenshot().pngRepresentation.write(to: URL(fileURLWithPath: dir).appendingPathComponent("\(name).png"))
    }
}

private extension XCUIElement {
    func waitForNonHittable(timeout: TimeInterval) -> Bool {
        let end = Date().addingTimeInterval(timeout)
        while Date() < end {
            if !exists || !isHittable { return true }
            usleep(100_000)
        }
        return false
    }
}
