// A computer's screen in a window of its own, on an iPad: the full page,
// with all of its input, beside Alma or over it. The page it came from
// shows a note meanwhile (ScreenAwayNote) and never the picture too, so one
// page at a time holds the keyboard, the pointer and the room the computer
// fits its display to. One window for each computer.

import SwiftUI
import UIKit

/// Which windows are asked for and up, by their token: what is held for a
/// window is let go of once, however it ends. Values only, for tests.
nonisolated struct ScreenWindowBook: Equatable, Sendable {
    enum Phase: Equatable, Sendable { case opening, open }
    private(set) var phases: [String: Phase] = [:]

    mutating func ask(_ token: String) { phases[token] = .opening }

    /// Its window is up. False for one nothing is known of: a window the
    /// system brought back from an earlier run.
    mutating func joined(_ token: String) -> Bool {
        guard phases[token] != nil else { return false }
        phases[token] = .open
        return true
    }

    /// Closed, or never came. True the one time something is to be let go.
    mutating func ended(_ token: String) -> Bool { phases.removeValue(forKey: token) != nil }

    func waits(_ token: String) -> Bool { phases[token] == .opening }
}

@MainActor @Observable
final class ScreenWindow {
    static let shared = ScreenWindow()
    nonisolated static let id = "screen"

    /// iPad only. An iPhone Duo says it has windows too, but it keeps every
    /// one that closes as an empty card among the recent apps.
    static var supported: Bool {
        UIDevice.current.userInterfaceIdiom == .pad && UIApplication.shared.supportsMultipleScenes
    }

    private struct Entry {
        let live: ScreenLiveModel
        weak var scene: UIWindowScene?
    }

    private struct Scene { weak var scene: UIWindowScene? }

    private var book = ScreenWindowBook()
    private var entries: [String: Entry] = [:]
    /// Windows that were closed while out of sight: the system keeps those
    /// (AppScenes.putAway), and the next screen takes one over.
    @ObservationIgnored private var emptied: [String: Scene] = [:]
    /// Windows that were closed while they were the app's only one, and are
    /// Alma's since (AppScenes.stays).
    private var turned: Set<String> = []
    /// The screen just disconnected by hand: its page elsewhere closes too.
    private(set) weak var ended: ScreenLiveModel?

    /// SwiftUI's own way to open a window, from the app's root.
    @ObservationIgnored var opener: ((String) -> Void)?
    @ObservationIgnored private let observers = ObserverTokens()
    @ObservationIgnored private var watching = false

    private init() {
        let center = NotificationCenter.default
        observers.tokens = [
            center.addObserver(forName: UIScene.didDisconnectNotification, object: nil, queue: .main) { note in
                let scene = (note.object as? UIScene).map(ObjectIdentifier.init)
                MainActor.assumeIsolated { ScreenWindow.shared.disconnected(scene) }
            },
            center.addObserver(forName: AppScenes.stays, object: nil, queue: nil) { note in
                let scene = note.object as? UIWindowScene
                MainActor.assumeIsolated { ScreenWindow.shared.stays(scene) }
            },
        ]
    }

    // MARK: What the pages ask

    /// The screen a window shows; nil once it is closed, or for a window of an earlier run.
    func live(_ token: String) -> ScreenLiveModel? { entries[token]?.live }

    /// The window of `token` is Alma's now.
    func isAlma(_ token: String) -> Bool { turned.contains(token) }

    /// `model`'s picture is in a window of its own, or on its way there.
    func shows(_ model: ScreenLiveModel) -> Bool { entries.values.contains { $0.live === model } }

    /// The model in the window of `model`'s computer: a page opened from
    /// another place shows that one's note, not a second stream.
    func showing(sameAs model: ScreenLiveModel) -> ScreenLiveModel? {
        guard let id = model.computerID else { return nil }
        return entries.values.first { $0.live !== model && $0.live.computerID == id }?.live
    }

    func window(of model: ScreenLiveModel) -> UIWindow? {
        entries.values.first { $0.live === model }?.scene?.windows.first
    }

    // MARK: Opening and closing

