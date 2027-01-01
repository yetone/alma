import Foundation

/// Dim (dima) asks in a box of its own, over its message field:
///
///     ╭─ Permission required [local] ──────────────────────────╮
///     │ # Write outside the folder                             │
///     │ $ echo out > ../outside.txt                            │
///     │ › Allow once     Reject     Permissions                │
///     ╰──────────────── y allow · n reject · ←→/Tab move ──────╯
///
///     ╭────────────────────────────────────────────────────────╮
///     │ › ✓ Toppings       Size     Confirm                    │
///     │ Which toppings should the pizza have?                  │
///     │   1 [x] Cheese                                         │
///     │ › 2 [ ] Olives                                         │
///     │   3 [ ] Type your own answer                           │
///     ╰──────────────────── ↑↓ move · Space toggle · … ────────╯
///
/// It speaks ten languages, so the boxes are read by their shape: the choices
/// in a row or the marks, never by the words. server-go's
/// herdr/dimprompt.go, desktop-native's herdr/prompt_dim.go and Android's
/// DimPrompt.kt are the same.
extension PendingPrompt {
    /// "Type your own answer" in Dim's languages: the one row that takes
    /// words, which looks like any other choice.
    private static let dimOwnWords = [
        "Type your own answer", "Eigene Antwort eingeben", "Escribe tu respuesta", "Saisir votre réponse",
        "Ketik jawaban sendiri", "自由回答を入力", "직접 답변 입력", "Digite sua resposta", "Escreva a sua resposta",
        "输入自定义回答", "自行輸入回答",
    ]

