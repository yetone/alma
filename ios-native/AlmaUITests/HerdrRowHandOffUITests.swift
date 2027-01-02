import XCTest

/// Hand Off… from a chat's row in the agents list, as from desktop's sidebar
/// menu: the long-press menu offers it, and it opens the hand-off sheet
/// (ALMA_DEV_SCREEN=herdr, ALMA_DEV_LEAD=1 answers the lead routes). Shots go
/// to DESIGN_SHOTS_DIR when it is set.
final class HerdrRowHandOffUITests: XCTestCase {
    override func setUp() { continueAfterFailure = false }

    private func shot(_ name: String) {
        guard let dir = ProcessInfo.processInfo.environment["DESIGN_SHOTS_DIR"] else { return }
        let png = XCUIScreen.main.screenshot().pngRepresentation
        try? FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
        try? png.write(to: URL(fileURLWithPath: dir).appendingPathComponent("\(name).png"))
    }

    func testRowMenuHandsOff() throws {
        let app = XCUIApplication()
        app.launchEnvironment = ["ALMA_DEV_SCREEN": "herdr", "ALMA_DEV_NO_SAFE_MODE": "1", "ALMA_DEV_LEAD": "1"]
        app.launchArguments = ["-AppleLanguages", "(en)", "-AppleLocale", "en_US"]
        app.launch()
        let row = app.staticTexts["Fix the iOS archive"].firstMatch
        XCTAssertTrue(row.waitForExistence(timeout: 30))
        sleep(2)

        row.press(forDuration: 1.2)
        let handOff = app.buttons["Hand Off…"].firstMatch
        let shown = handOff.waitForExistence(timeout: 5)
        shot("row-handoff-menu")
        if !shown { print(app.debugDescription) }
        XCTAssertTrue(shown, "the row's menu doesn't offer Hand Off…")
        handOff.tap()

        // The sheet: its send button, once the targets are in.
        let go = app.buttons["Hand Off"].firstMatch
        XCTAssertTrue(go.waitForExistence(timeout: 10), "Hand Off… didn't open the hand-off sheet")
        sleep(1)
        shot("row-handoff-sheet")
    }

    /// A linked conversation can go on itself: picked under To, the fields of
    /// a new chat go, and they come back with New chat.
    func testHandsBack() throws {
        for look in [XCUIDevice.Appearance.light, .dark] {
            XCUIDevice.shared.appearance = look
            let name = look == .dark ? "dark" : "light"
            let app = XCUIApplication()
            app.launchEnvironment = ["ALMA_DEV_SCREEN": "herdr", "ALMA_DEV_NO_SAFE_MODE": "1", "ALMA_DEV_LEAD": "1", "ALMA_DEV_LEAD_BACK": "1"]
            app.launchArguments = ["-AppleLanguages", "(en)", "-AppleLocale", "en_US"]
            app.launch()
            let row = app.staticTexts["Fix the iOS archive"].firstMatch
            XCTAssertTrue(row.waitForExistence(timeout: 30))
            sleep(2)
            row.press(forDuration: 1.2)
            let handOff = app.buttons["Hand Off…"].firstMatch
            XCTAssertTrue(handOff.waitForExistence(timeout: 5))
            handOff.tap()

            // A row's name starts with its mark's ("Claude Code, Fix the upload test").
            func named(_ words: String) -> XCUIElement { app.buttons.matching(NSPredicate(format: "label CONTAINS %@", words)).firstMatch }
            let linked = named("Fix the upload test")
            XCTAssertTrue(linked.waitForExistence(timeout: 10), "the linked chat isn't under To")
            let agent = named("Antigravity")
            XCTAssertTrue(agent.exists)
            sleep(1)
            shot("handback-new-\(name)")

            linked.tap()
            XCTAssertTrue(agent.waitForNonExistence(timeout: 5), "a linked chat still asks for an agent")
            XCTAssertTrue(app.buttons["leadHandOffGo"].firstMatch.isEnabled)
            sleep(1)
            shot("handback-\(name)")

            named("New chat").tap()
            XCTAssertTrue(agent.waitForExistence(timeout: 5), "New chat doesn't bring the agents back")
            app.terminate()
        }
        XCUIDevice.shared.appearance = .light
    }
}
