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
    /// How many of those live on which other computer, by its `core`: one that
    /// is paired too tells of them itself.
    let far: [String: Int]
    let gone: [Gone]

    init?(_ userInfo: [AnyHashable: Any]) {
        guard let alma = userInfo["alma"] as? [String: Any], alma["kind"] as? String == "inbox",
              let n = (alma["count"] as? String).flatMap(Int.init), n >= 0
        else { return nil }
        mac = alma["mac"] as? String
        count = n
        far = Dictionary((alma["far"] as? String ?? "").split(separator: " ").compactMap { s in
            guard let cut = s.lastIndex(of: ":"), cut > s.startIndex, let k = Int(s[s.index(after: cut)...]), k > 0 else { return nil }
            return (String(s[..<cut]), k)
        }, uniquingKeysWith: +)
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

/// Once a day, what waits (Settings → Daily Inbox Reminder): a tap opens the
/// inbox. It is of no chat, so `PushInfo` leaves it alone.
struct InboxReminder: Equatable, Sendable {
    let quiet: Bool

    init?(_ userInfo: [AnyHashable: Any]) {
        guard let alma = userInfo["alma"] as? [String: Any], alma["kind"] as? String == "reminder" else { return nil }
        quiet = alma["quiet"] as? String == "1"
    }

    /// The times on offer: the hours, and what was picked on the computer if
    /// it is none of them.
    static func times(with at: String) -> [String] {
        let hours = (0..<24).map { String(format: "%02d:00", $0) }
        return at.isEmpty || hours.contains(at) ? hours : (hours + [at]).sorted()
    }

    /// "HH:MM" as the phone writes a time.
    static func shown(_ at: String) -> String {
        let n = at.split(separator: ":").compactMap { Int($0) }
        guard n.count == 2, let d = Calendar.current.date(from: DateComponents(year: 2001, month: 1, day: 1, hour: n[0], minute: n[1])) else { return at }
        return d.formatted(date: .omitted, time: .shortened)
    }
}

/// How many chats wait for a decision on each paired computer, as it last
/// said. Kept, since a push wakes the app with no other computer in reach,
/// and the number on the icon is of them all.
enum InboxCounts {
    static let key = "inbox.counts"
    /// Those of a computer that live on others (`InboxPush.far`), and what
    /// each computer is known by there (`InboxList.core`).
    static let farKey = "inbox.counts.far"
    static let coresKey = "inbox.cores"

    static func all(_ d: UserDefaults = .standard) -> [String: Int] {
        d.dictionary(forKey: key) as? [String: Int] ?? [:]
    }

    /// Nil: that computer is no longer one of this phone's.
    static func set(_ n: Int?, far: [String: Int] = [:], for computer: String, _ d: UserDefaults = .standard) {
        keep(n, key, computer, d)
        keep(far.isEmpty ? nil : far, farKey, computer, d)
        if n == nil { keep(String?.none, coresKey, computer, d) }
    }

    static func set(core: String, for computer: String, _ d: UserDefaults = .standard) {
        keep(core.isEmpty ? nil : core, coresKey, computer, d)
    }

    private static func keep<V: Equatable>(_ v: V?, _ key: String, _ computer: String, _ d: UserDefaults) {
        var all = d.dictionary(forKey: key) as? [String: V] ?? [:]
        guard all[computer] != v else { return }
        all[computer] = v
        d.set(all, forKey: key)
    }

    /// The number on the icon: a chat that several of the computers list is
    /// one. A phone that wants no notifications has none.
    static func badge(of computers: [String], level: NotifyLevel, _ d: UserDefaults = .standard) -> Int {
        guard level != .off else { return 0 }
        let all = all(d)
        let far = d.dictionary(forKey: farKey) as? [String: [String: Int]] ?? [:]
        let cores = d.dictionary(forKey: coresKey) as? [String: String] ?? [:]
        let here = Set(computers.filter { all[$0] != nil }.compactMap { cores[$0] })
        var n = 0, strange: [String: Int] = [:]
        for c in computers {
            guard let has = all[c] else { continue }
            let of = far[c] ?? [:]
            n += max(0, has - of.values.reduce(0, +))
            // Of a computer that isn't paired, by whoever lists the most.
            for (core, k) in of where !here.contains(core) { strange[core] = max(strange[core] ?? 0, k) }
        }
        return n + strange.values.reduce(0, +)
    }
}
