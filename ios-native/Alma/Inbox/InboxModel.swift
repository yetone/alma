// The inbox on the phone (docs/inbox.md): what every paired computer has
// waiting for the user, in one list, and the card being dealt with. The
// computers decide what is in it; this puts their lists together, keeps the
// place in them, and sends back what the user did.

import Foundation
import Observation
import SwiftUI

/// A chat's row, and the computer it is on.
struct InboxRow: Equatable, Identifiable, Sendable {
    let computer: String
    let item: InboxItem
    var id: String { computer + "|" + item.key }
}

/// What the tab wears: how many wait for a decision, or that there is only
/// something to read.
enum InboxBadge: Equatable, Sendable {
    case none, dot
    case count(Int)

    var count: Int { if case .count(let n) = self { n } else { 0 } }

    /// As the system's tab bar draws it. The dot is in the icon
    /// (`InboxTabBadge.dotted`).
    var tab: Text? { if case .count(let n) = self { Text(n, format: .number) } else { nil } }
}

enum InboxPart: Hashable, CaseIterable, Sendable { case decide, review, older, later }

struct InboxParts: Equatable, Sendable {
    var decide: [InboxRow] = []
    var review: [InboxRow] = []
    /// Unread for more than a week.
    var older: [InboxRow] = []
    var later: [InboxRow] = []

    static let oldAfter: Double = 7 * 24 * 3600 * 1000

    subscript(_ p: InboxPart) -> [InboxRow] {
        switch p {
        case .decide: decide
        case .review: review
        case .older: older
        case .later: later
        }
    }

    var isEmpty: Bool { decide.isEmpty && review.isEmpty && older.isEmpty && later.isEmpty }
    var all: [InboxRow] { decide + review + older + later }

    /// Every computer's rows in the order they are dealt with: what has
    /// waited longest first, then the newest replies.
    init(_ rows: [InboxRow] = [], now: Double = 0) {
        for r in rows {
            if r.item.later > 0 {
                later.append(r)
            } else if r.item.group == .decide {
                decide.append(r)
            } else if now - r.item.at > Self.oldAfter {
                older.append(r)
            } else {
                review.append(r)
            }
        }
        func sort(_ a: inout [InboxRow], _ by: (InboxItem, InboxItem) -> Bool) {
            // Two of the same moment keep their order: it never flickers.
            a = a.enumerated().sorted { x, y in
                by(x.element.item, y.element.item) || !by(y.element.item, x.element.item) && x.offset < y.offset
            }.map(\.element)
        }
        sort(&decide) { $0.at < $1.at }
        sort(&review) { $0.at > $1.at }
        sort(&older) { $0.at > $1.at }
        sort(&later) { $0.later < $1.later }
    }
}

/// What was just done, with a way back.
struct InboxUndo: Equatable, Identifiable {
    let id = UUID()
    let text: String
    let undo: @MainActor () -> Void
    /// Something failed: there is no way back to offer.
    var hasWay = true
    static func == (a: InboxUndo, b: InboxUndo) -> Bool { a.id == b.id }
}

@MainActor
@Observable
final class InboxModel {
    private(set) var parts = InboxParts()
    private(set) var badge = InboxBadge.none
    /// A paired computer keeps an inbox: the tab is there. As it was last
    /// time until one has said, so the tab doesn't come in late.
    private(set) var available = UserDefaults.standard.bool(forKey: InboxModel.availableKey)
    /// Computers that can't be reached: their rows can only be looked at.
    private(set) var offline: Set<String> = []
    /// A list came, from a computer or from disk; until then there is no
    /// saying that nothing waits.
    private(set) var loaded = false
    /// Earlier and Later start folded.
    private(set) var unfolded: Set<InboxPart> = []

    // The card on show.
    private(set) var current: InboxRow?
    /// Which of its asks.
    private(set) var askAt = 0
    /// The row left the list without this phone: its card stays, and says so.
    private(set) var elsewhere = false
    /// The answer on its way: whose, and the option (0 for Send, -1 for no
    /// answer).
    private(set) var sending: Sending?
    private(set) var failure: String?
    private(set) var undo: InboxUndo?
    private(set) var details: [String: Detail] = [:]

    struct Sending: Equatable { let ask: String; let option: Int }
    static let noAnswer = -1

