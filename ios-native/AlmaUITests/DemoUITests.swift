import XCTest

/// The demo as someone without a computer meets it (App Review among them):
/// from the pairing page, through every page, and back out to pairing.
/// Nothing is stood in by launch environment, so this is the Release path.
/// With DESIGN_SHOTS_DIR (TEST_RUNNER_DESIGN_SHOTS_DIR) each page is also
/// written there as a PNG; DESIGN_SHOTS_LANG picks the language.
final class DemoUITests: XCTestCase {
    override func setUp() { continueAfterFailure = true }

    private var dir: String? { ProcessInfo.processInfo.environment["DESIGN_SHOTS_DIR"] }
    private var language: String { ProcessInfo.processInfo.environment["DESIGN_SHOTS_LANG"] ?? "en" }
    private var zh: Bool { language.hasPrefix("zh") }

    @MainActor private func shot(_ name: String) {
        guard let dir else { return }
        let png = XCUIScreen.main.screenshot().pngRepresentation
        try? FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
        try? png.write(to: URL(fileURLWithPath: dir).appendingPathComponent("\(name).png"))
    }

    @MainActor private func launch() -> XCUIApplication {
        let app = XCUIApplication()
        // The pages' times agree with the status bar's 9:41.
        if dir != nil { app.launchEnvironment["TZ"] = Self.zone(showing: 9 * 60 + 41) }
        app.launchArguments = ["-AppleLanguages", "(\(language))", "-AppleLocale", zh ? "zh_CN" : "en_US"]
        app.launch()
        return app
    }

    @MainActor func testWalk() {
        let app = launch()
        let demo = app.buttons["pairing.demo"]
        XCTAssertTrue(demo.waitForExistence(timeout: 30), "no way into the demo on the pairing page")
        shot("0-pairing")
        demo.tap()
        look("home")
        if wide(app) {
            step("alma") { app.buttons["Alma, your conversation"].firstMatch.tap() }
        }
        step("today") { app.buttons["Today"].firstMatch.tap() }
        step("routines") { app.buttons["Routines"].firstMatch.tap() }
        if !wide(app) {
            step("list") { app.buttons["Chats and search"].firstMatch.tap() }
        }
        step("chat") { app.staticTexts["Two days in Kyoto"].firstMatch.tap() }
        step("said") {
            let draft = app.textViews.firstMatch
            draft.tap()
            draft.typeText("Is this a real computer?")
            app.buttons["composerSend"].firstMatch.tap()
            XCTAssertTrue(app.descendants(matching: .any).matching(NSPredicate(format: "label CONTAINS 'the demo'")).firstMatch
                .waitForExistence(timeout: 20), "the demo's chat said nothing back")
        }
        back(app)
        step("agents") { self.agents(app) }
        step("ask") { app.staticTexts["Checkout"].firstMatch.tap() }
        back(app)
        step("approve") { app.staticTexts["Offline sync"].firstMatch.tap() }
        step("approved") { app.buttons.matching(NSPredicate(format: "label CONTAINS 'Yes'")).firstMatch.tap() }
        back(app)
        step("boards") { self.boards(app) }
        back(app)
        // On an iPad, Settings is over the chats' list.
        if wide(app) { step("chats") { app.buttons["Chats"].firstMatch.tap() } }
        step("settings") { app.buttons["threadsSettings"].firstMatch.tap() }
        step("leave") {
            let leave = app.buttons["settings.leaveDemo"].firstMatch
            for _ in 0..<5 where !(leave.exists && leave.isHittable) { app.swipeUp() }
            leave.tap()
        }
        XCTAssertTrue(app.buttons["pairing.demo"].waitForExistence(timeout: 15), "leaving didn't come back to pairing")
    }

