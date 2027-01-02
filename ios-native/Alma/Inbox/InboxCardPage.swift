// One chat of the inbox at a time: what the user asked for, what was said,
// and at the foot what it waits for. Once it is dealt with the next one
// takes its place, so a morning's worth goes by like a deck of cards.

import SwiftUI

/// Keeps a stack and the card in it together: the card's page gone, its chat
/// is let go (a reply that was looked at is read); no chat left, its page goes.
struct InboxCardFollows: ViewModifier {
    @AppEnvironment private var app
    @Binding var path: [String]
    /// What is left once the last one is dealt with.
    let root: [String]

    func body(content: Content) -> some View {
        content
            .onChange(of: path) { was, now in
                if was.contains(InboxRoute.card), !now.contains(InboxRoute.card) {
                    app.inbox.close()
                } else if now.last == InboxRoute.card, app.inbox.current == nil {
                    path = root
                }
            }
            .onChange(of: app.inbox.current == nil) { _, none in
                if none, path.last == InboxRoute.card { path = root }
            }
    }
}

struct InboxCardPage: View {
    @AppEnvironment private var app
    @Environment(\.chatHeaderInPage) private var headerInPage
    @Environment(\.accessibilityReduceMotion) private var still
    /// The last one dealt with, while its page goes away.
    @State private var held: InboxRow?
    @State private var back = false
    /// The card whose name was scrolled off the page: the bar has it then.
    @State private var unnamed: String?

    private var inbox: InboxModel { app.inbox }

