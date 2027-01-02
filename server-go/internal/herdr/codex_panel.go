package herdr

import (
	"strings"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/lazyre"
)

// Codex's own commands open panels: /status, /hooks, /model, /diff. One has
// the keyboard for as long as it is open, its input box gone or behind it,
// so a message pasted then went to the panel and was lost, and its Enter
// picked what was highlighted there. Every message after it went the same
// way, with nothing said (GitHub: #1756).
var (
	// The keys a panel names at its foot, as Codex 0.180 draws them:
	// "←/→ tabs · c copy all · esc close", "enter select · esc back",
	// "k keep & next · esc dismiss & close · ⌃o copy", and beside the talk,
	// "│ esc close · ↑/↓ read".
	codexPanelEsc = lazyre.New(`(?:^ ?|· |│ ?|  )esc (?:close|back|dismiss & close|clear search/close)(?: ·|  |[ │]*$)`)
	// /experimental saves on Enter. Only so: "enter submit · esc cancel" may
	// be a question asked in a turn, which Esc would turn down.
	codexPanelSave = lazyre.New(`\benter save · esc cancel[ │]*$`)
	// /presets, drawn over the right of the input box.
	codexPanelOver = lazyre.New(`  esc · close[ │]*$`)
	// A narrow pane leaves only the key: "←→  ↑/↓/j/k  c all  esc".
	codexPanelBare = lazyre.New(`↑/↓.*(?: · |  )esc[ │]*$`)
	// Codex up to 0.179's lists ("esc to cancel" is an approval's).
	codexPanelOld = lazyre.New(`(?i)^[ ]*press enter to confirm or esc to go back[ ]*$`)
	// Esc pressed with the input box empty: a second one opens the list of
	// earlier messages to edit.
	codexEscAgain = lazyre.New(`(?i)\besc again\b`)
	// Asked as Codex starts, and for the person to answer: Esc leaves the
	// hooks out.
	codexHooksAsk = lazyre.New(`(?im)^[ ]*hooks need review\b`)
	// The list of earlier chats: "enter resume   ⌃a archive   esc exit".
	codexResumeKeys = lazyre.New(`^[ ]*enter resume\b.*\besc exit\b`)
)

// CodexResumeOpen is whether Codex lists the earlier chats to resume. Its
// Esc is never pressed for the person: in the list `codex resume` starts
// with, it quits Codex.
func CodexResumeOpen(screen string) bool {
	rows := codexRows(screen)
	for i, seen := len(rows)-1, 0; i >= 0 && seen < 4; i-- {
		if strings.TrimSpace(rows[i]) == "" {
			continue
		}
		seen++
		if codexResumeKeys.MatchString(rows[i]) {
			return true
		}
	}
	return false
}

// CodexPanelOpen is whether a panel or a list of Codex's own, one that Esc
// closes and nothing waits on, has the keyboard. An approval is none: Esc
// turns it down. Nor is the list a bare `codex resume` starts with, whose
// "esc exit" quits Codex.
func CodexPanelOpen(screen string) bool {
	if codexHooksAsk.MatchString(screen) {
		return false
	}
	rows := BlankHcNotes(codexRows(screen))
	from, to := codexRules(rows)
	// While a turn runs, Esc with no panel open stops it. A panel drawn in
	// the input box's place hides the row that says so; for one beside or
	// over the talk only the very foot of the screen counts.
	look := 16
	if turnRuns.MatchString(strings.Join(rows, "\n")) {
		look = 3
	}
	for i, seen := len(rows)-1, 0; i >= 0 && seen < look; i-- {
		row := rows[i]
		if strings.Trim(row, " │") == "" {
			continue
		}
		seen++
		if i > from && i < to {
			continue // what is being typed
		}
		if codexPanelEsc.MatchString(row) || codexPanelSave.MatchString(row) || codexPanelOver.MatchString(row) ||
			codexPanelBare.MatchString(row) || codexPanelOld.MatchString(row) {
			return true
		}
	}
	return false
}

// codexRules is the rules over and under Codex's input box, 0 and 0 when
// the screen shows none.
func codexRules(rows []string) (from, to int) {
	_, top, _, ok := codexBox(rows)
	if !ok || !codexEdge.MatchString(rows[top]) {
		return 0, 0
	}
	for i := top + 1; i < len(rows); i++ {
		if codexEdge.MatchString(rows[i]) {
			return top, i
		}
	}
	return 0, 0
}

// shutCodexPanel closes the panels open on screen, one Esc each, and is the
// screen after: one may lie over another, and /config's Esc clears its
// search first.
func shutCodexPanel(screen string, esc func() error, read func() (string, bool), sleep func(ms int)) string {
	for press := 0; press < 3 && CodexPanelOpen(screen) && !codexEscAgain.MatchString(screen); press++ {
		if esc() != nil {
			return screen
		}
		was := screen
		for i := 0; i < 5 && screen == was; i++ {
			sleep(150)
			after, ok := read()
			if !ok {
				return screen
			}
			screen = after
		}
		if screen == was {
			return screen // it isn't Esc this one closes on
		}
	}
	return screen
}

// closeCodexPanel is shutCodexPanel on address's terminal.
func (s *CoreSource) closeCodexPanel(address, screen string, t *jsonx.Object, timeout time.Duration) string {
	return shutCodexPanel(screen,
		func() error { return s.typeInto(address, "\x1b", t) },
		func() (string, bool) { return s.readText(address, timeout) },
		s.sleep)
}

// codexPanelOn is whether address is a Codex with a panel of its own open,
// which closeCodexPanel shuts before the message goes: nothing for the
// person to answer, though some number their rows like a question.
func (s *CoreSource) codexPanelOn(address, screen string) bool {
	if !CodexPanelOpen(screen) {
		return false
	}
	t, err := s.terminal(address)
	return err == nil && s.Claude.AgentOf(t) == "codex"
}
