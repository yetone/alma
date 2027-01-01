// A sheet's bar: ⋯, its sections (Files · Changes · Terminal …) and Done.
// The sections stand between the two buttons, where a title that says what
// the page under it already said took a row of its own. Where the labels
// don't fit there (a narrow phone, longer words) they stand in a row under
// the bar as they always did, and the title stays.
//
// An iPhone Duo's bar runs down its right edge. The sections are then the
// one row over the page: no title above them, and what else the bar has
// (Done, ⋯, a section's own buttons, see `sectionsBesideRail`) stands on
// the rail, where there is room to spare.

import SwiftUI

extension View {
    /// `detail`: a longer label, for a segment with room for it. `options`:
    /// what ⋯ lists.
    func sectionBar<Tab: Hashable, Options: View>(_ selection: Binding<Tab>, tabs: [Tab], label: @escaping (Tab) -> String,
                                                  detail: ((Tab) -> String)? = nil, title: String, done: @escaping () -> Void,
                                                  @ViewBuilder options: @escaping () -> Options) -> some View {
        modifier(SectionBar(selection: selection, tabs: tabs, label: label, detail: detail ?? label, title: title, done: done, options: options))
    }
}

extension EnvironmentValues {
    /// The sections stand beside a Duo's rail: a section puts its own
    /// buttons there instead of a row of them over its page.
    @Entry var sectionsBesideRail = false
}

/// What the sections need and what the bar has for them.
enum SectionBarFit {
    /// Clear of the words, each side of a segment.
    static let inset: CGFloat = 6
    /// Wider than this a segment is only further to reach.
    static let widest: CGFloat = 88

    /// The segments are all as wide as the longest label asks for.
    static func needed(_ labels: [String]) -> CGFloat {
        let font = UIFont.systemFont(ofSize: 13, weight: .semibold)
        let longest = labels.map { ($0 as NSString).size(withAttributes: [.font: font]).width }.max() ?? 0
        return CGFloat(labels.count) * (longest.rounded(.up) + 2 * inset)
    }

    static func width(count: Int, room: CGFloat) -> CGFloat {
        max(0, min(room, CGFloat(count) * widest))
    }

    /// The room between ⋯ and Done on a page this wide, before the bar has
    /// been measured. The camera and the status icons of an opened-out
    /// iPhone Duo stand in the bar's own row and take its end.
    static func likelyRoom(page: CGFloat, done: String, duo: Bool) -> CGFloat {
        let word = (done as NSString).size(withAttributes: [.font: UIFont.systemFont(ofSize: 17, weight: .semibold)]).width
        let sides: CGFloat = 16 + 44 + 16 + 16 + (word.rounded(.up) + 32) + 16
        return max(0, page - sides - (duo && page > 600 ? 145 : 0))
    }

    /// The room last measured, by the page's width: the next page starts out
    /// the way it will stay.
    @MainActor static var measured: [Int: CGFloat] = [:]
}

private struct SectionBar<Tab: Hashable, Options: View>: ViewModifier {
    @Binding var selection: Tab
    let tabs: [Tab]
    let label: (Tab) -> String
    let detail: (Tab) -> String
    let title: String
    let done: () -> Void
    @ViewBuilder let options: () -> Options
    @State private var page: CGFloat = RailProbe.activeWindow?.bounds.width ?? 0
    /// The bar's own answer for this width.
    @State private var room: CGFloat?
    @State private var rail = OrientationLock.isDuo && RailProbe.windowHasRail

    private var available: CGFloat {
        room ?? SectionBarFit.measured[Int(page)]
            ?? SectionBarFit.likelyRoom(page: page, done: String(localized: "Done"), duo: OrientationLock.isDuo)
    }

    private var inBar: Bool { !rail && SectionBarFit.needed(tabs.map(label)) <= available }

    func body(content: Content) -> some View {
        content
            .environment(\.sectionsBesideRail, rail)
            .safeAreaInset(edge: .top, spacing: 0) {
                if !inBar {
                    picker(detail)
                        .padding(.horizontal, Theme.Spacing.gutter)
                        // With no bar over it a sheet still keeps 16pt clear.
                        .padding(.top, rail ? 0 : 6)
                        .padding(.bottom, 8)
                        .background(Theme.Surface.background)
                }
            }
            .navigationTitle(rail ? "" : title)
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                if rail { railButtons } else { barButtons }
                if inBar {
                    if #available(iOS 26.0, *) {
                        ToolbarItem(placement: .principal) { barPicker }.sharedBackgroundVisibility(.hidden)
                    } else {
                        ToolbarItem(placement: .principal) { barPicker }
                    }
                }
            }
            .background { if OrientationLock.isDuo { RailProbe(rail: $rail) } }
            .onGeometryChange(for: CGFloat.self) { $0.size.width } action: { w in
                guard w > 0, w != page else { return }
                page = w
                room = nil
            }
    }

    @ToolbarContentBuilder
    private var barButtons: some ToolbarContent {
        ToolbarItem(placement: .topBarLeading) { optionsMenu }
        ToolbarItem(placement: .topBarTrailing) {
            Button("Done", action: done).fontWeight(.semibold)
        }
    }

    /// A word keeps a row over the page for itself: on the rail Done is a
    /// cross. It stays however short the keyboard leaves the rail, and ⋯ is
    /// the menu the system folds the rest into.
    @ToolbarContentBuilder
    private var railButtons: some ToolbarContent {
        #if compiler(>=6.4)
        if #available(iOS 27.0, *) {
            ToolbarItem(placement: .topBarTrailing) { cross }.visibilityPriority(.high)
            ToolbarOverflowMenu { options() }
        } else {
            plainRailButtons
        }
        #else
        plainRailButtons
        #endif
    }

    @ToolbarContentBuilder
    private var plainRailButtons: some ToolbarContent {
        ToolbarItem(placement: .topBarTrailing) { cross }
        ToolbarItem(placement: .topBarTrailing) { optionsMenu }
    }

    private var cross: some View {
        Button(action: done) { Label("Done", systemImage: "xmark") }
    }

    private var optionsMenu: some View {
        Menu { options() } label: { Label("Options", systemImage: "ellipsis.circle") }
    }

    private var barPicker: some View {
        let fits = SectionBarFit.needed(tabs.map(detail)) <= available
        // A width of its own: the bar keeps a title as wide as it first came.
        return picker(fits ? detail : label)
            .frame(width: SectionBarFit.width(count: tabs.count, room: available))
            .background(TitleRoom { measured in
                guard let measured, measured != room else { return }
                room = measured
                // Not one read while the window is turning.
                if let window = RailProbe.activeWindow?.bounds.width, abs(window - page) < 1 {
                    SectionBarFit.measured[Int(page)] = measured
                }
            })
    }

    private func picker(_ text: @escaping (Tab) -> String) -> some View {
        Picker("Section", selection: $selection) {
            ForEach(tabs, id: \.self) { Text(text($0)).tag($0) }
        }
        .pickerStyle(.segmented)
    }
}
