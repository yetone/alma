// Quota left: what each subscription's login on the computer still has, as
// the foot of the desktop's sidebar shows it (quota_glance.go; X: @Karmiator,
// #236). The computer keeps the figures (GET /api/quotas) and asks the
// vendors again when told to (POST /api/quotas/refresh, at most every 20 s).
// Android's twin is settings/QuotaPage.kt.

import SwiftUI

/// One login's windows, as the computer lists it.
struct QuotaAccount: Identifiable, Equatable, Sendable {
    struct Window: Equatable, Sendable {
        let name: String
        /// Several windows that belong together ("Gemini", "Claude").
        let group: String
        /// Percent used, 0 to 100.
        let used: Double
        /// The vendor's own words in place of a share ("12 left").
        let text: String
        /// The vendor's own count beside the share ("7.48 / 50").
        let display: String
        let unlimited: Bool
        let resetsAt: Date?

        init?(_ j: JSONValue) {
            guard let name = j["name"]?.string, !name.isEmpty else { return nil }
            self.name = name
            group = j["group"]?.string ?? ""
            used = j["used"]?.double ?? 0
            text = j["text"]?.string ?? ""
            display = j["display"]?.string ?? ""
            unlimited = j["unlimited"]?.bool ?? false
            resetsAt = j["resetsAt"]?.string.flatMap(QuotaAccount.date)
        }

        /// Percent left; nil where the vendor gives no share.
        var left: Double? { text.isEmpty && !unlimited ? min(100, max(0, 100 - used)) : nil }

        /// A window of one model only ("7 days · Fable").
        var ofOneModel: Bool { name.contains(" · ") }
    }

    let id: String
    let provider: String
    let name: String
    /// What the person calls this login, else its account.
    let login: String
    let plan: String
    let balance: String
    /// When the figures are from, if not from now.
    let asOf: Date?
    /// Windows of a group side by side.
    let windows: [Window]

    init?(_ j: JSONValue) {
        guard let id = j["id"]?.string, !id.isEmpty else { return nil }
        self.id = id
        provider = j["provider"]?.string ?? ""
        name = j["name"]?.string ?? provider
        let label = j["label"]?.string ?? ""
        login = label.isEmpty ? j["account"]?.string ?? "" : label
        plan = j["plan"]?.string ?? ""
        balance = j["balance"]?.string ?? ""
        asOf = j["asOf"]?.string.flatMap(Self.date)
        windows = Self.byGroup((j["windows"]?.array ?? []).compactMap(Window.init))
    }

    static func date(_ iso: String) -> Date? {
        (try? Date.ISO8601FormatStyle(includingFractionalSeconds: true).parse(iso)) ?? (try? Date.ISO8601FormatStyle().parse(iso))
    }

    static func byGroup(_ all: [Window]) -> [Window] {
        var order: [String] = []
        for w in all where !order.contains(w.group) { order.append(w.group) }
        return order.count < 2 ? all : order.flatMap { g in all.filter { $0.group == g } }
    }

    /// Percent left for work: the tightest window's. One model's own window
    /// counts only where there is no other, and of several groups the one
    /// with the most left, since work can move there.
    var left: Double? {
        let shares = windows.filter { $0.left != nil }
        let whole = shares.filter { !$0.ofOneModel }
        let count = whole.isEmpty ? shares : whole
        return Dictionary(grouping: count, by: \.group).values.compactMap { $0.compactMap(\.left).min() }.max()
    }

    /// From here down a share stands out.
    static let low = 10.0
    static func isLow(_ left: Double) -> Bool { left.rounded() <= low }

    /// The agent the login is for, whichever way the computer names it.
    var vendor: String {
        switch provider.lowercased() {
        case "claude", "anthropic", "claude-subscription": "claude"
        case "codex", "openai", "chatgpt": "codex"
        case "agy", "agy-cli", "agy-tui", "antigravity": "agy"
        case "grok", "xai": "grok"
        case "opencode", "opencode-go", "opencode-zen": "opencode"
        case let other: other
        }
    }

