// The computer's built-in OAuth 2.1 + Streamable HTTP MCP Gateway:
// enable it remotely from a phone, copy the Connector URL into mobile
// Gemini (gemini.google.com/customize/connectors), rotate or copy the
// Access Key, review recent allow/deny audit events, and revoke sessions
// (GET/POST /api/mcp-gateway/*). Android's twin is settings/McpGatewaySettings.kt.

import SwiftUI

struct MCPGatewayAuditEvent: Equatable, Sendable, Identifiable {
    let timestamp: String
    let event: String
    let decision: String
    let detail: String

    var id: String { "\(timestamp)|\(event)|\(detail)" }
    var allowed: Bool { decision == "allow" }

    init?(_ j: JSONValue) {
        guard let ts = j["ts"]?.string, !ts.isEmpty else { return nil }
        timestamp = ts
        event = j["event"]?.string ?? ""
        decision = j["decision"]?.string ?? ""
        detail = j["detail"]?.string ?? ""
    }
}

struct MCPGatewayStatus: Equatable, Sendable {
    var enabled: Bool
    var publicBaseURL: String
    var connectorURL: String
    var connectorName: String
    var hasAccessKey: Bool
    var accessKeyPrefix: String
    var oauthClientCount: Int
    var oauthTokenCount: Int
    var toolCount: Int
    var generatedAccessKey: String
    var accessKey: String
    var recentEvents: [MCPGatewayAuditEvent]

    init(_ j: JSONValue?) {
        enabled = j?["enabled"]?.bool ?? false
        publicBaseURL = j?["publicBaseUrl"]?.string ?? ""
        connectorURL = j?["connectorUrl"]?.string ?? ""
        connectorName = Self.cleanConnectorName(j?["connectorName"]?.string ?? "")
        hasAccessKey = j?["hasAccessKey"]?.bool ?? false
        accessKeyPrefix = j?["accessKeyPrefix"]?.string ?? ""
        oauthClientCount = Int(j?["oauthClientCount"]?.number ?? 0)
        oauthTokenCount = Int(j?["oauthTokenCount"]?.number ?? 0)
        toolCount = Int(j?["toolCount"]?.number ?? 0)
        if toolCount == 0 { toolCount = 12 }
        generatedAccessKey = j?["generatedAccessKey"]?.string ?? ""
        accessKey = j?["accessKey"]?.string ?? ""
        recentEvents = (j?["recentEvents"]?.array ?? []).compactMap(MCPGatewayAuditEvent.init)
    }

    static func cleanConnectorName(_ raw: String) -> String {
        var s = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        while s.hasPrefix("@") { s.removeFirst() }
        s = s.trimmingCharacters(in: .whitespacesAndNewlines)
        return s.isEmpty ? "Alma" : s
    }

    /// Normalizes a public origin typed by the user (adds https:// when missing,
    /// strips trailing slashes and a trailing /mcp path).
    static func normalizeBaseURL(_ raw: String) -> String {
        var s = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        if s.isEmpty { return "" }
        let lower = s.lowercased()
        if !lower.hasPrefix("http://") && !lower.hasPrefix("https://") {
            if lower.hasPrefix("localhost") || lower.hasPrefix("127.0.0.1") || lower.hasPrefix("[::1]") {
                s = "http://" + s
            } else {
                s = "https://" + s
            }
        }
        while s.hasSuffix("/") { s.removeLast() }
        if s.lowercased().hasSuffix("/mcp") {
            s = String(s.dropLast(4))
            while s.hasSuffix("/") { s.removeLast() }
        }
        return s
    }

    /// Live preview of the Connector URL for the current publicBaseURL draft.
    func previewConnectorURL(publicBaseDraft: String? = nil) -> String {
        let raw = publicBaseDraft ?? publicBaseURL
        let base = Self.normalizeBaseURL(raw)
        if !base.isEmpty { return base + "/mcp" }
        return connectorURL
    }

    /// The key shown in the copy box, if one was just generated or rotated.
    var revealedKey: String {
        !accessKey.isEmpty ? accessKey : generatedAccessKey
    }
}

