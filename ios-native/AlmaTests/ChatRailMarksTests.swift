import XCTest
@testable import Alma

/// An Alma chat's message rail, the thread held a page at a time: one mark
/// per message sent on the whole path, not only on the pages held.
final class ChatRailMarksTests: XCTestCase {
    private func marks(_ ids: [String]) -> [TurnRailMark] { ids.map { TurnRailMark(id: $0, text: "m \($0)") } }
    private func ids(_ m: [TurnRailMark]) -> [String] { m.map(\.id) }

    func testEveryMessageOnThePathThoughOnlyTheLastPageIsHeld() {
        let merged = TurnRailMark.merged(marks(["u4", "u5"]), all: marks(["u1", "u2", "u3", "u4", "u5"]))
        XCTAssertEqual(ids(merged), ["u1", "u2", "u3", "u4", "u5"])
    }

    func testOneTheListHasNotCaughtUpWithStaysWhereItIs() {
        XCTAssertEqual(ids(TurnRailMark.merged(marks(["u2", "u3", "u4"]), all: marks(["u1", "u2", "u3"]))), ["u1", "u2", "u3", "u4"])
        XCTAssertEqual(ids(TurnRailMark.merged(marks(["u2", "x", "u3"]), all: marks(["u1", "u2", "u3"]))), ["u1", "u2", "x", "u3"])
    }

    func testAListOfAnotherPathOrNoneLeavesTheHeldOnesAlone() {
        XCTAssertEqual(ids(TurnRailMark.merged(marks(["n1", "n2"]), all: marks(["o1", "o2"]))), ["n1", "n2"])
        XCTAssertEqual(ids(TurnRailMark.merged(marks(["n1", "n2"]), all: nil)), ["n1", "n2"])
        // Past the first held one, the held messages say what is there.
        XCTAssertEqual(ids(TurnRailMark.merged(marks(["u2", "u3"]), all: marks(["u1", "u2", "gone", "u3"]))), ["u1", "u2", "u3"])
    }

    /// A system note goes by its name, never by its tags; the computer's list
    /// cuts a long one off before its end.
    func testASystemNoteGoesByItsName() {
        let note = "<system-reminder>\nA background task you started has finished.\n</system-reminder>"
        func shown(_ t: String) -> String { TurnRailMark(id: "u1", text: t).text }
        for t in [note, String(note.prefix(30))] { XCTAssertEqual(shown(t), String(localized: "System note")) }
        XCTAssertEqual(shown("\(note)\n\nand now?"), "and now?")
    }
}
