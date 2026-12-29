// Shared long-press "Save to Files" flow for attachment cards (SentFileCard,
// ChatVideoCard). Single tap stays unchanged (open/preview/play); long press
// opens a Deferred context menu offering iOS's native Files exporter
// (UIDocumentPickerViewController(forExporting:asCopy:)), reusing each card's
// safe download pipeline with quiet cancellation and temp-file cleanup.

import SwiftUI
import UIKit
import UniformTypeIdentifiers

enum AttachmentExportOutcome: Equatable, Sendable {
    case saved([URL])
    case cancelled
}

enum AttachmentSave {
    static let actionSymbol = "arrow.down.to.line"

    private static let mimeToExt: [String: String] = [
        "video/mp4": "mp4",
        "video/quicktime": "mov",
        "video/x-m4v": "m4v",
        "video/webm": "webm",
        "audio/mpeg": "mp3",
        "audio/mp4": "m4a",
        "audio/x-m4a": "m4a",
        "audio/wav": "wav",
        "audio/x-wav": "wav",
        "image/png": "png",
        "image/jpeg": "jpg",
        "image/webp": "webp",
        "image/gif": "gif",
        "application/pdf": "pdf",
        "text/plain": "txt",
        "text/markdown": "md",
        "text/html": "html",
        "text/csv": "csv",
        "application/json": "json",
        "application/xml": "xml",
        "application/zip": "zip",
        "application/gzip": "gz",
    ]

    /// Normalizes a MIME string, stripping parameters like `; charset=utf-8`.
    static func normalizeMime(_ mediaType: String?) -> String? {
        guard let raw = mediaType?.split(separator: ";", maxSplits: 1).first else { return nil }
        let norm = raw.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        return norm.contains("/") ? norm : nil
    }

    /// Extension for a known MIME type, or nil.
    static func extensionForMime(_ mediaType: String?) -> String? {
        guard let norm = normalizeMime(mediaType) else { return nil }
        if let mapped = mimeToExt[norm] { return mapped }
        return UTType(mimeType: norm)?.preferredFilenameExtension
    }

