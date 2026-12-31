// The inbox (docs/inbox.md): every chat that waits for the user's answer or
// has something to read, one row a chat. Each computer works out its own;
// the phone puts them together (Inbox/InboxModel.swift).

import Foundation

/// GET /api/inbox, and what every write answers with.
struct InboxList: Equatable, Sendable {
    let rev: Double
    let items: [InboxItem]
    /// As it came, for the copy on disk (InboxFeed).
    let json: JSONValue

    /// Nil when it isn't an inbox: an older Alma answers a route it doesn't
    /// know with its web page.
    init?(_ j: JSONValue?) {
        guard let j, let items = j["items"]?.array, let rev = j["rev"]?.double else { return nil }
        self.rev = rev
        self.items = items.compactMap(InboxItem.init)
        json = j
    }

    static func == (a: InboxList, b: InboxList) -> Bool { a.rev == b.rev && a.items == b.items }
}

/// One chat's row.
struct InboxItem: Equatable, Sendable, Identifiable {
    enum Group: String, Sendable { case decide, review }
    enum Source: String, Sendable { case alma, bot, herdr }
    enum Kind: String, Sendable { case question, approval, screen, expired, reply, failed }

    /// `alma:<thread>` or `herdr:<pane>`.
    let key: String
    let group: Group
    let source: Source
    let kind: Kind
    let title: String
    let project: String
    let agent: String
    /// The ask, or how the reply begins.
    let preview: String
    /// Since when it waits, Unix ms.
    let at: Double
    /// Hidden until then, Unix ms; 0 when it isn't put off.
    let later: Double
    /// It leads threads: theirs are in `asks` too.
    let lead: Bool
    let asks: [InboxAsk]
    let open: Open

    struct Open: Equatable, Sendable {
        var threadId = ""
        var pane = ""
        var tab = ""
        var workspace = ""
    }

    var id: String { key }

    /// How the server names a scheduled task's own chat. The clock is the
    /// row's mark, not two more things before the name.
    private static let cron = "⏰ Cron:"

    var scheduled: Bool { title.hasPrefix(Self.cron) && title.count > Self.cron.count }

    /// The title as it is shown.
    var name: String {
        Lead.untitled(scheduled ? String(title.dropFirst(Self.cron.count)) : title)
    }

    init?(_ j: JSONValue) {
        guard let key = j["key"]?.string, !key.isEmpty,
              let group = j["group"]?.string.flatMap(Group.init(rawValue:)) else { return nil }
        func words(_ k: String) -> String { j[k]?.string?.trimmingCharacters(in: .whitespacesAndNewlines) ?? "" }
        self.key = key
        self.group = group
        source = j["source"]?.string.flatMap(Source.init(rawValue:)) ?? .alma
        kind = j["kind"]?.string.flatMap(Kind.init(rawValue:)) ?? (group == .decide ? .question : .reply)
        title = words("title")
        project = words("project")
        agent = words("agent")
        preview = words("preview")
        at = j["at"]?.double ?? 0
        later = j["later"]?.double ?? 0
        lead = j["lead"]?.bool ?? false
        asks = (j["asks"]?.array ?? []).compactMap(InboxAsk.init)
        let o = j["open"]
        open = Open(threadId: o?["threadId"]?.string ?? "", pane: o?["pane"]?.string ?? "",
                    tab: o?["tab"]?.string ?? "", workspace: o?["workspace"]?.string ?? "")
    }

    var date: Date { Date(timeIntervalSince1970: at / 1000) }
}

/// One thing a row's chat, or a thread of its lead's, waits for.
struct InboxAsk: Equatable, Sendable, Identifiable {
    let askID: String
    /// The chat that asks: the row's, or a thread it leads.
    let ref: String
    /// The names on the way to that thread.
    let from: [String]
    let at: Double
    /// Its turn is over: the answer goes to the chat as a new message.
    let expired: Bool
    /// Can only be looked at.
    let readOnly: Bool
    /// Nil for a screen that could not be read.
    let ask: LeadAsk?