    func open(_ model: ScreenLiveModel) {
        guard Self.supported, !shows(model) else { return }
        guard let opener else { return model.noteWindowFailed() }
        emptied = emptied.filter { $0.value.scene != nil }
        let left = emptied.first { $0.value.scene.map(AppScenes.isLeft) == true }
        let token = left?.key ?? UUID().uuidString
        ended = nil
        book.ask(token)
        model.retain()
        model.beginFloating()
        entries[token] = Entry(live: model)
        watchRequests()
        Log.view.info("screen window: asked for\(left == nil ? "" : ", one is left")")
        if let scene = left?.value.scene {
            emptied[token] = nil
            AppScenes.keep(scene)
            UIApplication.shared.activateSceneSession(for: UISceneSessionActivationRequest(session: scene.session)) { _ in
                Task { @MainActor in self.failed(token, model) }
            }
            return joined(token, scene)
        }
        opener(token)
        Task { @MainActor in
            try? await Task.sleep(for: .seconds(8))
            if book.waits(token) { failed(token, model) }
        }
    }

    private func failed(_ token: String, _ model: ScreenLiveModel) {
        guard entries[token]?.live === model else { return }
        Log.view.info("screen window: never came")
        end(token)
        model.noteWindowFailed()
    }

    /// The window of `token` joined the screen.
    func joined(_ token: String, _ scene: UIWindowScene) {
        guard entries[token]?.scene !== scene, book.joined(token) else { return }
        entries[token]?.scene = scene
        AppScenes.noteScreen(scene)
        scene.title = entries[token]?.live.computerName
        Log.view.info("screen window: up")
    }

    /// "Bring Back", and the page's own close in the window.
    func close(_ model: ScreenLiveModel) {
        for (token, entry) in entries where entry.live === model { close(token, entry) }
    }

    /// "Bring Back" in the window. Where Alma's own was closed there is no
    /// page to go back to: one is put up, over Alma in this window.
    func bringBack(_ model: ScreenLiveModel) {
        let tokens = entries.filter { $0.value.live === model }.map(\.key)
        close(model)
        guard tokens.contains(where: turned.contains) else { return }
        Task { @MainActor in
            // The Session sheet is on its way out with the page under it.
            for _ in 0..<30 {
                try? await Task.sleep(for: .milliseconds(50))
                if let root = AppScenes.main?.keyWindow?.rootViewController, root.presentedViewController == nil { break }
            }
            let shown = SystemPiP.present(model)
            Log.view.info("screen window: its page over Alma (\(shown))")
        }
    }

    /// Disconnect, in the window: the page that waits for it goes as well.
    func disconnect(_ model: ScreenLiveModel) {
        ended = model
        close(model)
        Task { @MainActor in
            try? await Task.sleep(for: .seconds(1))
            if ended === model { ended = nil }
        }
    }

    /// The computer was removed from this device.
    func close(computer id: String) {
        for (token, entry) in entries where entry.live.computerID == id { close(token, entry) }
    }

    /// Alma shows another computer now: the windows' links are new ones.
    func computerSwitched() {
        for entry in entries.values { entry.live.followComputer() }
    }

    private func close(_ token: String, _ entry: Entry) {
        guard let scene = entry.scene else { return end(token) }
        // The page lets go of the keyboard and the stream before its window
        // is torn down, and the one it came from has the picture at once.
        end(token, lingers: true)
        emptied[token] = Scene(scene: scene)
        scene.title = nil
        AppScenes.putAway(scene)
    }

    private func stays(_ scene: UIWindowScene?) {
        guard let scene, let token = emptied.first(where: { $0.value.scene === scene })?.key else { return }
        emptied[token] = nil
        turned.insert(token)
    }

    private func disconnected(_ scene: ObjectIdentifier?) {
        for (token, entry) in entries where book.phases[token] == .open {
            guard let its = entry.scene else { end(token); continue }
            if ObjectIdentifier(its) == scene { end(token) }
        }
    }

