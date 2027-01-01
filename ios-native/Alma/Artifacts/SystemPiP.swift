// A computer's screen in the system's Picture in Picture: the live picture
// floats over the rest of Alma, over other apps and the Home Screen, and
// its sound goes on. Only its button starts it (the Session sheet), never
// leaving the app by itself. The window's button back to the app returns to
// the page it came from, or puts that page up again if it was closed.
//
// The window shows a display layer of its own, fed here, not the page's:
// the page can close while the picture floats. The layer sits in the window
// behind everything, where the page's picture is, so the system flies the
// picture out of its place and back into it.

import AVKit
import SwiftUI
import UIKit
import WebRTC

@MainActor @Observable
final class SystemPiP {
    static let shared = SystemPiP()

    /// The device has Picture in Picture (an iPhone simulator says no).
    static var supported: Bool {
        #if DEBUG
        if DevFlags.screenPiPStandIn { return true }
        #endif
        return AVPictureInPictureController.isPictureInPictureSupported()
    }

    /// The screen that floats, or is about to.
    private(set) var live: ScreenLiveModel?
    private(set) var state = SystemPiPState()
    /// The window's pause button: the picture and its sound hold.
    private(set) var paused = false

    @ObservationIgnored private var source: SystemPiPSource?
    @ObservationIgnored private var feed: SystemPiPFeed?
    @ObservationIgnored private var controller: AVPictureInPictureController?
    @ObservationIgnored private let events = SystemPiPEvents()
    @ObservationIgnored private var opening: Task<Void, Never>?
    @ObservationIgnored private var closing: Task<Void, Never>?
    /// The window's size in pixels, once the system said it.
    @ObservationIgnored private var renderSize: CGSize?
    /// The system waits for the page to be up (its restore button).
    @ObservationIgnored private var pageUp: ((Bool) -> Void)?
    @ObservationIgnored private let lifeObservers = ObserverTokens()

    private init() {
        let center = NotificationCenter.default
        lifeObservers.tokens = [
            center.addObserver(forName: UIApplication.didEnterBackgroundNotification, object: nil, queue: .main) { _ in
                MainActor.assumeIsolated { SystemPiP.shared.handle(.enteredBackground) }
            },
            center.addObserver(forName: UIApplication.willEnterForegroundNotification, object: nil, queue: .main) { _ in
                MainActor.assumeIsolated { SystemPiP.shared.handle(.leftBackground) }
            },
            // Its layer goes with the window it is in (an iPad may have two).
            center.addObserver(forName: UIScene.didDisconnectNotification, object: nil, queue: .main) { note in
                let scene = (note.object as? UIScene).map(ObjectIdentifier.init)
                MainActor.assumeIsolated {
                    guard let own = SystemPiP.shared.source?.window?.windowScene, ObjectIdentifier(own) == scene else { return }
                    SystemPiP.shared.closeWindow()
                }
            },
        ]
        events.owner = self
    }

    // MARK: What the pages ask

    /// `model`'s picture is in the floating window: its page shows the note.
    func shows(_ model: ScreenLiveModel) -> Bool { state.phase == .on && live === model }

    /// The floating window keeps `model`'s stream, the app in the background or not.
    func keeps(_ model: ScreenLiveModel) -> Bool { state.keepsStream && live === model }

    /// The computer of `model` is on screen in the floating window.
    func floats(_ model: ScreenLiveModel) -> Bool {
        guard state.phase == .on, let live else { return false }
        return live === model || (live.computerID != nil && live.computerID == model.computerID)
    }

    /// The model floating for the same computer as `model`: a page opened
    /// from another place shows that one, rather than a second stream.
    func floating(sameAs model: ScreenLiveModel) -> ScreenLiveModel? {
        guard state.phase == .starting || state.phase == .on, let live, live !== model,
              let id = live.computerID, id == model.computerID else { return nil }
        return live
    }

    /// Float `model`'s picture. One window at a time: another computer's
    /// takes the place of the one in it.
    func start(_ model: ScreenLiveModel) {
        if state.phase == .on, live !== model, let old = live {
            Log.view.info("screen pip: another computer's screen takes the window")
            setPaused(false)
            old.noteSmall(nil)
            live = model
            hold(model)
            old.release()
            model.noteSmall(smallSize(of: model))
            return
        }
        guard state.phase == .off else { return }
        live = model
        handle(.press)
    }