    /// Claude's logins, Codex's, Antigravity's, then the others as they come,
    /// each vendor's together; an id once.
    static func sorted(_ list: [QuotaAccount]) -> [QuotaAccount] {
        var order = ["claude", "codex", "agy"]
        var seen = Set<String>()
        let list = list.filter { seen.insert($0.id).inserted }
        for a in list where !order.contains(a.vendor) { order.append(a.vendor) }
        return order.flatMap { v in list.filter { $0.vendor == v } }
    }

    /// One named window group with a calculable remaining share.
    struct Pool: Equatable, Sendable {
        let name: String
        let left: Double
    }

    /// One entry in the home glance bar: either a whole account or one of its pools.
    struct GlanceItem: Identifiable, Equatable, Sendable {
        let id: String
        let account: QuotaAccount
        let group: String?
        let left: Double?
        let figure: String
        let groupLabel: String?

        var isLow: Bool { left.map(QuotaAccount.isLow) ?? false }

        var accessibilityText: String {
            [account.name, account.login, group ?? "", figure].filter { !$0.isEmpty }.joined(separator: " ")
        }
    }

    static let poolPinSeparator = "::"

    static func poolPinKey(accountId: String, group: String) -> String {
        "\(accountId)\(poolPinSeparator)\(group)"
    }

    func pinKey(forGroup group: String) -> String {
        Self.poolPinKey(accountId: id, group: group)
    }

    /// Tightest percentage left within one named group, using the same
    /// one-model exclusion rule as `left`.
    func leftInGroup(_ group: String) -> Double? {
        let shares = windows.filter { $0.group == group && $0.left != nil }
        let whole = shares.filter { !$0.ofOneModel }
        let count = whole.isEmpty ? shares : whole
        return count.compactMap(\.left).min()
    }

    /// Named window groups with a calculable share, in window display order.
    var pools: [Pool] {
        var seen = Set<String>()
        var out: [Pool] = []
        for w in windows {
            let trimmed = w.group.trimmingCharacters(in: .whitespacesAndNewlines)
            guard !trimmed.isEmpty, seen.insert(w.group).inserted, let left = leftInGroup(w.group) else { continue }
            out.append(Pool(name: w.group, left: left))
        }
        return out
    }

    var hasMultiplePools: Bool { pools.count > 1 }

    /// Show a per-pool pin button when the account has multiple calculable pools,
    /// or when this pool was already pinned (so the user can still unpin it).
    func canPinPool(_ group: String, pins: Set<String>) -> Bool {
        guard !group.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty, leftInGroup(group) != nil else { return false }
        return hasMultiplePools || pins.contains(pinKey(forGroup: group))
    }

    /// Short, quiet label for a pinned pool in the compact glance bar.
    static func shortPoolLabel(_ group: String, among allGroups: [String] = []) -> String {
        func tokens(_ raw: String) -> [String] {
            var words = raw.split(whereSeparator: \.isWhitespace).map(String.init)
            let drop: Set<String> = ["models", "model", "pool", "quota"]
            while words.count > 1, let last = words.last, drop.contains(last.lowercased()) {
                words.removeLast()
            }
            var merged: [String] = []
            var i = 0
            while i < words.count {
                let w = words[i]
                if !merged.isEmpty, i + 1 < words.count, w == "&" || w.lowercased() == "and" {
                    merged[merged.count - 1] += "/\(words[i + 1])"
                    i += 2
                } else {
                    merged.append(w)
                    i += 1
                }
            }
            return merged
        }

        let maxLen = 12
        var words = tokens(group)
        var text = words.joined(separator: " ")
        if text.count > maxLen, allGroups.count > 1 {
            let siblingTokens = allGroups.map(tokens)
            let minWords = siblingTokens.map(\.count).min() ?? 0
            var shared = 0
            while shared + 1 < minWords {
                let head = siblingTokens[0][shared].lowercased()
                if siblingTokens.allSatisfy({ $0[shared].lowercased() == head }) {
                    shared += 1
                } else {
                    break
                }
            }
            if shared > 0, words.count > shared {
                words = Array(words.dropFirst(shared))
                text = words.joined(separator: " ")
            }
        }
        if text.count > maxLen {
            let cut = String(text.prefix(maxLen - 1)).trimmingCharacters(in: .whitespacesAndNewlines)
            return cut + "…"
        }
        return text
    }

