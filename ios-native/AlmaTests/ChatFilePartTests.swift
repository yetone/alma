import XCTest
@testable import Alma

/// A file part that isn't a picture: which ones play as video, and the name
/// its card and the preview go by.
final class ChatFilePartTests: XCTestCase {
    private func part(_ filename: String?, _ type: String?, _ url: String = "http://localhost:23001/api/gallery/cache/inline-98fabcb7ba6c2dc7.mp4") -> Part {
        var o: [String: JSONValue] = ["type": "file", "url": .string(url)]
        if let filename { o["filename"] = .string(filename) }
        if let type { o["mediaType"] = .string(type) }
        return Part(.object(o))
    }

    func testVideoIsWhatThePhoneCanPlay() {
        XCTAssertTrue(ChatFilePart.isVideo(part("tw-2134565911415902528.mp4", "video/mp4")))
        XCTAssertTrue(ChatFilePart.isVideo(part("clip.mov", "video/quicktime")))
        XCTAssertTrue(ChatFilePart.isVideo(part(nil, nil)), "an .mp4 url with no type")
        XCTAssertFalse(ChatFilePart.isVideo(part("clip.webm", "video/webm")))
        XCTAssertFalse(ChatFilePart.isVideo(part("report.pdf", "application/pdf", "http://localhost:23001/api/gallery/cache/r.pdf")))
    }

    func testNameFallsBackToTheURLAndType() {
        XCTAssertEqual(ChatFilePart.name(part("tw-1.mp4", "video/mp4")), "tw-1.mp4")
        XCTAssertEqual(ChatFilePart.name(part(nil, "video/mp4")), "inline-98fabcb7ba6c2dc7.mp4")
        XCTAssertEqual(ChatFilePart.name(part("notes", "application/pdf")), "notes.pdf")
        // No name and no path: "File" (localized) with the type's extension.
        let unnamed = ChatFilePart.name(part(nil, "application/pdf", "data:application/pdf;base64,AAAA"))
        XCTAssertTrue(unnamed.hasSuffix(".pdf") && unnamed.count > 4, unnamed)
    }

    func testVideoPreviewPathAndClampedAspect() {
        XCTAssertEqual(
            AlmaAPI.previewPath(for: "http://localhost:23001/api/gallery/cache/clip.mp4", tall: 780),
            "/api/gallery/cache/clip.mp4?preview=780"
        )
        XCTAssertEqual(
            AlmaAPI.previewPath(for: HerdrSent.url(pane: "w1:p1", path: "/Users/me/clip.mp4"), tall: 780),
            HerdrSent.url(pane: "w1:p1", path: "/Users/me/clip.mp4") + "&preview=780"
        )
        XCTAssertTrue(AlmaAPI.previewPath(for: "/Users/me/clip.mp4", tall: 780)?.hasSuffix("&preview=780") == true)
        XCTAssertNil(AlmaAPI.previewPath(for: "https://example.com/clip.mp4", tall: 780))
        XCTAssertNil(AlmaAPI.previewPath(for: "data:video/mp4;base64,AAAA", tall: 780))
        XCTAssertNil(AlmaAPI.previewPath(for: "http://localhost:23001/api/gallery/cache/clip.mp4", tall: 0))

        XCTAssertEqual(ChatVideoCard.clampedAspect(width: 1920, height: 1080) ?? 0, 16.0 / 9.0, accuracy: 0.001)
        XCTAssertEqual(ChatVideoCard.clampedAspect(width: 1080, height: 1920) ?? 0, 9.0 / 16.0, accuracy: 0.001)
        XCTAssertEqual(ChatVideoCard.clampedAspect(width: 100, height: 1000), 0.4)
        XCTAssertEqual(ChatVideoCard.clampedAspect(width: 1000, height: 100), 2.5)
        XCTAssertNil(ChatVideoCard.clampedAspect(width: 0, height: 100))
    }
}
