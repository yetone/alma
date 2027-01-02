// The speech models' files, fetched from whichever site that carries them
// answers from where the phone is. A site that is blocked drops what is sent
// to it instead of refusing: asked first and for every file, as it was, it
// held the download at 0 % for a minute each time (GitHub: alma-releases#1198).

import CryptoKit
import Foundation

struct ModelFetch: Sendable {
    /// Every site's files are the same, byte for byte (`ASRModel.File.sha256`).
    static func sites(_ model: ASRModel, _ file: ASRModel.File) -> [URL] {
        [
            URL(string: "https://huggingface.co/\(model.repo)/resolve/main/\(file.name)")!,
            URL(string: "https://modelscope.cn/models/\(model.mirror)/resolve/master/\(file.name)")!,
            URL(string: "https://hf-mirror.com/\(model.repo)/resolve/main/\(file.name)")!,
        ]
    }

    var configuration: URLSessionConfiguration = .default
    /// How long all the sites together get to answer.
    var answerLimit: TimeInterval = 15
    /// How long a site may send nothing before another is asked.
    var stallLimit: TimeInterval = 20
    var sites: @Sendable (ASRModel, ASRModel.File) -> [URL] = ModelFetch.sites

    /// The files of `model` that `directory` is still without.
    func fetch(_ model: ASRModel, into directory: URL, progress: @escaping @Sendable (Double) -> Void) async throws {
        func place(_ file: ASRModel.File) -> URL { directory.appendingPathComponent(file.name) }
        let missing = model.files.filter { !FileManager.default.fileExists(atPath: place($0).path) }
        // The big one is asked for: a site can have the small ones at hand
        // and keep that one behind another that is out of reach.
        guard let biggest = missing.max(by: { $0.size < $1.size }) else { return }
        let total = Double(max(model.downloadSize, 1))
        var order = try await answering(sites(model, biggest))
        var done = model.downloadSize - missing.reduce(0) { $0 + $1.size }
        for file in missing {
            let part = directory.appendingPathComponent(file.name + ".part")
            let before = Double(done)
            var misses = 0
            while true {
                try Task.checkCancellation()
                let had = Self.size(part)
                do {
                    try await pull(sites(model, file)[order[0]], to: part, size: file.size) { progress((before + Double($0)) / total) }
                    guard Self.size(part) == file.size, try Self.sha256(part) == file.sha256 else {
                        try? FileManager.default.removeItem(at: part)
                        throw URLError(.cannotDecodeRawData)
                    }
                    try FileManager.default.moveItem(at: part, to: place(file))
                    break
                } catch let error as URLError where error.code != .cancelled {
                    if Self.size(part) > had {
                        // It was coming, and stopped (the phone slept, or
                        // changed networks): on from there, from whichever
                        // site answers now.
                        misses = 0
                        order = try await answering(sites(model, biggest))
                    } else {
                        misses += 1
                        if misses == order.count { throw error }
                        order.append(order.removeFirst())
                    }
                }
            }
            done += file.size
        }
    }

    /// The sites by number, the first to answer in front.
    private func answering(_ urls: [URL]) async throws -> [Int] {
        let session = URLSession(configuration: configuration)
        defer { session.invalidateAndCancel() }
        let first = await withTaskGroup(of: Int?.self) { group -> Int? in
            for (i, url) in urls.enumerated() {
                group.addTask {
                    // One byte, and not even that is read.
                    guard let (bytes, response) = try? await session.bytes(for: Self.request(url, range: "bytes=0-0", limit: answerLimit)) else { return nil }
                    bytes.task.cancel()
                    return [200, 206].contains((response as? HTTPURLResponse)?.statusCode) ? i : nil
                }
            }
            for await hit in group {
                guard let hit else { continue }
                group.cancelAll()
                return hit
            }
            return nil
        }
        try Task.checkCancellation()
        guard let first else { throw URLError(.cannotConnectToHost) }
        return [first] + urls.indices.filter { $0 != first }
    }

    /// The rest of the file after what `part` has.
    private func pull(_ url: URL, to part: URL, size: Int64, progress: @escaping @Sendable (Int64) -> Void) async throws {
        let had = Self.size(part)
        guard had < size else { return }
        let pull = try Pull(part: part, had: had, size: size, progress: progress)
        let session = URLSession(configuration: configuration, delegate: pull, delegateQueue: nil)
        defer { session.finishTasksAndInvalidate() }
        let task = session.dataTask(with: Self.request(url, range: had > 0 ? "bytes=\(had)-" : nil, limit: stallLimit))
        try await withTaskCancellationHandler {
            task.resume()
            try await pull.finished()
        } onCancel: {
            task.cancel()
        }
    }

