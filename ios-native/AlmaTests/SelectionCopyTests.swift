import XCTest
@testable import Alma

/// Select Text copies just the passage selected (GitHub #1294, X: @heyiwei5):
/// the sheet had Copy All, Quote and Ask in Side Chat, and the system's Copy
/// waited behind them in the menu over the selection.
@MainActor
final class SelectionCopyTests: XCTestCase {
    func testAPassageIsCopiedLetterForLetter() {
        let shown = SelectableText.styled("First.\n\n```\nif x {\n    run()\n}\n```\n\nLast.").string
        let line = (shown as NSString).range(of: "    run()\n")
        XCTAssertNotEqual(line.location, NSNotFound)
        let picked = QuotedSelection(text: "run()", range: line)
        XCTAssertEqual(picked.exact(in: shown), "    run()\n", "a line of code keeps its indent")
        XCTAssertEqual(QuotedSelection(text: "run()").exact(in: shown), "run()")
        XCTAssertEqual(QuotedSelection(text: "gone", range: NSRange(location: 900, length: 4)).exact(in: shown), "gone")
    }

    func testTheSystemsCopyComesFirstInTheMenu() {
        let edit = UIMenu(title: "edit", identifier: .standardEdit, options: .displayInline, children: [])
        let look = UIMenu(title: "look", identifier: .lookup, options: .displayInline, children: [])
        let quote = UIAction(title: "Quote") { _ in }
        XCTAssertEqual(UIMenu.overSelection(own: [quote], system: [look, edit]).children.map(\.title), ["edit", "Quote", "look"])
        XCTAssertEqual(UIMenu.overSelection(own: [quote], system: [look]).children.map(\.title), ["Quote", "look"])
    }
}
