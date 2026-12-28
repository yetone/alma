import SwiftUI
import XCTest
@testable import Alma

/// Settings › Quota Left and Usage: what the computer's subscriptions have
/// left, and what Alma's chats spent.
@MainActor
final class QuotaUsageTests: XCTestCase {
    private static func account(_ id: String, _ provider: String, _ windows: [JSONValue], _ more: [String: JSONValue] = [:]) -> JSONValue {
        var o: [String: JSONValue] = ["id": .string(id), "provider": .string(provider), "name": .string(provider), "windows": .array(windows)]
        for (k, v) in more { o[k] = v }
        return .object(o)
    }

    private static func window(_ name: String, _ used: Double, _ more: [String: JSONValue] = [:]) -> JSONValue {
        var o: [String: JSONValue] = ["name": .string(name), "used": .number(used)]
        for (k, v) in more { o[k] = v }
        return .object(o)
    }

    private func read(_ j: JSONValue) throws -> QuotaAccount { try XCTUnwrap(QuotaAccount(j)) }

    // MARK: Quota

    func testLoginsStandTogether() {
        let list = QuotaAccount.sorted([
            Self.account("m1", "minimax", []), Self.account("x1", "openai", []), Self.account("c1", "claude", []),
            Self.account("a1", "agy-cli", []), Self.account("m2", "minimax", []), Self.account("c2", "claude-subscription", []),
            Self.account("c1", "claude", []), ["provider": "no id"],
        ].compactMap(QuotaAccount.init))
        XCTAssertEqual(list.map(\.id), ["c1", "c2", "x1", "a1", "m1", "m2"])
        XCTAssertEqual(list.map(\.vendor), ["claude", "claude", "codex", "agy", "minimax", "minimax"])
    }

    /// The desktop's own cases (quotaLeft in quota_glance.go).
    func testWhatIsLeft() throws {
        // The tightest window counts, one model's own only by itself.
        XCTAssertEqual(try read(Self.account("a", "claude", [
            Self.window("5 hours", 20), Self.window("7 days", 64), Self.window("7 days · Fable", 97),
        ])).left, 36)
        XCTAssertEqual(try read(Self.account("a", "claude", [Self.window("7 days · Fable", 97)])).left, 3)
        // Of groups, the one with the most left.
        XCTAssertEqual(try read(Self.account("a", "agy", [
            Self.window("5 hours", 100, ["group": "Gemini"]), Self.window("Weekly", 10, ["group": "Claude"]),
            Self.window("5 hours", 30, ["group": "Claude"]),
        ])).left, 70)
        // Words and no limit aren't shares; more than all used is none left.
        XCTAssertNil(try read(Self.account("a", "grok", [
            Self.window("Credits", 0, ["text": "12 left"]), Self.window("On-demand", 0, ["unlimited": true]),
        ])).left)
        XCTAssertEqual(try read(Self.account("a", "grok", [Self.window("Month", 104)])).left, 0)
        XCTAssertTrue(QuotaAccount.isLow(10.4))
        XCTAssertFalse(QuotaAccount.isLow(10.6))
    }

    func testGlancePicksOneLoginPerVendorUnlessPinned() {
        let accounts = QuotaAccount.sorted([
            Self.account("cash", "gateway", [], ["balance": "$3.20"]),
            Self.account("x", "openai", [Self.window("Weekly", 104)]),
            Self.account("c", "claude", [Self.window("5 hours", 1), Self.window("7 days", 80)]),
            Self.account("work", "anthropic", [Self.window("Weekly", 42.5)]),
            Self.account("tie", "claude", [Self.window("Weekly", 42.5)]),
            Self.account("words", "grok", [Self.window("Credit", 0, ["text": "12 left"])]),
        ].compactMap(QuotaAccount.init))
        let auto = QuotaAccount.glance(accounts, pins: [])
        XCTAssertEqual(auto.map(\.id), ["work", "x"])
        XCTAssertEqual(auto.map(\.figure), ["58%", "0%"])
        XCTAssertEqual(auto.map(\.group), [nil, nil])
        XCTAssertEqual(auto.map(\.groupLabel), [nil, nil])
        XCTAssertEqual(QuotaAccount.glance(accounts, pins: ["missing", "words"]), auto)
        let pinned = QuotaAccount.glance(accounts, pins: ["work", "c", "cash", "missing"])
        XCTAssertEqual(pinned.map(\.id), ["c", "work", "cash"])
        XCTAssertEqual(pinned.map(\.figure), ["20%", "58%", "$3.20"])
        XCTAssertTrue(QuotaAccount.glance([], pins: ["c"]).isEmpty)
    }

