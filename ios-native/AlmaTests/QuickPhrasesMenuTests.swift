import XCTest
@testable import Alma

/// Quick phrases in an agent's chat: a submenu of the More menu, as the
/// microphone is where Send would be held.
final class QuickPhrasesMenuTests: XCTestCase {
    func testMenuOffersThePhrases() throws {
        XCTAssertNil(QuickPhrases.menuItem([], disabled: false) { _ in })
        var picked: String?
        let item = try XCTUnwrap(QuickPhrases.menuItem((1...10).map { "p\($0)" }, disabled: true) { picked = $0 })
        XCTAssertTrue(item.disabled)
        XCTAssertEqual(item.children?.map(\.title), (1...QuickPhrases.limit).map { "p\($0)" })
        item.children?[2].action()
        XCTAssertEqual(picked, "p3")
    }
}
