// Thinking is drawn in pieces (ThinkingFlow): what is written stays as it is
// while more comes, however long the thought.

@testable import Alma
import SwiftUI
import XCTest

@MainActor
final class ThinkingFlowTests: XCTestCase {
    private static let paragraph = "先把要看的东西列出来：每一帧做了什么，哪一步随着文字变长而变慢。Then check the numbers, one at a time.\n\n"
    private static let long = String(repeating: paragraph, count: 140)

    func testPiecesHoldEveryWord() {
        for text in [Self.long, "one line", "a\n\nb\n", "\n\nopens with room", String(repeating: "no line end ", count: 300), "😀\n" + Self.long] {
            for size in [ThinkingPieces.size, ThinkingPieces.whole] {
                var whole = text
                while whole.hasSuffix("\n") { whole.removeLast() }
                let pieces = ThinkingPieces.cut(text, size: size)
                XCTAssertEqual(pieces.joined(separator: "\n"), whole)
                for p in pieces.dropLast() { XCTAssertGreaterThanOrEqual(p.utf16.count, size) }
            }
        }
        XCTAssertEqual(ThinkingPieces.cut(""), [])
        XCTAssertEqual(ThinkingPieces.cut("\n\n"), [])
    }

    /// A piece once closed is never another as the text grows.
    func testWrittenPiecesNeverChange() {
        var last: [String] = []
        for n in stride(from: 1, to: 4000, by: 7) {
            let pieces = ThinkingPieces.cut(String(Self.long.prefix(n)))
            XCTAssertGreaterThanOrEqual(pieces.count, last.count)
            XCTAssertEqual(Array(pieces.prefix(max(0, last.count - 1))), Array(last.dropLast()))
            last = pieces
        }
    }

    /// Only the piece being written is drawn by the flow, and no more than
    /// its own few lines are laid out when more of it comes.
    func testOnlyTheLastPieceIsStillDrawn() throws {
        let flow = ProseFlow(words: true)
        var now = 100.0, n = 6000
        func give(_ streaming: Bool) { flow.set(String(Self.long.prefix(n)), streaming: streaming, whole: true, native: true, typeSize: .large, now: now) }
        give(true)
        XCTAssertEqual(flow.rows.count, ThinkingPieces.cut(String(Self.long.prefix(n))).count, "what was there stands at once")
        while n < 10000 {
            n += 23
            now += 0.1
            give(true)
            for _ in 0..<6 { now += 1.0 / 60; flow.tick(1.0 / 60, now: now) }
            let live = flow.rows.compactMap(\.prose)
            XCTAssertLessThanOrEqual(live.count, 2, "the one being written, and one whose last words come up")
            for l in live { XCTAssertLessThan(l.doc.units, ThinkingPieces.size + 200) }
        }
        give(false)
        for _ in 0..<120 { now += 1.0 / 60; flow.tick(1.0 / 60, now: now) }
        XCTAssertTrue(flow.settled)
        XCTAssertEqual(flow.rows.map(\.shown.text), ThinkingPieces.cut(String(Self.long.prefix(n))))
        XCTAssertTrue(flow.rows.allSatisfy { $0.prose == nil && $0.tail == 0 })
    }

    // MARK: out of sight

    /// What a reader would see of it.
    private func shown(_ flow: ProseFlow) -> String {
        flow.rows.map { row in
            guard let live = row.prose else { return row.shown.text }
            return String(decoding: Array(live.doc.string.utf16).prefix(Int(live.ink.front.rounded(.up))), as: UTF16.self)
        }.joined(separator: "\n")
    }

    /// Under the window the text is put down whole once a second and nothing
    /// moves in between. To a reader who comes back it flows on, and it ends
    /// the same.
    func testUnderTheWindowItRests() {
        for endsBelow in [true, false] {
            let flow = ProseFlow(words: true)
            var below = false, now = 100.0, n = 1000, frame = 0, streaming = true
            flow.below = { below }
            /// Plays `seconds` and counts how often what shows was another.
            func play(_ seconds: Double) -> Int {
                var changes = 0, last = shown(flow)
                for _ in 0..<Int(seconds * 60) {
                    frame += 1
                    now += 1.0 / 60
                    if streaming, frame % 6 == 0 {
                        n += 20
                        flow.set(String(Self.long.prefix(n)), streaming: true, whole: true, native: true, typeSize: .large, now: now)
                    }
                    if !flow.resting, !flow.rest(now) { flow.tick(1.0 / 60, now: now) }
                    if flow.resting, frame % 6 == 3 { flow.beat(now) }
                    let s = shown(flow)
                    if s != last {
                        changes += 1
                        XCTAssertTrue(s.hasPrefix(last), "what is out stays out")
                        last = s
                    }
                }
                return changes
            }
            func given() -> String { ThinkingPieces.cut(String(Self.long.prefix(n))).joined(separator: "\n") }

            flow.set(String(Self.long.prefix(n)), streaming: true, whole: true, native: true, typeSize: .large, now: now)
            XCTAssertGreaterThan(play(2), 60, "in sight it moves at every frame")
            XCTAssertFalse(flow.resting)
            below = true
            // It looks where it is ten times a second.
            _ = play(0.2)
            XCTAssertTrue(flow.resting)
            XCTAssertLessThanOrEqual(play(5), 5)
            XCTAssertTrue(flow.resting)
            XCTAssertGreaterThan(shown(flow).count, given().count - 250, "a second behind at most")
            if endsBelow {
                streaming = false
                flow.set(String(Self.long.prefix(n)), streaming: false, whole: true, native: true, typeSize: .large, now: now)
                XCTAssertTrue(flow.settled, "the end is not waited for")
            } else {
                below = false
                XCTAssertGreaterThan(play(1), 30)
                XCTAssertFalse(flow.resting)
                XCTAssertGreaterThan(shown(flow).count, given().count - 60)
                streaming = false
                flow.set(String(Self.long.prefix(n)), streaming: false, whole: true, native: true, typeSize: .large, now: now)
                _ = play(2)
                XCTAssertTrue(flow.settled)
            }
            XCTAssertEqual(shown(flow), given())
        }
    }

