import AVFoundation
import XCTest
@testable import Alma

/// The rules of the remote desktop's Picture in Picture (SystemPiPState):
/// what each thing that happens asks for, in whatever order the system says it.
final class SystemPiPStateTests: XCTestCase {
    private func state(_ events: SystemPiPState.Event...) -> SystemPiPState {
        var s = SystemPiPState()
        for e in events { _ = s.handle(e) }
        return s
    }

    func testPressThenBringBack() {
        var s = SystemPiPState()
        XCTAssertFalse(s.keepsStream)
        XCTAssertEqual(s.handle(.press), [.hold, .start])
        XCTAssertEqual(s.phase, .starting)
        XCTAssertTrue(s.keepsStream)
        XCTAssertEqual(s.handle(.started), [.small(true)])
        XCTAssertEqual(s.phase, .on)
        XCTAssertEqual(s.handle(.bringBack), [.showPage, .stop])
        XCTAssertEqual(s.phase, .closing)
        XCTAssertTrue(s.keepsStream, "the stream is held until the window is gone")
        XCTAssertEqual(s.handle(.stopped), [.small(false), .release])
        XCTAssertEqual(s, SystemPiPState())
    }

    /// The window's own button: the system asks for the page, then stops.
    func testRestoreShowsThePageOnce() {
        var s = state(.press, .started)
        XCTAssertEqual(s.handle(.restoreAsked), [.showPage])
        XCTAssertEqual(s.handle(.restoreAsked), [], "asked twice, the page goes up once")
        XCTAssertEqual(s.handle(.stopped), [.small(false), .release])
    }

    /// "Bring Back" makes the system ask for the page as well.
    func testBringBackThenTheSystemAsksToo() {
        var s = state(.press, .started, .bringBack)
        XCTAssertEqual(s.handle(.restoreAsked), [])
        XCTAssertEqual(s.handle(.bringBack), [])
        XCTAssertEqual(s.phase, .closing)
    }

    /// Its X, which the screen's model hears of once the window let go.
    func testClosedByHand() {
        var s = state(.press, .started)
        XCTAssertEqual(s.handle(.stopped), [.small(false), .release, .closed])
        XCTAssertEqual(s.phase, .off)
        s = state(.press, .started, .enteredBackground)
        XCTAssertTrue(s.keepsStream)
        XCTAssertEqual(s.handle(.stopped), [.small(false), .release, .closed])
        XCTAssertEqual(s.phase, .off)
    }

    /// Gone over the Home Screen on its way back to the page, or for a
    /// failure: the stream stays the page's, at rest like any page's there.
    func testGoneInTheBackgroundLetsTheStreamRest() {
        var s = state(.press, .started, .enteredBackground)
        XCTAssertEqual(s.handle(.restoreAsked), [.showPage])
        XCTAssertEqual(s.handle(.stopped), [.small(false), .release, .tellBackground])
        XCTAssertTrue(s.inBackground)
        XCTAssertEqual(s.handle(.leftBackground), [])
        XCTAssertFalse(s.inBackground)
    }

    /// Back in the app and out again, the window up all along.
    func testComingAndGoingAsksForNothing() {
        var s = state(.press, .started)
        for _ in 0..<3 {
            XCTAssertEqual(s.handle(.enteredBackground), [])
            XCTAssertEqual(s.handle(.leftBackground), [])
        }
        XCTAssertEqual(s.phase, .on)
    }

    func testFailureIsSaidAndHoldsNothing() {
        var s = state(.press)
        XCTAssertEqual(s.handle(.failed), [.release, .sayFailed])
        XCTAssertEqual(s, SystemPiPState())
        // The app said it had started, then that it could not.
        s = state(.press, .started)
        XCTAssertEqual(s.handle(.failed), [.small(false), .release, .sayFailed])
        XCTAssertFalse(s.keepsStream)
    }

    func testStopWhileStarting() {
        var s = state(.press)
        XCTAssertEqual(s.handle(.stopped), [.release])
        XCTAssertEqual(s.handle(.started), [], "a start that comes after is nobody's")
        XCTAssertEqual(s.phase, .off)
    }

    /// Every hold is matched by one release, whatever comes in what order.
    func testHoldsAndReleasesPairUp() {
        let all: [SystemPiPState.Event] = [.press, .started, .failed, .bringBack, .restoreAsked, .stopped,
                                           .enteredBackground, .leftBackground]
        var seed: UInt64 = 7
        func next() -> Int {
            seed = seed &* 6364136223846793005 &+ 1442695040888963407
            return Int(seed >> 33) % all.count
        }
        var s = SystemPiPState()
        var held = 0, small = false
        for _ in 0..<20_000 {
            for effect in s.handle(all[next()]) {
                switch effect {
                case .hold: held += 1
                case .release: held -= 1
                case .small(let on):
                    XCTAssertNotEqual(small, on)
                    small = on
                default: break
                }
                XCTAssertTrue(held == 0 || held == 1)
            }
            XCTAssertEqual(held == 1, s.keepsStream)
            XCTAssertEqual(small, s.phase == .on || s.phase == .closing)
        }
    }
}