    func testMultiPoolPinningAndFallback() throws {
        let singleUngrouped = try read(Self.account("c1", "claude", [Self.window("5 hours", 20)]))
        let singleNamed = try read(Self.account("s1", "agy", [Self.window("5 hours", 30, ["group": "Gemini Models"])]))
        let oneCalculablePool = try read(Self.account("u1", "agy", [
            Self.window("5 hours", 30, ["group": "Gemini Models"]),
            Self.window("Credits", 0, ["group": "Bonus", "text": "12 left"]),
            Self.window("On-demand", 0, ["group": "Unlimited", "unlimited": true]),
        ]))
        XCTAssertFalse(singleUngrouped.hasMultiplePools)
        XCTAssertFalse(singleNamed.hasMultiplePools)
        XCTAssertFalse(singleNamed.canPinPool("Gemini Models", pins: []))
        XCTAssertFalse(oneCalculablePool.hasMultiplePools)
        XCTAssertFalse(oneCalculablePool.canPinPool("Gemini Models", pins: []))
        XCTAssertFalse(oneCalculablePool.canPinPool("Bonus", pins: []))

        let agy = try read(Self.account("a1", "agy", [
            Self.window("5 hours", 5, ["group": "Gemini Models"]),
            Self.window("Weekly", 2, ["group": "Gemini Models"]),
            Self.window("7 days · Fable", 97, ["group": "Gemini Models"]),
            Self.window("Weekly", 10, ["group": "Claude and GPT models"]),
            Self.window("5 hours", 92, ["group": "Claude and GPT models"]),
        ], ["name": "Antigravity", "account": "me@example.com"]))
        XCTAssertTrue(agy.hasMultiplePools)
        XCTAssertEqual(agy.pools, [
            QuotaAccount.Pool(name: "Gemini Models", left: 95),
            QuotaAccount.Pool(name: "Claude and GPT models", left: 8),
        ])
        XCTAssertTrue(agy.canPinPool("Gemini Models", pins: []))
        XCTAssertTrue(agy.canPinPool("Claude and GPT models", pins: []))

        // Official default when unpinned: highest-remaining pool (95%), no group hint.
        XCTAssertEqual(agy.left, 95)
        let unpinned = QuotaAccount.glance([agy], pins: [])
        XCTAssertEqual(unpinned.map(\.id), ["a1"])
        XCTAssertEqual(unpinned.map(\.figure), ["95%"])
        XCTAssertEqual(unpinned.map(\.group), [nil])
        XCTAssertEqual(unpinned.map(\.groupLabel), [nil])
        XCTAssertEqual(unpinned.map(\.isLow), [false])

        // Pin one low-quota pool directly.
        let claudeKey = agy.pinKey(forGroup: "Claude and GPT models")
        XCTAssertEqual(claudeKey, "a1::Claude and GPT models")
        let onlyClaude = QuotaAccount.glance([agy], pins: [claudeKey])
        XCTAssertEqual(onlyClaude.map(\.id), [claudeKey])
        XCTAssertEqual(onlyClaude.map(\.group), ["Claude and GPT models"])
        XCTAssertEqual(onlyClaude.map(\.figure), ["8%"])
        XCTAssertEqual(onlyClaude.map(\.groupLabel), ["Claude/GPT"])
        XCTAssertEqual(onlyClaude.map(\.isLow), [true])
        XCTAssertEqual(onlyClaude.first?.accessibilityText, "Antigravity me@example.com Claude and GPT models 8%")

        // Pin both pools on the same account: preserves window group order & per-pool low state.
        let geminiKey = agy.pinKey(forGroup: "Gemini Models")
        let bothPools = QuotaAccount.glance([agy], pins: [claudeKey, geminiKey])
        XCTAssertEqual(bothPools.map(\.id), [geminiKey, claudeKey])
        XCTAssertEqual(bothPools.map(\.figure), ["95%", "8%"])
        XCTAssertEqual(bothPools.map(\.groupLabel), ["Gemini", "Claude/GPT"])
        XCTAssertEqual(bothPools.map(\.isLow), [false, true])
        XCTAssertEqual(bothPools.first?.accessibilityText, "Antigravity me@example.com Gemini Models 95%")

        // Pin both the account itself and one pool.
        let accountAndPool = QuotaAccount.glance([agy], pins: ["a1", claudeKey])
        XCTAssertEqual(accountAndPool.map(\.id), ["a1", claudeKey])
        XCTAssertEqual(accountAndPool.map(\.group), [nil, "Claude and GPT models"])
        XCTAssertEqual(accountAndPool.map(\.groupLabel), [nil, "Claude/GPT"])

        // Low threshold boundary & one-model-only pool.
        let boundary = try read(Self.account("b1", "agy", [
            Self.window("5 hours", 89.6, ["group": "Pool Low"]), // 10.4% left -> low
            Self.window("5 hours", 89.4, ["group": "Pool OK"]), // 10.6% left -> not low
            Self.window("7 days · Solo", 97, ["group": "Solo Only"]), // 3% left -> low
        ]))
        let boundaryItems = QuotaAccount.glance([boundary], pins: [
            boundary.pinKey(forGroup: "Pool Low"),
            boundary.pinKey(forGroup: "Pool OK"),
            boundary.pinKey(forGroup: "Solo Only"),
        ])
        XCTAssertEqual(boundaryItems.map(\.figure), ["10%", "11%", "3%"])
        XCTAssertEqual(boundaryItems.map(\.isLow), [true, false, true])

        // Previously pinned pool remains unpinnable if its sibling disappears; missing pool falls back.
        let singleStillPinned = QuotaAccount.poolPinKey(accountId: "s1", group: "Gemini Models")
        XCTAssertTrue(singleNamed.canPinPool("Gemini Models", pins: [singleStillPinned]))
        XCTAssertEqual(QuotaAccount.glance([singleNamed], pins: [singleStillPinned]).map(\.id), [singleStillPinned])
        XCTAssertEqual(QuotaAccount.glance([agy], pins: ["a1::Vanished"]).map(\.id), ["a1"])

        // Concise pool label formatting.
        XCTAssertEqual(QuotaAccount.shortPoolLabel("Gemini Models"), "Gemini")
        XCTAssertEqual(QuotaAccount.shortPoolLabel("Claude and GPT models"), "Claude/GPT")
        XCTAssertEqual(QuotaAccount.shortPoolLabel("Models"), "Models")
        XCTAssertEqual(
            QuotaAccount.shortPoolLabel("Gemini 2.5 Pro", among: ["Gemini 2.5 Pro", "Gemini 2.5 Flash"]),
            "Pro"
        )
        XCTAssertEqual(
            QuotaAccount.shortPoolLabel("Gemini 2.5 Flash", among: ["Gemini 2.5 Pro", "Gemini 2.5 Flash"]),
            "Flash"
        )
        XCTAssertEqual(QuotaAccount.shortPoolLabel("Very Long Reasoning Pool"), "Very Long R…")
    }