    func bringBack() { handle(.bringBack) }

    /// The computer was removed from this phone, or its screen must not show.
    func close(computer id: String) {
        guard live?.computerID == id else { return }
        closeWindow()
    }

    /// Alma shows another computer now: the floating one's link is a new one.
    func computerSwitched() { live?.followComputer() }

    // MARK: Carrying it out

    fileprivate func handle(_ event: SystemPiPState.Event) {
        let was = state.phase
        let effects = state.handle(event)
        if state.phase != was { Log.view.info("screen pip: \(String(describing: was)) → \(String(describing: state.phase)) (\(String(describing: event)))") }
        leaving = live
        for effect in effects { run(effect) }
        leaving = nil
    }

    private func run(_ effect: SystemPiPState.Effect) {
        switch effect {
        case .hold:
            if let live { hold(live) }
        case .start:
            open()
        case .stop:
            closeWindow()
        case .small(let on):
            if let live { live.noteSmall(on ? smallSize(of: live) : nil) }
        case .showPage:
            showPage()
        case .tellBackground:
            leaving?.noteBackground(true)
        case .closed:
            leaving?.floatingClosed(away: state.inBackground)
        case .sayFailed:
            leaving?.notePiPFailed()
        case .release:
            release()
        }
    }
    /// The screen being let go of, for the effects that follow `release`.
    @ObservationIgnored private var leaving: ScreenLiveModel?

    /// Keep `model`'s stream and show it in the window's layer.
    private func hold(_ model: ScreenLiveModel) {
        model.retain()
        model.beginFloating()
        ScreenAudioOut.shared.keep(true)
        let source = source ?? SystemPiPSource()
        self.source = source
        place()
        feed?.stop()
        feed = SystemPiPFeed(live: model, display: source.display)
    }

    private func release() {
        opening?.cancel()
        opening = nil
        closing?.cancel()
        closing = nil
        setPaused(false)
        feed?.stop()
        feed = nil
        controller?.delegate = nil
        controller = nil
        source?.removeFromSuperview()
        source = nil
        renderSize = nil
        finishRestore(true)
        ScreenAudioOut.shared.keep(false)
        live?.release()
        live?.checkSeen()
        live = nil
    }

    /// Puts the window's layer where the page's picture is.
    private func place() {
        guard let source else { return }
        let anchor = live?.pictureAnchor
        guard let window = anchor?.window ?? source.window ?? ScreenFullView.keyWindow else { return }
        if source.window !== window { window.insertSubview(source, at: 0) }
        var frame = window.bounds
        if let anchor, anchor.window === window {
            let box = anchor.convert(anchor.bounds, to: window).intersection(window.bounds)
            if box.width > 1, box.height > 1 { frame = box }
        }
        source.frame = frame
        source.layoutIfNeeded()
    }

    private func open() {
        #if DEBUG
        if DevFlags.screenPiPStandIn {
            opening = Task { @MainActor in
                try? await Task.sleep(for: .milliseconds(300))
                if !Task.isCancelled { handle(.started) }
            }
            return
        }
        #endif
        guard let source else { return handle(.failed) }
        let content = AVPictureInPictureController.ContentSource(sampleBufferDisplayLayer: source.display, playbackDelegate: events)
        let controller = AVPictureInPictureController(contentSource: content)
        controller.delegate = events
        // Live: nothing to skip to.
        controller.requiresLinearPlayback = true
        controller.canStartPictureInPictureAutomaticallyFromInline = false
        self.controller = controller
        opening = Task { @MainActor in
            // Possible once the sound session is .playback and the layer is
            // on screen with something to show.
            let asked = ContinuousClock.now
            while !controller.isPictureInPicturePossible, ContinuousClock.now - asked < .seconds(3) {
                try? await Task.sleep(for: .milliseconds(50))
                if Task.isCancelled { return }
            }
            guard controller.isPictureInPicturePossible else {
                Log.view.info("screen pip: not possible after 3s (layer \(feed?.statusText ?? "none"))")
                return handle(.failed)
            }
            place()
            controller.startPictureInPicture()
            try? await Task.sleep(for: .seconds(3))
            guard !Task.isCancelled, state.phase == .starting else { return }
            Log.view.info("screen pip: no answer 3s after asking")
            handle(.failed)
        }
    }