    var id: String { ref + "|" + askID }
    /// Allowed or denied: it can't be left without an answer.
    var isApproval: Bool { ask?.source == .approval }

    init?(_ j: JSONValue) {
        guard let id = j["id"]?.string, let ref = j["ref"]?.string, !ref.isEmpty else { return nil }
        askID = id
        self.ref = ref
        from = (j["from"]?.array ?? []).compactMap(\.string).filter { !$0.isEmpty }
        at = j["at"]?.double ?? 0
        expired = j["expired"]?.bool ?? false
        readOnly = j["readOnly"]?.bool ?? false
        ask = LeadAsk(j["ask"])
    }
}

/// What a row's chat was asked, and what it last said.
struct InboxDetail: Equatable, Sendable {
    let you: String
    let says: String
    let pr: HerdrPR?

    init(_ j: JSONValue) {
        func words(_ k: String) -> String { j[k]?.string?.trimmingCharacters(in: .whitespacesAndNewlines) ?? "" }
        you = words("you")
        says = words("says")
        pr = j["pr"].flatMap(HerdrPR.init)
    }
}

/// A write the computer refused, with the list as it is now.
struct InboxRefused: Error, LocalizedError, Sendable {
    let status: Int
    let message: String
    let list: InboxList?
    /// The agent moved on, or was answered elsewhere.
    var movedOn: Bool { status == 409 }
    var errorDescription: String? { message }
}

struct InboxAPI: Sendable {
    let backend: any Backend

    /// Nil from an Alma too old for the inbox: a 404, or no inbox in the
    /// answer. Any other failure throws, to be asked again.
    func list() async throws -> InboxList? {
        let r = try await backend.get("/api/inbox")
        if r.status == 404 { return nil }
        guard r.isOK else { throw APIError(status: r.status, message: "HTTP \(r.status)") }
        return InboxList(r.json)
    }

    /// `ref`: a thread the row's chat leads, when it isn't the chat itself.
    func item(key: String, ref: String? = nil) async throws -> InboxDetail {
        InboxDetail(try LeadAPI.check(try await backend.get("/api/inbox/item" + AlmaAPI.query([("key", key), ("ref", ref == key ? nil : ref)]))))
    }

    /// Keyed: a tunnel that dropped before the answer asks again, and the
    /// computer sends the agent the answer once.
    func answer(ref: String, ask: String, answers: [LeadAskAnswer]) async throws -> InboxList? {
        try await write("answer", ["ref": .string(ref), "ask": .string(ask), "answers": .array(answers.map(\.json))])
    }

    func dismiss(ref: String, ask: String) async throws -> InboxList? {
        try await write("dismiss", ["ref": .string(ref), "ask": .string(ask)])
    }

    /// Nil brings them back.
    func later(_ keys: [String], until: Date?) async throws -> InboxList? {
        try await write("later", ["keys": .array(keys.map { .string($0) }), "until": until.map { .number(($0.timeIntervalSince1970 * 1000).rounded()) } ?? .null])
    }

    /// `at`: read up to then, Unix ms; what came after stays unread.
    func read(_ keys: [String], unread: Bool = false, at: Double? = nil) async throws -> InboxList? {
        var body: [String: JSONValue] = ["keys": .array(keys.map { .string($0) })]
        if unread { body["unread"] = true }
        if let at, at > 0 { body["at"] = .number(at) }
        return try await write("read", .object(body))
    }

    private func write(_ what: String, _ body: JSONValue) async throws -> InboxList? {
        let r = try await backend.post("/api/inbox/\(what)", json: body, idempotencyKey: Idempotency.newKey())
        let list = InboxList(r.json)
        guard r.isOK else {
            throw InboxRefused(status: r.status, message: r.json?["error"]?.string ?? "HTTP \(r.status)", list: list)
        }
        return list
    }
}