    var body: some View {
        let row = inbox.current ?? held
        let ask = inbox.ask
        let id = row.map(cardID) ?? ""
        ZStack {
            Theme.Surface.background.ignoresSafeArea()
            if let row {
                InboxCard(row: row, ask: ask) { unnamed = $0 ? id : nil }
                    .id(id)
                    .transition(turn)
            }
        }
        .animation(Motion.enter, value: id)
        .overlay(alignment: .bottom) { InboxToast().padding(.bottom, toastFoot(row)) }
        .headerInPage(headerInPage) { header(row) }
        // Its name is in the page; the bar says how far along this is, and
        // the name once that is scrolled away.
        .navigationTitle(headerInPage ? row?.item.name ?? "" : "")
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            if !headerInPage, let row {
                ToolbarItem(placement: .principal) { place(barName(row)) }
                ToolbarItemGroup(placement: .topBarTrailing) { buttons(row) }
            }
        }
        .onChange(of: inbox.current, initial: true) { _, now in if let now { held = now } }
        // Back from the chat, which was read or answered there.
        .onAppear { if inbox.elsewhere { inbox.skip() } }
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("inboxCard")
    }

    /// The next one comes from the right, the one before from the left.
    private var turn: AnyTransition {
        if still { return .opacity }
        let by: CGFloat = back ? -36 : 36
        return .asymmetric(insertion: .offset(x: by).combined(with: .opacity), removal: .offset(x: -by).combined(with: .opacity))
    }

    // MARK: Its top

    private func header(_ row: InboxRow?) -> some View {
        HStack(spacing: 8) {
            PageHeaderBack()
            if let row {
                place(barName(row)).padding(.leading, 4)
                Spacer(minLength: 8)
                PageHeaderGroup { buttons(row) }
            } else {
                Spacer(minLength: 0)
            }
        }
    }

    private func cardID(_ row: InboxRow) -> String { row.place(inbox.ask) }
    private func barName(_ row: InboxRow) -> String? { unnamed == cardID(row) ? row.item.name : nil }

    private func place(_ name: String?) -> some View {
        ZStack {
            if let name {
                Text(verbatim: name)
                    .font(.subheadline.weight(.medium))
                    .foregroundStyle(Theme.Text.primary)
                    .lineLimit(1)
                    .accessibilityIdentifier("inboxBarTitle")
                    .transition(.opacity)
            } else if let p = inbox.position {
                Text(verbatim: "\(p.at) / \(p.of)")
                    .font(.subheadline)
                    .monospacedDigit()
                    .foregroundStyle(Theme.Text.secondary)
                    .contentTransition(.numericText())
                    .lineLimit(1)
                    .accessibilityIdentifier("inboxPosition")
                    .transition(.opacity)
            }
        }
        .animation(Motion.snappy, value: name == nil)
    }

    @ViewBuilder
    private func buttons(_ row: InboxRow) -> some View {
        Button {
            Haptics.selection()
            app.openInboxChat(row, ask: inbox.ask)
        } label: { Label(row.item.openTitle, systemImage: "arrow.up.right") }
            .inboxGlyph(headerInPage)
            .accessibilityIdentifier("inboxOpenChat")
        Menu {
            Button { move(-1) } label: { Label(String(localized: "inbox.previous", defaultValue: "Previous"), systemImage: "chevron.left") }
                .disabled(!inbox.canMove(-1))
            Button { move(1) } label: { Label(String(localized: "inbox.next", defaultValue: "Next"), systemImage: "chevron.right") }
                .disabled(!inbox.canMove(1))
            if inbox.canAct(row), !inbox.elsewhere {
                if row.item.group != .past || row.item.back { Divider() }
                if row.item.group == .past {
                    if row.item.back {
                        Button { inbox.putBack(row) } label: {
                            Label(String(localized: "inbox.putBack", defaultValue: "Put Back in Inbox"), systemImage: "arrow.uturn.backward")
                        }
                    }
                } else if row.item.later > 0 {
                    Button { withAnimation(Motion.snappy) { inbox.wake(row) } } label: { Label("Back to List", systemImage: "arrow.uturn.backward") }
                } else {
                    InboxLaterMenu(row: row)
                }
                if row.item.group == .review {
                    Button { back = false; inbox.keepUnread(row) } label: { Label("Keep Unread", systemImage: "envelope.badge") }
                }
            }
        } label: { Label("More", systemImage: "ellipsis") }
            .inboxGlyph(headerInPage)
            .accessibilityIdentifier("inboxMore")
    }

    /// Over the page's own buttons.
    private func toastFoot(_ row: InboxRow?) -> CGFloat {
        guard let it = row?.item, it.group != .decide else { return 12 }
        if it.group == .past { return it.back || inbox.elsewhere ? 72 : 12 }
        return it.card == nil || inbox.elsewhere ? 72 : it.source == .board ? 124 : 152
    }

    private func move(_ n: Int) {
        Haptics.selection()
        back = n < 0
        inbox.move(n)
        if n < 0 { Task { back = false } }
    }
}

private extension View {
    @ViewBuilder
    func inboxGlyph(_ inPage: Bool) -> some View {
        if inPage { pageHeaderGlyph() } else { self }
    }
}

/// One chat, and one of its asks.
private struct InboxCard: View {
    @AppEnvironment private var app
    let row: InboxRow
    let ask: InboxAsk?
    /// Its name went off the top of the page, or came back.
    let nameLeft: (Bool) -> Void
    @State private var titleFoot = TitleFoot()
    @Environment(\.openURL) private var openURL
    @State private var askHeight: CGFloat = 0

    private static let gap: CGFloat = 16

    private var inbox: InboxModel { app.inbox }
    private var detail: InboxModel.Detail? { inbox.details[InboxModel.detailID(row, ask)] }
    private var decides: Bool { row.item.group == .decide }
    /// Read, or dealt with: there is only the way back.
    private var past: Bool { row.item.group == .past }
    private var gone: Bool { inbox.elsewhere && inbox.current?.id == row.id }
    private var acts: Bool { inbox.canAct(row) }

