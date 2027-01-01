import Foundation

/// The computers' lists put together, with an agent's chat once: several
/// computers can show the same one, the one it runs on and those that see it
/// from afar. The same rule as the desktop's (ibx_far.go, `ibxMerge`).
struct InboxMerge {
    struct Source {
        let computer: String
        let list: InboxList
        /// It can't be reached: the list is what was seen last.
        let away: Bool
    }

    let rows: [InboxRow]
    let past: [InboxRow]
    /// The rows left out, by the chat they are of.
    let copies: [String: [InboxRow]]
    /// The row that stands for one left out, by its id.
    let stands: [String: String]

    /// The row comes from the computer its chat runs on while that one
    /// answers, also when it has nothing to say about the chat; else from the
    /// first that does.
    init(_ src: [Source]) {
        var home: [String: Int] = [:]
        for (i, s) in src.enumerated() where !s.list.core.isEmpty && !s.away && home[s.list.core] == nil {
            home[s.list.core] = i
        }
        var from: [String: (src: Int, rank: Int)] = [:]
        for (i, s) in src.enumerated() {
            for it in s.list.items + s.list.read where !it.open.mesh.isEmpty {
                let core = String(it.open.mesh.prefix { $0 != "|" })
                let pick: (src: Int, rank: Int) = if let h = home[core] {
                    (h, 0)
                } else if s.away {
                    (i, s.list.core == core ? 2 : 3)
                } else {
                    (i, 1)
                }
                if let had = from[it.open.mesh], had.rank <= pick.rank { continue }
                from[it.open.mesh] = pick
            }
        }
        var left: [String: [InboxRow]] = [:]
        var shown: [String: String] = [:]
        func listed(_ of: (InboxList) -> [InboxItem]) -> [InboxRow] {
            src.enumerated().flatMap { i, s in
                of(s.list).map { InboxRow(computer: s.computer, item: $0) }.filter { r in
                    let chat = r.item.open.mesh
                    guard !chat.isEmpty else { return true }
                    guard from[chat]?.src == i else {
                        left[chat, default: []].append(r)
                        return false
                    }
                    if shown[chat] == nil { shown[chat] = r.id }
                    return true
                }
            }
        }
        rows = listed { $0.items }
        past = listed { $0.read }
        copies = left
        var stands: [String: String] = [:]
        for (chat, rs) in left {
            guard let id = shown[chat] else { continue }
            for r in rs { stands[r.id] = id }
        }
        self.stands = stands
    }
}
