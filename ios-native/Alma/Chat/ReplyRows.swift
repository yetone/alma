// What a chat shows between its words. A thing with a face shows its face: a
// file's own first page, a picture (ReplySheets.swift). A thing without one
// is told in a quiet line of the conversation: its mark, its name, and after
// the name where it is and how it stands. No box holds a line, because
// nothing in it needs holding; the finger on it is what shows how far it
// reaches. The herdr chats a reply handed work to (PersonalHerdrCard.swift),
// files without a face and pages (EndResourceCards.swift,
// AgentSentFiles.swift), an agent's background jobs, its commands and its
// teammates' messages (AgentChatItems.swift) are all such lines. The
// desktop's reply_rows.go.

import SwiftUI

enum ReplyRow {
    static let mark: CGFloat = 16
    static let gap: CGFloat = 10
    static let line: CGFloat = 20
    /// Over and under a line's words.
    static let air: CGFloat = 10
    /// How far its fill reaches past the edges of the text around it.
    static let out: CGFloat = 10
    static let radius: CGFloat = 11
    /// A title that only says something happened is no louder than the steps.
    static let quiet = 0.72

    /// Cuts a list into runs: neighbours that are lines stand together,
    /// anything else (a picture, a widget) stands alone.
    static func runs<T: Identifiable>(_ items: [T], isRow: (T) -> Bool) -> [Run<T>] {
        var out: [Run<T>] = []
        for item in items {
            let row = isRow(item)
            if row, let last = out.last, last.rows {
                out[out.count - 1].items.append(item)
            } else {
                out.append(Run(items: [item], rows: row))
            }
        }
        return out
    }

    struct Run<T: Identifiable>: Identifiable {
        var items: [T]
        let rows: Bool
        /// Its first item's: a file that joins later leaves the run in place.
        var id: T.ID { items[0].id }
    }
}

/// Lines, one under another, their marks at the edge of the text around them.
struct ReplyRows<Item: Identifiable, Row: View>: View {
    let items: [Item]
    @ViewBuilder let row: (Item) -> Row

    init(_ items: [Item], @ViewBuilder row: @escaping (Item) -> Row) {
        self.items = items
        self.row = row
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            ForEach(items) { row($0) }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}

/// A line that opens in place: `label` is the line, `detail` what is under
/// it, from the title's edge on, along a hairline that comes down from its
/// mark.
struct ReplyFold<Label: View, Detail: View>: View {
    let open: Bool
    let toggle: (() -> Void)?
    @ViewBuilder let label: Label
    @ViewBuilder let detail: Detail

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            Button { toggle?() } label: { label }
                // Never disabled when there is nothing to open: that would
                // grey the line out.
                .buttonStyle(ReplyRowStyle(still: toggle == nil))
            if open {
                detail.modifier(ReplyUnder()).transition(.opacity)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}

/// What hangs under a line: from the title's edge on, along the hairline.
private struct ReplyUnder: ViewModifier {
    @ScaledMetric(relativeTo: .subheadline) private var mark = ReplyRow.mark
    @Environment(\.dynamicTypeSize) private var size

    func body(content: Content) -> some View {
        // At the accessibility sizes the marks are wide, and the words need
        // the room more.
        let edge = size.isAccessibilitySize ? 14 : mark + ReplyRow.gap
        content
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(.leading, edge)
            .overlay(alignment: .leading) {
                Theme.dynA(0x000000, 0.12, 0xffffff, 0.14).frame(width: 1)
                    .padding(.leading, size.isAccessibilitySize ? 0 : mark / 2 - 0.5)
                    .allowsHitTesting(false)
            }
            .padding(.top, 2)
            .padding(.bottom, 8)
    }
}

/// Prose that is not the conversation's own words (a recap, a long notice):
/// a quiet line that names it, when it has a name, and the words along the
/// hairline a fold has.
struct ReplyAside<Words: View>: View {
    var title: String = ""
    var symbol = ""
    @ViewBuilder let words: Words

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            if !title.isEmpty {
                ReplyRowLabel(title: title, quiet: true) { ReplySymbol(symbol) }
                    .padding(.horizontal, -ReplyRow.out)
            }
            words.modifier(ReplyUnder())
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}

/// The line's answer to a finger: a quiet fill, at once, that reaches a
/// little past the text's edges, and no motion.
struct ReplyRowStyle: ButtonStyle {
    /// There is nothing to open.
    var still = false