    /// Produces a safe basename suitable for staging and iOS's Files exporter.
    static func sanitizeFileName(_ raw: String?, mediaType: String? = nil) -> String {
        var name = (raw ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        while name.hasSuffix("/") || name.hasSuffix("\\") { name.removeLast() }
        if let last = name.split(whereSeparator: { $0 == "/" || $0 == "\\" }).last {
            name = String(last)
        }
        var cleaned = String.UnicodeScalarView()
        let reserved: Set<Unicode.Scalar> = [":", "*", "?", "\"", "<", ">", "|"]
        for scalar in name.unicodeScalars {
            if scalar.value <= 0x1F || scalar.value == 0x7F { continue }
            if reserved.contains(scalar) {
                cleaned.append("_")
            } else {
                cleaned.append(scalar)
            }
        }
        name = String(cleaned).trimmingCharacters(in: .whitespacesAndNewlines)
        if name.isEmpty || name.allSatisfy({ $0 == "." }) { name = "File" }
        if (name as NSString).pathExtension.isEmpty, let ext = extensionForMime(mediaType) {
            name += ".\(ext)"
        }
        return name
    }

    /// Picks the best export filename from a card's display title and its
    /// underlying path or URL, preserving the file extension when the display
    /// title omits it (e.g. an EndResource titled "Q3 Report" pointing at
    /// `/api/files-abs-binary?path=%2FUsers%2Fme%2FQ3-report.pdf`).
    static func suggestedFileName(
        displayName: String?,
        sourcePathOrUrl: String? = nil,
        mediaType: String? = nil
    ) -> String {
        let sourceLeaf = extractSourceLeaf(from: sourcePathOrUrl)
        let trimmedDisplay = displayName?.trimmingCharacters(in: .whitespacesAndNewlines)
        let cleanDisplay = (trimmedDisplay?.isEmpty == false) ? sanitizeFileName(trimmedDisplay) : nil
        if let cleanDisplay, cleanDisplay != "File" {
            if !(cleanDisplay as NSString).pathExtension.isEmpty { return cleanDisplay }
            let sourceExt = sourceLeaf.map { ($0 as NSString).pathExtension }.flatMap { $0.isEmpty ? nil : $0 }
            if let ext = sourceExt ?? extensionForMime(mediaType) {
                return "\(cleanDisplay).\(ext)"
            }
            return cleanDisplay
        }
        if let sourceLeaf { return sanitizeFileName(sourceLeaf, mediaType: mediaType) }
        return sanitizeFileName(displayName, mediaType: mediaType)
    }

    private static func extractSourceLeaf(from source: String?) -> String? {
        guard let trimmed = source?.trimmingCharacters(in: .whitespacesAndNewlines),
              !trimmed.isEmpty,
              !trimmed.lowercased().hasPrefix("data:") else { return nil }

        // Backend routes carry the real host file path in `?path=...`
        // (`/api/files-abs-binary?path=…`, `/api/herdr/sent?pane=…&path=…`).
        let candidate: String
        if let comps = URLComponents(string: trimmed),
           let pathParam = comps.queryItems?.first(where: { $0.name == "path" })?.value,
           !pathParam.isEmpty {
            candidate = pathParam
        } else if let comps = URLComponents(string: trimmed), !comps.path.isEmpty {
            candidate = comps.path
        } else {
            let noFragment = trimmed.split(separator: "#", maxSplits: 1).first.map(String.init) ?? trimmed
            candidate = noFragment.split(separator: "?", maxSplits: 1).first.map(String.init) ?? noFragment
        }

        var trimmedPath = candidate
        while trimmedPath.hasSuffix("/") || trimmedPath.hasSuffix("\\") { trimmedPath.removeLast() }
        guard let leaf = trimmedPath.split(whereSeparator: { $0 == "/" || $0 == "\\" }).last.map(String.init),
              !leaf.isEmpty,
              !leaf.allSatisfy({ $0 == "." }) else { return nil }
        return leaf
    }

    /// Writes `data` into a fresh temporary directory under `fileName` so iOS's
    /// document exporter preserves the exact filename and inferred UTType.
    static func stageCopy(
        data: Data,
        fileName: String,
        root: URL = FileManager.default.temporaryDirectory
    ) throws -> (directory: URL, file: URL) {
        let dir = root
            .appendingPathComponent("attachment-save", isDirectory: true)
            .appendingPathComponent(UUID().uuidString, isDirectory: true)
        try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        let safeName = sanitizeFileName(fileName)
        let file = dir.appendingPathComponent(safeName)
        do {
            try data.write(to: file, options: .atomic)
        } catch {
            try? FileManager.default.removeItem(at: dir)
            throw error
        }
        return (dir, file)
    }

    static func cleanup(directory: URL) {
        try? FileManager.default.removeItem(at: directory)
    }

    /// Reuses Alma's existing safe download pipeline (HerdrSent.fetch over the
    /// encrypted/direct backend, data: URLs, or AlmaAPI.imageData).
    @MainActor
    static func fetchData(route: String, app: AppModel?, computer: String?) async throws -> Data {
        if route.hasPrefix("/") {
            guard let backend = app?.backend(on: computer) else {
                throw APIError(status: 0, message: String(localized: "Not connected to your computer."))
            }
            return try await HerdrSent.fetch(backend, route: route)
        }
        if let path = AlmaAPI.backendImagePath(for: route) {
            guard let backend = app?.backend(on: computer) else {
                throw APIError(status: 0, message: String(localized: "Not connected to your computer."))
            }
            return try await HerdrSent.fetch(backend, route: path)
        }
        if route.hasPrefix("data:") {
            guard let comma = route.firstIndex(of: ","),
                  let data = Data(base64Encoded: String(route[route.index(after: comma)...])) else {
                throw APIError(status: 0, message: "Bad data URL")
            }
            return data
        }
        if let api = app?.api(on: computer) {
            return try await api.imageData(url: route)
        }
        if let url = URL(string: route),
           let scheme = url.scheme?.lowercased(),
           scheme == "http" || scheme == "https" {
            let (data, response) = try await URLSession.shared.data(from: url)
            if let http = response as? HTTPURLResponse, !(200..<300).contains(http.statusCode) {
                throw APIError(status: http.statusCode, message: "HTTP \(http.statusCode)")
            }
            return data
        }
        throw APIError(status: 0, message: String(localized: "Not connected to your computer."))
    }

    /// User-facing error string (never called for CancellationError).
    static func errorMessage(for error: Error) -> String {
        if let api = error as? APIError {
            let trimmed = api.message.trimmingCharacters(in: .whitespacesAndNewlines)
            if !trimmed.isEmpty { return trimmed }
        }
        let desc = error.localizedDescription.trimmingCharacters(in: .whitespacesAndNewlines)
        return desc.isEmpty ? String(localized: "Couldn't save") : desc
    }
}

/// Presents iOS's native "Save to Files" exporter (`UIDocumentPickerViewController`)
/// over the topmost controller so cards inside LazyVStack, List, Form, and sheets
/// all export reliably without SwiftUI `.fileExporter` row-hosting pitfalls.
@MainActor
enum DocumentExporter {
    typealias Handler = @MainActor (URL) async throws -> AttachmentExportOutcome

