// The computer's built-in OAuth 2.1 + Streamable HTTP MCP Gateway:
// enable it remotely from a phone, copy the Connector URL into mobile
// Gemini (gemini.google.com/customize/connectors), rotate or copy the
// Access Key, review recent allow/deny audit events, and revoke sessions.
// Port of Settings/MCPGatewaySettings.swift.

package me.yetone.alma.settings

import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import androidx.compose.foundation.layout.*
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.launch
import me.yetone.alma.app.AppModel
import me.yetone.alma.design.*
import me.yetone.alma.networking.AlmaApi
import me.yetone.alma.support.ErrorText
import me.yetone.alma.support.Haptics
import me.yetone.alma.support.JsonValue

internal data class McpGatewayAuditEvent(
    val ts: String,
    val event: String,
    val decision: String,
    val detail: String,
) {
    val allowed get() = decision == "allow"

    companion object {
        fun from(j: JsonValue): McpGatewayAuditEvent? {
            val ts = j["ts"]?.string?.takeIf { it.isNotEmpty() } ?: return null
            return McpGatewayAuditEvent(
                ts = ts,
                event = j["event"]?.string.orEmpty(),
                decision = j["decision"]?.string.orEmpty(),
                detail = j["detail"]?.string.orEmpty(),
            )
        }
    }
}

internal data class McpGatewayStatus(
    val enabled: Boolean,
    val publicBaseUrl: String,
    val connectorUrl: String,
    val connectorName: String,
    val hasAccessKey: Boolean,
    val accessKeyPrefix: String,
    val oauthClientCount: Int,
    val oauthTokenCount: Int,
    val toolCount: Int,
    val generatedAccessKey: String,
    val accessKey: String,
    val recentEvents: List<McpGatewayAuditEvent>,
) {
    val revealedKey get() = accessKey.ifEmpty { generatedAccessKey }

    fun previewConnectorUrl(publicBaseDraft: String = publicBaseUrl): String {
        val base = normalizeBaseUrl(publicBaseDraft)
        return if (base.isNotEmpty()) "$base/mcp" else connectorUrl
    }

    companion object {
        fun cleanConnectorName(raw: String): String {
            val s = raw.trim().trimStart('@').trim()
            return s.ifEmpty { "Alma" }
        }

        fun normalizeBaseUrl(raw: String): String {
            var s = raw.trim()
            if (s.isEmpty()) return ""
            val lower = s.lowercase()
            if (!lower.startsWith("http://") && !lower.startsWith("https://")) {
                s = (if (lower.startsWith("localhost") || lower.startsWith("127.0.0.1") || lower.startsWith("[::1]")) "http://" else "https://") + s
            }
            s = s.trimEnd('/')
            if (s.lowercase().endsWith("/mcp")) {
                s = s.dropLast(4).trimEnd('/')
            }
            return s
        }

        fun from(j: JsonValue): McpGatewayStatus {
            val events = j["recentEvents"]?.array.orEmpty().mapNotNull(McpGatewayAuditEvent::from)
            val rawCount = (j["toolCount"]?.double ?: 0.0).toInt()
            return McpGatewayStatus(
                enabled = j["enabled"]?.bool ?: false,
                publicBaseUrl = j["publicBaseUrl"]?.string.orEmpty(),
                connectorUrl = j["connectorUrl"]?.string.orEmpty(),
                connectorName = cleanConnectorName(j["connectorName"]?.string.orEmpty()),
                hasAccessKey = j["hasAccessKey"]?.bool ?: false,
                accessKeyPrefix = j["accessKeyPrefix"]?.string.orEmpty(),
                oauthClientCount = (j["oauthClientCount"]?.double ?: 0.0).toInt(),
                oauthTokenCount = (j["oauthTokenCount"]?.double ?: 0.0).toInt(),
                toolCount = if (rawCount == 0) 12 else rawCount,
                generatedAccessKey = j["generatedAccessKey"]?.string.orEmpty(),
                accessKey = j["accessKey"]?.string.orEmpty(),
                recentEvents = events,
            )
        }
    }
}

internal suspend fun AlmaApi.mcpGatewayStatus(): McpGatewayStatus =
    McpGatewayStatus.from(check(backend.get("/api/mcp-gateway/status")).json!!)

internal suspend fun AlmaApi.updateMcpGateway(patch: Map<String, Any?>): McpGatewayStatus =
    McpGatewayStatus.from(check(backend.post("/api/mcp-gateway/config", JsonValue.wrap(patch))).json!!)

internal suspend fun AlmaApi.rotateMcpGatewayKey(): McpGatewayStatus =
    McpGatewayStatus.from(check(backend.post("/api/mcp-gateway/rotate-key", JsonValue.wrap(emptyMap<String, Any?>()))).json!!)

internal suspend fun AlmaApi.revokeMcpGatewayTokens(): McpGatewayStatus =
    McpGatewayStatus.from(check(backend.post("/api/mcp-gateway/revoke-tokens", JsonValue.wrap(emptyMap<String, Any?>()))).json!!)