    struct Detail: Equatable {
        var at: Double
        var value: InboxDetail?
        var failed: String?
        var busy = false
    }

    /// A reply counts as read once it was on screen this long.
    static let seenAfter: TimeInterval = 1
    /// What a card just come up answers to, so the second tap of a double
    /// tap doesn't allow what the next chat asks.
    static let armedAfter: TimeInterval = 0.45
    private static let availableKey = "inbox.available"

    @ObservationIgnored private(set) var feeds: [String: InboxFeed] = [:]
    @ObservationIgnored private var gone: [String: Int] = [:]
    @ObservationIgnored private var kept: Set<String> = []
    @ObservationIgnored private var place = 0
    @ObservationIgnored private var shownAt = Date.distantPast
    @ObservationIgnored private var want: String?
    @ObservationIgnored private var drafts: [String: LeadAskDraft] = [:]
    @ObservationIgnored private var undoEnds: Task<Void, Never>?
    /// How many chats wait for a decision on a computer, by its own word:
    /// for the number on the app's icon.
    @ObservationIgnored var counted: (_ computer: String, _ n: Int) -> Void = { _, _ in }
    /// What was last counted there, and of which list: a push may have
    /// changed the number since.
    @ObservationIgnored private var toldCount: [String: (rev: Double, n: Int)] = [:]
    /// A coding agent's round was read here: its own list hears of it.
    @ObservationIgnored var paneRead: (_ computer: String, _ pane: String) -> Void = { _, _ in }
    /// Rows that left: what announced them can go.
    @ObservationIgnored var left: ([InboxRow]) -> Void = { _ in }
    @ObservationIgnored var clock: () -> Date = { .now }

    // MARK: The computers

    /// The computers there are now, in the order they are shown.
    func use(_ want: [InboxFeed]) {
        let ids = Set(want.map(\.computer))
        for (id, f) in feeds where !ids.contains(id) || !want.contains(where: { $0 === f }) {
            f.changed = {}
            f.stop()
            feeds[id] = nil
            toldCount[id] = nil
        }
        for f in want where feeds[f.computer] == nil {
            feeds[f.computer] = f
            f.changed = { [weak self] in self?.rebuild() }
            f.start()
        }
        rebuild()
    }

    func resume(proved: (String) -> Bool) {
        for (id, f) in feeds {
            f.recheck()
            if proved(id) { f.redialNow() } else { f.kick() }
        }
        rebuild()
    }

    func refresh() async {
        await withTaskGroup(of: Void.self) { g in
            for f in feeds.values { g.addTask { await f.refreshed() } }
        }
    }

    /// The lists put together again; what is on screen is told only of what
    /// changed.
    func rebuild() {
        let had = parts
        var rows: [InboxRow] = []
        for (id, f) in feeds.sorted(by: { $0.key < $1.key }) {
            for it in f.list?.items ?? [] {
                let r = InboxRow(computer: id, item: it)
                if gone[r.id] == nil { rows.append(r) }
            }
        }
        let now = InboxParts(rows, now: clock().timeIntervalSince1970 * 1000)
        if now != parts { parts = now }
        let off = Set(feeds.values.filter { $0.offline }.map(\.computer))
        if off != offline { offline = off }
        if !loaded, feeds.values.contains(where: { $0.list != nil }) { loaded = true }
        if feeds.values.contains(where: { $0.supported == true }) {
            keep(available: true)
        } else if !feeds.isEmpty, feeds.values.allSatisfy({ $0.supported == false }) {
            keep(available: false)
        }
        let b: InboxBadge = !now.decide.isEmpty ? .count(now.decide.count) : now.review.isEmpty ? .none : .dot
        if b != badge { badge = b }
        for (id, f) in feeds where f.said {
            let rev = f.list?.rev ?? -1, n = now.decide.count { $0.computer == id }
            if let t = toldCount[id], t.rev == rev, t.n == n { continue }
            toldCount[id] = (rev, n)
            counted(id, n)
        }
        settle()
        let still = Set(now.all.map(\.id))
        let went = had.all.filter { !still.contains($0.id) && feeds[$0.computer] != nil }
        if !went.isEmpty { left(went) }
    }

