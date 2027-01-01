// The files and pages a reply hands over (metadata.endResources): what an
// agent sends with `alma send file` into a chat (POST
// /api/threads/:id/send-document), and a turn's deliverables. The desktop
// shows them as cards at the bottom of the message
// (src/components/ChatMessageEndResources.tsx); the phone showed nothing,
// so a reply that was only files came through as an empty row.

import SwiftUI

struct EndResource: Identifiable, Equatable, Sendable {
    enum Kind: Equatable, Sendable { case file, website }
    let kind: Kind
    /// The file's absolute path on the Mac, or the page's URL.
    let target: String
    let title: String?
    let detail: String?

    var id: String { target }

    init?(_ json: JSONValue) {
        func text(_ key: String) -> String? {
            guard let s = json[key]?.string?.trimmingCharacters(in: .whitespacesAndNewlines), !s.isEmpty else { return nil }
            return s
        }
        switch json["type"]?.string {
        case "file":
            guard let path = text("path"), HerdrSent.isAbsolute(path) else { return nil }
            kind = .file
            target = path
        case "website":
            guard let t = text("target") else { return nil }
            kind = .website
            target = t
        default:
            return nil
        }
        title = text("title")
        detail = text("description")
    }

    /// What the card is called: the given title, or the file's name.
    var name: String { title ?? (kind == .file ? HerdrSent.name(target) : target) }

    var isImage: Bool { kind == .file && FileKind.isImage(HerdrSent.name(target)) }
    var isVideo: Bool { kind == .file && ChatFilePart.isVideoName(HerdrSent.name(target)) }

    /// The Mac route that serves the file (`/api/files-abs-binary`, as the
    /// desktop's own previews read files on disk).
    var route: String? { kind == .file ? AlmaAPI.backendImagePath(for: target) : nil }

    /// A page the phone can open itself; a dev server on the Mac it can't.
    var webURL: URL? {
        guard kind == .website, let u = URL(string: target), let scheme = u.scheme?.lowercased(),
              scheme == "http" || scheme == "https", let host = u.host?.lowercased(),
              host != "localhost", host != "127.0.0.1", host != "0.0.0.0" else { return nil }
        return u
    }
}

/// Under a reply, what it hands over, each as what it is: pictures and
/// videos, other files as their own first page (ReplySheets.swift), and
/// pages of the web as lines under their site's icon.
struct EndResourceCards: View {
    let resources: [EndResource]

    var body: some View {
        // A dev server's page is the Mac's own: nothing the phone can open.
        let shown = resources.filter { $0.route != nil || $0.webURL != nil }
        if !shown.isEmpty {
            VStack(alignment: .leading, spacing: 8) {
                ForEach(ReplyRow.runs(shown) { !$0.isImage && !$0.isVideo }) { run in
                    if run.rows {
                        let files = run.items.compactMap(Self.file), pages = run.items.filter { $0.webURL != nil }
                        if !files.isEmpty { ReplyFiles(files: files) }
                        if !pages.isEmpty { ReplyRows(pages) { page($0) } }
                    } else if let r = run.items.first {
                        VStack(alignment: .leading, spacing: 5) {
                            if r.isVideo {
                                ChatVideoCard(url: r.target, name: HerdrSent.name(r.target), place: r.target)
                            } else {
                                RemoteImage(url: r.target)
                            }
                            SentCaption(r.detail)
                        }
                    }
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        }
    }

    static func file(_ r: EndResource) -> ReplyFile? {
        guard r.kind == .file, let route = r.route else { return nil }
        return ReplyFile(name: HerdrSent.name(r.target), route: route, path: r.target, title: r.title, caption: r.detail ?? "")
    }

    @ViewBuilder
    private func page(_ r: EndResource) -> some View {
        if let url = r.webURL {
            Link(destination: url) {
                // Its address only when it has a name of its own.
                ReplyRowLabel(title: r.title ?? Self.address(url), place: r.title == nil ? "" : url.host() ?? "",
                              caption: r.detail ?? "", end: .out) {
                    SiteMark(host: WebLinks.host(of: url) ?? "")
                }
            }
            .buttonStyle(ReplyRowStyle())
        }
    }

    /// "alma.now/docs": a page's address without the scheme.
    static func address(_ url: URL) -> String {
        let s = url.absoluteString.replacing(/^https?:\/\//.ignoresCase(), with: "")
        return s.hasSuffix("/") ? String(s.dropLast()) : s
    }
}

/// The site's own icon, a globe until it is here or when it has none.
struct SiteMark: View {
    let host: String
    @State private var icon: UIImage?
    @ScaledMetric(relativeTo: .subheadline) private var side = 14.0

    var body: some View {
        let icon = icon ?? Favicons.shared.mark(for: host)
        ZStack {
            if let icon {
                Image(uiImage: icon).resizable().scaledToFit().frame(width: side, height: side)
                    .clipShape(RoundedRectangle(cornerRadius: 3, style: .continuous))
            } else {
                ReplySymbol("globe")
            }
        }
        .task(id: host) {
            guard icon == nil, !host.isEmpty else { return }
            _ = await Favicons.shared.glyph(for: host)
            self.icon = Favicons.shared.mark(for: host)
        }
        .accessibilityHidden(true)
    }
}
