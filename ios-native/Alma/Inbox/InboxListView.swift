// The inbox's list on the phone: what waits for the user's answer, then what
// there is to read, one row a chat, from every paired computer. A tap brings
// up its card (InboxCardPage.swift); a swipe to the left puts a chat off, to
// the right is done with it.

import SwiftUI

enum InboxRoute {
    /// The list, as the page under the cards where the inbox has no tab.
    static let home = "inbox:home"
    /// The card being dealt with. Which one it is is in InboxModel: the next
    /// takes its place without a page being pushed.
    static let card = "inbox:card"
}

/// On a button that opens the inbox: something waits there.
struct InboxDot: View {
    @AppEnvironment private var app

    var body: some View {
        if app.inbox.badge != .none {
            Circle()
                .fill(app.inbox.badge == .dot ? Theme.Personal.blue : Theme.Status.waiting)
                .frame(width: 7, height: 7)
                .offset(x: 3, y: -2)
        }
    }
}

struct InboxListPage: View {
    @AppEnvironment private var app
    let headerInPage: Bool
    /// Back to where the inbox was opened from, where it isn't a tab, or to
    /// the personal bot's home.
    var onBack: (() -> Void)?
    /// The card is beside the list: its row is marked.
    var beside = false
    /// A card was picked: its page comes up.
    let open: () -> Void
    @Environment(\.sidebarSettings) private var settings
    @Environment(\.openURL) private var openURL
    @State private var putOff: InboxRow?
    /// It is the page on the screen: the daily reminder has done its job, also
    /// one that came while the app was away.
    @State private var seen = false

    init(headerInPage: Bool, onBack: (() -> Void)?, beside: Bool = false, open: @escaping () -> Void) {
        self.headerInPage = headerInPage
        self.onBack = onBack
        self.beside = beside
        self.open = open
    }

    private var inbox: InboxModel { app.inbox }

    var body: some View {
        let lines = Self.lines(inbox)
        List {
            ForEach(lines) { line in
                row(line)
                    .listRowInsets(EdgeInsets(top: 0, leading: ChatHome.margin, bottom: 0, trailing: ChatHome.margin))
                    .listRowSeparator(.hidden)
                    .listRowBackground(Color.clear)
            }
        }
        .listStyle(.plain)
        .listSectionSpacing(0)
        .environment(\.defaultMinListRowHeight, 0)
        .environment(\.defaultMinListHeaderHeight, 0)
        .scrollContentBackground(.hidden)
        .refreshable { await inbox.refresh() }
        .background { fill.ignoresSafeArea() }
        .overlay(alignment: .bottom) { InboxToast().padding(.bottom, 8) }
        .headerInPage(headerInPage, page: fill) { header }
        .navigationTitle("Inbox")
        .navigationBarTitleDisplayMode(.inline)
        .navigationBarBackButtonHidden(onBack != nil)
        .toolbar { if !headerInPage { bar } }
        .modifier(LaterDialog(row: $putOff))
        .onAppear { seen = true; PushCenter.removeReminders() }
        .onDisappear { seen = false }
        .onReceive(NotificationCenter.default.publisher(for: UIApplication.didBecomeActiveNotification)) { _ in
            if seen { PushCenter.removeReminders() }
        }
        .accessibilityIdentifier("inboxList")
    }

    private var fill: Color {
        if headerInPage { return Theme.Personal.page }
        // An iPad's sidebar is glass: nothing over it, as in Alma's list.
        return !beside ? Theme.Surface.background : OrientationLock.isDuo ? Theme.Surface.grouped : .clear
    }

