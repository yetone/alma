import XCTest
@testable import Alma

/// A reply that names a file by where it is says its name, and hands the file
/// over (ReplyPaths.swift). The desktop's hdc_filecards_test.go.
@MainActor
final class ReplyPathsTests: XCTestCase {
    private let cwd = "/Users/me/workspace/app"

    private func files(_ text: String) -> [String] { ReplyPaths.read(text, cwd: cwd).files }
    private func words(_ text: String) -> String { SelectableText.styled(ReplyPaths.read(text, cwd: cwd).text).string }

    /// The shape of the message this was made for: a list, each path as code
    /// after what it is, with spaces, Chinese and full-width brackets in it.
    func testAListOfLongPaths() {
        let text = """
        三份都导出来了：

        - 正式版：`/Users/me/Documents/年度 计划/2027 年度计划（终稿）v2.pdf`
        - 一页摘要：`/Users/me/Documents/年度 计划/摘要.pdf`
        - 源文件：`~/Documents/年度 计划/计划.pptx`
        """
        let read = ReplyPaths.read(text, cwd: cwd)
        XCTAssertEqual(read.files, [
            "/Users/me/Documents/年度 计划/2027 年度计划（终稿）v2.pdf",
            "/Users/me/Documents/年度 计划/摘要.pdf",
            "~/Documents/年度 计划/计划.pptx",
        ])
        XCTAssertTrue(read.pictures.isEmpty)
        let shown = words(text)
        XCTAssertTrue(shown.contains("2027 年度计划（终稿）v2.pdf"), shown)
        XCTAssertFalse(shown.contains("/Users/me"), shown)
        XCTAssertFalse(shown.contains("~/"), shown)
        XCTAssertTrue(shown.contains("正式版："), shown)
    }

    func testEveryWayToNameAFile() {
        XCTAssertEqual(files("Saved to /tmp/out/report.pdf."), ["/tmp/out/report.pdf"])
        XCTAssertEqual(files("已生成：/tmp/报告.docx，请看"), ["/tmp/报告.docx"])
        XCTAssertEqual(files("Open \"/tmp/my files/a b.xlsx\" first"), ["/tmp/my files/a b.xlsx"])
        XCTAssertEqual(files("/tmp/my files/a b.xlsx"), ["/tmp/my files/a b.xlsx"], "a line that is a path")
        XCTAssertEqual(files("See [the report](/tmp/report.pdf)"), ["/tmp/report.pdf"])
        XCTAssertEqual(files("See [the report](</tmp/a b.pdf>)"), ["/tmp/a b.pdf"])
        XCTAssertEqual(files("```\n/tmp/a b.zip\n```"), ["/tmp/a b.zip"], "a block that is a path")
        XCTAssertEqual(files("`out/deck.pptx`"), [cwd + "/out/deck.pptx"], "from the agent's folder")
        XCTAssertEqual(files("/tmp/a.pdf and /tmp/b.pdf, then /tmp/a.pdf"), ["/tmp/a.pdf", "/tmp/b.pdf"], "once each, in order")
    }

    func testWhatIsNotHandedOver() {
        XCTAssertEqual(files("Changed `src/main.go:42` and `/Users/me/workspace/app/README.md`"), [], "source, and a document the agent works on")
        XCTAssertEqual(files("```sh\ncat /tmp/a.pdf\n```"), [], "a command")
        XCTAssertEqual(files("See https://example.com/files/a.pdf"), [])
        XCTAssertEqual(files("a/b tests, 3/4 done"), [])
        XCTAssertEqual(files("A picture: /tmp/a.png"), [], "is shown as one")
        XCTAssertEqual(ReplyPaths.read("`/tmp/my shots/a b.png`", cwd: cwd).pictures, ["/tmp/my shots/a b.png"])
        // A document outside the folder was made for the person.
        XCTAssertEqual(files("`/Users/me/Desktop/notes.md`"), ["/Users/me/Desktop/notes.md"])
    }

