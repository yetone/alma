import SwiftUI

/// The words of a send fly from the composer to where their bubble lands,
/// as one piece of text (ChatGPT does this): the composer clears, the same
/// glyphs lift off, the bubble's pill grows in around them on the way, and
/// they settle exactly where the real bubble is drawn, which then takes
/// their place in the same frame. Nothing fades in, nothing jumps.
///
/// It only draws (`SendFlightLayer`, over the whole chat, composer
/// included); the row stays where layout puts it, hidden while the words
/// fly (`sendFlightTarget`). Both ends go on moving during a flight: the
/// page scrolls to its pin, and the keyboard goes away under it. So each
/// frame asks where the field and the row are drawn at that instant
/// (`SendFlightMark`). A geometry reader won't do: it tells where a layout
/// ends up, a few hundred points ahead of the screen.
///
/// A flight that never finds its bubble (an edit, a send that didn't add
/// a row, a chat closed mid-way) lands on its own: the words never hang.
@MainActor
@Observable
final class SendFlight {
    struct Launch: Equatable {
        let id: Int
        let text: String
        /// The composer's text box, in the window.
        let from: CGRect
        /// The page follows its end, and is about to fall with the keyboard.
        let falls: Bool
    }

    private(set) var launch: Launch?
    /// The row the words land in, hidden until they do.
    private(set) var key: String?
    @ObservationIgnored private var seq = 0
    /// The field the words left.
    @ObservationIgnored private(set) var field: SendFlightOrigin?
    /// The marks in that row's bubble, oldest first. A list may give a row
    /// a new cell mid-flight, and the old one lingers off the page.
    @ObservationIgnored private var marks: [Mark] = []
    /// Where the bubble was last seen: held to if its cell is gone.
    @ObservationIgnored private var seen: Row?

    private struct Mark { weak var view: UIView? }

    /// The bubble, in the window.
    struct Row: Equatable {
        /// Where it is drawn now.
        var drawn: CGRect
        /// Where the layout has it, and it is on its way to.
        var rest: CGRect

        func insetBy(_ d: CGSize) -> Row {
            Row(drawn: drawn.insetBy(dx: d.width, dy: d.height), rest: rest.insetBy(dx: d.width, dy: d.height))
        }
    }

    /// Asked for on each frame of the flight.
    var row: Row? {
        for mark in marks.reversed() {
            if let view = mark.view, view.isOnPage, let drawn = view.drawnFrame {
                seen = Row(drawn: drawn, rest: view.convert(view.bounds, to: nil))
                break
            }
        }
        return seen
    }

    nonisolated init() {}

    /// Words worth flying: typed, not a paste of pages.
    static func flies(_ text: String) -> Bool {
        !text.isEmpty && text.count <= 600 && !UIAccessibility.isReduceMotionEnabled
    }

    /// The composer is sending `text` from `origin`. The send then claims it
    /// for its row (`claim`) in the same turn the row is added.
    func start(text: String, from origin: SendFlightOrigin, falls: Bool = false) {
        guard Self.flies(text), let from = origin.drawn else { return land() }
        seq &+= 1
        let id = seq
        launch = Launch(id: id, text: text, from: from, falls: falls)
        field = origin
        key = nil
        marks = []
        seen = nil
        Task { @MainActor [weak self] in
            // No bubble to fly to: drop the words rather than leave them.
            try? await Task.sleep(for: .milliseconds(450))
            guard let self, self.launch?.id == id else { return }
            if self.row == nil { return self.land(id) }
            try? await Task.sleep(for: .milliseconds(1550))
            self.land(id)
        }
    }

    /// The row `key` shows these words.
    func claim(_ key: String, text: String) {
        guard let launch, self.key == nil, launch.text == text else { return }
        self.key = key
    }

    func hides(_ key: String) -> Bool { launch != nil && self.key == key }

    /// The row's bubble is on the page.
    func found(_ key: String, mark: UIView) {
        guard hides(key), !marks.contains(where: { $0.view === mark }) else { return }
        marks.append(Mark(view: mark))
    }

    /// The row went away mid-flight (the real message replaced the shown
    /// one): the words go with it.
    func vanished(_ key: String) {
        if launch != nil, key == self.key { land() }
    }

    /// The words are down: the row shows in the same frame they go.
    func land(_ id: Int? = nil) {
        guard launch != nil, id == nil || launch?.id == id else { return }
        var t = Transaction()
        t.disablesAnimations = true
        withTransaction(t) {
            launch = nil
            key = nil
            marks = []
            seen = nil
            field = nil
        }
    }
}

/// The flight's bubble: what the row draws around its words.
struct SendFlightBubble {
    var inset: CGSize
    var radius: CGFloat
    var fill: Color
}

extension View {
    /// A sent bubble the words fly into: hidden while they do, and telling
    /// the flight where it is.
    func sendFlightTarget(_ key: String) -> some View {
        modifier(SendFlightTarget(key: key))
    }
}

private struct SendFlightTarget: ViewModifier {
    let key: String
    @Environment(SendFlight.self) private var flight: SendFlight?

