#if DEBUG
import AVFoundation
import ImageIO
import os
import UIKit

/// ALMA_DEV_THREADS_FILES=1 (with ALMA_DEV_THREADS_OPEN): the open chat ends
/// with a reply that sent a video and a PDF, as `alma send video|file` does
/// (file parts whose url is the Mac's gallery cache), and a stand-in Mac
/// that serves both.
enum DevChatFilesFixture {
    static var enabled: Bool { ProcessInfo.processInfo.environment["ALMA_DEV_THREADS_FILES"] == "1" }

    /// ALMA_DEV_FILE_LINK=<path>: that file opened as a tapped link opens it.
    /// The stand-in Mac has a wide picture under any .png name, one that
    /// moves under any .gif name.
    static var link: String? { ProcessInfo.processInfo.environment["ALMA_DEV_FILE_LINK"].flatMap { $0.isEmpty ? nil : $0 } }

    static let clip = "http://localhost:23001/api/gallery/cache/dev-clip.mp4"
    static let report = "http://localhost:23001/api/gallery/cache/dev-report.pdf"

    static func reply(threadId: String, at: JSONValue) -> JSONValue {
        ["id": "a-files", "threadId": .string(threadId), "createdAt": at, "message": ["role": "assistant", "parts": [
            ["type": "text", "text": "Here is the clip, and the report next to it."],
            ["type": "file", "filename": "dev-clip.mp4", "mediaType": "video/mp4", "url": .string(clip)],
            ["type": "file", "filename": "dev-report.pdf", "mediaType": "application/pdf", "url": .string(report)],
        ]]]
    }
}

/// The stand-in Mac for ALMA_DEV_THREADS_FILES: a short portrait clip and a
/// one-page PDF under the gallery cache; anything else is not there.
final class FakeChatFilesBackend: Backend, @unchecked Sendable {
    var displayName: String { "Mac mini" }
    var isEncrypted: Bool { true }

    func request(_ method: String, _ path: String, headers: [String: String], body: Data?) async throws -> HTTPResponse {
        // Long enough for the card's spinner to show.
        try await Task.sleep(for: .milliseconds(400))
        switch (method, path) {
        case ("GET", "/api/gallery/cache/dev-clip.mp4"):
            return HTTPResponse(status: 200, headers: ["content-type": "video/mp4"], body: try await Self.clip())
        case ("GET", "/api/gallery/cache/dev-report.pdf"):
            let pdf = await MainActor.run {
                UIGraphicsPDFRenderer(bounds: CGRect(x: 0, y: 0, width: 612, height: 792)).pdfData { ctx in
                    ctx.beginPage()
                    ("Quarterly report" as NSString).draw(at: CGPoint(x: 72, y: 72), withAttributes: [.font: UIFont.boldSystemFont(ofSize: 28)])
                }
            }
            return HTTPResponse(status: 200, headers: ["content-type": "application/pdf"], body: pdf)
        case ("GET", _) where path.hasPrefix("/api/files-abs-binary") && path.hasSuffix(".png"):
            return HTTPResponse(status: 200, headers: ["content-type": "image/png"], body: Self.picture().pngData() ?? Data())
        case ("GET", _) where path.hasPrefix("/api/files-abs-binary") && path.hasSuffix(".gif"):
            return HTTPResponse(status: 200, headers: ["content-type": "image/gif"], body: Self.gif())
        default:
            return HTTPResponse(status: 404, headers: [:], body: JSONValue.object(["error": "Not found"]).encoded())
        }
    }

    /// A wide screenshot with small print: numbered squares, 4000 x 2500.
    static func picture(_ size: CGSize = CGSize(width: 4000, height: 2500), hue: CGFloat = 0.58) -> UIImage {
        let format = UIGraphicsImageRendererFormat()
        format.scale = 1
        format.opaque = true
        return UIGraphicsImageRenderer(size: size, format: format).image { ctx in
            let side = size.width / 16
            for row in 0..<Int((size.height / side).rounded(.up)) {
                for col in 0..<16 {
                    let r = CGRect(x: CGFloat(col) * side, y: CGFloat(row) * side, width: side, height: side)
                    UIColor(hue: hue, saturation: 0.35, brightness: (row + col) % 2 == 0 ? 0.35 : 0.55, alpha: 1).setFill()
                    ctx.fill(r)
                    ("\(row)-\(col)" as NSString).draw(at: CGPoint(x: r.minX + side * 0.1, y: r.minY + side * 0.1),
                        withAttributes: [.font: UIFont.monospacedSystemFont(ofSize: side * 0.12, weight: .regular), .foregroundColor: UIColor.white])
                }
            }
        }
    }

    static func gif() -> Data {
        let out = NSMutableData()
        guard let to = CGImageDestinationCreateWithData(out, "com.compuserve.gif" as CFString, 6, nil) else { return Data() }
        for i in 0..<6 {
            guard let frame = picture(CGSize(width: 480, height: 300), hue: CGFloat(i) / 6).cgImage else { continue }
            CGImageDestinationAddImage(to, frame, [kCGImagePropertyGIFDictionary: [kCGImagePropertyGIFDelayTime: 0.3]] as CFDictionary)
        }
        CGImageDestinationFinalize(to)
        return out as Data
    }

