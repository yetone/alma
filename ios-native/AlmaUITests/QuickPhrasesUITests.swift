import XCTest

/// Hold Send, slide up to a quick phrase, let go: it fills the message, to
/// be sent with Send (X: @iamforu_); with Send Right Away on it is sent
/// (Discord: Alex). The + sits left of the field and Send stays in the bar
/// while the field is empty. PNGs go to DESIGN_SHOTS_DIR when it is set.
final class QuickPhrasesUITests: XCTestCase {
    override func setUp() { continueAfterFailure = false }

    private func shot(_ name: String) {
        let a = XCTAttachment(screenshot: XCUIScreen.main.screenshot())
        a.name = name
        a.lifetime = .keepAlways
        add(a)
        guard let dir = ProcessInfo.processInfo.environment["DESIGN_SHOTS_DIR"] else { return }
        try? FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
        try? XCUIScreen.main.screenshot().pngRepresentation.write(to: URL(fileURLWithPath: dir).appendingPathComponent("\(name).png"))
    }

    private func launch(_ extra: [String: String] = [:]) -> XCUIApplication {
        let app = XCUIApplication()
        app.launchArguments = ["-AppleLanguages", "(zh-Hans)", "-AppleLocale", "zh_CN"]
        app.launchEnvironment = ["ALMA_DEV_SCREEN": "design", "ALMA_DEV_DESIGN_IDLE": "1", "ALMA_DEV_DESIGN_TURN": "1",
                                 "ALMA_DEV_NO_SAFE_MODE": "1"].merging(extra) { $1 }
        app.launch()
        return app
    }

    func testHoldSendSlidesToAPhrase() {
        let app = launch()
        pickThirdPhrase(app)
        let field = app.descendants(matching: .any).matching(identifier: "composerField").firstMatch
        let until = Date().addingTimeInterval(10)
        while !((field.value as? String) ?? "").contains("提交并推送"), Date() < until { usleep(200_000) }
        XCTAssertTrue(((field.value as? String) ?? "").contains("提交并推送"), "the picked phrase fills the message")
        XCTAssertFalse(app.staticTexts["提交并推送"].firstMatch.exists, "the picked phrase fills the message, it is not sent")
        shot("phrases-filled")
        // Send it: the field's words are kept as the chat's draft, and a
        // draft left behind fills the next launch's field, where a hold on
        // Send offers no phrases.
        app.descendants(matching: .any).matching(identifier: "composerSend").firstMatch.tap()
        XCTAssertTrue(app.staticTexts["提交并推送"].firstMatch.waitForExistence(timeout: 10), "Send sends the filled phrase")
    }

    func testSendRightAwaySendsThePhrase() {
        let app = XCUIApplication()
        app.launchArguments = ["-AppleLanguages", "(zh-Hans)", "-AppleLocale", "zh_CN", "-composer.quickPhrases.sends", "YES"]
        app.launchEnvironment = ["ALMA_DEV_SCREEN": "design", "ALMA_DEV_DESIGN_IDLE": "1", "ALMA_DEV_DESIGN_TURN": "1",
                                 "ALMA_DEV_NO_SAFE_MODE": "1"]
        app.launch()
        pickThirdPhrase(app)
        XCTAssertTrue(app.staticTexts["提交并推送"].firstMatch.waitForExistence(timeout: 10), "the picked phrase was sent")
        shot("phrases-sent")
    }

