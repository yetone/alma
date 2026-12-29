import SwiftUI
import WidgetKit

private struct BoardTodayEntry: TimelineEntry {
    let date: Date
    let snapshot: BoardTodaySnapshot?
}

private struct BoardTodayProvider: TimelineProvider {
    func placeholder(in context: Context) -> BoardTodayEntry {
        let rows = (0..<5).map { BoardTodaySnapshot.Row(title: String(localized: "Add a to-do"), tint: $0) }
        return BoardTodayEntry(date: .now, snapshot: .init(day: BoardTodaySnapshot.localDay(), rows: rows, total: rows.count))
    }

    func getSnapshot(in context: Context, completion: @escaping (BoardTodayEntry) -> Void) {
        completion(current(at: .now))
    }

    private func current(at now: Date) -> BoardTodayEntry {
        let snapshot = BoardTodaySnapshot.read()
        return BoardTodayEntry(date: now, snapshot: snapshot?.day == BoardTodaySnapshot.localDay(now) ? snapshot : nil)
    }

    func getTimeline(in context: Context, completion: @escaping (Timeline<BoardTodayEntry>) -> Void) {
        let now = Date()
        let midnight = Calendar.current.dateInterval(of: .day, for: now)!.end
        // 即使主应用已退出，也不在第二天显示昨天的待办。
        completion(Timeline(entries: [current(at: now), BoardTodayEntry(date: midnight, snapshot: nil)], policy: .atEnd))
    }
}

struct BoardTodayWidget: Widget {
    var body: some WidgetConfiguration {
        StaticConfiguration(kind: BoardTodaySnapshot.kind, provider: BoardTodayProvider()) { entry in
            BoardTodayWidgetView(snapshot: entry.snapshot)
        }
        .configurationDisplayName("Today")
        .description("See today’s to-dos from your board.")
        .supportedFamilies([.systemLarge])
    }
}

private struct BoardTodayWidgetView: View {
    let snapshot: BoardTodaySnapshot?
    @Environment(\.colorScheme) private var scheme
    @Environment(\.widgetRenderingMode) private var mode

    var body: some View {
        VStack(alignment: .leading, spacing: 7) {
            BoardTodayHeading().font(.system(size: 17))
            Divider()
            if let snapshot, !snapshot.rows.isEmpty {
                ForEach(snapshot.rows.indices, id: \.self) { i in
                    let row = snapshot.rows[i]
                    HStack(spacing: 9) {
                        Circle().strokeBorder(.secondary, lineWidth: 2).frame(width: 19, height: 19)
                        Circle().fill(BoardTodayStyle.dot(row.tint)).frame(width: 8, height: 8)
                        Text(verbatim: row.title).font(.system(size: 15, weight: .semibold)).lineLimit(1)
                    }
                    .frame(maxHeight: 27)
                    .privacySensitive()
                }
                if snapshot.total > snapshot.rows.count {
                    Text("+\(snapshot.total - snapshot.rows.count) more")
                        .font(.system(size: 13, weight: .medium)).foregroundStyle(.secondary).padding(.leading, 27)
                }
            } else {
                Text(snapshot == nil ? String(localized: "Open a board in Alma") : String(localized: "No to-dos for today"))
                    .font(.subheadline).foregroundStyle(.secondary).padding(.top, 6)
            }
            Spacer(minLength: 0)
        }
        .containerBackground(for: .widget) {
            if mode == .fullColor { BoardTodayStyle.background(dark: scheme == .dark) }
        }
        .widgetURL(AlmaWidgetAction.boardToday.url)
    }
}
