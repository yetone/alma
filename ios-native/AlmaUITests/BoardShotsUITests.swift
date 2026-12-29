import XCTest

/// Boards against a stand-in Mac that plays the Mac's rules
/// (ALMA_DEV_SCREEN=board, FakeBoardBackend): the board opens, a card is
/// added, moved into In progress, and lands in Review by itself when the
/// Mac broadcasts `board_changed`. Shots go to DESIGN_SHOTS_DIR when it is
/// set; BOARD_APPEARANCE=dark takes them dark.
final class BoardShotsUITests: XCTestCase {
    override func setUp() { continueAfterFailure = false }

    private var appearance: String { ProcessInfo.processInfo.environment["BOARD_APPEARANCE"] ?? "light" }

    private func shot(_ name: String) {
        guard let dir = ProcessInfo.processInfo.environment["DESIGN_SHOTS_DIR"] else { return }
        let png = XCUIScreen.main.screenshot().pngRepresentation
        try? FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
        try? png.write(to: URL(fileURLWithPath: dir).appendingPathComponent("\(name)-\(appearance).png"))
    }

    private func launch(_ env: [String: String] = [:]) -> XCUIApplication {
        let app = XCUIApplication()
        app.launchEnvironment = ["ALMA_DEV_SCREEN": "board", "ALMA_DEV_NO_SAFE_MODE": "1", "ALMA_DEV_BOARD_SETTLE": "8"].merging(env) { $1 }
        app.launchArguments = ["-AppleLanguages", "(en)", "-AppleLocale", "en_US", "-appearance", appearance]
        app.launch()
        return app
    }

    /// A card on the board by its title. A row is one button whose label
    /// starts with the title, so a bare title has no text of its own.
    private func card(_ app: XCUIApplication, _ title: String) -> XCUIElement {
        app.descendants(matching: .any).matching(NSPredicate(format: "label BEGINSWITH %@", title)).firstMatch
    }

    /// The phone's column bar: its chip for `column`. Missing on a wide page.
    private func chip(_ app: XCUIApplication, _ column: String) -> XCUIElement {
        app.buttons.matching(NSPredicate(format: "label BEGINSWITH %@", column)).firstMatch
    }

    private func show(_ app: XCUIApplication, _ column: String) {
        let c = chip(app, column)
        if c.exists, c.isHittable { c.tap(); usleep(400_000) }
    }

    @MainActor
    func testTodayCard() throws {
        let app = launch(["ALMA_DEV_BOARD_TODAY": "1"])
        let today = app.buttons["board.today"]
        XCTAssertTrue(today.waitForExistence(timeout: 20))
        today.tap()
        let more = app.buttons["today.more"]
        XCTAssertTrue(more.waitForExistence(timeout: 5))
        XCTAssertEqual(more.label, "+5 more")
        shot("board-today")
        app.buttons["today.open.today-1"].tap()
        let detail = app.descendants(matching: .any)["board.detail.today-1"].firstMatch
        let opened = detail.waitForExistence(timeout: 8)
        shot("board-today-detail")
        XCTAssertTrue(opened, "没有打开所点待办的详情")
        XCTAssertTrue(app.buttons["Mark as done"].exists)
        XCTAssertTrue(app.buttons["Run with agent"].exists)
        app.navigationBars.buttons["Done"].firstMatch.tap()
        XCTAssertTrue(detail.waitForNonExistence(timeout: 5))
        more.tap()
        XCTAssertTrue(app.buttons["today.open.today-7"].waitForExistence(timeout: 4))
        more.tap()
        app.buttons["today.done.today-0"].tap()
        XCTAssertTrue(app.buttons["today.open.today-0"].waitForNonExistence(timeout: 4))
        XCTAssertEqual(more.label, "+4 more")
        app.navigationBars.buttons["Add a to-do"].firstMatch.tap()
        let title = app.textFields["Title"].firstMatch
        XCTAssertTrue(title.waitForExistence(timeout: 4))
        XCTAssertFalse(app.buttons["Advanced"].exists)
        title.typeText("Manual task")
        app.navigationBars.buttons["Add"].firstMatch.tap()
        XCTAssertTrue(more.waitForExistence(timeout: 4))
        XCTAssertEqual(more.label, "+5 more")
    }

