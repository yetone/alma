import SwiftUI
import UIKit
import XCTest
@testable import Alma

/// Which project logos a page would swallow, and the plate they get there
/// (Android: LogoToneTest, desktop: hds_logo_tone_test.go).
@MainActor
final class LogoToneTests: XCTestCase {
    private let ink = UIColor(red: 0.12, green: 0.11, blue: 0.10, alpha: 1)
    private let paper = UIColor(white: 0.98, alpha: 1)
    private let red = UIColor(red: 0.9, green: 0.35, blue: 0.27, alpha: 1)

    /// A ring with nothing behind it, or on a ground of its own, with a spot
    /// of another colour in it.
    private func logo(_ ink: UIColor, ground: UIColor? = nil, spot: UIColor? = nil) -> UIImage {
        let f = UIGraphicsImageRendererFormat()
        f.scale = 1
        return UIGraphicsImageRenderer(size: CGSize(width: 40, height: 40), format: f).image { c in
            if let ground { ground.setFill(); c.fill(CGRect(x: 0, y: 0, width: 40, height: 40)) }
            ink.setFill()
            for r in [CGRect(x: 4, y: 4, width: 32, height: 6), CGRect(x: 4, y: 30, width: 32, height: 6),
                      CGRect(x: 4, y: 10, width: 6, height: 20), CGRect(x: 30, y: 10, width: 6, height: 20)] { c.fill(r) }
            if let spot { spot.setFill(); c.fill(CGRect(x: 10, y: 10, width: 8, height: 8)) }
        }
    }

    func testTone() {
        XCTAssertEqual(logo(ink).logoTone, .black)
        XCTAssertEqual(logo(paper).logoTone, .white)
        XCTAssertEqual(logo(ink, spot: red).logoTone, .plain)
        XCTAssertEqual(logo(paper, spot: red).logoTone, .plain)
        XCTAssertEqual(logo(paper, ground: ink).logoTone, .plain)
        XCTAssertEqual(logo(ink, ground: ink).logoTone, .plain)
    }

    /// How light the middle of the ring is, 0 to 1, and how opaque.
    private func middle(_ image: UIImage) throws -> (white: CGFloat, alpha: CGFloat) {
        let cg = try XCTUnwrap(image.cgImage)
        var px = [UInt8](repeating: 0, count: 4)
        let ctx = try XCTUnwrap(CGContext(data: &px, width: 1, height: 1, bitsPerComponent: 8, bytesPerRow: 4,
                                          space: CGColorSpaceCreateDeviceRGB(), bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue))
        ctx.draw(cg, in: CGRect(x: -CGFloat(cg.width / 2), y: -CGFloat(cg.height / 2), width: CGFloat(cg.width), height: CGFloat(cg.height)))
        return (CGFloat(px[1]) / 255, CGFloat(px[3]) / 255)
    }

    private func shown(_ icon: UIImage, _ scheme: ColorScheme) throws -> (white: CGFloat, alpha: CGFloat) {
        let r = ImageRenderer(content: LogoPicture(icon: icon, size: 40, radius: 10).environment(\.colorScheme, scheme))
        return try middle(XCTUnwrap(r.uiImage))
    }

    func testPlateOnlyWhereThePageSwallowsIt() throws {
        let onDark = try shown(logo(ink), .dark)
        XCTAssertGreaterThan(onDark.white, 0.95)
        XCTAssertGreaterThan(onDark.alpha, 0.95)
        XCTAssertLessThan(try shown(logo(ink), .light).alpha, 0.05)
        XCTAssertLessThan(try shown(logo(paper), .dark).alpha, 0.05)
        let onLight = try shown(logo(paper), .light)
        XCTAssertLessThan(onLight.white, 0.2)
        XCTAssertGreaterThan(onLight.alpha, 0.95)
    }

    /// A menu's row takes a picture only: one for each look.
    func testMenuPictureHasBothLooks() throws {
        let image = WorkspaceTile.menuImage(icon: logo(ink), name: "Ring")
        let asset = try XCTUnwrap(image.imageAsset)
        let dark = asset.image(with: UITraitCollection(userInterfaceStyle: .dark))
        let light = asset.image(with: UITraitCollection(userInterfaceStyle: .light))
        XCTAssertGreaterThan(try middle(dark).white, 0.95)
        XCTAssertLessThan(try middle(light).alpha, 0.05)
        XCTAssertEqual(dark.renderingMode, .alwaysOriginal)
    }
}
