import SwiftUI

// A chat filed under another (a Lead's, a fork, a routine's run you wrote
// in) hangs off it by a hairline, as an agent's helpers do in the Agents
// list (KidTreeLine): │ from under the chat above, ├ to each one under it,
// └ to the last.

/// The lines at the left of one chat, worked out from the rows over and
/// under it.
struct ChatNest: Equatable, Sendable {
    /// Steps in from the chat at the top. Past `maxDepth` rows stand there.
    var depth = 0
    /// The last one under its chat: its line ends here.
    var last = false
    /// Chats under it are in the list: their line starts at its foot.
    var opens = false
    /// The steps above its own whose chats go on below this row.
    var through: [Int] = []

    static let maxDepth = 3

    var draws: Bool { depth > 0 || opens }

    /// Each row's lines. They are for what the list shows: a fold, a cut or
    /// a day's end leaves rows out, and a line must not run to one of those.
    static func of(_ rows: [ThreadGrouping.GroupedRow]) -> [ChatNest] {
        var out = [ChatNest](repeating: ChatNest(), count: rows.count)
        // From the foot up: the steps a chat below still hangs on, a bit each.
        var below = 0
        var under = 0
        for i in rows.indices.reversed() {
            guard case let .thread(n, _) = rows[i] else {
                (below, under) = (0, 0)
                continue
            }
            let d = min(n.depth, maxDepth)
            out[i].depth = d
            out[i].opens = under > d
            if d > 0 {
                out[i].last = below & (1 << d) == 0
                out[i].through = (1..<d).filter { below & (1 << $0) != 0 }
            }
            // What hangs deeper under this row is its own, not the rows' above.
            below = d == 0 ? 0 : below & ((1 << d) - 1) | 1 << d
            under = d
        }
        return out
    }
}

extension ThreadGrouping {
    /// `kept`, some of `all` in its order, each chat one step in from the
    /// nearest chat above it that was kept too, and at the top when none
    /// was: left at its old depth it reads as the one's that happens to
    /// stand over it.
    static func releveled(_ kept: [NestedThread], in all: [NestedThread]) -> [NestedThread] {
        guard kept.count != all.count, kept.contains(where: { $0.depth > 0 }) else { return kept }
        var out = kept
        var at = 0
        // The chats over this one: their depth, and the one they are shown
        // at (a chat left out passes on the one over it).
        var over: [(depth: Int, shown: Int)] = []
        for n in all where at < kept.count {
            while let up = over.last, up.depth >= n.depth { over.removeLast() }
            var shown = over.last?.shown ?? -1
            if n.id == kept[at].id {
                shown += 1
                out[at].depth = shown
                at += 1
            }
            over.append((n.depth, shown))
        }
        return out
    }
}

/// Where the lines stand, from the left edge of the topmost chat's title.
enum ChatNestMetrics {
    /// One step in.
    static let step: CGFloat = 22
    /// A chat under a thread group's heading.
    static let group: CGFloat = 16
    /// The line under a title: below its first letter, half a point off the
    /// grid so that it is a clean point wide.
    static let trunk: CGFloat = 5.5
    /// In select mode it drops from the middle of the tick's circle.
    static let trunkPicking: CGFloat = 11.5
    /// From a branch's end to the title it points at.
    static let gap: CGFloat = 6
    static let radius: CGFloat = 6
    /// Under a title, clear of its descenders.
    static let stem: CGFloat = 7
}

/// The lines themselves, top to bottom of the row, so that those of the rows
/// over and under it meet. One path: where a branch leaves the trunk the ink
/// is laid once, not twice.
struct ChatNestShape: Shape {
    let nest: ChatNest
    /// The topmost chat's title, from the row's left edge.
    var leading: CGFloat = 0
    var trunk = ChatNestMetrics.trunk

    var layoutDirectionBehavior: LayoutDirectionBehavior { .mirrors }

    func path(in rect: CGRect) -> Path {
        typealias M = ChatNestMetrics
        var p = Path()
        // A step's line, which the chats one further in hang on.
        func x(_ step: Int) -> CGFloat { rect.minX + leading + CGFloat(step) * M.step + trunk }
        for d in nest.through {
            p.move(to: CGPoint(x: x(d - 1), y: rect.minY))
            p.addLine(to: CGPoint(x: x(d - 1), y: rect.maxY))
        }
        if nest.depth > 0 {
            let x = x(nest.depth - 1)
            let end = rect.minX + leading + CGFloat(nest.depth) * M.step - M.gap
            let y = rect.minY + (rect.height / 2).rounded(.down) + 0.5
            let r = min(M.radius, end - x)
            p.move(to: CGPoint(x: x, y: rect.minY))
            if !nest.last {
                p.addLine(to: CGPoint(x: x, y: rect.maxY))
                p.move(to: CGPoint(x: x, y: y - r))
            } else {
                p.addLine(to: CGPoint(x: x, y: y - r))
            }
            p.addQuadCurve(to: CGPoint(x: x + r, y: y), control: CGPoint(x: x, y: y))
            p.addLine(to: CGPoint(x: end, y: y))
        }
        if nest.opens {
            p.move(to: CGPoint(x: x(nest.depth), y: rect.maxY - M.stem))
            p.addLine(to: CGPoint(x: x(nest.depth), y: rect.maxY))
        }
        return p
    }
}

extension View {
    /// A chat's row, stood in by its depth and its group, with its lines.
    /// They are outside what the row presses and lifts into its menu.
    func chatNest(_ nest: ChatNest, grouped: Bool, picking: Bool = false) -> some View {
        let leading = grouped ? ChatNestMetrics.group : 0
        return padding(.leading, leading + CGFloat(nest.depth) * ChatNestMetrics.step)
            .background {
                if nest.draws {
                    ChatNestShape(nest: nest, leading: leading, trunk: picking ? ChatNestMetrics.trunkPicking : ChatNestMetrics.trunk)
                        .stroke(Theme.Text.primary.opacity(0.16), style: StrokeStyle(lineWidth: 1, lineCap: .butt, lineJoin: .round))
                        .allowsHitTesting(false)
                        .accessibilityHidden(true)
                }
            }
    }
}
