import XCTest
@testable import Alma

/// Select Text opens at the paragraph that was held, already selected
/// (X: @heyiwei5): which paragraph a finger was on, and where it is in the
/// page that shows the whole message.
@MainActor
final class HeldPassageTests: XCTestCase {
    private func picked(_ passage: String, of message: String) -> String? {
        let shown = SelectableText.styled(message).string
        return HeldPassage.range(of: passage, in: shown).map { (shown as NSString).substring(with: $0) }
    }

    func testAParagraphIsFoundInThePage() {
        let message = "# Plan\n\nFirst **bold** part,\nwrapped in the source.\n\n- one\n- two things\n\n第二段，中文。"
        XCTAssertEqual(picked("Plan", of: message), "Plan")
        XCTAssertEqual(picked("two things", of: message), "two things")
        XCTAssertEqual(picked("第二段，中文。", of: message), "第二段，中文。")
        let wrapped = picked("First bold part, wrapped in the source.", of: message)
        XCTAssertEqual(wrapped?.split(whereSeparator: \.isWhitespace).joined(separator: " "), "First bold part, wrapped in the source.")
        XCTAssertNil(picked("not there", of: message))
        XCTAssertNil(picked("  \n", of: message), "no letters, nothing to select")
    }

    func testATableIsFoundWhole() {
        let table = "| Name | Size |\n| --- | --- |\n| **apple** | `12` |\n| pear | 34 |"
        let shown = SelectableText.styled("Before.\n\n\(table)\n\nAfter.").string
        let seen = HeldPassage.Seen(frame: CGRect(x: 0, y: 0, width: 300, height: 120), text: table, cut: .table)
        let found = HeldPassage.range(of: HeldPassage.passage(of: seen, at: CGPoint(x: 20, y: 60)), in: shown)
            .map { (shown as NSString).substring(with: $0) }
        XCTAssertEqual(found, SelectableText.styled(table).string)
    }

    func testAParagraphOfItsOwnComesBeforeTheSameWordsInAnother() {
        let shown = "Run it again, then stop.\nRun it\n• Run it again"
        XCTAssertEqual(HeldPassage.range(of: "Run it", in: shown), (shown as NSString).range(of: "Run it\n").with(length: 6))
        XCTAssertEqual(HeldPassage.range(of: "then stop.", in: shown), (shown as NSString).range(of: "then stop."))
    }

    func testEmojiAndIconsKeepTheirPlaces() {
        let shown = "\u{FFFC} done 👩‍💻 ok\nnext"
        XCTAssertEqual(HeldPassage.range(of: "done 👩‍💻 ok", in: shown).map { (shown as NSString).substring(with: $0) }, "done 👩‍💻 ok")
    }

    func testTheParagraphUnderTheFinger() {
        let seen: [HeldPassage.Seen] = [
            .init(frame: CGRect(x: 16, y: 100, width: 300, height: 60), text: "above", cut: .whole),
            .init(frame: CGRect(x: 16, y: 170, width: 300, height: 200), text: "a block", cut: .whole),
            .init(frame: CGRect(x: 16, y: 180, width: 300, height: 40), text: "inside it", cut: .whole),
        ]
        XCTAssertEqual(HeldPassage.nearest(seen, to: CGPoint(x: 90, y: 120)).first, "above")
        XCTAssertEqual(HeldPassage.nearest(seen, to: CGPoint(x: 90, y: 200)).first, "inside it")
        XCTAssertEqual(HeldPassage.nearest(seen, to: CGPoint(x: 90, y: 300)).first, "a block")
        XCTAssertEqual(HeldPassage.nearest(seen, to: CGPoint(x: 90, y: 163)).first, "above", "a gap belongs to the nearer one")
        XCTAssertEqual(HeldPassage.nearest(seen, to: CGPoint(x: 90, y: 600)), [], "nothing was held")
    }

    func testALineOfWhatYouWrote() {
        let frame = CGRect(x: 60, y: 400, width: 280, height: 120)
        let mine = HeldPassage.Seen(frame: frame, text: "first line\nsecond line\n\nlast line", cut: .lines)
        XCTAssertEqual(HeldPassage.passage(of: mine, at: CGPoint(x: 80, y: 404)), "first line")
        XCTAssertEqual(HeldPassage.passage(of: mine, at: CGPoint(x: 80, y: 400 + UIFont.almaBody.lineHeight * 1.5)), "second line")
        XCTAssertEqual(HeldPassage.passage(of: mine, at: CGPoint(x: 80, y: 519)), "last line")
        let one = HeldPassage.Seen(frame: frame, text: "only this", cut: .lines)
        XCTAssertEqual(HeldPassage.passage(of: one, at: CGPoint(x: 80, y: 500)), "only this")
    }

    func testNobodyIsAskedWithoutAHold() {
        var opened = false
        HeldPassage.shared.find { opened = true }
        XCTAssertTrue(opened, "the page opens at once")
        XCTAssertNil(HeldPassage.shared.asking)
        XCTAssertNil(HeldPassage.shared.take(in: "anything"))
    }
}

private extension NSRange {
    func with(length: Int) -> NSRange { NSRange(location: location, length: length) }
}