    func body(content: Content) -> some View {
        let hidden = flight?.hides(key) == true
        content
            // Never a branch: the row's text stays the same view.
            .opacity(hidden ? 0 : 1)
            .background {
                if hidden { SendFlightMark { flight?.found(key, mark: $0) } }
            }
            .onDisappear { flight?.vanished(key) }
    }
}

/// Draws the flight over the chat. Put it over the view that holds both
/// the conversation and the composer.
struct SendFlightLayer<Words: View>: View {
    let flight: SendFlight
    let bubble: SendFlightBubble
    let words: (String) -> Words
    @State private var origin = SendFlightOrigin()

    init(flight: SendFlight, bubble: SendFlightBubble, @ViewBuilder words: @escaping (String) -> Words) {
        self.flight = flight
        self.bubble = bubble
        self.words = words
    }

    var body: some View {
        ZStack(alignment: .topLeading) {
            SendFlightMark { [origin] in origin.mark = $0 }
            if let launch = flight.launch {
                SendFlightWords(flight: flight, launch: launch, layer: origin, bubble: bubble, words: words(launch.text))
                    .id(launch.id)
            }
        }
        .allowsHitTesting(false)
        .accessibilityHidden(true)
        .onDisappear { flight.land() }
    }
}

private struct SendFlightWords<Words: View>: View {
    let flight: SendFlight
    let launch: SendFlight.Launch
    let layer: SendFlightOrigin
    let bubble: SendFlightBubble
    let words: Words
    @State private var clock = SendFlightClock()

    var body: some View {
        // Driven by the frame clock, not by an animation: an animation
        // started from here only got going a quarter of a second later on
        // the busy frames right after a send (the row laying out, the
        // keyboard going down), so the words sat in the emptied field. The
        // clock moves them from the first frame they are drawn.
        TimelineView(.animation) { context in
            let origin = layer.drawn?.origin ?? .zero
            let field = flight.field?.drawn ?? launch.from
            let row = flight.row?.insetBy(bubble.inset)
            let falls = launch.falls && SendFlightPath.together(field: field, row: row?.drawn)
            let time = clock.tick(context.date.timeIntervalSinceReferenceDate, found: row != nil,
                                  held: falls && field.maxY < launch.from.maxY + 1)
            let box = SendFlightPath.box(time, from: launch.from, field: field, row: falls ? row?.drawn : row?.rest, falls: falls)
            SendFlightFrame(rise: time.rise, box: box.offsetBy(dx: -origin.x, dy: -origin.y), bubble: bubble, words: words)
                .onChange(of: time.landed) { _, landed in
                    if landed { flight.land(launch.id) }
                }
        }
    }
}

/// The flight's time, a frame at a time. It keeps to the clock through
/// the long frames right after a send (the keyboard going down holds the
/// main thread for most of a hundred milliseconds), so the words arrive on
/// time rather than stopping dead and starting again; only a frame longer
/// than that counts short, so a real stall never jumps them home.
final class SendFlightClock {
    private var last: TimeInterval?
    private var flown: TimeInterval = 0
    /// When the bubble was found, in flown time; nil before.
    private var foundAt: TimeInterval?
    /// The flight had barely begun when the bubble was found: no blend.
    private var foundAtStart = false
    /// When the words were let go of the field's line, in flown time.
    private var riseAt: TimeInterval?

    /// The longest the words wait for the field to start falling.
    static let patience: TimeInterval = 0.2

    /// How far along each part of the way is, 0 to 1.
    struct Time: Equatable {
        /// Over to the bubble's side.
        var across: CGFloat = 0
        /// From the field's line to the bubble's.
        var rise: CGFloat = 0
        /// From the guessed end over to the bubble once it is found.
        var joined: CGFloat = 0

        var landed: Bool { across >= 1 && rise >= 1 && joined >= 1 }
    }

    /// Fast, without overshoot: measured off ChatGPT's recording, ~55% of
    /// the way at 100ms and ~94% at 250ms (a critically damped spring,
    /// response 0.34s).
    static func spring(_ t: TimeInterval, response: Double) -> CGFloat {
        let w = 2 * Double.pi / response * t
        return CGFloat(1 - (1 + w) * exp(-w))
    }

    /// `held`: the words keep to the field's line for now. A bubble that
    /// rests right above a field about to fall is below where the words
    /// are, so rising to it first only to come down with the page looked
    /// like a stumble: they go across, and up once the page is falling.
    func tick(_ now: TimeInterval, found: Bool, held: Bool = false) -> Time {
        if let last { flown += min(max(now - last, 0), 0.05) }
        last = now
        if riseAt == nil {
            if !held { riseAt = flown } else if flown >= Self.patience { riseAt = flown }
        }
        var time = Time(across: Self.progress(flown, response: 0.34),
                        rise: riseAt.map { Self.progress(flown - $0, response: 0.34) } ?? 0)
        guard found else { return time }
        if foundAt == nil {
            foundAt = flown
            foundAtStart = time.rise < 0.02
        }
        // Moving the end over in time, not at once, keeps the words' place
        // continuous when the bubble is found mid-flight.
        time.joined = foundAtStart ? 1 : Self.progress(flown - (foundAt ?? flown), response: 0.18)
        return time
    }

