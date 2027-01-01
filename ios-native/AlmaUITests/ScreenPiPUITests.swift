import XCTest

/// The remote desktop in the system's Picture in Picture, from its button in
/// the Session sheet to the page's "Bring Back". An iPad simulator floats it
/// for real; an iPhone simulator has no Picture in Picture, so there the
/// window is stood in for (ALMA_DEV_SCREEN_PIP_STANDIN) and the page's own
/// part is what is tested. Shots go to DESIGN_SHOTS_DIR when it is set.
@MainActor
final class ScreenPiPUITests: XCTestCase {
    override func setUp() { continueAfterFailure = false }

    private var pad: Bool { UIDevice.current.userInterfaceIdiom == .pad }

    private func save(_ name: String) {
        let shot = XCUIScreen.main.screenshot()
        add(XCTAttachment(screenshot: shot))
        guard let dir = ProcessInfo.processInfo.environment["DESIGN_SHOTS_DIR"] else { return }
        try? FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
        try? shot.pngRepresentation.write(to: URL(fileURLWithPath: dir).appendingPathComponent("pip-\(pad ? "ipad" : "iphone")-\(name).png"))
    }

    private func launch(video: String? = "live", phoneFit: Bool = false, paged: Bool = false) -> XCUIApplication {
        XCUIDevice.shared.orientation = pad ? .landscapeLeft : .portrait
        let app = XCUIApplication()
        var env = ["ALMA_DEV_NO_SAFE_MODE": "1", "ALMA_DEV_SCREEN_FULL": "1", "ALMA_DEV_SCREEN_MOUSE": "cursor",
                   "ALMA_DEV_SCREEN_WINDOWS": phoneFit ? "window" : "desktop"]
        if let video { env["ALMA_DEV_SCREEN_VIDEO"] = video }
        if phoneFit { env["ALMA_DEV_SCREEN_PHONE_DISPLAY"] = "1" }
        if paged { env["ALMA_DEV_SCREEN_PAGED"] = "1" }
        if !pad { env["ALMA_DEV_SCREEN_PIP_STANDIN"] = "1" }
        app.launchEnvironment = env
        app.launchArguments += ["-AppleLanguages", "(en)", "-AppleLocale", "en_US", "-screen.fitPhone", phoneFit ? "YES" : "NO",
                                "-screen.mouseHintSeen", "YES", "-screen.touchHintSeen", "YES", "-screen.quality", "hd"]
        app.launch()
        XCTAssertTrue(app.otherElements["screen.stage"].firstMatch.waitForExistence(timeout: 30), "no stage")
        sleep(3)
        return app
    }

    private func probe(_ app: XCUIApplication) -> String {
        app.descendants(matching: .any)["screen.pipProbe"].firstMatch.label
    }

    private func wait(_ app: XCUIApplication, _ words: String, _ seconds: TimeInterval = 8, _ why: String) {
        let until = Date().addingTimeInterval(seconds)
        while Date() < until {
            if probe(app).contains(words) { return }
            usleep(200_000)
        }
        save("failed")
        XCTFail("\(why): no \(words) in \(probe(app))")
    }

    private func openSession(_ app: XCUIApplication) {
        let more = app.buttons["screen.more"].firstMatch
        if !more.waitForExistence(timeout: 3) {
            // Flat, the bar waits behind its handle.
            app.buttons["screen.controlsHandle"].firstMatch.tap()
        }
        XCTAssertTrue(more.waitForExistence(timeout: 5), "no More")
        more.tap()
        XCTAssertTrue(app.buttons["screen.session.disconnect"].firstMatch.waitForExistence(timeout: 5), "no session sheet")
        sleep(1)
    }

    private func float(_ app: XCUIApplication, shot: String? = nil) {
        openSession(app)
        let button = app.buttons["screen.session.pip"].firstMatch
        XCTAssertTrue(button.waitForExistence(timeout: 3), "no Picture in Picture in the session")
        if let shot { save(shot) }
        button.tap()
        XCTAssertTrue(app.staticTexts["screen.away"].firstMatch.waitForExistence(timeout: 8), "the page shows no note: \(probe(app))")
    }

    /// Out of the page and back: the note, the small picture asked for, the
    /// user's own quality after, and nothing held in the end.
    func testOutAndBack() {
        let app = launch()
        XCTAssertTrue(probe(app).hasPrefix("off"), probe(app))
        float(app, shot: "session")
        wait(app, "on ", 8, "never up")
        sleep(2)
        save("note")
        print("PROBE on: \(probe(app))")
        XCTAssertTrue(probe(app).contains("holders=2"), "the window does not hold the stream: \(probe(app))")
        XCTAssertFalse(app.otherElements["screen.stage"].firstMatch.isHittable, "the page under the note still takes touches")
        if pad {
            XCTAssertTrue(probe(app).contains("active=true"), probe(app))
            XCTAssertTrue(probe(app).contains("layer=rendering"), probe(app))
        }
        app.buttons["screen.bringBack"].firstMatch.tap()
        wait(app, "off ", 6, "the window never went")
        XCTAssertFalse(app.staticTexts["screen.away"].exists, "the note stays")
        print("PROBE back: \(probe(app))")
        XCTAssertTrue(probe(app).contains("holders=1"), probe(app))
        XCTAssertTrue(app.otherElements["screen.stage"].firstMatch.waitForExistence(timeout: 3), "no picture back")
        sleep(1)
        save("back")
        // And again: nothing of the first time is in the way.
        float(app)
        app.buttons["screen.bringBack"].firstMatch.tap()
        wait(app, "off ", 6, "the second time did not end")
        app.terminate()
    }