    var glanceFigure: String? {
        if let left { return "\(Int(left.rounded()))%" }
        return balance.isEmpty ? nil : balance
    }

    /// The API already delivers vendor order. Like quotaChosen on desktop,
    /// use balances only by request and fall back if all pins disappeared.
    static func glance(_ accounts: [QuotaAccount], pins: Set<String>) -> [GlanceItem] {
        var pinned: [GlanceItem] = []
        for account in accounts {
            if pins.contains(account.id), let figure = account.glanceFigure {
                pinned.append(GlanceItem(id: account.id, account: account, group: nil, left: account.left, figure: figure, groupLabel: nil))
            }
            let pools = account.pools
            let allNames = pools.map(\.name)
            for pool in pools {
                let key = account.pinKey(forGroup: pool.name)
                guard pins.contains(key) else { continue }
                pinned.append(GlanceItem(
                    id: key,
                    account: account,
                    group: pool.name,
                    left: pool.left,
                    figure: "\(Int(pool.left.rounded()))%",
                    groupLabel: shortPoolLabel(pool.name, among: allNames)
                ))
            }
        }
        if !pinned.isEmpty { return pinned }
        var best: [String: QuotaAccount] = [:]
        for a in accounts {
            guard let left = a.left, left > (best[a.vendor]?.left ?? -1) else { continue }
            best[a.vendor] = a
        }
        return accounts.compactMap { a in
            guard best[a.vendor]?.id == a.id, let figure = a.glanceFigure else { return nil }
            return GlanceItem(id: a.id, account: a, group: nil, left: a.left, figure: figure, groupLabel: nil)
        }
    }
}

extension QuotaAccount.Window {
    /// The name in the phone's language: "5 hours", "7 days · Fable".
    var title: String {
        let parts = name.components(separatedBy: " · ")
        let head = switch parts[0] {
        case "5 hours": String(localized: "5-hour")
        case "7 days": String(localized: "7-day")
        case "Weekly": String(localized: "Weekly")
        case "Month", "Monthly": String(localized: "Monthly")
        default: parts[0]
        }
        return ([head] + parts.dropFirst()).joined(separator: " · ")
    }

    var figure: String {
        if !text.isEmpty { return text }
        if unlimited { return String(localized: "Unlimited") }
        if !display.isEmpty { return display }
        return (left ?? 0).rounded().formatted() + "%"
    }

    /// The hour within a day from now, else the day.
    func reset(now: Date = .now, locale: Locale = .current) -> String? {
        guard let resetsAt, resetsAt > now else { return nil }
        let day = resetsAt.timeIntervalSince(now) >= 24 * 3600
        var style = day ? Date.FormatStyle.dateTime.month(.abbreviated).day() : Date.FormatStyle.dateTime.hour().minute()
        style.locale = locale
        return String(localized: "resets \(resetsAt.formatted(style))")
    }
}

extension AlmaAPI {
    /// What the computer's logins have left. `refresh` has it ask the
    /// vendors now. `pending`: some are still being asked.
    func quotas(refresh: Bool = false) async throws -> (accounts: [QuotaAccount], pending: Bool) {
        let r = try check(refresh ? await backend.post("/api/quotas/refresh", json: [:]) : await backend.get("/api/quotas"))
        return (QuotaAccount.sorted((r.json?["accounts"]?.array ?? []).compactMap(QuotaAccount.init)), r.json?["pending"]?.bool ?? false)
    }
}