    func makeBody(configuration: Configuration) -> some View {
        let down = configuration.isPressed && !still
        configuration.label
            .background {
                RoundedRectangle(cornerRadius: ReplyRow.radius, style: .continuous)
                    .fill(Theme.Text.primary)
                    .opacity(down ? 0.07 : 0)
                    .animation(down ? nil : Motion.enter, value: down)
            }
            .padding(.horizontal, -ReplyRow.out)
            // Two lines are one finger apart: the last points between them
            // belong to both.
            .contentShape(Rectangle().inset(by: -2))
    }
}

/// One line's look. It is as wide as what it says.
struct ReplyRowLabel<Mark: View, Standing: View>: View {
    enum End: Equatable {
        case none
        /// It opens a page of the app.
        case go
        /// It leaves for the browser.
        case out
        /// It opens in place.
        case fold(Bool)
    }

    let title: String
    /// Where it is or what kind, after the title; it gives way first.
    var place = ""
    /// What went wrong, before that, in red.
    var fault = ""
    /// What was said it is, in full under the title.
    var caption = ""
    var end = End.none
    /// An agent: how it stands and where are a line of their own, under the
    /// title, so that several can be compared down one edge.
    var voice = false
    /// It only happened: its title is no louder than the steps'.
    var quiet = false
    /// A command's name, in the code face.
    var code = false
    /// A file's name keeps its end when it is cut.
    var isFile = false
    /// Gone: nothing to open.
    var closed = false
    @ViewBuilder var mark: () -> Mark
    /// How it stands.
    @ViewBuilder var standing: () -> Standing

    @ScaledMetric(relativeTo: .subheadline) private var side = ReplyRow.mark
    @ScaledMetric(relativeTo: .subheadline) private var line = ReplyRow.line
    @Environment(\.dynamicTypeSize) private var size

    private var open: Bool { end == .fold(true) }
    /// At the accessibility sizes a line holds a few words: the title takes
    /// two, and what the line says beside it goes under it.
    private var tall: Bool { size.isAccessibilitySize }

