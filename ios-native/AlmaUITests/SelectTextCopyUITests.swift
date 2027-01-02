import XCTest

/// Hold a reply, Select Text, select a passage: Copy is under the text and
/// takes just the passage, in a chat and beside an agent (GitHub #1294,
/// X: @heyiwei5). ALMA_TEST_LANGUAGE: en, zh-Hans or ko;
/// ALMA_TEST_SHOTS: a folder that keeps the pictures as files.
@MainActor
final class SelectTextCopyUITests: XCTestCase {
    private var env: [String: String] { ProcessInfo.processInfo.environment }
    override func setUp() { continueAfterFailure = false }

    private func shot(_ name: String) {
        let taken = XCUIScreen.main.screenshot()
        let a = XCTAttachment(screenshot: taken)
        a.name = name
        a.lifetime = .keepAlways
        add(a)
        if let folder = env["ALMA_TEST_SHOTS"] {
            try? taken.pngRepresentation.write(to: URL(fileURLWithPath: "\(folder)/\(name).png"))
        }
    }

    /// `picks` a word for itself; else what was held is taken as it is.
    private func copies(_ launch: [String: String], _ part: String, _ name: String, picks: Bool = true) {
        let language = env["ALMA_TEST_LANGUAGE"] ?? "en"
        let app = XCUIApplication()
        app.launchArguments += ["-AppleLanguages", "(\(language))"]
        app.launchEnvironment = ["ALMA_DEV_NO_SAFE_MODE": "1"].merging(launch) { $1 }
        app.launch()
        let kind: XCUIElementQuery = picks ? app.descendants(matching: .any) : app.staticTexts
        let reply = kind.matching(NSPredicate(format: "label CONTAINS %@ OR value CONTAINS %@", part, part)).firstMatch
        XCTAssertTrue(reply.waitForExistence(timeout: 40), "the reply")
        sleep(1)
        reply.press(forDuration: 1.2)
        let select = app.buttons.matching(NSPredicate(format: "label IN {'Select Text', '选择文本', '텍스트 선택'}")).firstMatch
        XCTAssertTrue(select.waitForExistence(timeout: 5), "a hold opens the message's menu")
        shot("\(name)-1-held-\(language)")
        select.tap()
        let words = app.textViews.containing(NSPredicate(format: "value CONTAINS %@", part)).firstMatch
        let page = words.exists ? words : app.textViews.element(boundBy: app.textViews.count - 1)
        XCTAssertTrue(page.waitForExistence(timeout: 10))
        sleep(1)
        let copy = app.buttons["copySelection"].firstMatch
        XCTAssertTrue(copy.waitForExistence(timeout: 5), "what was held is selected already")
        if picks {
            page.coordinate(withNormalizedOffset: CGVector(dx: 0.2, dy: 0.05)).doubleTap()
            XCTAssertTrue(copy.waitForExistence(timeout: 5), "Copy, for a selection of your own too")
        }
        sleep(1)
        shot("\(name)-2-selected-\(language)")
        for action in ["copySelection", "quoteSelection", "askInSideChat"] {
            let button = app.buttons[action].firstMatch
            XCTAssertTrue(button.exists && button.isHittable, "\(action) is in reach, not behind a …")
            XCTAssertTrue(app.windows.firstMatch.frame.contains(button.frame), "\(action) is whole")
        }
        copy.tap()
        XCTAssertTrue(copy.waitForNonExistence(timeout: 5), "copied, and back in the chat")
    }

    func testInAChat() {
        copies(["ALMA_DEV_SCREEN": "threads", "ALMA_DEV_THREADS_OPEN": "c2"], "Rebuild it for both slices", "chat")
    }

    func testTheHeldParagraphInAChat() {
        copies(["ALMA_DEV_SCREEN": "threads", "ALMA_DEV_THREADS_OPEN": "c2"], "Rebuild it for both slices", "held-chat", picks: false)
    }

    func testTheHeldParagraphBesideAnAgent() {
        copies(["ALMA_DEV_SCREEN": "herdr", "ALMA_DEV_HERDR_OPEN": "p3"], "The vendored SQLite", "held-agent", picks: false)
    }

    func testBesideAnAgent() {
        copies(["ALMA_DEV_SCREEN": "herdr", "ALMA_DEV_HERDR_OPEN": "p3"], "The vendored SQLite", "agent")
    }
}
