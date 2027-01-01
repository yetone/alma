import XCTest

/// A new bot is made from a room's member list and joins the room
/// (X: @Tom75921632 had to make it on the Bots page first), and each member
/// says which model it answers with.
final class BotRoomCreateUITests: XCTestCase {
    override func setUp() { continueAfterFailure = false }

    private func shot(_ name: String) {
        let png = XCUIScreen.main.screenshot().pngRepresentation
        if let dir = ProcessInfo.processInfo.environment["DESIGN_SHOTS_DIR"] {
            try? png.write(to: URL(fileURLWithPath: dir).appendingPathComponent("\(name).png"))
        }
    }

    func testANewBotJoinsTheRoom() {
        let app = XCUIApplication()
        app.launchEnvironment = ["ALMA_DEV_SCREEN": "bots", "ALMA_DEV_NO_SAFE_MODE": "1", "ALMA_DEV_ROOM": "1"]
        app.launchArguments = ["-AppleLanguages", "(en)", "-AppleLocale", "en_US"]
        app.launch()

        let members = app.buttons["Manage room members"]
        XCTAssertTrue(members.waitForExistence(timeout: 30), "no members button")
        members.tap()

        XCTAssertTrue(app.staticTexts["@ann · Alma · GPT-5.6"].waitForExistence(timeout: 10), "Ann's own model")
        XCTAssertTrue(app.staticTexts["@ben · Claude Code · Opus 5.6"].exists, "Ben runs in Claude Code")
        shot("room-members")

        let create = app.buttons["room-create-bot"]
        if !create.isHittable { app.swipeUp() }
        create.tap()
        let name = app.textFields.firstMatch
        XCTAssertTrue(name.waitForExistence(timeout: 10), "no name field")
        shot("room-create")
        name.tap()
        name.typeText("Zoe")
        // The members' own button of that name is under this sheet.
        let make = app.buttons.matching(NSPredicate(format: "label == 'Create Bot' AND identifier != 'room-create-bot'")).firstMatch
        XCTAssertTrue(make.waitForExistence(timeout: 5), "no Create Bot")
        make.tap()

        XCTAssertTrue(app.staticTexts["@zoe · Alma · Claude Opus 5.6"].waitForExistence(timeout: 10), "Zoe did not join")
        shot("room-joined")
    }

    /// Role files come to the computer from a GitHub link in the picker's
    /// search (X: @Hexguu), and go again the same way.
    func testRoleFilesComeFromAGitHubLink() {
        let app = XCUIApplication()
        app.launchEnvironment = ["ALMA_DEV_SCREEN": "bots", "ALMA_DEV_NO_SAFE_MODE": "1", "ALMA_DEV_ROOM": "1"]
        app.launchArguments = ["-AppleLanguages", "(en)", "-AppleLocale", "en_US"]
        app.launch()

        let members = app.buttons["Manage room members"]
        XCTAssertTrue(members.waitForExistence(timeout: 30), "no members button")
        members.tap()
        let create = app.buttons["room-create-bot"]
        XCTAssertTrue(create.waitForExistence(timeout: 10))
        if !create.isHittable { app.swipeUp() }
        create.tap()
        XCTAssertTrue(app.textFields.firstMatch.waitForExistence(timeout: 10), "no name field")
        shot("role-form")
        let row = app.staticTexts["Role file"].firstMatch
        XCTAssertTrue(row.waitForExistence(timeout: 10), "no Role file row with no role files yet")
        row.tap()
        XCTAssertTrue(app.staticTexts["Paste a GitHub link to import role files"].waitForExistence(timeout: 5))
        shot("role-empty")

        let search = app.searchFields.firstMatch
        search.tap()
        search.typeText("https://github.com/me/other")
        let wrong = app.buttons["Import me/other"]
        XCTAssertTrue(wrong.waitForExistence(timeout: 5), "no Import row")
        wrong.tap()
        XCTAssertTrue(app.staticTexts["GitHub has no public repository or branch at this link"].waitForExistence(timeout: 5))
        shot("role-failed")

        app.buttons["Clear text"].firstMatch.tap()
        search.typeText("https://github.com/me/team")
        app.buttons["Import me/team"].tap()
        let role = app.staticTexts["Reality Checker"]
        XCTAssertTrue(role.waitForExistence(timeout: 5), "the role files did not come")
        shot("role-imported")

        search.tap()
        search.typeText("github.com/me/team")
        XCTAssertTrue(app.buttons["Update me/team"].waitForExistence(timeout: 5))
        shot("role-again")
        app.buttons["Remove me/team"].tap()
        XCTAssertTrue(app.staticTexts["Paste a GitHub link to import role files"].waitForExistence(timeout: 5))
    }
}
