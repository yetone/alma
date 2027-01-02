// What a phone folds the strips over a herdr chat's composer into while
// there is more than one: the swarm, the squad or the threads it leads, and
// its tasks, each its glyph and its number, in one glass pill on the
// working bar's line. Four bars stood over the composer before, and took a
// third of the screen (GitHub: alma-releases#1177).

import SwiftUI

enum AgentStrips {
    /// One thing the pill says: what it is, its number, and whether it
    /// waits on the person.
    struct Part: Equatable {
        enum Kind: Equatable { case tasks, swarm, legion, lead }
        let kind: Kind
        let words: String
        /// How far it got (the tasks' ring).
        var fraction: Double? = nil
        var needsYou = false
        /// What VoiceOver reads.
        let label: String
    }

    static func parts(plan: AgentPlan?, swarm: SwarmSnapshot?, legion: LegionOpView?, lead: LeadLinks?) -> [Part] {
        var out: [Part] = []
        if let plan, !plan.steps.isEmpty {
            let n = plan.steps.count
            out.append(Part(kind: .tasks, words: "\(plan.done)/\(n)", fraction: Double(plan.done) / Double(n),
                            label: String(localized: "Tasks, \(plan.done) of \(n) done")))
        }
        if let swarm {
            let live = swarm.members.filter { !$0.isKilled }.count
            out.append(Part(kind: .swarm, words: "\(live)", needsYou: swarm.needsYou, label: swarm.title))
        }
        if let legion {
            out.append(Part(kind: .legion, words: "\(legion.members.count)", needsYou: legion.needsYou > 0 || legion.awaitsGo,
                            label: Legion.summary(legion)))
        } else if let lead {
            out.append(Part(kind: .lead, words: lead.shown.isEmpty ? "" : "\(lead.shown.count)", needsYou: lead.needsYou > 0, label: Lead.summary(lead)))
        }
        return out
    }

    /// Folded: more bars than one would stand over the composer, on a
    /// phone. An iPad has the height to spare.
    static func folds(_ parts: [Part], workingRow: Bool, roomy: Bool) -> Bool {
        !roomy && !parts.isEmpty && parts.count + (workingRow ? 1 : 0) > 1
    }

    /// A tap shows them over the pill. One strip alone that opens a page of
    /// its own (the swarm, the squad, the threads) opens that at once.
    static func opens(_ parts: [Part]) -> Bool {
        parts.count > 1 || parts.first?.kind == .tasks
    }
}

struct AgentStripsPill: View {
    let parts: [AgentStrips.Part]
    let expanded: Bool
    let toggle: () -> Void

    var body: some View {
        Button {
            Haptics.selection()
            toggle()
        } label: {
            HStack(spacing: 9) {
                ForEach(parts, id: \.kind) { part in
                    HStack(spacing: 4) {
                        glyph(part)
                        if !part.words.isEmpty {
                            Text(part.words)
                                .font(.footnote.weight(.semibold).monospacedDigit())
                                .foregroundStyle(Theme.Text.primary)
                                .contentTransition(.numericText())
                        }
                        if part.needsYou {
                            Circle().fill(Theme.Status.waiting).frame(width: 6, height: 6)
                        }
                    }
                }
            }
            .fixedSize()
            // The glass style pads it out to 44 high.
            .frame(height: 44 - 2 * GlassButton.capsuleVertical)
        }
        .glassButton(.capsule)
        .animation(Motion.snappy, value: parts)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(parts.map { $0.needsYou ? "\($0.label), \(String(localized: "swarm.needsYou", defaultValue: "Needs you"))" : $0.label }.joined(separator: ", "))
        .accessibilityHint(expanded ? "Hides the list" : "Shows the tasks and threads")
        .accessibilityAddTraits(.isButton)
        .accessibilityIdentifier("agentStripsPill")
    }

    @ViewBuilder private func glyph(_ part: AgentStrips.Part) -> some View {
        if let fraction = part.fraction {
            if fraction >= 1 { symbol("checkmark.circle") } else { SwarmRing(fraction: fraction, size: 12) }
        } else {
            switch part.kind {
            case .swarm: symbol("person.3")
            case .legion: symbol("hexagon")
            default: symbol("point.3.connected.trianglepath.dotted")
            }
        }
    }

    private func symbol(_ name: String) -> some View {
        Image(systemName: name)
            .font(.caption.weight(.semibold))
            .foregroundStyle(Theme.Text.secondary)
    }
}
