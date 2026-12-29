import SwiftUI

extension BoardCard {
    /// 同一项目的颜色在手机、主屏幕和电脑上保持一致。
    var todayTint: Int {
        (planProject ?? id).utf8.reduce(0) { ($0 * 31 + Int($1)) % BoardTodayStyle.dots.count }
    }
}

extension Board {
    func todayCards(_ cards: [BoardCard], day: String) -> [BoardCard] {
        guard supportsPlanning else { return [] }
        return cards.filter { $0.boardId == id && $0.manual && $0.column != .done && $0.planDate == day }
    }

    func todaySnapshot(_ cards: [BoardCard], day: String) -> BoardTodaySnapshot? {
        guard supportsPlanning else { return nil }
        let tasks = todayCards(cards, day: day)
        let rows = tasks.prefix(BoardTodaySnapshot.limit).map {
            BoardTodaySnapshot.Row(title: String($0.title.prefix(80)), tint: $0.todayTint)
        }
        return BoardTodaySnapshot(day: day, rows: rows, total: tasks.count)
    }

    func todayFields(title: String, body: String, day: String) -> JSONValue? {
        let name = title.trimmingCharacters(in: .whitespacesAndNewlines)
        guard supportsPlanning, !name.isEmpty else { return nil }
        var fields: [String: JSONValue] = ["title": .string(name), "manual": true, "plan": ["date": .string(day)]]
        let notes = body.trimmingCharacters(in: .whitespacesAndNewlines)
        if !notes.isEmpty { fields["body"] = .string(notes) }
        return .object(fields)
    }
}

struct BoardTodayCard: View {
    let cards: [BoardCard]
    let open: (BoardCard) -> Void
    let complete: (BoardCard) -> Void
    let add: () -> Void
    @State private var expanded = false
    @Environment(\.colorScheme) private var scheme

    var body: some View {
        let limit = BoardTodaySnapshot.limit
        LazyVStack(alignment: .leading, spacing: 0) {
            BoardTodayHeading().font(.title3).padding(.bottom, 10)
            Divider().padding(.bottom, 5)
            if cards.isEmpty {
                Text("No to-dos for today").foregroundStyle(.secondary).padding(.vertical, 10)
                Button("Add a to-do", systemImage: "plus", action: add).frame(minHeight: 44)
            }
            ForEach(cards.prefix(expanded ? cards.count : limit)) { card in
                HStack(spacing: 0) {
                    Button { complete(card) } label: {
                        Circle().strokeBorder(.secondary, lineWidth: 2).frame(width: 21, height: 21)
                            .frame(width: 44, height: 44).contentShape(Rectangle())
                    }
                    .accessibilityLabel("Mark as done")
                    .accessibilityValue(Text(verbatim: card.title))
                    .accessibilityIdentifier("today.done.\(card.id)")
                    Button { open(card) } label: {
                        HStack(spacing: 9) {
                            Circle().fill(BoardTodayStyle.dot(card.todayTint)).frame(width: 8, height: 8)
                            Text(verbatim: card.title).font(.callout.weight(.semibold)).lineLimit(1)
                        }
                        .frame(maxWidth: .infinity, minHeight: 44, alignment: .leading).contentShape(Rectangle())
                    }
                    .accessibilityIdentifier("today.open.\(card.id)")
                }
                .padding(.leading, -8)
                .buttonStyle(.plain)
            }
            if cards.count > limit {
                Button {
                    withAnimation(Motion.snappy) { expanded.toggle() }
                } label: {
                    Group {
                        if expanded { Text("Show less") } else { Text("+\(cards.count - limit) more") }
                    }
                    .font(.subheadline.weight(.medium)).foregroundStyle(.secondary).padding(.leading, 36)
                    .frame(maxWidth: .infinity, minHeight: 44, alignment: .leading).contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityIdentifier("today.more")
            }
        }
        .padding(.horizontal, 17).padding(.top, 16).padding(.bottom, 12)
        .background(BoardTodayStyle.background(dark: scheme == .dark), in: RoundedRectangle(cornerRadius: 24, style: .continuous))
        .overlay { RoundedRectangle(cornerRadius: 24, style: .continuous).strokeBorder(.primary.opacity(0.07)).allowsHitTesting(false) }
        .frame(maxWidth: 540)
    }
}
