import XCTest

/// A reply that sent a video and a PDF (`alma send video|file`: file parts
/// whose url is the Mac's gallery cache) shows both. The reply used to drop
/// every file part that wasn't a picture, so the video never showed on the
/// phone at all (yetone, 2026-12-21). A tap plays the video full screen,
/// on a page of its own (Discord: TheSiren); the PDF opens in the file preview. With DESIGN_SHOTS_DIR set,
/// screenshots go there.
final class ChatFilePartsUITests: XCTestCase {
    override func setUp() { continueAfterFailure = false }

    func testReplyShowsVideoAndFile() throws {
        let app = XCUIApplication()
        app.launchArguments = ["-AppleLanguages", "(en)", "-AppleLocale", "en_US"]
        app.launchEnvironment = ["ALMA_DEV_SCREEN": "threads", "ALMA_DEV_NO_SAFE_MODE": "1",
                                 "ALMA_DEV_THREADS_OPEN": "c2", "ALMA_DEV_THREADS_FILES": "1"]
        app.launch()

        let video = app.buttons["chat.video"]
        let lead = app.staticTexts.matching(NSPredicate(format: "label CONTAINS 'Here is the clip'")).firstMatch
        _ = lead.waitForExistence(timeout: 20)
        for _ in 0..<6 where !video.exists || !video.isHittable { app.swipeUp(); sleep(1) }
        if !video.exists {
            shot("chat-file-parts-missing")
            print("FILEPARTS tree \(app.debugDescription)")
        }
        XCTAssertTrue(video.waitForExistence(timeout: 5), "the reply's video is not there")
        XCTAssertTrue(video.isHittable, "the video card can't be tapped")
        XCTAssertEqual(video.label, "dev-clip.mp4")
        let file = app.buttons["chat.file"]
        XCTAssertTrue(file.exists, "the reply's PDF is not there")
        XCTAssertTrue(file.label.contains("dev-report.pdf"), "the file card is \(file.label.debugDescription)")
        shot("chat-file-parts")

        // A tap brings the clip over and plays it full screen.
        video.tap()
        let player = app.descendants(matching: .any)["chat.video.fullscreen"]
        XCTAssertTrue(player.waitForExistence(timeout: 20), "no full-screen player after the tap")
        sleep(1)
        shot("chat-file-parts-playing")
        // Its own close button takes it away, back to the chat.
        let close = app.buttons.matching(NSPredicate(format: "label IN {'Close', 'Done', 'Close video'}")).firstMatch
        if close.waitForExistence(timeout: 3) { close.tap() } else { app.swipeDown(velocity: .fast) }
        XCTAssertTrue(video.waitForExistence(timeout: 10), "the chat did not come back")

        // The PDF opens in the file preview.
        file.tap()
        XCTAssertTrue(app.navigationBars["dev-report.pdf"].waitForExistence(timeout: 20), "the PDF did not open")
        shot("chat-file-parts-pdf")
    }

    /// Long-pressing a chat attachment (file or video) opens its own "Save to
    /// Files" context menu without triggering the enclosing message row's menu,
    /// and choosing "Save to Files" brings up iOS's native Files exporter.
    func testLongPressAttachmentShowsSaveToFilesWithoutParentMenu() throws {
        let app = XCUIApplication()
        app.launchArguments = ["-AppleLanguages", "(en)", "-AppleLocale", "en_US"]
        app.launchEnvironment = ["ALMA_DEV_SCREEN": "threads", "ALMA_DEV_NO_SAFE_MODE": "1",
                                 "ALMA_DEV_THREADS_OPEN": "c2", "ALMA_DEV_THREADS_FILES": "1"]
        app.launch()

        let video = app.buttons["chat.video"]
        let file = app.buttons["chat.file"]
        let lead = app.staticTexts.matching(NSPredicate(format: "label CONTAINS 'Here is the clip'")).firstMatch
        _ = lead.waitForExistence(timeout: 20)
        for _ in 0..<6 where !file.exists || !file.isHittable { app.swipeUp(); sleep(1) }
        XCTAssertTrue(file.waitForExistence(timeout: 5), "the reply's PDF is not there")
        XCTAssertTrue(video.waitForExistence(timeout: 5), "the reply's video is not there")

        // 1. Long press the video card: only Save to Files, no parent message menu.
        // Note: code blocks above in the thread have their own inline "Copy" button,
        // so check parent-menu-exclusive items ("Select Text", "Retry", "Branch").
        video.press(forDuration: 1.2)
        let saveVideo = app.buttons["Save to Files"]
        XCTAssertTrue(saveVideo.waitForExistence(timeout: 5), "video long-press did not show Save to Files")
        XCTAssertFalse(app.buttons["Select Text"].exists, "video long-press leaked parent message menu (Select Text)")
        XCTAssertFalse(app.buttons["Retry"].exists, "video long-press leaked parent message menu (Retry)")
        XCTAssertFalse(app.buttons["Branch"].exists, "video long-press leaked parent message menu (Branch)")
        // Dismiss context menu cleanly before testing the file card.
        app.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.12)).tap()
        XCTAssertTrue(saveVideo.waitForNonExistence(timeout: 5), "video context menu did not dismiss")

        // 2. Long press the PDF card: only Save to Files, no parent message menu.
        file.press(forDuration: 1.2)
        let saveFile = app.buttons["Save to Files"]
        XCTAssertTrue(saveFile.waitForExistence(timeout: 5), "file long-press did not show Save to Files")
        XCTAssertFalse(app.buttons["Select Text"].exists, "file long-press leaked parent message menu (Select Text)")
        XCTAssertFalse(app.buttons["Retry"].exists, "file long-press leaked parent message menu (Retry)")
        XCTAssertFalse(app.buttons["Branch"].exists, "file long-press leaked parent message menu (Branch)")
        shot("chat-file-parts-save-menu")

        // 3. Tapping Save to Files downloads and presents iOS's native Files exporter.
        saveFile.tap()
        let exporterSave = app.buttons["Save"]
        let exporterCancel = app.buttons["Cancel"]
        let exporterAppeared = exporterSave.waitForExistence(timeout: 15) || exporterCancel.waitForExistence(timeout: 3)
        XCTAssertTrue(exporterAppeared, "native Files exporter did not appear after tapping Save to Files")
        shot("chat-file-parts-exporter")

        // 4. Dismissing/cancelling the exporter returns cleanly to chat with no error alert.
        if exporterCancel.exists && exporterCancel.isHittable {
            exporterCancel.tap()
        } else {
            // iOS 26 Files exporter sheet dismisses by pulling down from its header.
            let start = app.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.14))
            let end = app.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.85))
            start.press(forDuration: 0.05, thenDragTo: end)
        }
        XCTAssertTrue(file.waitForExistence(timeout: 10), "chat did not return after cancelling exporter")
        XCTAssertFalse(app.alerts["Couldn't save"].exists, "cancelling exporter must not show Couldn't save alert")
    }

    private func shot(_ name: String) {
        guard let dir = ProcessInfo.processInfo.environment["DESIGN_SHOTS_DIR"] else { return }
        try? FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
        let suffix = ProcessInfo.processInfo.environment["DESIGN_SHOTS_SUFFIX"] ?? ""
        try? XCUIScreen.main.screenshot().pngRepresentation
            .write(to: URL(fileURLWithPath: dir).appendingPathComponent("\(name)\(suffix).png"))
    }
}
