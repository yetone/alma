package herdr

// Codex asks before a command, or an edit outside its sandbox, like this:
//
//	  Would you like to run the following command?
//
//	  Environment: local
//
//	  Reason: Do you want to rebuild the server from a
//	  clean folder?
//
//	  $ rm -rf build && pnpm build:server 2>&1 | tail
//	  -20
//
//
//	› 1. Yes, proceed (y)
//	  2. Yes, and don't ask again for commands that start
//	     with `rm -rf build && pnpm build:server 2>&1 |
//	     tail -20` (p)
//	  3. No, and tell Codex what to do differently (esc)
//
// Its question is at the top, not right over the choices as Claude Code's
// is, so the card asked "-20" (the command's last row), or the end of a
// file's name, with the rest in grey under it (GitHub: #1183). The server
// reads the same screen for a notification: server-go alertask.go codexAsk.

import (
	"strings"

	"github.com/yetone/alma/desktop-native/internal/lazyre"
)

var (
	reCodexAsk     = lazyre.New(`^\s*(?:Would you like to|Do you want to approve)\b`)
	reCodexRefuse  = lazyre.New(`^No, and tell Codex\b`)
	reCodexDest    = lazyre.New(`^Destination:\s*(.*)$`)
	reCodexCommand = lazyre.New(`^\s*\$ `)
	// What goes without saying: the command runs here, edits are edits.
	reCodexPlain = lazyre.New(`^(?:Environment: local$|Description: Apply proposed file edits$)`)
	// A row of the chat above it.
	reCodexTranscript = lazyre.New(`^\s{0,2}[›•■✔✗⚠└╭─]`)
)

// codexApproval puts what Codex asks in p, read by its shape alone so far:
// the choices start on row one of rows. Another agent's stays as it is.
func codexApproval(rows []string, one int, p *PendingPrompt) {
	labels := codexChoices(rows[one:])
	if len(labels) != len(p.Options) || !reCodexRefuse.MatchString(labels[len(labels)-1]) {
		return
	}
	head := -1
	for i := one - 1; i >= 0; i-- {
		if reCodexAsk.MatchString(rows[i]) && (i == 0 || strings.TrimSpace(rows[i-1]) == "") {
			head = i
			break
		}
	}
	about := rows[max(head, 0):one]
	command := false // on a row of the command
	if head < 0 {
		// Taller than the screen: it starts somewhere above.
		command = true
		for _, r := range about {
			if reCodexTranscript.MatchString(r) {
				return
			}
			if reCodexCommand.MatchString(r) || reCodexDest.MatchString(strings.TrimSpace(r)) {
				command = false
			}
		}
	}
	for i := range p.Options {
		p.Options[i].Label = labels[i]
	}
	ctx := &PromptContext{Detail: []string{}, Notes: []string{}, Clipped: command}
	// Its rows end two columns short of the screen's edge, which the
	// choices reach.
	width := max(screenWidth(about), screenWidth(rows)-2) - 1
	var cmd []promptRow
	var files []string
	question, file, open := "", false, head >= 0
	indent := 2
	for k, r := range about {
		r = strings.TrimRight(r, " ")
		t := strings.TrimSpace(r)
		to := reCodexDest.FindStringSubmatch(t)
		switch {
		case command:
			cut := min(indent, len(r)-len(strings.TrimLeft(r, " ")))
			cmd = append(cmd, promptRow{r[cut:], cellsOf(r)})
		case t == "":
			open, file = false, false
		case head >= 0 && open && len(ctx.Detail) == 0 && len(files) == 0:
			if k == 0 {
				question = t
			} else {
				question = promptJoin(question, t)
			}
		case reCodexCommand.MatchString(r):
			command = true
			indent = len(r) - len(strings.TrimLeft(r, " "))
			cmd = append(cmd, promptRow{t[2:], cellsOf(r)})
		case to != nil:
			files = append(files, to[1])
			file, open = true, false
		case file:
			files[len(files)-1] = codexPath(files[len(files)-1], t, width)
		case reCodexPlain.MatchString(t):
			open = false
		case open:
			last := &ctx.Detail[len(ctx.Detail)-1]
			*last = promptJoin(*last, t)
		default:
			ctx.Detail = append(ctx.Detail, strings.TrimPrefix(t, "Reason: "))
			open = true
		}
	}
	for len(cmd) > 0 && strings.TrimSpace(cmd[len(cmd)-1].text) == "" {
		cmd = cmd[:len(cmd)-1]
	}
	for len(cmd) > 0 && strings.TrimSpace(cmd[0].text) == "" {
		cmd = cmd[1:]
	}
	if len(cmd) > 0 {
		text := strings.Join(unwrapRows(cmd, width), "\n")
		ctx.Command = &text
	} else if len(files) > 0 {
		text := strings.Join(files, "\n")
		ctx.Raw = &text
	}
	p.Question = nil
	if question != "" {
		p.Question = &question
		ctx.Untitled = true
	}
	p.Context = ctx
	if len(ctx.Detail) == 0 && ctx.Command == nil && ctx.Raw == nil {
		p.Context = nil
	}
}

// codexChoices are the choices from rows' first on, each with the rows it
// wraps onto, up to the blank row that ends them.
func codexChoices(rows []string) []string {
	var out []string
	for _, r := range rows {
		t := trimFrame(r)
		if t == "" {
			break
		}
		if m := rePromptOption.FindStringSubmatch(t); m != nil && m[3] == chatItoa(len(out)+1) {
			out = append(out, m[4])
			continue
		}
		if len(out) == 0 {
			return nil
		}
		last := &out[len(out)-1]
		// Codex also breaks a command after a "/" and a word's "-".
		if n := len(*last); strings.HasSuffix(*last, "/") || n > 1 && (*last)[n-1] == '-' && (*last)[n-2] != ' ' && (*last)[n-2] != '-' {
			*last += t
		} else {
			*last = promptJoin(*last, t)
		}
	}
	return out
}

// codexPath is a path with the row it goes on with: cut at the screen's
// edge, or at a space of its own.
func codexPath(path, more string, width int) string {
	if path == "" || lastWordCells(path)+firstWordCells(more) > width-4 {
		return path + more
	}
	return path + " " + more
}
