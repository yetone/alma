import XCTest

/// A ```text block of long Chinese paragraphs, at the end of a reply. Unwrapped,
/// a paragraph was one line wider than a GPU texture, and the whole block drew
/// blank under its "text" header (Discord: Been). It must wrap to the box.
/// With DESIGN_SHOTS_DIR set, a screenshot of it goes there.
final class CodeBlockWrapUITests: XCTestCase {
    override func setUp() { continueAfterFailure = false }

    func testTextBlockWrapsToTheBox() throws {
        let app = XCUIApplication()
        app.launchArguments = ["-AppleLanguages", "(zh-Hans)", "-AppleLocale", "zh_CN"]
        app.launchEnvironment = ["ALMA_DEV_SCREEN": "threads", "ALMA_DEV_NO_SAFE_MODE": "1",
                                 "ALMA_DEV_THREADS_OPEN": "c2", "ALMA_DEV_THREADS_CODE": "text"]
        app.launch()
        let para = app.staticTexts.matching(NSPredicate(format: "label CONTAINS '第3段'")).firstMatch
        XCTAssertTrue(para.waitForExistence(timeout: 20), "the text block is not there")
        for _ in 0..<6 where !para.isHittable { app.swipeUp(); sleep(1) }
        sleep(2)
        let window = app.windows.firstMatch.frame
        print("CODEBLOCK para \(para.frame) window \(window)")
        if let dir = ProcessInfo.processInfo.environment["DESIGN_SHOTS_DIR"] {
            try? FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
            let suffix = ProcessInfo.processInfo.environment["DESIGN_SHOTS_SUFFIX"] ?? ""
            try? XCUIScreen.main.screenshot().pngRepresentation
                .write(to: URL(fileURLWithPath: dir).appendingPathComponent("codeblock-text\(suffix).png"))
        }
        XCTAssertLessThanOrEqual(para.frame.width, window.width, "the paragraph runs off as one line")
    }

    /// The button beside Copy wraps a block wider than the phone and back;
    /// a block that fits has none. With DESIGN_SHOTS_DIR set, screenshots.
    func testWrapButton() throws {
        let app = XCUIApplication()
        app.launchArguments = ["-AppleLanguages", "(zh-Hans)", "-AppleLocale", "zh_CN"]
        app.launchEnvironment = ["ALMA_DEV_SCREEN": "threads", "ALMA_DEV_NO_SAFE_MODE": "1",
                                 "ALMA_DEV_THREADS_OPEN": "c2", "ALMA_DEV_THREADS_CODE": "wide"]
        app.launch()
        let short = app.staticTexts["let retries = 3"]
        XCTAssertTrue(app.staticTexts.firstMatch.waitForExistence(timeout: 20))
        sleep(2)
        for _ in 0..<14 where !(short.exists && short.isHittable) { app.swipeDown(velocity: .slow); usleep(700_000) }
        XCTAssertTrue(short.isHittable, "the reply is not there")
        func shot(_ name: String) {
            guard let dir = ProcessInfo.processInfo.environment["DESIGN_SHOTS_DIR"] else { return }
            try? FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
            try? XCUIScreen.main.screenshot().pngRepresentation.write(to: URL(fileURLWithPath: dir).appendingPathComponent("codewrap-\(name).png"))
        }
        let buttons = app.buttons.matching(identifier: "codeWrap")
        XCTAssertTrue(buttons.firstMatch.waitForExistence(timeout: 5), "a wide block has no wrap button")
        shot("off")
        let code = app.staticTexts.matching(NSPredicate(format: "label CONTAINS 'func load('")).firstMatch
        let off = code.frame, y = buttons.firstMatch.frame.minY
        XCTAssertEqual(buttons.firstMatch.label, "自动换行")
        XCTAssertGreaterThan(y, short.frame.maxY, "the block that fits has a wrap button")
        buttons.firstMatch.tap()
        sleep(1)
        shot("on")
        print("CODEWRAP off \(off) on \(code.frame) buttons \(buttons.count)")
        XCTAssertEqual(buttons.firstMatch.label, "不换行")
        XCTAssertGreaterThan(code.frame.height, off.height * 1.5, "the lines are not wrapped")
        XCTAssertLessThanOrEqual(code.frame.maxX, app.windows.firstMatch.frame.maxX)
        XCTAssertGreaterThan(buttons.count, 1, "the long block has no wrap button")
        buttons.element(boundBy: 1).tap()
        sleep(1)
        shot("long")
        buttons.firstMatch.tap()
        sleep(1)
        XCTAssertEqual(code.frame.height, off.height, accuracy: 1, "the lines are still wrapped")
    }