    var body: some View {
        HStack(alignment: .top, spacing: ReplyRow.gap) {
            mark()
                .foregroundStyle(Theme.Text.secondary)
                .frame(width: side, height: side)
                .frame(height: line)
            VStack(alignment: .leading, spacing: voice ? 1 : 2) {
                HStack(alignment: .top, spacing: 0) {
                    if tall || voice {
                        Text(words(title, place: "", fault: ""))
                            .lineLimit(open ? nil : tall ? 2 : 1)
                            .truncationMode(isFile ? .middle : .tail)
                            .frame(minHeight: line)
                    } else {
                        if open {
                            Text(words(title, place: place, fault: fault)).frame(minHeight: line)
                        } else {
                            oneLine.frame(height: line)
                        }
                        ReplyStanding { standing() }.frame(height: line)
                    }
                    if end != .none { glyph.frame(height: line).padding(.leading, 8) }
                }
                if tall || voice { stands }
                if !caption.isEmpty {
                    Text(caption)
                        .foregroundStyle(Theme.Text.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
            .multilineTextAlignment(.leading)
        }
        .font(.footnote)
        .foregroundStyle(Theme.Text.secondary)
        .padding(.horizontal, ReplyRow.out)
        .padding(.vertical, voice ? ReplyRow.air - 2 : ReplyRow.air)
        .opacity(closed ? 0.5 : 1)
        .contentShape(Rectangle())
    }

    /// Under the title: how it stands, then where it is.
    private var stands: some View {
        HStack(spacing: 6) {
            standing()
            if !place.isEmpty || !fault.isEmpty {
                Text(words("", place: place, fault: fault))
                    .lineLimit(1)
                    .padding(.leading, voice && Standing.self != EmptyView.self ? 2 : 0)
            }
        }
    }

    @ViewBuilder
    private var oneLine: some View {
        if isFile, !place.isEmpty {
            // The place whole or not at all, and only then a shorter name.
            ViewThatFits(in: .horizontal) {
                Text(words(title, place: place, fault: fault)).lineLimit(1)
                Text(words(title, place: "", fault: fault)).lineLimit(1).truncationMode(.middle)
            }
        } else if !fault.isEmpty {
            // What went wrong whole or not at all: the mark says that it did.
            ViewThatFits(in: .horizontal) {
                if !place.isEmpty { Text(words(title, place: place, fault: fault)).lineLimit(1) }
                Text(words(title, place: "", fault: fault)).lineLimit(1)
                Text(words(title, place: "", fault: "")).lineLimit(1).truncationMode(isFile ? .middle : .tail)
            }
        } else {
            // One text, so all of the place goes before the title loses a letter.
            Text(words(title, place: place, fault: fault))
                .lineLimit(1)
                .truncationMode(isFile ? .middle : .tail)
        }
    }

    private func words(_ title: String, place: String, fault: String) -> AttributedString {
        var out = AttributedString()
        func add(_ s: String, _ font: Font, _ color: Color) {
            var run = AttributedString(s)
            run.font = font
            run.foregroundColor = color
            out.append(run)
        }
        // A title of several lines is one line here.
        let title = open ? title : title.replacing(/\s*\n\s*/, with: " ")
        if !title.isEmpty {
            let face = Font.system(.subheadline, design: code ? .monospaced : .default)
            // What failed is not quiet.
            add(title, quiet ? face : face.weight(.medium), quiet && self.fault.isEmpty ? Theme.Text.primary.opacity(ReplyRow.quiet) : Theme.Text.primary)
        }
        let gap = title.isEmpty ? "" : "\u{2002}"
        if !fault.isEmpty { add(gap + fault, .footnote, Theme.Status.failed) }
        if !place.isEmpty {
            add((fault.isEmpty ? gap : " · ") + place.replacing(/\s*\n\s*/, with: " "), .footnote, Theme.Text.secondary)
        }
        return out
    }

    /// What a tap does, right after the words.
    @ViewBuilder
    private var glyph: some View {
        switch end {
        case .none: EmptyView()
        case .go: symbol("chevron.right")
        case .out: symbol("arrow.up.right")
        case .fold(let open): symbol("chevron.down").rotationEffect(.degrees(open ? 180 : 0))
        }
    }

    private func symbol(_ name: String) -> some View {
        Image(systemName: name)
            .font(.caption2.weight(.semibold))
            .foregroundStyle(Theme.Text.tertiary)
            .accessibilityHidden(true)
    }
}

extension ReplyRowLabel where Standing == EmptyView {
    init(title: String, place: String = "", fault: String = "", caption: String = "", end: End = .none, quiet: Bool = false, code: Bool = false,
         isFile: Bool = false, closed: Bool = false, @ViewBuilder mark: @escaping () -> Mark) {
        self.init(title: title, place: place, fault: fault, caption: caption, end: end, quiet: quiet, code: code, isFile: isFile, closed: closed,
                  mark: mark, standing: { EmptyView() })
    }
}

/// A line's mark drawn from a symbol.
struct ReplySymbol: View {
    let name: String
    @ScaledMetric(relativeTo: .subheadline) private var size = 14.0

    init(_ name: String) { self.name = name }

    var body: some View {
        Image(systemName: name).font(.system(size: size, weight: .medium))
    }
}

/// How a thing stands, after its words: with air before it only when there is
/// something to say.
private struct ReplyStanding: Layout {
    private let lead: CGFloat = 8, gap: CGFloat = 6

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        guard !subviews.isEmpty else { return .zero }
        let sizes = subviews.map { $0.sizeThatFits(.unspecified) }
        return CGSize(width: lead + sizes.reduce(0) { $0 + $1.width } + gap * CGFloat(sizes.count - 1), height: sizes.map(\.height).max() ?? 0)
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        var x = bounds.minX + lead
        for view in subviews {
            view.place(at: CGPoint(x: x, y: bounds.midY), anchor: .leading, proposal: .unspecified)
            x += view.sizeThatFits(.unspecified).width + gap
        }
    }
}

/// A word of how a thing stands.
struct ReplyWord: View {
    let text: String

    init(_ text: String) { self.text = text }

    var body: some View {
        Text(verbatim: text).monospacedDigit().lineLimit(1).fixedSize()
    }
}