    private func closeWindow() {
        closing?.cancel()
        guard let controller, controller.isPictureInPictureActive else { return handle(.stopped) }
        place()
        controller.stopPictureInPicture()
        closing = Task { @MainActor in
            try? await Task.sleep(for: .seconds(2))
            guard !Task.isCancelled, state.phase != .off else { return }
            handle(.stopped)
        }
    }

    // MARK: The page

    /// The page the picture came from: up already under everything, or put
    /// up again over whatever shows now.
    private func showPage() {
        guard let live else { return finishRestore(false) }
        AppScenes.showMain()
        if live.pictureAnchor?.window != nil {
            place()
            return finishRestore(true)
        }
        guard Self.present(live) else { return finishRestore(false) }
        Task { @MainActor in
            // The picture flies into its place: wait for the page's first layout.
            for _ in 0..<25 where live.pictureAnchor?.window == nil {
                try? await Task.sleep(for: .milliseconds(20))
            }
            place()
            finishRestore(true)
        }
    }

    /// The computer's page over whatever Alma shows.
    @discardableResult
    static func present(_ live: ScreenLiveModel) -> Bool {
        guard let app = AppDelegate.app, let top = TopPresenter.top() else { return false }
        weak var shown: UIViewController?
        // Asked of the one that presents it: the page's own dismiss would
        // only close what stands over it.
        let page = ScreenLiveView(live: live) { shown?.presentingViewController?.dismiss(animated: true) }
            .modifier(AppSurroundings(app: app))
        let host = UIHostingController(rootView: page)
        host.view.backgroundColor = .black
        host.modalPresentationStyle = .overFullScreen
        host.modalTransitionStyle = .crossDissolve
        shown = host
        let seen = UIApplication.shared.applicationState == .active
        top.present(host, animated: seen)
        return true
    }

    private func finishRestore(_ ok: Bool) {
        pageUp?(ok)
        pageUp = nil
    }

    // MARK: What the window says

    fileprivate func restoreAsked(_ done: @escaping (Bool) -> Void) {
        guard state.phase == .on else { return done(true) }
        pageUp = done
        handle(.restoreAsked)
    }

    fileprivate func setPaused(_ hold: Bool) {
        guard paused != hold, let live else { return }
        paused = hold
        events.paused = hold
        feed?.paused = hold
        live.soundHeld = hold
        live.noteBackground(hold)
        controller?.invalidatePlaybackState()
    }

    fileprivate func sized(_ size: CGSize) {
        guard size.width > 1, size.height > 1 else { return }
        renderSize = size
        if state.phase == .on, let live { live.noteSmall(size) }
    }

    /// The window's size in pixels; before the system says it, about what
    /// it opens at.
    private func smallSize(of model: ScreenLiveModel) -> CGSize {
        if let renderSize { return renderSize }
        let picture = model.drawnPictureSize ?? model.displaySize
        let scale = source?.window?.screen.scale ?? 3
        let wide = 320 * scale
        guard picture.width > 1, picture.height > 1 else { return CGSize(width: wide, height: wide * 9 / 16) }
        let k = wide / max(picture.width, picture.height)
        return CGSize(width: (picture.width * k).rounded(), height: (picture.height * k).rounded())
    }

    #if DEBUG
    /// For UI tests: what the window and its picture are at.
    var debugLine: String {
        "\(state.phase) possible=\(controller?.isPictureInPicturePossible == true) active=\(controller?.isPictureInPictureActive == true) "
            + "paused=\(paused) layer=\(feed?.statusText ?? "none") shown=\(feed?.shownText ?? "0x0") render=\(VideoLog.text(renderSize ?? .zero))"
    }
    #endif
}

// MARK: - The window's words