extension AlmaAPI {
    func mcpGatewayStatus() async throws -> MCPGatewayStatus {
        MCPGatewayStatus(try check(await backend.get("/api/mcp-gateway/status")).json)
    }

    func updateMCPGateway(_ patch: [String: JSONValue]) async throws -> MCPGatewayStatus {
        MCPGatewayStatus(try check(await backend.post("/api/mcp-gateway/config", json: .object(patch))).json)
    }

    func rotateMCPGatewayKey() async throws -> MCPGatewayStatus {
        MCPGatewayStatus(try check(await backend.post("/api/mcp-gateway/rotate-key", json: .object([:]))).json)
    }

    func revokeMCPGatewayTokens() async throws -> MCPGatewayStatus {
        MCPGatewayStatus(try check(await backend.post("/api/mcp-gateway/revoke-tokens", json: .object([:]))).json)
    }
}

struct MCPGatewaySettings: View {
    @AppEnvironment private var app
    @State private var status: MCPGatewayStatus?
    @State private var loading = true
    @State private var busy = false
    @State private var problem: String?
    @State private var domainDraft = ""
    @State private var nameDraft = ""
    @State private var copiedLabel = ""

    private var previewURL: String {
        status?.previewConnectorURL(publicBaseDraft: domainDraft) ?? ""
    }

    var body: some View {
        List {
            if let status {
                Section {
                    Toggle(isOn: Binding(
                        get: { status.enabled },
                        set: { on in patch(["enabled": .bool(on)]) }
                    )) {
                        VStack(alignment: .leading, spacing: 2) {
                            Text("Alma MCP Gateway")
                            Text(status.enabled
                                ? String(localized: "Enabled · \(status.toolCount) tools")
                                : String(localized: "Disabled"))
                                .font(.footnote)
                                .foregroundStyle(Theme.Text.secondary)
                        }
                    }
                    .toggleStyle(.almaSwitch)
                    .disabled(busy)
                    .accessibilityIdentifier("mcpGateway.enabled")
                } footer: {
                    Text("Expose Herdr CLI workspaces, threads, and boards over Streamable HTTP /mcp (OAuth 2.1 PKCE + Bearer).")
                }

                if status.enabled {
                    Section("Connector") {
                        TextField("https://mcp.example.com", text: $domainDraft, prompt: Text("Public HTTPS Domain"))
                            .textInputAutocapitalization(.never)
                            .autocorrectionDisabled()
                            .keyboardType(.URL)
                            .accessibilityIdentifier("mcpGateway.domain")
                        TextField("Alma", text: $nameDraft, prompt: Text("Connector @Name"))
                            .textInputAutocapitalization(.never)
                            .autocorrectionDisabled()
                            .accessibilityIdentifier("mcpGateway.name")
                        if previewURL != status.connectorURL || domainDraft != status.publicBaseURL || MCPGatewayStatus.cleanConnectorName(nameDraft) != status.connectorName {
                            Button("Save") { saveConfig() }
                                .disabled(busy)
                        }
                        if !previewURL.isEmpty {
                            HStack {
                                VStack(alignment: .leading, spacing: 2) {
                                    Text("Connector URL").font(.caption).foregroundStyle(Theme.Text.secondary)
                                    Text(verbatim: previewURL).font(.footnote.monospaced()).lineLimit(2)
                                }
                                Spacer()
                                Button(copiedLabel == "url" ? "Copied" : "Copy URL") {
                                    copy(previewURL, label: "url")
                                }
                                .font(.footnote.weight(.semibold))
                            }
                        }
                    }

                    Section("Access Key") {
                        if let shown = status.revealedKey.nonEmpty {
                            VStack(alignment: .leading, spacing: 6) {
                                Text(verbatim: shown).font(.footnote.monospaced()).textSelection(.enabled)
                                Button(copiedLabel == "key" ? "Copied" : "Copy Key") { copy(shown, label: "key") }
                                    .font(.footnote.weight(.semibold))
                            }
                        } else if status.hasAccessKey {
                            Text(verbatim: status.accessKeyPrefix + "…")
                                .font(.footnote.monospaced())
                                .foregroundStyle(Theme.Text.secondary)
                        } else {
                            Text("Key: not generated").foregroundStyle(Theme.Text.secondary)
                        }
                        Button("Rotate Key") { rotateKey() }
                            .disabled(busy)
                        Button("Revoke Sessions (\(status.oauthTokenCount))", role: .destructive) {
                            revokeTokens()
                        }
                        .disabled(busy || status.oauthTokenCount == 0)
                    }

                    Section {
                        Text("Add Connector URL in gemini.google.com/customize/connectors (or Muse) to drive Herdr CLI directly via @\(MCPGatewayStatus.cleanConnectorName(nameDraft.isEmpty ? status.connectorName : nameDraft)).")
                            .font(.footnote)
                            .foregroundStyle(Theme.Text.secondary)
                    }

                    if !status.recentEvents.isEmpty {
                        Section("Recent Activity") {
                            ForEach(status.recentEvents.prefix(12)) { ev in
                                VStack(alignment: .leading, spacing: 2) {
                                    HStack {
                                        Text(ev.event).font(.footnote.weight(.medium))
                                        Spacer()
                                        Text(ev.allowed ? String(localized: "Allowed") : String(localized: "Denied"))
                                            .font(.caption)
                                            .foregroundStyle(ev.allowed ? Theme.Text.secondary : Theme.Text.destructive)
                                    }
                                    if !ev.detail.isEmpty {
                                        Text(verbatim: ev.detail).font(.caption.monospaced()).foregroundStyle(Theme.Text.secondary)
                                    }
                                }
                            }
                        }
                    }
                }
            } else if loading {
                HStack(spacing: SettingsGrid.inlineGapX) {
                    ProgressView().controlSize(.small)
                    Text("Loading…").foregroundStyle(Theme.Text.secondary)
                }
            } else if let problem {
                Text(problem).foregroundStyle(Theme.Text.destructive)
                Button("Try again") { Task { await load() } }
            }

            if let problem, status != nil {
                Text(problem).font(.footnote).foregroundStyle(Theme.Text.destructive)
            }
        }
        .navigationTitle("MCP Gateway")
        .navigationBarTitleDisplayMode(.inline)
        .task { await load() }
        .refreshable { await load() }
    }

