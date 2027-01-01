import XCTest
@testable import Alma

/// A computer's screen in its own window: what is held for the window is let
/// go of once, however the window ends (ScreenWindowBook), and what the page
/// does while its window is out of sight.
final class ScreenWindowBookTests: XCTestCase {
    func testAskedForUpAndClosed() {
        var book = ScreenWindowBook()
        book.ask("a")
        XCTAssertTrue(book.waits("a"))
        XCTAssertTrue(book.joined("a"))
        XCTAssertFalse(book.waits("a"))
        XCTAssertTrue(book.ended("a"))
        XCTAssertFalse(book.ended("a"), "let go of once")
        XCTAssertEqual(book, ScreenWindowBook())
    }

    /// The system brought a window back from an earlier run.
    func testAWindowNobodyAskedFor() {
        var book = ScreenWindowBook()
        XCTAssertFalse(book.joined("old"))
        XCTAssertFalse(book.ended("old"))
        XCTAssertEqual(book, ScreenWindowBook())
    }

    /// It never came, then came after all: nothing is held for it any more.
    func testComesAfterItWasGivenUp() {
        var book = ScreenWindowBook()
        book.ask("a")
        XCTAssertTrue(book.ended("a"))
        XCTAssertFalse(book.joined("a"))
        XCTAssertFalse(book.ended("a"))
    }

    /// Closed while out of sight the window stays, and the next screen takes
    /// it over: nothing of the first is left on it.
    func testUsedAgain() {
        var book = ScreenWindowBook()
        for _ in 0..<2 {
            book.ask("a")
            XCTAssertTrue(book.waits("a"))
            XCTAssertTrue(book.joined("a"))
            XCTAssertTrue(book.ended("a"))
        }
        XCTAssertEqual(book, ScreenWindowBook())
    }

    func testTwoComputers() {
        var book = ScreenWindowBook()
        book.ask("a")
        book.ask("b")
        XCTAssertTrue(book.joined("b"))
        XCTAssertTrue(book.ended("b"))
        XCTAssertTrue(book.waits("a"), "one computer's window does not end another's")
    }
}

@MainActor
final class ScreenWindowModelTests: XCTestCase {
    private let app = AppModel()

    private func bound() -> ScreenLiveModel {
        let live = ScreenLiveModel(app: app)
        live.debugReceive(["type": "status", "bound": true, "width": 1512, "height": 982])
        return live
    }

    func testOutOfSightHoldsTheSound() {
        let live = bound()
        XCTAssertTrue(live.debugSoundOn)
        live.noteWindow(seen: false)
        XCTAssertFalse(live.debugSoundOn)
        live.noteWindow(seen: false)
        live.noteWindow(seen: true)
        XCTAssertTrue(live.debugSoundOn)
    }

    func testGoingToAWindowPutsTheKeysAway() {
        let live = bound()
        live.toggleKeyboard()
        XCTAssertTrue(live.keyboardShown)
        live.restInput()
        XCTAssertFalse(live.keyboardShown)
        XCTAssertFalse(live.fullBarShown)
    }

    func testAWindowThatDidNotOpenIsSaid() {
        let live = bound()
        live.noteWindowFailed()
        XCTAssertTrue(live.windowFailed)
        XCTAssertTrue(live.fullBarShown, "the bar is where the word is")
    }

    /// Only an app with windows has one to offer.
    func testAPhoneHasNoWindows() throws {
        try XCTSkipIf(UIDevice.current.userInterfaceIdiom == .pad)
        XCTAssertFalse(ScreenWindow.supported)
        let live = bound()
        ScreenWindow.shared.open(live)
        XCTAssertFalse(ScreenWindow.shared.shows(live))
        XCTAssertEqual(live.debugHolders, 0)
    }
}