/// The system's delegate. It calls on the main thread; the pause is kept
/// behind a lock because it is asked for "as needed by the system".
private nonisolated final class SystemPiPEvents: NSObject, AVPictureInPictureControllerDelegate,
                                                 AVPictureInPictureSampleBufferPlaybackDelegate, @unchecked Sendable {
    @MainActor weak var owner: SystemPiP?
    private let lock = NSLock()
    private var _paused = false
    var paused: Bool {
        get { lock.withLock { _paused } }
        set { lock.withLock { _paused = newValue } }
    }

    private func tell(_ say: @escaping @MainActor @Sendable (SystemPiP) -> Void) {
        if Thread.isMainThread {
            MainActor.assumeIsolated { if let owner { say(owner) } }
        } else {
            Task { @MainActor in if let owner = self.owner { say(owner) } }
        }
    }

    // The note comes up as the picture leaves, not once it has landed.
    func pictureInPictureControllerWillStartPictureInPicture(_ controller: AVPictureInPictureController) {
        tell { $0.handle(.started) }
    }

    func pictureInPictureController(_ controller: AVPictureInPictureController, failedToStartPictureInPictureWithError error: any Error) {
        let why = error.localizedDescription
        Log.view.info("screen pip: failed to start: \(why)")
        tell { $0.handle(.failed) }
    }

    func pictureInPictureControllerDidStopPictureInPicture(_ controller: AVPictureInPictureController) {
        tell { $0.handle(.stopped) }
    }

    func pictureInPictureController(_ controller: AVPictureInPictureController,
                                    restoreUserInterfaceForPictureInPictureStopWithCompletionHandler completionHandler: @escaping (Bool) -> Void) {
        nonisolated(unsafe) let done = completionHandler
        tell { $0.restoreAsked { done($0) } }
    }

    // MARK: Playback

    func pictureInPictureController(_ controller: AVPictureInPictureController, setPlaying playing: Bool) {
        tell { $0.setPaused(!playing) }
    }

    /// No end and no start: live.
    func pictureInPictureControllerTimeRangeForPlayback(_ controller: AVPictureInPictureController) -> CMTimeRange {
        CMTimeRange(start: .negativeInfinity, duration: .positiveInfinity)
    }

    func pictureInPictureControllerIsPlaybackPaused(_ controller: AVPictureInPictureController) -> Bool { paused }

    func pictureInPictureController(_ controller: AVPictureInPictureController, didTransitionToRenderSize size: CMVideoDimensions) {
        tell { $0.sized(CGSize(width: Int(size.width), height: Int(size.height))) }
    }

    func pictureInPictureController(_ controller: AVPictureInPictureController, skipByInterval interval: CMTime,
                                    completion completionHandler: @escaping () -> Void) {
        completionHandler()
    }
}

// MARK: - The window's picture

/// Holds the display layer the system floats, in the page's window and out
/// of sight behind it.
private final class SystemPiPSource: UIView {
    override class var layerClass: AnyClass { AVSampleBufferDisplayLayer.self }
    var display: AVSampleBufferDisplayLayer { layer as! AVSampleBufferDisplayLayer }

    init() {
        super.init(frame: .zero)
        display.videoGravity = .resizeAspect
        backgroundColor = .black
        isUserInteractionEnabled = false
        accessibilityElementsHidden = true
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) has not been implemented") }
}

/// Gives the window's layer the screen's live picture: the video's frames
/// while there is a track, the stills while there is none.
@MainActor final class SystemPiPFeed {
    private let live: ScreenLiveModel
    private let renderer: FrameLayerRenderer
    private var track: RTCVideoTrack?
    private weak var still: UIImage?
    private var running = true
    private var shown: CGSize = .zero

    var statusText: String { renderer.statusText }
    var shownText: String { VideoLog.text(shown) }

    var paused = false {
        didSet {
            guard paused != oldValue else { return }
            watch()
            take(track: live.videoTrack, still: live.rtcActive ? nil : live.frame)
        }
    }

    init(live: ScreenLiveModel, display: AVSampleBufferDisplayLayer) {
        self.live = live
        renderer = FrameLayerRenderer(display: display)
        renderer.onSize = { [weak self] size in
            DispatchQueue.main.async { MainActor.assumeIsolated { self?.drew(size) } }
        }
        // A track plays on without saying its last frame again, and a
        // computer at rest sends no new one: start from the page's.
        if live.rtcActive, let last = live.videoCounter.lastSample {
            renderer.show(last)
            if let size = last.formatDescription?.dimensions { shown = CGSize(width: Int(size.width), height: Int(size.height)) }
        } else if let frame = live.frame {
            show(frame)
        }
        watch()
        follow()
        live.refreshPicture()
    }