    private func keep(available now: Bool) {
        guard available != now else { return }
        available = now
        UserDefaults.standard.set(now, forKey: Self.availableKey)
    }

    // MARK: The rows

    func isOpen(_ p: InboxPart) -> Bool { p == .decide || p == .review || unfolded.contains(p) }

    func fold(_ p: InboxPart) {
        if unfolded.remove(p) == nil { unfolded.insert(p) }
    }

    /// The rows on show, in the order the cards follow each other.
    var deck: [InboxRow] { InboxPart.allCases.filter(isOpen).flatMap { parts[$0] } }

    /// Where the card is among those of its part, from 1.
    var position: (at: Int, of: Int)? {
        guard let current, !elsewhere else { return nil }
        for p in InboxPart.allCases {
            if let i = parts[p].firstIndex(where: { $0.id == current.id }) { return (i + 1, parts[p].count) }
        }
        return nil
    }

    private func row(_ id: String) -> InboxRow? { parts.all.first { $0.id == id } }

    func canAct(_ r: InboxRow) -> Bool { !offline.contains(r.computer) }

    // MARK: The card

    func open(_ r: InboxRow) {
        if r.id != current?.id { leaveCard() }
        show(row(r.id) ?? r)
    }

    /// By the chat a notification is of, or by a thread it leads that asks.
    /// False when it isn't in the list (yet).
    @discardableResult
    func open(computer: String, ref: String) -> Bool {
        if let r = row(computer + "|" + ref) {
            open(r)
            return true
        }
        for r in parts.all where r.computer == computer {
            guard let i = r.item.asks.firstIndex(where: { $0.ref == ref }) else { continue }
            open(r)
            pickAsk(i)
            return true
        }
        return false
    }

    private func show(_ r: InboxRow) {
        let rows = deck
        place = rows.firstIndex { $0.id == r.id } ?? min(place, rows.count)
        current = r
        askAt = 0
        elsewhere = false
        failure = nil
        shownAt = clock()
        loadDetail(r, ask)
        // The next one is there before it is asked for.
        if place + 1 < rows.count { loadDetail(rows[place + 1], rows[place + 1].item.asks.first) }
    }

    /// The card's page went away.
    func close() {
        leaveCard()
        current = nil
        elsewhere = false
        failure = nil
        askAt = 0
        place = 0
    }

    /// `n` cards on from this one.
    func move(_ n: Int) {
        guard let to = target(n) else { return }
        let at = place
        leaveCard()
        // The one just read is out of the list: the next is in its place.
        guard let r = row(to.id) else { return }
        show(r)
        if place > at + n, n > 0 { place = at + n }
    }

    func canMove(_ n: Int) -> Bool { target(n) != nil }

    /// Something comes up once this one is dealt with.
    var hasMore: Bool { deck.contains { $0.id != current?.id } || (current?.item.asks.count ?? 0) > 1 }

    func part(of r: InboxRow) -> InboxPart? {
        InboxPart.allCases.first { parts[$0].contains { $0.id == r.id } }
    }

    private func target(_ n: Int) -> InboxRow? {
        let rows = deck
        var to = place + n
        if elsewhere, n > 0 { to -= 1 } // the row below is in its place already
        guard rows.indices.contains(to), rows[to].id != current?.id else { return nil }
        return rows[to]
    }

    /// On to the card now in the place of the one dealt with, else the last;
    /// with none left the list is empty.
    private func advance() {
        let rows = deck
        let at = place
        current = nil
        elsewhere = false
        failure = nil
        guard !rows.isEmpty else { askAt = 0; place = 0; return }
        show(rows[min(at, rows.count - 1)])
    }

    /// Goes past a card that was dealt with elsewhere.
    func skip() {
        if elsewhere { advance() }
    }

    /// A reply that was looked at, and not kept, is read.
    private func leaveCard() {
        guard let r = current, !elsewhere, r.item.group == .review, r.item.later == 0, !kept.contains(r.id),
              clock().timeIntervalSince(shownAt) >= Self.seenAfter,
              details[Self.detailID(r, nil)]?.value != nil else { return }
        read([r])
    }