/// The two switches belong to this device. Pins and live figures belong
/// to the computer whose subscriptions are on screen.
@MainActor @Observable
final class QuotaDisplay {
    enum Home { case chats, herdr }
    private let defaults: UserDefaults
    var chats: Bool { didSet { defaults.set(chats, forKey: "quota.chats") } }
    var herdr: Bool { didSet { defaults.set(herdr, forKey: "quota.herdr") } }
    @ObservationIgnored private var models: [String: QuotaModel] = [:]

    init(defaults: UserDefaults = .standard) {
        self.defaults = defaults
        chats = defaults.object(forKey: "quota.chats") as? Bool ?? true
        herdr = defaults.object(forKey: "quota.herdr") as? Bool ?? true
    }

    func shows(_ home: Home, settings: AppSettings) -> Bool {
        settings.shows(.quota) && (home == .chats ? chats : herdr)
    }

    func model(_ computer: String?) -> QuotaModel {
        let key = MacScope.key("quota.pins", computer)
        if let existing = models[key] { return existing }
        let model = QuotaModel(pinsKey: key, defaults: defaults)
        models[key] = model
        return model
    }

    func forget(_ id: String) { models.removeValue(forKey: MacScope.key("quota.pins", id)) }
    func reset() { models.removeAll() }
}

@MainActor @Observable
final class QuotaModel {
    enum State: Equatable { case loading, ready, old, failed(String) }

    private(set) var state = State.loading
    private(set) var accounts: [QuotaAccount] = []
    private(set) var pending = false
    @ObservationIgnored var every = Duration.seconds(2)
    /// The figures move slowly: once a minute while the page is open.
    @ObservationIgnored var rest = Duration.seconds(60)
    private let defaults: UserDefaults
    private let pinsKey: String
    private(set) var pins: Set<String>
    @ObservationIgnored private var request: UUID?
    @ObservationIgnored private var fetchedAt: ContinuousClock.Instant?

    init(pinsKey: String = "quota.pins", defaults: UserDefaults = .standard) {
        self.defaults = defaults
        self.pinsKey = pinsKey
        pins = Set(defaults.stringArray(forKey: pinsKey) ?? [])
    }

    func togglePin(_ id: String) {
        if !pins.insert(id).inserted { pins.remove(id) }
        if pins.isEmpty { defaults.removeObject(forKey: pinsKey) }
        else { defaults.set(pins.sorted(), forKey: pinsKey) }
    }

    var glance: [QuotaAccount.GlanceItem] {
        state == .ready ? QuotaAccount.glance(accounts, pins: pins) : []
    }

    func load(_ api: AlmaAPI?, refresh: Bool = false) async {
        // A pull to refresh supersedes an automatic read already on the wire.
        guard let api, refresh || request == nil else { return }
        let ticket = UUID()
        request = ticket
        defer { if request == ticket { request = nil } }
        do {
            let r = try await api.quotas(refresh: refresh)
            guard request == ticket, !Task.isCancelled else { return }
            fetchedAt = .now
            if accounts != r.accounts { accounts = r.accounts }
            if pending != r.pending { pending = r.pending }
            if state != .ready { state = .ready }
        } catch {
            if request != ticket || error is CancellationError || Task.isCancelled { return }
            fetchedAt = .now
            pending = false
            if let e = error as? APIError, e.status == 404 || e.status == 400 {
                state = .old
            } else if state != .ready { // the figures known stay
                state = .failed(error.localizedDescription)
            }
        }
    }

