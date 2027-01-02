import XCTest

/// A computer's screen in a window of its own, on an iPad: from its button in
/// the Session sheet, used there, and back to the page it came from; and that
/// Alma itself stays in one window. Shots go to DESIGN_SHOTS_DIR.
@MainActor
final class ScreenWindowUITests: XCTestCase {
    override func setUp() async throws {
        try await super.setUp()
        continueAfterFailure = false
        try XCTSkipUnless(UIDevice.current.userInterfaceIdiom == .pad, "no windows here")
    }

    private func save(_ name: String) {
        let shot = XCUIScreen.main.screenshot()
        add(XCTAttachment(screenshot: shot))
        guard let dir = ProcessInfo.processInfo.environment["DESIGN_SHOTS_DIR"] else { return }
        try? FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
        try? shot.pngRepresentation.write(to: URL(fileURLWithPath: dir).appendingPathComponent("window-\(name).png"))
    }

    private func launch(_ more: [String: String] = [:], screen: Bool = true, wait: UInt32 = 3) -> XCUIApplication {
        XCUIDevice.shared.orientation = .landscapeLeft
        let app = XCUIApplication()
        var env = ["ALMA_DEV_NO_SAFE_MODE": "1"]
        if screen {
            env.merge(["ALMA_DEV_SCREEN_FULL": "1", "ALMA_DEV_SCREEN_MOUSE": "cursor",
                       "ALMA_DEV_SCREEN_WINDOWS": "desktop", "ALMA_DEV_SCREEN_VIDEO": "live"]) { $1 }
        }
        env.merge(more) { $1 }
        app.launchEnvironment = env
        app.launchArguments += ["-AppleLanguages", "(en)", "-AppleLocale", "en_US", "-screen.fitPhone", "NO",
                                "-screen.mouseHintSeen", "YES", "-screen.touchHintSeen", "YES", "-screen.quality", "hd"]
        app.launch()
        if screen {
            XCTAssertTrue(app.otherElements["screen.stage"].firstMatch.waitForExistence(timeout: 30), "no stage")
            sleep(wait)
        }
        return app
    }

    private func probe(_ app: XCUIApplication) -> String {
        let all = app.descendants(matching: .any).matching(identifier: "screen.pipProbe")
        return all.count > 0 ? all.element(boundBy: 0).label : "no probe"
    }

    private func wait(_ app: XCUIApplication, _ words: String, _ seconds: TimeInterval = 10, _ why: String) {
        let until = Date().addingTimeInterval(seconds)
        while Date() < until {
            if probe(app).contains(words) { return }
            usleep(250_000)
        }
        save("failed")
        XCTFail("\(why): no \(words) in \(probe(app))")
    }

    private func openSession(_ app: XCUIApplication) {
        let more = app.buttons["screen.more"].firstMatch
        if !more.waitForExistence(timeout: 3) { app.buttons["screen.controlsHandle"].firstMatch.tap() }
        XCTAssertTrue(more.waitForExistence(timeout: 5), "no More")
        more.tap()
        XCTAssertTrue(app.buttons["screen.session.disconnect"].firstMatch.waitForExistence(timeout: 5), "no session sheet")
        sleep(1)
    }

    private func openWindow(_ app: XCUIApplication, shot: String? = nil) {
        openSession(app)
        let button = app.buttons["screen.session.window"].firstMatch
        XCTAssertTrue(button.waitForExistence(timeout: 3), "no New Window in the session")
        if let shot { save(shot) }
        button.tap()
        wait(app, "phases=open", 12, "the window never came")
        sleep(3)
    }

