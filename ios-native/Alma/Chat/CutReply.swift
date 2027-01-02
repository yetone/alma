import Foundation

/// The chat ends on a reply a failure cut off. The error itself comes once,
/// over the live socket: a phone that was asleep then, or opens the chat
/// later, only has `turnEndReason` to go by. In her conversation and in a
/// bot's, a reply of steps alone draws no bubble, so without this the
/// person's message had nothing under it, for as long as they waited
/// (postmortem/882).
enum CutReply: Equatable {
    /// A step of it finished: go on from there, never do it twice.
    case goOn
    /// Nothing was done yet: answer again.
    case again
    /// A room has no turn to run again; whoever takes the floor speaks next.
    case roomTurn

    /// Her own rows after the cut reply don't count: the hourly "nothing to
    /// report" answers nobody, and would have taken the notice away with it.
    static func of(_ messages: [ChatMessage], generating: Bool, lastError: String?, room: Bool) -> CutReply? {
        guard !generating, lastError == nil,
              let i = messages.lastIndex(where: { $0.wasCut || !$0.isMachineRow }), messages[i].wasCut
        else { return nil }
        if room { return .roomTurn }
        // `retryLast` answers the last row again, so it has to be this one.
        if i < messages.count - 1 { return .goOn }
        return messages[i].parts.contains { $0.isTool && $0.state == "output-available" } ? .goOn : .again
    }
}