    /// Code typed into a message reads as code in its bubble, fences and
    /// backticks gone, and a reply's short unlabeled fence shows its line
    /// (Discord: humorce). With DESIGN_SHOTS_DIR set, a screenshot.
    func testTypedCodeAndShortFence() throws {
        let app = XCUIApplication()
        app.launchArguments = ["-AppleLanguages", "(en)", "-AppleLocale", "en_US"]
        app.launchEnvironment = ["ALMA_DEV_SCREEN": "threads", "ALMA_DEV_NO_SAFE_MODE": "1",
                                 "ALMA_DEV_THREADS_OPEN": "c2", "ALMA_DEV_THREADS_CODE": "typed"]
        app.launch()
        let bubble = app.staticTexts.matching(NSPredicate(format: "label CONTAINS 'What is these?'")).firstMatch
        XCTAssertTrue(bubble.waitForExistence(timeout: 20), "the typed message is not there")
        for _ in 0..<6 where !app.staticTexts["The single backticks make inline code, like this: hello world!"].isHittable { app.swipeUp(); sleep(1) }
        sleep(2)
        print("TYPEDCODE bubble \(bubble.label.debugDescription)")
        if let dir = ProcessInfo.processInfo.environment["DESIGN_SHOTS_DIR"] {
            try? FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
            let suffix = ProcessInfo.processInfo.environment["DESIGN_SHOTS_SUFFIX"] ?? ""
            try? XCUIScreen.main.screenshot().pngRepresentation
                .write(to: URL(fileURLWithPath: dir).appendingPathComponent("typed-code\(suffix).png"))
        }
        XCTAssertFalse(bubble.label.contains("`"), "the bubble shows its backticks")
        // The fence is a block of its own, not lines of inline code in the words.
        XCTAssertTrue(app.staticTexts["hello world!"].exists, "the fence is not a block of its own")
    }

    /// Unlabeled fences with `<id>` in them, from Windows (CRLF) and a Mac,
    /// in your bubble and in a reply, show their lines (Discord: Taichi94).
    func testWindowsFenceShowsItsLines() throws {
        let app = XCUIApplication()
        app.launchArguments = ["-AppleLanguages", "(en)", "-AppleLocale", "en_US"]
        app.launchEnvironment = ["ALMA_DEV_SCREEN": "threads", "ALMA_DEV_NO_SAFE_MODE": "1",
                                 "ALMA_DEV_THREADS_OPEN": "c2", "ALMA_DEV_THREADS_CODE": "crlf"]
        app.launch()
        let lead = app.staticTexts.matching(NSPredicate(format: "label CONTAINS 'Sent from Windows'")).firstMatch
        XCTAssertTrue(lead.waitForExistence(timeout: 20), "the Windows message is not there")
        for _ in 0..<6 where !app.staticTexts.matching(NSPredicate(format: "label CONTAINS 'The reply, LF'")).firstMatch.isHittable { app.swipeUp(); sleep(1) }
        sleep(2)
        let texts = app.staticTexts.allElementsBoundByIndex.map { $0.label }.filter { $0.contains("<id>") || $0.contains("finished") || $0.contains("Sent from") || $0.contains("```") }
        print("CRLFCODE \(texts)")
        if let dir = ProcessInfo.processInfo.environment["DESIGN_SHOTS_DIR"] {
            try? FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
            let suffix = ProcessInfo.processInfo.environment["DESIGN_SHOTS_SUFFIX"] ?? ""
            try? XCUIScreen.main.screenshot().pngRepresentation
                .write(to: URL(fileURLWithPath: dir).appendingPathComponent("crlf-code\(suffix).png"))
        }
        for line in ["GET /api/threads/<id>\nDELETE /api/messages/<id>", "POST /api/threads/<id>/messages"] {
            XCTAssertTrue(app.staticTexts[line].exists, "your bubble's fence does not show \(line.debugDescription)")
        }
        XCTAssertFalse(texts.contains { $0.contains("```") }, "a fence line shows")
        // A reply from Windows that opens with a fence, and its table.
        for line in ["DELETE /api/runs/<id>", "finished"] {
            XCTAssertTrue(app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", line)).firstMatch.exists, "the reply does not show \(line.debugDescription)")
        }
    }
}