@Composable
internal fun McpGatewaySettings(app: AppModel) {
    val context = LocalContext.current
    var status by remember { mutableStateOf<McpGatewayStatus?>(null) }
    var busy by remember { mutableStateOf(false) }
    var failure by remember { mutableStateOf<String?>(null) }
    var domain by remember { mutableStateOf("") }
    var name by remember { mutableStateOf("") }
    var copiedLabel by remember { mutableStateOf("") }

    suspend fun reload() {
        val api = app.api ?: return
        try {
            val st = api.mcpGatewayStatus()
            status = st
            domain = st.publicBaseUrl
            name = st.connectorName
            failure = null
        } catch (e: CancellationException) {
            throw e
        } catch (e: Throwable) {
            failure = ErrorText.of(e, "Failed")
        }
    }

    LaunchedEffect(Unit) { reload() }

    fun run(syncDrafts: Boolean = false, block: suspend (AlmaApi) -> McpGatewayStatus) {
        val api = app.api ?: return
        if (busy) return
        busy = true
        app.scope.launch {
            try {
                val st = block(api)
                status = st
                copiedLabel = ""
                if (syncDrafts || st.generatedAccessKey.isNotEmpty()) {
                    domain = st.publicBaseUrl
                    name = st.connectorName
                }
                failure = null
            } catch (e: CancellationException) {
                throw e
            } catch (e: Throwable) {
                failure = ErrorText.of(e, "Failed")
            } finally {
                busy = false
            }
        }
    }

    fun copy(label: String, value: String) {
        val cm = context.getSystemService(Context.CLIPBOARD_SERVICE) as? ClipboardManager
        cm?.setPrimaryClip(ClipData.newPlainText(label, value))
        Haptics.selection()
        copiedLabel = label
    }

    SettingsPageScaffold("MCP Gateway") {
        val st = status
        if (st != null) {
            IosSection(footer = "Expose Herdr CLI workspaces, threads, and boards over Streamable HTTP /mcp (OAuth 2.1 PKCE + Bearer).") {
                IosRow(separator = false, modifier = Modifier.testTag("mcpGateway.enabled")) {
                    Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                        T("Alma MCP Gateway", IosFont.body, Theme.Text.primary)
                        T(
                            if (st.enabled) "Enabled · ${st.toolCount} tools" else "Disabled",
                            IosFont.footnote, Sys.secondaryLabel,
                        )
                    }
                    IosToggle(checked = st.enabled, onChange = { on -> run(syncDrafts = true) { api -> api.updateMcpGateway(mapOf("enabled" to on)) } }, enabled = !busy)
                }
            }
            if (st.enabled) {
                IosSection(header = "Connector") {
                    SettingsField(domain, { domain = it }, "https://mcp.example.com", url = true, tag = "mcpGateway.domain")
                    SettingsField(name, { name = it }, "Alma", tag = "mcpGateway.name")
                    val dirty = domain != st.publicBaseUrl || McpGatewayStatus.cleanConnectorName(name) != st.connectorName
                    if (dirty) {
                        IosRow(onClick = { run(syncDrafts = true) { api -> api.updateMcpGateway(mapOf("publicBaseUrl" to domain, "connectorName" to name)) } }) {
                            T("Save", IosFont.body, Theme.accent)
                        }
                    }
                    val url = st.previewConnectorUrl(domain)
                    if (url.isNotEmpty()) {
                        IosRow(separator = false) {
                            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                                T("Connector URL", IosFont.footnote, Sys.secondaryLabel)
                                T(url, IosFont.footnote, Theme.Text.primary, maxLines = 2)
                            }
                            BorderedButton(if (copiedLabel == "Connector URL") "Copied" else "Copy URL", tint = Theme.Text.primary, fill = 0.08f) { copy("Connector URL", url) }
                        }
                    }
                }
                IosSection(header = "Access Key") {
                    IosRow(separator = true) {
                        val shown = st.revealedKey
                        when {
                            shown.isNotEmpty() -> {
                                Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                                    T(shown, IosFont.footnote, Theme.Text.primary)
                                    BorderedButton(if (copiedLabel == "Access Key") "Copied" else "Copy Key", tint = Theme.Text.primary, fill = 0.08f) { copy("Access Key", shown) }
                                }
                            }
                            st.hasAccessKey -> T(st.accessKeyPrefix + "…", IosFont.footnote, Sys.secondaryLabel)
                            else -> T("Key: not generated", IosFont.body, Sys.secondaryLabel)
                        }
                    }
                    IosRow(onClick = { Haptics.selection(); run { api -> api.rotateMcpGatewayKey() } }) {
                        T("Rotate Key", IosFont.body, Theme.accent)
                    }
                    IosRow(onClick = { if (st.oauthTokenCount > 0) { Haptics.selection(); run { api -> api.revokeMcpGatewayTokens() } } }, separator = false) {
                        T("Revoke Sessions (${st.oauthTokenCount})", IosFont.body, if (st.oauthTokenCount > 0) Theme.Text.destructive else Sys.secondaryLabel)
                    }
                }
                IosSection {
                    val cleanName = McpGatewayStatus.cleanConnectorName(if (name.isEmpty()) st.connectorName else name)
                    T("Add Connector URL in gemini.google.com/customize/connectors (or Muse) to drive Herdr CLI directly via @$cleanName.", IosFont.footnote, Sys.secondaryLabel)
                }
                if (st.recentEvents.isNotEmpty()) {
                    IosSection(header = "Recent Activity") {
                        st.recentEvents.take(12).forEachIndexed { i, ev ->
                            IosRow(separator = i < st.recentEvents.take(12).lastIndex) {
                                Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                                    T(ev.event, IosFont.footnote, Theme.Text.primary)
                                    if (ev.detail.isNotEmpty()) T(ev.detail, IosFont.caption, Sys.secondaryLabel, maxLines = 1)
                                }
                                T(if (ev.allowed) "Allowed" else "Denied", IosFont.caption, if (ev.allowed) Sys.secondaryLabel else Theme.Text.destructive)
                            }
                        }
                    }
                }
            }
        } else if (failure == null) {
            IosSection { IosRow(separator = false) { Spinner() } }
        }
        failure?.let { f ->
            IosSection {
                IosRow(separator = false) { T(f, IosFont.body, Theme.Text.destructive) }
            }
        }
    }
}
