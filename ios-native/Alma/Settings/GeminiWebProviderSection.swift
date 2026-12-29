// Gemini Web provider settings: bridge transport, Magpie browser profile,
// Google account (/u/<n>), @Connector mention, MCP auto-approve, session reset.

import SwiftUI

struct GeminiWebBrowserInfo: Sendable, Equatable {
    let id: String
    let label: String
}

struct GeminiWebStatus: Sendable, Equatable {
    var transport: String = "auto"
    var autoMention: String = ""
    var autoApproveMcp: Bool = false
    var magpieBrowserId: String = ""
    var accountIndex: String = ""
    var chromeConnected: Bool = false
    var chromeBrowser: String = ""
    var magpieConnected: Bool = false
    var magpieBrowsers: [GeminiWebBrowserInfo] = []
    var connected: Bool = false
    var sessionCount: Int = 0

    init() {}

    init?(_ j: JSONValue) {
        guard j["transport"] != nil || j["connected"] != nil else { return nil }
        transport = j["transport"]?.string ?? "auto"
        autoMention = j["autoMention"]?.string ?? ""
        autoApproveMcp = j["autoApproveMcp"]?.bool ?? false
        magpieBrowserId = j["magpieBrowserId"]?.string ?? ""
        accountIndex = j["accountIndex"]?.string ?? ""
        chromeConnected = j["chromeRelay"]?["connected"]?.bool ?? false
        chromeBrowser = j["chromeRelay"]?["browser"]?.string ?? ""
        magpieConnected = j["magpieBrowser"]?["connected"]?.bool ?? false
        magpieBrowsers = (j["magpieBrowser"]?["browsers"]?.array ?? []).compactMap { b in
            guard let id = b["id"]?.string, !id.isEmpty else { return nil }
            return GeminiWebBrowserInfo(id: id, label: b["label"]?.string ?? id)
        }
        connected = j["connected"]?.bool ?? false
        sessionCount = j["sessionCount"]?.int ?? 0
    }
}

extension AlmaAPI {
    func geminiWebStatus() async throws -> GeminiWebStatus? {
        let j = try check(await backend.get("/api/gemini-web/status")).json
        return j.flatMap(GeminiWebStatus.init)
    }

    func updateGeminiWebConfig(_ patch: [String: JSONValue]) async throws {
        _ = try check(await backend.post("/api/gemini-web/config", json: .object(patch)))
    }

    func resetGeminiWebSessions() async throws {
        _ = try check(await backend.post("/api/gemini-web/reset-session", json: .object(["all": .bool(true)])))
    }
}

struct GeminiWebProviderSection: View {
    @AppEnvironment private var app
    @State private var status: GeminiWebStatus?
    @State private var mention = ""
    @State private var note: String?
    @State private var failure: String?
    @State private var busy = false

    private let transports: [(String, String)] = [
        ("auto", "Auto"),
        ("chrome-relay", "Chrome Extension"),
        ("magpie-browser", "Magpie Browser"),
    ]

    var body: some View {
        Group {
            Section("Gemini Web bridge") {
                HStack {
                    Text("Browser Extension")
                    Spacer()
                    Text(status?.chromeConnected == true ? (status?.chromeBrowser.isEmpty == false ? "Connected (\(status?.chromeBrowser ?? ""))" : "Connected") : "Not connected")
                        .foregroundStyle(.secondary)
                }
                HStack {
                    Text("Magpie Browser")
                    Spacer()
                    Text(status?.magpieConnected == true ? "Connected" : "Not connected")
                        .foregroundStyle(.secondary)
                }
                Picker("Browser transport", selection: Binding(get: { status?.transport ?? "auto" }, set: { save(["transport": .string($0)]) })) {
                    ForEach(transports, id: \.0) { Text($0.1).tag($0.0) }
                }
                HStack {
                    Picker("Browser Profile", selection: Binding(get: { status?.magpieBrowserId ?? "" }, set: { save(["magpieBrowserId": .string($0)]) })) {
                        Text("Default (*)").tag("")
                        ForEach(status?.magpieBrowsers ?? [], id: \.id) { b in
                            Text(b.label).tag(b.id)
                        }
                    }
                    if busy { ProgressView() }
                }
                Button("Refresh profiles") { Task { await load() } }
                Picker("Google Account (/u/)", selection: Binding(get: { status?.accountIndex ?? "" }, set: { save(["accountIndex": .string($0)]) })) {
                    Text("Default").tag("")
                    Text("/u/0").tag("0")
                    Text("/u/1").tag("1")
                    Text("/u/2").tag("2")
                }
            }
            Section("Connector & MCP") {
                HStack {
                    TextField("Auto-attach @Connector", text: $mention)
                        .autocorrectionDisabled()
                        .textInputAutocapitalization(.never)
                    Button("Save") {
                        save(["autoMention": .string(mention.trimmingCharacters(in: .whitespacesAndNewlines))])
                    }
                    .disabled(busy)
                }
                Button("Clear") {
                    mention = ""
                    save(["autoMention": .string("")])
                }
                .disabled(busy)
                Toggle("Auto-approve MCP tool calls", isOn: Binding(get: { status?.autoApproveMcp ?? false }, set: { save(["autoApproveMcp": .bool($0)]) }))
                    .toggleStyle(.almaSwitch)
            }
            Section {
                Button("Reset browser sessions") {
                    Task { await resetSessions() }
                }
                .disabled(busy || !app.status.isOnline)
            }
            if let note {
                Section { Text(note).foregroundStyle(.secondary) }
            }
            if let failure {
                Section { Text(failure).foregroundStyle(Theme.Text.destructive) }
            }
        }
        .task { await load() }
    }

    private func load() async {
        guard let api = app.api else { return }
        do {
            let st = try await api.geminiWebStatus()
            status = st
            mention = st?.autoMention ?? ""
            failure = nil
        } catch {
            failure = error.localizedDescription
        }
    }

    private func save(_ patch: [String: JSONValue]) {
        guard let api = app.api else { return }
        busy = true
        Task {
            do {
                try await api.updateGeminiWebConfig(patch)
                failure = nil
                note = String(localized: "Saved")
            } catch {
                failure = error.localizedDescription
            }
            busy = false
            await load()
        }
    }

    private func resetSessions() async {
        guard let api = app.api else { return }
        busy = true
        do {
            try await api.resetGeminiWebSessions()
            note = String(localized: "Browser sessions reset")
            failure = nil
        } catch {
            failure = error.localizedDescription
        }
        busy = false
        await load()
    }
}