    /// `alone`: nothing under it, put off, older or read.
    private func nothing(_ alone: Bool) -> some View {
        VStack(spacing: 12) {
            Image(systemName: "cup.and.saucer")
                .font(.system(size: 30, weight: .regular))
                .foregroundStyle(Theme.Text.tertiary)
                .accessibilityHidden(true)
            VStack(spacing: 3) {
                Text("Congrats, you're all done")
                    .font(.subheadline.weight(.medium))
                    .foregroundStyle(Theme.Text.primary)
                Text("Time for a cup of tea")
                    .font(.footnote)
                    .foregroundStyle(Theme.Text.secondary)
            }
            .multilineTextAlignment(.center)
            .padding(.horizontal, 24)
        }
        .frame(maxWidth: .infinity)
        .padding(.top, alone ? 180 : 96)
        .padding(.bottom, 72)
        .accessibilityElement(children: .combine)
        .accessibilityIdentifier("inboxEmpty")
    }

    // MARK: Its top

    private var header: some View {
        HStack(spacing: 8) {
            if let onBack {
                Button {
                    Haptics.selection()
                    onBack()
                } label: {
                    Image(systemName: "chevron.left").pageHeaderCircle()
                }
                .buttonStyle(.pressable)
                .accessibilityLabel("Back")
            }
            Text("Inbox")
                .font(.subheadline.weight(.medium))
                .foregroundStyle(Theme.Personal.ink)
                .padding(.leading, 4)
                .frame(minHeight: 44)
                .accessibilityAddTraits(.isHeader)
            Spacer(minLength: 8)
            if let settings {
                PageHeaderGroup {
                    Button {
                        Haptics.selection()
                        settings()
                    } label: {
                        Label { Text("Settings") } icon: { Image(systemName: "gearshape").desktopUpdateDot() }
                    }
                    .pageHeaderGlyph()
                }
            }
        }
    }

    @ToolbarContentBuilder
    private var bar: some ToolbarContent {
        if let onBack {
            ToolbarItem(placement: .topBarLeading) {
                Button {
                    Haptics.selection()
                    onBack()
                } label: {
                    Label("Chats", systemImage: "chevron.backward").labelStyle(.titleAndIcon)
                }
                .accessibilityIdentifier("inboxBack")
            }
        } else if let settings {
            ToolbarItem(placement: .topBarLeading) {
                Button { settings() } label: { SettingsBarLabel() }
                    .accessibilityLabel("Settings")
            }
        }
    }

    // MARK: Its rows

    enum Line: Equatable, Identifiable {
        case head(InboxPart, count: Int, open: Bool, first: Bool)
        case row(InboxRow, InboxPart)
        /// Nothing waits and there is nothing new to read. What was put off,
        /// is old or was read goes under it.
        case empty(alone: Bool)
        case skeleton(Int)

        var id: String {
            switch self {
            case let .head(p, _, _, _): "#\(p)"
            // Not by its part: a chat answered and then with a reply to read
            // moves down, it doesn't leave and come back.
            case let .row(r, _): r.chat
            case .empty: "#empty"
            case let .skeleton(n): "#s\(n)"
            }
        }
    }

    @MainActor
    static func lines(_ inbox: InboxModel) -> [Line] {
        guard inbox.loaded else { return (0 ..< 5).map(Line.skeleton) }
        var out: [Line] = []
        if inbox.parts[.decide].isEmpty, inbox.parts[.review].isEmpty {
            out.append(.empty(alone: [.older, .later, .past].allSatisfy { inbox.parts[$0].isEmpty }))
        }
        for p in InboxPart.allCases where !inbox.parts[p].isEmpty {
            let open = inbox.isOpen(p)
            // How much was read is of no use to anyone.
            let count = p == .review || p == .past ? inbox.news(p) : inbox.parts[p].count
            out.append(.head(p, count: count, open: open, first: out.isEmpty))
            if open { out += inbox.parts[p].map { .row($0, p) } }
        }
        return out
    }

    @ViewBuilder
    private func row(_ line: Line) -> some View {
        switch line {
        case let .head(p, count, open, first): head(p, count, open, first)
        case let .row(r, p): chat(r, p)
        case let .empty(alone): nothing(alone)
        case let .skeleton(n): ChatLineSkeleton(index: n)
        }
    }

