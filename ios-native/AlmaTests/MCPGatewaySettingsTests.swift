import XCTest
@testable import Alma

final class MCPGatewaySettingsTests: XCTestCase {
    func testStatusJSONParsingAndKeys() throws {
        let raw = """
        {
          "enabled": true,
          "publicBaseUrl": "https://mcp.example.com",
          "connectorUrl": "https://mcp.example.com/mcp",
          "connectorName": "@MyMac",
          "hasAccessKey": true,
          "accessKeyPrefix": "alma_mcp_ab12",
          "oauthClientCount": 3,
          "oauthTokenCount": 2,
          "toolCount": 12,
          "recentEvents": [
            {"ts":"2026-12-29T04:00:00Z","event":"mcp.auth","decision":"deny","detail":"invalid_bearer"},
            {"ts":"2026-12-29T04:01:00Z","event":"mcp.rpc","decision":"allow","detail":"ping"}
          ]
        }
        """
        let json = try XCTUnwrap(JSONValue.parse(Data(raw.utf8)))
        let st = MCPGatewayStatus(json)
        XCTAssertTrue(st.enabled)
        XCTAssertEqual(st.publicBaseURL, "https://mcp.example.com")
        XCTAssertEqual(st.connectorURL, "https://mcp.example.com/mcp")
        XCTAssertEqual(st.connectorName, "MyMac")
        XCTAssertTrue(st.hasAccessKey)
        XCTAssertEqual(st.accessKeyPrefix, "alma_mcp_ab12")
        XCTAssertEqual(st.oauthClientCount, 3)
        XCTAssertEqual(st.oauthTokenCount, 2)
        XCTAssertEqual(st.toolCount, 12)
        XCTAssertEqual(st.recentEvents.count, 2)
        XCTAssertEqual(st.recentEvents.first?.decision, "deny")
        XCTAssertFalse(st.recentEvents.first?.allowed ?? true)
        XCTAssertTrue(st.recentEvents.last?.allowed ?? false)
    }

    func testURLAndConnectorNameNormalization() {
        XCTAssertEqual(MCPGatewayStatus.normalizeBaseURL("mcp.example.com/mcp/"), "https://mcp.example.com")
        XCTAssertEqual(MCPGatewayStatus.normalizeBaseURL("https://mcp.example.com/"), "https://mcp.example.com")
        XCTAssertEqual(MCPGatewayStatus.normalizeBaseURL("127.0.0.1:23001"), "http://127.0.0.1:23001")
        XCTAssertEqual(MCPGatewayStatus.normalizeBaseURL("  "), "")

        XCTAssertEqual(MCPGatewayStatus.cleanConnectorName("  @Studio  "), "Studio")
        XCTAssertEqual(MCPGatewayStatus.cleanConnectorName("@"), "Alma")
        XCTAssertEqual(MCPGatewayStatus.cleanConnectorName(""), "Alma")

        let st = MCPGatewayStatus(JSONValue.parse(Data(#"{"connectorUrl":"https://saved.example.com/mcp"}"#.utf8)))
        XCTAssertEqual(st.previewConnectorURL(publicBaseDraft: "other.example.com/mcp/"), "https://other.example.com/mcp")
        XCTAssertEqual(st.previewConnectorURL(publicBaseDraft: ""), "https://saved.example.com/mcp")
        XCTAssertEqual(st.toolCount, 12)
    }
}