    func testTheWordsKeepWhatTheySay() {
        XCTAssertEqual(ReplyPaths.read("No path here.", cwd: cwd).text, "No path here.")
        let source = "Fixed in `src/a/b.go:42` (see https://example.com/a/b.html)."
        XCTAssertEqual(ReplyPaths.read(source, cwd: cwd).text, source)
        XCTAssertTrue(words("[Q3, final](/tmp/q3.pdf) is out").contains("Q3, final"), "the agent's own words for it stay")
        XCTAssertTrue(words("`/tmp/app/README.md`").contains("app/README.md"), "README says nothing by itself")
        XCTAssertTrue(words("`/tmp/a_b_*c*.pdf`").contains("a_b_"), "marks in a name are its own")
        XCTAssertTrue(words("`/tmp/报告[终稿].pdf`").contains("报告[终稿].pdf"), "brackets in a name are its own, not a formula")
        let block = "```\nls /tmp/a.pdf\n```"
        XCTAssertEqual(ReplyPaths.read(block, cwd: cwd).text, block)
    }

    /// A name is a link to the file, and comes back as the path it was.
    func testTheAddressIsTheWayBack() throws {
        for path in ["/tmp/a b.pdf", "/Users/me/年度 计划/终稿（1）.pdf", "~/Documents/a b.pdf", "/tmp/100% #1 & more?.pdf", "/tmp/a(b).pdf", "/tmp/a%20b.pdf"] {
            let url = try XCTUnwrap(URL(string: ReplyPaths.address(path)), path)
            XCTAssertEqual(FileLink.path(url), path)
        }
    }

    func testTheRouteCarriesAnyPath() throws {
        for path in ["/tmp/a b.pdf", "~/Documents/年度.pdf", "/tmp/a+b&c=d#e?f%20g.pdf"] {
            let route = AlmaAPI.fileRoute(path)
            let c = try XCTUnwrap(URLComponents(string: "http://x" + route), route)
            XCTAssertFalse(route.contains("+"))
            XCTAssertEqual(c.path, "/api/files-abs-binary")
            XCTAssertEqual(c.queryItems?.first?.value, path)
            XCTAssertEqual(AlmaAPI.backendImagePath(for: route), route)
        }
    }

    /// Find in chat looks through what is on the screen.
    func testFindSeesTheName() throws {
        let item = try XCTUnwrap(HerdrChatItem(.object(["id": "a", "kind": .string(HerdrChatItem.Kind.assistant.rawValue), "text": "Here: `/Users/me/out/plan.pdf`"])))
        func hits(_ q: String) -> Int { AgentFind.hits(q, in: [item], cites: [:], folder: cwd, cache: AgentFind.ShownCache()).count }
        XCTAssertEqual(hits("plan.pdf"), 1)
        XCTAssertEqual(hits("/Users/me/out"), 0)
    }

    /// The icon is drawn here, never asked of the web.
    func testTheIconIsOurs() {
        XCTAssertEqual(ReplyPaths.symbol(host: "mp4.file.alma"), "film")
        XCTAssertNotNil(ReplyPaths.symbol(host: "pdf.file.alma"))
        XCTAssertNil(ReplyPaths.symbol(host: "github.com"))
        XCTAssertNotNil(Favicons.shared.cached("pdf.file.alma"))
    }

    /// Every reply on the screen is read as it is drawn.
    func testALongReplyIsReadInAMoment() {
        let line = "- 改了 `/Users/me/out/plan 2.pdf`，见 https://example.com/a/b 与 src/a/b.go:12 and /tmp/x.csv then *more* words\n"
        let text = String(repeating: line, count: 24_000 / line.utf8.count)
        let start = ContinuousClock.now
        let read = ReplyPaths.read(text, cwd: cwd)
        let took = start.duration(to: .now)
        XCTAssertEqual(read.files, ["/Users/me/out/plan 2.pdf", "/tmp/x.csv"])
        print("reading 24 KB of paths took \(took)")
        XCTAssertLessThan(took, .milliseconds(120), "a Debug build on a busy Mac")
    }
}