    /// Follows the card through a change of the list: nothing moves under
    /// the user's eyes.
    private func settle() {
        if let w = want, let r = row(w) {
            want = nil
            if let p = InboxPart.allCases.first(where: { parts[$0].contains { $0.id == w } }), !isOpen(p) { unfolded.insert(p) }
            show(r)
            return
        }
        guard let cur = current else { return }
        if let r = row(cur.id) {
            if let i = deck.firstIndex(where: { $0.id == r.id }) { place = i }
            if elsewhere { elsewhere = false }
            if r != cur {
                current = r
                if askAt >= r.item.asks.count { askAt = 0 }
                loadDetail(r, ask)
            }
        } else if sending == nil, gone[cur.id] == nil {
            if !elsewhere { elsewhere = true }
            place = min(place, deck.count)
        }
    }

    /// The ask on the card.
    var ask: InboxAsk? {
        guard let asks = current?.item.asks, asks.indices.contains(askAt) else { return nil }
        return asks[askAt]
    }

    func pickAsk(_ i: Int) {
        guard let r = current, r.item.asks.indices.contains(i), i != askAt else { return }
        askAt = i
        failure = nil
        loadDetail(r, ask)
    }

    func draft(_ k: InboxAsk, on r: InboxRow) -> LeadAskDraft? { drafts[r.computer + "|" + k.id] }
    func keep(_ d: LeadAskDraft, of k: InboxAsk, on r: InboxRow) { drafts[r.computer + "|" + k.id] = d }

    // MARK: What a row's chat said

    /// The row's own chat, or the thread it leads that asks.
    static func detailID(_ r: InboxRow, _ k: InboxAsk?) -> String {
        r.id + "|" + (k.map { $0.ref == r.item.key ? "" : $0.ref } ?? "")
    }

    /// What the card shows of its chat.
    var detail: Detail? { current.flatMap { details[Self.detailID($0, ask)] } }

    func loadDetail(_ r: InboxRow, _ k: InboxAsk?, again: Bool = false) {
        let id = Self.detailID(r, k)
        let had = details[id]
        if had?.busy == true || (had?.at == r.item.at && !again) { return }
        guard let api = feeds[r.computer]?.api else { return }
        if details.count >= 60 {
            let shown = Set(parts.all.map(\.id))
            details = details.filter { d in shown.contains { d.key.hasPrefix($0 + "|") } }
        }
        details[id] = Detail(at: r.item.at, value: had?.value, busy: true)
        Task {
            do {
                let v = try await api.item(key: r.item.key, ref: k?.ref)
                details[id] = Detail(at: r.item.at, value: v)
            } catch {
                details[id] = Detail(at: r.item.at, value: details[id]?.value, failed: error.localizedDescription)
            }
        }
    }

    // MARK: What the user does

    /// Rows that leave the list at once, and what tells their computers.
    private func act(_ rows: [InboxRow], hide: Bool = true, _ send: @escaping @Sendable (InboxAPI, [String]) async throws -> InboxList?) {
        if hide {
            for r in rows { gone[r.id, default: 0] += 1 }
            rebuild()
        }
        for (computer, mine) in Dictionary(grouping: rows, by: \.computer) {
            guard let feed = feeds[computer] else { continue }
            Task {
                var why: (any Error)?
                do {
                    feed.take(try await send(feed.api, mine.map(\.item.key)))
                } catch {
                    why = error
                    feed.take((error as? InboxRefused)?.list)
                }
                if hide {
                    for r in mine {
                        gone[r.id, default: 1] -= 1
                        if gone[r.id] ?? 0 <= 0 { gone[r.id] = nil }
                    }
                }
                rebuild()
                if let why { say(Self.words(why)) }
            }
        }
    }

    static func words(_ e: any Error) -> String {
        if let r = e as? InboxRefused, r.movedOn {
            return String(localized: "lead.askChanged", defaultValue: "The question has changed. Nothing was sent.")
        }
        let why = e.localizedDescription
        return String(localized: "Not sent: \(why)")
    }

