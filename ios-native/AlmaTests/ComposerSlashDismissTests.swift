import XCTest
@testable import Alma

/// Discord (flyingcrp): the "/" list could only be got rid of by deleting
/// the "/". A closed list stays closed while the same "/" is typed after,
/// and a fresh "/" opens it again.
final class ComposerSlashDismissTests: XCTestCase {
    func testOpensForASlashNobodyClosed() {
        let opened = ComposerTrigger.open(in: "/", closedSlash: nil)
        XCTAssertEqual(opened.trigger, .slash(query: "", start: 0))
        XCTAssertNil(opened.closedSlash)
    }

    func testClosedSlashStaysClosedWhileTypingOn() {
        XCTAssertNil(ComposerTrigger.open(in: "/", closedSlash: 0).trigger)
        let typed = ComposerTrigger.open(in: "/hello", closedSlash: 0)
        XCTAssertNil(typed.trigger)
        XCTAssertEqual(typed.closedSlash, 0)
    }

    func testDeletingTheSlashForgetsItSoAFreshOneOpens() {
        let cleared = ComposerTrigger.open(in: "", closedSlash: 0)
        XCTAssertNil(cleared.trigger)
        XCTAssertNil(cleared.closedSlash)
        XCTAssertEqual(ComposerTrigger.open(in: "/", closedSlash: cleared.closedSlash).trigger, .slash(query: "", start: 0))
    }

    func testANewSlashLaterInTheDraftOpens() {
        XCTAssertEqual(ComposerTrigger.open(in: "/x /", closedSlash: 0).trigger, .slash(query: "", start: 3))
    }

    func testAnAtRunIsNotAffected() {
        XCTAssertEqual(ComposerTrigger.open(in: "@ab", closedSlash: 0).trigger, .at(query: "ab", start: 0))
    }

    func testAClosedAtStaysClosedWhileTypingOn() {
        func read(_ text: String, _ closed: Int?, _ labels: [String] = []) -> (trigger: ComposerTrigger?, closedAt: Int?) {
            ComposerTrigger.openAt(ComposerTrigger.detect(in: text), closedAt: closed, labels: labels)
        }
        XCTAssertEqual(read("ask @al", nil).trigger, .at(query: "al", start: 4))
        var closed: Int? = 4
        for typed in ["ask @al", "ask @ali", "ask @alic", "ask @alic "] {
            let now = read(typed, closed)
            XCTAssertNil(now.trigger, typed)
            closed = now.closedAt
        }
        XCTAssertNil(read("ask ", closed).closedAt, "forgotten with the @")
        XCTAssertEqual(read("ask @al @", closed).trigger, .at(query: "", start: 8))
        // A picked reference opens nothing, until its label is cut short.
        let picked = read("ask @main.go ", 4, ["main.go"])
        XCTAssertNil(picked.trigger)
        XCTAssertEqual(read("ask @main.g", picked.closedAt).trigger, .at(query: "main.g", start: 4))
    }

    func testAgentSlashQuery() {
        XCTAssertEqual(AgentCommand.slashQuery("/"), "")
        XCTAssertEqual(AgentCommand.slashQuery("/comp"), "comp")
        XCTAssertNil(AgentCommand.slashQuery(""))
        XCTAssertNil(AgentCommand.slashQuery("/compact now"))
    }

    /// Chinese, Japanese and Korean put no space before a "/" typed in the
    /// middle of a sentence (X: @zyh6036).
    func testASlashRightAfterACJKWordOpens() {
        XCTAssertEqual(ComposerTrigger.detect(in: "帮我把这个/"), .slash(query: "", start: 5))
        XCTAssertEqual(ComposerTrigger.detect(in: "整理一下，/pdf"), .slash(query: "pdf", start: 5))
        XCTAssertEqual(ComposerTrigger.detect(in: "テスト/"), .slash(query: "", start: 3))
        for t in ["和/或", "打开/Users/me", "src/", "https://a.b/c", "https://例え.jp/a"] { XCTAssertNil(ComposerTrigger.detect(in: t), t) }
        XCTAssertEqual(ComposerTrigger.detect(in: "@项目/re"), .at(query: "项目/re", start: 0))
    }

    /// Its list matches names: "前端/end" is no skill "about the end".
    func testAGluedSlashMatchesNamesOnly() {
        XCTAssertTrue(ComposerTrigger.glued("个/", start: 1))
        XCTAssertFalse(ComposerTrigger.glued("个 /", start: 2))
        XCTAssertFalse(ComposerTrigger.glued("/", start: 0))
        XCTAssertTrue(SlashMenu.names("to", "pdf-tools"))
        XCTAssertFalse(SlashMenu.names("ools", "pdf-tools"))
    }

    func testSlashMenuHidesRunbooksWithoutDisablingThem() throws {
        let hidden = try XCTUnwrap(SkillInfo(["id": "a", "name": "runbook", "userInvocable": false]))
        let visible = try XCTUnwrap(SkillInfo(["id": "b", "name": "pdf"]))
        let disabled = try XCTUnwrap(SkillInfo(["id": "c", "name": "docx", "enabled": false, "userInvocable": true]))
        XCTAssertTrue(hidden.enabled)
        XCTAssertEqual([hidden, visible, disabled].filter(\.showInSlashMenu), [visible])
    }

    /// A skill named with "/" is the message's: it goes out with it.
    @MainActor func testANamedSkillGoesWithTheMessage() throws {
        let pdf = try XCTUnwrap(SkillInfo(["id": "s1", "name": "pdf"])), docx = try XCTUnwrap(SkillInfo(["id": "s2", "name": "docx"]))
        ComposerSkills.learn([pdf, docx])
        let picked = ComposerSkills.toggle(pdf, head: "帮我把这个", tail: "合并")
        XCTAssertEqual(picked.head, "帮我把这个 <pdf> ")
        XCTAssertEqual(ComposerSkills.named(in: ComposerTrigger.join(picked.head, picked.tail)), [NamedSkill(id: "s1", name: "pdf")])
        XCTAssertEqual(ComposerSkills.named(in: "a<pdf>b <none> 1 < 2"), [])
        let m = ChatMessage(optimisticId: "o", threadId: "t", text: "<pdf> x", files: [], skills: ComposerSkills.named(in: "<pdf> x"))
        XCTAssertEqual(m.metadata.slashSelectedSkills, ["pdf"])
    }
}