    /// Out to its own window, used there, closed there.
    func testOwnWindowAndClose() {
        let app = launch()
        print("PROBE page: \(probe(app))")
        openWindow(app, shot: "session")
        print("PROBE up: \(probe(app)) windows=\(app.windows.count)")
        save("up")
        XCTAssertTrue(probe(app).contains("scenes=main+screen"), probe(app))
        XCTAssertTrue(probe(app).contains("holders="), probe(app))
        // Its own page: full input, no button for where it already is.
        let stage = app.otherElements["screen.stage"].firstMatch
        XCTAssertTrue(stage.waitForExistence(timeout: 5), "no picture in the window")
        openSession(app)
        XCTAssertFalse(app.buttons["screen.session.window"].exists)
        XCTAssertFalse(app.buttons["screen.session.pip"].exists)
        save("window-session")
        app.buttons["screen.session.disconnect"].firstMatch.tap()
        sleep(4)
        print("PROBE closed: \(probe(app)) state=\(app.state.rawValue)")
        save("disconnected")
        app.terminate()
    }

    /// Brought back from the window: the page it came from has the picture.
    func testBringBack() {
        let app = launch()
        openWindow(app)
        openSession(app)
        app.buttons["screen.session.bringBack"].firstMatch.tap()
        wait(app, "scenes=main ", 10, "the window stays")
        sleep(4)
        print("PROBE back: \(probe(app)) state=\(app.state.rawValue)")
        save("back")
        XCTAssertTrue(probe(app).contains("front=main unseen=false "), probe(app))
        XCTAssertTrue(probe(app).contains("holders=1"), probe(app))
        XCTAssertFalse(app.staticTexts["screen.away"].exists, "the note stays")
        XCTAssertTrue(app.otherElements["screen.stage"].firstMatch.exists, "no picture back")
        app.terminate()
    }

    /// Brought back from Alma while the window is out of sight: the picture
    /// is here at once, and the next own window is the one that was left.
    func testBringBackFromAlmaAndOutAgain() {
        let app = launch()
        openWindow(app)
        XCUIDevice.shared.system.open(URL(string: "alma://thread/none")!)
        wait(app, "front=main ", 10, "Alma stays behind")
        sleep(2)
        save("note")
        app.buttons["screen.bringBack"].firstMatch.tap()
        wait(app, "phases= ", 5, "the window keeps the picture")
        sleep(3)
        print("PROBE taken back: \(probe(app))")
        save("taken-back")
        XCTAssertTrue(probe(app).contains("front=main unseen=false "), probe(app))
        XCTAssertTrue(probe(app).contains("holders=1"), probe(app))
        XCTAssertTrue(app.otherElements["screen.stage"].firstMatch.exists, "no picture back")
        let before = putAway(app)
        openWindow(app)
        print("PROBE again: \(probe(app))")
        save("again")
        XCTAssertTrue(probe(app).contains("main+screen front=screen unseen=false "), probe(app))
        // An earlier test may have left one of its own among the recent apps;
        // with Stage Manager the one taken back is gone, not put away.
        XCTAssertEqual(putAway(app), max(before - 1, 0), "another window instead of the one that was left: " + probe(app))
        XCTAssertTrue(app.otherElements["screen.stage"].firstMatch.exists, "no picture in the window")
        app.terminate()
    }

    /// The app ended with the window open: the next run lets go of it. The
    /// app's own list says so from its start after that. Stage Manager only
    /// (TEST_RUNNER_STAGE_MANAGER=1): without it the system refuses.
    func testAnEarlierRunsWindowGoes() throws {
        try XCTSkipUnless(ProcessInfo.processInfo.environment["STAGE_MANAGER"] == "1", "the system keeps them without Stage Manager")
        var app = launch()
        openWindow(app)
        app.terminate()
        sleep(2)
        app = launch()
        print("PROBE earlier: \(probe(app))")
        sleep(5)
        app.terminate()
        sleep(2)
        app = launch(wait: 0)
        print("PROBE cleared: \(probe(app))")
        XCTAssertTrue(probe(app).contains("asleep=0 "), "windows of earlier runs stay: " + probe(app))
        XCTAssertTrue(probe(app).contains("scenes=main front=main "), probe(app))
        app.terminate()
    }

    /// The app's windows put away but still among the recent apps.
    private func putAway(_ app: XCUIApplication) -> Int {
        probe(app).components(separatedBy: "left").count - 1
    }