    private static var activeSessions: Set<Session> = []

    static func export(_ fileURL: URL) async throws -> AttachmentExportOutcome {
        // Let a dismissing context menu or transient sheet finish tearing down
        // before presenting the picker so `present(_:animated:)` is not dropped.
        var presenter = TopPresenter.top()
        for _ in 0..<10 {
            if let top = presenter, top.presentedViewController?.isBeingDismissed != true, !top.isBeingDismissed {
                break
            }
            try await Task.sleep(for: .milliseconds(50))
            presenter = TopPresenter.top()
        }
        guard let top = presenter else {
            throw APIError(status: 0, message: String(localized: "Couldn't save"))
        }

        return await withCheckedContinuation { continuation in
            let picker = UIDocumentPickerViewController(forExporting: [fileURL], asCopy: true)
            let session = Session { outcome in
                continuation.resume(returning: outcome)
            }
            session.onFinish = { [weak session] in
                if let session { activeSessions.remove(session) }
            }
            activeSessions.insert(session)
            picker.delegate = session
            picker.presentationController?.delegate = session
            top.present(picker, animated: true)
        }
    }

    @MainActor
    private final class Session: NSObject, UIDocumentPickerDelegate, UIAdaptivePresentationControllerDelegate {
        private var completion: ((AttachmentExportOutcome) -> Void)?
        var onFinish: (() -> Void)?

        init(completion: @escaping (AttachmentExportOutcome) -> Void) {
            self.completion = completion
        }

        private func finish(_ outcome: AttachmentExportOutcome) {
            guard let completion else { return }
            self.completion = nil
            let cleanup = onFinish
            onFinish = nil
            cleanup?()
            completion(outcome)
        }

        func documentPicker(_ controller: UIDocumentPickerViewController, didPickDocumentsAt urls: [URL]) {
            finish(.saved(urls))
        }

        func documentPickerWasCancelled(_ controller: UIDocumentPickerViewController) {
            finish(.cancelled)
        }

        func presentationControllerDidDismiss(_ presentationController: UIPresentationController) {
            finish(.cancelled)
        }
    }
}

/// Shared save coordinator owned by each attachment card.
@MainActor
@Observable
final class AttachmentSaver {
    private(set) var saving = false
    private(set) var saved = false
    var error: String?

    @ObservationIgnored private var saveTask: Task<Void, Never>?
    @ObservationIgnored private var savedResetTask: Task<Void, Never>?
    @ObservationIgnored private let exporter: DocumentExporter.Handler
    @ObservationIgnored private let stagingRoot: URL
    @ObservationIgnored private let savedBadgeDuration: Duration
    @ObservationIgnored private let onSuccessHaptic: @MainActor () -> Void
    @ObservationIgnored private let onErrorHaptic: @MainActor () -> Void

