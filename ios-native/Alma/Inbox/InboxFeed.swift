// One computer's inbox, kept as it is there: the list is fetched again
// whenever the computer says it changed (/ws/inbox), and what it last was
// stays on disk, so the tab has its count and its rows before the link is up
// and while the computer is away.

import Foundation

@MainActor
final class InboxFeed {
    let computer: String
    let backend: any Backend
    private(set) var list: InboxList?
    /// Nil until the computer has said; false on an Alma from before the inbox.
    private(set) var supported: Bool?
    /// The computer itself has said while this ran: what is here
    /// is not only what was kept from last time.
    private(set) var said = false
    /// A dial failed and none has worked since: the rows are what was seen
    /// last, and can only be looked at.
    private(set) var offline = false
    /// Something above changed.
    var changed: () -> Void = {}

    var api: InboxAPI { InboxAPI(backend: backend) }

    private let store: AgentCache?
    private var loop: Task<Void, Never>?
    private var backoff: Task<Void, Never>?
    private var socket: (any BackendSocket)?
    private var redial = false
    private var fetch: Task<Void, Never>?
    private var fetchAgain = false
    /// The newest list taken from the computer as it runs now: its count
    /// starts over with it.
    private var rev = -1.0

    /// `list`: what another link to the same computer had.
    init(computer: String, backend: any Backend, store: AgentCache?, list: InboxList? = nil) {
        self.computer = computer
        self.backend = backend
        self.store = store
        self.list = list
        if list != nil { supported = true }
    }

    func start() {
        guard loop == nil else { return }
        loop = Task { [weak self] in await self?.run() }
    }

    func stop() {
        loop?.cancel()
        loop = nil
        backoff?.cancel()
        fetch?.cancel()
        fetch = nil
        let s = socket
        socket = nil
        Task { await s?.close() }
    }

    /// The link is up again, or may be: no waiting for the next try.
    func redialNow() {
        redial = true
        backoff?.cancel()
    }

    /// Foreground, with nothing to prove a socket alive: it is dialled anew.
    func kick() {
        redialNow()
        let s = socket
        Task { await s?.close() }
    }

    /// An Alma that had no inbox may have been updated since.
    func recheck() {
        guard supported == false else { return }
        stop()
        supported = nil
        start()
    }

    /// A list the computer sent, unless a newer one is here already.
    func take(_ v: InboxList?) {
        guard let v, v.rev >= rev else { return }
        rev = v.rev
        let had = (list, supported, offline, said)
        list = v
        supported = true
        said = true
        offline = false
        if had.0 != v { store?.save(inbox: v.json) }
        if had.0 != v || had.1 != true || had.2 || !had.3 { changed() }
    }

    /// Asks for the list; once more when it changed while the answer was on
    /// its way.
    func refresh() {
        guard fetch == nil else { fetchAgain = true; return }
        fetchAgain = false
        fetch = Task { [weak self] in
            guard let self else { return }
            let v = try? await api.list()
            guard !Task.isCancelled else { return }
            take(v ?? nil)
            fetch = nil
            if fetchAgain { refresh() }
        }
    }

    /// The same, for a pull of the list.
    func refreshed() async {
        refresh()
        await fetch?.value
    }

    private func run() async {
        // As it was last time, until the computer says. Off the main
        // thread: this runs among a cold start's first frames.
        if list == nil, let store {
            let kept = await Task.detached(priority: .userInitiated) { InboxList(store.inbox()) }.value
            guard !Task.isCancelled else { return }
            if list == nil, let kept {
                list = kept
                supported = true
                changed()
            }
        }
        // Only a definite no hides the inbox; a hiccup is asked again.
        var known = false
        while !known, !Task.isCancelled {
            do {
                if let v = try await api.list() {
                    take(v)
                } else if !Task.isCancelled {
                    supported = false
                    said = true
                    list = nil
                    store?.save(inbox: .null)
                    changed()
                    return
                }
                known = true
            } catch {
                guard !Task.isCancelled else { return }
                away()
                await pause(3)
            }
        }
        var delay = 1.0
        // The list asked for just now; after a link that dropped it is
        // asked for again whatever the count says, which starts over with
        // the computer.
        var fresh = true
        while !Task.isCancelled {
            var heard = false
            if let s = try? await backend.socket(path: "/ws/inbox") {
                socket = s
                for await m in s.messages {
                    guard case .text(let text) = m, let j = JSONValue.parse(text),
                          j["type"]?.string == "inbox_changed", let now = j["data"]?["rev"]?.double else { continue }
                    if !heard { // said once on connecting
                        heard = true
                        delay = 1
                        if offline {
                            offline = false
                            changed()
                        }
                        if !fresh || now < rev { rev = -1 }
                    }
                    if now != rev { refresh() }
                }
                socket = nil
                if heard { fresh = false }
            }
            guard !Task.isCancelled else { return }
            if AppPresence.inBackground {
                await AppPresence.waitUntilActive()
                delay = 1
                redial = true
                continue
            }
            if heard {
                // A tunnel that moved is back at once.
                redial = true
                await pause(0.2)
                continue
            }
            if redial {
                redial = false
                await pause(0.3)
                continue
            }
            away()
            await pause(delay)
            delay = min(delay * 2, 8)
        }
    }

    private func away() {
        guard !offline, !AppPresence.inBackground else { return }
        offline = true
        changed()
    }

    /// Waits, or less when the link says it is back.
    private func pause(_ seconds: Double) async {
        let wait = Task { _ = try? await Task.sleep(for: .seconds(seconds)) }
        backoff = wait
        await withTaskCancellationHandler { await wait.value } onCancel: { wait.cancel() }
        backoff = nil
    }
}

extension AgentCache {
    func inbox() -> JSONValue? { read("inbox.json") }
    func save(inbox: JSONValue) { write(inbox, "inbox.json") }
}
