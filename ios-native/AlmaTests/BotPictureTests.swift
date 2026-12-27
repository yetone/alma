import SwiftUI
import XCTest
@testable import Alma

/// A bot's own picture as its avatar.
final class BotPictureTests: XCTestCase {
    private static let id = "0123456789abcdef0123456789abcdef"

    /// A wide photo whose middle square is blue with a pale disc.
    private static func photo() -> Data {
        let f = UIGraphicsImageRendererFormat()
        f.scale = 1
        f.opaque = true
        return UIGraphicsImageRenderer(size: CGSize(width: 1800, height: 1200), format: f).pngData { ctx in
            UIColor.systemRed.setFill()
            ctx.fill(CGRect(x: 0, y: 0, width: 1800, height: 1200))
            UIColor(red: 0.15, green: 0.43, blue: 0.75, alpha: 1).setFill()
            ctx.fill(CGRect(x: 300, y: 0, width: 1200, height: 1200))
            UIColor(red: 0.96, green: 0.84, blue: 0.66, alpha: 1).setFill()
            ctx.cgContext.fillEllipse(in: CGRect(x: 500, y: 200, width: 800, height: 800))
        }
    }

    func testTheTokenKeepsTheFace() {
        let full = "f:cloud:happy:\(Self.id)"
        let spec = BotAvatarSpec.resolve(avatar: full, seed: "x")
        XCTAssertEqual(spec.picture, Self.id)
        XCTAssertEqual(spec.shape, .cloud)
        XCTAssertEqual(spec.expr, .happy)
        XCTAssertEqual(spec.token, full)
        XCTAssertEqual(BotAvatarSpec.resolve(avatar: "f:cloud:happy", seed: "x").token, "f:cloud:happy")
        for bad in ["f:cloud:happy:../soul", "f:cloud:happy:", "f:cloud:happy:\(Self.id.uppercased())", "f:cloud:happy:\(Self.id):x"] {
            XCTAssertEqual(BotAvatarSpec.resolve(avatar: bad, seed: "x").picture, "", bad)
        }
    }

    func testSentAsASmallSquare() async throws {
        let square = try XCTUnwrap(BotPicture.square(Self.photo()))
        let image = try XCTUnwrap(UIImage(data: square)?.cgImage)
        XCTAssertEqual(image.width, BotPicture.side)
        XCTAssertEqual(image.height, BotPicture.side)
        XCTAssertLessThan(square.count, 60_000)
        XCTAssertNil(BotPicture.square(Data("words".utf8)))

        let b = PictureBackend(square)
        let id = try await AlmaAPI(backend: b).saveBotPicture(square)
        XCTAssertEqual(id, Self.id)
        XCTAssertEqual(b.sent, square)
        // An older computer has no such route.
        b.old = true
        do {
            _ = try await AlmaAPI(backend: b).saveBotPicture(square)
            XCTFail("saved on a computer that keeps no pictures")
        } catch {
            XCTAssertTrue(error.localizedDescription.contains("Alma"), error.localizedDescription)
        }
    }

