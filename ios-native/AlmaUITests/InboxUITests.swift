import XCTest

/// The inbox under real taps, against scripts/inbox-fixture.mjs: from her
/// home to its tab, one card after another, the swipes and the way back.
/// TEST_RUNNER_INBOX_BASE=http://127.0.0.1:<port>; skipped without it.
final class InboxUITests: XCTestCase {
    private var app: XCUIApplication!
    private var base = ""
    /// The run's first launch installs the app, and the system may start it in
    /// the background before the test does: that one comes up without its
    /// arguments, so it is only for show.
    private nonisolated(unsafe) static var installed = false

    override func setUpWithError() throws {
        continueAfterFailure = false
        guard let b = ProcessInfo.processInfo.environment["INBOX_BASE"] else { throw XCTSkip("INBOX_BASE not set") }
        base = b
        fixture("reset")
    }

    private final class Said: @unchecked Sendable { var data: Data? }

    @discardableResult
    private func fixture(_ what: String) -> [String: Any] {
        let path = what.contains("api/") ? what : "fx/" + what
        let came = expectation(description: path)
        let said = Said()
        URLSession.shared.dataTask(with: URL(string: "\(base)/\(path)")!) { d, _, _ in
            said.data = d
            came.fulfill()
        }.resume()
        XCTAssertEqual(XCTWaiter.wait(for: [came], timeout: 10), .completed, "the fixture doesn't answer")
        return said.data.flatMap { try? JSONSerialization.jsonObject(with: $0) } as? [String: Any] ?? [:]
    }

    private func keys() -> [String] {
        (fixture("api/inbox")["items"] as? [[String: Any]] ?? []).compactMap { $0["key"] as? String }
    }

    private func shot(_ name: String) {
        let s = XCUIScreen.main.screenshot()
        let a = XCTAttachment(screenshot: s)
        a.name = name
        a.lifetime = .keepAlways
        add(a)
        guard let dir = ProcessInfo.processInfo.environment["DESIGN_SHOTS_DIR"] else { return }
        try? FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
        try? s.pngRepresentation.write(to: URL(fileURLWithPath: dir).appendingPathComponent("\(name).png"))
    }

    private func launch(_ env: [String: String] = [:], args: [String] = []) {
        app = XCUIApplication()
        app.launchArguments = ["-AppleLanguages", "(en)", "-AppleLocale", "en_US"] + args
        app.launchEnvironment = ["ALMA_DEV_NO_SAFE_MODE": "1", "ALMA_DEV_PAIR": "alma://connect?u=\(base)", "ALMA_DEV_CHRISTMAS": "1764600000"].merging(env) { $1 }
        if !Self.installed {
            Self.installed = true
            app.launch()
            app.terminate()
        }
        app.launch()
        let b = XCUIApplication(bundleIdentifier: "com.apple.springboard").alerts.buttons["Allow"].firstMatch
        if b.waitForExistence(timeout: 3) { b.tap() }
    }

    private var bar: XCUIElement { app.tabBars.firstMatch }
    private func tab(_ name: String) -> XCUIElement { bar.buttons[name].firstMatch }
    private func row(_ key: String) -> XCUIElement { app.buttons["inboxRow-\(key)"].firstMatch }
    private func any(_ id: String) -> XCUIElement { app.descendants(matching: .any).matching(identifier: id).firstMatch }
    private func option(_ says: String) -> XCUIElement { app.buttons.containing(NSPredicate(format: "label CONTAINS %@", says)).firstMatch }

    private func wait(_ e: XCUIElement, _ why: String, gone: Bool = false, line: UInt = #line) {
        let p = NSPredicate(format: gone ? "exists == false" : "exists == true AND hittable == true")
        let r = XCTWaiter.wait(for: [expectation(for: p, evaluatedWith: e)], timeout: 12)
        if r != .completed { shot("failed-\(line)") }
        XCTAssertEqual(r, .completed, why, line: line)
    }

    private func at(_ place: String, line: UInt = #line) {
        let e = app.staticTexts.containing(NSPredicate(format: "label CONTAINS %@", place)).firstMatch
        XCTAssertTrue(e.waitForExistence(timeout: 12), "the card isn't \(place)", line: line)
    }

    private func toTheInbox() {
        let home = app.buttons["Inbox"].firstMatch
        wait(home, "no way to the inbox")
        home.tap()
        wait(row("alma:mig"), "the inbox's rows didn't come")
    }

    private func isPhone() throws {
        try XCTSkipIf(app.windows.firstMatch.frame.width > 460, "a phone's tabs")
    }

    func testTheTabsAreUnderItsListOnly() throws {
        launch()
        try isPhone()
        wait(app.buttons["Inbox"].firstMatch, "no inbox button on her home")
        sleep(1)
        shot("inbox-0-home")
        toTheInbox()
        for t in ["Inbox", "Alma", "herdr"] { wait(tab(t), "no \(t) tab under the inbox") }
        XCTAssertTrue(tab("Inbox").isSelected)
        XCTAssertLessThan(tab("Inbox").frame.minX, tab("Alma").frame.minX, "the inbox isn't the first tab")
        sleep(1)
        shot("inbox-1-list")
        row("alma:mig").tap()
        wait(any("inboxCard"), "no card")
        wait(tab("Inbox"), "the tabs are over a card", gone: true)
        app.swipeRight(velocity: .fast)
        if any("inboxCard").exists { app.buttons["Back"].firstMatch.tap() }
        wait(tab("Inbox"), "the tabs didn't come back with the list")
        tab("Alma").tap()
        wait(tab("herdr"), "Alma's tab took the tabs away")
        XCTAssertFalse(row("alma:mig").isHittable, "still on the inbox")
        shot("inbox-2-alma")
        tab("herdr").tap()
        wait(app.buttons["herdrNewTab"].firstMatch, "herdr's list didn't come in")
        wait(tab("Inbox"), "herdr's tab took the tabs away")
        tab("Inbox").tap()
        wait(row("alma:mig"), "the inbox didn't come back")
        app.buttons["Back"].firstMatch.tap()
        wait(tab("Inbox"), "the tabs are over her conversation", gone: true)
    }