    /// Two seconds of a 9:16 clip whose colour shifts frame by frame.
    static func clip() async throws -> Data {
        let url = FileManager.default.temporaryDirectory.appendingPathComponent("dev-clip-\(UUID().uuidString).mp4")
        defer { try? FileManager.default.removeItem(at: url) }
        let (w, h, frames) = (180, 320, 30)
        let writer = try AVAssetWriter(outputURL: url, fileType: .mp4)
        let input = AVAssetWriterInput(mediaType: .video, outputSettings: [
            AVVideoCodecKey: AVVideoCodecType.h264, AVVideoWidthKey: w, AVVideoHeightKey: h,
        ])
        input.expectsMediaDataInRealTime = false
        let adaptor = AVAssetWriterInputPixelBufferAdaptor(assetWriterInput: input, sourcePixelBufferAttributes: [
            kCVPixelBufferPixelFormatTypeKey as String: kCVPixelFormatType_32BGRA,
            kCVPixelBufferWidthKey as String: w, kCVPixelBufferHeightKey as String: h,
        ])
        writer.add(input)
        writer.startWriting()
        writer.startSession(atSourceTime: .zero)
        for i in 0..<frames {
            while !input.isReadyForMoreMediaData { try await Task.sleep(for: .milliseconds(5)) }
            guard let pool = adaptor.pixelBufferPool else { break }
            var buffer: CVPixelBuffer?
            CVPixelBufferPoolCreatePixelBuffer(nil, pool, &buffer)
            guard let buffer else { break }
            CVPixelBufferLockBaseAddress(buffer, [])
            if let base = CVPixelBufferGetBaseAddress(buffer)?.assumingMemoryBound(to: UInt8.self) {
                let row = CVPixelBufferGetBytesPerRow(buffer)
                for y in 0..<h {
                    for x in 0..<w {
                        let o = y * row + x * 4
                        base[o] = UInt8(x * 255 / w)
                        base[o + 1] = UInt8(y * 255 / h)
                        base[o + 2] = UInt8(i * 255 / frames)
                        base[o + 3] = 255
                    }
                }
            }
            CVPixelBufferUnlockBaseAddress(buffer, [])
            adaptor.append(buffer, withPresentationTime: CMTime(value: CMTimeValue(i), timescale: 15))
        }
        input.markAsFinished()
        await writer.finishWriting()
        return try Data(contentsOf: url)
    }

    /// The same files as a phone fetches them now: in pieces, slowly enough to
    /// see how far, and the link breaks off halfway the first time.
    func stream(_ method: String, _ path: String, headers: [String: String], body: Data?) async throws -> (RelayResponseHead, AsyncThrowingStream<Data, Error>) {
        let stamp = "Mon, 28 Dec 2026 10:00:00 GMT"
        if headers["If-Modified-Since"] == stamp {
            return (RelayResponseHead(status: 304, headers: ["last-modified": stamp]), AsyncThrowingStream { $0.finish() })
        }
        let whole = try await served(path)
        let from = headers["If-Range"] == stamp
            ? headers["Range"].flatMap { Int($0.dropFirst("bytes=".count).prefix { $0 != "-" }) } ?? 0 : 0
        var head = ["last-modified": stamp, "content-length": "\(whole.count - from)"]
        if from > 0 { head["content-range"] = "bytes \(from)-\(whole.count - 1)/\(whole.count)" }
        let chunks = AsyncThrowingStream<Data, Error> { c in
            let work = Task {
                let step = max(1, whole.count / 16)
                var at = from
                while at < whole.count {
                    if from == 0, at >= step * 8 { return c.finish(throwing: URLError(.networkConnectionLost)) }
                    try? await Task.sleep(for: .milliseconds(200))
                    let next = min(at + step, whole.count)
                    c.yield(whole.subdata(in: at..<next))
                    at = next
                }
                c.finish()
            }
            c.onTermination = { _ in work.cancel() }
        }
        return (RelayResponseHead(status: from > 0 ? 206 : 200, headers: head), chunks)
    }

    /// Kept: a second go must meet the same bytes.
    private let kept = OSAllocatedUnfairLock(initialState: [String: Data]())
    private func served(_ path: String) async throws -> Data {
        if let data = kept.withLock({ $0[path] }) { return data }
        let r = try await request("GET", path, headers: [:], body: nil)
        guard r.status == 200 else { throw URLError(.fileDoesNotExist) }
        // An odd-sized tail readers skip, so there is something to wait for.
        let data = path.hasSuffix(".pdf") ? r.body + Data(repeating: 0x20, count: 900_000) : r.body
        kept.withLock { $0[path] = data }
        return data
    }

    func socket(path: String) async throws -> any BackendSocket { throw URLError(.unsupportedURL) }

    func shutdown() async {}
}
#endif
