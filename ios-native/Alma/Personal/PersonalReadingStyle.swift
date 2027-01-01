// Optional reading mode for the main personal conversation (#1268).
// Keeps right-aligned user bubbles, removes the assistant bubble chrome so
// long prose and lists breathe across the full column width, gives CJK
// paragraphs extra leading, compacts list indentation, collapses the home
// header to one row when width and text size permit, and fades scrolling
// text cleanly behind the top and bottom chrome.

import SwiftUI

/// Persistence and environment plumbing for Settings → Appearance → Reading mode.
enum PersonalReadingMode {
    static let defaultsKey = "personal.readingMode"

    static var isEnabled: Bool {
        get {
            #if DEBUG
            if let env = ProcessInfo.processInfo.environment["ALMA_DEV_PERSONAL_READING"] {
                return env == "1" || env.lowercased() == "true"
            }
            #endif
            return UserDefaults.standard.bool(forKey: defaultsKey)
        }
        set {
            UserDefaults.standard.set(newValue, forKey: defaultsKey)
        }
    }
}

extension EnvironmentValues {
    /// True when the personal conversation is shown in the wide, frameless
    /// reading layout instead of left-side glass bubbles.
    @Entry var personalReadingMode = false
}

/// Pure typography and layout calculations shared by PlainProse, MarkdownUI,
/// ProseDoc, UserRow and PersonalHomeView's reading header.
enum ReadingTypography: Sendable {
    /// Default bubble-mode line spacing kept unchanged when reading mode is off.
    static let standardLineSpacing: CGFloat = 3

    /// True when the text contains CJK ideographs, kana, hangul, or full-width
    /// CJK punctuation, where denser glyphs benefit from wider line spacing.
    static func containsCJK(_ text: String) -> Bool {
        for scalar in text.unicodeScalars {
            let v = scalar.value
            if (0x4E00...0x9FFF).contains(v)
                || (0x3400...0x4DBF).contains(v)
                || (0xF900...0xFAFF).contains(v)
                || (0x3040...0x30FF).contains(v)
                || (0xAC00...0xD7AF).contains(v)
                || (0x3000...0x303F).contains(v)
                || (0xFF00...0xFFEF).contains(v) {
                return true
            }
        }
        return false
    }

    /// Line spacing for body prose at `bodySize`. Single-line messages are
    /// unaffected visually by line spacing; multi-line CJK prose gets generous
    /// breathing room that scales proportionally with Dynamic Type.
    static func lineSpacing(bodySize: CGFloat, readingMode: Bool, cjk: Bool = true) -> CGFloat {
        guard readingMode else { return standardLineSpacing }
        if cjk {
            return max(5, (bodySize * 0.35).rounded())
        }
        return max(4, (bodySize * 0.24).rounded())
    }

    /// Convenience overload inspecting the text to choose CJK vs Latin leading.
    static func lineSpacing(for text: String, bodySize: CGFloat, readingMode: Bool) -> CGFloat {
        lineSpacing(bodySize: bodySize, readingMode: readingMode, cjk: containsCJK(text))
    }

    /// Minimum marker column width for `PlainProseLayout`.
    /// Bubble mode keeps the historical `1.5 * size` column; reading mode
    /// tightens markers so wrapped lines align closely with the body text
    /// without wasting narrow-screen width.
    static func listMarkerMinWidth(bodySize: CGFloat, ordered: Bool, readingMode: Bool) -> CGFloat {
        guard readingMode else { return (bodySize * 1.5).rounded() }
        if ordered {
            return max(14, (bodySize * 0.9).rounded())
        }
        return max(10, (bodySize * 0.65).rounded())
    }

    /// Horizontal gap between a list marker and its text column.
    static func listMarkerGap(readingMode: Bool) -> CGFloat {
        readingMode ? 6 : 8
    }

    /// Spacing between distinct speaking stages (e.g., an intermediate progress
    /// note and the final answer) in the personal conversation.
    static let stageSpacing: CGFloat = 14

    /// Extra breathing room below the last row so the final line never sits
    /// under the bottom composer fade when scrolled to the bottom.
    static let bottomBreathingInset: CGFloat = 12

    /// Whether the compact single-row reading header should automatically fall
    /// back to a two-row layout for legibility at large accessibility sizes or
    /// very narrow widths.
    static func prefersMultiRowHeader(width: CGFloat, dynamicTypeSize: DynamicTypeSize) -> Bool {
        if dynamicTypeSize.isAccessibilitySize { return true }
        if dynamicTypeSize >= .xxLarge && width < 420 { return true }
        return width < 340
    }
}

/// Frameless, full-column assistant block used in Personal Reading Mode.
/// Keeps generous width for Chinese prose and nested lists while separating
/// intermediate progress stages from the final answer by tone and spacing.
struct PersonalReadingBlock: ViewModifier {
    /// Intermediate progress note before the final reply.
    var isProgress = false
    /// Optional trailing control (e.g. SpeakButton) placed cleanly below the
    /// text so it never overlaps the last line.
    var accessory: AnyView?

    func body(content: Content) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            content
                .foregroundStyle(isProgress ? Theme.Personal.muted : Theme.Personal.ink)
                .frame(maxWidth: .infinity, alignment: .leading)
            if let accessory {
                HStack {
                    accessory
                    Spacer(minLength: 0)
                }
                .padding(.top, 2)
            }
        }
        .padding(.horizontal, 2)
        .padding(.vertical, isProgress ? 2 : 4)
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}

/// Soft top-edge fade behind the compact reading header so scrolled history
/// dissolves gently instead of colliding visually with the header controls.
struct TopPageFade: View {
    let page: Color
    /// Extra distance below the header over which the fade finishes.
    static let tail: CGFloat = 16

    var body: some View {
        VStack(spacing: 0) {
            page
            LinearGradient(stops: [
                .init(color: page, location: 0),
                .init(color: page.opacity(0.92), location: 0.25),
                .init(color: page.opacity(0.65), location: 0.55),
                .init(color: page.opacity(0.25), location: 0.82),
                .init(color: page.opacity(0), location: 1),
            ], startPoint: .top, endPoint: .bottom)
            .frame(height: Self.tail)
        }
        .padding(.bottom, -Self.tail)
        .ignoresSafeArea(edges: [.top, .horizontal])
        .allowsHitTesting(false)
        .accessibilityHidden(true)
    }
}

/// Solid-backed bottom fade behind the reading mode composer so no half-lines
/// peek through under the composer capsule or in the home-indicator strip.
struct BottomReadingFade: View {
    let page: Color
    static let lead: CGFloat = 14
    static let run: CGFloat = 34

    var body: some View {
        VStack(spacing: 0) {
            LinearGradient(stops: [
                .init(color: page.opacity(0), location: 0),
                .init(color: page.opacity(0.28), location: 0.28),
                .init(color: page.opacity(0.72), location: 0.62),
                .init(color: page.opacity(0.95), location: 0.85),
                .init(color: page, location: 1),
            ], startPoint: .top, endPoint: .bottom)
            .frame(height: Self.run)
            page
        }
        .padding(.top, -Self.lead)
        .padding(.bottom, -60)
        .ignoresSafeArea(edges: [.bottom, .horizontal])
        .allowsHitTesting(false)
        .accessibilityHidden(true)
    }
}
