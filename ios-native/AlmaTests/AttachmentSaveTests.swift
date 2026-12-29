import XCTest
@testable import Alma

@MainActor
final class AttachmentSaveTests: XCTestCase {
    private func makeTempRoot() throws -> URL {
        let dir = FileManager.default.temporaryDirectory
            .appendingPathComponent("alma-attachment-save-tests-\(UUID().uuidString)", isDirectory: true)
        try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        addTeardownBlock {
            try? FileManager.default.removeItem(at: dir)
        }
        return dir
    }

    // MARK: - Filename Derivation & Sanitization

    func testSanitizeFileNameStripsPathsControlAndReservedChars() {
        XCTAssertEqual(AttachmentSave.sanitizeFileName("/Users/me/Q3:report*?.pdf"), "Q3_report__.pdf")
        XCTAssertEqual(AttachmentSave.sanitizeFileName(#"C:\Users\me\a<b>c|d.txt"#), "a_b_c_d.txt")
        XCTAssertEqual(AttachmentSave.sanitizeFileName("  bad\u{0000}name\u{0007}.md  "), "badname.md")
        XCTAssertEqual(AttachmentSave.sanitizeFileName(".."), "File")
        XCTAssertEqual(AttachmentSave.sanitizeFileName("...", mediaType: "application/pdf"), "File.pdf")
        XCTAssertEqual(AttachmentSave.sanitizeFileName("", mediaType: "text/plain; charset=utf-8"), "File.txt")
        XCTAssertEqual(AttachmentSave.sanitizeFileName("notes", mediaType: "text/markdown"), "notes.md")
    }

    func testSuggestedFileNamePreservesExtensionFromRoutesAndPaths() {
        // EndResource with custom display title and /api/files-abs-binary?path=...
        XCTAssertEqual(
            AttachmentSave.suggestedFileName(
                displayName: "Q3 Summary",
                sourcePathOrUrl: "/api/files-abs-binary?path=%2FUsers%2Fme%2Fdocs%2Fq3-summary.pdf"
            ),
            "Q3 Summary.pdf"
        )
        // Herdr sent route with ?pane=...&path=...
        XCTAssertEqual(
            AttachmentSave.suggestedFileName(
                displayName: "Release Bundle",
                sourcePathOrUrl: "/api/herdr/sent?pane=p1&path=%2Ftmp%2Frelease-v2.zip"
            ),
            "Release Bundle.zip"
        )
        // Raw Mac / Windows path
        XCTAssertEqual(
            AttachmentSave.suggestedFileName(displayName: "Quarterly Deck", sourcePathOrUrl: #"/Users/me/deck.pptx"#),
            "Quarterly Deck.pptx"
        )
        XCTAssertEqual(
            AttachmentSave.suggestedFileName(displayName: "Demo", sourcePathOrUrl: #"C:\work\clip.mp4"#),
            "Demo.mp4"
        )
        // Display name already carries an extension: keep it as-is.
        XCTAssertEqual(
            AttachmentSave.suggestedFileName(displayName: "custom.csv", sourcePathOrUrl: "/tmp/other.txt"),
            "custom.csv"
        )
        // Generic "File" display name falls back to URL leaf.
        XCTAssertEqual(
            AttachmentSave.suggestedFileName(
                displayName: "File",
                sourcePathOrUrl: "http://localhost:23001/api/gallery/cache/report.pdf"
            ),
            "report.pdf"
        )
        // data: URL falls back to MIME extension.
        XCTAssertEqual(
            AttachmentSave.suggestedFileName(
                displayName: "inline",
                sourcePathOrUrl: "data:application/pdf;base64,JVBERi0=",
                mediaType: "application/pdf"
            ),
            "inline.pdf"
        )
    }

    // MARK: - Staging & Cleanup

    func testStageCopyCreatesNamedFileAndCleanupRemovesDirectory() throws {
        let tempRoot = try makeTempRoot()
        let payload = Data("hello attachment".utf8)
        let staged = try AttachmentSave.stageCopy(data: payload, fileName: "Q3:Report.pdf", root: tempRoot)
        XCTAssertEqual(staged.file.lastPathComponent, "Q3_Report.pdf")
        XCTAssertEqual(try Data(contentsOf: staged.file), payload)
        XCTAssertTrue(FileManager.default.fileExists(atPath: staged.directory.path))

        AttachmentSave.cleanup(directory: staged.directory)
        XCTAssertFalse(FileManager.default.fileExists(atPath: staged.directory.path))
    }

    // MARK: - AttachmentSaver State Machine

    func testSaverSuccessStagesBytesExportsAndCleansUpTempDir() async throws {
        let tempRoot = try makeTempRoot()
        let payload = Data("PDF-BYTES-123".utf8)
        var exportedName: String?
        var exportedBytes: Data?
        var exportedDir: URL?
        var successHaptics = 0
        var errorHaptics = 0

        let saver = AttachmentSaver(
            exporter: { fileURL in
                exportedName = fileURL.lastPathComponent
                exportedBytes = try Data(contentsOf: fileURL)
                exportedDir = fileURL.deletingLastPathComponent()
                return .saved([fileURL])
            },
            stagingRoot: tempRoot,
            savedBadgeDuration: .milliseconds(80),
            onSuccessHaptic: { successHaptics += 1 },
            onErrorHaptic: { errorHaptics += 1 }
        )

        await saver.runSave(
            fileName: "Quarterly Report",
            sourcePathOrUrl: "/api/files-abs-binary?path=%2Ftmp%2Fquarterly.pdf"
        ) {
            payload
        }

        XCTAssertEqual(exportedName, "Quarterly Report.pdf")
        XCTAssertEqual(exportedBytes, payload)
        XCTAssertFalse(saver.saving)
        XCTAssertTrue(saver.saved)
        XCTAssertNil(saver.error)
        XCTAssertEqual(successHaptics, 1)
        XCTAssertEqual(errorHaptics, 0)
        if let dir = exportedDir {
            XCTAssertFalse(FileManager.default.fileExists(atPath: dir.path), "staging directory must be cleaned up")
        } else {
            XCTFail("exporter was not called")
        }

        // Saved badge clears after savedBadgeDuration.
        try? await Task.sleep(for: .milliseconds(160))
        XCTAssertFalse(saver.saved)
    }

    func testSaverCancellationByUserIsQuietAndCleansUpTempDir() async throws {
        let tempRoot = try makeTempRoot()
        var exportedDir: URL?
        var successHaptics = 0
        var errorHaptics = 0

        let saver = AttachmentSaver(
            exporter: { fileURL in
                exportedDir = fileURL.deletingLastPathComponent()
                return .cancelled
            },
            stagingRoot: tempRoot,
            onSuccessHaptic: { successHaptics += 1 },
            onErrorHaptic: { errorHaptics += 1 }
        )

        await saver.runSave(fileName: "clip.mp4") { Data([1, 2, 3, 4]) }

        XCTAssertFalse(saver.saving)
        XCTAssertFalse(saver.saved)
        XCTAssertNil(saver.error)
        XCTAssertEqual(successHaptics, 0)
        XCTAssertEqual(errorHaptics, 0)
        if let dir = exportedDir {
            XCTAssertFalse(FileManager.default.fileExists(atPath: dir.path))
        } else {
            XCTFail("exporter was not called")
        }
    }

    func testSaverFetchFailureSurfacesErrorWithoutCallingExporter() async throws {
        let tempRoot = try makeTempRoot()
        var exporterCalled = false
        var errorHaptics = 0

        let saver = AttachmentSaver(
            exporter: { _ in
                exporterCalled = true
                return .cancelled
            },
            stagingRoot: tempRoot,
            onSuccessHaptic: {},
            onErrorHaptic: { errorHaptics += 1 }
        )

        await saver.runSave(fileName: "missing.pdf") {
            throw APIError(status: 404, message: "This file is no longer on your computer.")
        }

        XCTAssertFalse(exporterCalled)
        XCTAssertFalse(saver.saving)
        XCTAssertFalse(saver.saved)
        XCTAssertEqual(saver.error, "This file is no longer on your computer.")
        XCTAssertEqual(errorHaptics, 1)
    }

    func testSaverExporterFailureSurfacesErrorAndCleansUpTempDir() async throws {
        let tempRoot = try makeTempRoot()
        var exportedDir: URL?
        var errorHaptics = 0

        let saver = AttachmentSaver(
            exporter: { fileURL in
                exportedDir = fileURL.deletingLastPathComponent()
                throw APIError(status: 0, message: "Couldn't save")
            },
            stagingRoot: tempRoot,
            onSuccessHaptic: {},
            onErrorHaptic: { errorHaptics += 1 }
        )

        await saver.runSave(fileName: "archive.zip") { Data([0x50, 0x4B]) }

        XCTAssertFalse(saver.saving)
        XCTAssertFalse(saver.saved)
        XCTAssertEqual(saver.error, "Couldn't save")
        XCTAssertEqual(errorHaptics, 1)
        if let dir = exportedDir {
            XCTAssertFalse(FileManager.default.fileExists(atPath: dir.path))
        } else {
            XCTFail("exporter was not called")
        }
    }

    func testSaverTaskCancellationIsQuietAndLeavesNoError() async throws {
        let tempRoot = try makeTempRoot()
        var exporterCalled = false
        var errorHaptics = 0
        let started = expectation(description: "fetch started")

        let saver = AttachmentSaver(
            exporter: { _ in
                exporterCalled = true
                return .cancelled
            },
            stagingRoot: tempRoot,
            onSuccessHaptic: {},
            onErrorHaptic: { errorHaptics += 1 }
        )

        let task = Task {
            await saver.runSave(fileName: "slow.pdf") {
                started.fulfill()
                try await Task.sleep(for: .seconds(10))
                return Data([1])
            }
        }
        await fulfillment(of: [started], timeout: 2)
        task.cancel()
        await task.value

        XCTAssertFalse(exporterCalled)
        XCTAssertFalse(saver.saving)
        XCTAssertFalse(saver.saved)
        XCTAssertNil(saver.error)
        XCTAssertEqual(errorHaptics, 0)
    }

    // MARK: - Safe Download Pipeline

    func testFetchDataRoutesBackendLocalhostDataURLAndErrors() async throws {
        let backend = StubAttachmentBackend(routes: [
            "/api/herdr/sent?pane=p1&path=%2Ftmp%2Fa.pdf": HTTPResponse(status: 200, headers: [:], body: Data("sent-pdf".utf8)),
            "/api/gallery/cache/clip.mp4": HTTPResponse(status: 200, headers: [:], body: Data("clip-bytes".utf8)),
            "/api/gallery/cache/gone.pdf": HTTPResponse(status: 404, headers: [:], body: Data()),
            "/api/gallery/cache/huge.bin": HTTPResponse(status: 413, headers: [:], body: Data()),
        ])
        let app = AppModel()
        app.useBackendForTesting(backend)

        // Direct backend route
        let sent = try await AttachmentSave.fetchData(route: "/api/herdr/sent?pane=p1&path=%2Ftmp%2Fa.pdf", app: app, computer: nil)
        XCTAssertEqual(sent, Data("sent-pdf".utf8))

        // Localhost gallery-cache URL rewritten onto backend
        let clip = try await AttachmentSave.fetchData(route: "http://localhost:23001/api/gallery/cache/clip.mp4", app: app, computer: nil)
        XCTAssertEqual(clip, Data("clip-bytes".utf8))

        // Inline data: URL works even when offline (app == nil)
        let dataURL = "data:text/plain;base64," + Data("inline".utf8).base64EncodedString()
        let decoded = try await AttachmentSave.fetchData(route: dataURL, app: nil, computer: nil)
        XCTAssertEqual(decoded, Data("inline".utf8))

        // Offline backend route fails cleanly
        do {
            _ = try await AttachmentSave.fetchData(route: "/api/herdr/sent?pane=p1&path=%2Ftmp%2Fa.pdf", app: nil, computer: nil)
            XCTFail("expected offline error")
        } catch let e as APIError {
            XCTAssertEqual(e.message, String(localized: "Not connected to your computer."))
        }

        // 404 maps to friendly message
        do {
            _ = try await AttachmentSave.fetchData(route: "http://localhost:23001/api/gallery/cache/gone.pdf", app: app, computer: nil)
            XCTFail("expected 404 error")
        } catch let e as APIError {
            XCTAssertEqual(e.status, 404)
            XCTAssertEqual(e.message, String(localized: "This file is no longer on your computer."))
        }

        // 413 maps to friendly message
        do {
            _ = try await AttachmentSave.fetchData(route: "http://localhost:23001/api/gallery/cache/huge.bin", app: app, computer: nil)
            XCTFail("expected 413 error")
        } catch let e as APIError {
            XCTAssertEqual(e.status, 413)
            XCTAssertEqual(e.message, String(localized: "This file is too large to open on the phone."))
        }
    }

    // MARK: - Localization Parity

    func testLocalizationFilesIncludeAttachmentSaveKeys() throws {
        let expected: [String: [String: String]] = [
            "en": [
                "Save to Files": "Save to Files",
                "Saving…": "Saving…",
            ],
            "zh-Hans": [
                "Save to Files": "保存到文件",
                "Saving…": "正在保存…",
                "Saved": "已保存",
                "Couldn't save": "无法保存",
            ],
            "zh-Hant": [
                "Save to Files": "儲存到檔案",
                "Saving…": "正在儲存…",
                "Saved": "已儲存",
                "Couldn't save": "無法儲存",
            ],
            "ko": [
                "Save to Files": "파일에 저장",
                "Saving…": "저장 중…",
                "Saved": "저장됨",
                "Couldn't save": "저장하지 못했어요",
            ],
        ]

        for (lang, pairs) in expected {
            let lprojPath = try XCTUnwrap(Bundle.main.path(forResource: lang, ofType: "lproj"), "Missing \(lang).lproj in app bundle")
            let langBundle = try XCTUnwrap(Bundle(path: lprojPath), "Could not open \(lang).lproj bundle")
            for (key, value) in pairs {
                let actual = langBundle.localizedString(forKey: key, value: "__MISSING__", table: "Localizable")
                XCTAssertEqual(actual, value, "Mismatch for [\(lang)] key \(key)")
            }
        }
    }
}

private final class StubAttachmentBackend: Backend, @unchecked Sendable {
    var displayName: String { "Stub Mac" }
    var isEncrypted: Bool { true }
    private let routes: [String: HTTPResponse]

    init(routes: [String: HTTPResponse]) { self.routes = routes }

    func request(_ method: String, _ path: String, headers: [String: String], body: Data?) async throws -> HTTPResponse {
        if method == "GET", let response = routes[path] { return response }
        return HTTPResponse(status: 404, headers: [:], body: Data())
    }

    func stream(_ method: String, _ path: String, headers: [String: String], body: Data?) async throws -> (RelayResponseHead, AsyncThrowingStream<Data, Error>) {
        throw URLError(.unsupportedURL)
    }

    func socket(path: String) async throws -> any BackendSocket {
        throw URLError(.unsupportedURL)
    }

    func shutdown() async {}
}
