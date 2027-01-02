// The speech models' download over sites that answer, don't, or answer with
// something else (ModelFetch.swift).

import XCTest
@testable import Alma

/// One site, on this machine: what it has, and how it behaves.
private final class Site: @unchecked Sendable {
    enum Manner { case well, silent, refuses, signInPage, wholeAlways, rangeAs200, damaged }
    private let lock = NSLock()
    private var _manner: Manner
    private var _breakAfter: Int?
    private var _asked: [String] = []
    private let files: [String: Data]
    private let fd: Int32
    let port: UInt16

    var manner: Manner { get { lock.withLock { _manner } } set { lock.withLock { _manner = newValue } } }
    /// The next answer longer than this ends there.
    var breakAfter: Int? { get { lock.withLock { _breakAfter } } set { lock.withLock { _breakAfter = newValue } } }
    /// "<file> <range>", the probes left out.
    var asked: [String] { lock.withLock { _asked } }

    init(_ files: [String: Data], _ manner: Manner = .well) {
        (self.files, _manner) = (files, manner)
        let fd = socket(AF_INET, SOCK_STREAM, 0)
        self.fd = fd
        var at = sockaddr_in()
        at.sin_family = sa_family_t(AF_INET)
        at.sin_addr.s_addr = inet_addr("127.0.0.1")
        var size = socklen_t(MemoryLayout<sockaddr_in>.size)
        _ = withUnsafePointer(to: &at) { $0.withMemoryRebound(to: sockaddr.self, capacity: 1) { bind(fd, $0, size) } }
        listen(fd, 16)
        _ = withUnsafeMutablePointer(to: &at) { $0.withMemoryRebound(to: sockaddr.self, capacity: 1) { getsockname(fd, $0, &size) } }
        port = UInt16(bigEndian: at.sin_port)
        Thread.detachNewThread { [weak self] in
            while true {
                let c = accept(fd, nil, nil)
                guard c >= 0 else { return }
                var on: Int32 = 1
                setsockopt(c, SOL_SOCKET, SO_NOSIGPIPE, &on, socklen_t(MemoryLayout<Int32>.size))
                Thread.detachNewThread { self?.serve(c); close(c) }
            }
        }
    }

    func end() { close(fd) }

    private func serve(_ c: Int32) {
        var head = Data()
        var buf = [UInt8](repeating: 0, count: 4096)
        while head.range(of: Data("\r\n\r\n".utf8)) == nil {
            let n = read(c, &buf, buf.count)
            guard n > 0 else { return }
            head.append(contentsOf: buf[0..<n])
        }
        let lines = String(decoding: head, as: UTF8.self).components(separatedBy: "\r\n")
        let name = String(lines[0].split(separator: " ")[1].dropFirst())
        let range = lines.first { $0.lowercased().hasPrefix("range: bytes=") }.map { String($0.dropFirst("range: bytes=".count)) }
        let manner = manner
        if range != "0-0" || manner == .silent { lock.withLock { _asked.append("\(name) \(range ?? "-")") } }
        func say(_ status: String, _ headers: String, _ body: Data) {
            var out = Data("HTTP/1.1 \(status)\r\n\(headers)Content-Length: \(body.count)\r\nConnection: close\r\n\r\n".utf8)
            let cut: Int? = lock.withLock {
                guard let b = _breakAfter, body.count > b else { return nil }
                _breakAfter = nil
                return b
            }
            out.append(cut.map { body.prefix($0) } ?? body)
            out.withUnsafeBytes { raw in
                var at = 0
                while at < raw.count {
                    let n = write(c, raw.baseAddress! + at, raw.count - at)
                    guard n > 0 else { return }
                    at += n
                }
            }
            if cut == nil { shutdown(c, SHUT_WR); _ = read(c, &buf, 1) }
        }
        guard var file = files[name] else { return say("404 Not Found", "", Data()) }
        let parts = range?.split(separator: "-", omittingEmptySubsequences: false).map { Int($0) }
        let from = parts?.first.flatMap { $0 } ?? 0
        let to = parts?.last.flatMap { $0 } ?? file.count - 1
        let said = "Content-Range: bytes \(from)-\(to)/\(file.count)\r\n"
        switch manner {
        case .silent: _ = read(c, &buf, 1) // until the other side gives up
        case .refuses: say("503 Service Unavailable", "", Data())
        case .signInPage: say("200 OK", "Content-Type: text/html\r\n", Data("<html>Sign in</html>".utf8))
        case .wholeAlways: say("200 OK", "", file)
        case .rangeAs200: say("200 OK", range == nil ? "" : said, file[from...to])
        case .well, .damaged:
            if manner == .damaged { file[file.count / 2] ^= 1 }
            range == nil ? say("200 OK", "", file) : say("206 Partial Content", said, file[from...to])
        }
    }
}

final class ModelFetchTests: XCTestCase {
    private var directory: URL!
    private var all: [Site] = []
    private let files: [String: Data] = [
        "tokens.txt": Data((0..<5_000).map { UInt8(truncatingIfNeeded: $0 &* 7) }),
        "model.onnx": Data((0..<700_000).map { UInt8(truncatingIfNeeded: ($0 &* 31) ^ ($0 >> 8)) }),
    ]
    private var model: ASRModel!

