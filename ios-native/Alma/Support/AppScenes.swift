// Which of the app's windows is which. Alma lives in one window; on an iPad
// a computer's screen may have one of its own (ScreenWindow).
// Code that wants "the window" (to present over, to measure) means Alma's:
// taken as the first of the connected scenes, it could be a screen's.

import UIKit

@MainActor
enum AppScenes {
    /// The windows that show a computer's screen and nothing else.
    private static let screens = NSHashTable<UIScene>.weakObjects()
    /// Their sessions, which outlive a window the system put away.
    private static var screenSessions: Set<String> = []

    static func noteScreen(_ scene: UIScene) {
        guard !screens.contains(scene) else { return }
        screens.add(scene)
        screenSessions.insert(scene.session.persistentIdentifier)
    }

    static func isScreen(_ scene: UIScene) -> Bool { screens.contains(scene) }

    /// Windows on their way out (see putAway).
    private static var leaving: Set<String> = []
    /// Those of them the system did not take, out of sight.
    private static var left: Set<String> = []
    private static var seen: (any NSObjectProtocol)?

    static var all: [UIWindowScene] {
        UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }
    }

    /// Alma's own. All of them where only a screen's is open: something to
    /// measure by beats nothing.
    static var mains: [UIWindowScene] {
        let all = all
        guard all.count > 1 else { return all }
        let own = all.filter(isAlma)
        return own.isEmpty ? all : own
    }

    private static func isAlma(_ scene: UIWindowScene) -> Bool {
        !isScreen(scene) && !leaving.contains(scene.session.persistentIdentifier)
    }

    /// Posted with a window that was to go and stays, as Alma's.
    static let stays = Notification.Name("AppScenes.stays")

    /// The system ends an app whose last window goes ("killed from app
    /// switcher", iPadOS 27.2), and a window asked for in the same breath
    /// then starts it from nothing. So with Alma's own closed, the one that
    /// was to go becomes Alma's.
    private static func staysAsAlma(_ scene: UIWindowScene) -> Bool {
        guard !all.contains(where: { $0 !== scene && isAlma($0) && $0.session.role == .windowApplication }) else { return false }
        Log.view.info("windows: no other one is Alma's; this one stays as it")
        keep(scene)
        screens.remove(scene)
        screenSessions.remove(scene.session.persistentIdentifier)
        NotificationCenter.default.post(name: stays, object: scene)
        return true
    }

    /// Alma's window, the one in use before one that is out of sight.
    static var main: UIWindowScene? {
        let mains = mains
        return mains.first { $0.activationState == .foregroundActive } ?? mains.first
    }

    /// Alma's window to the front: the one there is, one the system put
    /// away, or a new one. `over`: one that shows is asked for too, so that
    /// it stays when the window over it goes.
    static func showMain(over: Bool = false) {
        let all = all
        let own = all.filter { isAlma($0) && $0.session.role == .windowApplication }
        // One window: the system brings it up by itself.
        guard all.count > 1 || own.isEmpty, UIApplication.shared.supportsMultipleScenes else { return }
        if !over, own.contains(where: { $0.activationState == .foregroundActive || $0.activationState == .foregroundInactive }) { return }
        let kept = UIApplication.shared.openSessions.first { session in
            session.role == .windowApplication && session.scene == nil
                && !screenSessions.contains(session.persistentIdentifier)
                && !leaving.contains(session.persistentIdentifier)
        }
        let request = (own.first?.session ?? kept).map { UISceneSessionActivationRequest(session: $0) }
            ?? UISceneSessionActivationRequest(role: .windowApplication)
        Log.view.info("windows: Alma's own to the front (\(own.isEmpty ? kept == nil ? "a new one" : "put away" : "out of sight"))")
        UIApplication.shared.activateSceneSession(for: request) { error in
            let why = error.localizedDescription
            Log.view.info("windows: Alma's own did not come up: \(why)")
        }
    }

    /// Takes a window off the iPad. With Full Screen Apps and Windowed Apps
    /// the system does that only to one in sight: for any other it turns the
    /// request down without a word ("vetoed by request validator", iPadOS
    /// 27.2); with Stage Manager it mostly does it to all. So one out of
    /// sight may stay among the recent apps, emptied; it goes the moment it
    /// is looked at, unless it is wanted again by then (`keep`).
    static func putAway(_ scene: UIWindowScene) {
        guard !staysAsAlma(scene) else { return }
        guard leaving.insert(scene.session.persistentIdentifier).inserted else { return }
        watchLeaving()
        guard scene.activationState == .background else { return remove(scene) }
        destroy(scene)
        Task { @MainActor in
            try? await Task.sleep(for: .seconds(1))
            guard isLeaving(scene) else { return }
            left.insert(scene.session.persistentIdentifier)
            // Drawn again without what it showed, for the app switcher.
            UIApplication.shared.requestSceneSessionRefresh(scene.session)
        }
    }

    /// A window that was put away and is there for good, out of sight.
    static func isLeft(_ scene: UIWindowScene) -> Bool {
        left.contains(scene.session.persistentIdentifier) && isLeaving(scene) && scene.activationState == .background
    }

    /// It is wanted again.
    static func keep(_ scene: UIWindowScene) {
        leaving.remove(scene.session.persistentIdentifier)
        left.remove(scene.session.persistentIdentifier)
    }

    /// Put away, and not gone yet.
    static func isLeaving(_ scene: UIWindowScene?) -> Bool {
        guard let scene, !leaving.isEmpty else { return false }
        return leaving.contains(scene.session.persistentIdentifier) && all.contains(scene)
    }

    private static func watchLeaving() {
        guard seen == nil else { return }
        seen = NotificationCenter.default.addObserver(forName: UIScene.willEnterForegroundNotification, object: nil, queue: .main) { note in
            let scene = note.object as? UIWindowScene
            MainActor.assumeIsolated {
                if let scene, isLeaving(scene) { remove(scene) }
            }
        }
    }

    private static var clearing: (any NSObjectProtocol)?

    /// Lets go of the windows of earlier runs. The system remembers each for
    /// good: an app that ended with a computer's window open left that one
    /// behind, and the next time it asked for a new one. None of them shows
    /// anything any more. Once, when Alma's own is up; a start in the
    /// background has no window yet, and would take Alma's for one of them.
    /// Outside Stage Manager the system turns this down too (see putAway),
    /// and they stay among the recent apps until swiped away or opened.
    static func clearEarlier() {
        guard clearing == nil, UIApplication.shared.supportsMultipleScenes else { return }
        var done = false
        clearing = NotificationCenter.default.addObserver(forName: UIScene.didActivateNotification, object: nil, queue: .main) { _ in
            MainActor.assumeIsolated {
                guard !done else { return }
                done = true
                Task { @MainActor in
                    try? await Task.sleep(for: .seconds(3))
                    let old = asleep
                    guard !old.isEmpty else { return }
                    Log.view.info("windows: \(old.count) of earlier runs let go of")
                    old.forEach(destroy)
                }
            }
        }
    }

    /// Windows the system remembers that are not up, and not this run's own.
    private static var asleep: [UISceneSession] {
        UIApplication.shared.openSessions.filter {
            $0.role == .windowApplication && $0.scene == nil && !screenSessions.contains($0.persistentIdentifier)
        }
    }

    private static func destroy(_ scene: UIWindowScene) { destroy(scene.session) }

    private static func destroy(_ session: UISceneSession) {
        UIApplication.shared.requestSceneSessionDestruction(session, options: nil) { error in
            let why = error.localizedDescription
            Log.view.info("windows: one does not close: \(why)")
        }
    }

    private static func remove(_ scene: UIWindowScene) {
        Task { @MainActor in
            for _ in 0..<3 {
                // One still on its way to the front cannot go yet.
                if scene.activationState != .foregroundActive {
                    for _ in 0..<20 where scene.activationState != .foregroundActive { try? await Task.sleep(for: .milliseconds(100)) }
                    try? await Task.sleep(for: .milliseconds(700))
                }
                guard isLeaving(scene), scene.activationState == .foregroundActive, !staysAsAlma(scene) else { return }
                destroy(scene)
                // Right after, not before: a full-screen window that goes
                // leaves the Home Screen, and one with Alma's over it stays.
                showMain(over: true)
                try? await Task.sleep(for: .seconds(1))
                guard isLeaving(scene) else { return }
                Log.view.info("windows: one is still there")
            }
        }
    }

    #if DEBUG
    static var debugAsleep: Int { asleep.count }

    /// "main", "screen", or "left" for one put away that is still there.
    static func debugName(_ scene: UIWindowScene) -> String {
        isLeaving(scene) ? "left" : isScreen(scene) ? "screen" : "main"
    }
    #endif
}
