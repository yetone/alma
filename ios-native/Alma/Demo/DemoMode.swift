// The demo: the app without a computer. Someone who has none to pair yet
// (or App Review, which can't have one) opens `alma://demo`, or taps "Try
// the demo" on the pairing page, and gets the real pages over a made-up
// computer that lives in this app's memory (DemoBackend). It asks nothing
// of any network, keeps nothing, and is gone on the next launch.

import Foundation

enum DemoMode {
    /// Never a stored pairing's: those are UUIDs.
    static let pairingId = "demo"
    static let link = "alma://demo"

    /// "alma://demo", as typed or pasted.
    static func isLink(_ raw: String) -> Bool {
        guard let u = URL(string: raw.trimmingCharacters(in: .whitespacesAndNewlines)) else { return false }
        return u.scheme?.lowercased() == "alma" && u.host?.lowercased() == "demo" && (u.path.isEmpty || u.path == "/")
    }

    /// The made-up computer. The address is never dialled: `.invalid` names
    /// nothing (RFC 2606). It has no screen to show.
    static func pairing(now: Date = .now) -> Pairing {
        Pairing(id: pairingId, link: PairingLink(target: URL(string: "https://demo.invalid")!, e2e: false, code: ""),
                pairedAt: now, name: name, noDisplay: true)
    }

    static func isDemo(_ pairing: String?) -> Bool { pairing == pairingId }

    static var name: String { DemoData.t("Studio Mac", "书房的 Mac") }

    /// What the app's pages wrote under the demo's id (drafts, pins, the
    /// model picked, orders): none of it outlives the demo. Every such key
    /// ends with the computer's id, and no other key ends with this one.
    static func forget(_ d: UserDefaults = .standard) {
        for key in d.dictionaryRepresentation().keys where key.hasSuffix(".\(pairingId)") { d.removeObject(forKey: key) }
    }
}

extension Pairing {
    var isDemo: Bool { DemoMode.isDemo(id) }
}