    override func setUpWithError() throws {
        directory = FileManager.default.temporaryDirectory.appendingPathComponent("fetch-\(UUID().uuidString)")
        try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
        let names = ["tokens.txt", "model.onnx"]
        model = ASRModel(id: "t", title: "T", repo: "", mirror: "", folder: "", files: try names.map {
            let scratch = directory.appendingPathComponent("scratch")
            try files[$0]!.write(to: scratch)
            defer { try? FileManager.default.removeItem(at: scratch) }
            return ASRModel.File(name: $0, size: Int64(files[$0]!.count), sha256: try ModelFetch.sha256(scratch))
        })
    }

    override func tearDown() {
        all.forEach { $0.end() }
        try? FileManager.default.removeItem(at: directory)
    }

    private func sites(_ manners: Site.Manner...) -> [Site] {
        all = manners.map { Site(files, $0) }
        return all
    }

    private func fetch(_ sites: [Site], answer: TimeInterval = 3, stall: TimeInterval = 2) async throws {
        let ports = sites.map(\.port)
        let f = ModelFetch(configuration: .ephemeral, answerLimit: answer, stallLimit: stall) { _, file in
            ports.map { URL(string: "http://127.0.0.1:\($0)/\(file.name)")! }
        }
        try await f.fetch(model, into: directory) { _ in }
    }

    private func there(_ name: String) -> Data? { try? Data(contentsOf: directory.appendingPathComponent(name)) }
    private func assertWhole(_ line: UInt = #line) {
        for (name, data) in files {
            XCTAssertEqual(there(name), data, name, line: line)
            XCTAssertNil(there(name + ".part"), line: line)
        }
    }

    /// The one that is blocked says nothing; the next has it, at once.
    func testASiteThatNeverAnswersCostsNoWaiting() async throws {
        let s = sites(.silent, .well, .refuses)
        let began = Date()
        try await fetch(s, answer: 20, stall: 20)
        XCTAssertLessThan(Date().timeIntervalSince(began), 5)
        assertWhole()
        XCTAssertEqual(s[1].asked, ["tokens.txt -", "model.onnx -"])
    }

    func testABrokenDownloadGoesOnWhereItStopped() async throws {
        for manner in [Site.Manner.well, .rangeAs200] {
            let s = sites(manner)
            s[0].breakAfter = 300_000
            try await fetch(s)
            assertWhole()
            XCTAssertEqual(s[0].asked.count, 3, "\(s[0].asked)")
            let rest = try XCTUnwrap(s[0].asked.last)
            XCTAssertTrue(rest.hasPrefix("model.onnx ") && rest != "model.onnx -", "the rest only: \(rest)")
            for name in files.keys { try FileManager.default.removeItem(at: directory.appendingPathComponent(name)) }
        }
    }

    /// Asked for the rest, it sends everything: not put behind what is here.
    func testASiteWithoutRangesStartsOver() async throws {
        let s = sites(.wholeAlways)
        s[0].breakAfter = 300_000
        try await fetch(s)
        assertWhole()
    }

    /// A wrong file, or a page to sign in on, is not the model.
    func testWhatIsNotTheFileIsNotKept() async throws {
        let s = sites(.damaged, .signInPage, .well)
        try await fetch(s)
        assertWhole()
        XCTAssertTrue(s[2].asked.contains("model.onnx -"))
    }

    func testNoSiteAnswersAndWhatIsHereStays() async throws {
        let s = sites(.well, .silent, .silent)
        try files["tokens.txt"]!.write(to: directory.appendingPathComponent("tokens.txt"))
        try files["model.onnx"]!.prefix(200_000).write(to: directory.appendingPathComponent("model.onnx.part"))
        s[0].manner = .silent
        do {
            try await fetch(s, answer: 1)
            XCTFail("no site answered")
        } catch { XCTAssertTrue(error is URLError, "\(error)") }
        XCTAssertEqual(there("model.onnx.part")?.count, 200_000)
        s[0].manner = .well
        try await fetch(s)
        assertWhole()
        XCTAssertEqual(s[0].asked.last, "model.onnx 200000-")
    }

    func testEverySiteFailsOnce() async throws {
        let s = sites(.damaged, .damaged)
        do {
            try await fetch(s)
            XCTFail("damaged everywhere")
        } catch { XCTAssertTrue(error is URLError, "\(error)") }
        XCTAssertNil(there("tokens.txt"))
        XCTAssertEqual(s.map(\.asked.count), [1, 1])
    }

    func testEverySiteHasItsAddress() {
        for m in [ASRModel.senseVoice, .paraformer, .fireRed, .punctuation] {
            for f in m.files {
                XCTAssertEqual(f.sha256.count, 64)
                let urls = ModelFetch.sites(m, f)
                XCTAssertEqual(urls.map(\.host), ["huggingface.co", "modelscope.cn", "hf-mirror.com"])
                XCTAssertEqual(urls[1].path, "/models/\(m.mirror)/resolve/master/\(f.name)")
            }
        }
    }
}
