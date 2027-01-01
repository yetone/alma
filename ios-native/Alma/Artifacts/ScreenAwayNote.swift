// The computer's page while its picture is somewhere else, floating in the
// system's Picture in Picture: a calm word saying where, and one button that
// brings it back. The page itself stays as it was underneath, out of sight
// and out of reach.

import SwiftUI

struct ScreenAwayNote: ViewModifier {
    let live: ScreenLiveModel
    let onClose: () -> Void

    private var away: Bool { SystemPiP.shared.shows(live) }

    func body(content: Content) -> some View {
        content
            .opacity(away ? 0 : 1)
            .allowsHitTesting(!away)
            .accessibilityHidden(away)
            .overlay {
                if away {
                    ScreenAwayCard(live: live, symbol: "pip", text: "Showing in Picture in Picture",
                                   onBack: { SystemPiP.shared.bringBack() }, onClose: onClose)
                        .transition(.opacity)
                }
            }
            .animation(.timingCurve(0.23, 1, 0.32, 1, duration: 0.2), value: away)
            #if DEBUG
            .overlay(alignment: .topLeading) { if SystemPiP.supported || ScreenWindow.supported { ScreenAwayProbe(live: live) } }
            #endif
    }
}

/// The word itself, in the page's place: where the picture is, and the
/// one button that has it back. Closing the page leaves the picture there.
struct ScreenAwayCard: View {
    let live: ScreenLiveModel
    let symbol: String
    let text: LocalizedStringKey
    let onBack: () -> Void
    let onClose: () -> Void

    var body: some View {
        ZStack(alignment: .topLeading) {
            Color.black.ignoresSafeArea()
            VStack(spacing: 20) {
                VStack(spacing: 12) {
                    Image(systemName: symbol)
                        .font(.largeTitle.weight(.light))
                        .foregroundStyle(Theme.Text.secondary)
                        .accessibilityHidden(true)
                    Text(text)
                        .font(.subheadline)
                        .foregroundStyle(Theme.Palette.foreground2)
                        .multilineTextAlignment(.center)
                        .accessibilityIdentifier("screen.away")
                }
                Button {
                    Haptics.selection()
                    onBack()
                } label: {
                    Text("Bring Back")
                        .font(.subheadline.weight(.semibold))
                        .padding(.horizontal, 18)
                        .frame(height: 40)
                        .contentShape(Capsule())
                }
                .buttonStyle(.pressable)
                .foregroundStyle(Theme.Text.primary)
                .floatingChrome(Capsule(), interactive: false)
                .accessibilityIdentifier("screen.bringBack")
            }
            .padding(.horizontal, 32)
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            Button(action: onClose) {
                Image(systemName: "xmark")
                    .font(.footnote.weight(.semibold))
                    .frame(width: 36, height: 36)
                    .contentShape(Circle())
            }
            .buttonStyle(.pressable)
            .foregroundStyle(Theme.Text.primary)
            .floatingChrome(Circle(), interactive: false)
            .padding(.leading, 14)
            .padding(.top, 8)
            .accessibilityLabel("Close")
            .accessibilityIdentifier("screen.away.close")
        }
        // Black in either look, as the page with the picture is.
        .environment(\.colorScheme, .dark)
        .preferredColorScheme(.dark)
    }
}

#if DEBUG
/// For UI tests: the floating window's state, the app's windows, and what the computer was
/// asked about the picture's size and quality.
struct ScreenAwayProbe: View {
    let live: ScreenLiveModel

    var body: some View {
        TimelineView(.periodic(from: .now, by: 0.5)) { _ in
            Color.clear.frame(width: 1, height: 1)
                .accessibilityElement()
                .accessibilityIdentifier("screen.pipProbe")
                .accessibilityLabel(Text(verbatim: SystemPiP.shared.debugLine + " " + ScreenWindow.shared.debugLine(live) + " asked=" + asked))
                .allowsHitTesting(false)
        }
    }

    private var asked: String {
        live.debugQuality.sorted { $0.key < $1.key }.map { "\($0.key):\($0.value)" }.joined(separator: " ")
    }
}
#endif