    func testBoardFlow() throws {
        let app = launch()
        XCTAssertTrue(card(app, "Add a dark variant of the app icon").waitForExistence(timeout: 30), "the board didn't open")
        sleep(1)
        shot("board")
        let phone = chip(app, "In progress").exists && !card(app, "Deflake the menu test").exists
        if phone {
            show(app, "In progress")
            XCTAssertTrue(card(app, "Deflake the menu test").waitForExistence(timeout: 5))
            shot("board-doing")
            show(app, "Review")
            shot("board-review-seeded")
            show(app, "To do")
        }

        // Add a card.
        app.buttons["Add Card"].firstMatch.tap()
        let title = app.textFields["Title"].firstMatch
        XCTAssertTrue(title.waitForExistence(timeout: 5), "no New Card sheet")
        title.typeText("Write the board docs")
        app.textViews["What to do"].firstMatch.exists ? app.textViews["What to do"].firstMatch.tap() : app.textFields["What to do"].firstMatch.tap()
        app.typeText("Columns, rules and the REST calls.")
        app.buttons["Advanced"].firstMatch.tap()
        sleep(1)
        shot("add-card")
        app.navigationBars.buttons["Add"].firstMatch.tap()
        let added = card(app, "Write the board docs")
        XCTAssertTrue(added.waitForExistence(timeout: 5), "the new card isn't on the board")
        sleep(1)
        shot("board-added")

        // Move it into In progress from its menu.
        added.press(forDuration: 1.2)
        let moveTo = app.buttons["Move to"].firstMatch
        XCTAssertTrue(moveTo.waitForExistence(timeout: 5), "the card's menu has no Move to")
        moveTo.tap()
        let doing = app.buttons["In progress"].firstMatch
        XCTAssertTrue(doing.waitForExistence(timeout: 5))
        doing.tap()
        if phone {
            show(app, "In progress")
            XCTAssertTrue(card(app, "Write the board docs").waitForExistence(timeout: 5), "not in In progress")
        }
        sleep(1)
        shot("board-moved")

        // The Mac's chat stops; board_changed brings the card into Review.
        if phone { show(app, "Review") }
        let reply = app.descendants(matching: .any).matching(NSPredicate(format: "label CONTAINS 'Done. The change is on a branch'")).firstMatch
        if !reply.waitForExistence(timeout: 20) {
            if phone { show(app, "Review") }
            XCTAssertTrue(reply.waitForExistence(timeout: 5), "board_changed didn't bring the card into Review")
        }
        sleep(1)
        shot("board-review")

        // Its page.
        card(app, "Write the board docs").tap()
        XCTAssertTrue(app.buttons["Send Back"].firstMatch.waitForExistence(timeout: 5), "no card page")
        sleep(1)
        shot("card-detail")
        app.buttons["Accept"].firstMatch.tap()
        sleep(1)
        if phone { show(app, "Done") }
        XCTAssertTrue(card(app, "Write the board docs").waitForExistence(timeout: 5), "not in Done")
        shot("board-accepted")

        // The board's settings, Advanced open.
        app.buttons["More"].firstMatch.tap()
        app.buttons["Board Settings"].firstMatch.tap()
        let advanced = app.buttons["Advanced"].firstMatch
        XCTAssertTrue(advanced.waitForExistence(timeout: 5), "no settings sheet")
        advanced.tap()
        sleep(1)
        shot("board-settings")
        app.buttons["Cancel"].firstMatch.tap()

        // The card waiting on you, from In progress.
        if phone { show(app, "In progress") }
        card(app, "Fix the iOS archive").tap()
        XCTAssertTrue(app.buttons["Answer in Chat"].firstMatch.waitForExistence(timeout: 5))
        sleep(1)
        shot("card-needs-you")
    }

    /// A card with files: a paperclip on the board, thumbnails and a file
    /// row on its page, a picture full screen, the PDF in the preview.
    func testCardFiles() throws {
        let app = launch()
        let row = card(app, "Add a dark variant of the app icon")
        XCTAssertTrue(row.waitForExistence(timeout: 30), "the board didn't open")
        XCTAssertTrue(row.label.contains("3 files"), "no file count on the card: \(row.label)")
        sleep(1)
        shot("board-files")
        row.tap()
        let thumb = app.buttons["home-screen-dark.png"].firstMatch
        XCTAssertTrue(thumb.waitForExistence(timeout: 5), "no thumbnails on the card's page")
        XCTAssertTrue(app.buttons["Icon Composer notes.pdf"].firstMatch.exists, "no PDF row")
        sleep(2)
        shot("card-files")
        thumb.tap()
        let counter = app.descendants(matching: .any).matching(NSPredicate(format: "label == 'Image 2 of 2'")).firstMatch
        XCTAssertTrue(counter.waitForExistence(timeout: 5), "the viewer didn't open on the second picture")
        sleep(2)
        shot("image-viewer")
        app.buttons["Close"].firstMatch.tap()
        XCTAssertTrue(thumb.waitForExistence(timeout: 5), "the viewer didn't close")
        app.buttons["Icon Composer notes.pdf"].firstMatch.tap()
        sleep(3)
        XCTAssertGreaterThanOrEqual(app.buttons.matching(identifier: "Done").count, 2, "the PDF didn't open")
        shot("file-preview")
    }

