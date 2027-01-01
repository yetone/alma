import XCTest

/// An agent's reply keeps the lines it was written in, as on the desktop, at
/// the phone's text size and a larger one.
@MainActor
final class AgentReplyLinesUITests: XCTestCase {
    private static let reply = "🔹 **Thinner text is normal.**\nmacOS draws the text.\n• **Monitor first:** brightness.\n• **kitty:** `0.6`\n• **iTerm2:** settings.\n\nBoth work • so pick one."

    func testLineStartsAtTwoTextSizes() throws {
        let file = "/tmp/alma-reply-lines-chat.json"
        let chat: [String: Any] = ["page": ["path": "/dev/lines.jsonl", "start": 0, "end": 20, "items": [
            ["id": "u1", "kind": "user", "time": "2026-12-24T08:00:00Z", "text": "Why is the text thinner?"],
            ["id": "a1", "kind": "assistant", "time": "2026-12-24T08:01:00Z", "text": Self.reply],
        ]], "session_id": "s-lines"]
        try JSONSerialization.data(withJSONObject: chat).write(to: URL(fileURLWithPath: file))
        for size in ["L", "XXL"] {
            let app = XCUIApplication()
            app.launchArguments = ["-AppleLanguages", "(en)", "-AppleLocale", "en_US", "-UIPreferredContentSizeCategoryName", "UICTContentSizeCategory\(size)"]
            app.launchEnvironment = ["ALMA_DEV_NO_SAFE_MODE": "1", "ALMA_DEV_SCREEN": "herdr", "ALMA_DEV_HERDR_OPEN": "p1", "ALMA_DEV_HERDR_CHAT_FILE": file]
            app.launch()
            let text = app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "Thinner text is normal.")).firstMatch
            XCTAssertTrue(text.waitForExistence(timeout: 20), "no reply at \(size)")
            sleep(1)
            let shot = XCTAttachment(screenshot: XCUIScreen.main.screenshot())
            shot.name = "agent-reply-lines-\(size)"
            shot.lifetime = .keepAlways
            add(shot)
            XCTAssertTrue(text.label.contains("normal.\nmacOS draws the text.\n• Monitor first: brightness.\n• kitty: 0.6\n• iTerm2: settings."), "\(size): \(text.label.debugDescription)")
            XCTAssertTrue(app.staticTexts["Both work • so pick one."].exists, "an inline bullet stays in its line at \(size)")
            app.terminate()
        }
    }
}
