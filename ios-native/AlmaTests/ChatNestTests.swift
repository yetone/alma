import SwiftUI
import UIKit
import XCTest
@testable import Alma

/// The hairlines between a chat and those filed under it: which of them each
/// row draws, for the rows the list really shows.
final class ChatNestTests: XCTestCase {
    typealias Row = ThreadGrouping.GroupedRow

    private func thread(_ id: String, lead: String? = nil, group: String? = nil) -> ChatThread {
        var meta: [String: JSONValue] = [:]
        if let lead { meta["leadParentId"] = .string(lead) }
        if let group { meta["threadGroup"] = .object(["id": .string(group), "name": .string("G " + group)]) }
        return ChatThread(.object(["id": .string(id), "metadata": .object(meta)]))!
    }

    /// Chats by depth, in the list's order.
    private func rows(_ depths: [Int], indent: Int = 0) -> [Row] {
        depths.enumerated().map { .thread(.init(thread: thread("t\($0.offset)"), depth: $0.element), indent: indent) }
    }

    /// One row's lines as they look: a column per step, then ╷ when its own
    /// chats hang under it.
    private func draw(_ n: ChatNest) -> String {
        var out = ""
        for d in 1..<max(n.depth + 1, 1) where n.depth > 0 {
            if d == n.depth { out += n.last ? "└" : "├" } else { out += n.through.contains(d) ? "│" : " " }
        }
        return out + (n.opens ? "╷" : "·")
    }

    private func draw(_ depths: [Int]) -> [String] { ChatNest.of(rows(depths)).map(draw) }

    private func draw(_ rows: [Row]) -> [String] {
        zip(rows, ChatNest.of(rows)).map { r, n in
            switch r {
            case let .header(g, _, _): "[\(g.id)]"
            case let .thread(t, indent): (indent > 0 ? ">" : "") + draw(n) + t.id
            }
        }
    }

    private func nested(_ list: [ChatThread]) -> [ThreadGrouping.NestedThread] { ThreadGrouping.nested(list) }

    func testFlatListDrawsNothing() {
        XCTAssertEqual(draw([0, 0, 0]), ["·", "·", "·"])
        XCTAssertFalse(ChatNest.of(rows([0, 0])).contains(where: \.draws))
        XCTAssertEqual(draw([Int]()), [])
    }

    func testOneChild() {
        XCTAssertEqual(draw([0, 1, 0]), ["╷", "└·", "·"])
        XCTAssertEqual(draw([0, 1]), ["╷", "└·"], "the last row of the list too")
    }

    func testSeveralChildren() {
        XCTAssertEqual(draw([0, 1, 1, 1, 0]), ["╷", "├·", "├·", "└·", "·"])
        XCTAssertEqual(draw([0, 1, 0, 1, 1]), ["╷", "└·", "╷", "├·", "└·"], "each chat has its own")
    }

    func testOuterLineRunsPastDeeperRows() {
        // The one at step 1 has a brother below: its line goes on beside
        // everything that hangs under it.
        XCTAssertEqual(draw([0, 1, 2, 2, 1]), ["╷", "├╷", "│├·", "│└·", "└·"])
        XCTAssertEqual(draw([0, 1, 2, 3, 3, 2, 1]), ["╷", "├╷", "│├╷", "││├·", "││└·", "│└·", "└·"])
    }

    func testOuterLineStopsAtItsLast() {
        XCTAssertEqual(draw([0, 1, 1, 2, 0]), ["╷", "├·", "└╷", " └·", "·"])
        XCTAssertEqual(draw([0, 1, 2, 3, 0, 1]), ["╷", "└╷", " └╷", "  └·", "╷", "└·"])
        // Step 1 is over, step 2 isn't.
        XCTAssertEqual(draw([0, 1, 2, 3, 2]), ["╷", "└╷", " ├╷", " │└·", " └·"])
    }

    func testDeeperThanTheListStepsIn() {
        // A fourth step stands at the third, as one more of its chats.
        XCTAssertEqual(draw([0, 1, 2, 3, 4, 1]), ["╷", "├╷", "│└╷", "│ ├·", "│ └·", "└·"])
    }

    func testEveryLineMeetsTheRowsOverAndUnderIt() {
        // Whatever the shape: a step's line leaves a row's foot exactly when
        // the next row has it at its top.
        var seed: UInt64 = 7
        func next(_ n: Int) -> Int { seed = seed &* 6364136223846793005 &+ 1442695040888963407; return Int(seed >> 33) % n }
        for _ in 0..<400 {
            var depths = [0]
            for _ in 0..<12 { depths.append(next(depths.last! + 2)) }
            let out = ChatNest.of(rows(depths))
            for (i, n) in out.enumerated() {
                let foot = Set(n.through + (n.depth > 0 && !n.last ? [n.depth] : []) + (n.opens ? [n.depth + 1] : []))
                let under = i + 1 < out.count ? out[i + 1] : ChatNest()
                let top = Set(under.through + (under.depth > 0 ? [under.depth] : []))
                XCTAssertEqual(foot, top, "\(depths) row \(i)")
            }
        }
    }

    // MARK: What the list leaves out