    /// Shown once read, and the face when the picture is gone.
    @MainActor
    func testShown() async throws {
        let square = try XCTUnwrap(BotPicture.square(Self.photo()))
        let gone = "ffffffffffffffffffffffffffffffff"
        let app = AppModel()
        app.useBackendForTesting(PictureBackend(square))
        let scene = try XCTUnwrap(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
        for dark in [false, true] {
            let window = UIWindow(windowScene: scene)
            window.overrideUserInterfaceStyle = dark ? .dark : .light
            window.frame = CGRect(x: 0, y: 0, width: 402, height: 420)
            let moods: [BotMood] = [.idle, .thinking, .notify, .error, .sleep]
            window.rootViewController = UIHostingController(rootView: VStack(alignment: .leading, spacing: 12) {
                ForEach([18, 24, 40, 56], id: \.self) { size in
                    HStack(spacing: 14) {
                        ForEach(moods, id: \.rawValue) { mood in
                            BotAvatarCircle(avatar: "f:cloud:happy:\(Self.id)", colorHex: "#ec4899", size: CGFloat(size), mood: mood)
                        }
                    }
                }
                BotAvatarCircle(avatar: "f:cloud:happy:\(gone)", colorHex: "#ec4899", size: 56)
            }
            .padding(20)
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
            .background(Theme.Surface.background)
            .environment(app))
            window.isHidden = false
            var image = UIImage()
            for _ in 0..<40 {
                try await Task.sleep(for: .milliseconds(100))
                image = UIGraphicsImageRenderer(bounds: window.bounds).image { _ in window.drawHierarchy(in: window.bounds, afterScreenUpdates: true) }
                if ImageCache.shared.cached(BotPicture.path(Self.id)) != nil { break }
            }
            try await Task.sleep(for: .milliseconds(400))
            image = UIGraphicsImageRenderer(bounds: window.bounds).image { _ in window.drawHierarchy(in: window.bounds, afterScreenUpdates: true) }
            XCTAssertNotNil(ImageCache.shared.cached(BotPicture.path(Self.id)))
            if let dir = ProcessInfo.processInfo.environment["DESIGN_SHOTS_DIR"] {
                try image.pngData()?.write(to: URL(fileURLWithPath: dir).appendingPathComponent("bot-picture-\(dark ? "dark" : "light").png"))
            }
            window.isHidden = true
        }
    }

    /// The picker with a picture chosen, to look at (DESIGN_SHOTS_DIR).
    @MainActor
    func testPickerShot() async throws {
        guard let dir = ProcessInfo.processInfo.environment["DESIGN_SHOTS_DIR"] else { throw XCTSkip("no DESIGN_SHOTS_DIR") }
        let app = AppModel()
        app.useBackendForTesting(PictureBackend(try XCTUnwrap(BotPicture.square(Self.photo()))))
        let scene = try XCTUnwrap(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
        for avatar in ["f:cloud:happy:\(Self.id)", "f:cloud:happy"] {
            let window = UIWindow(windowScene: scene)
            window.frame = CGRect(x: 0, y: 0, width: 402, height: 620)
            window.rootViewController = UIHostingController(rootView: Form {
                Section("Avatar") { BotAvatarPickerView(avatar: .constant(avatar), color: .constant("#ec4899"), seed: "mia") }
            }.environment(app).environment(\.locale, Locale(identifier: "zh-Hans")))
            window.isHidden = false
            try await Task.sleep(for: .seconds(2))
            let png = UIGraphicsImageRenderer(bounds: window.bounds).pngData { _ in window.drawHierarchy(in: window.bounds, afterScreenUpdates: true) }
            try png.write(to: URL(fileURLWithPath: dir).appendingPathComponent(avatar.count > 20 ? "bot-picker-picture.png" : "bot-picker-face.png"))
            window.isHidden = true
        }
    }

    private func makeBot(
        _ id: String = "alma",
        isDefault: Bool = true,
        enabled: Bool = true,
        avatar: String?
    ) throws -> BotProfile {
        var obj: [String: JSONValue] = [
            "id": .string(id),
            "slug": .string(id),
            "name": .string(id),
            "isDefault": .bool(isDefault),
            "enabled": .bool(enabled),
        ]
        if let avatar { obj["avatar"] = .string(avatar) }
        return try XCTUnwrap(BotProfile(.object(obj)))
    }

    private static func solidPNG(_ color: UIColor) -> Data {
        let f = UIGraphicsImageRendererFormat()
        f.scale = 1
        f.opaque = true
        return UIGraphicsImageRenderer(size: CGSize(width: 64, height: 64), format: f).pngData { ctx in
            color.setFill()
            ctx.fill(CGRect(x: 0, y: 0, width: 64, height: 64))
        }
    }

    private static func centerRGB(_ image: UIImage) -> (r: UInt8, g: UInt8, b: UInt8)? {
        guard let cg = image.cgImage,
              let crop = cg.cropping(to: CGRect(x: cg.width / 2, y: cg.height / 2, width: 1, height: 1)) else {
            return nil
        }
        var px = [UInt8](repeating: 0, count: 4)
        return px.withUnsafeMutableBytes { (buffer: UnsafeMutableRawBufferPointer) -> (r: UInt8, g: UInt8, b: UInt8)? in
            guard let ctx = CGContext(
                data: buffer.baseAddress,
                width: 1,
                height: 1,
                bitsPerComponent: 8,
                bytesPerRow: 4,
                space: CGColorSpaceCreateDeviceRGB(),
                bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue
            ) else {
                return nil
            }
            ctx.draw(crop, in: CGRect(x: 0, y: 0, width: 1, height: 1))
            return (buffer[0], buffer[1], buffer[2])
        }
    }

    /// `BotsModel.defaultPictureId` returns an uploaded picture id only for the
    /// enabled default bot; non-default bots, geometric faces, emojis, disabled
    /// bots, and malformed hashes leave Alma's built-in mascot active.
    @MainActor
    func testDefaultBotPictureId() throws {
        let model = BotsModel()
        XCTAssertNil(model.defaultPictureId)

        let full = "f:pebble:calm:\(Self.id)"
        model.devSeed([
            try makeBot("writer", isDefault: false, avatar: full),
            try makeBot("alma", isDefault: true, avatar: "f:pebble:calm"),
        ])
        XCTAssertNil(model.defaultPictureId)

        model.devSeed([try makeBot(avatar: nil)])
        XCTAssertNil(model.defaultPictureId)

        model.devSeed([try makeBot(avatar: "🦊")])
        XCTAssertNil(model.defaultPictureId)

        model.devSeed([try makeBot(avatar: "f:pebble:calm:invalid")])
        XCTAssertNil(model.defaultPictureId)

        model.devSeed([try makeBot(avatar: "\(full):extra")])
        XCTAssertNil(model.defaultPictureId)

        model.devSeed([try makeBot(enabled: false, avatar: full)])
        XCTAssertNil(model.defaultPictureId)

        model.devSeed([try makeBot(avatar: full)])
        XCTAssertEqual(model.defaultPictureId, Self.id)

        model.devSeed([try makeBot(avatar: "f:pebble:calm")])
        XCTAssertNil(model.defaultPictureId)
    }

    /// A delayed disk `restore()` must not overwrite a newer bot roster already
    /// received from `/api/bots` while `/api/rooms` is still in flight, yet must
    /// still preserve cached rooms if `/api/rooms` fails, and allow a subsequent
    /// live `/api/rooms` response (and `clear()`) to supersede/reset cleanly.
    @MainActor
    func testRestoreDoesNotOverwriteNetworkRoster() async throws {
        let staleId = "11111111111111111111111111111111"
        let freshId = "22222222222222222222222222222222"
        let backend = PictureBackend(
            [:],
            botsJSON: """
            {"bots":[{"id":"alma","slug":"alma","name":"Alma","isDefault":true,"enabled":true,"avatar":"f:pebble:calm:\(freshId)"}],"proposals":[]}
            """,
            roomsJSON: nil,
            holdRooms: true
        )
        let model = BotsModel()
        let api = AlmaAPI(backend: backend)
        let refreshTask = Task { await model.refresh(api) }
        defer { backend.releaseRooms() }

        for _ in 0..<40 {
            if model.defaultPictureId == freshId { break }
            try await Task.sleep(for: .milliseconds(25))
        }
        XCTAssertEqual(model.defaultPictureId, freshId)
        XCTAssertFalse(model.loaded)

        let diskCopy = JSONValue.parse("""
        {"bots":[{"id":"alma","slug":"alma","name":"Alma","isDefault":true,"enabled":true,"avatar":"f:pebble:calm:\(staleId)"}],"rooms":[{"threadId":"r-disk","title":"Cached Room","members":[]}]}
        """)
        model.restore(diskCopy)
        XCTAssertEqual(model.defaultPictureId, freshId, "delayed disk restore overwrote fresher network defaultPictureId")
        XCTAssertEqual(model.rooms.map(\.threadId), ["r-disk"], "delayed disk restore dropped cached rooms while /api/rooms was pending")

        // /api/rooms fails with 503: fresh default bot and cached rooms both survive.
        backend.releaseRooms()
        _ = await refreshTask.value
        XCTAssertEqual(model.defaultPictureId, freshId)
        XCTAssertEqual(model.rooms.map(\.threadId), ["r-disk"])

        // A subsequent successful /api/rooms response supersedes the cached room.
        backend.setRoomsJSON(#"{"rooms":[{"threadId":"r-live","title":"Live Room","members":[]}]}"#)
        _ = await model.refresh(api)
        XCTAssertEqual(model.defaultPictureId, freshId)
        XCTAssertEqual(model.rooms.map(\.threadId), ["r-live"])

        // clear() resets generation freshness so a new pairing can restore from disk.
        model.clear()
        model.restore(diskCopy)
        XCTAssertEqual(model.defaultPictureId, staleId)
        XCTAssertEqual(model.rooms.map(\.threadId), ["r-disk"])
    }

    /// `MascotBadge` fetches and renders the default bot's uploaded photo (A -> B)
    /// without spawning the WebKit mascot stage, and falls back to the mascot on 404.
    @MainActor
    func testMascotBadgeShowsDefaultBotPicture() async throws {
        func hasMascotStage(in view: UIView) -> Bool {
            if view is MascotStage { return true }
            return view.subviews.contains(where: hasMascotStage)
        }

        let picA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
        let picB = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
        let gone = "ffffffffffffffffffffffffffffffff"
        let green = Self.solidPNG(UIColor(red: 0.12, green: 0.78, blue: 0.35, alpha: 1))
        let orange = Self.solidPNG(UIColor(red: 0.92, green: 0.45, blue: 0.10, alpha: 1))
        let backend = PictureBackend([picA: green, picB: orange])

        let app = AppModel()
        app.useBackendForTesting(backend)
        app.bots.devSeed([try makeBot(avatar: "f:pebble:calm:\(picA)")])

        let scene = try XCTUnwrap(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
        let window = UIWindow(windowScene: scene)
        window.frame = CGRect(x: 0, y: 0, width: 120, height: 120)
        window.rootViewController = UIHostingController(
            rootView: MascotBadge(model: nil, size: 72, showWorkingRing: true)
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                .environment(app)
        )
        window.isHidden = false
        defer { window.isHidden = true }

        func snap() -> UIImage {
            UIGraphicsImageRenderer(bounds: window.bounds).image { _ in
                window.drawHierarchy(in: window.bounds, afterScreenUpdates: true)
            }
        }

        // Picture A: fetched via GET, rendered vivid green, no MascotStage.
        var sawGreen = false
        for _ in 0..<60 {
            try await Task.sleep(for: .milliseconds(50))
            if let px = Self.centerRGB(snap()), px.g > 150, Int(px.g) > Int(px.r) * 2, Int(px.g) > Int(px.b) * 2 {
                sawGreen = true
                break
            }
        }
        XCTAssertTrue(sawGreen, "MascotBadge did not render uploaded green picture A")
        XCTAssertGreaterThanOrEqual(backend.getCount(for: picA), 1)
        XCTAssertFalse(hasMascotStage(in: window), "MascotStage spawned despite uploaded default-bot picture A")

        // Switch picture A -> B: fetched via GET, rendered vivid orange, still no MascotStage.
        app.bots.devSeed([try makeBot(avatar: "f:pebble:calm:\(picB)")])
        var sawOrange = false
        for _ in 0..<60 {
            try await Task.sleep(for: .milliseconds(50))
            if let px = Self.centerRGB(snap()), px.r > 180, px.g > 80, px.b < 60 {
                sawOrange = true
                break
            }
        }
        XCTAssertTrue(sawOrange, "MascotBadge did not update to uploaded orange picture B")
        XCTAssertGreaterThanOrEqual(backend.getCount(for: picB), 1)
        XCTAssertFalse(hasMascotStage(in: window), "MascotStage spawned despite uploaded default-bot picture B")

        // Missing picture (404) falls back to the built-in mascot.
        app.bots.devSeed([try makeBot(avatar: "f:pebble:calm:\(gone)")])
        var fellBack = false
        for _ in 0..<60 {
            try await Task.sleep(for: .milliseconds(50))
            window.layoutIfNeeded()
            if hasMascotStage(in: window) {
                fellBack = true
                break
            }
        }
        XCTAssertTrue(fellBack, "missing default-bot picture did not fall back to MascotStage")
    }
}

private final class PictureBackend: Backend, @unchecked Sendable {
    private static let id = "0123456789abcdef0123456789abcdef"
    private let lock = NSLock()
    private let pictures: [String: Data]
    private let botsJSON: String?
    private var roomsPayload: String?
    private var got: Data?
    private var gets: [String: Int] = [:]
    private var refuses = false
    private var holdingRooms: Bool
    private var roomsWaiters: [CheckedContinuation<Void, Never>] = []
    var sent: Data? { lock.withLock { got } }
    var old: Bool {
        get { lock.withLock { refuses } }
        set { lock.withLock { refuses = newValue } }
    }
    var displayName: String { "Test" }
    var isEncrypted: Bool { false }

    init(_ picture: Data) {
        self.pictures = [Self.id: picture]
        self.botsJSON = nil
        self.roomsPayload = #"{"rooms":[]}"#
        self.holdingRooms = false
    }

    init(_ pictures: [String: Data], botsJSON: String? = nil, roomsJSON: String? = #"{"rooms":[]}"#, holdRooms: Bool = false) {
        self.pictures = pictures
        self.botsJSON = botsJSON
        self.roomsPayload = roomsJSON
        self.holdingRooms = holdRooms
    }

    func setRoomsJSON(_ json: String?) {
        lock.withLock { roomsPayload = json }
    }

    func getCount(for id: String) -> Int {
        lock.withLock { gets[id, default: 0] }
    }

    func releaseRooms() {
        let waiters: [CheckedContinuation<Void, Never>] = lock.withLock {
            holdingRooms = false
            let w = roomsWaiters
            roomsWaiters.removeAll()
            return w
        }
        for w in waiters { w.resume() }
    }

    func request(_ method: String, _ path: String, headers: [String: String], body: Data?) async throws -> HTTPResponse {
        if method == "POST", path == "/api/bots/pictures", !old {
            let data = body.flatMap { JSONValue.parse($0)?["data"]?.string }.flatMap { Data(base64Encoded: $0) }
            lock.withLock { got = data }
            return HTTPResponse(status: 200, headers: ["content-type": "application/json"], body: JSONValue.object(["id": .string(Self.id)]).encoded())
        }
        if method == "GET", path.hasPrefix("/api/bots/pictures/") {
            let picId = String(path.dropFirst("/api/bots/pictures/".count))
            lock.withLock { gets[picId, default: 0] += 1 }
            if let data = pictures[picId] {
                return HTTPResponse(status: 200, headers: ["content-type": "image/png"], body: data)
            }
            return HTTPResponse(status: 404, headers: ["content-type": "application/json"], body: Data("{}".utf8))
        }
        if method == "GET", path.hasPrefix("/api/bots"), let botsJSON {
            return HTTPResponse(status: 200, headers: ["content-type": "application/json"], body: Data(botsJSON.utf8))
        }
        if method == "GET", path == "/api/rooms", botsJSON != nil {
            await withCheckedContinuation { cont in
                let resumeNow = lock.withLock {
                    if holdingRooms {
                        roomsWaiters.append(cont)
                        return false
                    }
                    return true
                }
                if resumeNow { cont.resume() }
            }
            if let payload = lock.withLock({ roomsPayload }) {
                return HTTPResponse(status: 200, headers: ["content-type": "application/json"], body: Data(payload.utf8))
            }
            return HTTPResponse(status: 503, headers: ["content-type": "application/json"], body: Data(#"{"error":"rooms unavailable"}"#.utf8))
        }
        if method == "GET", path == "/api/groups/targets", botsJSON != nil {
            return HTTPResponse(status: 200, headers: ["content-type": "application/json"], body: Data(#"{"targets":[],"memberships":[],"bindings":[]}"#.utf8))
        }
        return HTTPResponse(status: 404, headers: ["content-type": "application/json"], body: Data("{}".utf8))
    }

    func stream(_ method: String, _ path: String, headers: [String: String], body: Data?) async throws -> (RelayResponseHead, AsyncThrowingStream<Data, Error>) {
        throw URLError(.timedOut)
    }

    func socket(path: String) async throws -> any BackendSocket { throw URLError(.timedOut) }
    func shutdown() async {}
}