    /// A second Alma asked for: it says so and goes, and the first stays.
    func testASecondAlmaIsTurnedAway() {
        let app = launch(["ALMA_DEV_SECOND_WINDOW": "1"])
        for i in 0..<12 {
            sleep(1)
            print("PROBE second \(i): \(probe(app)) windows=\(app.windows.count) note=\(app.staticTexts["window.second"].exists)")
            if i == 3 || i == 5 { save("second-\(i)") }
        }
        save("second-after")
        XCTAssertTrue(probe(app).contains("scenes=main front=main unseen=false "), probe(app))
        XCTAssertFalse(app.staticTexts["window.second"].exists)
        app.terminate()
    }

    /// A link opened while the computer's window is in front is Alma's.
    func testALinkGoesToAlma() {
        let app = launch()
        openWindow(app)
        XCTAssertTrue(probe(app).contains("front=screen "), probe(app))
        XCUIDevice.shared.system.open(URL(string: "alma://thread/none")!)
        wait(app, "front=main ", 10, "Alma stays behind")
        sleep(3)
        print("PROBE link: \(probe(app))")
        save("link")
        XCTAssertTrue(probe(app).contains("phases=open"), probe(app))
        XCTAssertTrue(app.staticTexts["screen.away"].exists || app.otherElements["screen.away"].exists, "no note where the page was")
        app.terminate()
    }

    /// Alma's own window closed under the computer's: it goes on, and its
    /// window becomes Alma with the computer's page up. Taken away instead,
    /// as the app's last, it took the app with it: started again from
    /// nothing, without this test's settings and its probe.
    func testAlmaClosedUnderTheWindow() {
        let app = alone()
        openSession(app)
        app.buttons["screen.session.bringBack"].firstMatch.tap()
        wait(app, "scenes=main ", 12, "not Alma's window")
        sleep(3)
        print("PROBE alma again: \(probe(app)) state=\(app.state.rawValue)")
        save("alma-again")
        XCTAssertTrue(probe(app).contains("scenes=main front=main unseen=false phases= "), probe(app))
        XCTAssertEqual(app.state, .runningForeground)
        // The page over Alma, and not only the one Alma opens with here:
        // its close leaves that one.
        XCTAssertTrue(app.buttons["Close"].firstMatch.exists, "no page")
        app.buttons["Close"].firstMatch.tap()
        sleep(2)
        save("alma-page-closed")
        XCTAssertTrue(app.otherElements["screen.stage"].firstMatch.exists, "its page was not up over Alma")
        XCTAssertFalse(app.staticTexts["screen.left"].exists, "its page was not up over Alma")
        // What comes from outside opens in it, as in any window of Alma's.
        XCUIDevice.shared.system.open(URL(string: "alma://thread/none")!)
        sleep(5)
        print("PROBE link after: \(probe(app))")
        save("alma-again-link")
        XCTAssertTrue(probe(app).contains("main front=main unseen=false phases= "), probe(app))
        app.terminate()
    }

    /// The same, disconnected there: Alma is in the window, and another
    /// window can be had from it.
    func testAlmaClosedAndDisconnected() {
        let app = alone()
        openSession(app)
        app.buttons["screen.session.disconnect"].firstMatch.tap()
        wait(app, "scenes=main ", 12, "not Alma's window")
        sleep(4)
        print("PROBE disconnected: \(probe(app)) state=\(app.state.rawValue)")
        save("alone-disconnected")
        openWindow(app)
        print("PROBE out again: \(probe(app))")
        save("alone-again")
        XCTAssertTrue(probe(app).contains("phases=open holders=1 "), probe(app))
        app.terminate()
    }

    /// The computer's window as the app's only one.
    private func alone() -> XCUIApplication {
        let app = launch(["ALMA_DEV_CLOSE_MAIN": "1"])
        openWindow(app)
        wait(app, "scenes=screen ", 12, "Alma's window stays")
        print("PROBE alone: \(probe(app))")
        save("alone")
        return app
    }
}