    private static let dimOptionRe = try! NSRegularExpression(pattern: #"^(› |  ) ?(\d{1,2}) (\[x\]|\[ \]|\(•\)|\( \)) (.+)$"#)
    private static let dimAnswerRe = try! NSRegularExpression(pattern: #"^ {2,3}(\d{1,2}) (\S.*)$"#)
    private static let dimCountRe = try! NSRegularExpression(pattern: #"^(.*) (\d{1,2})/(\d{1,2})$"#)

    private static func dimMatch(_ re: NSRegularExpression, _ s: String) -> [String]? {
        guard let m = re.firstMatch(in: s, range: NSRange(s.startIndex..., in: s)) else { return nil }
        return (0..<m.numberOfRanges).map { Range(m.range(at: $0), in: s).map { String(s[$0]) } ?? "" }
    }

    /// The box Dim has open, without its frame.
    private struct DimBox {
        var title = ""
        var rows: [String] = []
        var foot = ""
    }

    /// What a frame's top or bottom line says between its rules.
    private static func dimEdge(_ t: String) -> String {
        t.trimmingCharacters(in: CharacterSet(charactersIn: "╭╮╰╯─━ "))
    }

    private static func dimEnd(_ s: String) -> String {
        var s = Substring(s)
        while s.last == " " { s.removeLast() }
        return String(s)
    }

    private static func dimBox(_ lines: [String]) -> DimBox? {
        var end: Int?
        var under = 0
        var i = lines.count - 1
        while i >= 0, under <= 4 {
            let t = lines[i].trimmingCharacters(in: .whitespacesAndNewlines)
            if t.hasPrefix("╰─") { end = i; break }
            if !t.isEmpty { under += 1 }
            i -= 1
        }
        guard let end else { return nil }
        var box = DimBox(foot: dimEdge(lines[end].trimmingCharacters(in: .whitespacesAndNewlines)))
        for i in stride(from: end - 1, through: 0, by: -1) {
            let t = lines[i].trimmingCharacters(in: .whitespacesAndNewlines)
            if t.hasPrefix("╭─") {
                box.title = dimEdge(t)
                box.rows.reverse()
                return box
            }
            guard t.hasPrefix("│") else { return nil }
            var row = t.dropFirst()
            if row.hasSuffix("│") { row = row.dropLast() }
            if row.hasPrefix(" ") { row = row.dropFirst() }
            box.rows.append(dimEnd(String(row)))
        }
        return nil
    }

    /// Splits a row of choices, "› Allow once     Reject", and says which one
    /// is picked; nil for no such row.
    private static func dimChoices(_ row: String) -> (labels: [String], picked: Int?)? {
        let chars = Array(row)
        var at = 0
        var picked: Int?
        var out: [String] = []
        func has(_ s: String, _ i: Int) -> Bool {
            let s = Array(s)
            return i + s.count <= chars.count && Array(chars[i..<i + s.count]) == s
        }
        while true {
            if has("› ", at) {
                if picked != nil { return nil }
                picked = out.count
            } else if !has("  ", at) {
                return nil
            }
            at += 2
            // Three columns stand between two choices, before the next one's
            // mark. A question not answered yet starts with two blanks in its
            // tick's place.
            var cut: Int?
            var i = min(at + 2, chars.count)
            while i < chars.count {
                if has("   › ", i) || has("     ", i) { cut = i; break }
                i += 1
            }
            guard let cut else {
                out.append(dimEnd(String(chars[min(at, chars.count)...])))
                return (out, picked)
            }
            out.append(dimEnd(String(chars[at..<cut])))
            at = cut + 3
        }
    }

    /// What the button that submits it says: the row's own words, or Alma's
    /// where the screen has none.
    var submitLabel: String? {
        guard let submit, cursor != nil else { return nil }
        guard submitKeys != nil else { return submit.label }
        return submit.label == "Next" ? String(localized: "Next question") : String(localized: "Submit")
    }

    /// The box Dim has open; nil for none.
    static func dimPrompt(_ lines: [String]) -> PendingPrompt? {
        guard let box = dimBox(lines) else { return nil }
        var p: PendingPrompt
        if let approval = dimApproval(box) {
            p = approval
        } else if let question = dimQuestion(box) {
            p = question
            // Esc turns the questions down; out of the field for the user's
            // words it only closes that.
            p.cancel = p.options.count == 1 || !dimFieldOpen(box, p)
        } else {
            return nil
        }
        p.cursor = p.options.lastIndex { $0.selected }
        return p
    }

    /// The field for the user's words is open and takes every key. Only then
    /// is Tab not among the keys under the box.
    private static func dimFieldOpen(_ box: DimBox, _ p: PendingPrompt) -> Bool {
        guard let own = p.options.last, own.write != nil, own.selected else { return false }
        return box.foot.contains("Esc") && !box.foot.contains("Tab")
    }

    /// A tool waiting for a yes.
    private static func dimApproval(_ box: DimBox) -> PendingPrompt? {
        guard !box.title.isEmpty, let last = box.rows.lastIndex(where: { !$0.isEmpty }),
              let (choices, at) = dimChoices(box.rows[last]), let picked = at, choices.count >= 2 else { return nil }
        // The last choice opens Dim's permission settings, and its name is
        // the same in every language. A subagent's request has none, and says
        // whose it is instead.
        let settings = choices.last == "Permissions"
        guard settings || box.rows[..<last].contains(where: { $0.hasPrefix("Leader branch: ") }) else { return nil }
        var title = box.title
        if title.hasSuffix("]"), let r = title.range(of: " [", options: .backwards), r.lowerBound > title.startIndex {
            title = String(title[..<r.lowerBound])
        }
        var context = Context(title: "")
        for r in box.rows[..<last] where !r.isEmpty {
            let plain = r.hasPrefix("# ") ? String(r.dropFirst(2)) : r
            if r.hasPrefix("$ "), context.command == nil {
                context.command = String(r.dropFirst(2))
            } else if context.command != nil {
                context.notes.append(r.trimmingCharacters(in: .whitespaces))
            } else if context.title.isEmpty {
                context.title = plain
            } else {
                context.detail.append(plain)
            }
        }
        let options = (settings ? choices.dropLast() : choices[...]).enumerated().map { i, label in
            Option(number: String(i + 1), label: label, selected: i == picked,
                   keys: [Array(repeating: i > picked ? "right" : "left", count: abs(i - picked)) + ["enter"]])
        }
        return PendingPrompt(question: title, options: options, context: context)
    }

    /// ask_user: a page for each question, then one that sends the answers.
    private static func dimQuestion(_ box: DimBox) -> PendingPrompt? {
        guard box.rows.count >= 3, box.title.isEmpty else { return nil }
        // The row of pages ends in "1/3", if there is room. Where the pages
        // don't fit, it has only the one that is up.
        var tabs: [String] = []
        var picked: Int?
        var at = -1
        var pages = 0
        if let m = dimMatch(dimCountRe, box.rows[0]) {
            if let c = dimChoices(dimEnd(m[1])) { (tabs, picked) = c }
            at = (Int(m[2]) ?? 0) - 1
            pages = Int(m[3]) ?? 0
        } else if let c = dimChoices(box.rows[0]) {
            (tabs, picked) = c
            at = picked ?? -1
            pages = tabs.count
        }
        guard at >= 0, at < pages, pages >= 2 else { return nil }
        var others = pages == 2 // every other question is answered
        var sent = ""
        if tabs.count == pages, picked == at {
            others = true
            for (i, t) in tabs.dropLast().enumerated() {
                guard t.hasPrefix("✓ ") || t.hasPrefix("  ") else { return nil }
                others = others && (i == at || t.hasPrefix("✓ "))
            }
            sent = tabs[pages - 1]
        } else if picked != 0 || tabs.count != 1 {
            return nil
        }
        if at == pages - 1 { return dimReview(box, sent) }

        // What sends the answers after this one.
        let finish: [[String]] = others && at == pages - 2 ? [["enter"]] : []
        var options: [Option] = []
        var question = ""
        var multi = false
        for (i, r) in box.rows.dropFirst().enumerated() {
            guard let m = dimMatch(dimOptionRe, r) else {
                let t = r.trimmingCharacters(in: .whitespaces)
                if t.isEmpty { continue }
                if options.isEmpty {
                    question = join(question, t)
                } else if r.hasPrefix("       ") {
                    let n = options.count - 1
                    if options[n].write != nil {
                        options[n].label = t
                        options[n].write?.erase = t.unicodeScalars.count
                    } else {
                        options[n].detail = join(options[n].detail ?? "", t)
                    }
                } else {
                    return nil
                }
                continue
            }
            guard i > 0, m[2] == String(options.count + 1) else { return nil }
            var o = Option(number: m[2], label: m[4], selected: m[1] == "› ")
            let box = m[3].hasPrefix("[")
            multi = multi || box
            if let own = dimOwnWords.first(where: { o.label == $0 || o.label.hasPrefix($0 + ": ") }) {
                let said = String(o.label.dropFirst(own.count + 2))
                o.write = Write(erase: said.unicodeScalars.count, done: [["enter"]] + finish)
                o.label = said.isEmpty ? "Type something" : said
            }
            o.keys = [[o.number]] + (o.write != nil || box ? [] : finish)
            if box { o.checked = m[3] == "[x]" }
            options.append(o)
        }
        guard !options.isEmpty, !question.isEmpty else { return nil }
        var p = PendingPrompt(question: question, options: options)
        if multi { p.submitKeys = [["tab"]] + finish }
        // An open field is closed before any other key.
        if dimFieldOpen(box, p) {
            for i in p.options.indices {
                p.options[i].keys = p.options[i].write != nil ? nil : [["esc"]] + (p.options[i].keys ?? [])
            }
            p.submitKeys = p.submitKeys.map { [["esc"]] + $0 }
        }
        if multi { p.submit = (finish.isEmpty ? "Next" : "Submit", options.count) }
        return p
    }

    /// The last page: the answers, and Enter to send them.
    private static func dimReview(_ box: DimBox, _ sent: String) -> PendingPrompt? {
        var context = Context(title: "")
        var question = ""
        for r in box.rows.dropFirst() {
            let t = r.trimmingCharacters(in: .whitespaces)
            if t.isEmpty { continue }
            let n = context.detail.count
            if let m = dimMatch(dimAnswerRe, r), m[1] == String(n + 1) {
                context.detail.append(m[2])
            } else if n == 0 {
                question = join(question, t)
            } else {
                context.detail[n - 1] += ": " + t
            }
        }
        guard !question.isEmpty, !context.detail.isEmpty else { return nil }
        let option = Option(number: "1", label: sent.isEmpty ? "Submit answers" : sent, selected: true, keys: [["enter"]])
        return PendingPrompt(question: question, options: [option], context: context)
    }
}
