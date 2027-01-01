// The demo's computer, in this app's memory: it answers what the pages ask
// as a paired Alma would, from DemoData. Nothing goes over any network and
// nothing is written down. What it has no answer for is a 404, which every
// page already takes from a computer too old to know the question.

import Foundation

final class DemoBackend: Backend, @unchecked Sendable {
    private let computer = DemoComputer()

    var displayName: String { DemoMode.name }
    var isEncrypted: Bool { true }

    func request(_ method: String, _ path: String, headers: [String: String], body: Data?) async throws -> HTTPResponse {
        try Task.checkCancellation()
        guard let answer = await computer.answer(method, path, body: body.flatMap(JSONValue.parse)) else { throw URLError(.cancelled) }
        return HTTPResponse(status: answer.status, headers: ["content-type": "application/json"], body: answer.json?.encoded() ?? Data())
    }

    func stream(_ method: String, _ path: String, headers: [String: String], body: Data?) async throws -> (RelayResponseHead, AsyncThrowingStream<Data, Error>) {
        let r = try await request(method, path, headers: headers, body: body)
        return (RelayResponseHead(status: r.status, headers: r.headers), AsyncThrowingStream { c in
            if !r.body.isEmpty { c.yield(r.body) }
            c.finish()
        })
    }

    func socket(path: String) async throws -> any BackendSocket {
        let socket = DemoSocket(path: path, computer: computer)
        guard await computer.open(socket) else { throw URLError(.cancelled) }
        return socket
    }

    func shutdown() async { await computer.shutdown() }
}

/// A live link to the demo's computer. It stays open until closed: a page
/// whose link ends dials again.
final class DemoSocket: BackendSocket, @unchecked Sendable {
    let path: String
    let messages: AsyncStream<SocketMessage>
    private let feed: AsyncStream<SocketMessage>.Continuation
    private let computer: DemoComputer

    init(path: String, computer: DemoComputer) {
        self.path = path
        self.computer = computer
        (messages, feed) = AsyncStream.makeStream()
    }

    func push(_ j: JSONValue) { feed.yield(.text(String(decoding: j.encoded(), as: UTF8.self))) }
    func finish() { feed.finish() }

    func send(text: String) async throws {
        guard let j = JSONValue.parse(text) else { return }
        await computer.receive(j, on: path)
    }

    func close() async {
        finish()
        await computer.closed(self)
    }
}