    func testQuotaSwitchesAndPinsSurviveRelaunchAndStayScoped() throws {
        let suite = UUID().uuidString
        let defaults = try XCTUnwrap(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        let display = QuotaDisplay(defaults: defaults)
        var settings = AppSettings(nil)
        XCTAssertTrue(display.shows(.chats, settings: settings))
        XCTAssertTrue(display.shows(.herdr, settings: settings))
        display.chats = false
        XCTAssertFalse(display.shows(.chats, settings: settings))
        XCTAssertTrue(display.shows(.herdr, settings: settings))
        display.model("a").togglePin("id")
        display.model("a").togglePin(QuotaAccount.poolPinKey(accountId: "a1", group: "Gemini Models"))
        XCTAssertTrue(display.model("b").pins.isEmpty)
        let again = QuotaDisplay(defaults: defaults)
        XCTAssertFalse(again.chats)
        XCTAssertEqual(again.model("a").pins, ["id", "a1::Gemini Models"])
        again.chats = true
        again.herdr = false
        settings.hiddenFeatures = Feature.setting(.quota, shown: false, in: ["boards"])
        XCTAssertFalse(again.shows(.chats, settings: settings))
        XCTAssertFalse(again.shows(.herdr, settings: settings))
        settings.hiddenFeatures = Feature.setting(.quota, shown: true, in: settings.hiddenFeatures)
        XCTAssertTrue(again.shows(.chats, settings: settings))
        XCTAssertFalse(again.shows(.herdr, settings: settings))
        again.model("a").togglePin("id")
        again.model("a").togglePin("a1::Gemini Models")
        XCTAssertTrue(QuotaDisplay(defaults: defaults).model("a").pins.isEmpty)
        again.model("a").togglePin("id")
        MacScope.forget("a", defaults: defaults)
        again.forget("a")
        XCTAssertTrue(again.model("a").pins.isEmpty)
    }

    func testHomeAndPageShareFiguresAndOnlyRefreshOnRequest() async throws {
        let a = Self.account("c", "claude", [Self.window("5 hours", 80)])
        let b = StatsBackend([["accounts": .array([a])], ["accounts": []]])
        let api = AlmaAPI(backend: b)
        let display = QuotaDisplay()
        let model = display.model("a")
        XCTAssertTrue(model.glance.isEmpty)
        let first = Task { await model.follow { api } }
        let second = Task { await display.model("a").follow { api } }
        defer { first.cancel(); second.cancel() }
        for _ in 0 ..< 100 where model.state == .loading { try await Task.sleep(for: .milliseconds(10)) }
        XCTAssertEqual(b.asked, ["GET /api/quotas"])
        XCTAssertEqual(model.glance.first?.figure, "20%")
        XCTAssertTrue(display.model("b").glance.isEmpty)
        await model.load(api, refresh: true)
        XCTAssertTrue(model.glance.isEmpty)
        XCTAssertEqual(b.asked.last, "POST /api/quotas/refresh")
    }

    func testSlowHomeReadCannotUndoManualRefresh() async throws {
        let stale = Self.account("c", "claude", [Self.window("Weekly", 94)])
        let fresh = Self.account("c", "claude", [Self.window("Weekly", 2)])
        let gate = AsyncStream<Void>.makeStream()
        let backend = StatsBackend([["accounts": .array([stale])], ["accounts": .array([fresh])]], holdRead: gate.stream)
        let api = AlmaAPI(backend: backend)
        let model = QuotaModel()
        let read = Task { await model.load(api) }
        for _ in 0 ..< 100 where backend.asked.isEmpty { try await Task.sleep(for: .milliseconds(10)) }
        await model.load(api, refresh: true)
        gate.continuation.finish()
        await read.value
        XCTAssertEqual(backend.asked, ["GET /api/quotas", "POST /api/quotas/refresh"])
        XCTAssertEqual(model.glance.first?.figure, "98%")
    }

    func testWindowsReadTheirNamesAndFigures() throws {
        let a = try read(Self.account("a", "agy", [
            Self.window("5 hours", 12.6, ["group": "Gemini", "resetsAt": "2026-12-28T09:30:00Z"]),
            Self.window("Weekly", 0, ["group": "Claude", "resetsAt": "2027-01-02T09:30:00.250Z"]),
            Self.window("7 days · Fable", 50, ["group": "Gemini", "display": "7.48 / 50"]),
            Self.window("Credits", 0, ["text": "12 left"]),
        ], ["account": "me@example.com", "label": "Work", "plan": "Pro"]))
        XCTAssertEqual(a.login, "Work")
        XCTAssertEqual(a.windows.map(\.group), ["Gemini", "Gemini", "Claude", ""]) // a group's side by side
        XCTAssertEqual(a.windows.map(\.figure), ["87%", "7.48 / 50", "100%", "12 left"])
        XCTAssertEqual(a.windows[0].title, String(localized: "5-hour"))
        XCTAssertEqual(a.windows[1].title, String(localized: "7-day") + " · Fable")
        let now = try XCTUnwrap(QuotaAccount.date("2026-12-28T08:00:00Z"))
        let posix = Locale(identifier: "en_GB")
        let hour = try XCTUnwrap(a.windows[0].reset(now: now, locale: posix)), day = try XCTUnwrap(a.windows[2].reset(now: now, locale: posix))
        XCTAssertTrue(hour.contains(":30"), hour)
        XCTAssertTrue(day.contains("Jan"), day)
        XCTAssertNil(a.windows[0].reset(now: now.addingTimeInterval(7200), locale: posix)) // over already
        XCTAssertNil(a.windows[1].reset(now: now, locale: posix))
    }

    func testQuotaAsksAgainWhilePendingAndKeepsWhatItKnows() async throws {
        let one = Self.account("c1", "claude", [Self.window("5 hours", 20)])
        let two = Self.account("x1", "codex", [Self.window("7 days", 20)])
        let b = StatsBackend([["accounts": .array([one]), "pending": true], ["accounts": .array([one, two])]])
        let api = AlmaAPI(backend: b)
        let m = QuotaModel()
        m.every = .milliseconds(10)
        await m.load(api)
        XCTAssertEqual(m.accounts.map(\.id), ["c1"])
        XCTAssertTrue(m.pending)
        let follow = Task { await m.follow { api } }
        for _ in 0 ..< 200 where m.pending { try await Task.sleep(for: .milliseconds(10)) }
        follow.cancel()
        XCTAssertEqual(m.accounts.map(\.id), ["c1", "x1"])

        await m.load(api, refresh: true)
        XCTAssertEqual(b.asked.last, "POST /api/quotas/refresh")
        b.status = 500
        await m.load(api)
        XCTAssertEqual(m.state, .ready)
        XCTAssertEqual(m.accounts.count, 2)

        let old = QuotaModel()
        b.status = 404
        await old.load(api)
        XCTAssertEqual(old.state, .old)
    }

    // MARK: Usage

    private static func stats(days: [(String, Double, Double)] = [], cost: Double = 0, tokens: Double = 0, _ more: [String: JSONValue] = [:]) -> JSONValue {
        var o: [String: JSONValue] = [
            "summary": ["totalCost": .number(cost), "totalTokens": .number(tokens), "totalInputTokens": .number(tokens * 0.2), "totalOutputTokens": .number(tokens * 0.05),
                        "totalCachedTokens": .number(tokens * 0.7), "totalCacheWriteTokens": .number(tokens * 0.05), "messageCount": .number(tokens > 0 ? 128 : 0)],
            "byDate": .array(days.map { ["date": .string($0.0), "totalTokens": .number($0.1), "cost": .number($0.2)] }),
        ]
        for (k, v) in more { o[k] = v }
        return .object(o)
    }

    func testBarsHaveNoHoles() throws {
        let s = try XCTUnwrap(UsageStats(Self.stats(days: [("2026-12-24", 10, 1), ("2026-12-27", 30, 2)])))
        let week = s.bars(.week, today: "2026-12-28")
        XCTAssertEqual(week.map(\.id), (21 ... 28).map { "2026-12-\($0)" })
        XCTAssertEqual(week.map(\.tokens), [0, 0, 0, 10, 0, 0, 30, 0])
        XCTAssertEqual(s.bars(.month, today: "2026-12-28").count, 28)
        XCTAssertEqual(s.bars(.month, today: "2026-12-26").count, 27) // the computer is a day ahead
        XCTAssertTrue(s.bars(.day, today: "2026-12-28").isEmpty)
    }

    func testLongPeriodsCountMonths() throws {
        let s = try XCTUnwrap(UsageStats(Self.stats(days: [("2025-11-30", 5, 1), ("2026-02-01", 10, 1), ("2026-02-28", 20, 2), ("2026-03-08", 1, 0)])))
        let all = s.bars(.all, today: "2026-04-02")
        XCTAssertEqual(all.map(\.id), ["2025-11", "2025-12", "2026-01", "2026-02", "2026-03", "2026-04"])
        XCTAssertEqual(all[3], UsageStats.Bar(id: "2026-02", tokens: 30, cost: 3))
        let year = try XCTUnwrap(UsageStats(Self.stats(days: [("2026-02-01", 10, 1)]))).bars(.year, today: "2026-04-02")
        XCTAssertEqual(year.map(\.id), ["2026-01", "2026-02", "2026-03", "2026-04"])
    }

    func testFiguresAreShort() {
        XCTAssertEqual([0, 999, 1500, 2_345_678, 3_210_000_000].map(UsageStats.tokens), ["0", "999", "1.5K", "2.35M", "3.21B"])
        XCTAssertEqual([0, 0.004, 0.5, 12.346, 1234.5].map(UsageStats.money), ["$0", "<$0.01", "$0.50", "$12.35", "$1,234.50"])
    }

    func testUsageWaitsForThePrices() async throws {
        let b = StatsBackend([Self.stats(tokens: 10, ["pricingReady": false]), Self.stats(cost: 2, tokens: 10)])
        let m = UsageModel()
        m.every = .milliseconds(5)
        await m.load(.month, AlmaAPI(backend: b))
        XCTAssertEqual(b.asked, ["GET /api/usage/stats?period=month", "GET /api/usage/stats?period=month"])
        XCTAssertEqual(m.stats?.cost, 2)
        XCTAssertEqual(m.stats?.pricesPending, false)
        // Known figures stay when the computer can't be asked; another
        // period's aren't shown in place of the one picked.
        b.status = 500
        await m.load(.month, AlmaAPI(backend: b))
        XCTAssertEqual(m.state, .ready)
        await m.load(.year, AlmaAPI(backend: b))
        XCTAssertNotEqual(m.state, .ready)
    }

    // MARK: To look at (DESIGN_SHOTS_DIR)

    func testShots() async throws {
        guard let dir = ProcessInfo.processInfo.environment["DESIGN_SHOTS_DIR"] else { throw XCTSkip("no DESIGN_SHOTS_DIR") }
        func at(_ hours: Double) -> JSONValue { .string(Date.now.addingTimeInterval(hours * 3600).ISO8601Format()) }
        let quotas: JSONValue = ["accounts": .array([
            Self.account("c1", "claude", [Self.window("5 hours", 38, ["resetsAt": at(2)]), Self.window("7 days", 71, ["resetsAt": at(80)]), Self.window("7 days · Fable", 93, ["resetsAt": at(80)])],
                         ["name": "Claude Code", "account": "me@example.com", "plan": "Max"]),
            Self.account("x1", "codex", [Self.window("5 hours", 100, ["resetsAt": at(1)]), Self.window("7 days", 55, ["resetsAt": at(100)])],
                         ["name": "Codex", "label": "Work", "plan": "Pro", "balance": "$12.40"]),
            Self.account("a1", "agy", [Self.window("5 hours", 5, ["group": "Gemini", "resetsAt": at(3)]), Self.window("Weekly", 20, ["group": "Claude", "resetsAt": at(120)])],
                         ["name": "Antigravity", "account": "someone.with.a.long.address@example.com", "asOf": at(-3)]),
            Self.account("m1", "minimax", [Self.window("Credits", 0, ["text": "12 left"]), Self.window("On-demand", 0, ["unlimited": true])], ["name": "MiniMax"]),
        ])]
        let today = UsageStats.today(), days = Int(today.suffix(2)) ?? 1
        let byDate = (1 ... days).filter { $0 % 6 != 0 }.map { d in
            (String(today.prefix(8)) + String(format: "%02d", d), Double((d * 37) % 23 + 2) * 310_000, Double((d * 37) % 23 + 2) * 0.21)
        }
        func share(_ id: String, _ name: String, _ tokens: Double, _ cost: Double, _ pricing: String, model: Bool) -> JSONValue {
            model ? ["modelId": .string(id), "providerId": "p", "providerName": .string(name), "totalTokens": .number(tokens), "cost": .number(cost), "pricingStatus": .string(pricing)]
                : ["providerId": .string(id), "providerName": .string(name), "totalTokens": .number(tokens), "cost": .number(cost), "pricingStatus": .string(pricing)]
        }
        let usage = Self.stats(days: byDate, cost: byDate.map(\.2).reduce(0, +), tokens: byDate.map(\.1).reduce(0, +), [
            "byProvider": .array([share("a", "Anthropic", 61_000_000, 42.1, "priced", model: false), share("o", "OpenAI", 12_000_000, 9.34, "priced", model: false),
                                  share("c", "Claude Code (ACP)", 24_000_000, 0, "included", model: false)]),
            "byModel": .array([share("claude-opus-5-6", "Anthropic", 41_000_000, 35.2, "priced", model: true), share("gpt-6-mini", "OpenAI", 12_000_000, 9.34, "priced", model: true),
                               share("claude-sonnet-5-6", "Anthropic", 20_000_000, 6.9, "priced", model: true), share("my-local-model-with-a-long-name-q4_K_M", "Ollama", 900_000, 0, "unknown", model: true)]),
        ])
        for dark in [false, true] {
            for page in ["quota", "usage"] {
                let app = AppModel()
                app.useBackendForTesting(StatsBackend([page == "quota" ? quotas : usage]))
                let scene = try XCTUnwrap(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
                let window = UIWindow(windowScene: scene)
                window.frame = CGRect(x: 0, y: 0, width: 402, height: 1180)
                window.overrideUserInterfaceStyle = dark ? .dark : .light
                let root = NavigationStack { if page == "quota" { QuotaPage() } else { UsagePage() } }
                window.rootViewController = UIHostingController(rootView: root.environment(app).environment(\.locale, Locale(identifier: dark ? "en" : "zh-Hans")))
                window.isHidden = false
                try await Task.sleep(for: .seconds(2))
                let png = UIGraphicsImageRenderer(bounds: window.bounds).pngData { _ in window.drawHierarchy(in: window.bounds, afterScreenUpdates: true) }
                try png.write(to: URL(fileURLWithPath: dir).appendingPathComponent("\(page)-\(dark ? "dark" : "light").png"))
                window.isHidden = true
            }
        }
    }
}

/// Hands its answers out in turn; the last one stays.
private final class StatsBackend: Backend, @unchecked Sendable {
    let displayName = "Test"
    let isEncrypted = false
    private let lock = NSLock()
    private var answers: [JSONValue]
    private var _asked: [String] = []
    private var _status = 200

    private let holdRead: AsyncStream<Void>?
    init(_ answers: [JSONValue], holdRead: AsyncStream<Void>? = nil) {
        self.answers = answers
        self.holdRead = holdRead
    }
    var asked: [String] { lock.withLock { _asked } }
    var status: Int {
        get { lock.withLock { _status } }
        set { lock.withLock { _status = newValue } }
    }

    func request(_ method: String, _ path: String, headers: [String: String], body: Data?) async throws -> HTTPResponse {
        guard path.hasPrefix("/api/quotas") || path.hasPrefix("/api/usage/") else { return HTTPResponse(status: 404, headers: [:], body: Data()) }
        let (answer, status) = lock.withLock {
            _asked.append("\(method) \(path)")
            return (answers.count > 1 ? answers.removeFirst() : answers.first ?? [:], _status)
        }
        if method == "GET", let holdRead { for await _ in holdRead {} }
        let json: JSONValue = status == 200 ? answer : ["error": "no"]
        return HTTPResponse(status: status, headers: ["content-type": "application/json"], body: json.encoded())
    }

    func stream(_ method: String, _ path: String, headers: [String: String], body: Data?) async throws -> (RelayResponseHead, AsyncThrowingStream<Data, Error>) {
        throw URLError(.timedOut)
    }

    func socket(path: String) async throws -> any BackendSocket { throw URLError(.timedOut) }
    func shutdown() async {}
}