    private func load() async {
        guard let api = app.api else { loading = false; return }
        loading = status == nil
        do {
            let st = try await api.mcpGatewayStatus()
            status = st
            domainDraft = st.publicBaseURL
            nameDraft = st.connectorName
            problem = nil
        } catch {
            problem = error.localizedDescription
        }
        loading = false
    }

    private func patch(_ body: [String: JSONValue]) {
        guard let api = app.api, !busy else { return }
        busy = true
        Task {
            defer { busy = false }
            do {
                let st = try await api.updateMCPGateway(body)
                status = st
                domainDraft = st.publicBaseURL
                nameDraft = st.connectorName
                copiedLabel = ""
                problem = nil
            } catch {
                problem = error.localizedDescription
            }
        }
    }

    private func saveConfig() {
        patch([
            "publicBaseUrl": .string(domainDraft),
            "connectorName": .string(nameDraft),
        ])
    }

    private func rotateKey() {
        Haptics.selection()
        guard let api = app.api, !busy else { return }
        busy = true
        Task {
            defer { busy = false }
            do {
                let st = try await api.rotateMCPGatewayKey()
                status = st
                copiedLabel = ""
                problem = nil
            } catch {
                problem = error.localizedDescription
            }
        }
    }

    private func revokeTokens() {
        Haptics.selection()
        guard let api = app.api, !busy else { return }
        busy = true
        Task {
            defer { busy = false }
            do {
                status = try await api.revokeMCPGatewayTokens()
                problem = nil
            } catch {
                problem = error.localizedDescription
            }
        }
    }

    private func copy(_ value: String, label: String) {
        UIPasteboard.general.string = value
        Haptics.selection()
        copiedLabel = label
    }
}

private extension String {
    var nonEmpty: String? { isEmpty ? nil : self }
}