    func testOneCardAfterAnother() throws {
        launch()
        toTheInbox()
        row("alma:mig").tap()
        at("1 / 4")
        sleep(1)
        shot("inbox-3-card")
        let submit = app.buttons["leadAskSubmit"].firstMatch
        XCTAssertFalse(submit.exists && submit.isEnabled, "it can be sent with nothing picked")
        option("One release").tap()
        XCTAssertEqual(keys().first, "alma:mig", "a tap on an option sent it")
        sleep(1)
        shot("inbox-4-picked")
        wait(submit, "no way to send it")
        submit.tap()
        at("1 / 3")
        XCTAssertFalse(keys().contains("alma:mig"), "the answer didn't go")
        XCTAssertTrue(app.staticTexts.containing(NSPredicate(format: "label CONTAINS %@", "Fix the login redirect")).firstMatch.waitForExistence(timeout: 5))
        sleep(1)
        shot("inbox-5-screen")
        app.buttons["inboxSkip"].firstMatch.tap()
        at("2 / 3")
        sleep(1)
        shot("inbox-6-lead")
        // Its two threads ask one after the other, on the same card.
        option("Your second brain").tap()
        submit.tap()
        wait(option("Deny"), "the second ask didn't come up")
        XCTAssertTrue(keys().contains("alma:lead"))
        sleep(1)
        shot("inbox-7-approval")
        option("Deny").tap()
        at("/ 2")
        XCTAssertFalse(keys().contains("alma:lead"))
    }

    func testTheLastOneAnsweredGoesBackToTheList() throws {
        // What is folded under Earlier isn't gone through.
        for k in ["herdr:w1:p2", "alma:lead", "alma:bot", "herdr:w1:p3", "alma:doc", "alma:fail", "alma:brief"] { fixture("drop?k=\(k)") }
        launch()
        toTheInbox()
        row("alma:mig").tap()
        option("Drop it now").tap()
        app.buttons["leadAskSubmit"].firstMatch.tap()
        wait(any("inboxCard"), "the card stayed", gone: true)
        wait(tab("Inbox"), "not back on the list")
        XCTAssertFalse(row("alma:mig").exists)
        shot("inbox-8-answered")
    }

    func testAChatThatEndedWithoutAWordSaysSo() throws {
        fixture("quiet")
        launch()
        toTheInbox()
        let r = row("alma:quiet")
        wait(r, "the scheduled task's row isn't there")
        XCTAssertTrue(r.label.contains("Check the inventory") && !r.label.contains("Cron:"), r.label)
        XCTAssertTrue(r.label.contains("Alma · Routine"), r.label)
        r.tap()
        wait(any("inboxSilent"), "a blank card")
        shot("inbox-13-silent")
    }

    func testRepliesAreReadOneByOne() throws {
        launch()
        toTheInbox()
        row("herdr:w1:p3").tap()
        at("1 / 4")
        sleep(2)
        shot("inbox-9-reply")
        app.buttons["inboxDone"].firstMatch.tap()
        at("1 / 3")
        XCTAssertFalse(keys().contains("herdr:w1:p3"))
        sleep(1)
        shot("inbox-10-next")
        let undo = app.buttons["Undo"].firstMatch
        wait(undo, "no way back")
        undo.tap()
        sleep(1)
        XCTAssertTrue(keys().contains("herdr:w1:p3"), "Undo didn't bring it back")
    }

    func testSwipes() throws {
        launch()
        toTheInbox()
        let mig = row("alma:mig")
        mig.swipeLeft()
        let later = app.buttons["Later"].firstMatch
        if later.waitForExistence(timeout: 2), !app.buttons["In 1 Hour"].exists { later.tap() }
        let hour = app.buttons["In 1 Hour"].firstMatch
        wait(hour, "no times to choose from")
        sleep(1)
        shot("inbox-11-later")
        hour.tap()
        wait(app.buttons["Undo"].firstMatch, "nothing said it was put off")
        shot("inbox-12-put-off")
        let doc = row("alma:doc")
        doc.swipeRight()
        let done = app.buttons["Done"].firstMatch
        if done.waitForExistence(timeout: 2), done.isHittable { done.tap() }
        wait(doc, "a swipe to the right didn't finish it", gone: true)
        XCTAssertFalse(keys().contains("alma:doc"))
    }

    func testWhatIsDealtWithElsewhereLeaves() throws {
        launch()
        toTheInbox()
        fixture("add?t=Fresh")
        XCTAssertTrue(app.staticTexts["Fresh"].firstMatch.waitForExistence(timeout: 8) || app.buttons.containing(NSPredicate(format: "label CONTAINS 'Fresh'")).firstMatch.exists, "a new one didn't come by itself")
        row("alma:mig").tap()
        at("1 / 5")
        fixture("drop?k=alma:mig")
        XCTAssertTrue(app.staticTexts["No longer in the inbox"].firstMatch.waitForExistence(timeout: 8), "the card doesn't say it is gone")
        sleep(1)
        shot("inbox-13-elsewhere")
        app.buttons["inboxNext"].firstMatch.tap()
        at("1 / 4")
    }
}
