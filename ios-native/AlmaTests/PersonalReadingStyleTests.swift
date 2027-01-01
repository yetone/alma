import MarkdownUI
import SwiftUI
import UIKit
import XCTest
@testable import Alma

@MainActor
final class PersonalReadingStyleTests: XCTestCase {
    func testCJKDetection() {
        XCTAssertTrue(ReadingTypography.containsCJK("中文长消息排版测试"))
        XCTAssertTrue(ReadingTypography.containsCJK("繁體中文與列表對齊"))
        XCTAssertTrue(ReadingTypography.containsCJK("Mixed English and 汉字"))
        XCTAssertTrue(ReadingTypography.containsCJK("日本語のテスト"))
        XCTAssertTrue(ReadingTypography.containsCJK("한국어 테스트"))
        XCTAssertTrue(ReadingTypography.containsCJK("Hello，world"))
        XCTAssertFalse(ReadingTypography.containsCJK("Plain English prose with numbers 123 and symbols !@#"))
        XCTAssertFalse(ReadingTypography.containsCJK(""))
    }

    func testLineSpacingBubbleModeRemainsStandard() {
        for size: CGFloat in [14, 15, 17, 19, 21, 23, 28] {
            XCTAssertEqual(ReadingTypography.lineSpacing(bodySize: size, readingMode: false, cjk: true), 3)
            XCTAssertEqual(ReadingTypography.lineSpacing(bodySize: size, readingMode: false, cjk: false), 3)
        }
    }

    func testLineSpacingReadingModeExpandsForCJKAndScalesWithTextSize() {
        var prevCJK: CGFloat = 0
        var prevLatin: CGFloat = 0
        for size: CGFloat in [14, 15, 17, 19, 21, 23, 28] {
            let cjk = ReadingTypography.lineSpacing(bodySize: size, readingMode: true, cjk: true)
            let latin = ReadingTypography.lineSpacing(bodySize: size, readingMode: true, cjk: false)
            XCTAssertGreaterThan(cjk, ReadingTypography.standardLineSpacing, "CJK leading should exceed bubble default at \(size)pt")
            XCTAssertGreaterThanOrEqual(cjk, latin, "CJK leading should be at least as generous as Latin at \(size)pt")
            XCTAssertGreaterThanOrEqual(cjk, prevCJK, "CJK leading should be monotonic with body size")
            XCTAssertGreaterThanOrEqual(latin, prevLatin, "Latin leading should be monotonic with body size")
            prevCJK = cjk
            prevLatin = latin
        }
        // Concrete baseline check at iOS default 17pt.
        XCTAssertEqual(ReadingTypography.lineSpacing(for: "这是一段较长的中文回复，用来检查行距。", bodySize: 17, readingMode: true), 6)
        XCTAssertEqual(ReadingTypography.lineSpacing(for: "A multi-line English paragraph.", bodySize: 17, readingMode: true), 4)
    }

    func testListMarkerMetricsTightenInReadingMode() {
        XCTAssertLessThan(
            ReadingTypography.listMarkerGap(readingMode: true),
            ReadingTypography.listMarkerGap(readingMode: false)
        )
        for size: CGFloat in [15, 17, 19, 21, 23] {
            let bubbleBullet = ReadingTypography.listMarkerMinWidth(bodySize: size, ordered: false, readingMode: false)
            let readingBullet = ReadingTypography.listMarkerMinWidth(bodySize: size, ordered: false, readingMode: true)
            let bubbleNumber = ReadingTypography.listMarkerMinWidth(bodySize: size, ordered: true, readingMode: false)
            let readingNumber = ReadingTypography.listMarkerMinWidth(bodySize: size, ordered: true, readingMode: true)
            XCTAssertLessThan(readingBullet, bubbleBullet, "Unordered list indent should tighten at \(size)pt")
            XCTAssertLessThan(readingNumber, bubbleNumber, "Ordered list indent should tighten at \(size)pt")
            XCTAssertLessThanOrEqual(readingBullet, readingNumber)
        }
    }

    func testHeaderMultiRowFallbackRules() {
        XCTAssertFalse(ReadingTypography.prefersMultiRowHeader(width: 390, dynamicTypeSize: .large))
        XCTAssertFalse(ReadingTypography.prefersMultiRowHeader(width: 375, dynamicTypeSize: .xLarge))
        XCTAssertTrue(ReadingTypography.prefersMultiRowHeader(width: 390, dynamicTypeSize: .xxLarge))
        XCTAssertFalse(ReadingTypography.prefersMultiRowHeader(width: 430, dynamicTypeSize: .xxLarge))
        XCTAssertTrue(ReadingTypography.prefersMultiRowHeader(width: 320, dynamicTypeSize: .large))
        XCTAssertTrue(ReadingTypography.prefersMultiRowHeader(width: 390, dynamicTypeSize: .accessibility1))
        XCTAssertTrue(ReadingTypography.prefersMultiRowHeader(width: 430, dynamicTypeSize: .accessibility3))
    }

    func testPlainProsePrecomputesCJKFlagPerRow() throws {
        let md = """
        English intro paragraph.

        - 中文列表第一项，用来验证汉字检测。
        - English list item without CJK.
        """
        let prose = try XCTUnwrap(PlainProse.make(md, size: 17))
        XCTAssertEqual(prose.rows.count, 3)
        XCTAssertFalse(prose.rows[0].hasCJK)
        XCTAssertTrue(prose.rows[1].hasCJK)
        XCTAssertFalse(prose.rows[2].hasCJK)
    }

    func testReadingBlockOffersWiderTextColumnThanBubble() {
        var bubbleWidth: CGFloat = 0
        var readingWidth: CGFloat = 0
        let sample = "这是一段用于测量窄屏宽度的中文长回复，用来对比气泡模式与阅读模式在相同屏幕宽度下实际可用的正文列宽。"
        let scene = UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first
        let window = scene.map(UIWindow.init(windowScene:)) ?? UIWindow()
        window.frame = CGRect(x: 0, y: 0, width: 390, height: 844)
        let host = UIHostingController(rootView: VStack(alignment: .leading, spacing: 20) {
            Text(sample)
                .font(.message)
                .onGeometryChange(for: CGFloat.self) { $0.size.width } action: { bubbleWidth = $0 }
                .modifier(PersonalBubble())
            Text(sample)
                .font(.message)
                .onGeometryChange(for: CGFloat.self) { $0.size.width } action: { readingWidth = $0 }
                .modifier(PersonalReadingBlock())
        }
        .padding(.horizontal, Theme.Spacing.gutter)
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading))
        host.safeAreaRegions = []
        window.rootViewController = host
        window.isHidden = false
        window.layoutIfNeeded()
        RunLoop.main.run(until: Date().addingTimeInterval(0.25))
        window.layoutIfNeeded()
        window.isHidden = true

        XCTAssertGreaterThan(bubbleWidth, 200)
        XCTAssertGreaterThan(readingWidth, bubbleWidth + 45, "Reading mode should reclaim at least 45pt of horizontal text width over bubble mode")
    }

    func testMarkdownReadingThemeCachesCleanlyAtAllDynamicTypes() {
        for size in [DynamicTypeSize.small, .large, .xLarge, .xxLarge, .accessibility1] {
            _ = MarkdownUI.Theme.alma(size, readingMode: false)
            _ = MarkdownUI.Theme.alma(size, readingMode: true)
        }
    }
}