    /// The App Store's pictures, five pages in the order they are shown.
    /// Skipped unless DESIGN_SHOTS_DIR says where to put them.
    @MainActor func testStoreShots() throws {
        try XCTSkipIf(dir == nil, "nowhere to write the pictures")
        let app = launch()
        let demo = app.buttons["pairing.demo"]
        XCTAssertTrue(demo.waitForExistence(timeout: 30))
        demo.tap()
        if wide(app) { app.buttons[t("Alma, your conversation", "Alma，你的对话")].firstMatch.tap() }
        store(app, "4-today") { app.buttons[self.t("Today", "今日")].firstMatch.tap() }
        if !wide(app) { app.buttons[t("Chats and search", "对话和搜索")].firstMatch.tap() }
        store(app, "3-chat") { app.staticTexts[self.t("Two days in Kyoto", "京都两日行程")].firstMatch.tap() }
        back(app)
        store(app, "1-agents") {
            self.agents(app)
            // Beside the list there is room for one of them.
            if self.wide(app) { app.buttons.matching(NSPredicate(format: "label CONTAINS 'storefront' AND label CONTAINS %@", self.t("Search", "搜索"))).firstMatch.tap() }
        }
        store(app, "2-approve") { app.staticTexts[self.t("Offline sync", "离线同步")].firstMatch.tap() }
        back(app)
        store(app, "5-boards") {
            self.boards(app)
            // An iPad has room for every column. A phone shows one: the one with the most to read.
            if self.wide(app) { app.buttons.matching(NSPredicate(format: "label BEGINSWITH %@", self.t("Hide", "隐藏"))).firstMatch.tap() } else { app.buttons.matching(NSPredicate(format: "label BEGINSWITH %@", self.t("Review", "待验收"))).firstMatch.tap() }
        }
    }

    /// An iPad's list beside its page, not one page at a time.
    @MainActor private func wide(_ app: XCUIApplication) -> Bool { app.windows.firstMatch.frame.width > 700 }

    @MainActor private func agents(_ app: XCUIApplication) {
        let button = wide(app) ? app.buttons[t("Agents", "Agent")].firstMatch : app.sideTab("herdr")
        XCTAssertTrue(button.waitForExistence(timeout: 10), "no way to the agents")
        button.tap()
        XCTAssertTrue(app.staticTexts[t("Offline sync", "离线同步")].firstMatch.waitForExistence(timeout: 10), "no agents listed")
    }

    @MainActor private func boards(_ app: XCUIApplication) {
        app.buttons["herdrMore"].firstMatch.tap()
        let item = app.buttons.matching(NSPredicate(format: "label BEGINSWITH %@", t("Boards", "看板"))).firstMatch
        XCTAssertTrue(item.waitForExistence(timeout: 10), "no way to the boards")
        item.tap()
    }

    private func t(_ en: String, _ chinese: String) -> String { zh ? chinese : en }

    @MainActor private func back(_ app: XCUIApplication) {
        if wide(app) { return }
        // The app's own button says Back; the system's has the last page's name.
        for b in [app.buttons[t("Back", "返回")].firstMatch, app.buttons["BackButton"].firstMatch] where b.exists && b.isHittable {
            b.tap()
            sleep(1)
            return
        }
    }

    /// Goes somewhere, waits for it to settle, and takes the picture.
    @MainActor private func store(_ app: XCUIApplication, _ name: String, _ go: () -> Void) {
        go()
        sleep(4)
        shot(name)
    }

    /// `alma://demo` typed where a pairing link goes.
    @MainActor func testLink() {
        let app = launch()
        XCTAssertTrue(app.buttons["pairing.demo"].waitForExistence(timeout: 30))
        app.buttons["Paste a pairing link"].firstMatch.tap()
        let field = app.alerts.textFields.firstMatch
        XCTAssertTrue(field.waitForExistence(timeout: 10))
        field.tap()
        field.typeText("alma://demo")
        app.alerts.buttons["Connect"].firstMatch.tap()
        XCTAssertTrue(app.staticTexts["Studio Mac"].firstMatch.waitForExistence(timeout: 15) || app.buttons["Chats and search"].firstMatch.exists,
                      "the link opened no demo")
        // Closed in the demo, the app opens on the pairing page.
        app.terminate()
        app.launch()
        XCTAssertTrue(app.buttons["pairing.demo"].waitForExistence(timeout: 30), "the demo outlived the app")
    }

    /// The zone whose clock now says `minute` of the day.
    private static func zone(showing minute: Int) -> String {
        let now = Int(Date.now.timeIntervalSince1970) / 60 % 1440
        var off = minute - now
        if off > 720 { off -= 1440 } else if off < -720 { off += 1440 }
        return String(format: "GMT%@%02d%02d", off < 0 ? "-" : "+", abs(off) / 60, abs(off) % 60)
    }

    @MainActor private func step(_ name: String, _ go: () -> Void) {
        XCTContext.runActivity(named: name) { _ in go() }
        look(name)
    }

    @MainActor private func look(_ name: String) {
        sleep(3)
        shot(name)
        print("TREE-\(name)\n" + XCUIApplication().debugDescription + "\nEND-\(name)")
    }
}
