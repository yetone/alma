// The silent push a computer sends when what waits in its inbox changed
// (docs/inbox.md, "On the phones"): the number on the app's icon follows, and
// the notifications of a chat that was answered or read on the computer leave
// the phone. Nothing is shown and nothing rings.

import Foundation

struct InboxPush: Equatable, Sendable {
    /// A chat that left the inbox, and when: what was delivered of it until
    /// then can go; one that came later is of something new.
    struct Gone: Equatable, Sendable {
        let chat: PushCenter.Of
        let at: Date
    }

    /// The computer that sent it (`Pairing.pushKey`).
    let mac: String?
    /// How many of its chats wait for a decision.
    let count: Int
    let gone: [Gone]

    init?(_ userInfo: [AnyHashable: Any]) {
        guard let alma = userInfo["alma"] as? [String: Any], alma["kind"] as? String == "inbox",
              let n = (alma["count"] as? String).flatMap(Int.init), n >= 0
        else { return nil }
        mac = alma["mac"] as? String
        count = n
        gone = (alma["gone"] as? String ?? "").split(separator: " ").compactMap(Self.gone)
    }

    /// `alma:<thread>@<ms>` or `herdr:<pane>@<ms>`; a pane's id has colons of
    /// its own.
    private static func gone(_ s: Substring) -> Gone? {
        guard let cut = s.lastIndex(of: "@"), let ms = Double(s[s.index(after: cut)...]) else { return nil }
        let ref = s[..<cut], at = Date(timeIntervalSince1970: ms / 1000)
        if ref.hasPrefix("alma:"), ref.count > 5 { return Gone(chat: .thread(String(ref.dropFirst(5))), at: at) }
        if ref.hasPrefix("herdr:"), ref.count > 6 { return Gone(chat: .pane(String(ref.dropFirst(6))), at: at) }
        return nil
    }
}

/// How many chats wait for a decision on each paired computer, as it last
/// said. Kept, since a push wakes the app with no other computer in reach,
/// and the number on the icon is of them all.
enum InboxCounts {
    static let key = "inbox.counts"

    static func all(_ d: UserDefaults = .standard) -> [String: Int] {
        d.dictionary(forKey: key) as? [String: Int] ?? [:]
    }

    /// Nil: that computer is no longer one of this phone's.
    static func set(_ n: Int?, for computer: String, _ d: UserDefaults = .standard) {
        var all = all(d)
        guard all[computer] != n else { return }
        all[computer] = n
        d.set(all, forKey: key)
    }

    /// The number on the icon. A phone that wants no notifications has none.
    static func badge(of computers: [String], level: NotifyLevel, _ d: UserDefaults = .standard) -> Int {
        guard level != .off else { return 0 }
        let all = all(d)
        return computers.reduce(0) { $0 + (all[$1] ?? 0) }
    }
}