    /// A card's text and last reply are Markdown (X: @JonahFu): drawn on
    /// its page, never their `**`/`##` source; the pencil opens the source.
    func testCardMarkdown() throws {
        let app = launch()
        XCTAssertTrue(card(app, "Add a dark variant of the app icon").waitForExistence(timeout: 30), "the board didn't open")
        show(app, "Review")
        let row = card(app, "Group the settings by use")
        XCTAssertTrue(row.waitForExistence(timeout: 5), "no review card")
        XCTAssertFalse(row.label.contains("**"), "the row shows Markdown source: \(row.label)")
        row.tap()
        let heading = app.staticTexts["Why"].firstMatch
        XCTAssertTrue(heading.waitForExistence(timeout: 5), "the card's text isn't drawn as Markdown")
        let raw = app.staticTexts.matching(NSPredicate(format: "label CONTAINS '**' OR label BEGINSWITH '## ' OR label CONTAINS '](http'"))
        XCTAssertEqual(raw.count, 0, "Markdown source on the card's page: \(raw.allElementsBoundByIndex.map { $0.label })")
        sleep(2)
        shot("card-markdown")
        app.buttons["boardCardEdit"].firstMatch.tap()
        let field = app.descendants(matching: .any).matching(identifier: "boardCardSource").firstMatch
        let opened = field.waitForExistence(timeout: 5)
        shot("card-markdown-edit")
        XCTAssertTrue(opened, "the pencil didn't open the source")
        XCTAssertTrue((field.value as? String ?? "").hasPrefix("## Why"), "the field doesn't hold the source: \(field.value ?? "")")
    }

    func testNoBoards() throws {
        let app = launch(["ALMA_DEV_BOARD_EMPTY": "1"])
        XCTAssertTrue(app.staticTexts["No boards"].firstMatch.waitForExistence(timeout: 30))
        sleep(1)
        shot("boards-empty")
    }

    /// Sync from Agents (X: @Orz_C): the board's More menu brings every
    /// agent chat no card holds onto the board, a working one in In progress.
    func testSyncFromAgents() throws {
        let app = launch()
        XCTAssertTrue(card(app, "Add a dark variant of the app icon").waitForExistence(timeout: 30), "the board didn't open")
        sleep(1)
        app.buttons["More"].firstMatch.tap()
        let sync = app.buttons["Sync from Agents"].firstMatch
        XCTAssertTrue(sync.waitForExistence(timeout: 5), "no Sync from Agents in the board's menu")
        sleep(1)
        shot("board-more-menu")
        sync.tap()
        show(app, "In progress")
        XCTAssertTrue(card(app, "Index the docs for search").waitForExistence(timeout: 10), "the working chat didn't come onto the board")
        XCTAssertFalse(app.alerts.firstMatch.exists, "an error after a sync that worked")
        sleep(1)
        shot("board-synced")
        // Again: no chat gets a second card.
        let rows = app.descendants(matching: .any).matching(NSPredicate(format: "label BEGINSWITH 'Index the docs for search'"))
        let once = rows.count
        app.buttons["More"].firstMatch.tap()
        app.buttons["Sync from Agents"].firstMatch.tap()
        sleep(2)
        XCTAssertEqual(rows.count, once, "a chat got a second card")
    }

    /// The agents page's menu offers Boards once the Mac has them.
    func testMenuEntry() throws {
        let app = launch(["ALMA_DEV_BOARD_HOME": "1"])
        XCTAssertTrue(card(app, "Fix the iOS archive").waitForExistence(timeout: 30))
        sleep(1)
        app.buttons["More"].firstMatch.tap()
        let entry = app.buttons.matching(NSPredicate(format: "label BEGINSWITH 'Boards' AND identifier != 'agentsBoards'")).firstMatch
        XCTAssertTrue(entry.waitForExistence(timeout: 5), "no Boards in the menu")
        shot("agents-menu")
        entry.tap()
        XCTAssertTrue(card(app, "Add a dark variant of the app icon").waitForExistence(timeout: 10), "Boards didn't open the board")
    }

