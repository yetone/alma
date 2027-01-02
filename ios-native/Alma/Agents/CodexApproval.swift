import Foundation

/// Codex asks before a command, or an edit outside its sandbox, like this:
///
///       Would you like to run the following command?
///
///       Environment: local
///
///       Reason: Do you want to rebuild the server from a
///       clean folder?
///
///       $ rm -rf build && pnpm build:server 2>&1 | tail
///       -20
///
///
///     › 1. Yes, proceed (y)
///       2. Yes, and don't ask again for commands that start
///          with `rm -rf build && pnpm build:server 2>&1 |
///          tail -20` (p)
///       3. No, and tell Codex what to do differently (esc)
///
/// Its question is at the top, not right over the choices as Claude Code's
/// is, so the card asked "-20" (the command's last row), or the end of a
/// file's name, with the rest in grey under it (GitHub: #1183). Mirrors
/// desktop-native's codexApproval (internal/herdr/prompt_codexapproval.go).
extension PendingPrompt {
    /// Puts what Codex asks in `prompt`, read by its shape alone so far: the
    /// choices start on row `one` of `rows`. Another agent's stays as it is.
    static func codexApproval(_ rows: [String], choicesAt one: Int, _ prompt: inout PendingPrompt) {
        let labels = codexChoices(rows[one...])
        guard labels.count == prompt.options.count, labels.last?.hasPrefix("No, and tell Codex ") == true else { return }
        let isCommand = { (row: String) in row.drop { $0 == " " }.hasPrefix("$ ") }
        let words = { (row: String) in row.trimmingCharacters(in: .whitespaces) }
        let head = rows[..<one].indices.reversed().first { i in
            let t = words(rows[i])
            return (t.hasPrefix("Would you like to ") || t.hasPrefix("Do you want to approve ")) && (i == 0 || words(rows[i - 1]).isEmpty)
        }
        let about = rows[(head ?? 0)..<one].map(trimRight)
        var inCommand = false
        if head == nil {
            // Taller than the screen: it starts somewhere above. A row of
            // the chat in it: that is not what this is.
            if about.contains(where: isTranscript) { return }
            inCommand = !about.contains { isCommand($0) || words($0).hasPrefix(codexFile) }
        }
        for i in labels.indices { prompt.options[i].label = labels[i] }

        // Its rows end two columns short of the screen's edge, which the
        // choices reach.
        let widest = { (rows: [String]) in rows.map { TerminalCells.width(of: trimRight($0)) }.max() ?? 0 }
        let width = max(widest(about), widest(rows) - 2) - 1
        var context = Context(title: "", clipped: inCommand)
        var command: [PanelRow] = []
        var files: [String] = []
        var question = ""
        var indent = 2
        var inFile = false
        var inQuestion = head != nil
        var open = false // the row before is the same paragraph's
        for row in about {
            let t = words(row)
            if inCommand {
                let lead = row.prefix { $0 == " " }.count
                command.append(PanelRow(text: String(row.dropFirst(min(indent, lead))), cells: TerminalCells.width(of: row)))
            } else if t.isEmpty {
                open = false
                inFile = false
                inQuestion = inQuestion && question.isEmpty
            } else if inQuestion {
                question = question.isEmpty ? t : join(question, t)
            } else if isCommand(row) {
                inCommand = true
                indent = row.prefix { $0 == " " }.count
                command.append(PanelRow(text: String(t.dropFirst(2)), cells: TerminalCells.width(of: row)))
            } else if t.hasPrefix(codexFile) {
                files.append(words(String(t.dropFirst(codexFile.count))))
                inFile = true
                open = false
            } else if inFile {
                files[files.count - 1] = codexPath(files[files.count - 1], t, width: width)
            } else if t == "Environment: local" || t == "Description: Apply proposed file edits" {
                // Goes without saying: the command runs here, edits are edits.
                open = false
            } else if open {
                context.detail[context.detail.count - 1] = join(context.detail[context.detail.count - 1], t)
            } else {
                context.detail.append(t.hasPrefix("Reason: ") ? String(t.dropFirst(8)) : t)
                open = true
            }
        }
        while command.last?.text.allSatisfy(\.isWhitespace) == true { command.removeLast() }
        while command.first?.text.allSatisfy(\.isWhitespace) == true { command.removeFirst() }
        if !command.isEmpty {
            context.command = unwrapRows(command, width: width).joined(separator: "\n")
        } else if !files.isEmpty {
            context.raw = files.joined(separator: "\n")
        }
        prompt.question = question.isEmpty ? nil : question
        context.untitled = !question.isEmpty
        prompt.context = context.detail.isEmpty && context.command == nil && context.raw == nil ? nil : context
    }

    private static let codexFile = "Destination:"

    /// A row of the chat above Codex's panel.
    private static func isTranscript(_ row: String) -> Bool {
        let lead = row.prefix(while: \.isWhitespace).count
        guard lead <= 2, let mark = row.dropFirst(lead).first else { return false }
        return "›•■✔✗⚠└╭─".contains(mark)
    }

    /// The choices from the first row on, each with the rows it wraps onto,
    /// up to the blank row that ends them.
    private static func codexChoices(_ rows: ArraySlice<String>) -> [String] {
        var out: [String] = []
        for row in rows {
            let t = row.trimmingCharacters(in: frame)
            if t.isEmpty { break }
            if let m = t.wholeMatch(of: /^([❯›>]\s*)?(\d{1,2})[.)]\s+(.+)$/), String(m.output.2) == String(out.count + 1) {
                out.append(String(m.output.3))
                continue
            }
            guard let last = out.last else { return [] }
            // Codex also breaks a command after a "/" and a word's "-".
            let end = last.suffix(2)
            let cut = last.hasSuffix("/") || end.count == 2 && end.last == "-" && end.first != " " && end.first != "-"
            out[out.count - 1] = cut ? last + t : join(last, t)
        }
        return out
    }

    /// A path with the row it goes on with: cut at the screen's edge, or at
    /// a space of its own.
    private static func codexPath(_ path: String, _ more: String, width: Int) -> String {
        path.isEmpty || lastWordCells(path) + firstWordCells(more) > width - 4 ? path + more : path + " " + more
    }
}