    /// Both lists and the page share one snapshot and one request budget.
    func follow(_ api: @MainActor () -> AlmaAPI?) async {
        while !Task.isCancelled, state != .old {
            let interval = pending ? every : rest
            if let fetchedAt, fetchedAt.duration(to: .now) < interval {
                try? await Task.sleep(until: fetchedAt.advanced(by: interval), clock: .continuous)
            } else if request == nil, let source = api() {
                await load(source)
            } else {
                try? await Task.sleep(for: every)
            }
        }
    }
}

private struct QuotaWatch: ViewModifier {
    let model: QuotaModel
    let api: AlmaAPI?
    @Environment(\.scenePhase) private var phase
    private struct Watch: Equatable {
        let connection: ObjectIdentifier?
        let pending: Bool
    }

    func body(content: Content) -> some View {
        let active = phase == .active ? api : nil
        // A manual refresh can leave vendors pending during the long sleep.
        content.task(id: Watch(connection: active.map(ObjectIdentifier.init), pending: model.pending)) {
            guard let active else { return }
            await model.follow { active }
        }
    }
}

/// A single line even in the narrow sidebar. Scroll the figures when many
/// logins are pinned, keeping the button to open the full list in reach.
struct QuotaGlanceBar: View {
    let home: QuotaDisplay.Home
    var computer: String?
    var active = true
    let open: () -> Void
    @AppEnvironment private var app

    var body: some View {
        if app.quotaDisplay.shows(home, settings: app.settings) {
            let model = app.quotaDisplay.model(computer ?? app.pairing?.id)
            let items = model.glance
            VStack(spacing: 0) {
                if !items.isEmpty {
                    Button(action: open) {
                        HStack(spacing: 8) {
                            Text("Quota Left").foregroundStyle(Theme.Text.secondary).fixedSize()
                            ScrollView(.horizontal, showsIndicators: false) {
                                HStack(spacing: 14) {
                                    ForEach(items) { item in
                                        mark(item)
                                    }
                                }
                            }
                            .scrollBounceBehavior(.basedOnSize, axes: .horizontal)
                            Image(systemName: "chevron.right").font(.caption2.weight(.semibold))
                                .foregroundStyle(Theme.Text.secondary)
                        }
                        .font(.footnote)
                        .lineLimit(1)
                        .frame(minHeight: 44)
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel(Text("Quota Left"))
                    .accessibilityValue(Text(verbatim: items.map(\.accessibilityText).joined(separator: ", ")))
                    .accessibilityIdentifier("quota.glance")
                }
            }
            .modifier(QuotaWatch(model: model, api: active ? app.api(on: computer) : nil))
        }
    }

    private func mark(_ item: QuotaAccount.GlanceItem) -> some View {
        let low = item.isLow
        return HStack(spacing: 4) {
            if AgentKind(rawValue: item.account.vendor) != nil {
                AgentGlyph(agent: item.account.vendor, base: 15)
            } else {
                Text(verbatim: item.account.name)
            }
            if let label = item.groupLabel {
                Text(verbatim: label)
                    .font(.caption)
                    .foregroundStyle(Theme.Text.secondary)
            }
            if low { Image(systemName: "exclamationmark.circle").foregroundStyle(Theme.Status.failed) }
            Text(verbatim: item.figure).monospacedDigit().fontWeight(.medium)
                .foregroundStyle(low ? Theme.Status.failed : Theme.Text.primary)
        }
        .foregroundStyle(Theme.Text.primary)
        .fixedSize()
    }
}

/// Settings → Quota Left, and the two home lists' detail sheet.
struct QuotaPage: View {
    /// The computer asked, by its scope; nil is the one connected to.
    var computer: String?
    var displayOptions = true
    @AppEnvironment private var app

    private var api: AlmaAPI? { app.api(on: computer) }

    var body: some View {
        let model = app.quotaDisplay.model(computer ?? app.pairing?.id)
        let shown = app.settings.shows(.quota)
        List {
            if displayOptions { options(shown: shown) }
            if shown { details(model) }
        }
        .listSectionSpacing(.compact)
        .navigationTitle("Quota Left")
        .navigationBarTitleDisplayMode(.inline)
        .modifier(QuotaWatch(model: model, api: shown ? api : nil))
        .refreshable { if shown { await model.load(api, refresh: true) } }
        .accessibilityIdentifier("quota.page")
    }

