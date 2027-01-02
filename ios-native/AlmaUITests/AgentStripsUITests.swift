import XCTest

/// The pill an agent chat's bars fold into (AgentStripsPill), tapped: the
/// bars open over it and stay open, and a second tap folds them again. The
/// band grows by what opens, and growing once counted as reading back, which
/// folds them.
final class AgentStripsUITests: XCTestCase {
    func testPillOpensTheBarsAndFoldsThem() throws {
        let app = XCUIApplication()
        app.launchArguments = ["-AppleLanguages", "(en)", "-AppleLocale", "en_US", "-phone.use", "both"]
        app.launchEnvironment = ["ALMA_DEV_SCREEN": "herdr", "ALMA_DEV_NO_SAFE_MODE": "1", "ALMA_DEV_HERDR_OPEN": "p4",
                                 "ALMA_DEV_SUBAGENTS": "3", "ALMA_DEV_LEAD": "1", "ALMA_DEV_LEGION": "1"]
        app.launch()
        let pill = app.buttons["agentStripsPill"]
        XCTAssertTrue(pill.waitForExistence(timeout: 40), "no pill")
        let bar = app.buttons["Hide task list"] // the end of the tasks' bar
        XCTAssertFalse(bar.exists, "the bars are open before a tap")
        let folded = pill.frame
        pill.tap()
        XCTAssertTrue(bar.waitForExistence(timeout: 5), "a tap did not open them")
        sleep(3)
        XCTAssertTrue(bar.exists, "they folded again by themselves")
        XCTAssertEqual(pill.frame.minY, folded.minY, accuracy: 1, "the pill moved away from the finger")
        pill.tap()
        XCTAssertTrue(bar.waitForNonExistence(timeout: 5), "a second tap did not fold them")
    }
}
