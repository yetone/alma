import XCTest
@testable import Alma

final class WidgetRouteTests: XCTestCase {
    func testWidgetActionURLRoundTrip() {
        for action in AlmaWidgetAction.allCases {
            XCTAssertEqual(AlmaWidgetAction.parse(action.url), action, "failed round-trip for \(action)")
        }
        XCTAssertEqual(AlmaWidgetAction.newChat.url.absoluteString, "alma://widget/new-chat")
        XCTAssertEqual(AlmaWidgetAction.personalChat.url.absoluteString, "alma://widget/personal")
        XCTAssertEqual(AlmaWidgetAction.voiceChat.url.absoluteString, "alma://widget/voice")
        XCTAssertEqual(AlmaWidgetAction.agents.url.absoluteString, "alma://widget/agents")
    }

    func testWidgetActionParseNormalizesCaseAndTrailingSlash() throws {
        let upper = try XCTUnwrap(URL(string: "ALMA://WIDGET/New-Chat/"))
        XCTAssertEqual(AlmaWidgetAction.parse(upper), .newChat)

        let query = try XCTUnwrap(URL(string: "alma://widget/voice?source=lock"))
        XCTAssertEqual(AlmaWidgetAction.parse(query), .voiceChat)
    }

    func testWidgetActionParseRejectsInvalidURLs() throws {
        let invalid = [
            "https://example.com/widget/new-chat",
            "alma://thread/new-chat",
            "alma://widget",
            "alma://widget/",
            "alma://widget/unknown",
            "alma://widget/new-chat/extra",
            "alma://share",
        ]
        for raw in invalid {
            let url = try XCTUnwrap(URL(string: raw))
            XCTAssertNil(AlmaWidgetAction.parse(url), "expected nil for \(raw)")
        }
    }

    func testWidgetActionIntentMappingAndPersonalTargetFlag() {
        XCTAssertEqual(AlmaWidgetAction.newChat.intentAction, .newChat)
        XCTAssertEqual(AlmaWidgetAction.personalChat.intentAction, .personalChat)
        XCTAssertEqual(AlmaWidgetAction.voiceChat.intentAction, .voiceChat)
        XCTAssertEqual(AlmaWidgetAction.agents.intentAction, .agents)
        XCTAssertEqual(AlmaWidgetAction.boardToday.intentAction, .boardToday)
        XCTAssertFalse(PendingIntent.Action.boardToday.targetsPersonal)

        XCTAssertFalse(PendingIntent.Action.newChat.targetsPersonal)
        XCTAssertFalse(PendingIntent.Action.agents.targetsPersonal)
        XCTAssertTrue(PendingIntent.Action.personalChat.targetsPersonal)
        XCTAssertTrue(PendingIntent.Action.voiceChat.targetsPersonal)
        XCTAssertTrue(PendingIntent.Action.send("hi").targetsPersonal)
    }
}