    /// `lingers`: its page in Alma's window takes the stream over, once
    /// that window is in front and drawn again.
    private func end(_ token: String, lingers: Bool = false) {
        guard book.ended(token), let live = entries.removeValue(forKey: token)?.live else { return }
        Log.view.info("screen window: closed")
        live.restInput()
        // Its page in Alma's window may be out of sight.
        live.noteWindow(seen: AppScenes.main?.activationState != .background)
        guard lingers else { return live.release() }
        Task { @MainActor in
            try? await Task.sleep(for: .seconds(2))
            live.release()
        }
    }

    // MARK: Alma asked for from outside

    /// A notification, a link or a shortcut opens in Alma's window. With a
    /// screen's in front the system brings up that one, and Alma's has to
    /// come forward for what was asked to be seen.
    private func watchRequests() {
        guard !watching, !entries.isEmpty, let app = AppDelegate.app else { return }
        watching = true
        let asked = Self.asks(app)
        withObservationTracking {
            _ = Self.asks(app)
        } onChange: { [weak self] in
            Task { @MainActor in
                guard let self else { return }
                self.watching = false
                if !self.entries.isEmpty, !asked { AppScenes.showMain() }
                self.watchRequests()
            }
        }
    }

    private static func asks(_ app: AppModel) -> Bool {
        app.requestedThreadId != nil || app.pendingIntent != nil || app.composeLink != nil || app.pendingPairingLink != nil
            || app.requestedInbox != nil || app.requestedLegion != nil || app.pendingShare != nil
    }

    #if DEBUG
    /// For UI tests: the windows there are, and who holds the stream.
    func debugLine(_ live: ScreenLiveModel) -> String {
        let scenes = AppScenes.all.map(AppScenes.debugName).sorted().joined(separator: "+")
        let front = AppScenes.all.filter { $0.activationState == .foregroundActive }
            .map(AppScenes.debugName).sorted().joined(separator: "+")
        return "scenes=\(scenes) front=\(front) unseen=\(live.debugUnseen) phases=\(book.phases.values.map { "\($0)" }.joined(separator: "+")) holders=\(live.debugHolders) rests=\(live.debugRests) resting=\(live.debugResting) asleep=\(AppScenes.debugAsleep)"
    }
    #endif
}

/// The whole of a computer's own window. A window the system brought back
/// from an earlier run has no screen any more: it is Alma. So is one that
/// was closed as the app's last.
struct ScreenWindowPage<Alma: View>: View {
    private let token: String
    private let app: AppModel
    private let onOpen: (URL) -> Void
    private let alma: Alma
    /// Asked for by this run of the app.
    @State private var isScreen: Bool

    init(token: String?, app: AppModel, onOpen: @escaping (URL) -> Void, @ViewBuilder alma: () -> Alma) {
        self.token = token ?? ""
        self.app = app
        self.onOpen = onOpen
        self.alma = alma()
        _isScreen = State(initialValue: token.flatMap { ScreenWindow.shared.live($0) } != nil)
    }

    var body: some View {
        if isScreen, !ScreenWindow.shared.isAlma(token) {
            ZStack {
                Color.black.ignoresSafeArea()
                // Gone with the picture, before the window itself is. A
                // window that is taken over shows another one.
                if let live = ScreenWindow.shared.live(token) {
                    ScreenLiveView(live: live) { ScreenWindow.shared.close(live) }
                        .id(ObjectIdentifier(live))
                        .environment(\.inScreenWindow, true)
                }
            }
            .background(SceneReader { ScreenWindow.shared.joined(token, $0) })
            .background(WindowAppearanceAnchor())
            .modifier(AppSurroundings(app: app))
            .focusedSceneValue(\.screenWindow, true)
            // A link the system hands to this window is Alma's all the same.
            .onOpenURL { onOpen($0) }
            .handlesExternalEvents(preferring: [], allowing: [])
        } else {
            alma
        }
    }
}

extension EnvironmentValues {
    /// The page is the whole of its window (ScreenWindow).
    @Entry var inScreenWindow = false
}

extension FocusedValues {
    /// The window in use is a computer's: Alma's own commands rest.
    @Entry var screenWindow: Bool?
}
