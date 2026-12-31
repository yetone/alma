// Breaks a launch crash loop. A launch that hangs (the watchdog kills an
// app whose first frame never commits; the reader sees the white launch
// screen) or crashes before it settles leaves its mark behind. After two
// such launches in a row the next one opens in safe mode: the chat list
// as home instead of Alma's conversation, and no herdr page restored. It
// stays that way for this build until the reader asks to open normally;
// a new build tries normally again, since it may carry the fix.

import Foundation
import Observation
import UIKit

@MainActor
@Observable
final class LaunchGuard {
    static let shared = LaunchGuard()

    /// Launches since the last one that settled.
    private static let unfinishedKey = "launch.unfinished"
    /// The build that went into safe mode.
    private static let safeBuildKey = "launch.safeModeBuild"
    /// Unsettled launches in a row before the next goes safe.
    static let threshold = 2
    /// How long the app must stay in the foreground to count as settled.
    static let settleDelay: Duration = .seconds(5)

    /// The launch page is the chat list, and nothing is restored.
    private(set) var safeMode: Bool
    /// A word to the reader about safe mode is due (once per launch).
    var alertPending: Bool

    @ObservationIgnored private let defaults: UserDefaults
    @ObservationIgnored private var settled = false
    /// This launch is among the unfinished ones.
    @ObservationIgnored private var counted = true
    @ObservationIgnored private var settleTask: Task<Void, Never>?

    init(defaults d: UserDefaults = .standard,
         build: String = Bundle.main.object(forInfoDictionaryKey: "CFBundleVersion") as? String ?? "") {
        defaults = d
        let unfinished = d.integer(forKey: Self.unfinishedKey)
        let safeBuild = d.string(forKey: Self.safeBuildKey)
        if let safeBuild, safeBuild != build {
            // A new build: it may carry the fix, so try normally again.
            d.removeObject(forKey: Self.safeBuildKey)
        }
        let carried = safeBuild == build
        let entering = !carried && unfinished >= Self.threshold
        let safe = carried || entering
        safeMode = safe
        alertPending = safe
        if entering {
            d.set(build, forKey: Self.safeBuildKey)
            d.set(0, forKey: Self.unfinishedKey)
        }
        // This launch is unfinished until it settles. Prewarming stops
        // before `main`; a launch for a push or a notification's button is
        // taken back once it has got that far (`ranInBackground`).
        d.set((entering ? 0 : unfinished) + 1, forKey: Self.unfinishedKey)
        #if DEBUG
        // Screenshot runs relaunch the app every few seconds, which reads
        // as launches that never settled: ALMA_DEV_NO_SAFE_MODE=1.
        if ProcessInfo.processInfo.environment["ALMA_DEV_NO_SAFE_MODE"] != nil {
            safeMode = false
            alertPending = false
            d.removeObject(forKey: Self.safeBuildKey)
            d.set(0, forKey: Self.unfinishedKey)
        }
        #endif
        Log.app.info("launch guard: \(unfinished) unsettled before, safe mode \(safe ?(entering ? "entered" : "kept") : "off")")
    }

    /// The system started the app for a push or a notification's button:
    /// it has done its work with nothing on screen, and iOS ending it later
    /// is no hang. It counts from when a screen comes up.
    func ranInBackground(center: NotificationCenter = .default) {
        guard counted, !settled, settleTask == nil else { return }
        counted = false
        defaults.set(max(0, defaults.integer(forKey: Self.unfinishedKey) - 1), forKey: Self.unfinishedKey)
        // Before the first frame, which is what hangs.
        _ = center.addObserver(forName: UIScene.willEnterForegroundNotification, object: nil, queue: nil) { [weak self] _ in
            MainActor.assumeIsolated { self?.countAgain() }
        }
    }

    private func countAgain() {
        guard !counted else { return }
        counted = true
        defaults.set(defaults.integer(forKey: Self.unfinishedKey) + 1, forKey: Self.unfinishedKey)
    }

    /// The scene is active: settled once it has stayed so for a while.
    /// A hung main thread never gets here, nor does a crash in the first
    /// seconds (such as a restored page that crashes as it draws).
    func sceneActive() {
        countAgain()
        guard !settled, settleTask == nil else { return }
        settleTask = Task { [weak self] in
            try? await Task.sleep(for: Self.settleDelay)
            guard let self, !Task.isCancelled else { return }
            self.settleTask = nil
            self.markSettled()
        }
    }

    /// Leaving the foreground before settling. Leaving for the background
    /// is the reader's doing, not a crash: the launch counts as settled,
    /// or iOS reclaiming a backgrounded app would read as a hang.
    func sceneLeft(toBackground: Bool) {
        settleTask?.cancel()
        settleTask = nil
        if toBackground { markSettled() }
    }

    func markSettled() {
        guard !settled else { return }
        settled = true
        defaults.set(0, forKey: Self.unfinishedKey)
        Log.app.info("launch settled")
    }

    /// The reader asks for the normal home. If that hangs or crashes again,
    /// the next launch goes straight back to safe mode.
    func openNormally() {
        Log.app.info("launch guard: leaving safe mode")
        let d = defaults
        d.removeObject(forKey: Self.safeBuildKey)
        d.set(Self.threshold, forKey: Self.unfinishedKey)
        settled = false
        alertPending = false
        safeMode = false
        settleTask?.cancel()
        settleTask = nil
        sceneActive()
    }
}