actor DemoComputer {
    struct Answer: Sendable {
        var status = 200
        var json: JSONValue?
    }

    /// How long an agent works before it answers, and the gap between the
    /// pieces of a streamed reply.
    private let working: Duration
    private let gap: Duration

    private var closed = false
    private var sockets: [ObjectIdentifier: DemoSocket] = [:]
    private var tasks: [String: Task<Void, Never>] = [:]

    private var settings = DemoData.settings
    private var threads: [String: JSONValue] = [:]
    private var messages: [String: [JSONValue]] = [:]

    private var agents = DemoData.agents
    private var items: [String: [JSONValue]] = [:]
    /// The row the cursor is on, on a screen that asks, and what was typed
    /// into its row for one's own words.
    private var cursor: [String: Int] = [:]
    private var typed: [String: String] = [:]
    private var snapshotSeq = 1

    private var cards = DemoData.cards
    private var personalSettings = DemoData.personalSettings
    private var hotel: Bool?
    private var routines = DemoData.routines
    private var memories = DemoData.memories

    init(working: Duration = .seconds(2), gap: Duration = .milliseconds(45)) {
        self.working = working
        self.gap = gap
        for c in DemoData.chats {
            threads[c.id] = DemoData.row(c)
            messages[c.id] = DemoData.messages(c)
        }
        for a in agents { items[a.pane] = DemoData.transcript(a.pane) }
    }

    // MARK: Links

    func open(_ s: DemoSocket) -> Bool {
        guard !closed else { return false }
        sockets[ObjectIdentifier(s)] = s
        switch Self.route(s.path).path {
        case "/ws/threads":
            s.push(event("sync_connected", [:]))
            s.push(event("generating_snapshot", ["ids": .array(tasks.keys.filter { threads[$0] != nil }.sorted().map { .string($0) }), "subagents": []]))
        case "/ws/herdr":
            s.push(snapshotFrame)
        default: break
        }
        return true
    }

    func closed(_ s: DemoSocket) { sockets[ObjectIdentifier(s)] = nil }

    func shutdown() {
        closed = true
        for t in tasks.values { t.cancel() }
        tasks = [:]
        for s in sockets.values { s.finish() }
        sockets = [:]
    }

    private func event(_ type: String, _ data: JSONValue) -> JSONValue {
        ["type": .string(type), "data": data, "timestamp": .string(DemoData.iso(.now))]
    }

    private func tell(_ type: String, _ data: JSONValue) {
        let e = event(type, data)
        for s in sockets.values where Self.route(s.path).path == "/ws/threads" { s.push(e) }
    }

    /// A frame from a page: only the chats' link says anything.
    func receive(_ j: JSONValue, on path: String) {
        guard !closed, Self.route(path).path == "/ws/threads", let data = j["data"], let id = data["threadId"]?.string else { return }
        switch j["type"]?.string {
        case "generate_response", "steer_generation": generate(id, data)
        case "stop_generation": stop(id)
        default: break
        }
    }

    // MARK: Requests

    static func route(_ path: String) -> (path: String, query: [String: String]) {
        let c = URLComponents(string: path)
        var q: [String: String] = [:]
        for i in c?.queryItems ?? [] { q[i.name] = i.value ?? "" }
        return (c?.path ?? path, q)
    }

    /// nil: the demo has been left.
    func answer(_ method: String, _ full: String, body: JSONValue?) -> Answer? {
        guard !closed else { return nil }
        let (path, query) = Self.route(full)
        let parts = path.split(separator: "/").map { String($0).removingPercentEncoding ?? String($0) }
        guard parts.first == "api", parts.count > 1 else { return Answer(status: 404) }
        let rest = Array(parts.dropFirst(2))
        let json: JSONValue? = switch parts[1] {
        case "health": ["status": "ok", "name": .string(DemoMode.name), "display": false]
        case "settings": answerSettings(method, rest, body)
        case "models": ["data": DemoData.models]
        case "providers", "skills", "prompts": rest.isEmpty && method == "GET" ? [] : nil
        case "workspaces": rest.isEmpty && method == "GET" ? DemoData.workspaces : nil
        case "thread-labels": rest.isEmpty && method == "GET" ? DemoData.labels : nil
        case "handoff": rest == ["tool-approvals"] || rest == ["user-questions"] ? [] : nil
        case "threads": answerThreads(method, rest, query, body)
        case "messages": answerMessage(method, rest)
        case "herdr": answerHerdr(method, rest, query, body)
        case "legion": rest == ["active"] ? ["ops": []] : nil
        case "boards": answerBoards(method, rest, body)
        case "personal": answerPersonal(method, rest, body)
        case "cron": answerRoutines(method, rest, body)
        case "memories": answerMemories(method, rest, query)
        case "alma": rest == ["vitals"] ? ["level": "awake", "mood": .number(0.7), "energy": .number(0.8), "fatigue": .number(0.2), "valence": .number(0.6)] : nil
        case "quotas": DemoData.quotas
        case "usage": rest == ["stats"] ? DemoData.usage(period: query["period"] ?? "month") : nil
        default: nil
        }
        return json.map { Answer(json: $0) } ?? Answer(status: 404)
    }

    /// A patch, group by group, as the computer merges one.
    private func answerSettings(_ method: String, _ rest: [String], _ body: JSONValue?) -> JSONValue? {
        guard rest.isEmpty else { return nil }
        if method == "PUT", let groups = body?.object {
            var all = settings.object ?? [:]
            for (k, v) in groups { all[k] = all[k]?.merging(v) ?? v }
            settings = .object(all)
        }
        return settings
    }

    // MARK: Chats

    private func answerThreads(_ method: String, _ rest: [String], _ query: [String: String], _ body: JSONValue?) -> JSONValue? {
        guard let id = rest.first else {
            guard method == "POST" else { return .array(threads.values.sorted { ($0["updatedAt"]?.string ?? "") > ($1["updatedAt"]?.string ?? "") }) }
            let now = JSONValue.string(DemoData.iso(.now)), new = "demo-" + UUID().uuidString.lowercased()
            var row: [String: JSONValue] = ["id": .string(new), "title": .string(body?["title"]?.string ?? ChatThread.untitled), "model": .string(DemoData.model),
                                            "isGenerating": false, "isFavorited": false, "createdAt": now, "updatedAt": now, "metadata": [:]]
            if let w = body?["workspaceId"]?.string { row["workspaceId"] = .string(w) }
            threads[new] = .object(row)
            messages[new] = []
            tell("thread_created", .object(row))
            return .object(row)
        }
        guard let row = threads[id] else { return nil }
        switch (method, rest.count > 1 ? rest[1] : nil) {
        case ("GET", nil):
            let all = messages[id] ?? []
            var lower = 0, upper = all.count
            if let b = query["before"] { upper = all.firstIndex { $0["id"]?.string == b } ?? 0 }
            // A tail of 0 asks for the whole chat.
            if let n = (query["tail"] ?? query["limit"]).flatMap({ Int($0) }), n > 0 { lower = max(0, upper - n) }
            return row.merging(["messages": .array(Array(all[lower..<upper])), "messagesOffset": .number(Double(lower)), "messagesTotal": .number(Double(all.count))])
        case ("PUT", nil):
            guard let patch = body?.object else { return row }
            var next = row.object ?? [:]
            for (k, v) in patch { next[k] = k == "metadata" ? next[k]?.merging(v) ?? v : v }
            threads[id] = .object(next)
            tell("thread_updated", .object(next))
            return .object(next)
        case ("DELETE", nil):
            stop(id)
            threads[id] = nil
            messages[id] = nil
            tell("thread_deleted", ["id": .string(id)])
            return ["success": true]
        case ("GET", "turns"):
            return ["turns": .array((messages[id] ?? []).filter { $0["message"]?["role"]?.string == "user" }.map {
                ["id": $0["id"] ?? .null, "text": $0["message"]?["parts"]?.array?.compactMap { $0["text"]?.string }.first.map(JSONValue.string) ?? ""]
            })]
        case ("POST", "read"), ("POST", "pat"): return ["success": true]
        default: return nil
        }
    }

    private func answerMessage(_ method: String, _ rest: [String]) -> JSONValue? {
        guard method == "DELETE", rest.count == 1 else { return nil }
        for (thread, list) in messages where list.contains(where: { $0["id"]?.string == rest[0] }) { remove([rest[0]], from: thread) }
        return ["success": true]
    }

    private func remove(_ ids: [String], from thread: String) {
        guard !ids.isEmpty else { return }
        messages[thread]?.removeAll { ids.contains($0["id"]?.string ?? "") }
        for id in ids { tell("message_deleted", ["id": .string(id), "threadId": .string(thread)]) }
    }

    private func generate(_ thread: String, _ data: JSONValue) {
        guard threads[thread] != nil else { return }
        stop(thread)
        let list = messages[thread] ?? []
        // An edit replaces its message and what came after it; a retry only
        // the replies after the message it answers.
        if let old = data["replaceMessageId"]?.string, let i = list.firstIndex(where: { $0["id"]?.string == old }) {
            remove(list[i...].compactMap { $0["id"]?.string }, from: thread)
        } else if let old = data["retryOfMessageId"]?.string, let i = list.firstIndex(where: { $0["id"]?.string == old }) {
            let from = list[i]["message"]?["role"]?.string == "user" ? i + 1 : i
            remove(list[from...].compactMap { $0["id"]?.string }, from: thread)
        }
        if let user = data["userMessage"], user.object != nil {
            let id = "demo-m-" + UUID().uuidString.lowercased()
            let row: JSONValue = ["id": .string(id), "threadId": .string(thread), "createdAt": .string(DemoData.iso(.now)),
                                  "metadata": data["userMessageMetadata"] ?? [:], "message": user.merging(["id": .string(id)])]
            messages[thread, default: []].append(row)
            tell("message_added", row)
            if threads[thread]?["title"]?.string == ChatThread.untitled,
               let words = user["parts"]?.array?.compactMap({ $0["text"]?.string }).first(where: { !$0.isEmpty }) {
                let title = JSONValue.string(String(words.split(separator: "\n").first?.prefix(40) ?? ""))
                threads[thread] = threads[thread]?.merging(["title": title])
                tell("title_generated", ["id": .string(thread), "threadId": .string(thread), "title": title])
            }
        }
        threads[thread] = threads[thread]?.merging(["updatedAt": .string(DemoData.iso(.now)), "isGenerating": true])
        tell("thread_generating", ["id": .string(thread), "threadId": .string(thread), "isGenerating": true, "model": .string(DemoData.model)])
        tasks[thread] = Task { [gap] in await self.reply(to: thread, gap: gap) }
    }

    private func reply(to thread: String, gap: Duration) async {
        let id = "demo-m-" + UUID().uuidString.lowercased(), at = Date.now
        let meta: [String: JSONValue] = ["model": .string(DemoData.model)]
        do {
            try await Task.sleep(for: gap * 10)
            var said = ""
            var seq = 1
            func put(_ text: String?) -> JSONValue { DemoData.message(id: id, thread: thread, role: "assistant", text: text, at: at, metadata: meta) }
            func delta(_ d: [String: JSONValue]) {
                tell("message_delta", ["threadId": .string(thread), "messageId": .string(id), "deltas": [.object(d.merging(["seq": .number(Double(seq))]) { $1 })]])
                seq += 1
            }
            messages[thread, default: []].append(put(nil))
            tell("message_added", put(nil))
            delta(["type": "part_add", "partIndex": 0, "part": ["type": "text", "text": ""]])
            for piece in Self.pieces(DemoData.reply) {
                try await Task.sleep(for: gap)
                said += piece
                keep(put(said), in: thread)
                delta(["type": "text_append", "partIndex": 0, "text": .string(piece)])
            }
            delta(["type": "text_done", "partIndex": 0])
            tell("message_updated", put(said))
            tell("generation_completed", ["threadId": .string(thread), "assistantMessageId": .string(id)])
            tasks[thread] = nil
            ended(thread)
        } catch {
            // Stopped: `stop` has said so, and what was written stays.
        }
    }

    private func keep(_ row: JSONValue, in thread: String) {
        guard let i = messages[thread]?.lastIndex(where: { $0["id"] == row["id"] }) else { return }
        messages[thread]?[i] = row
    }

    private func stop(_ thread: String) {
        guard let t = tasks.removeValue(forKey: thread) else { return }
        t.cancel()
        tell("generation_stopped", ["threadId": .string(thread), "unprocessedSteerCount": 0])
        ended(thread)
    }

    private func ended(_ thread: String) {
        threads[thread] = threads[thread]?.merging(["updatedAt": .string(DemoData.iso(.now)), "isGenerating": false])
        tell("thread_generating", ["id": .string(thread), "threadId": .string(thread), "isGenerating": false])
    }

    /// A few letters at a time, as a model's words arrive.
    static func pieces(_ text: String) -> [String] {
        var out: [String] = [], i = text.startIndex
        while i < text.endIndex {
            let j = text.index(i, offsetBy: 7, limitedBy: text.endIndex) ?? text.endIndex
            out.append(String(text[i..<j]))
            i = j
        }
        return out
    }

    // MARK: Coding agents

    private var snapshotFrame: JSONValue { ["type": "snapshot", "seq": .number(Double(snapshotSeq)), "snapshot": DemoData.snapshot(agents)] }

    private func agentsChanged() {
        snapshotSeq += 1
        let f = snapshotFrame
        for s in sockets.values where Self.route(s.path).path == "/ws/herdr" { s.push(f) }
    }

    /// Where a chat's transcript ends, counted as the computer counts bytes.
    private func end(_ n: Int) -> JSONValue { .number(Double(n * 100)) }

    private func answerHerdr(_ method: String, _ rest: [String], _ query: [String: String], _ body: JSONValue?) -> JSONValue? {
        switch rest.first {
        case "info": return ["online": true]
        case "mutes": return ["workspaces": [], "tabs": []]
        case "pins": return ["tabs": [], "workspaces": []]
        case "later", "done": return ["tabs": [:]]
        case "ongoing": return ["ongoing": [:], "now": DemoData.ms(.now)]
        case "commands": return ["commands": []]
        case "search": return ["hits": []]
        case "chat" where rest.count == 1:
            let pane = query["pane"] ?? ""
            guard let all = items[pane] else { return nil }
            var lower = 0, upper = all.count
            if let b = query["before"].flatMap({ Int($0) }) { upper = min(upper, b / 100) }
            if let s = query["since"].flatMap({ Int($0) }) { lower = min(upper, s / 100) } else if let n = query["limit"].flatMap({ Int($0) }) { lower = max(0, upper - n) }
            return ["page": ["start": end(lower), "end": end(upper), "items": .array(Array(all[lower..<upper]))], "session_id": .string("s-" + pane), "queued": []]
        case "chat" where rest == ["chat", "turns"]:
            return ["turns": .array((items[query["pane"] ?? ""] ?? []).filter { $0["kind"]?.string == "user" })]
        case "rpc" where method == "POST": return rpc(body?["method"]?.string ?? "", body?["params"])
        default: return nil
        }
    }

    private func rpc(_ method: String, _ params: JSONValue?) -> JSONValue {
        let pane = params?["pane_id"]?.string ?? params?["target"]?.string ?? ""
        func refuse(_ why: String) -> JSONValue { ["error": ["code": "demo", "message": .string(why)]] }
        guard let i = agents.firstIndex(where: { $0.pane == pane }) else {
            return refuse(String(localized: "Not available in the demo."))
        }
        switch method {
        case "pane.read":
            let text = DemoData.screen(agents[i], picked: cursor[pane] ?? 0)
            var read: [String: JSONValue] = ["text": .string(text)]
            if let row = text.components(separatedBy: "\n").firstIndex(where: { $0.contains("❯") }) { read["cursor"] = ["row": .number(Double(row)), "col": 2, "visible": true] }
            return ["result": ["read": .object(read)]]
        case "pane.get":
            return ["result": ["pane": ["pane_id": .string(pane), "agent": .string(agents[i].agent), "scroll": ["max_offset_from_bottom": 0, "offset_from_bottom": 0, "viewport_rows": 37]]]]
        case "agent.prompt":
            say(params?["text"]?.string ?? "", to: pane)
            return ["result": .null]
        case "pane.send_text":
            if agents[i].status == "blocked", let text = params?["text"]?.string {
                if (cursor[pane] ?? 0) == DemoData.question.options.count, agents[i].kind == "ask" { typed[pane, default: ""] += text }
                else if let n = Int(text) { choose(n - 1, in: pane) }
            }
            return ["result": .null]
        case "pane.send_keys":
            for k in params?["keys"]?.array?.compactMap(\.string) ?? [] { press(k, in: pane) }
            return ["result": .null]
        case "pane.focus", "tab.focus", "workspace.focus": return ["result": .null]
        default: return refuse(String(localized: "Not available in the demo."))
        }
    }

    private func press(_ key: String, in pane: String) {
        guard let a = agents.first(where: { $0.pane == pane }) else { return }
        guard a.status == "blocked" else {
            // Esc stops an agent at work.
            if key == "esc", a.status == "working" {
                tasks.removeValue(forKey: pane)?.cancel()
                move(pane, to: "idle")
            }
            return
        }
        let last = a.kind == "ask" ? DemoData.question.options.count : 1
        switch key {
        case "up": cursor[pane] = max(0, (cursor[pane] ?? 0) - 1)
        case "down": cursor[pane] = min(last, (cursor[pane] ?? 0) + 1)
        case "enter": choose(cursor[pane] ?? 0, in: pane)
        case "esc": choose(nil, in: pane)
        default: if let n = Int(key) { choose(n - 1, in: pane) }
        }
    }

    /// An answer to what the agent asks: the option's row, nil for Esc.
    private func choose(_ option: Int?, in pane: String) {
        guard let a = agents.first(where: { $0.pane == pane }), a.status == "blocked" else { return }
        let result: String, reply: String
        if a.kind == "ask" {
            let q = DemoData.question
            let own = typed[pane].flatMap { $0.isEmpty ? nil : $0 }
            if let option, let pick = q.options.indices.contains(option) ? q.options[option].0 : own {
                result = "Your questions have been answered: \"\(q.text)\"=\"\(pick)\". You can now continue with these answers in mind."
                reply = q.options.indices.contains(option)
                    ? DemoData.t("Keeping **\(pick)**. I removed the other layout and its flag, and the checkout tests pass.", "保留**\(pick)**。我删掉了另一种布局和它的开关，结账页的测试全部通过。")
                    : DemoData.agentReply
            } else {
                result = "The user did not answer the questions."
                reply = DemoData.t("I'll leave both layouts as they are.", "那就先保留两种布局。")
            }
        } else if option == 0 {
            result = "Migrated staging: created table edits (0.8 s)"
            reply = DemoData.t("The migration ran on staging in 0.8 seconds, and a note written offline now arrives there.\n\nProduction is untouched. Tell me when you want it there too.",
                               "迁移已在测试环境完成，用时 0.8 秒。离线写的笔记现在可以同步过去了。\n\n正式环境没有变化，需要时告诉我。")
        } else {
            result = "The user declined to run this command."
            reply = DemoData.t("I didn't run it. The code and tests stay ready for when you want the migration.", "没有执行。代码和测试都已准备好，需要迁移时再说。")
        }
        cursor[pane] = nil
        typed[pane] = nil
        if let n = items[pane]?.lastIndex(where: { $0["tool"]?["done"]?.bool == false }), var item = items[pane]?[n].object, var tool = item["tool"]?.object {
            tool["done"] = true
            tool["result"] = .string(result)
            item["tool"] = .object(tool)
            items[pane]?[n] = .object(item)
            push([.object(item)], to: pane)
        }
        move(pane, to: "working")
        finish(pane, with: reply)
    }

    private func say(_ text: String, to pane: String) {
        add(DemoData.said("demo-u-" + UUID().uuidString, "user", text), to: pane)
        move(pane, to: "working")
        finish(pane, with: DemoData.agentReply)
    }

    private func finish(_ pane: String, with reply: String) {
        tasks.removeValue(forKey: pane)?.cancel()
        tasks[pane] = Task { [working] in
            do { try await Task.sleep(for: working) } catch { return }
            self.done(pane, reply)
        }
    }

    private func done(_ pane: String, _ reply: String) {
        tasks[pane] = nil
        add(DemoData.said("demo-a-" + UUID().uuidString, "assistant", reply), to: pane)
        move(pane, to: "done")
    }

    private func add(_ item: JSONValue, to pane: String) {
        items[pane, default: []].append(item)
        push([item], to: pane)
    }

    private func push(_ new: [JSONValue], to pane: String) {
        let f: JSONValue = ["type": "items", "end": end(items[pane]?.count ?? 0), "items": .array(new)]
        for s in sockets.values {
            let r = Self.route(s.path)
            if r.path == "/ws/herdr/chat", r.query["pane"] == pane { s.push(f) }
        }
    }

    private func move(_ pane: String, to status: String) {
        guard let i = agents.firstIndex(where: { $0.pane == pane }) else { return }
        agents[i].status = status
        agents[i].minutes = 0
        if status != "blocked" { agents[i].kind = nil }
        // Its card follows it across the board.
        for n in cards.indices where cards[n]["chat"]?["paneId"]?.string == pane && cards[n]["column"]?.string != "done" {
            cards[n] = cards[n].merging(["chat": DemoData.chat(agents[i]), "needsYou": .bool(status == "blocked"),
                                         "column": status == "done" || status == "idle" ? "review" : "doing"])
        }
        agentsChanged()
        tell("board_changed", ["boardId": .string(DemoData.board)])
        tell("personal_state_changed", [:])
    }

    // MARK: Boards

    private func answerBoards(_ method: String, _ rest: [String], _ body: JSONValue?) -> JSONValue? {
        guard let first = rest.first else { return method == "GET" ? ["boards": [DemoData.board(cards)]] : nil }
        if first == "cards", rest.count > 1 { return answerCard(method, rest[1], rest.count > 2 ? rest[2] : nil, body) }
        guard first == DemoData.board else { return nil }
        switch (method, rest.count > 1 ? rest[1] : nil) {
        case ("GET", nil): return ["board": DemoData.board(cards), "cards": .array(cards)]
        case ("PATCH", nil): return ["board": DemoData.board(cards)]
        case ("POST", "cards"):
            let column = body?["column"]?.string ?? "todo"
            let card: JSONValue = ["id": .string("demo-card-" + UUID().uuidString.lowercased()), "boardId": .string(DemoData.board), "column": .string(column),
                                   "order": .number((cards.compactMap { $0["order"]?.double }.max() ?? 0) + 1)]
            cards.append(card.merging(body ?? [:]))
            boardChanged()
            return ["card": cards[cards.count - 1]]
        default: return nil
        }
    }

    private func answerCard(_ method: String, _ id: String, _ action: String?, _ body: JSONValue?) -> JSONValue? {
        guard let i = cards.firstIndex(where: { $0["id"]?.string == id }) else { return nil }
        switch (method, action) {
        case ("PATCH", nil):
            cards[i] = cards[i].merging(body ?? [:])
        case ("DELETE", nil):
            cards.remove(at: i)
            boardChanged()
            return ["success": true]
        case ("POST", "run"):
            return ["card": cards[i], "error": ["code": "demo", "message": .string(String(localized: "Not available in the demo."))]]
        case ("POST", "send"):
            if let pane = cards[i]["chat"]?["paneId"]?.string { say(body?["text"]?.string ?? "", to: pane) }
        default: return nil
        }
        boardChanged()
        return ["card": cards[i]]
    }

    private func boardChanged() { tell("board_changed", ["boardId": .string(DemoData.board)]) }

    // MARK: Today, routines, memories

    private func answerPersonal(_ method: String, _ rest: [String], _ body: JSONValue?) -> JSONValue? {
        switch rest.first {
        case nil: break
        case "main": break
        case "settings": if method == "PUT", let body { personalSettings = personalSettings.merging(body) }
        case "today": return DemoData.today(approved: hotel, agents: agents)
        case "runs" where rest.count == 1:
            return ["runs": [], "approvals": hotel == nil ? [["id": "hotel", "threadId": .string(DemoData.mainThread), "category": "spend",
                                                              "action": .string(DemoData.t("Book the Kyoto hotel", "预订京都的酒店")), "createdAt": .string(DemoData.iso(.now))]] : [],
                    "herdrChats": []]
        case "past": return ["threads": []]
        case "approvals" where rest.count == 2 && method == "POST":
            hotel = body?["decision"]?.string == "approve"
            tell("personal_state_changed", [:])
            return ["success": true]
        default: return nil
        }
        return DemoData.personal(personalSettings, approved: hotel)
    }

    private func answerRoutines(_ method: String, _ rest: [String], _ body: JSONValue?) -> JSONValue? {
        guard rest.first == "jobs" else { return nil }
        guard rest.count > 1 else { return method == "GET" ? .array(routines) : nil }
        guard let i = routines.firstIndex(where: { $0["id"]?.string == rest[1] }) else { return nil }
        switch (method, rest.count > 2 ? rest[2] : nil) {
        case ("POST", "toggle"): routines[i] = routines[i].merging(["enabled": body?["enabled"] ?? true])
        case ("PUT", nil): routines[i] = routines[i].merging(body ?? [:])
        case ("GET", "runs"): return []
        case ("DELETE", nil):
            routines.remove(at: i)
            return ["success": true]
        default: return nil
        }
        return routines[i]
    }

    private func answerMemories(_ method: String, _ rest: [String], _ query: [String: String]) -> JSONValue? {
        if rest == ["sleep", "status"] { return ["sleeping": false] }
        if method == "DELETE", rest.count == 1 {
            memories.removeAll { $0["id"]?.string == rest[0] }
            return ["success": true]
        }
        guard method == "GET", rest.isEmpty else { return nil }
        let from = min(memories.count, query["offset"].flatMap { Int($0) } ?? 0)
        let to = min(memories.count, from + (query["limit"].flatMap { Int($0) } ?? 50))
        return ["items": .array(Array(memories[from..<to])), "total": .number(Double(memories.count))]
    }
}