/// What the floating picture asks of the computer, and of the model it shows.
@MainActor
final class SystemPiPModelTests: XCTestCase {
    /// The screen's model does not keep the app's.
    private let app = AppModel()

    /// The window's X over the Home Screen, its page still open behind: the
    /// stream ends at once and nothing is dialled until Alma is back.
    func testClosedOutOfSightEndsTheStream() async throws {
        let mac = FakeMac()
        let live = ScreenLiveModel(app: app)
        live.debugBackend = mac
        live.retain() // the page
        try await until("not connected") { live.connected }
        live.retain() // the window
        XCTAssertEqual(mac.dialled, 1)

        live.release()
        live.floatingClosed(away: true)
        XCTAssertFalse(live.debugLinked)
        XCTAssertFalse(live.connected)
        try await until("the socket stays open") { mac.open == 0 }
        // What used to dial again: a new link to the computer, a reconnect,
        // another view of the page.
        live.reconnect()
        live.followComputer()
        live.retain()
        live.release()
        try await Task.sleep(for: .milliseconds(1800))
        XCTAssertFalse(live.debugLinked)
        XCTAssertEqual(mac.dialled, 1)
        XCTAssertEqual(live.debugHolders, 1, "the page keeps its hold")

        NotificationCenter.default.post(name: UIApplication.willEnterForegroundNotification, object: nil)
        try await until("the page does not connect again by itself") { live.connected }
        XCTAssertFalse(live.debugResting)
        XCTAssertEqual(mac.dialled, 2)
        live.release()
        try await until("the page's own close") { mac.open == 0 }
    }

    /// A computer that cannot be reached: no dialling on and on behind.
    func testClosedOutOfSightStopsTheRedialling() async throws {
        let mac = FakeMac()
        mac.refuses = true
        let live = ScreenLiveModel(app: app)
        live.debugBackend = mac
        live.retain()
        live.retain()
        try await until("never dialled") { mac.dialled >= 2 }
        live.release()
        live.floatingClosed(away: true)
        let dialled = mac.dialled
        try await Task.sleep(for: .seconds(3))
        XCTAssertEqual(mac.dialled, dialled)
        live.release()
    }

    /// Let go of while the socket is being dialled: it is closed, not kept.
    func testClosedWhileDialling() async throws {
        let mac = FakeMac()
        mac.takes = .milliseconds(400)
        let live = ScreenLiveModel(app: app)
        live.debugBackend = mac
        live.retain()
        live.retain()
        try await until("never dialled") { mac.dialled == 1 }
        live.release()
        live.floatingClosed(away: true)
        try await until("the late socket stays open") { mac.opened == 1 && mac.open == 0 }
        XCTAssertFalse(live.connected)
        live.release()
    }

    /// With no page left the X is the end, without the moment a page that
    /// steps aside is given.
    func testClosedWithNoPageLeft() async throws {
        let mac = FakeMac()
        let live = ScreenLiveModel(app: app)
        live.debugBackend = mac
        live.retain()
        try await until("not connected") { live.connected }
        live.release()
        live.floatingClosed(away: false)
        XCTAssertFalse(live.debugLinked)
        XCTAssertFalse(live.debugResting)
        try await until("the socket stays open") { mac.open == 0 }
        // Opened again, it is a page like any other.
        live.retain()
        try await until("does not open again") { live.connected }
        live.release()
    }

    /// In the app the page takes its picture back: same socket.
    func testClosedInSightKeepsTheStream() async throws {
        let mac = FakeMac()
        let live = ScreenLiveModel(app: app)
        live.debugBackend = mac
        live.retain()
        live.retain()
        try await until("not connected") { live.connected }
        live.release()
        live.floatingClosed(away: false)
        XCTAssertTrue(live.connected)
        XCTAssertEqual(mac.dialled, 1)
        live.release()
    }

    /// Alma's page in a window out of sight while another window is in
    /// front: the same, and only that window coming back wakes it.
    func testClosedWithItsWindowOutOfSight() async throws {
        let mac = FakeMac()
        let live = ScreenLiveModel(app: app)
        live.debugBackend = mac
        live.retain()
        try await until("not connected") { live.connected }
        live.noteWindow(seen: false)
        live.floatingClosed(away: false)
        XCTAssertFalse(live.debugLinked)
        NotificationCenter.default.post(name: UIApplication.willEnterForegroundNotification, object: nil)
        XCTAssertFalse(live.debugLinked)
        live.noteWindow(seen: true)
        try await until("does not connect again") { live.connected }
        live.release()
    }

    private func until(_ what: String, _ done: () -> Bool) async throws {
        for _ in 0..<250 {
            if done() { return }
            try await Task.sleep(for: .milliseconds(20))
        }
        XCTFail(what)
    }

    private func bound() -> ScreenLiveModel {
        let live = ScreenLiveModel(app: app)
        live.debugReceive(["type": "status", "bound": true, "width": 1512, "height": 982])
        return live
    }

