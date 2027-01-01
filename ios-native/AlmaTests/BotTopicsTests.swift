import XCTest
@testable import Alma

/// A bot's several open chats (BotTopics.swift).
@MainActor
final class BotTopicsTests: XCTestCase {
    private func bot(_ id: String, dm: String? = nil, main: Bool = false, enabled: Bool = true) -> BotProfile {
        var j: [String: JSONValue] = ["id": .string(id), "slug": .string(id), "name": .string(id.capitalized), "enabled": .bool(enabled), "isDefault": .bool(main)]
        if let dm { j["dmThreadId"] = .string(dm) }
        return BotProfile(.object(j))!
    }

    private func thread(_ id: String, bot: String?, at: String = "2026-12-22T10:00:00.000Z", archived: Bool = false) -> ChatThread {
        var meta: [String: JSONValue] = [:]
        if let bot { meta["botDm"] = .object(["botId": .string(bot)]) }
        if archived { meta["gtdStatus"] = .string("archived") }
        return ChatThread(.object(["id": .string(id), "title": .string(id), "createdAt": .string(at), "updatedAt": .string(at), "metadata": .object(meta)]))!
    }

    private func model(_ bots: [BotProfile]) -> BotsModel {
        let m = BotsModel()
        m.devSeed(bots)
        return m
    }

    func testOpenChatsOfABotAreItsTopics() {
        let mia = bot("mia", dm: "main"), alma = bot("alma", dm: "home", main: true), off = bot("off", dm: "o", enabled: false)
        let m = model([alma, mia, off])
        let threads = [
            thread("main", bot: "mia"), thread("trip", bot: "mia", at: "2026-12-23T10:00:00.000Z"), thread("tax", bot: "mia"),
            thread("old", bot: "mia", archived: true), thread("home2", bot: "alma"), thread("o2", bot: "off"), thread("mine", bot: nil),
        ]
        m.noteChats(threads)
        XCTAssertEqual(Set(m.topicIds(of: mia)), ["trip", "tax"])
        XCTAssertEqual(m.topics(of: mia, in: threads).map(\.id), ["trip", "tax"])
        XCTAssertEqual(m.topicBot(for: "trip")?.id, "mia")
        XCTAssertEqual(m.dmBot(for: "trip")?.id, "mia")
        XCTAssertEqual(m.dmBot(for: "main")?.id, "mia")
        // Not the main chat, an archived one, Alma's, a bot's that is off, nor your own.
        for id in ["main", "old", "home2", "o2", "mine"] { XCTAssertNil(m.topicBot(for: id), id) }
        XCTAssertEqual(BotsSidebar.cardThreadIds(bots: m.bots, rooms: [], chatBot: m.chatBot), ["main", "trip", "tax"])
    }

    func testATopicMadeHereIsTheBotsAtOnce() {
        let mia = bot("mia", dm: "main")
        let m = model([mia])
        m.noteChats([thread("main", bot: "mia")])
        m.adoptTopic("new", of: "mia")
        XCTAssertEqual(m.topicIds(of: mia), ["new"])
        m.noteChats([thread("main", bot: "mia")]) // a list asked for before it was made
        XCTAssertEqual(m.topicIds(of: mia), ["new"])
        m.noteChat(thread("new", bot: "mia"))
        m.noteChats([thread("main", bot: "mia"), thread("new", bot: "mia", archived: true)])
        XCTAssertEqual(m.topicIds(of: mia), [])
        m.noteChat(thread("new", bot: "mia")) // opened again
        XCTAssertEqual(m.topicIds(of: mia), ["new"])
        m.noteChats([thread("main", bot: "mia")]) // deleted
        XCTAssertEqual(m.topicIds(of: mia), [])
    }
}