    init(
        exporter: @escaping DocumentExporter.Handler = DocumentExporter.export,
        stagingRoot: URL = FileManager.default.temporaryDirectory,
        savedBadgeDuration: Duration = .seconds(2),
        onSuccessHaptic: @escaping @MainActor () -> Void = { Haptics.notify(.success) },
        onErrorHaptic: @escaping @MainActor () -> Void = { Haptics.notify(.error) }
    ) {
        self.exporter = exporter
        self.stagingRoot = stagingRoot
        self.savedBadgeDuration = savedBadgeDuration
        self.onSuccessHaptic = onSuccessHaptic
        self.onErrorHaptic = onErrorHaptic
    }

    var statusText: String? {
        if saving { return String(localized: "Saving…") }
        if saved { return String(localized: "Saved") }
        return nil
    }

    func save(
        fileName: String,
        sourcePathOrUrl: String? = nil,
        mediaType: String? = nil,
        fetch: @escaping @MainActor () async throws -> Data
    ) {
        guard !saving else { return }
        saveTask?.cancel()
        saveTask = Task { [weak self] in
            guard let self else { return }
            await self.runSave(
                fileName: fileName,
                sourcePathOrUrl: sourcePathOrUrl,
                mediaType: mediaType,
                fetch: fetch
            )
        }
    }

    func runSave(
        fileName: String,
        sourcePathOrUrl: String? = nil,
        mediaType: String? = nil,
        fetch: @escaping @MainActor () async throws -> Data
    ) async {
        guard !saving else { return }
        saving = true
        saved = false
        error = nil
        savedResetTask?.cancel()
        savedResetTask = nil
        defer { saving = false }

        let resolvedName = AttachmentSave.suggestedFileName(
            displayName: fileName,
            sourcePathOrUrl: sourcePathOrUrl,
            mediaType: mediaType
        )
        let root = stagingRoot

        do {
            let data = try await fetch()
            try Task.checkCancellation()
            let staged = try await Task.detached(priority: .userInitiated) {
                try AttachmentSave.stageCopy(data: data, fileName: resolvedName, root: root)
            }.value
            defer { AttachmentSave.cleanup(directory: staged.directory) }
            try Task.checkCancellation()

            let outcome = try await exporter(staged.file)
            switch outcome {
            case .saved:
                onSuccessHaptic()
                saved = true
                let duration = savedBadgeDuration
                savedResetTask = Task { [weak self] in
                    try? await Task.sleep(for: duration)
                    guard !Task.isCancelled else { return }
                    self?.saved = false
                }
            case .cancelled:
                break
            }
        } catch is CancellationError {
            // Quietly ignored; staging directory already cleaned by defer.
        } catch {
            onErrorHaptic()
            self.error = AttachmentSave.errorMessage(for: error)
        }
    }

    func cancel() {
        saveTask?.cancel()
        saveTask = nil
        savedResetTask?.cancel()
        savedResetTask = nil
        saving = false
    }
}

/// Shared Deferred context menu + save-error alert for attachment cards.
struct AttachmentSaveMenuModifier: ViewModifier {
    let saver: AttachmentSaver
    let disabled: Bool
    let onSave: () -> Void

    func body(content: Content) -> some View {
        content
            .contextMenu {
                Deferred {
                    Button {
                        onSave()
                    } label: {
                        Label("Save to Files", systemImage: AttachmentSave.actionSymbol)
                    }
                    .disabled(disabled)
                }
            }
            .alert(
                "Couldn't save",
                isPresented: Binding(
                    get: { saver.error != nil },
                    set: { if !$0 { saver.error = nil } }
                )
            ) {
                Button("OK", role: .cancel) {}
            } message: {
                Text(saver.error ?? "")
            }
    }
}

extension View {
    func attachmentSaveMenu(
        saver: AttachmentSaver,
        disabled: Bool,
        onSave: @escaping () -> Void
    ) -> some View {
        modifier(AttachmentSaveMenuModifier(saver: saver, disabled: disabled, onSave: onSave))
    }
}