    private func options(shown: Bool) -> some View {
        @Bindable var display = app.quotaDisplay
        return Section {
            Toggle("Show Quota Left", isOn: Binding(get: { app.settings.shows(.quota) }, set: {
                Haptics.selection()
                app.setFeature(.quota, shown: $0)
            }))
            .accessibilityIdentifier("quota.show")
            Toggle("Alma chat list", isOn: $display.chats)
                .disabled(!shown).accessibilityIdentifier("quota.chats")
            Toggle("Herdr home", isOn: $display.herdr)
                .disabled(!shown).accessibilityIdentifier("quota.herdr")
        } footer: {
            Text("Pin accounts or model groups to show them on both lists. With no pins, each provider shows the account with the most quota left.")
        }
        .toggleStyle(.almaSwitch)
    }

    @ViewBuilder private func details(_ model: QuotaModel) -> some View {
        switch model.state {
        case .loading,
             .ready where model.accounts.isEmpty && model.pending:
            HStack(spacing: SettingsGrid.inlineGapX) {
                ProgressView().controlSize(.small)
                Text("Loading…").foregroundStyle(Theme.Text.secondary)
            }
        case .old:
            Text("Update Alma on your computer to do this from here.").foregroundStyle(Theme.Text.secondary)
        case .failed(let why):
            Text(why).foregroundStyle(Theme.Text.secondary)
            Button("Try Again") { Task { await model.load(api) } }
        case .ready where model.accounts.isEmpty:
            Text("No subscriptions signed in on your computer").foregroundStyle(Theme.Text.secondary)
        case .ready:
            ForEach(model.accounts) { a in
                Section { QuotaAccountRows(account: a, model: model) }
            }
        }
    }
}

/// The page by itself, over either home list.
struct QuotaSheet: View {
    var computer: String?
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        NavigationStack {
            QuotaPage(computer: computer, displayOptions: false)
                .toolbar {
                    ToolbarItem(placement: .confirmationAction) { Button("Done") { dismiss() } }
                }
        }
    }
}

/// A login: who it is, then a line for each of its windows.
private struct QuotaAccountRows: View {
    let account: QuotaAccount
    let model: QuotaModel