    /// `limit`: how long nothing may come, counted anew with every byte.
    private static func request(_ url: URL, range: String?, limit: TimeInterval) -> URLRequest {
        var r = URLRequest(url: url, cachePolicy: .reloadIgnoringLocalCacheData, timeoutInterval: limit)
        // Packed, the bytes wouldn't be counted as the file's.
        r.setValue("identity", forHTTPHeaderField: "Accept-Encoding")
        if let range { r.setValue(range, forHTTPHeaderField: "Range") }
        return r
    }

    static func size(_ file: URL) -> Int64 {
        ((try? FileManager.default.attributesOfItem(atPath: file.path))?[.size] as? NSNumber)?.int64Value ?? 0
    }

    static func sha256(_ file: URL) throws -> String {
        let handle = try FileHandle(forReadingFrom: file)
        defer { try? handle.close() }
        var hash = SHA256()
        while try autoreleasepool(invoking: {
            guard let chunk = try handle.read(upToCount: 4 << 20), !chunk.isEmpty else { return false }
            hash.update(data: chunk)
            return true
        }) {}
        return hash.finalize().map { String(format: "%02x", $0) }.joined()
    }

    /// One site's answer, written down as it comes.
    private final class Pull: NSObject, URLSessionDataDelegate, @unchecked Sendable {
        private let lock = NSLock()
        // Under `lock`.
        private var waiting: CheckedContinuation<Void, any Error>?
        private var outcome: Result<Void, any Error>?

        private let handle: FileHandle
        private let size: Int64
        private let progress: @Sendable (Int64) -> Void
        private var at: Int64
        private var reported: Int64 = -1
        private var failure: (any Error)?

        init(part: URL, had: Int64, size: Int64, progress: @escaping @Sendable (Int64) -> Void) throws {
            if had == 0 { FileManager.default.createFile(atPath: part.path, contents: nil) }
            handle = try FileHandle(forWritingTo: part)
            try handle.seekToEnd()
            at = had
            self.size = size
            self.progress = progress
        }

        func finished() async throws {
            try await withCheckedThrowingContinuation { (c: CheckedContinuation<Void, any Error>) in
                let known = lock.withLock {
                    if outcome == nil { waiting = c }
                    return outcome
                }
                if let known { c.resume(with: known) }
            }
        }

        func urlSession(_ session: URLSession, dataTask: URLSessionDataTask, didReceive response: URLResponse,
                        completionHandler: @escaping (URLSession.ResponseDisposition) -> Void) {
            let http = response as? HTTPURLResponse
            do {
                let status = http?.statusCode ?? 0
                // By the range it says, not by 206: ModelScope sends the
                // rest of a small file as 200.
                let goesOn = http?.value(forHTTPHeaderField: "Content-Range") == "bytes \(at)-\(size - 1)/\(size)"
                if !((200..<300).contains(status) && goesOn) {
                    // A site that sends the whole file whatever is asked; not
                    // a sign-in page standing in for it.
                    guard status == 200, response.expectedContentLength == size else { throw URLError(.badServerResponse) }
                    try handle.truncate(atOffset: 0)
                    at = 0
                }
                completionHandler(.allow)
            } catch {
                failure = error
                completionHandler(.cancel)
            }
        }

        func urlSession(_ session: URLSession, dataTask: URLSessionDataTask, didReceive data: Data) {
            guard failure == nil else { return }
            do {
                try handle.write(contentsOf: data)
            } catch {
                failure = error
                dataTask.cancel()
                return
            }
            at += Int64(data.count)
            if reported < 0 || at - reported >= size / 200 || at == size {
                reported = at
                progress(at)
            }
        }

        func urlSession(_ session: URLSession, task: URLSessionTask, didCompleteWithError error: (any Error)?) {
            try? handle.close()
            let result: Result<Void, any Error> = (failure ?? error).map { .failure($0) } ?? .success(())
            let waiting = lock.withLock {
                outcome = result
                return self.waiting
            }
            waiting?.resume(with: result)
        }
    }
}