    var body: some View {
        // The page's height is had in the same pass: a state set from it comes a
        // pass late, and the card would open scrolled off its top for that one.
        GeometryReader { page in
            ScrollViewReader { proxy in
                ScrollView(.vertical) {
                    VStack(alignment: .leading, spacing: Self.gap) {
                        words
                        if decides {
                            Spacer(minLength: 0)
                            waits(page.size.height)
                                .id("ask")
                                .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { askHeight = $0 }
                        }
                    }
                    .padding(.horizontal, 20)
                    .padding(.top, 8)
                    .padding(.bottom, 16)
                    .frame(maxWidth: .infinity, minHeight: page.size.height, alignment: .topLeading)
                    .inboxColumn()
                }
                // What it waits for is at the foot, where the thumb is, and what
                // led to it above.
                .defaultScrollAnchor(decides ? .bottom : nil)
                .scrollDismissesKeyboard(.interactively)
                // An ask longer than the page is read from its top.
                .onChange(of: askHeight > page.size.height && page.size.height > 0) { _, long in
                    if long { proxy.scrollTo("ask", anchor: .top) }
                }
            }
        }
        .safeAreaInset(edge: .bottom, spacing: 0) {
            if past, !gone {
                if row.item.back { foot }
            } else if gone || !decides && row.item.card == nil {
                foot
            } else if !decides, let card = row.item.card {
                cardFoot(card)
            }
        }
        .safeAreaInset(edge: .bottom, alignment: .trailing, spacing: 0) {
            if HideKeyboardButton.shows {
                HideKeyboardButton(identifier: "inboxHideKeyboard")
                    .padding(.trailing, 16)
                    .padding(.bottom, 8)
            }
        }
        .animation(Motion.snappy, value: HideKeyboardButton.shows)
    }

    // MARK: What was said