    func stop() {
        guard running else { return }
        running = false
        track?.remove(renderer)
        track = nil
        live.videoCounter.surface(ObjectIdentifier(self), up: false)
        renderer.counter = nil
    }

    /// Counted as a surface on screen, so a picture that stops coming is
    /// noticed and its link rebuilt with no page up (ScreenFreezeWatch).
    private func watch() {
        live.videoCounter.surface(ObjectIdentifier(self), up: running && !paused)
        renderer.counter = running && !paused ? live.videoCounter : nil
    }

    private func follow() {
        guard running else { return }
        withObservationTracking {
            take(track: live.videoTrack, still: live.rtcActive ? nil : live.frame)
        } onChange: { [weak self] in
            Task { @MainActor in self?.follow() }
        }
    }

    private func take(track next: RTCVideoTrack?, still frame: UIImage?) {
        let wanted = paused ? nil : next
        if track !== wanted {
            track?.remove(renderer)
            if let wanted {
                renderer.forgetSize()
                wanted.add(renderer)
            }
            track = wanted
        }
        if !paused, let frame, frame !== still { show(frame) }
    }

    private func show(_ frame: UIImage) {
        still = frame
        guard let image = frame.cgImage, let pixels = Self.pixels(image), let sample = FrameLayerRenderer.sample(pixels) else { return }
        renderer.show(sample)
        shown = CGSize(width: CVPixelBufferGetWidth(pixels), height: CVPixelBufferGetHeight(pixels))
    }

    /// The video draws here with no page up to say so: the model hears of
    /// the first frame, and of each new size, from the window.
    private func drew(_ size: CGSize) {
        guard running, track != nil else { return }
        shown = size
        live.noteDrawn(size)
        if !live.videoReady { live.videoReady = true }
    }

    /// A still as the layer takes it, drawn by the CPU (an app in the
    /// background may not use the GPU) and no larger than the window needs.
    nonisolated static func pixels(_ image: CGImage, longest: Int = 1280) -> CVPixelBuffer? {
        let k = min(1, Double(longest) / Double(max(image.width, image.height, 1)))
        let w = max(2, Int((Double(image.width) * k).rounded())), h = max(2, Int((Double(image.height) * k).rounded()))
        var out: CVPixelBuffer?
        let attrs = [kCVPixelBufferIOSurfacePropertiesKey: [:], kCVPixelBufferCGBitmapContextCompatibilityKey: true] as CFDictionary
        guard CVPixelBufferCreate(nil, w, h, kCVPixelFormatType_32BGRA, attrs, &out) == kCVReturnSuccess, let out else { return nil }
        CVPixelBufferLockBaseAddress(out, [])
        defer { CVPixelBufferUnlockBaseAddress(out, []) }
        guard let space = CGColorSpace(name: CGColorSpace.sRGB),
              let g = CGContext(data: CVPixelBufferGetBaseAddress(out), width: w, height: h, bitsPerComponent: 8,
                                bytesPerRow: CVPixelBufferGetBytesPerRow(out), space: space,
                                bitmapInfo: CGImageAlphaInfo.premultipliedFirst.rawValue | CGBitmapInfo.byteOrder32Little.rawValue) else { return nil }
        g.interpolationQuality = .medium
        g.draw(image, in: CGRect(x: 0, y: 0, width: w, height: h))
        return out
    }
}

/// Where the page's picture is in its window, for the floating picture to
/// leave from and come back to.
struct PictureAnchor: UIViewRepresentable {
    let live: ScreenLiveModel

    final class Anchor: UIView {
        weak var live: ScreenLiveModel?
        override func didMoveToWindow() {
            super.didMoveToWindow()
            guard window != nil else { return }
            live?.noteAnchor(self)
            live?.checkSeen()
        }
    }

    func makeUIView(context: Context) -> Anchor {
        let view = Anchor()
        view.isUserInteractionEnabled = false
        view.live = live
        return view
    }

    func updateUIView(_ view: Anchor, context: Context) {
        guard view.live !== live else { return }
        view.live = live
        if view.window != nil { live.noteAnchor(view) }
    }
}