    /// The stills of a computer with no video yet float as well.
    func testStillsFloat() {
        let app = launch(video: nil)
        float(app)
        wait(app, "on ", 8, "never up")
        sleep(1)
        print("PROBE stills: \(probe(app))")
        XCTAssertFalse(probe(app).contains("shown=0x0"), probe(app))
        save("stills")
        app.buttons["screen.bringBack"].firstMatch.tap()
        wait(app, "off ", 6, "the window never went")
        app.terminate()
    }

    /// A display made in the phone's shape floats in that shape.
    func testPhoneShapeFloats() {
        let app = launch(video: "590x1278")
        float(app)
        wait(app, "shown=590.0×1278.0", 8, "not the phone's shape")
        sleep(2)
        print("PROBE phone: \(probe(app))")
        save("phone-shape")
        app.terminate()
    }

    /// Closing the page leaves the window floating; "Bring Back" is then
    /// the window's own button, and the page that opens again is its screen.
    func testThePageCloses() {
        let app = launch(paged: true)
        float(app)
        wait(app, "on ", 8, "never up")
        app.buttons["screen.away.close"].firstMatch.tap()
        XCTAssertTrue(app.staticTexts["screen.left"].firstMatch.waitForExistence(timeout: 5), "the page did not close")
        sleep(2)
        save("page-closed")
        app.terminate()
    }

    /// The window's X over the Home Screen: the stream ends there, and the
    /// page, open all along, has its picture again once Alma is back.
    func testClosedOverTheHomeScreen() throws {
        try XCTSkipUnless(pad, "an iPhone simulator has no Picture in Picture")
        let app = launch()
        float(app)
        wait(app, "active=true", 8, "never up")
        sleep(1)
        XCUIDevice.shared.press(.home)
        sleep(3)
        let board = XCUIApplication(bundleIdentifier: "com.apple.springboard")
        let window = board.windows["PIP-SBInteractionPassThroughView"].firstMatch
        XCTAssertTrue(window.waitForExistence(timeout: 5), "no window over the Home Screen: \(board.debugDescription)")
        // Its buttons show after a tap, for a moment, and the system does not
        // always list them: the X is at the top left corner. One tap shows
        // it, the next one presses it (not so soon that both are a double tap).
        let corner = window.frame.origin
        for _ in 0..<4 {
            board.coordinate(withNormalizedOffset: .zero)
                .withOffset(CGVector(dx: corner.x + 28, dy: corner.y + 29)).tap()
            if window.waitForNonExistence(timeout: 1.5) { break }
            save("home-buttons")
        }
        XCTAssertTrue(window.waitForNonExistence(timeout: 5), "the window stays")
        sleep(3)
        save("home-closed")
        app.activate()
        wait(app, "off ", 8, "the window never went")
        XCTAssertTrue(app.otherElements["screen.stage"].firstMatch.waitForExistence(timeout: 5), "no picture back")
        XCTAssertFalse(app.staticTexts["screen.away"].exists, "the note stays")
        print("PROBE closed: \(probe(app))")
        XCTAssertTrue(probe(app).contains("holders=1 rests=1 resting=false"), probe(app))
        sleep(1)
        save("home-closed-back")
        app.terminate()
    }

    /// Over the Home Screen and another app, and back by the window's button.
    func testOverTheHomeScreen() throws {
        try XCTSkipUnless(pad, "an iPhone simulator has no Picture in Picture")
        let app = launch()
        float(app)
        wait(app, "active=true", 8, "never up")
        sleep(1)
        XCUIDevice.shared.press(.home)
        sleep(4)
        save("home")
        let board = XCUIApplication(bundleIdentifier: "com.apple.springboard")
        print("BOARD \(board.debugDescription.split(separator: "\n").filter { $0.lowercased().contains("pip") || $0.lowercased().contains("picture") }.joined(separator: "\n"))")
        XCTAssertNotEqual(app.state, .notRunning)
        app.activate()
        XCTAssertTrue(app.staticTexts["screen.away"].firstMatch.waitForExistence(timeout: 8), "back in the app, no note: \(probe(app))")
        print("PROBE again: \(probe(app))")
        save("again")
        app.buttons["screen.bringBack"].firstMatch.tap()
        wait(app, "off ", 6, "the window never went")
        app.terminate()
    }
}
