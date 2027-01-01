import XCTest

/// Verifies Personal Reading Mode (#1268): single-row compact header at regular
/// text size, multi-row fallback at accessibility text size, Settings toggle,
/// and scrolling/bottom visibility with Chinese long-list replies.
final class PersonalReadingModeUITests: XCTestCase {
    override func setUp() { continueAfterFailure = false }

    private var dir: String? { ProcessInfo.processInfo.environment["DESIGN_SHOTS_DIR"] }

    private func shot(_ name: String) {
        guard let dir else { return }
        let png = XCUIScreen.main.screenshot().pngRepresentation
        try? FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
        try? png.write(to: URL(fileURLWithPath: dir).appendingPathComponent("\(name).png"))
    }

    func testReadingModeUsesCompactSingleRowHeaderAndShowsFullReply() {
        let app = XCUIApplication()
        app.launchArguments = ["-AppleLanguages", "(zh-Hans)", "-AppleLocale", "zh_CN", "-textSize", "standard"]
        app.launchEnvironment = [
            "ALMA_DEV_SCREEN": "threads",
            "ALMA_DEV_NO_SAFE_MODE": "1",
            "ALMA_DEV_PERSONAL_FILL": "reading",
            "ALMA_DEV_PERSONAL_READING": "1",
        ]
        app.launch()

        let singleRow = app.otherElements["personal.header.singleRow"].firstMatch
        XCTAssertTrue(singleRow.waitForExistence(timeout: 30), "Reading mode should show the compact single-row header at default text size")

        let chatTab = app.buttons["对话"].firstMatch
        XCTAssertTrue(chatTab.waitForExistence(timeout: 5), "Chat / Today / Routines switch should remain accessible")
        XCTAssertTrue(app.buttons["今日"].firstMatch.exists)
        XCTAssertTrue(app.buttons["例行任务"].firstMatch.exists)

        let lastStep = app.staticTexts.matching(NSPredicate(format: "label CONTAINS '最后一行文字完整露出'")).firstMatch
        XCTAssertTrue(lastStep.waitForExistence(timeout: 15), "Final line of long Chinese list reply should be visible")
        shot("personal-reading-regular")

        // Verify composer remains interactive and keyboard presentation works cleanly.
        let composer = app.textViews["composerField"].firstMatch
        if composer.waitForExistence(timeout: 5) {
            composer.tap()
            composer.typeText("测试输入")
            shot("personal-reading-keyboard")
        }
        app.terminate()
    }

    func testReadingModeFallsBackToMultiRowHeaderAtLargeTextSize() {
        let app = XCUIApplication()
        app.launchArguments = [
            "-AppleLanguages", "(zh-Hans)",
            "-AppleLocale", "zh_CN",
            "-textSize", "xlarge",
        ]
        app.launchEnvironment = [
            "ALMA_DEV_SCREEN": "threads",
            "ALMA_DEV_NO_SAFE_MODE": "1",
            "ALMA_DEV_PERSONAL_FILL": "reading",
            "ALMA_DEV_PERSONAL_READING": "1",
        ]
        app.launch()

        let multiRow = app.otherElements["personal.header.multiRow"].firstMatch
        XCTAssertTrue(multiRow.waitForExistence(timeout: 30), "Reading mode header should fall back to multi-row at large text sizes on narrow screens")
        XCTAssertTrue(app.buttons["对话"].firstMatch.waitForExistence(timeout: 5))
        shot("personal-reading-large")
        app.terminate()
    }

    func testSettingsShowsReadingModeToggle() {
        let app = XCUIApplication()
        app.launchArguments = ["-AppleLanguages", "(en)", "-AppleLocale", "en_US"]
        app.launchEnvironment = ["ALMA_DEV_SCREEN": "settings", "ALMA_DEV_NO_SAFE_MODE": "1"]
        app.launch()

        let toggle = app.switches["settings.personalReadingMode"].firstMatch
        XCTAssertTrue(toggle.waitForExistence(timeout: 30), "Settings → Appearance should expose the Reading mode switch")
        app.terminate()
    }
}
