import SwiftUI
import UIKit

/// The paragraph a hold landed on, so Select Text opens with it already
/// selected: what you held is mostly what you want, and picking it out of
/// the whole message again was the long way round (X: @heyiwei5).
///
/// A message doesn't know where its paragraphs are, and asking each one to
/// keep saying so would cost every scroll. They are asked only when Select
/// Text is chosen, for the moment it takes to answer.
@MainActor @Observable
final class HeldPassage {
    static let shared = HeldPassage()

    /// How a view's words are cut into passages.
    enum Cut {
        /// One paragraph, or a block taken whole.
        case whole
        /// Plain words, a passage to a line.
        case lines
        /// Markdown, a passage to a line of it.
        case markdown
        /// A table's Markdown, taken whole.
        case table
    }

    struct Seen {
        let frame: CGRect
        let text: String
        let cut: Cut
    }

    /// Where the finger was, while the paragraphs on screen are to say where
    /// they are; nil the rest of the time.
    private(set) var asking: CGPoint?
    @ObservationIgnored private var seen: [Seen] = []
    /// For the page about to open, the likeliest first.
    @ObservationIgnored private var found: [String] = []

    /// Long enough for the rows to be laid out once more, too short to see.
    private static let wait = Duration.milliseconds(60)

    /// Finds what was held, then opens the page.
    func find(then open: @escaping () -> Void) {
        found = []
        guard asking == nil, let point = HoldWatch.point else { return open() }
        seen = []
        ask(point)
        Task {
            try? await Task.sleep(for: Self.wait)
            found = Self.nearest(seen, to: point)
            seen = []
            ask(nil)
            open()
        }
    }

    private func ask(_ point: CGPoint?) {
        var still = Transaction()
        still.disablesAnimations = true
        withTransaction(still) { asking = point }
    }

    func says(_ one: Seen) { if asking != nil { seen.append(one) } }

    /// The held passage in the page's text, asked for once.
    func take(in shown: String) -> NSRange? {
        defer { found = [] }
        return found.lazy.compactMap { Self.range(of: $0, in: shown) }.first
    }

    // MARK: Finding

    /// Past this far from any words, nothing was held.
    nonisolated static let reach: CGFloat = 24

    /// The passages under `point` and next to it. A block's own paragraph
    /// says more than the block around it: the smaller comes first.
    static func nearest(_ seen: [Seen], to point: CGPoint) -> [String] {
        func off(_ f: CGRect) -> CGFloat { max(f.minY - point.y, point.y - f.maxY, 0) }
        // A short line's frame ends with its words: to the right of it counts.
        return seen.filter { off($0.frame) <= reach && $0.frame.minX - reach <= point.x }
            .sorted { (off($0.frame), $0.frame.height) < (off($1.frame), $1.frame.height) }
            .prefix(6)
            .map { passage(of: $0, at: point) }
            .filter { !$0.isEmpty }
    }

    static func passage(of one: Seen, at point: CGPoint) -> String {
        let y = point.y - one.frame.minY
        switch one.cut {
        case .whole:
            return one.text
        case .table:
            return SelectableText.styled(one.text).string
        case .lines:
            let plain = NSAttributedString(string: one.text, attributes: [.font: UIFont.almaBody])
            return line(of: plain, at: y, width: one.frame.width)
        case .markdown:
            return line(of: SelectableText.styled(one.text), at: y, width: one.frame.width, height: one.frame.height)
        }
    }

    /// The line of `text` that is `y` down a view `width` wide. With a
    /// `height` the text is taken to fill it: a page's own spacing is not
    /// the chat's.
    static func line(of text: NSAttributedString, at y: CGFloat, width: CGFloat, height: CGFloat? = nil) -> String {
        let all = text.string as NSString
        guard all.range(of: "\n").location != NSNotFound, width > 0 else { return text.string }
        let storage = NSTextStorage(attributedString: text), layout = NSLayoutManager()
        let box = NSTextContainer(size: CGSize(width: width, height: .greatestFiniteMagnitude))
        box.lineFragmentPadding = 0
        layout.addTextContainer(box)
        storage.addLayoutManager(layout)
        layout.ensureLayout(for: box)
        let used = layout.usedRect(for: box).height
        let at = CGPoint(x: 1, y: max(0, min(height.map { $0 > 0 ? y / $0 * used : y } ?? y, used - 1)))
        let c = layout.characterIndexForGlyph(at: layout.glyphIndex(for: at, in: box))
        return all.substring(with: all.paragraphRange(for: NSRange(location: min(c, all.length - 1), length: 0)))
            .trimmingCharacters(in: .whitespacesAndNewlines)
    }

    /// Where `passage` is in `shown`, going by the letters alone: lines that
    /// wrap in the source are one paragraph in the chat and several here.
    /// A passage with a paragraph to itself comes before the same words
    /// within another.
    nonisolated static func range(of passage: String, in shown: String) -> NSRange? {
        let (needle, _) = letters(passage), (hay, at) = letters(shown)
        guard needle.length > 0, needle.length <= hay.length else { return nil }
        let page = shown as NSString
        var first: NSRange?
        var from = 0
        while from + needle.length <= hay.length {
            let r = hay.range(of: needle as String, options: .literal, range: NSRange(location: from, length: hay.length - from))
            guard r.location != NSNotFound else { break }
            let a = at[r.location], b = at[NSMaxRange(r) - 1] + 1
            let whole = NSRange(location: a, length: b - a)
            if first == nil { first = whole }
            if stands(whole, in: page) { return whole }
            from = r.location + 1
        }
        return first
    }

