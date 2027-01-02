// What the system's Picture in Picture of a computer's screen is doing,
// and what each thing that happens to it asks for. Values in, effects out:
// SystemPiP carries them out, and the rules are tested with no video, no
// system window and no computer.

nonisolated struct SystemPiPState: Equatable, Sendable {
    enum Phase: Equatable, Sendable {
        case off
        /// Asked for; the system has not put the picture up yet.
        case starting
        /// The picture floats, and the page it came from shows its note.
        case on
        /// On its way back into the page, which is up again already.
        case closing
    }

    enum Event: Equatable, Sendable {
        case press
        /// The picture leaves the page.
        case started
        case failed
        /// "Bring Back" on the page.
        case bringBack
        /// The floating window's own button back to the app.
        case restoreAsked
        /// Gone: brought back, or closed with its X.
        case stopped
        case enteredBackground, leftBackground
    }

    enum Effect: Equatable, Sendable {
        /// Keep the stream and its sound for the floating picture, and let go.
        case hold, release
        /// Ask the system to put the picture up, and to take it down.
        case start, stop
        /// Ask the computer for a picture of the window's size, and for
        /// the page's own again.
        case small(Bool)
        /// Put the page it came from back on screen.
        case showPage
        /// Nobody sees the picture any more: the computer may slow down.
        case tellBackground
        /// Closed by hand. Out of sight of its page, the stream ends with it.
        case closed
        case sayFailed
    }

    private(set) var phase = Phase.off
    private(set) var inBackground = false

    /// The stream is the floating picture's to keep: the app going to the
    /// background must not slow it.
    var keepsStream: Bool { phase != .off }

    mutating func handle(_ event: Event) -> [Effect] {
        switch (event, phase) {
        case (.press, .off):
            phase = .starting
            return [.hold, .start]
        case (.started, .starting):
            phase = .on
            return [.small(true)]
        case (.failed, .starting):
            return end([.release, .sayFailed])
        case (.failed, .on):
            return end([.small(false), .release, .sayFailed])
        case (.bringBack, .on):
            phase = .closing
            return [.showPage, .stop]
        case (.restoreAsked, .on):
            phase = .closing
            return [.showPage]
        case (.stopped, .starting):
            return end([.release])
        case (.stopped, .on):
            phase = .off
            return [.small(false), .release, .closed]
        case (.stopped, .closing):
            return end([.small(false), .release])
        case (.enteredBackground, _):
            inBackground = true
            return []
        case (.leftBackground, _):
            inBackground = false
            return []
        default:
            // A late word about something that is over (a stop that asks
            // for the page "Bring Back" already showed).
            return []
        }
    }

    private mutating func end(_ effects: [Effect]) -> [Effect] {
        phase = .off
        return inBackground ? effects + [.tellBackground] : effects
    }
}
