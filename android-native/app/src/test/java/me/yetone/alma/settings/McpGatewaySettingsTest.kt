package me.yetone.alma.settings

import me.yetone.alma.support.JsonValue
import me.yetone.alma.support.L10n
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import java.io.File

class McpGatewaySettingsTest {
    @Test fun parsesStatusAndAuditEvents() {
        val raw = """
            {
              "enabled": true,
              "publicBaseUrl": "https://mcp.example.com",
              "connectorUrl": "https://mcp.example.com/mcp",
              "connectorName": "@Studio",
              "hasAccessKey": true,
              "accessKeyPrefix": "alma_mcp_ab12",
              "oauthClientCount": 3,
              "oauthTokenCount": 4,
              "toolCount": 12,
              "recentEvents": [
                {"ts":"2026-12-29T04:00:00Z","event":"mcp.auth","decision":"deny","detail":"invalid_bearer"},
                {"ts":"2026-12-29T04:01:00Z","event":"mcp.rpc","decision":"allow","detail":"ping"}
              ]
            }
        """.trimIndent()
        val st = McpGatewayStatus.from(JsonValue.parse(raw)!!)
        assertTrue(st.enabled)
        assertEquals("https://mcp.example.com", st.publicBaseUrl)
        assertEquals("Studio", st.connectorName)
        assertTrue(st.hasAccessKey)
        assertEquals("alma_mcp_ab12", st.accessKeyPrefix)
        assertEquals(3, st.oauthClientCount)
        assertEquals(4, st.oauthTokenCount)
        assertEquals(12, st.toolCount)
        assertEquals(2, st.recentEvents.size)
        assertFalse(st.recentEvents[0].allowed)
        assertTrue(st.recentEvents[1].allowed)
    }

    @Test fun normalizesUrlsAndNames() {
        assertEquals("https://mcp.example.com", McpGatewayStatus.normalizeBaseUrl("mcp.example.com/mcp/"))
        assertEquals("https://mcp.example.com", McpGatewayStatus.normalizeBaseUrl("https://mcp.example.com/"))
        assertEquals("http://127.0.0.1:23001", McpGatewayStatus.normalizeBaseUrl("127.0.0.1:23001"))
        assertEquals("", McpGatewayStatus.normalizeBaseUrl("  "))

        assertEquals("MyMac", McpGatewayStatus.cleanConnectorName("  @MyMac  "))
        assertEquals("Alma", McpGatewayStatus.cleanConnectorName("@"))
        assertEquals("Alma", McpGatewayStatus.cleanConnectorName(""))

        val st = McpGatewayStatus.from(JsonValue.parse("""{"connectorUrl":"https://saved.example.com/mcp"}""")!!)
        assertEquals("https://other.example.com/mcp", st.previewConnectorUrl("other.example.com/mcp/"))
        assertEquals("https://saved.example.com/mcp", st.previewConnectorUrl(""))
        assertEquals(12, st.toolCount)
    }

    @Test fun stringsTranslatedInChineseAndKorean() {
        fun loadTable(vararg names: String) = L10n.Table().apply {
            names.forEach { load(File("src/main/assets/l10n/$it").readText()) }
        }
        val zh = loadTable("zh-Hans.strings")
        assertEquals("Alma MCP 网关", zh.lookup("Alma MCP Gateway"))
        assertEquals("轮换密钥", zh.lookup("Rotate Key"))
        assertEquals("访问密钥", zh.lookup("Access Key"))
        val ko = loadTable("ko.strings")
        assertEquals("Alma MCP 게이트웨이", ko.lookup("Alma MCP Gateway"))
        assertEquals("키 교체", ko.lookup("Rotate Key"))
        assertEquals("커넥터", ko.lookup("Connector"))
    }
}
