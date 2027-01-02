package herdr

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/yetone/alma/desktop-native/internal/lazyre"
)

// Codex's own commands answer on its screen only: /mcp and /ps print above
// its input box, /status and /hooks open a panel in the box's place. Its
// transcript has neither, so the chat showed nothing at all (GitHub: #1756).
var (
	// The keys at a panel's foot; server-go/internal/herdr/codex_panel.go
	// reads the same ones, and shuts the panel before the next message.
	reCodexPanelKeys = []*lazyre.Regexp{
		lazyre.New(`(?:^ ?|· |│ ?|  )esc (?:close|back|dismiss & close|clear search/close)(?: ·|  |[ │]*$)`),
		lazyre.New(`\benter save · esc cancel[ │]*$`),
		lazyre.New(`  esc · close[ │]*$`),
		lazyre.New(`↑/↓.*(?: · |  )esc[ │]*$`),
		lazyre.New(`(?i)^[ ]*press enter to confirm or esc to go back[ ]*$`),
	}
	reCodexHooksAsk = lazyre.New(`(?im)^[ ]*hooks need review\b`)
	reCodexRuns     = lazyre.New(`(?i)\besc to interrupt\b`)
	reCodexEdge     = lazyre.New(`^─{10,}$`)
	reCodexEdgeCut  = lazyre.New(`^─{10,}`)
	// "• Working (4s • esc to interrupt)", and how long the last turn took.
	reCodexWorking = lazyre.New(`^• Working \(`)
	reCodexWorked  = lazyre.New(`^\s*Worked for \S.* • `)
	reCodexSaid    = lazyre.New(`^›(?:\s|$)`)
	reCodexGap     = lazyre.New(`\s{6,}`)
)

func codexRows(screen string) []string {
	rows := strings.Split(strings.ReplaceAll(PromptStripAnsi(screen), "\r", ""), "\n")
	for i, l := range rows {
		rows[i] = strings.TrimRightFunc(l, unicode.IsSpace)
	}
	return blankHcNotes(rows)
}

// codexBox is the rules over and under Codex's input box, the lowest one,
// ok false when the screen shows none (a panel stands there, or an older
// Codex, which drew no rules).
func codexBox(rows []string) (from, to int, ok bool) {
	to = -1
	for i := len(rows) - 1; i >= 0; i-- {
		if !reCodexEdge.MatchString(rows[i]) {
			continue
		}
		if to > i && reCodexSaid.MatchString(rows[i+1]) {
			return i, to, true
		}
		to = i
	}
	return 0, 0, false
}

func codexPanelKeyRow(row string) bool {
	for _, re := range reCodexPanelKeys {
		if re.MatchString(row) {
			return true
		}
	}
	return false
}

// CodexPanelOpen is whether a panel or a list of Codex's own has its
// keyboard: one that Esc closes and that waits on nobody. An approval is
// none, and neither is a question asked as Codex starts.
func CodexPanelOpen(screen string) bool {
	return codexPanelIn(codexRows(screen))
}

func codexPanelIn(rows []string) bool {
	all := strings.Join(rows, "\n")
	if reCodexHooksAsk.MatchString(all) {
		return false
	}
	look := 16
	if reCodexRuns.MatchString(all) { // the answer coming in may hold anything
		look = 3
	}
	from, to, boxed := codexBox(rows)
	for i, seen := len(rows)-1, 0; i >= 0 && seen < look; i-- {
		if strings.Trim(rows[i], " │") == "" {
			continue
		}
		seen++
		if boxed && i > from && i < to {
			continue // what is being typed
		}
		if codexPanelKeyRow(rows[i]) {
			return true
		}
	}
	return false
}

// CodexPanelAsks is whether p, read off Codex's screen, is something to
// answer. A panel of Codex's own is, when it numbers its choices (/model,
// /permissions); the rows of one that only tells or sets things (/status,
// /hooks, /experimental) were asked about as if it waited on them.
func CodexPanelAsks(screen string, p *PendingPrompt) bool {
	return p != nil && (!p.Bare && len(p.Options) > 1 || !CodexPanelOpen(screen))
}

// CodexAtRest is whether screen shows Codex's input box and no panel, so
// that what it shows next can be told from it (CodexShown).
func CodexAtRest(screen string) bool {
	rows := codexRows(screen)
	_, _, ok := codexBox(rows)
	return ok && !codexPanelIn(rows)
}