    @Observable final class Thought { var text = ""; var streaming = true }
    private struct Page: View {
        let thought: Thought
        var body: some View {
            FlowingThinking(text: thought.text, streaming: thought.streaming).frame(maxWidth: .infinity, alignment: .leading).padding(.horizontal, 16)
        }
    }

    /// The same in a page that scrolls: the flow finds out by itself where it
    /// is, both ways.
    func testItRestsInAPageScrolledAway() async throws {
        try XCTSkipUnless(ProseFlow.enabled)
        let scene = try XCTUnwrap(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
        let window = UIWindow(windowScene: scene), scroll = UIScrollView(), thought = Thought()
        var n = 1500
        thought.text = String(Self.long.prefix(n))
        let host = UIHostingController(rootView: Page(thought: thought))
        let root = UIViewController()
        window.rootViewController = root
        window.isHidden = false
        defer { window.isHidden = true }
        scroll.frame = window.bounds
        root.view.addSubview(scroll)
        root.addChild(host)
        scroll.addSubview(host.view)
        // The thought starts two windows down.
        let top = window.bounds.height * 2
        func fit() {
            let h = host.sizeThatFits(in: CGSize(width: window.bounds.width, height: .greatestFiniteMagnitude)).height
            host.view.frame = CGRect(x: 0, y: top, width: window.bounds.width, height: h)
            scroll.contentSize = CGSize(width: window.bounds.width, height: top + h)
        }
        func live() -> ProseUIView? {
            var all: [ProseUIView] = [], left: [UIView] = [host.view]
            while let v = left.popLast() { if let p = v as? ProseUIView { all.append(p) }; left += v.subviews }
            return all.max { $0.convert($0.bounds, to: nil).maxY < $1.convert($1.bounds, to: nil).maxY }
        }
        /// Writes on for `seconds`; how many texts the live piece had.
        func write(_ seconds: Double) async throws -> Int {
            var texts = 0, last: String?
            let end = CACurrentMediaTime() + seconds
            while CACurrentMediaTime() < end {
                n += 12
                thought.text = String(Self.long.prefix(n))
                try await Task.sleep(for: .milliseconds(60))
                fit()
                let now = live()?.layout?.doc.string
                if now != last { texts += 1; last = now }
            }
            return texts
        }
        fit()
        scroll.contentOffset.y = scroll.contentSize.height - window.bounds.height
        let seen = try await write(3)
        scroll.contentOffset.y = 0
        _ = try await write(0.5)
        let away = try await write(3)
        XCTAssertGreaterThan(seen, 10)
        XCTAssertLessThanOrEqual(away, 5, "in sight it had \(seen)")
        scroll.contentOffset.y = scroll.contentSize.height - window.bounds.height
        let back = try await write(3)
        XCTAssertGreaterThan(back, 10)
        // Nothing more comes, and what there is shows whole.
        for _ in 0..<40 where live()?.layout?.doc.string != ThinkingPieces.cut(thought.text).last { try await Task.sleep(for: .milliseconds(50)) }
        XCTAssertEqual(live()?.layout?.doc.string, ThinkingPieces.cut(thought.text).last)
    }

    /// A thought that stands is one Text, so a long press copies all of it,
    /// unless it is taller than one layer can be.
    func testAStandingThoughtIsWhole() {
        XCTAssertEqual(ThinkingPieces.cut(String(Self.long.prefix(2900)), size: ThinkingPieces.whole).count, 1)
        XCTAssertGreaterThan(ThinkingPieces.cut(Self.long, size: ThinkingPieces.whole).count, 1)
    }
}