    /// Marks replies as read.
    private func read(_ rows: [InboxRow]) {
        guard !rows.isEmpty else { return }
        for r in rows {
            kept.remove(r.id)
            if !r.item.open.pane.isEmpty { paneRead(r.computer, r.item.open.pane) }
        }
        let at = rows.map(\.item.at).max() ?? 0
        act(rows) { api, keys in try await api.read(keys, at: at) }
        let title = Self.short(rows[0].item.name)
        let text = rows.count == 1
            ? String(localized: "“\(title)” read")
            : String(localized: "\(rows.count) read")
        let back = current?.id
        say(text) { [weak self] in
            guard let self else { return }
            for r in rows { self.kept.insert(r.id) }
            if back != nil, rows.count == 1 { self.want = rows[0].id }
            self.act(rows, hide: false) { api, keys in try await api.read(keys, unread: true) }
        }
    }

    /// Done: the reply on the card, or a row's.
    func done(_ r: InboxRow) {
        guard r.item.group == .review, canAct(r) else { return }
        let onCard = r.id == current?.id
        read([r])
        if onCard { advance() }
    }

    /// Everything there is to read, the older ones too when they are on show.
    func readAll() {
        read((parts.review + (isOpen(.older) ? parts.older : [])).filter(canAct))
    }

    /// Leaving the card won't read it.
    func keepUnread(_ r: InboxRow) {
        kept.insert(r.id)
        if r.id == current?.id, canMove(1) { move(1) }
    }

    func later(_ r: InboxRow, until: Date) {
        guard canAct(r) else { return }
        let onCard = r.id == current?.id
        act([r]) { api, keys in try await api.later(keys, until: until) }
        let when = LaterChoice.when(until, now: clock())
        say(String(localized: "Moved to Later · \(when)")) { [weak self] in
            if onCard { self?.want = r.id }
            self?.wake(r)
        }
        if onCard { advance() }
    }

    /// Back from Later.
    func wake(_ r: InboxRow) {
        act([r], hide: false) { api, keys in try await api.later(keys, until: nil) }
    }

    /// The card has been up long enough for a tap to be meant for it.
    var armed: Bool { clock().timeIntervalSince(shownAt) >= Self.armedAfter }

    /// Sends the answer to `k`. The card stays until the computer has it.
    func answer(_ k: InboxAsk, _ answers: [LeadAskAnswer], option: Int) async -> Bool {
        await settleAsk(k, option) { try await $0.answer(ref: k.ref, ask: k.askID, answers: answers) }
    }

    /// Leaves `k` without an answer.
    func dismiss(_ k: InboxAsk) async -> Bool {
        await settleAsk(k, Self.noAnswer) { try await $0.dismiss(ref: k.ref, ask: k.askID) }
    }

    private func settleAsk(_ k: InboxAsk, _ option: Int, _ send: (InboxAPI) async throws -> InboxList?) async -> Bool {
        guard sending == nil, let r = current, armed, canAct(r), let feed = feeds[r.computer] else { return false }
        sending = Sending(ask: k.id, option: option)
        failure = nil
        do {
            let v = try await send(feed.api)
            drafts[r.computer + "|" + k.id] = nil
            // Still `sending`: the row leaving isn't "elsewhere".
            feed.take(v)
            sending = nil
            guard current?.id == r.id else { return true }
            // The same chat's next question comes in its place.
            if let now = row(r.id), now.item.group == .decide, now.item.later == 0 {
                show(now)
            } else {
                advance()
            }
            return true
        } catch {
            sending = nil
            feed.take((error as? InboxRefused)?.list)
            rebuild()
            if current?.id == r.id { failure = Self.words(error) } else { say(Self.words(error)) }
            feed.refresh()
            return false
        }
    }

    // MARK: Read somewhere else in the app

    /// A chat opened on its own page was read there.
    func seen(computer: String, key: String) {
        guard let r = row(computer + "|" + key), r.item.group == .review, gone[r.id] == nil else { return }
        let at = r.item.at
        act([r]) { api, keys in try await api.read(keys, at: at) }
    }

    // MARK: Words over the foot

    private func say(_ text: String, undo way: (@MainActor () -> Void)? = nil) {
        let u = InboxUndo(text: text, undo: { [weak self] in
            self?.undo = nil
            way?()
        }, hasWay: way != nil)
        undo = u
        undoEnds?.cancel()
        undoEnds = Task { [weak self] in
            try? await Task.sleep(for: .seconds(4))
            guard !Task.isCancelled, self?.undo == u else { return }
            self?.undo = nil
        }
    }

    static func short(_ title: String) -> String { title.count > 32 ? title.prefix(31) + "…" : title }
}