    /// A small picture while only the window shows it, and the user's own
    /// quality and view after; their choice itself is never touched.
    func testSmallQualityOnlyWhileFloating() {
        let live = bound()
        let chosen = live.quality
        defer { live.quality = chosen }
        live.quality = .hd
        live.noteSmall(CGSize(width: 960, height: 624))
        XCTAssertEqual(live.qualityJSON, ScreenQuality.saver.json)
        XCTAssertEqual(live.debugQuality["quality"], ScreenQuality.saver.json)
        XCTAssertEqual(live.debugQuality["view"], ["w": 960, "h": 624])
        XCTAssertEqual(live.quality, .hd)
        live.noteSmall(nil)
        XCTAssertEqual(live.qualityJSON, ScreenQuality.hd.json)
        XCTAssertEqual(live.debugQuality["quality"], ScreenQuality.hd.json)
        XCTAssertEqual(live.debugQuality["refresh"], true, "the page's picture comes back sharp at once")
    }

    func testLeavingPutsTheKeysAway() {
        let live = bound()
        live.toggleKeyboard()
        XCTAssertTrue(live.keyboardShown)
        live.beginFloating()
        XCTAssertFalse(live.keyboardShown)
        XCTAssertFalse(live.fullBarShown)
    }

    /// The computer's still as the window's layer takes it: its own shape,
    /// the right way up, and no larger than the window needs.
    func testStillKeepsItsShape() throws {
        for (w, h) in [(1512, 982), (590, 1278), (3840, 1080), (3, 2)] {
            let image = try XCTUnwrap(Self.picture(w, h))
            let out = try XCTUnwrap(SystemPiPFeed.pixels(image, longest: 1280))
            let size = CGSize(width: CVPixelBufferGetWidth(out), height: CVPixelBufferGetHeight(out))
            XCTAssertLessThanOrEqual(max(size.width, size.height), 1280)
            XCTAssertEqual(size.width / size.height, Double(w) / Double(h), accuracy: 0.02, "\(w)×\(h)")
            XCTAssertNotNil(FrameLayerRenderer.sample(out))
            guard w > 100 else { continue }
            CVPixelBufferLockBaseAddress(out, .readOnly)
            defer { CVPixelBufferUnlockBaseAddress(out, .readOnly) }
            let base = try XCTUnwrap(CVPixelBufferGetBaseAddress(out)).assumingMemoryBound(to: UInt8.self)
            let row = CVPixelBufferGetBytesPerRow(out)
            let high: Int = CVPixelBufferGetHeight(out)
            let top = base.advanced(by: 4 * row + 40)
            let bottom = base.advanced(by: (high - 5) * row + 40)
            XCTAssertGreaterThan(top[2], 200, "red at the top")
            XCTAssertLessThan(bottom[2], 60, "blue at the bottom")
            XCTAssertGreaterThan(bottom[0], 200)
        }
    }

    /// Red above, blue below.
    private static func picture(_ w: Int, _ h: Int) -> CGImage? {
        guard let g = CGContext(data: nil, width: w, height: h, bitsPerComponent: 8, bytesPerRow: 0,
                                space: CGColorSpaceCreateDeviceRGB(), bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue) else { return nil }
        g.setFillColor(red: 0, green: 0, blue: 1, alpha: 1)
        g.fill(CGRect(x: 0, y: 0, width: w, height: h / 2))
        g.setFillColor(red: 1, green: 0, blue: 0, alpha: 1)
        g.fill(CGRect(x: 0, y: h / 2, width: w, height: h - h / 2))
        return g.makeImage()
    }
}

/// A computer that only counts who dials its screen.
@MainActor
private final class FakeMac: Backend {
    nonisolated let displayName = "Mac"
    nonisolated let isEncrypted = true
    private(set) var dialled = 0
    private(set) var opened = 0
    private(set) var open = 0
    var refuses = false
    var takes: Duration = .zero

    func request(_ method: String, _ path: String, headers: [String: String], body: Data?) async throws -> HTTPResponse {
        throw URLError(.cannotConnectToHost)
    }

    func stream(_ method: String, _ path: String, headers: [String: String], body: Data?) async throws
        -> (RelayResponseHead, AsyncThrowingStream<Data, Error>) {
        throw URLError(.cannotConnectToHost)
    }

    func socket(path: String) async throws -> any BackendSocket {
        dialled += 1
        if takes > .zero {
            // As a dial does, it answers however soon it is called off.
            let wait = Task { try? await Task.sleep(for: takes) }
            await wait.value
        }
        if refuses { throw URLError(.cannotConnectToHost) }
        opened += 1
        open += 1
        return FakeSocket { [weak self] in self?.open -= 1 }
    }

    func shutdown() async {}
}

@MainActor
private final class FakeSocket: BackendSocket {
    nonisolated let messages: AsyncStream<SocketMessage>
    private let feed: AsyncStream<SocketMessage>.Continuation
    private var onClose: (() -> Void)?

    init(onClose: @escaping () -> Void) {
        (messages, feed) = AsyncStream.makeStream(of: SocketMessage.self)
        self.onClose = onClose
        feed.yield(.text(#"{"type":"status","bound":true,"width":1512,"height":982}"#))
    }

    func send(text: String) async throws {}

    func close() async {
        feed.finish()
        onClose?()
        onClose = nil
    }
}
