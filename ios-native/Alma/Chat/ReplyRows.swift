// What a chat shows between its words has one look, a row: one line, on a
// surface of its own or together with the others of its kind. The herdr
// chats a reply handed work to (PersonalHerdrCard.swift), the files it sent
// and the pages it names (EndResourceCards.swift, AgentSentFiles.swift), an
// agent's background jobs, its commands and its teammates' messages
// (AgentChatItems.swift). A row says what the thing is on the left and how
// it stands on the right. The desktop's reply_rows.go.

import SwiftUI

enum ReplyRow {
    static let pad: CGFloat = 14
    static let mark: CGFloat = 16
    static let gap: CGFloat = 12
    static let line: CGFloat = 20
    static let radius: CGFloat = 16
    /// Between a row's names and the one under it, and over what a row
    /// opened to.
    static let rule = Theme.dynA(0xdcdce2, 1, 0x3a3a41, 1)

    /// Cuts a list into runs: neighbours that are rows share a surface,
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

private struct ReplySurface: ViewModifier {
    func body(content: Content) -> some View {
        let shape = RoundedRectangle(cornerRadius: ReplyRow.radius, style: .continuous)
        content
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(Theme.Surface.card)
            .clipShape(shape)
            // Light only: on the dark page the card's own colour is enough.
            .overlay(shape.strokeBorder(Theme.dynA(0x000000, 0.05, 0x000000, 0), lineWidth: 1).allowsHitTesting(false))
    }
}

extension View {
    /// What rows sit on, also a longer text of the same family (a recap).
    func replySurface() -> some View { modifier(ReplySurface()) }
}

/// Rows of one kind on one surface, a hairline from the names on between two.
struct ReplyRows<Item: Identifiable, Row: View>: View {
    let items: [Item]
    @ViewBuilder let row: (Item) -> Row
    @ScaledMetric(relativeTo: .subheadline) private var mark = ReplyRow.mark

    init(_ items: [Item], @ViewBuilder row: @escaping (Item) -> Row) {
        self.items = items
        self.row = row
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            ForEach(items) { item in
                row(item)
                    .overlay(alignment: .top) {
                        if item.id != items.first?.id {
                            ReplyRow.rule.frame(height: 0.5).padding(.leading, ReplyRow.pad + mark + ReplyRow.gap)
                                .allowsHitTesting(false)
                        }
                    }
            }
        }
        .replySurface()
    }
}

/// A row that opens in place, on its own surface: `label` is the row,
/// `detail` what is under it, from the title's edge on.
struct ReplyFold<Label: View, Detail: View>: View {
    let open: Bool
    let toggle: (() -> Void)?
    @ViewBuilder let label: Label
    @ViewBuilder let detail: Detail

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            Button { toggle?() } label: { label }
                // Never disabled when there is nothing to open: that would
                // grey the row out.
                .buttonStyle(ReplyRowStyle(still: toggle == nil))
            if open {
                detail
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(ReplyRow.pad)
                    .overlay(alignment: .top) { ReplyRow.rule.frame(height: 0.5).padding(.leading, ReplyRow.pad) }
                    .transition(.opacity)
            }
        }
        .replySurface()
    }
}

/// The row's answer to a finger: a quiet fill, at once, and no motion.
struct ReplyRowStyle: ButtonStyle {
    /// There is nothing to open.
    var still = false

    func makeBody(configuration: Configuration) -> some View {
        let down = configuration.isPressed && !still
        configuration.label
            .background(Theme.Text.primary.opacity(down ? 0.06 : 0).animation(down ? nil : .easeOut(duration: 0.2), value: down))
    }
}

