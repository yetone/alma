// Gemini Web provider settings on Android: bridge transport, Magpie browser
// profile, Google account (/u/<n>), @Connector mention, MCP auto-approve and
// browser session reset. Talks to /api/gemini-web/* on the computer.

package me.yetone.alma.settings

import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import kotlinx.coroutines.launch
import me.yetone.alma.app.AppModel
import me.yetone.alma.design.*
import me.yetone.alma.networking.AlmaApi
import me.yetone.alma.support.ErrorText
import me.yetone.alma.support.JsonValue

internal data class GeminiWebBrowserInfo(val id: String, val label: String)

internal data class GeminiWebStatus(
    val transport: String = "auto",
    val autoMention: String = "",
    val autoApproveMcp: Boolean = false,
    val magpieBrowserId: String = "",
    val accountIndex: String = "",
    val chromeConnected: Boolean = false,
    val chromeBrowser: String = "",
    val magpieConnected: Boolean = false,
    val magpieBrowsers: List<GeminiWebBrowserInfo> = emptyList(),
    val connected: Boolean = false,
    val sessionCount: Int = 0,
) {
    companion object {
        fun from(j: JsonValue): GeminiWebStatus? {
            if (j["transport"] == null && j["connected"] == null) return null
            return GeminiWebStatus(
                transport = j["transport"]?.string ?: "auto",
                autoMention = j["autoMention"]?.string.orEmpty(),
                autoApproveMcp = j["autoApproveMcp"]?.bool ?: false,
                magpieBrowserId = j["magpieBrowserId"]?.string.orEmpty(),
                accountIndex = j["accountIndex"]?.string.orEmpty(),
                chromeConnected = j["chromeRelay"]?.get("connected")?.bool ?: false,
                chromeBrowser = j["chromeRelay"]?.get("browser")?.string.orEmpty(),
                magpieConnected = j["magpieBrowser"]?.get("connected")?.bool ?: false,
                magpieBrowsers = j["magpieBrowser"]?.get("browsers")?.array.orEmpty().mapNotNull { b ->
                    val id = b["id"]?.string?.takeIf { it.isNotEmpty() } ?: return@mapNotNull null
                    GeminiWebBrowserInfo(id, b["label"]?.string ?: id)
                },
                connected = j["connected"]?.bool ?: false,
                sessionCount = j["sessionCount"]?.int ?: 0,
            )
        }
    }
}

internal suspend fun AlmaApi.geminiWebStatus(): GeminiWebStatus? =
    check(backend.get("/api/gemini-web/status")).json?.let { GeminiWebStatus.from(it) }

internal suspend fun AlmaApi.updateGeminiWebConfig(vararg patch: Pair<String, Any?>) {
    check(backend.post("/api/gemini-web/config", JsonValue.of(*patch)))
}

internal suspend fun AlmaApi.resetGeminiWebSessions() {
    check(backend.post("/api/gemini-web/reset-session", JsonValue.of("all" to true)))
}

