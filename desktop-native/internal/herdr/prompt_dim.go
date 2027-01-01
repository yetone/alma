package herdr

import (
	"strconv"
	"strings"

	"github.com/yetone/alma/desktop-native/internal/lazyre"
)

// Dim (dima) asks in a box of its own, over its message field:
//
//	╭─ Permission required [local] ──────────────────────────╮
//	│ # Write outside the folder                             │
//	│ $ echo out > ../outside.txt                            │
//	│ › Allow once     Reject     Permissions                │
//	╰──────────────── y allow · n reject · ←→/Tab move ──────╯
//
//	╭────────────────────────────────────────────────────────╮
//	│ › ✓ Toppings       Size     Confirm                    │
//	│ Which toppings should the pizza have?                  │
//	│   1 [x] Cheese                                         │
//	│ › 2 [ ] Olives                                         │
//	│   3 [ ] Type your own answer                           │
//	╰──────────────────── ↑↓ move · Space toggle · … ────────╯
//
// It speaks ten languages, so the boxes are read by their shape: the choices
// in a row or the marks, never by the words. server-go's
// herdr/dimprompt.go, iOS's DimPrompt.swift and Android's DimPrompt.kt are
// the same.

// dimOwnWords is "Type your own answer" in Dim's languages: the one row that
// takes words, which looks like any other choice.
var dimOwnWords = []string{
	"Type your own answer", "Eigene Antwort eingeben", "Escribe tu respuesta", "Saisir votre réponse",
	"Ketik jawaban sendiri", "自由回答を入力", "직접 답변 입력", "Digite sua resposta", "Escreva a sua resposta",
	"输入自定义回答", "自行輸入回答",
}

var (
	dimOptionRe = lazyre.New(`^(› |  ) ?(\d{1,2}) (\[x\]|\[ \]|\(•\)|\( \)) (.+)$`)
	dimAnswerRe = lazyre.New(`^ {2,3}(\d{1,2}) (\S.*)$`)
	dimCountRe  = lazyre.New(`^(.*) (\d{1,2})/(\d{1,2})$`)
)

// dimBox is the box Dim has open, without its frame.
type dimBox struct {
	title string
	rows  []string
	foot  string
}

// dimEdge is what a frame's top or bottom line says between its rules.
func dimEdge(t string) string {
	return strings.Trim(t, "╭╮╰╯─━ ")
}

func dimBoxOf(lines []string) *dimBox {
	end := -1
	under := 0
	for i := len(lines) - 1; i >= 0 && under <= 4; i-- {
		t := strings.TrimSpace(lines[i])
		if t == "" {
			continue
		}
		if strings.HasPrefix(t, "╰─") {
			end = i
			break
		}
		under++
	}
	if end < 0 {
		return nil
	}
	b := &dimBox{foot: dimEdge(strings.TrimSpace(lines[end]))}
	for i := end - 1; i >= 0; i-- {
		t := strings.TrimSpace(lines[i])
		if strings.HasPrefix(t, "╭─") {
			b.title = dimEdge(t)
			for l, r := 0, len(b.rows)-1; l < r; l, r = l+1, r-1 {
				b.rows[l], b.rows[r] = b.rows[r], b.rows[l]
			}
			return b
		}
		if !strings.HasPrefix(t, "│") {
			return nil
		}
		t = strings.TrimPrefix(strings.TrimSuffix(strings.TrimPrefix(t, "│"), "│"), " ")
		b.rows = append(b.rows, strings.TrimRight(t, " "))
	}
	return nil
}

// dimChoices splits a row of choices, "› Allow once     Reject", and says
// which one is picked; -1 for no such row.
func dimChoices(row string) ([]string, int) {
	picked := -1
	var out []string
	for rest := row; ; {
		mark := ""
		for _, m := range []string{"› ", "  "} {
			if strings.HasPrefix(rest, m) {
				mark = m
			}
		}
		if mark == "" {
			return nil, -1
		}
		if mark == "› " {
			if picked >= 0 {
				return nil, -1
			}
			picked = len(out)
		}
		rest = rest[len(mark):]
		// Three columns stand between two choices, before the next one's mark.
		// A question not answered yet starts with two blanks in its tick's place.
		cut := -1
		for i := min(2, len(rest)); i < len(rest); i++ {
			if strings.HasPrefix(rest[i:], "   › ") || strings.HasPrefix(rest[i:], "     ") {
				cut = i
				break
			}
		}
		if cut < 0 {
			out = append(out, strings.TrimRight(rest, " "))
			break
		}
		out = append(out, strings.TrimRight(rest[:cut], " "))
		rest = rest[cut+3:]
	}
	return out, picked
}