    @ViewBuilder
    private func head(_ p: InboxPart, _ count: Int, _ open: Bool, _ first: Bool) -> some View {
        let folds = p == .older || p == .later || p == .past
        let label = InboxHead(part: p, count: count, folded: !open, first: first) {
            if p == .review, count > 1 {
                Button("Mark All Read") {
                    Haptics.selection()
                    withAnimation(Motion.snappy) { inbox.readAll() }
                }
                .buttonStyle(.pressable)
                .accessibilityIdentifier("inboxReadAll")
            }
        }
        if folds {
            Button {
                Haptics.selection()
                withAnimation(Motion.snappy) { inbox.fold(p) }
            } label: { label }
                .buttonStyle(.pressableRow)
                .accessibilityIdentifier("inboxPart-\(p)")
        } else {
            label
        }
    }

    private func chat(_ r: InboxRow, _ p: InboxPart) -> some View {
        Button {
            Haptics.selection()
            inbox.open(r)
            open()
        } label: {
            InboxChatRow(row: r, offline: !inbox.canAct(r))
                .contentShape(Rectangle())
        }
        .buttonStyle(.pressableRow)
        .background { if beside { InboxPicked(id: r.id) } }
        .swipeActions(edge: .trailing, allowsFullSwipe: true) {
            if p == .past {
                if r.item.back, inbox.canAct(r) {
                    Button {
                        Haptics.selection()
                        withAnimation(Motion.snappy) { inbox.putBack(r) }
                    } label: { putBack }
                        .tint(Theme.Swipe.neutral)
                }
            } else if inbox.canAct(r) {
                Button {
                    Haptics.selection()
                    if p == .later { withAnimation(Motion.snappy) { inbox.wake(r) } } else { putOff = r }
                } label: {
                    if p == .later {
                        Label("Back to List", systemImage: "arrow.uturn.backward")
                    } else {
                        Label("Later", systemImage: "clock")
                    }
                }
                .tint(Theme.Swipe.neutral)
            }
        }
        .swipeActions(edge: .leading, allowsFullSwipe: true) {
            if inbox.canAct(r), r.item.group == .review {
                Button {
                    Haptics.selection()
                    withAnimation(Motion.snappy) { inbox.done(r) }
                } label: { Label(r.item.doneTitle, systemImage: "checkmark") }
                    .tint(Theme.Swipe.neutral)
            }
        }
        .contextMenu {
            Button { app.openInboxChat(r) } label: { Label(r.item.openTitle, systemImage: "arrow.up.right") }
            if let pr = r.item.pr, let url = URL(string: pr.url) {
                Button { openURL(url) } label: { Label("Open PR #\(String(pr.number))", systemImage: "arrow.triangle.pull") }
            }
            if inbox.canAct(r) {
                if r.item.group == .review {
                    Button { withAnimation(Motion.snappy) { inbox.done(r) } } label: { Label(r.item.doneTitle, systemImage: "checkmark") }
                }
                if p == .later {
                    Button { withAnimation(Motion.snappy) { inbox.wake(r) } } label: { Label("Back to List", systemImage: "arrow.uturn.backward") }
                } else if p == .past {
                    if r.item.back {
                        Button { withAnimation(Motion.snappy) { inbox.putBack(r) } } label: { putBack }
                    }
                } else {
                    InboxLaterMenu(row: r)
                }
            }
        }
        .accessibilityIdentifier("inboxRow-\(r.item.key)")
    }
}

@MainActor
private var putBack: some View {
    Label(String(localized: "inbox.putBack", defaultValue: "Put Back in Inbox"), systemImage: "arrow.uturn.backward")
}

/// "Later", and until when.
struct InboxLaterMenu: View {
    @AppEnvironment private var app
    let row: InboxRow

    var body: some View {
        Menu {
            ForEach(LaterChoice.all(from: .now), id: \.date) { choice in
                Button(choice.title) {
                    Haptics.selection()
                    withAnimation(Motion.snappy) { app.inbox.later(row, until: choice.date) }
                }
            }
        } label: { Label("Later", systemImage: "clock") }
    }
}

/// The same after a swipe, which can't open a menu.
private struct LaterDialog: ViewModifier {
    @AppEnvironment private var app
    @Binding var row: InboxRow?

