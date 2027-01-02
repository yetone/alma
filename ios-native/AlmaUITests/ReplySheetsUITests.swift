import PDFKit
import XCTest

/// An agent's reply names files by their whole paths, each after a label, as
/// it would in a terminal (yetone, 2026-12-31). In the real agent chat the
/// words must say the files' names, the first pages must stand under the
/// reply, and a tap on one must open that file. With DESIGN_SHOTS_DIR set,
/// screenshots go there.
final class ReplySheetsUITests: XCTestCase {
    private var root = ""

    override func setUpWithError() throws {
        continueAfterFailure = false
        root = "/tmp/alma-reply-sheets-\(UUID().uuidString)"
        try FileManager.default.createDirectory(atPath: root, withIntermediateDirectories: true)
    }

    override func tearDown() { try? FileManager.default.removeItem(atPath: root) }

    func testNamedFilesStandUnderTheReply() throws {
        let folder = "/Users/dev/Documents/Northwind 项目"
        let names = ["Northwind 合作方案（中文 v3）.pdf", "Northwind Proposal (English v3).pdf", "报价单 2027（含税）.pdf"]
        for (i, name) in names.enumerated() { try page(name, title: ["合作方案", "Proposal", "报价单"][i], wide: i == 2) }
        try Data(repeating: 7, count: 2_400_000).write(to: URL(fileURLWithPath: root + "/素材包.zip"))
        try Data("# 会议纪要\n\n- 下周二前定稿\n- 报价按年付\n\n讨论了 **三个** 方案，选了第二个。".utf8).write(to: URL(fileURLWithPath: root + "/纪要.md"))
        let reply = """
        三份都按你的意见改好了：

        - 中文版：`\(folder)/\(names[0])`
        - 英文版：`\(folder)/\(names[1])`
        - 报价单：`\(folder)/\(names[2])`

        开会的纪要在 `\(folder)/纪要.md`，用到的图都在 `\(folder)/素材包.zip`。还没写的那份 `\(folder)/合同.pdf` 等你定稿再出。
        """
        let items: [[String: Any]] = [
            ["id": "u1", "kind": "user", "text": "方案按刚才说的改一版，再出一份报价单"],
            ["id": "t1", "kind": "tool", "tool": ["name": "Bash", "summary": "Build the PDFs", "done": true]],
            ["id": "a1", "kind": "assistant", "text": reply],
        ]
        let chat = root + "/chat.json"
        try JSONSerialization.data(withJSONObject: ["page": ["items": items, "start": 0, "end": 3], "session_id": "s-p3"])
            .write(to: URL(fileURLWithPath: chat))

        let app = XCUIApplication()
        app.launchArguments = ["-chat.water", "NO", "-phone.use", "both"]
        app.launchEnvironment = [
            "ALMA_DEV_SCREEN": "herdr", "ALMA_DEV_NO_SAFE_MODE": "1", "ALMA_DEV_HERDR_OPEN": "p3",
            "ALMA_DEV_HERDR_CHAT_FILE": chat, "ALMA_DEV_HERDR_FILE_ROOT": root, "ALMA_DEV_BUBBLES": "1",
        ]
        app.launch()
        XCTAssertTrue(app.collectionViews["agentChatList"].waitForExistence(timeout: 30), "no agent chat")

        func file(_ name: String) -> XCUIElement { app.buttons.matching(NSPredicate(format: "label == %@", name)).firstMatch }
        for name in names + ["纪要.md", "素材包.zip"] {
            XCTAssertTrue(file(name).waitForExistence(timeout: 15), "\(name) is not under the reply")
        }
        // Not written yet: words only.
        XCTAssertFalse(file("合同.pdf").exists, "a file that is not there was promised")
        XCTAssertFalse(app.descendants(matching: .any).matching(NSPredicate(format: "label CONTAINS %@", folder)).firstMatch.exists, "the reply still spells out the path")
        sleep(2)
        shot("reply-sheets")

        let one = file(names[0])
        XCTAssertTrue(one.isHittable, "the first page can't be tapped")
        one.tap()
        XCTAssertTrue(app.navigationBars[names[0]].waitForExistence(timeout: 20), "the PDF did not open")
        sleep(1)
        shot("reply-sheets-open")
        app.buttons.matching(NSPredicate(format: "label IN {'Done', '完成'}")).firstMatch.tap()
        XCTAssertTrue(one.waitForExistence(timeout: 10), "the chat did not come back")
        sleep(1)
        shot("reply-sheets-back")
    }

    /// A one-page PDF and its first page as the computer draws it.
    private func page(_ name: String, title: String, wide: Bool) throws {
        let size = wide ? CGSize(width: 842, height: 595) : CGSize(width: 595, height: 842)
        let bounds = CGRect(origin: .zero, size: size)
        let pdf = UIGraphicsPDFRenderer(bounds: bounds).pdfData { c in
            c.beginPage()
            (title as NSString).draw(at: CGPoint(x: 60, y: 90), withAttributes: [.font: UIFont.systemFont(ofSize: 44, weight: .semibold)])
            UIColor(white: 0.55, alpha: 1).setFill()
            for i in 0..<(wide ? 9 : 16) {
                UIRectFill(CGRect(x: 60, y: 190 + CGFloat(i) * 34, width: size.width - 120 - CGFloat(i % 4) * 60, height: 7))
            }
        }
        try pdf.write(to: URL(fileURLWithPath: "\(root)/\(name)"))
        let face = try XCTUnwrap(PDFDocument(data: pdf)?.page(at: 0)).thumbnail(of: CGSize(width: size.width * 0.8, height: size.height * 0.8), for: .mediaBox)
        try XCTUnwrap(face.jpegData(compressionQuality: 0.85)).write(to: URL(fileURLWithPath: "\(root)/\(name).face.jpg"))
    }

    private func shot(_ name: String) {
        guard let dir = ProcessInfo.processInfo.environment["DESIGN_SHOTS_DIR"] else { return }
        try? FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
        let suffix = ProcessInfo.processInfo.environment["DESIGN_SHOTS_SUFFIX"] ?? ""
        try? XCUIScreen.main.screenshot().pngRepresentation
            .write(to: URL(fileURLWithPath: dir).appendingPathComponent("\(name)\(suffix).png"))
    }
}