/// One row's look.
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
    /// A command's name, in the code face.
    var code = false
    /// A file's name keeps its end when it is cut.
    var isFile = false
    /// Gone: nothing to open.
    var closed = false
    @ViewBuilder var mark: () -> Mark
    /// How it stands, on the right.
    @ViewBuilder var standing: () -> Standing

    @ScaledMetric(relativeTo: .subheadline) private var side = ReplyRow.mark
    @ScaledMetric(relativeTo: .subheadline) private var line = ReplyRow.line
    @Environment(\.dynamicTypeSize) private var size

    private var open: Bool { end == .fold(true) }
    /// At the accessibility sizes a line holds a few words: the title takes
    /// two, and what the row says beside it goes under it.
    private var tall: Bool { size.isAccessibilitySize }

    var body: some View {
        HStack(alignment: .top, spacing: ReplyRow.gap) {
            mark()
                .foregroundStyle(Theme.Text.secondary)
                .frame(width: side, height: side)
                .frame(height: line)
            VStack(alignment: .leading, spacing: 2) {
                if tall {
                    Text(words(title, place: "", fault: ""))
                        .lineLimit(open ? nil : 2)
                        .truncationMode(isFile ? .middle : .tail)
                    HStack(spacing: 6) {
                        standing()
                        if !place.isEmpty || !fault.isEmpty {
                            Text(words("", place: place, fault: fault)).lineLimit(1)
                        }
                    }
                } else if open {
                    Text(words(title, place: place, fault: fault))
                        .frame(minHeight: line)
                } else {
                    oneLine.frame(height: line)
                }
                if !caption.isEmpty {
                    Text(caption)
                        .foregroundStyle(Theme.Text.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
            .multilineTextAlignment(.leading)
            .frame(maxWidth: .infinity, alignment: .leading)
            HStack(spacing: 8) {
                if !tall { HStack(spacing: 6) { standing() } }
                chevron
            }
            .frame(height: line)
        }
        .font(.footnote)
        .foregroundStyle(Theme.Text.secondary)
        .padding(.horizontal, ReplyRow.pad)
        .padding(.vertical, (44 - ReplyRow.line) / 2)
        .opacity(closed ? 0.5 : 1)
        .contentShape(Rectangle())
    }

    @ViewBuilder
    private var oneLine: some View {
        if isFile, !place.isEmpty {
            // The place whole or not at all, and only then a shorter name.
            ViewThatFits(in: .horizontal) {
                Text(words(title, place: place, fault: fault)).lineLimit(1)
                Text(words(title, place: "", fault: fault)).lineLimit(1).truncationMode(.middle)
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
            add(title, code ? .system(.subheadline, design: .monospaced).weight(.medium) : .subheadline.weight(.medium), Theme.Text.primary)
        }
        let gap = title.isEmpty ? "" : "\u{2002}"
        if !fault.isEmpty { add(gap + fault, .footnote, Theme.Status.failed) }
        if !place.isEmpty {
            add((fault.isEmpty ? gap : " · ") + place.replacing(/\s*\n\s*/, with: " "), .footnote, Theme.Text.secondary)
        }
        return out
    }

    @ViewBuilder
    private var chevron: some View {
        switch end {
        case .none: EmptyView()
        case .go: glyph("chevron.right")
        case .out: glyph("arrow.up.right")
        case .fold(let open): glyph("chevron.down").rotationEffect(.degrees(open ? 180 : 0))
        }
    }

    private func glyph(_ name: String) -> some View {
        Image(systemName: name)
            .font(.caption2.weight(.semibold))
            .foregroundStyle(Theme.Text.tertiary)
            .accessibilityHidden(true)
    }
}

extension ReplyRowLabel where Standing == EmptyView {
    init(title: String, place: String = "", fault: String = "", caption: String = "", end: End = .none, code: Bool = false,
         isFile: Bool = false, closed: Bool = false, @ViewBuilder mark: @escaping () -> Mark) {
        self.init(title: title, place: place, fault: fault, caption: caption, end: end, code: code, isFile: isFile, closed: closed,
                  mark: mark, standing: { EmptyView() })
    }
}

/// A row's mark drawn from a symbol.
struct ReplySymbol: View {
    let name: String
    @ScaledMetric(relativeTo: .subheadline) private var size = 14.0

    init(_ name: String) { self.name = name }

    var body: some View {
        Image(systemName: name).font(.system(size: size, weight: .medium))
    }
}

/// A word on the row's right side.
struct ReplyWord: View {
    let text: String

    init(_ text: String) { self.text = text }

    var body: some View {
        Text(verbatim: text).monospacedDigit().lineLimit(1).fixedSize()
    }
}