    func body(content: Content) -> some View {
        content.confirmationDialog("Later", isPresented: Binding { row != nil } set: { if !$0 { row = nil } }, presenting: row) { r in
            ForEach(LaterChoice.all(from: .now), id: \.date) { choice in
                Button(choice.title) { withAnimation(Motion.snappy) { app.inbox.later(r, until: choice.date) } }
            }
        }
    }
}

/// What was just done, and the way back.
struct InboxToast: View {
    @AppEnvironment private var app

    var body: some View {
        let u = app.inbox.undo
        ZStack {
            if let u {
                UndoToast(text: u.text, undo: u.hasWay ? { withAnimation(Motion.snappy) { u.undo() } } : nil)
                    .id(u.id)
            }
        }
        .animation(Motion.snappy, value: u)
    }
}

/// Beside the list: the row whose card is on show.
private struct InboxPicked: View {
    @AppEnvironment private var app
    let id: String

    var body: some View {
        if app.inbox.current?.id == id {
            RoundedRectangle(cornerRadius: 10, style: .continuous)
                .fill(Theme.Surface.composer)
                .padding(.horizontal, -10)
        }
    }
}

private struct InboxHead<End: View>: View {
    let part: InboxPart
    let count: Int
    let folded: Bool
    let first: Bool
    @ViewBuilder let end: () -> End
    @ScaledMetric(relativeTo: .footnote) private var size: CGFloat = 12.5

    var body: some View {
        HStack(spacing: 6) {
            name
            if count > 0 { Text(count, format: .number).monospacedDigit().fontWeight(.regular) }
            if folded {
                Image(systemName: "chevron.right").font(.system(size: size * 0.72, weight: .semibold))
                    .accessibilityHidden(true)
            }
            Spacer(minLength: 8)
            end()
        }
        .font(.system(size: size, weight: .medium))
        .foregroundStyle(Theme.Text.tertiary)
        .lineLimit(1)
        .frame(minHeight: 18)
        .padding(.top, first ? 12 : 16)
        .padding(.bottom, 3)
        .contentShape(Rectangle())
        .accessibilityAddTraits(.isHeader)
    }

    private var name: Text {
        switch part {
        case .decide: Text(String(localized: "inbox.decide", defaultValue: "Needs you"))
        case .review: Text(String(localized: "inbox.review", defaultValue: "To read"))
        case .older: Text("Earlier")
        case .later: Text("Later")
        case .past: Text(String(localized: "inbox.read", defaultValue: "Read"))
        }
    }
}

/// A chat's row: its title and since when it waits, and under them what it
/// asks or how its reply begins, with whose it is at the end of that line.
struct InboxChatRow: View {
    @AppEnvironment private var app
    let row: InboxRow
    var offline = false
    @ScaledMetric(relativeTo: .callout) private var titleSize: CGFloat = 16
    @ScaledMetric(relativeTo: .footnote) private var smallSize: CGFloat = 13.5
    @ScaledMetric(relativeTo: .footnote) private var timeSize: CGFloat = 12.5
    @ScaledMetric(relativeTo: .footnote) private var markSize: CGFloat = 16

    /// Read: it is there to be found, and leaves the eye to what waits.
    private var past: Bool { row.item.group == .past }

    var body: some View {
        VStack(alignment: .leading, spacing: 3) {
            HStack(spacing: 11) {
                Text(row.item.name)
                    .font(.system(size: titleSize, weight: row.item.seen || past ? .regular : .medium))
                    .foregroundStyle(past ? Theme.Text.secondary : Theme.Text.primary)
                    .frame(maxWidth: .infinity, alignment: .leading)
                end
                    .font(.system(size: timeSize))
                    .foregroundStyle(Theme.Text.tertiary)
                    .layoutPriority(1)
            }
            HStack(spacing: 11) {
                Text(line)
                    .font(.system(size: smallSize))
                    .foregroundStyle(past ? Theme.Text.tertiary : Theme.Text.secondary)
                    .frame(maxWidth: .infinity, alignment: .leading)
                InboxMark(row: row, size: markSize).opacity(past ? 0.6 : 1)
            }
        }
        .lineLimit(1)
        .padding(.vertical, 9)
        .opacity(offline || row.item.later > 0 || row.item.seen ? 0.6 : 1)
        .accessibilityElement(children: .combine)
    }