    /// Nothing but a list's or a quote's marker before it on its line, and
    /// nothing after.
    nonisolated private static func stands(_ r: NSRange, in page: NSString) -> Bool {
        let lines = page.lineRange(for: r)
        let before = page.substring(with: NSRange(location: lines.location, length: r.location - lines.location))
        let after = page.substring(with: NSRange(location: NSMaxRange(r), length: NSMaxRange(lines) - NSMaxRange(r)))
        return after.allSatisfy(\.isWhitespace) && before.allSatisfy { $0.isWhitespace || $0.isNumber || "-*+•>.)[]x#|".contains($0) }
    }

    /// `text` without its spaces, and where each letter was (UTF-16).
    nonisolated private static func letters(_ text: String) -> (NSString, [Int]) {
        var units: [UInt16] = [], at: [Int] = []
        for (i, u) in text.utf16.enumerated() {
            switch u {
            // Spaces of any width, line ends, and the place of an icon.
            case 0x09...0x0D, 0x20, 0xA0, 0x2000...0x200D, 0x2028, 0x2029, 0x202F, 0x3000, 0xFEFF, 0xFFFC: continue
            default: units.append(u); at.append(i)
            }
        }
        return (NSString(characters: units, length: units.count), at)
    }
}

/// Says where these words are while a held passage is being found.
private struct HeldPlace: View {
    let text: () -> String
    let cut: HeldPassage.Cut
    @Environment(\.isLifted) private var isLifted

    var body: some View {
        if !isLifted {
            GeometryReader { g in
                Color.clear.onAppear { HeldPassage.shared.says(.init(frame: g.frame(in: .global), text: text(), cut: cut)) }
            }
        }
    }
}

extension EnvironmentValues {
    /// The message as its menu lifts it: the same words over the chat's
    /// own, in other places.
    @Entry var isLifted = false
}

extension View {
    /// These words may be what a hold landed on. Costs a look at one value
    /// until somebody asks. `standing`: for a block that keeps its own state
    /// (a scroll, a fold), which stays the same view while it is asked.
    @ViewBuilder
    func heldPlace(_ cut: HeldPassage.Cut, standing: Bool = false, _ text: @escaping () -> String) -> some View {
        if standing {
            background { if HeldPassage.shared.asking != nil { HeldPlace(text: text, cut: cut) } }
        } else if HeldPassage.shared.asking != nil {
            background { HeldPlace(text: text, cut: cut) }
        } else {
            self
        }
    }
}

/// Remembers where the last hold began. It only watches: nothing that
/// takes the touch is held up or kept from it.
final class HoldWatch: UIGestureRecognizer {
    /// Where the last hold began, in its window.
    @MainActor private(set) static var point: CGPoint?
    /// A menu opens after half a second; a tap in it is over well before.
    private static let long: TimeInterval = 0.35
    private static let slop: CGFloat = 12

    private var finger: UITouch?
    private var from = CGPoint.zero
    private var timer: Timer?

    /// On each of the app's windows, once.
    static func watch() {
        for window in AppScenes.mains.flatMap(\.windows) where !(window.gestureRecognizers ?? []).contains(where: { $0 is HoldWatch }) {
            window.addGestureRecognizer(HoldWatch())
        }
    }

    init() {
        super.init(target: nil, action: nil)
        cancelsTouchesInView = false
        delaysTouchesBegan = false
        delaysTouchesEnded = false
    }

    override func canPrevent(_ other: UIGestureRecognizer) -> Bool { false }
    override func canBePrevented(by other: UIGestureRecognizer) -> Bool { false }

    override func touchesBegan(_ touches: Set<UITouch>, with event: UIEvent) {
        guard finger == nil, let touch = touches.first, !Self.inMenu(touch.view) else { return }
        finger = touch
        from = touch.location(in: nil)
        // A right click asks for the menu at once.
        if event.buttonMask.contains(.secondary) { return held() }
        // In the common modes: the run loop is tracking while a finger is down.
        let t = Timer(timeInterval: Self.long, repeats: false) { [weak self] _ in
            MainActor.assumeIsolated { self?.held() }
        }
        RunLoop.main.add(t, forMode: .common)
        timer = t
    }

    override func touchesMoved(_ touches: Set<UITouch>, with event: UIEvent) {
        guard timer != nil, let finger, touches.contains(finger) else { return }
        let to = finger.location(in: nil)
        guard hypot(to.x - from.x, to.y - from.y) > Self.slop else { return }
        // A scroll: what was held before it is somewhere else now.
        quit()
        Self.point = nil
    }

    override func touchesEnded(_ touches: Set<UITouch>, with event: UIEvent) { lifted(touches) }
    override func touchesCancelled(_ touches: Set<UITouch>, with event: UIEvent) { lifted(touches) }

    override func reset() {
        quit()
        finger = nil
    }

    /// The menu lies in the same window: a slow tap on its item, or a
    /// scroll of it, is not a hold on the words below.
    private static func inMenu(_ view: UIView?) -> Bool {
        sequence(first: view, next: { $0?.superview }).contains { $0.map { NSStringFromClass(type(of: $0)).contains("ContextMenu") } ?? false }
    }

    private func held() {
        quit()
        Self.point = from
    }

    private func lifted(_ touches: Set<UITouch>) {
        guard let finger, touches.contains(finger) else { return }
        quit()
        self.finger = nil
        state = .failed
    }

    private func quit() {
        timer?.invalidate()
        timer = nil
    }
}
