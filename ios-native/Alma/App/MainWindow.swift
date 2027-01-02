// Alma has one window of its own. Since a computer's screen can have a
// window (ScreenWindow), the system offers a second Alma too
// (App Exposé's +, the icon's menu), which the app was never built for: one
// open chat, one draft, one place a notification opens. So the first window
// is Alma; another says so, brings the first to the front and closes.

import SwiftUI
import UIKit

/// Alma's place in a window: taken by the first that asks, before its
/// first frame.
@MainActor
final class MainWindowSeat: ObservableObject {
    private static weak var holder: MainWindowSeat?

    @Published private(set) var holds: Bool
    private weak var scene: UIWindowScene?
    private let observers = ObserverTokens()

    init() {
        holds = Self.holder == nil
        if holds { Self.holder = self }
    }

    /// The window is up. Alma's gives its place up with it: one closed while
    /// a computer's screen stays open must not keep the next out.
    func joined(_ scene: UIWindowScene) {
        guard self.scene !== scene else { return }
        self.scene = scene
        // Only a window that is really there keeps another out.
        if Self.holder !== self, Self.holder?.scene == nil { Self.holder = self }
        if holds != (Self.holder === self) { holds = Self.holder === self }
        guard holds else { return leave(scene) }
        hold(scene)
    }

    private func hold(_ scene: UIWindowScene) {
        AppScenes.clearEarlier()
        observers.tokens = [
            NotificationCenter.default.addObserver(forName: UIScene.didDisconnectNotification, object: scene, queue: .main) { [weak self] _ in
                MainActor.assumeIsolated {
                    guard let self, Self.holder === self else { return }
                    Log.view.info("windows: Alma's own closed")
                    Self.holder = nil
                    // The app may live on in a computer's window.
                    ComposerDrafts.flush()
                    AgentComposerDrafts.flush()
                }
            },
        ]
    }

    private func leave(_ scene: UIWindowScene) {
        Log.view.info("windows: a second Alma; the first to the front")
        observers.tokens = [
            NotificationCenter.default.addObserver(forName: AppScenes.stays, object: scene, queue: nil) { [weak self, weak scene] _ in
                MainActor.assumeIsolated {
                    guard let self, let scene, !self.holds else { return }
                    Self.holder = self
                    self.holds = true
                    self.hold(scene)
                }
            },
        ]
        AppScenes.putAway(scene)
    }
}

/// Alma, or in a second window the word that it is open already.
struct MainWindow: View {
    @StateObject private var seat = MainWindowSeat()
    @Environment(\.openWindow) private var openWindow

    var body: some View {
        Group {
            if seat.holds {
                RootView()
            } else {
                ZStack {
                    Theme.Surface.background.ignoresSafeArea()
                    Text("Alma is open in another window")
                        .font(.subheadline)
                        .foregroundStyle(Theme.Text.secondary)
                        .accessibilityIdentifier("window.second")
                }
            }
        }
        .background(SceneReader { seat.joined($0) })
        .onAppear {
            ScreenWindow.shared.opener = { openWindow(id: ScreenWindow.id, value: $0) }
            #if DEBUG
            DevWindows.start()
            #endif
        }
    }
}

#if DEBUG
/// ALMA_DEV_SECOND_WINDOW=1: a second Alma asked for, as App Exposé's + does.
/// ALMA_DEV_CLOSE_MAIN=1: Alma's own closed while a computer's window is up.
@MainActor
private enum DevWindows {
    private static var started = false

    static func start() {
        guard !started else { return }
        started = true
        let env = ProcessInfo.processInfo.environment
        if env["ALMA_DEV_SECOND_WINDOW"] != nil {
            Task { @MainActor in
                try? await Task.sleep(for: .seconds(5))
                UIApplication.shared.activateSceneSession(for: UISceneSessionActivationRequest(role: .windowApplication))
            }
        }
        if env["ALMA_DEV_CLOSE_MAIN"] != nil {
            Task { @MainActor in
                let app = UIApplication.shared
                while !AppScenes.all.contains(where: { AppScenes.isScreen($0) }) { try? await Task.sleep(for: .seconds(1)) }
                try? await Task.sleep(for: .seconds(3))
                guard let screen = AppScenes.all.first(where: { AppScenes.isScreen($0) }),
                      let own = AppScenes.main, !AppScenes.isScreen(own) else { return }
                // Only a window that shows can be closed.
                AppScenes.showMain()
                try? await Task.sleep(for: .seconds(3))
                app.requestSceneSessionDestruction(own.session, options: nil)
                app.activateSceneSession(for: UISceneSessionActivationRequest(session: screen.session))
            }
        }
    }
}
#endif

/// Tells the window a view is in, as it joins it.
struct SceneReader: UIViewRepresentable {
    let joined: (UIWindowScene) -> Void

    final class Reader: UIView {
        var joined: ((UIWindowScene) -> Void)?
        override func didMoveToWindow() {
            super.didMoveToWindow()
            if let scene = window?.windowScene { joined?(scene) }
        }
    }

    func makeUIView(context: Context) -> Reader {
        let view = Reader()
        view.isUserInteractionEnabled = false
        view.isAccessibilityElement = false
        view.joined = joined
        return view
    }

    func updateUIView(_ view: Reader, context: Context) { view.joined = joined }
}