// CodexShown is what Codex put on its screen for a command typed in the
// chat, "" when there is nothing the chat can show: a list to pick from is a
// question of its own, and a pane beside or over the talk (/diff, /presets)
// is left to the terminal. before is the screen the command was sent to, at
// rest (CodexAtRest).
func CodexShown(before, after, command string) string {
	rows := codexRows(after)
	top, _, boxed := codexBox(rows)
	panel := codexPanelIn(rows)
	switch {
	case panel == boxed:
		return ""
	case panel && CodexPanelAsks(after, ParsePrompt(PromptStripAnsi(after))):
		return ""
	case panel:
		top = len(rows)
	}
	rows = codexNew(codexRows(before), rows[:top], command, panel)
	if panel {
		for n := len(rows); n > 0 && (rows[n-1] == "" || codexPanelKeyRow(rows[n-1])); n-- {
			rows = rows[:n-1]
		}
	}
	var out []string
	for i, l := range rows {
		if panel && reCodexEdgeCut.MatchString(l) {
			return "" // drawn over the input box, or beside it
		}
		if !panel && reCodexSaid.MatchString(l) {
			break // said since, in the terminal
		}
		if !panel && reCodexWorked.MatchString(l) ||
			l == "" && (len(out) == 0 || out[len(out)-1] == "") ||
			len(out) == 0 && i < 4 && strings.EqualFold(strings.TrimSpace(l), strings.TrimSpace(command)) {
			continue
		}
		out = append(out, l)
	}
	for len(out) > 0 && out[len(out)-1] == "" {
		out = out[:len(out)-1]
	}
	if len(out) == 0 {
		return ""
	}
	// Its version stands at the far right of a panel's first row.
	lead := out[0][:len(out[0])-len(strings.TrimLeft(out[0], " "))]
	out[0] = lead + reCodexGap.ReplaceAllString(strings.TrimLeft(out[0], " "), "  ")
	if !panel {
		out[0] = codexUnbullet(out[0])
	}
	return strings.Join(codexOutdent(out), "\n")
}

// codexNew is the rows of after that came after the talk of before.
func codexNew(before, after []string, command string, panel bool) []string {
	// At work, the talk goes on by itself. What is under its clock is new; of
	// what is printed over it, only what stands under the command's name.
	for i := len(after) - 1; i >= 0; i-- {
		if !reCodexWorking.MatchString(after[i]) {
			continue
		}
		if panel {
			return after[i+1:]
		}
		return codexHeaded(after[:i], command)
	}
	if from, _, ok := codexBox(before); ok {
		var last []string // the end of the talk, backwards
		for i := from - 1; i >= 0 && len(last) < 3; i-- {
			if before[i] != "" && !reCodexWorking.MatchString(before[i]) {
				last = append(last, before[i])
			}
		}
		for end := len(after) - 1; end >= 0 && len(last) > 0; end-- {
			at, n := end, 0
			for at >= 0 && n < len(last) && (after[at] == "" && n > 0 || after[at] == last[n]) {
				if after[at] != "" {
					n++
				}
				at--
			}
			if n == len(last) {
				return after[end+1:]
			}
		}
	}
	return codexHeaded(after, command)
}

// codexHeaded is what stands under the last row that is the command itself:
// Codex heads what /mcp and /ps print with it.
func codexHeaded(rows []string, command string) []string {
	command = strings.TrimSpace(command)
	for i := len(rows) - 1; i >= 0; i-- {
		if rows[i] == command {
			return rows[i+1:]
		}
	}
	return nil
}

// codexUnbullet is the row a one-line answer starts with, without its mark:
// "• Working directory changed to: /w".
func codexUnbullet(row string) string {
	for _, mark := range []string{"• ", "■ "} {
		if rest, ok := strings.CutPrefix(row, mark); ok {
			return rest
		}
	}
	return row
}

// codexOutdent takes the margin all rows share off them.
func codexOutdent(rows []string) []string {
	margin := -1
	for _, l := range rows {
		if l == "" {
			continue
		}
		if n := len(l) - len(strings.TrimLeft(l, " ")); margin < 0 || n < margin {
			margin = n
		}
	}
	for i, l := range rows {
		if l != "" && margin > 0 && utf8.ValidString(l) {
			rows[i] = l[margin:]
		}
	}
	return rows
}

// codexRecorded are Codex's commands the chat sees without its screen: they
// take a turn, leave a mark in the transcript or end the session.
var codexRecorded = map[string]bool{
	"init": true, "review": true, "compact": true, "new": true, "clear": true, "fork": true,
	"side": true, "logout": true, "exit": true, "quit": true,
}

// CodexLocalCommand is the name of the command message types to Codex, ""
// when it types none or one of codexRecorded. Any other does, known to Alma
// or not: Codex says on its screen that it has no such command.
func (p ChatPane) CodexLocalCommand(message string) string {
	if SlashAgent(p.Agent, p.SessionAgent) != "codex" {
		return ""
	}
	m := reLocalCommand.FindStringSubmatch(strings.TrimSpace(message))
	if m == nil || codexRecorded[strings.ToLower(m[1])] {
		return ""
	}
	return strings.ToLower(m[1])
}
