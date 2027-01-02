// The model's thinking as it is written. A reply's text had its own drawing
// (ProseFlow) and thinking had not: all of it was one Text, cut a little
// longer thirty times a second, and each cut was measured and drawn again
// from its first character. Ten thousand characters of it, as a fast model
// writes before its first word, took the whole main thread.
//
// Here it is cut into pieces at its line ends. A piece that is written is a
// Text of its own and is left alone; only the last one is still drawn, a
// line at a time, by the reply's ProseFlow.

import SwiftUI
import UIKit

enum ThinkingPieces {
    /// A piece ends at the first line end past this many UTF-16 units: a few
    /// lines to lay out again when more comes, and no view for every line.
    static let size = 400
    /// The same for a thought that stands. One Text, so a long press copies
    /// all of it, but for one taller than a layer can be (16384 pixels),
    /// whose end would be blank.
    static let whole = 3000

    #if DEBUG
    /// The dev bench's: off is how it was drawn before, to compare.
    static let on = ProcessInfo.processInfo.environment["ALMA_DEV_THINK"] != "old"
    #else
    static let on = true
    #endif

    /// `text` in pieces, one under the other, without the line end between
    /// two: an empty line there opens the next piece. What was a piece stays
    /// one as more is written. Line ends after the last word are left out.
    static func cut(_ text: String, size: Int = size) -> [String] {
        var out: [String] = []
        let all = text.utf8
        var end = all.endIndex
        while end > all.startIndex, all[all.index(before: end)] == 10 { end = all.index(before: end) }
        var start = all.startIndex, units = 0, i = start
        while i < end {
            let b = all[i]
            if b == 10, units >= size {
                out.append(String(text[start..<i]))
                start = all.index(after: i)
                units = 0
            } else if b & 0xC0 != 0x80 {
                units += b >= 0xF0 ? 2 : 1
            }
            i = all.index(after: i)
        }
        if start < end { out.append(String(text[start..<end])) }
        return out
    }
}

extension ProseDoc {
    /// Words as they are, no Markdown in them.
    static func words(_ text: String, font: UIFont, colour: UIColor) -> ProseDoc {
        let p = NSMutableParagraphStyle()
        p.lineBreakStrategy = .standard
        // As SwiftUI's Text stands it, in a left to right page.
        p.alignment = .left
        let set = NSAttributedString(string: text, attributes: [.font: font, .foregroundColor: colour, .paragraphStyle: p])
        return ProseDoc(words: set, font: font)
    }
}

/// Thinking on its way out: what was there when the page opened stands, what
/// comes after flows in.
struct FlowingThinking: View {
    let text: String
    /// Still being written.
    let streaming: Bool
    /// Visual effects off (or Reduce Motion): the text as it comes, no fade.
    @PlainEffects private var plain

    var body: some View {
        // A translation is written under each paragraph: LiveThinking's.
        if ProseFlow.enabled, ThinkingPieces.on, !plain, !LiveTranslator.shared.active {
            ThinkingFlow(text: text, streaming: streaming)
        } else {
            Reveal(text: text, streaming: streaming, fromStart: false) { shown, live, tail in
                LiveThinking(text: shown, live: live, tail: tail)
            }
        }
    }
}

private struct ThinkingFlow: View {
    let text: String
    let streaming: Bool
    @State private var flow = ProseFlow(words: true)
    @Environment(\.dynamicTypeSize) private var typeSize
    @Environment(\.displayScale) private var scale

    private struct Given: Equatable { let text: String; let streaming: Bool; let typeSize: DynamicTypeSize }

    var body: some View {
        let _ = flow.start(text, streaming: streaming, whole: true, native: true, typeSize: typeSize)
        SwiftUI.Group {
            if flow.started {
                // Once written too, for as long as the page shows it: put
                // together again it would stand a little higher or lower.
                VStack(alignment: .leading, spacing: ThinkingLook().seam(typeSize, scale: scale)) {
                    ForEach(flow.rows) { ThinkingPiece(words: $0.shown.text, tail: $0.tail, prose: $0.prose).equatable() }
                }
            } else {
                LiveThinking(text: text)
            }
        }
        .onChange(of: Given(text: text, streaming: streaming, typeSize: typeSize)) { _, g in
            // One that stood and is written on after all.
            if flow.started {
                flow.set(g.text, streaming: g.streaming, whole: false, native: true, typeSize: g.typeSize)
            } else {
                flow.start(g.text, streaming: g.streaming, whole: true, native: true, typeSize: g.typeSize)
            }
        }
        .onAppear { flow.appear(true) }
        .onDisappear { flow.appear(false) }
    }
}

/// Compared by its values: a written piece is not measured again, whatever
/// comes under it.
private struct ThinkingPiece: View, Equatable {
    let words: String
    let tail: Double
    let prose: ProseLive?

    // A live piece follows its own text (ProseLive.version).
    nonisolated static func == (a: Self, b: Self) -> Bool {
        a.prose === b.prose && a.tail == b.tail && (a.prose != nil || a.words == b.words)
    }

    var body: some View {
        if let prose {
            ProseBlockView(live: prose)
        } else {
            ThinkingWords(text: words, tail: tail, look: ThinkingLook()).transition(.identity)
        }
    }
}