// dimPrompt reads the box Dim has open; nil for none.
func dimPrompt(lines []string) *PendingPrompt {
	b := dimBoxOf(lines)
	if b == nil {
		return nil
	}
	p := dimApproval(b)
	if p == nil {
		if p = dimQuestion(b); p == nil {
			return nil
		}
		// Esc turns the questions down; out of the field for the user's words
		// it only closes that.
		p.Cancel = len(p.Options) == 1 || !dimFieldOpen(b, p)
	}
	p.Cursor = -1
	for i, o := range p.Options {
		if o.Selected {
			p.Cursor = i
		}
	}
	return p
}

// dimFieldOpen: the field for the user's words is open and takes every key.
// Only then is Tab not among the keys under the box.
func dimFieldOpen(b *dimBox, p *PendingPrompt) bool {
	own := p.Options[len(p.Options)-1]
	return own.Write != nil && own.Selected && strings.Contains(b.foot, "Esc") && !strings.Contains(b.foot, "Tab")
}

// dimApproval is a tool waiting for a yes.
func dimApproval(b *dimBox) *PendingPrompt {
	last := len(b.rows) - 1
	for last >= 0 && b.rows[last] == "" {
		last--
	}
	if last < 0 || b.title == "" {
		return nil
	}
	choices, picked := dimChoices(b.rows[last])
	if picked < 0 || len(choices) < 2 {
		return nil
	}
	// The last choice opens Dim's permission settings, and its name is the
	// same in every language. A subagent's request has none, and says whose
	// it is instead.
	if choices[len(choices)-1] != "Permissions" {
		member := false
		for _, r := range b.rows[:last] {
			member = member || strings.HasPrefix(r, "Leader branch: ")
		}
		if !member {
			return nil
		}
	}
	title := b.title
	if i := strings.LastIndex(title, " ["); i > 0 && strings.HasSuffix(title, "]") {
		title = title[:i]
	}
	p := &PendingPrompt{Question: &title, Context: &PromptContext{}}
	c := p.Context
	for _, r := range b.rows[:last] {
		switch {
		case r == "":
		case strings.HasPrefix(r, "$ ") && c.Command == nil:
			cmd := r[2:]
			c.Command = &cmd
		case c.Command != nil:
			c.Notes = append(c.Notes, strings.TrimSpace(r))
		case c.Title == "":
			c.Title = strings.TrimPrefix(r, "# ")
		default:
			c.Detail = append(c.Detail, strings.TrimPrefix(r, "# "))
		}
	}
	for i, label := range choices {
		if label == "Permissions" && i == len(choices)-1 {
			break
		}
		keys := make([]string, 0, len(choices))
		for k := picked; k != i; {
			if i > picked {
				keys = append(keys, "right")
				k++
			} else {
				keys = append(keys, "left")
				k--
			}
		}
		p.Options = append(p.Options, PromptOption{
			Number: strconv.Itoa(i + 1), Label: label, Selected: i == picked,
			Keys: [][]string{append(keys, "enter")},
		})
	}
	return p
}