    @ViewBuilder
    private var end: some View {
        if row.item.later > 0 {
            Text(LaterChoice.when(Date(timeIntervalSince1970: row.item.later / 1000)))
        } else {
            TimelineView(.periodic(from: .now, by: 30)) { tl in
                Text(Lead.ago(past ? row.item.readDate : row.item.date, now: tl.date)).monospacedDigit()
            }
        }
    }

    private var line: String {
        var parts: [String] = []
        if app.inbox.feeds.count > 1 || offline {
            let name = app.inboxComputer(row.computer)
            if offline { parts.append((name + " " + String(localized: "Offline")).trimmingCharacters(in: .whitespaces)) } else if row.computer != app.pairing?.id { parts.append(name) }
        }
        parts.append(Self.about(row, app))
        return parts.joined(separator: " · ")
    }

    /// The words it has, or what it wants, or where it is from.
    static func about(_ row: InboxRow, _ app: AppModel) -> String {
        if row.item.kind == .pr, let pr = row.item.pr { return pr.need.title + " · " + pr.line }
        if !row.item.preview.isEmpty { return flat(row.item.preview) }
        return switch row.item.kind {
        case .approval: String(localized: "Asks for permission")
        case .question, .screen, .expired, .legion, .run: String(localized: "Asks you something")
        case .card: String(localized: "Waits for you to accept it")
        case .failed: String(localized: "Stopped with an error")
        case .reply, .pr: from(row, app)
        }
    }

    /// `Herdr · Codex · alma`.
    static func from(_ row: InboxRow, _ app: AppModel) -> String {
        var parts: [String]
        switch row.item.source {
        case .herdr: parts = [row.item.open.pane.hasPrefix("rx:") ? "Rex" : "Herdr", Lead.agentTitle(row.item.agent)]
        case .bot:
            // Its own chat already has its name for a title.
            let name = app.inboxBot(row)?.name ?? row.item.name
            parts = [name == row.item.name ? String(localized: "Personal bot") : name]
        case .alma:
            parts = ["Alma"]
            if row.item.scheduled { parts.append(String(localized: "Routine")) }
        case .board: parts = [String(localized: "Boards")]
        }
        if row.item.lead { parts.append("Lead") }
        if row.item.project != row.item.title { parts.append(row.item.project) }
        return parts.filter { !$0.isEmpty }.joined(separator: " · ")
    }

    static func flat(_ s: String) -> String { s.split(whereSeparator: \.isNewline).joined(separator: " ") }
}

/// A bot's face, or whose agent it is.
struct InboxMark: View {
    @AppEnvironment private var app
    let row: InboxRow
    let size: CGFloat

    var body: some View {
        if row.item.source == .bot, let bot = app.inboxBot(row) {
            BotAvatarCircle(avatar: bot.avatar, fallback: bot.slug, colorHex: bot.color, size: size)
                .accessibilityLabel(bot.name)
        } else if row.item.scheduled {
            Image(systemName: "alarm")
                .font(.system(size: size * 0.72, weight: .medium))
                .foregroundStyle(Theme.Text.tertiary)
                .frame(width: size, height: size)
                .accessibilityLabel("Routine")
        } else if row.item.source == .board {
            Image(systemName: "rectangle.split.3x1")
                .font(.system(size: size * 0.72, weight: .medium))
                .foregroundStyle(Theme.Text.tertiary)
                .frame(width: size, height: size)
                .accessibilityLabel("Boards")
        } else {
            LeadAgentMark(agent: row.item.source == .herdr ? row.item.agent : "alma", size: size * 0.8)
                .frame(width: size, height: size)
        }
    }
}
