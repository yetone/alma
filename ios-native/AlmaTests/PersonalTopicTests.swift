import XCTest
@testable import Alma

/// Alma starts a new conversation when the topic has changed (X: @T_t__biu):
/// the phone's page moves there with what was typed but not sent.
@MainActor
final class PersonalTopicTests: XCTestCase {
    private func event(_ from: String, _ to: String) -> ThreadEvent {
        ThreadEvent(.object(["type": .string("personal_topic_started"),
                             "data": .object(["fromThreadId": .string(from), "threadId": .string(to)])]))!
    }

    private var ids: [String] = []
    private func id(_ name: String) -> String {
        let id = "topic-\(name)-\(UUID().uuidString)"
        ids.append(id)
        return id
    }

    override func setUp() async throws { PersonalThread.store("", for: nil) }
    override func tearDown() async throws {
        for id in ids { ComposerDrafts.save(id, "", mac: nil) }
        PersonalThread.store("", for: nil)
    }

    func testMovesAlongWithWhatIsTyped() {
        let app = AppModel(), old = id("old"), new = id("new")
        PersonalThread.store(old, for: nil)
        ComposerDrafts.save(old, "half a sen", mac: nil)
        var told: (to: String?, from: String?) = (nil, nil)
        let watch = NotificationCenter.default.addObserver(forName: PersonalMain.topicMoved, object: nil, queue: nil) { n in
            told = (n.object as? String, n.userInfo?["from"] as? String)
        }
        defer { NotificationCenter.default.removeObserver(watch) }

        app.handleForTesting(event(old, new))
        XCTAssertEqual(PersonalThread.stored(for: nil), new)
        XCTAssertEqual(ComposerDrafts.load(new, mac: nil), "half a sen")
        XCTAssertFalse(ComposerDrafts.hasDraft(old, mac: nil))
        XCTAssertEqual(told.to, new)
        XCTAssertEqual(told.from, old)
    }

    /// Words typed in the new one already stay; an event about a
    /// conversation that is not hers here moves nothing.
    func testKeepsWhatIsThere() {
        let app = AppModel(), old = id("old"), new = id("new"), other = id("other")
        PersonalThread.store(old, for: nil)
        app.handleForTesting(event(other, new))
        XCTAssertEqual(PersonalThread.stored(for: nil), old)

        ComposerDrafts.save(old, "old words", mac: nil)
        ComposerDrafts.save(new, "new words", mac: nil)
        app.handleForTesting(event(old, new))
        XCTAssertEqual(ComposerDrafts.load(new, mac: nil), "new words")
        XCTAssertEqual(ComposerDrafts.load(old, mac: nil), "old words")
    }

    func testTheSettingIsOffUntilAskedFor() {
        XCTAssertFalse(PersonalRules(.object([:])).newTopics)
        XCTAssertTrue(PersonalRules(.object(["newTopics": .bool(true)])).newTopics)
    }
}