@Composable
internal fun GeminiWebProviderSection(app: AppModel) {
    var status by remember { mutableStateOf<GeminiWebStatus?>(null) }
    var mention by remember { mutableStateOf("") }
    var busy by remember { mutableStateOf(false) }
    var note by remember { mutableStateOf<String?>(null) }
    var failure by remember { mutableStateOf<String?>(null) }
    val scope = rememberCoroutineScope()

    suspend fun load() {
        val api = app.api ?: return
        try {
            val st = api.geminiWebStatus()
            status = st
            mention = st?.autoMention.orEmpty()
            failure = null
        } catch (e: kotlinx.coroutines.CancellationException) {
            throw e
        } catch (e: Throwable) {
            failure = ErrorText.of(e, "Failed")
        }
    }

    fun save(vararg patch: Pair<String, Any?>) {
        val api = app.api ?: return
        scope.launch {
            busy = true
            try {
                api.updateGeminiWebConfig(*patch)
                note = "Saved"
                failure = null
            } catch (e: kotlinx.coroutines.CancellationException) {
                throw e
            } catch (e: Throwable) {
                failure = ErrorText.of(e, "Failed")
            }
            busy = false
            load()
        }
    }

    LaunchedEffect(Unit) { load() }

    IosSection(header = "Gemini Web bridge") {
        IosRow(separator = true) {
            T("Browser Extension", IosFont.body, Theme.Text.primary, Modifier.weight(1f), maxLines = 1)
            val chromeLabel = if (status?.chromeConnected == true) (if (status?.chromeBrowser?.isNotEmpty() == true) "Connected (${status?.chromeBrowser})" else "Connected") else "Not connected"
            T(chromeLabel, IosFont.body, Sys.secondaryLabel, maxLines = 1)
        }
        IosRow(separator = true) {
            T("Magpie Browser", IosFont.body, Theme.Text.primary, Modifier.weight(1f), maxLines = 1)
            T(if (status?.magpieConnected == true) "Connected" else "Not connected", IosFont.body, Sys.secondaryLabel, maxLines = 1)
        }
        val transport = status?.transport ?: "auto"
        val transportLabel = when (transport) {
            "chrome-relay" -> "Chrome Extension"
            "magpie-browser" -> "Magpie Browser"
            else -> "Auto"
        }
        MenuRow(
            "Browser transport",
            transportLabel,
            listOf(
                MenuItem("Auto", checked = transport == "auto") { save("transport" to "auto") },
                MenuItem("Chrome Extension", checked = transport == "chrome-relay") { save("transport" to "chrome-relay") },
                MenuItem("Magpie Browser", checked = transport == "magpie-browser") { save("transport" to "magpie-browser") },
            ),
        )
        val browserId = status?.magpieBrowserId.orEmpty()
        val browserLabel = status?.magpieBrowsers?.firstOrNull { it.id == browserId }?.label ?: "Default (*)"
        MenuRow(
            "Browser Profile",
            browserLabel,
            listOf(MenuItem("Default (*)", checked = browserId.isEmpty()) { save("magpieBrowserId" to "") }) +
                (status?.magpieBrowsers.orEmpty()).map { b ->
                    MenuItem(b.label, checked = b.id == browserId) { save("magpieBrowserId" to b.id) }
                },
        )
        IosRow(onClick = { if (!busy) scope.launch { load() } }) {
            T("Refresh profiles", IosFont.body, if (busy) Sys.tertiaryLabel else Theme.accent, Modifier.weight(1f), maxLines = 1)
            if (busy) Spinner()
        }
        val account = status?.accountIndex.orEmpty()
        MenuRow(
            "Google Account (/u/)",
            if (account.isEmpty()) "Default" else "/u/$account",
            listOf(
                MenuItem("Default", checked = account.isEmpty()) { save("accountIndex" to "") },
                MenuItem("/u/0", checked = account == "0") { save("accountIndex" to "0") },
                MenuItem("/u/1", checked = account == "1") { save("accountIndex" to "1") },
                MenuItem("/u/2", checked = account == "2") { save("accountIndex" to "2") },
            ),
        )
    }
    IosSection(header = "Connector & MCP") {
        SettingsField(mention, { mention = it }, "Auto-attach @Connector", tag = "geminiWeb.autoMention") {
            save("autoMention" to mention.trim())
        }
        if (mention.trim() != (status?.autoMention.orEmpty())) {
            IosRow(onClick = { if (!busy) save("autoMention" to mention.trim()) }, separator = true) {
                T("Save", IosFont.body, if (busy) Sys.tertiaryLabel else Theme.accent, Modifier.weight(1f), maxLines = 1)
            }
        }
        IosRow(onClick = { if (!busy) { mention = ""; save("autoMention" to "") } }, separator = true) {
            T("Clear", IosFont.body, if (busy) Sys.tertiaryLabel else Theme.accent, Modifier.weight(1f), maxLines = 1)
        }
        IosRow(separator = false, contentPadding = SettingsGrid.controlRowPadding) {
            T("Auto-approve MCP tool calls", IosFont.body, Theme.Text.primary, Modifier.weight(1f), maxLines = 1)
            IosToggle(status?.autoApproveMcp ?: false, { save("autoApproveMcp" to it) })
        }
    }
    IosSection {
        IosRow(
            onClick = {
                if (busy || !app.status.isOnline) return@IosRow
                val api = app.api ?: return@IosRow
                scope.launch {
                    busy = true
                    try {
                        api.resetGeminiWebSessions()
                        note = "Browser sessions reset"
                        failure = null
                    } catch (e: kotlinx.coroutines.CancellationException) {
                        throw e
                    } catch (e: Throwable) {
                        failure = ErrorText.of(e, "Failed")
                    }
                    busy = false
                    load()
                }
            },
            separator = false,
        ) {
            T("Reset browser sessions", IosFont.body, if (busy || !app.status.isOnline) Sys.tertiaryLabel else Theme.accent, Modifier.weight(1f), maxLines = 1)
        }
    }
    note?.let { IosSection { IosRow(separator = false) { T(it, IosFont.footnote, Sys.secondaryLabel) } } }
    failure?.let { IosSection { IosRow(separator = false) { T(it, IosFont.body, Theme.Text.destructive) } } }
}