    private static func progress(_ t: TimeInterval, response: Double) -> CGFloat {
        let p = spring(t, response: response)
        return p > 0.998 ? 1 : p
    }
}

/// Where the words' box is, for how far along they are. All in the window.
enum SendFlightPath {
    /// The least the words end above the field.
    static let gap: CGFloat = 16

    /// Whether the bubble rests right above the field, so that the two go
    /// down as one. The first messages of a conversation are far above it,
    /// and stay where they are.
    static func together(field: CGRect, row: CGRect?) -> Bool {
        row.map { $0.maxY > field.minY - 120 } ?? true
    }

    /// `from`: the box they left. `field`: the field as drawn now, emptied
    /// and maybe on its way down. `row`: the bubble's words as drawn now.
    /// `falls`: field and bubble are going down together, and the words
    /// with them. Off to a bubble at the top they start from where they
    /// were: carried down by the field they dipped before they rose.
    static func box(_ time: SendFlightClock.Time, from: CGRect, field: CGRect, row: CGRect?, falls: Bool) -> CGRect {
        // By the field's foot, and only down: while a long draft clears the
        // field is drawn a line up for a frame, and the words hopped with it.
        let start = falls ? from.offsetBy(dx: 0, dy: max(0, field.maxY - from.maxY)) : from
        // Until the bubble is known, a guess straight above the field.
        let guess = start.offsetBy(dx: 0, dy: -(from.height + 96))
        var end = guess
        if let row {
            // Never below the field: a new row is first laid out at the end
            // of the list, under the keyboard, and only then scrolled up
            // into place. Aiming at it there, the words sank behind the
            // keyboard and were gone for a moment. The field as it is now,
            // so this falls with it and never holds the words up.
            let y = min(row.minY, field.minY - row.height - gap)
            let j = time.joined
            end = CGRect(x: guess.minX + (row.minX - guess.minX) * j,
                         y: guess.minY + (y - guess.minY) * j,
                         width: from.width + (row.width - from.width) * j,
                         height: row.height)
        }
        // Across leads up: the words swing over to the bubble's side early,
        // then rise (as in ChatGPT's).
        let across = 1 - pow(1 - time.across, 3)
        return CGRect(x: start.minX + (end.minX - start.minX) * across,
                      y: start.minY + (end.minY - start.minY) * time.rise,
                      width: max(1, end.width), height: end.height)
    }
}

private struct SendFlightFrame<Words: View>: View {
    let rise: CGFloat
    let box: CGRect
    let bubble: SendFlightBubble
    let words: Words

    var body: some View {
        // The pill comes in round the words once they are under way, and
        // has its full padding by the time they arrive.
        let grow = Self.smoothstep(0.3, 0.8, rise)
        let shown = Self.smoothstep(0.25, 0.6, rise)
        let inset = CGSize(width: bubble.inset.width * grow, height: bubble.inset.height * grow)
        words
            .frame(width: box.width, alignment: .leading)
            .fixedSize(horizontal: false, vertical: true)
            .padding(.horizontal, inset.width)
            .padding(.vertical, inset.height)
            .background(bubble.fill.opacity(shown), in: RoundedRectangle(cornerRadius: bubble.radius, style: .continuous))
            .offset(x: box.minX - inset.width, y: box.minY - inset.height)
    }

    static func smoothstep(_ a: CGFloat, _ b: CGFloat, _ x: CGFloat) -> CGFloat {
        let t = min(max((x - a) / (b - a), 0), 1)
        return t * t * (3 - 2 * t)
    }
}

/// Where a text field's words are, for a flight to start from. Read only
/// while one flies, so it never re-renders anything.
@MainActor
final class SendFlightOrigin {
    fileprivate(set) weak var mark: UIView?

    nonisolated init() {}

    /// The frame on screen now, in the window; nil when it isn't on one.
    var drawn: CGRect? { mark?.drawnFrame }
}

extension View {
    /// Tells `origin` where this view is drawn.
    func sendFlightOrigin(_ origin: SendFlightOrigin) -> some View {
        background(SendFlightMark { origin.mark = $0 })
    }
}

/// An empty view the size of what it lies behind, to ask where that is.
private struct SendFlightMark: UIViewRepresentable {
    let made: (UIView) -> Void

    func makeUIView(context: Context) -> UIView {
        let view = UIView()
        view.isUserInteractionEnabled = false
        made(view)
        return view
    }

    func updateUIView(_ view: UIView, context: Context) { made(view) }
}

extension UIView {
    /// In a window, and not in a cell a list has put aside.
    fileprivate var isOnPage: Bool {
        guard window != nil else { return false }
        return sequence(first: self, next: \.superview).allSatisfy { !$0.isHidden }
    }

    /// The frame on screen in this instant, in the window: part of the way,
    /// while an animation takes the view (or anything it is in) somewhere.
    /// nil before it has a size or a window.
    var drawnFrame: CGRect? {
        guard let window, bounds.width > 1 else { return nil }
        let own = layer.presentation() ?? layer
        return own.convert(own.bounds, to: window.layer.presentation() ?? window.layer)
    }
}
