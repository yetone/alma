import ObjectiveC
import SwiftUI
import UIKit

/// How a project's logo stands on the page. Most are drawn as they are; a
/// black mark with nothing behind it is gone on a dark page, and a white one
/// on a light page, so there it gets a plate. The desktop (hds_logo_tone.go)
/// and Android (LogoTone.kt) decide the same way.
enum LogoTone: Int {
    /// Reads on either.
    case plain
    /// Needs a light page.
    case black
    /// Needs a dark page.
    case white

    /// The ground a logo of this tone needs on a dark or light page.
    func plate(dark: Bool) -> UIColor? {
        switch self {
        case .black where dark: .white
        case .white where !dark: UIColor(red: 28 / 255, green: 28 / 255, blue: 30 / 255, alpha: 1)
        default: nil
        }
    }

    /// The part of the square a logo on a plate takes.
    static let inset: CGFloat = 0.76

    /// A logo that covers its square brings its own ground. Of the others,
    /// one with next to nothing (3%) lighter than a dark grey is black, one
    /// with next to nothing darker than a light grey is white.
    static func of(_ image: UIImage) -> LogoTone {
        guard let cg = image.cgImage else { return .plain }
        let n = 48
        var px = [UInt8](repeating: 0, count: n * n * 4)
        let drawn = px.withUnsafeMutableBytes { buf -> Bool in
            guard let ctx = CGContext(data: buf.baseAddress, width: n, height: n, bitsPerComponent: 8, bytesPerRow: n * 4,
                                      space: CGColorSpaceCreateDeviceRGB(), bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue) else { return false }
            ctx.interpolationQuality = .medium
            ctx.draw(cg, in: CGRect(x: 0, y: 0, width: n, height: n))
            return true
        }
        guard drawn else { return .plain }
        var cover = 0.0, light = 0.0, dark = 0.0
        for i in stride(from: 0, to: px.count, by: 4) where px[i + 3] > 0 {
            let a = Double(px[i + 3])
            let l = (0.2126 * Double(px[i]) + 0.7152 * Double(px[i + 1]) + 0.0722 * Double(px[i + 2])) / a
            cover += a / 255
            if l > 0.35 { light += a / 255 }
            if l < 0.65 { dark += a / 255 }
        }
        if cover == 0 || cover > 0.9 * Double(n * n) { return .plain }
        if light < 0.03 * cover { return .black }
        if dark < 0.03 * cover { return .white }
        return .plain
    }
}

extension UIImage {
    nonisolated(unsafe) private static var toneKey: UInt8 = 0

    /// Worked out once for each picture, and kept with it.
    @MainActor var logoTone: LogoTone {
        if let n = objc_getAssociatedObject(self, &Self.toneKey) as? Int { return LogoTone(rawValue: n) ?? .plain }
        let t = LogoTone.of(self)
        objc_setAssociatedObject(self, &Self.toneKey, t.rawValue, .OBJC_ASSOCIATION_RETAIN_NONATOMIC)
        return t
    }
}

/// A project's logo in a square of `size`, on a plate where the page would
/// swallow it.
struct LogoPicture: View {
    let icon: UIImage
    let size: CGFloat
    let radius: CGFloat
    @Environment(\.colorScheme) private var scheme

    var body: some View {
        let plate = icon.logoTone.plate(dark: scheme == .dark)
        let side = plate == nil ? size : size * LogoTone.inset
        Image(uiImage: icon)
            .resizable()
            .interpolation(.high)
            .scaledToFit()
            .frame(width: side, height: side)
            .frame(width: size, height: size)
            .background(plate.map { Color(uiColor: $0) } ?? .clear)
            .clipShape(RoundedRectangle(cornerRadius: radius, style: .continuous))
    }
}