    func testFoldedLead() {
        let list = nested([thread("lead"), thread("a", lead: "lead"), thread("b", lead: "lead"), thread("x")])
        func shown(_ folded: Bool, open: String? = nil) -> [String] {
            draw(ThreadGrouping.foldLeads(list, isFolded: { _ in folded }, openId: open).map { .thread($0, indent: 0) })
        }
        XCTAssertEqual(shown(false), ["╷lead", "├·a", "└·b", "·x"])
        XCTAssertEqual(shown(true), ["·lead", "·x"], "no stub to chats that aren't there")
        XCTAssertEqual(shown(true, open: "a"), ["╷lead", "└·a", "·x"], "the open one stays, as the only one")
    }

    func testFoldThatKeepsAGrandchild() {
        let list = nested([thread("lead"), thread("sub", lead: "lead"), thread("kid", lead: "sub"), thread("x")])
        let kept = ThreadGrouping.releveled(list.filter { $0.id != "sub" }, in: list)
        XCTAssertEqual(draw(kept.map { .thread($0, indent: 0) }), ["╷lead", "└·kid", "·x"], "it hangs on the nearest one in sight")
    }

    func testCutThatLeavesAParentOut() {
        // "lead" was cut by the limit and "kid" waits for an answer: it must
        // not read as x's.
        let list = nested([thread("x"), thread("lead"), thread("kid", lead: "lead")])
        let kept = ThreadGrouping.releveled(list.filter { $0.id != "lead" }, in: list)
        XCTAssertEqual(kept.map(\.depth), [0, 0])
        XCTAssertEqual(ThreadGrouping.releveled(list, in: list).map(\.depth), [0, 0, 1])
    }

    func testThreadGroups() {
        // A heading's chats are no one's children; a chat's own under it are.
        let list = ThreadGrouping.gatherThreadGroups(nested([
            thread("a", group: "g"), thread("lead", group: "g"), thread("k1", lead: "lead"), thread("k2", lead: "lead"), thread("x"), thread("y", lead: "x"),
        ]))
        func shown(_ folded: Bool, open: String? = nil) -> [String] {
            draw(ThreadGrouping.threadGroupRows(list, counts: ThreadGrouping.threadGroupCounts(list), isCollapsed: { _ in folded }, openId: open))
        }
        XCTAssertEqual(shown(false), ["[g]", ">·a", ">╷lead", ">├·k1", ">└·k2", "╷x", "└·y"])
        XCTAssertEqual(shown(true), ["[g]", "╷x", "└·y"])
        XCTAssertEqual(shown(true, open: "k2"), ["[g]", ">·k2", "╷x", "└·y"], "its Lead is folded away: no line")
    }

    func testHeadingBetweenChatsEndsTheLines() {
        let g = ThreadGroup(id: "g", name: "G")
        let all: [Row] = rows([0, 1]) + [.header(g, count: 1, collapsed: true)] + rows([0, 1, 1])
        XCTAssertEqual(ChatNest.of(all).map(draw), ["╷", "└·", "·", "╷", "├·", "└·"])
    }

    // MARK: The drawing

    /// Ink at a point of a row drawn 2x, 0…1.
    @MainActor
    private func image(_ nests: [ChatNest], height: CGFloat = 41, rtl: Bool = false) throws -> CGImage {
        let view = VStack(spacing: 0) {
            ForEach(nests.indices, id: \.self) { i in
                ChatNestShape(nest: nests[i]).stroke(Color.black, lineWidth: 1).frame(width: 120, height: height)
            }
        }
        .background(Color.white)
        .environment(\.layoutDirection, rtl ? .rightToLeft : .leftToRight)
        let r = ImageRenderer(content: view)
        r.scale = 2
        return try XCTUnwrap(r.cgImage)
    }

    private func dark(_ image: CGImage, x: CGFloat, y: CGFloat) -> Double {
        var px: [UInt8] = [0]
        let c = CGContext(data: &px, width: 1, height: 1, bitsPerComponent: 8, bytesPerRow: 1, space: CGColorSpaceCreateDeviceGray(), bitmapInfo: 0)!
        c.draw(image, in: CGRect(x: -x * 2, y: -(CGFloat(image.height) - 1 - y * 2), width: CGFloat(image.width), height: CGFloat(image.height)))
        return 1 - Double(px[0]) / 255
    }

    @MainActor
    func testLinesRunOnFromRowToRow() throws {
        let img = try image(ChatNest.of(rows([0, 1, 2, 1])))
        // The trunk, from the stem under the first title to the last branch.
        for y in stride(from: 35.0, to: 41 * 3 + 12, by: 0.5) { XCTAssertGreaterThan(dark(img, x: 5.5, y: y), 0.9, "gap at \(y)") }
        XCTAssertLessThan(dark(img, x: 5.5, y: 20), 0.1, "nothing beside the first title")
        XCTAssertLessThan(dark(img, x: 5.5, y: 41 * 3 + 30), 0.1, "the last one's line ends at its branch")
        // The branches stop clear of the titles.
        XCTAssertGreaterThan(dark(img, x: 15, y: 41 + 20.5), 0.9)
        XCTAssertLessThan(dark(img, x: 18, y: 41 + 20.5), 0.1)
    }

    @MainActor
    func testRightToLeftIsTheMirror() throws {
        let nests = ChatNest.of(rows([0, 1, 1]))
        let img = try image(nests, rtl: true)
        XCTAssertGreaterThan(dark(img, x: 120 - 5.5, y: 60), 0.9)
        XCTAssertLessThan(dark(img, x: 5.5, y: 60), 0.1)
    }
}