    /// An agent's chat: the microphone is where Send would be held, so a
    /// button over the field takes the hold, the same slide picking the same
    /// phrase, and a tap on it lists them.
    func testAgentChatHoldSlidesToAPhrase() {
        let app = agentChat()
        let button = app.descendants(matching: .any).matching(identifier: "agentPhrases").firstMatch
        XCTAssertTrue(button.waitForExistence(timeout: 30), "the phrases button is over the field")
        sleep(1)
        shot("agent-phrases-button")
        let start = button.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.5))
        start.press(forDuration: 0.7, thenDragTo: start.withOffset(CGVector(dx: 14, dy: -70)))
        let field = app.textViews.firstMatch
        let until = Date().addingTimeInterval(10)
        while !((field.value as? String) ?? "").contains("提交并推送"), Date() < until { usleep(200_000) }
        XCTAssertTrue(((field.value as? String) ?? "").contains("提交并推送"), "the picked phrase fills the message")
        XCTAssertFalse(button.exists, "the button makes way for the words")
    }

    func testAgentChatTapListsThePhrases() {
        let app = agentChat(["-composer.quickPhrases.sends", "YES"])
        let button = app.descendants(matching: .any).matching(identifier: "agentPhrases").firstMatch
        XCTAssertTrue(button.waitForExistence(timeout: 30))
        sleep(1)
        button.tap()
        let phrase = app.buttons["提交并推送"].firstMatch
        XCTAssertTrue(phrase.waitForExistence(timeout: 10), "a tap lists the phrases")
        sleep(1)
        shot("agent-phrases-list")
        phrase.tap()
        XCTAssertTrue(app.staticTexts["提交并推送"].firstMatch.waitForExistence(timeout: 15), "the picked phrase was sent")
    }

    func testAgentArcShot() throws {
        try XCTSkipIf(ProcessInfo.processInfo.environment["DESIGN_SHOTS_DIR"] == nil, "no DESIGN_SHOTS_DIR")
        let app = agentChat([], ["ALMA_DEV_PHRASES_OPEN": "2"])
        XCTAssertTrue(app.descendants(matching: .any).matching(identifier: "agentPhrases").firstMatch.waitForExistence(timeout: 30))
        sleep(2)
        shot("agent-phrases-arc")
    }

    /// They are in the More menu too, for while the agent works.
    func testAgentChatOffersPhrasesInTheMoreMenu() {
        let app = agentChat()
        pickFromMenu(app)
        let field = app.textViews.firstMatch
        let until = Date().addingTimeInterval(10)
        while !((field.value as? String) ?? "").contains("提交并推送"), Date() < until { usleep(200_000) }
        XCTAssertTrue(((field.value as? String) ?? "").contains("提交并推送"), "the picked phrase fills the message")
        shot("agent-phrases-filled")
    }

    func testAgentChatSendsThePhraseRightAway() {
        let app = agentChat(["-composer.quickPhrases.sends", "YES"])
        pickFromMenu(app)
        XCTAssertTrue(app.staticTexts["提交并推送"].firstMatch.waitForExistence(timeout: 15), "the picked phrase was sent")
        XCTAssertFalse(((app.textViews.firstMatch.value as? String) ?? "").contains("提交并推送"), "nothing is left in the field")
        shot("agent-phrases-sent")
    }

    private func agentChat(_ arguments: [String] = [], _ extra: [String: String] = [:]) -> XCUIApplication {
        let app = XCUIApplication()
        app.launchArguments = ["-AppleLanguages", "(zh-Hans)", "-AppleLocale", "zh_CN"] + arguments
        app.launchEnvironment = ["ALMA_DEV_SCREEN": "herdr", "ALMA_DEV_HERDR_OPEN": "p3", "ALMA_DEV_HERDR_ECHO": "1",
                                 "ALMA_DEV_NO_SAFE_MODE": "1"].merging(extra) { $1 }
        app.launch()
        return app
    }

    private func pickFromMenu(_ app: XCUIApplication) {
        let more = app.descendants(matching: .any).matching(identifier: "composerMore").firstMatch
        XCTAssertTrue(more.waitForExistence(timeout: 30), "More is in the bar")
        sleep(1)
        more.tap()
        let phrases = app.buttons["快捷短句"].firstMatch
        XCTAssertTrue(phrases.waitForExistence(timeout: 10), "the More menu has the phrases")
        shot("agent-phrases-menu")
        phrases.tap()
        let phrase = app.buttons["提交并推送"].firstMatch
        XCTAssertTrue(phrase.waitForExistence(timeout: 10))
        sleep(1)
        shot("agent-phrases-submenu")
        phrase.tap()
    }

    private func pickThirdPhrase(_ app: XCUIApplication) {
        let send = app.descendants(matching: .any).matching(identifier: "composerSend").firstMatch
        XCTAssertTrue(send.waitForExistence(timeout: 30), "Send is in the bar with an empty field")
        let attach = app.buttons.matching(NSPredicate(format: "label IN {'Attach', '附件'}")).firstMatch
        XCTAssertTrue(attach.exists)
        let field = app.descendants(matching: .any).matching(identifier: "composerField").firstMatch
        // Left of the field, or since the tools row (df0125bbc) under it.
        XCTAssertTrue(attach.frame.midX < field.frame.minX || attach.frame.midY > field.frame.maxY,
                      "+ sits clear of the field: \(attach.frame) vs \(field.frame)")
        sleep(1)
        shot("phrases-bar")
        // Up 70pt: past the dead zone, two rows per row moved → the third phrase.
        let start = send.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.5))
        start.press(forDuration: 0.7, thenDragTo: start.withOffset(CGVector(dx: -6, dy: -70)))
    }

    func testArcShot() throws {
        try XCTSkipIf(ProcessInfo.processInfo.environment["DESIGN_SHOTS_DIR"] == nil, "no DESIGN_SHOTS_DIR")
        let app = launch(["ALMA_DEV_PHRASES_OPEN": "2"])
        XCTAssertTrue(app.descendants(matching: .any).matching(identifier: "composerSend").firstMatch.waitForExistence(timeout: 30))
        sleep(2)
        shot("phrases-arc")
    }
}