    @ViewBuilder
    private var words: some View {
        VStack(alignment: .leading, spacing: Self.gap) {
            VStack(alignment: .leading, spacing: 3) {
                Text(row.item.name)
                    .font(.title3.weight(.semibold))
                    .foregroundStyle(Theme.Text.primary)
                    .lineLimit(2)
                    .accessibilityAddTraits(.isHeader)
                    .accessibilityIdentifier("inboxTitle")
                    .onGeometryChange(for: CGFloat.self) { $0.frame(in: .scrollView(axis: .vertical)).maxY } action: { titleFoot.moved(to: $0, nameLeft) }
                TimelineView(.periodic(from: .now, by: 30)) { tl in
                    Text(verbatim: from + " · " + when(tl.date)).monospacedDigit()
                }
                .font(.footnote)
                .foregroundStyle(Theme.Text.secondary)
                .lineLimit(1)
            }
            if gone {
                Text("No longer in the inbox")
                    .font(.footnote)
                    .foregroundStyle(Theme.Text.secondary)
            } else if !acts {
                Label(String(localized: "\(app.inboxComputer(row.computer)) can't be reached. This is as it was last seen."), systemImage: "wifi.slash")
                    .font(.footnote)
                    .foregroundStyle(Theme.Text.secondary)
            }
            if let pr = row.item.pr {
                InboxPRRow(pr: pr) { if let url = URL(string: pr.url) { openURL(url) } }
            }
            if let d = detail?.value {
                if !d.you.isEmpty, d.you != row.item.name { yours(d.you) }
                if !d.says.isEmpty {
                    if InboxChatRow.flat(d.says) != asked { MarkdownText(text: d.says) }
                } else if row.item.kind == .reply || row.item.kind == .failed {
                    // A turn that ended without a word says so: a blank page
                    // looks like one that is still to come.
                    Text(row.item.kind == .failed ? "Stopped with an error" : "It finished without saying anything.")
                        .foregroundStyle(Theme.Text.secondary)
                        .accessibilityIdentifier("inboxSilent")
                }
                if row.item.pr == nil, let pr = d.pr, pr.number > 0 {
                    LeadPRRow(pr: pr, failed: false, hugs: true) { openURL(pr.url) }
                }
            } else if let why = detail?.failed {
                if !row.item.preview.isEmpty { early }
                HStack(spacing: 10) {
                    Text(why).font(.footnote).foregroundStyle(Theme.Text.secondary)
                    Button("Retry") { inbox.loadDetail(row, ask, again: true) }
                        .font(.footnote.weight(.semibold))
                        .foregroundStyle(Theme.accent)
                        .buttonStyle(.pressable)
                }
            } else {
                early
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    /// What the person asked, in the chat's own bubble.
    private func yours(_ text: String) -> some View {
        HStack(spacing: 0) {
            Spacer(minLength: 48)
            Text(text)
                .font(.subheadline)
                .foregroundStyle(Theme.Bubble.userText)
                .lineLimit(3)
                .padding(.horizontal, 14)
                .padding(.vertical, 9)
                .background(Theme.Bubble.user, in: RoundedRectangle(cornerRadius: Theme.Radius.bubble, style: .continuous))
                .accessibilityIdentifier("inboxYou")
        }
    }

    /// The question is on the card below: its words aren't said twice.
    private var asked: String { decides ? ask?.ask?.line ?? "" : "" }

    /// The list's words, until the chat's come.
    @ViewBuilder
    private var early: some View {
        if row.item.preview.isEmpty || row.item.kind == .pr, !decides {
            Spinner(size: .small).frame(maxWidth: .infinity).padding(.top, 48)
        } else if InboxChatRow.about(row, app) != asked {
            Text(InboxChatRow.about(row, app)).foregroundStyle(Theme.Text.secondary)
        }
    }

    /// Since when it waits, or when it was read.
    private func when(_ now: Date) -> String {
        guard past else { return Lead.ago(row.item.date, now: now) }
        return String(localized: "inbox.read", defaultValue: "Read") + " " + Lead.ago(row.item.readDate, now: now)
    }

    private var from: String {
        var parts = [InboxChatRow.from(row, app)]
        if app.inbox.feeds.count > 1, row.computer != app.pairing?.id { parts.append(app.inboxComputer(row.computer)) }
        return parts.joined(separator: " · ")
    }

    // MARK: What it waits for

    /// What it is about takes a third of the page at most, so the answers are
    /// there when it opens.
    private func waits(_ page: CGFloat) -> some View {
        VStack(alignment: .leading, spacing: 10) {
            if let k = ask {
                whose(k)
                if k.expired, !k.readOnly {
                    note("That turn is over. Your answer goes out as a new message.")
                }
                if let a = k.ask, !k.readOnly {
                    LeadAskCard(ask: a, sending: sending(k), draft: inbox.draft(k, on: row), sendTitle: sendTitle, known: row.item.name,
                                aboutRoom: max(120, page * 0.3), kept: { inbox.keep($0, of: k, on: row) }) { answers, n in
                        send { await inbox.answer(k, answers, option: n) }
                    }
                    .disabled(!acts || gone)
                    .opacity(acts && !gone ? 1 : 0.5)
                } else {
                    note(k.readOnly ? "That turn is over, so this can no longer be answered." : "This one can only be answered in its chat.")
                    openChat
                }
            } else {
                note("This one can only be answered in its chat.")
                openChat
            }
            if let failure = inbox.failure {
                Label(failure, systemImage: "exclamationmark.triangle.fill")
                    .font(.caption)
                    .foregroundStyle(Theme.Text.destructive)
                    .accessibilityIdentifier("inboxFailure")
            }
            if !gone { ways }
        }
        .animation(Motion.snappy, value: inbox.failure)
    }

    /// The thread that asks, when it isn't the chat itself, and which of
    /// several asks this is.
    @ViewBuilder
    private func whose(_ k: InboxAsk) -> some View {
        let n = row.item.asks.count
        if !k.from.isEmpty || n > 1 {
            HStack(spacing: 8) {
                Text(k.from.joined(separator: " › "))
                    .lineLimit(1)
                    .truncationMode(.head)
                Spacer(minLength: 8)
                if n > 1 {
                    let at = row.item.asks.firstIndex { $0.id == k.id } ?? 0
                    HStack(spacing: 0) {
                        pager("chevron.left", at - 1, of: n)
                        Text(verbatim: "\(at + 1) / \(n)").monospacedDigit()
                        pager("chevron.right", at + 1, of: n)
                    }
                }
            }
            .font(.footnote.weight(.medium))
            .foregroundStyle(Theme.Text.secondary)
        }
    }

    private func pager(_ symbol: String, _ to: Int, of n: Int) -> some View {
        Button {
            Haptics.selection()
            inbox.pickAsk(to)
        } label: {
            Image(systemName: symbol).font(.system(size: 12, weight: .semibold))
                .frame(width: 36, height: 32)
                .contentShape(Rectangle())
        }
        .buttonStyle(.pressable)
        .disabled(!(0 ..< n).contains(to))
        .opacity((0 ..< n).contains(to) ? 1 : 0.35)
        .accessibilityLabel(symbol == "chevron.left" ? Text(String(localized: "inbox.previous", defaultValue: "Previous")) : Text(String(localized: "inbox.next", defaultValue: "Next")))
    }

    private func note(_ s: LocalizedStringKey) -> some View {
        Text(s).font(.footnote).foregroundStyle(Theme.Text.secondary).fixedSize(horizontal: false, vertical: true)
    }

    private var openChat: some View {
        Button {
            Haptics.selection()
            app.openInboxChat(row, ask: ask)
        } label: { InboxCapsule(title: Text("Open Chat"), filled: false) }
            .buttonStyle(.pressable)
    }

    /// Leaving it for now, or without an answer.
    private var ways: some View {
        HStack(spacing: 0) {
            // An approval is allowed or denied: there is no third way.
            if let k = ask, !k.isApproval, acts {
                Button {
                    send { await inbox.dismiss(k) }
                } label: {
                    HStack(spacing: 6) {
                        if inbox.sending == .init(ask: k.id, option: InboxModel.noAnswer) { Spinner(size: .mini) }
                        Text("Don't Answer")
                    }
                    .frame(minHeight: 44)
                    .contentShape(Rectangle())
                }
                .accessibilityIdentifier("inboxDismiss")
            }
            Spacer(minLength: 12)
            if inbox.canMove(1) {
                Button {
                    Haptics.selection()
                    inbox.move(1)
                } label: {
                    Text("Skip").frame(minHeight: 44).contentShape(Rectangle())
                }
                .accessibilityIdentifier("inboxSkip")
            }
        }
        .font(.subheadline)
        .foregroundStyle(Theme.Text.secondary)
        .buttonStyle(.pressable)
        // On the line of the card's own words.
        .padding(.horizontal, 22)
        .disabled(inbox.sending != nil)
    }

    private var sendTitle: String {
        inbox.hasMore ? String(localized: "Send, Then the Next") : String(localized: "Send")
    }

    private func sending(_ k: InboxAsk) -> Int? {
        guard let s = inbox.sending else { return nil }
        // Another way out is on its way: the card is still, with no spinner.
        return s.ask == k.id && s.option != InboxModel.noAnswer ? s.option : InboxModel.noAnswer
    }

    private func send(_ go: @escaping @MainActor () async -> Bool) {
        // The second tap of a double tap isn't meant for the card that just
        // came up.
        guard inbox.armed, inbox.sending == nil else { return }
        hideKeyboard()
        Haptics.impact(.rigid)
        Task { Haptics.notify(await go() ? .success : .error) }
    }

    // MARK: Its foot, where there is only something to read

    private func cardFoot(_ card: InboxBoardCard) -> some View {
        InboxCardFoot(card: card, name: name(of: card), next: inbox.hasMore, acts: acts,
                      busy: inbox.sending?.ask == InboxModel.work(card), failure: inbox.failure,
                      words: inbox.missing(on: row),
                      typed: { inbox.keep(missing: $0, on: row) },
                      keep: { Haptics.selection(); hideKeyboard(); inbox.done(row) },
                      accept: { send { await inbox.accept(card) } },
                      sendBack: { text in send { await inbox.sendBack(card, text) } })
    }

    /// Where the page is a chat's, the card is named: its board, and its
    /// title where that isn't the chat's.
    private func name(of card: InboxBoardCard) -> String {
        guard row.item.source != .board else { return "" }
        return [card.board, card.title == row.item.name ? "" : card.title].filter { !$0.isEmpty }.joined(separator: " · ")
    }

    private var foot: some View {
        HStack(spacing: 10) {
            if gone {
                Button {
                    Haptics.selection()
                    inbox.skip()
                } label: { InboxCapsule(title: Text(inbox.waiting.isEmpty ? String(localized: "Back to List") : String(localized: "inbox.next", defaultValue: "Next"))) }
                    .accessibilityIdentifier("inboxNext")
            } else if past {
                Button {
                    Haptics.selection()
                    inbox.putBack(row)
                } label: { InboxCapsule(title: Text(String(localized: "inbox.putBack", defaultValue: "Put Back in Inbox")), filled: false) }
                    .disabled(!acts)
                    .opacity(acts ? 1 : 0.4)
                    .accessibilityIdentifier("inboxPutBack")
            } else {
                Button {
                    Haptics.selection()
                    inbox.done(row)
                } label: { InboxCapsule(title: Text(inbox.hasMore ? "Done, Then the Next" : "Done")) }
                    .disabled(!acts)
                    .opacity(acts ? 1 : 0.4)
                    .accessibilityIdentifier("inboxDone")
            }
        }
        .buttonStyle(.pressable)
        .padding(.horizontal, 20)
        .padding(.top, 8)
        .padding(.bottom, 12)
        .inboxColumn()
        .background(Theme.Surface.background)
    }
}

/// Where the foot of a card's name stands. Not state: each point of a scroll
/// would draw the card again.
@MainActor
private final class TitleFoot {
    private var y: CGFloat = 1
    private var left = false

    /// Told once the layout is over. As a card opens, one pass has the name
    /// above the page and then in it, and a change of state on the first of
    /// the two loses the second.
    func moved(to y: CGFloat, _ tell: @escaping (Bool) -> Void) {
        self.y = y
        guard (y <= 0) != left else { return }
        Task {
            let now = self.y <= 0
            guard now != left else { return }
            left = now
            tell(now)
        }
    }
}

/// The pull request that waits, and what it waits for; a tap opens it.
struct InboxPRRow: View {
    let pr: InboxPR
    let open: () -> Void

    var body: some View {
        Button {
            Haptics.selection()
            open()
        } label: {
            HStack(spacing: 8) {
                Image(systemName: "arrow.triangle.pull")
                    .font(.footnote.weight(.semibold))
                    .foregroundStyle(Theme.Text.secondary)
                    .accessibilityHidden(true)
                if pr.number > 0 {
                    Text(verbatim: "#\(pr.number)")
                        .font(.subheadline)
                        .monospacedDigit()
                        .foregroundStyle(Theme.Text.secondary)
                        .fixedSize()
                }
                Text(pr.title)
                    .font(.subheadline)
                    .foregroundStyle(Theme.Text.primary)
                    .lineLimit(1)
                Spacer(minLength: 4)
                Text(pr.need.title)
                    .font(.footnote.weight(.medium))
                    .foregroundStyle(pr.need.broken ? Theme.Text.destructive : Theme.Text.secondary)
                    .fixedSize()
                Image(systemName: "arrow.up.right")
                    .font(.caption2.weight(.semibold))
                    .foregroundStyle(Theme.Text.tertiary)
                    .accessibilityHidden(true)
            }
            .padding(.horizontal, 12)
            .frame(minHeight: 44)
            .background(Theme.Text.primary.opacity(0.05), in: RoundedRectangle(cornerRadius: 14, style: .continuous))
            .contentShape(RoundedRectangle(cornerRadius: 14, style: .continuous))
        }
        .buttonStyle(.pressable)
        .accessibilityIdentifier("inboxPR")
    }
}

/// A board card is accepted here, or goes back to its agent once what is
/// still missing is written down.
private struct InboxCardFoot: View {
    let card: InboxBoardCard
    let name: String
    let next: Bool
    let acts: Bool
    let busy: Bool
    let failure: String?
    let typed: (String) -> Void
    let keep: () -> Void
    let accept: () -> Void
    let sendBack: (String) -> Void
    @State private var words: String

    init(card: InboxBoardCard, name: String, next: Bool, acts: Bool, busy: Bool, failure: String?, words: String,
         typed: @escaping (String) -> Void, keep: @escaping () -> Void, accept: @escaping () -> Void,
         sendBack: @escaping (String) -> Void) {
        self.card = card
        self.name = name
        self.next = next
        self.acts = acts
        self.busy = busy
        self.failure = failure
        self.typed = typed
        self.keep = keep
        self.accept = accept
        self.sendBack = sendBack
        _words = State(initialValue: words)
    }

    private var said: String { words.trimmingCharacters(in: .whitespacesAndNewlines) }

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            if let failure {
                Label(failure, systemImage: "exclamationmark.triangle.fill")
                    .font(.caption)
                    .foregroundStyle(Theme.Text.destructive)
                    .accessibilityIdentifier("inboxFailure")
            }
            if !name.isEmpty {
                Label { Text(verbatim: name) } icon: { Image(systemName: "rectangle.split.3x1") }
                    .font(.footnote)
                    .foregroundStyle(Theme.Text.secondary)
                    .lineLimit(1)
                    .accessibilityIdentifier("inboxCardName")
            }
            TextField("Send back: what’s still missing?", text: $words, axis: .vertical)
                .lineLimit(1...5)
                .font(.subheadline)
                .foregroundStyle(Theme.Text.primary)
                .answersOnReturn(secret: false) { if !said.isEmpty, acts, !busy { sendBack(said) } }
                .accessibilityIdentifier("inboxSendBack")
                .padding(.horizontal, 14)
                .padding(.vertical, 11)
                .background(Theme.Text.primary.opacity(0.05), in: RoundedRectangle(cornerRadius: 14, style: .continuous))
                .onChange(of: words) { _, now in typed(now) }
            HStack(spacing: 10) {
                Button(action: keep) { InboxCapsule(title: Text("Keep in Review"), filled: false) }
                    .accessibilityIdentifier("inboxKeep")
                Button { if said.isEmpty { accept() } else { sendBack(said) } } label: {
                    InboxCapsule(title: Text(said.isEmpty ? "Accept" : "Send Back"), busy: busy)
                }
                .accessibilityIdentifier("inboxAccept")
            }
            .buttonStyle(.pressable)
        }
        .disabled(!acts || busy)
        .opacity(acts ? 1 : 0.4)
        .padding(.horizontal, 20)
        .padding(.top, 8)
        .padding(.bottom, 12)
        .inboxColumn()
        .background(Theme.Surface.background)
    }
}

private struct InboxCapsule: View {
    let title: Text
    var filled = true
    var busy = false

    var body: some View {
        title
            .opacity(busy ? 0 : 1)
            .overlay { if busy { Spinner(size: .small, tint: filled ? Theme.Surface.background : Theme.Text.primary) } }
            .font(.subheadline.weight(.semibold))
            .foregroundStyle(filled ? Theme.Surface.background : Theme.Text.primary)
            .frame(maxWidth: .infinity)
            .frame(height: 44)
            .background(Theme.Text.primary.opacity(filled ? 1 : 0.08), in: Capsule())
            .contentShape(Capsule())
    }
}

private extension View {
    /// A card's page and its foot: no wider than its lines read well.
    func inboxColumn() -> some View { frame(maxWidth: 720).frame(maxWidth: .infinity) }
}
