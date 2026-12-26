import SwiftUI

// A full sheet from a window of its own.
//
// A sheet raised from a page tells that page about it, twice when it opens
// and twice when it goes: UIKit dims its tint, lifts its glass (a trait), and
// SwiftUI answers by drawing every hosted view on it again. On the chat list
// that was 35 to 40 ms of the main thread at the start of each opening and
// each closing, while the sheet was meant to be moving (postmortem/593).
// From a window above the page the sheet looks and pulls down the same, and
// the page behind is left alone.
//
// Plain phones from iOS 26 on: before it the page behind shrinks into a card
// as a sheet comes up, which a page in another window can't do, and on an
// iPad or an iPhone Duo a sheet isn't the whole screen. Those keep SwiftUI's.
//
// What a sheet takes from the page it is on doesn't cross to another window,
// so the page here is one that stands by itself: it gets the app, links, text
// size and light or dark (see `AppSurroundings`), and nothing of the view
// that shows it. Its closure is read once, when it opens.

extension View {
    /// `sheet(isPresented:)` for a page that stands by itself.
    func apartSheet<Page: View>(isPresented: Binding<Bool>, stage: SheetStage, @ViewBuilder content: @escaping () -> Page) -> some View {
        modifier(ApartSheet(isPresented: isPresented, stage: stage, page: content))
    }
}

private struct ApartSheet<Page: View>: ViewModifier {
    @Binding var isPresented: Bool
    let stage: SheetStage
    let page: () -> Page
    @AppEnvironment private var app
    @Environment(\.scenePhase) private var phase

    func body(content: Content) -> some View {
        // Fixed for the life of the app, so the page never changes branches.
        if SheetStage.applies {
            content
                .background(SheetAnchor(stage: stage, page: { [app, stage, page] in
                    AnyView(ApartPage(stage: stage, page: page()).modifier(AppSurroundings(app: app)))
                }, closed: { isPresented = false }))
                .onChange(of: isPresented, initial: true) { _, open in stage.wants(open) }
                .onChange(of: phase, initial: true) { _, now in stage.phase = now }
        } else {
            content.sheet(isPresented: $isPresented, content: page)
        }
    }
}

/// The page with what SwiftUI hands down only inside the app's own scene.
private struct ApartPage<Page: View>: View {
    let stage: SheetStage
    let page: Page

    var body: some View {
        page.environment(\.scenePhase, stage.phase)
    }
}

/// Where the sheet is asked from: its window's scene and look are the sheet's.
private struct SheetAnchor: UIViewRepresentable {
    let stage: SheetStage
    let page: () -> AnyView
    let closed: () -> Void

    final class Spot: UIView {
        var stage: SheetStage?

        override func didMoveToWindow() {
            super.didMoveToWindow()
            // Asked for before the page was on the screen.
            guard window != nil else { return }
            DispatchQueue.main.async { [stage] in stage?.settle() }
        }
    }

    func makeUIView(context: Context) -> Spot {
        let view = Spot()
        view.isUserInteractionEnabled = false
        view.isAccessibilityElement = false
        view.stage = stage
        stage.anchor = view
        stage.page = page
        stage.closed = closed
        return view
    }

    func updateUIView(_ view: Spot, context: Context) {}
}

/// Opens and closes one sheet.
@MainActor @Observable
final class SheetStage {
    static let settings = SheetStage()

    static let applies: Bool = {
        guard #available(iOS 26, *) else { return false }
        return PhoneWidth.applies
    }()

    fileprivate var phase: ScenePhase = .active
    @ObservationIgnored fileprivate weak var anchor: UIView?
    @ObservationIgnored fileprivate var page: (() -> AnyView)?
    @ObservationIgnored fileprivate var closed: (() -> Void)?
    @ObservationIgnored private var wanted = false
    /// The sheet on show.
    @ObservationIgnored private var stand: Stand?

    fileprivate func wants(_ open: Bool) {
        wanted = open
        settle()
    }

    /// Brings the screen to what is asked for.
    fileprivate func settle() {
        guard wanted != (stand != nil) else { return }
        guard wanted else {
            let leaving = stand
            stand = nil
            leaving?.close()
            return
        }
        guard let next = make() else { return }
        stand = next
        next.show { [weak self, weak next] in
            // Closed on the page itself: the binding hears of it here.
            guard let self, self.stand === next else { return }
            self.stand = nil
            self.wanted = false
            self.closed?()
        }
    }

    private func make() -> Stand? {
        guard let page, let behind = anchor?.window, let scene = behind.windowScene else { return nil }
        return Stand(page: page(), scene: scene, behind: behind)
    }

    /// One opening: the window, its empty floor, and the page raised from it.
    @MainActor
    private final class Stand {
        private let window: UIWindow
        private let floor = UIViewController()
        private let host: Host
        private weak var behind: UIWindow?

        init(page: AnyView, scene: UIWindowScene, behind: UIWindow) {
            self.behind = behind
            window = UIWindow(windowScene: scene)
            window.windowLevel = behind.windowLevel + 1
            window.backgroundColor = .clear
            // The app's own light or dark, text size and tint, before the first draw.
            window.overrideUserInterfaceStyle = behind.overrideUserInterfaceStyle
            if behind.traitOverrides.contains(UITraitPreferredContentSizeCategory.self) {
                window.traitOverrides.preferredContentSizeCategory = behind.traitOverrides.preferredContentSizeCategory
            }
            window.tintColor = behind.tintColor
            // VoiceOver stays on the sheet, as it does on any other.
            window.accessibilityViewIsModal = true
            floor.view.backgroundColor = .clear
            window.rootViewController = floor
            host = Host(rootView: page)
        }

        func show(gone: @escaping () -> Void) {
            host.leaving = { [self] in
                host.leaving = nil
                // The page behind takes touches as the sheet goes, not after.
                window.isUserInteractionEnabled = false
                behind?.makeKey()
                gone()
            }
            host.left = { [self] in
                window.isHidden = true
                window.rootViewController = nil
                host.left = nil
            }
            window.makeKeyAndVisible()
            floor.present(host, animated: true)
        }

        /// Asked to go while still on its way up, it goes once it is there:
        /// UIKit drops a dismissal that comes in between.
        func close() {
            guard host.isBeingPresented, let coordinator = host.transitionCoordinator else { return floor.dismiss(animated: true) }
            coordinator.animate(alongsideTransition: nil) { [floor] _ in MainActor.assumeIsolated { floor.dismiss(animated: true) } }
        }
    }

    /// Says when the sheet is on its way out (pulled down past the point of
    /// no return, or closed by a button), and when it is off the screen.
    /// Something shown over it isn't the sheet leaving.
    private final class Host: UIHostingController<AnyView> {
        var leaving: (() -> Void)?
        var left: (() -> Void)?

        override func viewWillDisappear(_ animated: Bool) {
            super.viewWillDisappear(animated)
            guard isBeingDismissed else { return }
            guard let coordinator = transitionCoordinator, coordinator.isInteractive else { leaving?(); return }
            coordinator.notifyWhenInteractionChanges { [weak self] context in
                let cancelled = context.isCancelled
                MainActor.assumeIsolated { if !cancelled { self?.leaving?() } }
            }
        }

        override func viewDidDisappear(_ animated: Bool) {
            super.viewDidDisappear(animated)
            guard presentingViewController == nil || isBeingDismissed else { return }
            leaving?()
            left?()
        }
    }
}
