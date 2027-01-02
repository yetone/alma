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

    private func toTheInbox(rows: Bool = true) {
        let home = app.buttons["Inbox"].firstMatch
        wait(home, "no way to the inbox")
        home.tap()
        guard rows else { return }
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

    /// A screenful over the question had pushed the answers off the page.
    func testALongAskHasItsAnswersInSight() throws {
        fixture("limit")
        launch()
        toTheInbox()
        let r = row("herdr:w1:p12")
        for _ in 0..<4 where !r.isHittable { app.swipeUp() }
        wait(r, "the long one is not in the list")
        r.tap()
        let last = option("Switch to usage credits")
        wait(last, "the answers are not there without a scroll")
        shot("inbox-long-ask")
        let about = any("leadAskAbout")
        wait(about, "what it is about is not there")
        XCTAssertLessThan(about.frame.height, app.frame.height * 0.34)
        XCTAssertLessThan(last.frame.maxY, app.frame.maxY)
        let stood = last.frame.minY
        about.swipeUp()
        shot("inbox-long-ask-scrolled")
        XCTAssertEqual(last.frame.minY, stood, accuracy: 1, "the answers went along")
        last.tap()
        let send = app.buttons["leadAskSubmit"]
        XCTAssertTrue(send.isHittable, "Send is not in sight")
        send.tap()
        let gone = expectation(for: NSPredicate { _, _ in !self.keys().contains("herdr:w1:p12") }, evaluatedWith: nil)
        wait(for: [gone], timeout: 10)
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

    func testABoardCardIsDealtWithHere() throws {
        fixture("work")
        launch()
        toTheInbox()
        shot("inbox-20-work")
        let r = row("herdr:w1:p9")
        XCTAssertTrue(r.label.contains("The export is in"), r.label)
        r.tap()
        wait(any("inboxPR"), "its pull request isn't there")
        let accept = app.buttons["inboxAccept"].firstMatch
        wait(accept, "nothing to accept it with")
        XCTAssertEqual(accept.label, "Accept")
        sleep(1)
        shot("inbox-21-card")
        let field = any("inboxSendBack")
        field.tap()
        field.typeText("Dark mode")
        XCTAssertEqual(accept.label, "Send Back")
        sleep(1)
        shot("inbox-22-back")
        accept.tap()
        // Its pull request is still to be seen to, and the next is on show.
        wait(any("inboxCardName"), "the card is still on show", gone: true)
        sleep(1)
        shot("inbox-23-next")
        XCTAssertTrue(keys().contains("herdr:w1:p9"))
        app.buttons["Back"].firstMatch.tap()
        wait(row("alma:mig"), "the list isn't back")
        // Looked at, it is below the news.
        app.swipeUp()
        let left = row("herdr:w1:p9")
        wait(left, "its row is gone")
        XCTAssertTrue(left.label.contains("Waits for review · #209"), left.label)
    }

    func testACardWithNoChatOpensOnItsBoard() throws {
        fixture("work")
        launch()
        toTheInbox()
        row("card:c2").tap()
        let open = app.buttons["inboxOpenChat"].firstMatch
        wait(open, "no way to its board")
        XCTAssertEqual(open.label, "Open Card")
        open.tap()
        wait(app.navigationBars["Review"].firstMatch, "the card didn't open")
        sleep(1)
        shot("inbox-24-board")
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

    /// What was read is under the list, folded: it can be read again there,
    /// and go back.
    func testWhatWasReadCanBeReadAgain() throws {
        fixture("past")
        launch()
        toTheInbox()
        let head = app.buttons["inboxPart-past"].firstMatch
        for _ in 0 ..< 4 where !(head.exists && head.isHittable) { app.swipeUp() }
        wait(head, "nothing says where what was read is")
        XCTAssertFalse(app.descendants(matching: .any)["inboxRow-alma:pa1"].exists, "it is folded")
        shot("inbox-14-read-folded")
        head.tap()
        let one = row("alma:pa1")
        for _ in 0 ..< 4 where !one.isHittable { app.swipeUp() }
        sleep(1)
        shot("inbox-15-read")
        one.tap()
        wait(app.buttons["inboxPutBack"].firstMatch, "no way back from the page")
        XCTAssertFalse(app.buttons["inboxDone"].exists)
        sleep(1)
        shot("inbox-16-read-page")
        app.buttons["inboxPutBack"].firstMatch.tap()
        wait(app.buttons["inboxDone"].firstMatch, "it didn't become one that waits")
        XCTAssertTrue(keys().contains("alma:pa1"))
        sleep(1)
        shot("inbox-17-put-back")
        app.buttons["Back"].firstMatch.tap()
        wait(row("alma:pa1"), "it isn't in the list")
        sleep(1)
        XCTAssertTrue(keys().contains("alma:pa1"), "leaving the page read it again")
        let web = row("herdr:w9:p3")
        for _ in 0 ..< 4 where !web.isHittable { app.swipeUp() }
        web.swipeLeft()
        let back = app.buttons["Put Back in Inbox"].firstMatch
        if back.waitForExistence(timeout: 2), back.isHittable { shot("inbox-18-swipe"); back.tap() }
        sleep(1)
        XCTAssertTrue(keys().contains("herdr:w9:p3"))
    }

    /// The daily reminder is picked in Settings, for a computer that has one.
    func testTheDailyReminderIsPicked() throws {
        launch()
        toTheInbox()
        let gear = app.buttons["Settings"].firstMatch
        wait(gear, "no way to the settings")
        gear.tap()
        let at = any("settings.inboxReminder")
        for _ in 0 ..< 8 where !(at.exists && at.isHittable) { app.swipeUp(velocity: .slow) }
        wait(at, "no reminder to set")
        shot("reminder-off")
        at.tap()
        let nine = app.buttons.matching(NSPredicate(format: "label MATCHES %@", "9:00.AM")).firstMatch
        wait(nine, "no times")
        shot("reminder-times")
        nine.tap()
        wait(nine, "the times stayed", gone: true)
        let saved = expectation(for: NSPredicate { [self] _, _ in
            (fixture("api/settings")["general"] as? [String: Any])?["inboxReminder"] as? String == "09:00"
        }, evaluatedWith: nil)
        wait(for: [saved], timeout: 12)
        shot("reminder-on")
    }

    /// The rows go under the title and the clock, and must not be read through
    /// them.
    func testRowsFadeUnderTheTop() throws {
        fixture("past")
        launch()
        toTheInbox()
        let head = app.buttons["inboxPart-past"].firstMatch
        for _ in 0 ..< 4 where !(head.exists && head.isHittable) { app.swipeUp() }
        wait(head, "nothing says where what was read is")
        head.tap()
        app.swipeUp()
        sleep(1)
        shot("inbox-30-scrolled")
    }

    func testAllDoneStillHasWhatWasRead() throws {
        fixture("past")
        fixture("clear")
        launch()
        toTheInbox(rows: false)
        wait(app.descendants(matching: .any)["inboxEmpty"].firstMatch, "nothing says it is all done")
        let head = app.buttons["inboxPart-past"].firstMatch
        wait(head, "what was read is out of reach")
        shot("inbox-19-all-done")
        head.tap()
        wait(row("alma:pa1"), "it doesn't open")
        sleep(1)
        shot("inbox-20-all-done-open")
    }
}