// dimQuestion is ask_user: a page for each question, then one that sends the
// answers.
func dimQuestion(b *dimBox) *PendingPrompt {
	if len(b.rows) < 3 || b.title != "" {
		return nil
	}
	// The row of pages ends in "1/3", if there is room. Where the pages don't
	// fit, it has only the one that is up.
	tabs, picked := dimChoices(b.rows[0])
	at, pages := picked, len(tabs)
	if m := dimCountRe.FindStringSubmatch(b.rows[0]); m != nil {
		tabs, picked = dimChoices(strings.TrimRight(m[1], " "))
		at, _ = strconv.Atoi(m[2])
		pages, _ = strconv.Atoi(m[3])
		at--
	}
	if at < 0 || at >= pages || pages < 2 {
		return nil
	}
	others := pages == 2 // every other question is answered
	sent := ""
	if len(tabs) == pages && picked == at {
		others = true
		for i, t := range tabs[:pages-1] {
			if !strings.HasPrefix(t, "✓ ") && !strings.HasPrefix(t, "  ") {
				return nil
			}
			others = others && (i == at || strings.HasPrefix(t, "✓ "))
		}
		sent = tabs[pages-1]
	} else if picked != 0 || len(tabs) != 1 {
		return nil
	}
	if at == pages-1 {
		return dimReview(b, sent)
	}

	var finish [][]string // what sends the answers after this one
	if others && at == pages-2 {
		finish = [][]string{{"enter"}}
	}
	p := &PendingPrompt{}
	question := ""
	multi := false
	for i, r := range b.rows[1:] {
		m := dimOptionRe.FindStringSubmatch(r)
		if m == nil {
			t := strings.TrimSpace(r)
			n := len(p.Options)
			switch {
			case t == "":
			case n == 0:
				question = promptJoin(question, t)
			case strings.HasPrefix(r, "       "):
				o := &p.Options[n-1]
				if o.Write != nil {
					o.Label, o.Write.Erase = t, len([]rune(t))
				} else {
					o.Detail = promptJoin(o.Detail, t)
				}
			default:
				return nil
			}
			continue
		}
		if m[2] != strconv.Itoa(len(p.Options)+1) || i == 0 {
			return nil
		}
		o := PromptOption{Number: m[2], Label: m[4], Selected: m[1] == "› "}
		ticked := m[3] == "[x]" || m[3] == "(•)"
		box := strings.HasPrefix(m[3], "[")
		multi = multi || box
		for _, own := range dimOwnWords {
			if o.Label == own || strings.HasPrefix(o.Label, own+": ") {
				o.Write = &PromptWrite{Done: append([][]string{{"enter"}}, finish...)}
				if said := strings.TrimPrefix(o.Label[len(own):], ": "); said != "" {
					o.Label, o.Write.Erase = said, len([]rune(said))
				} else {
					o.Label = "Type something"
				}
				break
			}
		}
		switch {
		case o.Write != nil:
			o.Keys = [][]string{{o.Number}}
		case box:
			o.Keys = [][]string{{o.Number}}
		default:
			o.Keys = append([][]string{{o.Number}}, finish...)
		}
		if box {
			o.Checked = &ticked
		}
		p.Options = append(p.Options, o)
	}
	if len(p.Options) == 0 || question == "" {
		return nil
	}
	p.Question = &question
	// An open field is closed before any other key.
	if dimFieldOpen(b, p) {
		for i := range p.Options {
			o := &p.Options[i]
			if o.Write != nil {
				o.Keys = nil
			} else {
				o.Keys = append([][]string{{"esc"}}, o.Keys...)
			}
		}
		if multi {
			p.SubmitKeys = append([][]string{{"esc"}, {"tab"}}, finish...)
		}
	} else if multi {
		p.SubmitKeys = append([][]string{{"tab"}}, finish...)
	}
	if p.SubmitKeys != nil {
		p.Submit = &PromptSubmit{Label: "Next", Row: len(p.Options)}
		if finish != nil {
			p.Submit.Label = "Submit"
		}
	}
	return p
}

// dimReview is the last page: the answers, and Enter to send them.
func dimReview(b *dimBox, sent string) *PendingPrompt {
	p := &PendingPrompt{Context: &PromptContext{}}
	question := ""
	for _, r := range b.rows[1:] {
		t := strings.TrimSpace(r)
		n := len(p.Context.Detail)
		m := dimAnswerRe.FindStringSubmatch(r)
		switch {
		case t == "":
		case m != nil && m[1] == strconv.Itoa(n+1):
			p.Context.Detail = append(p.Context.Detail, m[2])
		case n == 0:
			question = promptJoin(question, t)
		default:
			p.Context.Detail[n-1] += ": " + t
		}
	}
	if question == "" || len(p.Context.Detail) == 0 {
		return nil
	}
	if sent == "" {
		sent = "Submit answers"
	}
	p.Question = &question
	p.Options = []PromptOption{{Number: "1", Label: sent, Selected: true, Keys: [][]string{{"enter"}}}}
	return p
}
