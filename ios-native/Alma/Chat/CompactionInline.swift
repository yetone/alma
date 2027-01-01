import Foundation

/// A compaction in the middle of a turn is stored when the turn ends: its
/// indicator row comes after the whole reply, so "Context compacted" sat
/// under the reply, right above the composer, turn after turn (Discord:
/// tangcuyu). The indicator names its reply (`liveTurnMessageId`) and the
/// reply says where the kept tail starts (`compactedPartsBefore`): the
/// seam draws inside the reply at that step, and the indicator's own row
/// draws nothing. A compaction that kept the whole reply stores no
/// `compactedPartsBefore` (the server writes it only when > 0): its seam
/// opens the reply, not a row under it (Discord: tangcuyu, 0.4.1412).
/// Mirrors desktop-native's cp_inline.go.
enum CompactionInline {
    struct Placement: Equatable {
        /// Reply id → the compaction inside it.
        var byReply: [String: ChatMessage] = [:]
        /// Indicators drawn inside their reply.
        var inlined: Set<String> = []
    }

    static func place(_ messages: [ChatMessage]) -> Placement {
        var out = Placement()
        var replies: [String: ChatMessage] = [:]
        for m in messages where m.role == .assistant { replies[m.id] = m }
        guard !replies.isEmpty else { return out }
        for m in messages where m.metadata.isCompactionIndicator {
            guard let id = m.metadata.raw["liveTurnMessageId"]?.string, replies[id] != nil else { continue }
            out.byReply[id] = m
            out.inlined.insert(m.id)
        }
        return out
    }

    /// The running indicator goes before the first message still waiting for
    /// the model. Only the rows since the last reply can be queued.
    static func beforeQueued(_ messages: [ChatMessage], states: [String: SteeringDeliveryState], compacting: Bool) -> Int? {
        guard compacting else { return nil }
        var first: Int?
        for i in messages.indices.reversed() {
            if messages[i].role == .assistant { break }
            if states[messages[i].id] == .queued { first = i }
        }
        return first
    }

    /// The part a mid-turn compaction kept the reply from; 0: the whole
    /// reply.
    static func cut(_ m: ChatMessage) -> Int {
        guard let k = m.metadata.raw["compactedPartsBefore"]?.int, k > 0 else { return 0 }
        return min(k, m.parts.count)
    }
}