    private var who: String { [account.login, account.plan].filter { !$0.isEmpty }.joined(separator: " · ") }

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            HStack(spacing: SettingsGrid.rowGapX) {
                icon.foregroundStyle(Theme.Text.primary).frame(width: SettingsGrid.iconWidth)
                VStack(alignment: .leading, spacing: SettingsGrid.subtitleGapY) {
                    Text(verbatim: account.name).foregroundStyle(Theme.Text.primary).lineLimit(1)
                    if !who.isEmpty {
                        Text(verbatim: who).font(.footnote).foregroundStyle(Theme.Text.secondary).lineLimit(1).truncationMode(.middle)
                    }
                }
                Spacer(minLength: SettingsGrid.trailingMinX)
                if !account.balance.isEmpty {
                    Text(verbatim: account.balance).font(.subheadline).monospacedDigit().foregroundStyle(Theme.Text.primary)
                }
                if account.glanceFigure != nil {
                    let pinned = model.pins.contains(account.id)
                    Button {
                        Haptics.selection()
                        model.togglePin(account.id)
                    } label: {
                        Image(systemName: pinned ? "pin.fill" : "pin")
                            .foregroundStyle(pinned ? Theme.accent : Theme.Text.secondary)
                            .frame(width: 44, height: 44).contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel(pinned ? "Unpin" : "Pin")
                    .accessibilityValue(Text(verbatim: account.login.isEmpty ? account.name : account.login))
                    .accessibilityIdentifier("quota.pin.\(account.id)")
                }
            }
            ForEach(Array(account.windows.enumerated()), id: \.offset) { i, w in
                let startsGroup = !w.group.isEmpty && (i == 0 || account.windows[i - 1].group != w.group)
                let pinnable = startsGroup && account.canPinPool(w.group, pins: model.pins)
                VStack(alignment: .leading, spacing: pinnable ? 4 : 10) {
                    if startsGroup {
                        if pinnable {
                            let pinKey = account.pinKey(forGroup: w.group)
                            let pinned = model.pins.contains(pinKey)
                            let target = [account.login.isEmpty ? account.name : account.login, w.group].joined(separator: " · ")
                            HStack(spacing: 8) {
                                Text(verbatim: w.group).font(.footnote).foregroundStyle(Theme.Text.secondary).lineLimit(1)
                                Spacer(minLength: 8)
                                Button {
                                    Haptics.selection()
                                    model.togglePin(pinKey)
                                } label: {
                                    Image(systemName: pinned ? "pin.fill" : "pin")
                                        .font(.footnote)
                                        .foregroundStyle(pinned ? Theme.accent : Theme.Text.secondary)
                                        .frame(width: 44, height: 32).contentShape(Rectangle())
                                }
                                .buttonStyle(.plain)
                                .accessibilityLabel(pinned ? "Unpin" : "Pin")
                                .accessibilityValue(Text(verbatim: target))
                                .accessibilityIdentifier("quota.pin.\(pinKey)")
                            }
                        } else {
                            Text(verbatim: w.group).font(.footnote).foregroundStyle(Theme.Text.secondary)
                        }
                    }
                    QuotaWindowLine(window: w)
                }
            }
            if let asOf = account.asOf {
                Text("as of \(asOf.formatted(date: .omitted, time: .shortened))").font(.footnote).foregroundStyle(Theme.Text.secondary)
            }
        }
        .padding(.vertical, 6)
        .accessibilityIdentifier("quota.\(account.id)")
    }

    @ViewBuilder private var icon: some View {
        if AgentKind(rawValue: account.vendor) != nil {
            AgentGlyph(agent: account.vendor, base: 20).accessibilityHidden(true)
        } else {
            Image(systemName: "sparkle").font(.system(size: 17)).accessibilityHidden(true)
        }
    }
}

private struct QuotaWindowLine: View {
    let window: QuotaAccount.Window
    @Environment(\.locale) private var locale

    private var low: Bool { window.left.map(QuotaAccount.isLow) ?? false }

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack(alignment: .firstTextBaseline, spacing: 8) {
                Text(verbatim: window.title).foregroundStyle(Theme.Text.primary).lineLimit(1)
                if let reset = window.reset(locale: locale) {
                    Text(verbatim: reset).font(.footnote).foregroundStyle(Theme.Text.secondary).lineLimit(1)
                }
                Spacer(minLength: 8)
                if low {
                    Image(systemName: "exclamationmark.circle").font(.footnote).foregroundStyle(Theme.Status.failed)
                        .accessibilityLabel((window.left ?? 0).rounded() <= 0 ? "Used up" : "Running low")
                }
                Text(verbatim: window.figure).monospacedDigit().lineLimit(1)
                    .foregroundStyle(low ? Theme.Status.failed : Theme.Text.primary)
                    .layoutPriority(1)
            }
            .font(.subheadline)
            if let left = window.left {
                Capsule().fill(Theme.Palette.line2)
                    .overlay(alignment: .leading) {
                        GeometryReader { g in
                            Capsule().fill(low ? Theme.Status.failed : Theme.Text.primary)
                                .frame(width: left <= 0 ? 0 : max(4, g.size.width * left / 100))
                        }
                    }
                    .frame(height: 4)
                    .accessibilityHidden(true)
            }
        }
        .accessibilityElement(children: .combine)
    }
}
