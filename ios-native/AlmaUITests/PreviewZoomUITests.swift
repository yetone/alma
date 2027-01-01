import XCTest

/// A picture opened as a file (a tapped link, a file an agent sent) zooms on
/// its page: two fingers, a double tap; one finger moves it, a tap opens it
/// full screen. It had no zoom at all, and in a sheet of its own the tap did
/// nothing either (yetone, 2026-12-31). Shots go to DESIGN_SHOTS_DIR.
final class PreviewZoomUITests: XCTestCase {
    override func setUp() { continueAfterFailure = true }

    /// An upright iPad stands in for the iPhone Duo opened out.
    private var duo: Bool { UIDevice.current.userInterfaceIdiom == .pad }

    private func shot(_ name: String) {
        let env = ProcessInfo.processInfo.environment
        guard let dir = env["DESIGN_SHOTS_DIR"] else { return }
        try? FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
        try? XCUIScreen.main.screenshot().pngRepresentation
            .write(to: URL(fileURLWithPath: dir).appendingPathComponent("\(name)\(duo ? "-duo" : "").png"))
    }

    private func open(_ file: String) -> (XCUIApplication, XCUIElement) {
        let app = XCUIApplication()
        app.launchArguments = ["-AppleLanguages", "(en)", "-AppleLocale", "en_US"]
        app.launchEnvironment = ["ALMA_DEV_SCREEN": "threads", "ALMA_DEV_NO_SAFE_MODE": "1",
                                 "ALMA_DEV_THREADS_FILES": "1", "ALMA_DEV_FILE_LINK": file]
        if duo { app.launchEnvironment["ALMA_DEV_DUO"] = "1" }
        app.launch()
        let picture = app.descendants(matching: .any)["filePreview.picture"].firstMatch
        XCTAssertTrue(picture.waitForExistence(timeout: 60), "the picture did not open")
        sleep(1)
        return (app, picture)
    }

    func testPictureZoomsOnItsPage() throws {
        let (app, picture) = open("/Users/dev/wide.png")
        let page = app.scrollViews["filePreview.zoom"].firstMatch
        XCTAssertTrue(page.exists)
        let fitted = picture.frame
        print("PZOOM fitted \(fitted) page \(page.frame)")
        shot("1-fitted")

        picture.pinch(withScale: 3, velocity: 2)
        sleep(2)
        let pinched = picture.frame
        print("PZOOM pinched \(pinched)")
        shot("2-pinched")
        XCTAssertGreaterThan(pinched.width, fitted.width * 1.3, "two fingers don't zoom")

        // One finger moves it, setting off mostly downwards too, and the sheet stays.
        let mid = page.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.45))
        mid.press(forDuration: 0.05, thenDragTo: page.coordinate(withNormalizedOffset: CGVector(dx: 0.75, dy: 0.85)))
        sleep(1)
        print("PZOOM moved \(picture.frame)")
        shot("3-moved")
        XCTAssertGreaterThan(picture.frame.minX, pinched.minX + 20, "one finger doesn't move it")
        let foot = app.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.97))
        mid.press(forDuration: 0.05, thenDragTo: foot, withVelocity: .fast, thenHoldForDuration: 0)
        sleep(1)
        print("PZOOM pulled \(picture.frame)")
        XCTAssertTrue(app.buttons["Done"].exists, "moving a zoomed picture closed its sheet")

        // A double tap brings it back, and another one zooms where it was.
        mid.doubleTap()
        sleep(1)
        print("PZOOM back \(picture.frame)")
        XCTAssertEqual(picture.frame.width, fitted.width, accuracy: 2, "a double tap doesn't bring it back")
        XCTAssertEqual(picture.frame.midY, fitted.midY, accuracy: 2)
        shot("4-back")
        mid.doubleTap()
        sleep(1)
        XCTAssertGreaterThan(picture.frame.width, fitted.width * 1.8, "a double tap doesn't zoom")
        shot("5-double-tapped")
        mid.doubleTap()
        sleep(1)

        // A tap opens it full screen; its button closes that again.
        picture.tap()
        let full = app.descendants(matching: .any).matching(NSPredicate(format: "label == 'Close' OR label == 'Close image'")).firstMatch
        XCTAssertTrue(full.waitForExistence(timeout: 5), "a tap doesn't open it full screen")
        sleep(1)
        shot("6-full-screen")
        if full.exists { full.tap() }
        sleep(1)
        XCTAssertTrue(app.buttons["Done"].firstMatch.isHittable, "the page did not come back")

        // At rest a pull down still takes the sheet away.
        mid.press(forDuration: 0.05, thenDragTo: foot, withVelocity: .fast, thenHoldForDuration: 0)
        sleep(1)
        shot("7-pulled-down")
        XCTAssertFalse(picture.exists, "the sheet can't be pulled down any more")
    }

    func testMovingPictureZooms() throws {
        let (_, picture) = open("/Users/dev/moves.gif")
        let fitted = picture.frame
        shot("gif-1")
        picture.pinch(withScale: 3, velocity: 2)
        sleep(1)
        shot("gif-2-pinched")
        XCTAssertGreaterThan(picture.frame.width, fitted.width * 1.3)
        sleep(1)
        shot("gif-3-later")
    }
}