    /// The agents list itself offers Boards (X: @JonahFu): a small tile
    /// under the spaces while the Mac has boards, a row at the bottom while
    /// it has none yet.
    func testListEntry() throws {
        let app = launch(["ALMA_DEV_BOARD_HOME": "1"])
        XCTAssertTrue(card(app, "Fix the iOS archive").waitForExistence(timeout: 30))
        let row = app.buttons["agentsBoards"].firstMatch
        XCTAssertTrue(row.waitForExistence(timeout: 10), "no Boards on the agents list")
        sleep(1)
        shot("agents-boards-row")
        // The list reports a row's only button as the whole row, whose
        // middle is empty: the tap goes on the tile, as a finger's does.
        row.coordinate(withNormalizedOffset: CGVector(dx: 0, dy: 0.5)).withOffset(CGVector(dx: 60, dy: 0)).tap()
        XCTAssertTrue(card(app, "Add a dark variant of the app icon").waitForExistence(timeout: 10), "Boards didn't open the board")
    }

    func testListEntryWithNoBoardsYet() throws {
        let app = launch(["ALMA_DEV_BOARD_HOME": "1", "ALMA_DEV_BOARD_EMPTY": "1"])
        XCTAssertTrue(card(app, "Fix the iOS archive").waitForExistence(timeout: 30))
        let row = app.descendants(matching: .any)["agentsBoards"].firstMatch
        if !row.waitForExistence(timeout: 5) { app.swipeUp(); app.swipeUp() }
        XCTAssertTrue(row.waitForExistence(timeout: 10), "no Boards row at the list's bottom")
        sleep(1)
        shot("agents-boards-row-empty")
    }

    /// Boards sits right under the workspace bar, no further below it than
    /// the list's first header does without it, never a section's gap down.
    func testListEntrySitsUnderTheBar() throws {
        func gap(_ name: String, _ env: [String: String], to target: (XCUIApplication) -> XCUIElement) -> CGFloat {
            let app = launch(env)
            XCTAssertTrue(card(app, "Fix the iOS archive").waitForExistence(timeout: 30))
            let bar = app.buttons.matching(NSPredicate(format: "label BEGINSWITH 'website'")).firstMatch
            let below = target(app)
            XCTAssertTrue(bar.waitForExistence(timeout: 10) && below.waitForExistence(timeout: 10))
            sleep(1)
            shot(name)
            let g = below.frame.midY - bar.frame.maxY
            print("BOARDS_GAP \(env) bar=\(bar.frame) below=\(below.frame) gap=\(g)")
            app.terminate()
            return g
        }
        let header = gap("agents-no-boards-row", ["ALMA_DEV_BOARD_HOME": "1", "ALMA_DEV_BOARD_OLD": "1"]) {
            $0.descendants(matching: .any).matching(NSPredicate(format: "label BEGINSWITH 'Needs You'")).firstMatch
        }
        let row = gap("agents-boards-row-gap", ["ALMA_DEV_BOARD_HOME": "1"]) { $0.buttons["agentsBoards"].firstMatch }
        XCTAssertGreaterThan(row, 15, "Boards runs into the bar")
        XCTAssertLessThanOrEqual(row, header, "Boards' middle is \(row)pt under the bar, the first header's \(header)pt")
    }

    /// A Mac on an older Alma: no Boards in the menu, nor on the list.
    func testOldMacHasNoEntry() throws {
        let app = launch(["ALMA_DEV_BOARD_HOME": "1", "ALMA_DEV_BOARD_OLD": "1"])
        XCTAssertTrue(card(app, "Fix the iOS archive").waitForExistence(timeout: 30))
        sleep(2)
        XCTAssertFalse(app.descendants(matching: .any)["agentsBoards"].firstMatch.exists, "a Boards row from a Mac without boards")
        app.buttons["More"].firstMatch.tap()
        XCTAssertTrue(app.buttons.matching(NSPredicate(format: "label BEGINSWITH 'All Agents'")).firstMatch.waitForExistence(timeout: 5))
        XCTAssertFalse(app.buttons.matching(NSPredicate(format: "label BEGINSWITH 'Boards'")).firstMatch.exists, "Boards offered by a Mac without boards")
    }
}
