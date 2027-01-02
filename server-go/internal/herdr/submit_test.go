package herdr

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"
	"unicode/utf8"
)

// submit.test.ts in Go. X: @Lemo369: a message sometimes failed with no
// reaction, as if it was never sent: the Enter pressed after the paste was
// lost and the message sat in the agent's input box while herdr said it
// was sent.

func submitBox(held string) string {
	return strings.Join([]string{"❯ earlier message", "⏺ Done.", "──────────────────", "❯ " + held, "──────────────────", "  Opus 5.5 │ ◑ thinking"}, "\n")
}

func TestComposerHolds(t *testing.T) {
	for _, c := range []struct {
		screen, text string
		want         bool
	}{
		{submitBox("fix the build"), "fix the build", true},
		{submitBox("fix the build on\n  Windows please\n  "), "fix the build on Windows please", true},
		{submitBox("看一下这个函数为什么\n  会失败"), "看一下这个函数为什么会失败", true},
		// The paste Claude folded, and image paths it is still reading.
		{submitBox("[Pasted text #1 +40 lines]"), strings.Repeat("a\n", 40), true},
		{submitBox("[Image #1] [Image #2]"), "/u/a.png /u/b.png", true},
		// Once the box let go of it.
		{submitBox(""), "fix the build", false},
		{submitBox(`Try "refactor <filepath>"`), "fix the build", false},
		// The talk above repeats it after a ❯, outside the box.
		{strings.Join([]string{"❯ fix the build", "⏺ On it.", "────", "❯ ", "────"}, "\n"), "fix the build", false},
		// Not Claude's screen.
		{"$ fix the build", "fix the build", false},
		// Something else typed there.
		{submitBox("half a thought"), "fix the build", false},
		// A box scrolled to its end shows a good part of a long message.
		{submitBox("the end of a long message here"), "a long start " + strings.Repeat("x", 40) + " the end of a long message here", true},
		{submitBox("<pasted_content>fix</pasted_content> it"), "fix it", true},
		// 40 code units in: an emoji (two units) at the cut.
		{submitBox(strings.Repeat("a", 39) + "😀b"), strings.Repeat("a", 39) + "😀b", true},
		// JS slices into the pair: its high half alone matches another emoji.
		{submitBox(strings.Repeat("a", 39) + "😃"), strings.Repeat("a", 39) + "😀", true},
		{submitBox(strings.Repeat("a", 39) + "中"), strings.Repeat("a", 39) + "😀", false},
	} {
		if got := ComposerHolds(c.screen, c.text); got != c.want {
			t.Errorf("ComposerHolds(%q, %q) = %v", c.screen, c.text, got)
		}
	}
}

// Discord: arche: on Android, a long message to a Codex chat sat in
// Codex's input box until Send was pressed in its terminal: Codex folded
// the paste into [Pasted Content 1288 chars] and the Enter after it was
// lost (seen in codex-cli 0.172 under tmux).
func codexHolding(held string) string {
	return strings.Join([]string{"› fix the build", "", "• On it.", "", "  Worked for 1s • 3:08 PM", "", "", "› " + held, "", "  GPT-5.6-Luna high · ~/project", "  ← for agents · ? for shortcuts"}, "\n")
}

func TestComposerHoldsCodex(t *testing.T) {
	for _, c := range []struct {
		screen, text string
		want         bool
	}{
		{codexHolding("[Pasted Content 1288 chars]"), strings.Repeat("第1行\n", 40), true},
		{codexHolding("看一下这个函数为什么\n  会失败"), "看一下这个函数为什么会失败", true},
		{codexHolding("Ask Codex to do anything"), "fix the build", false},
		// The talk above repeats it after a ›, with Codex's answer under it.
		{strings.Join([]string{"› fix the build", "", "• On it."}, "\n"), "fix the build", false},
	} {
		if got := ComposerHolds(c.screen, c.text); got != c.want {
			t.Errorf("ComposerHolds(%q, %q) = %v", c.screen, c.text, got)
		}
	}
}

// grokScreen is Grok Build's screen, its rounded input box holding text.
func grokScreen(text string) string {
	rows := []string{"     ❯ earlier message", "", "  ╭──────────────────────────────╮"}
	for i, l := range strings.Split(text, "\n") {
		lead := "❯"
		if i > 0 {
			lead = " "
		}
		rows = append(rows, fmt.Sprintf("  │ %s %-26s │", lead, l))
	}
	rows = append(rows, "  ╰─────────── Grok 4.7 (max) ─╯", "  Enter:send  │  Opt+Enter:newline  │  Shift+Tab:mode")
	return strings.Join(rows, "\n")
}

// X: @lingran7031 — on Windows a message of several lines went to Grok Build
// one line a message.
func TestGrokComposerAndConsoleLines(t *testing.T) {
	for _, c := range []struct {
		screen, want string
		ok           bool
	}{
		{grokScreen("alpha\nbeta"), "alpha\nbeta", true},
		{grokScreen(""), "", true},
		{"     ❯ alpha\n       beta\n", "", false},
		{"╭──╮\n│ hi │\n╰──╯", "", false},
	} {
		if got, ok := GrokComposer(c.screen); got != c.want || ok != c.ok {
			t.Errorf("GrokComposer(%q) = %q, %v", c.screen, got, ok)
		}
	}
	if !ComposerHolds(grokScreen("alpha\nbeta"), "alpha\nbeta") || ComposerHolds(grokScreen(""), "alpha\nbeta") {
		t.Error("ComposerHolds misreads Grok's box")
	}
	for in, want := range map[string]string{
		"alpha\nbeta":      "alpha\x1b\rbeta",
		"a\r\nb\rc\x1b[1m": "a\x1b\rb\x1b\rc[1m",
	} {
		if got := ConsoleLines(in); got != want {
			t.Errorf("ConsoleLines(%q) = %q, want %q", in, got, want)
		}
	}
	if BreaksLine("one line") || !BreaksLine("two\nlines") {
		t.Error("BreaksLine")
	}
	for in, want := range map[string]string{
		"\x1b[200~alpha\nbeta\x1b[201~": "alpha\x1b\rbeta",
		"\x1b[200~one line\x1b[201~x":   "\x1b[200~one line\x1b[201~x",
		"a\nb":                          "a\nb",
	} {
		if got := ConsolePastes(in); got != want {
			t.Errorf("ConsolePastes(%q) = %q, want %q", in, got, want)
		}
	}
}

// submitAgent is an agent screen whose input box empties after the nth
// Enter (never, for +Inf).
type submitAgent struct {
	enters, reads int
	io            SubmitIO
}

func newSubmitAgent(text string, goesAfter float64) *submitAgent {
	a := &submitAgent{}
	a.io = SubmitIO{
		Read: func() (string, bool) {
			a.reads++
			if float64(a.enters) >= goesAfter {
				return submitBox(""), true
			}
			return submitBox(text), true
		},
		Enter: func() error { a.enters++; return nil },
		Sleep: func(int) {},
	}
	return a
}

func TestEnsureSubmitted(t *testing.T) {
	t.Run("leaves a message that went alone", func(t *testing.T) {
		a := newSubmitAgent("fix the build", 0)
		if got, err := EnsureSubmitted(a.io, "fix the build", 0); got || err != nil || a.enters != 0 {
			t.Fatal(got, err, a.enters)
		}
	})
	t.Run("presses Enter again while the box holds the message", func(t *testing.T) {
		a := newSubmitAgent("fix the build", 2)
		if got, err := EnsureSubmitted(a.io, "fix the build", 0); !got || err != nil || a.enters != 2 {
			t.Fatal(got, err, a.enters)
		}
	})
	t.Run("fails when Enter never sends it", func(t *testing.T) {
		a := newSubmitAgent("fix the build", math.Inf(1))
		_, err := EnsureSubmitted(a.io, "fix the build", 0)
		var re *RPCError
		if !errors.As(err, &re) || re.Code != "not_submitted" || a.enters != SubmitTries {
			t.Fatal(err, a.enters)
		}
	})
	t.Run("gives the box time to let go by itself before pressing", func(t *testing.T) {
		reads := 0
		io := SubmitIO{
			Read: func() (string, bool) {
				reads++
				if reads > 3 {
					return submitBox(""), true
				}
				return submitBox("fix the build"), true
			},
			Enter: func() error { t.Fatal("pressed Enter"); return nil },
			Sleep: func(int) {},
		}
		if got, err := EnsureSubmitted(io, "fix the build", 1_500); got || err != nil {
			t.Fatal(got, err)
		}
	})
	t.Run("leaves a slash command alone", func(t *testing.T) {
		for _, text := range []string{"/model", "/compact keep the tests", "  /clear　now"} {
			a := newSubmitAgent(text, math.Inf(1))
			if got, err := EnsureSubmitted(a.io, text, 0); got || err != nil || a.reads != 0 {
				t.Fatal(text, got, err, a.reads)
			}
		}
	})
	t.Run("still checks a message that starts with a path", func(t *testing.T) {
		a := newSubmitAgent("/u/a.png what is this", 1)
		if got, err := EnsureSubmitted(a.io, "/u/a.png what is this", 0); !got || err != nil || a.enters != 1 {
			t.Fatal(got, err, a.enters)
		}
	})
	t.Run("treats a screen it cannot read as gone", func(t *testing.T) {
		io := SubmitIO{
			Read:  func() (string, bool) { return "", false },
			Enter: func() error { t.Fatal("pressed Enter"); return nil },
			Sleep: func(int) {},
		}
		if got, err := EnsureSubmitted(io, "fix the build", 0); got || err != nil {
			t.Fatal(got, err)
		}
	})
	// What the screens of an agent already at work say, one a read, the
	// last of them over and over; each Enter goes on to the next list.
	busy := func(text string, lists ...[]string) (pressed bool, enters int, err error) {
		n := 0
		io := SubmitIO{
			Busy: true,
			Read: func() (string, bool) {
				l := lists[min(enters, len(lists)-1)]
				s := l[min(n, len(l)-1)]
				n++
				return s, s != "-"
			},
			Enter: func() error { enters++; n = 0; return nil },
			Sleep: func(int) {},
		}
		pressed, err = EnsureSubmitted(io, text, SubmitSettleMS)
		return pressed, enters, err
	}
	held, free := codexRuled("", "› second task"), codexRuled("", codexEmptyBox)
	waits := codexRuled("• Messages to be submitted after next tool call (press esc to interrupt and send immediately)\n  ↳ second task", codexEmptyBox)
	t.Run("an agent at work took it: its box is empty and stays so", func(t *testing.T) {
		if p, n, err := busy("second task", []string{free, waits}); p || n != 0 || err != nil {
			t.Fatal(p, n, err)
		}
	})
	t.Run("an agent at work kept it in its box (alma-releases#1168)", func(t *testing.T) {
		if p, n, err := busy("second task", []string{held}, []string{waits}); !p || n != 1 || err != nil {
			t.Fatal(p, n, err)
		}
		// Drawn a moment late, or the screen can't be read at first.
		if p, n, err := busy("second task", []string{"-", "", free, free, held}, []string{waits}); !p || n != 1 || err != nil {
			t.Fatal(p, n, err)
		}
	})
	t.Run("an agent at work whose screen shows no box is left alone", func(t *testing.T) {
		if p, n, err := busy("second task", []string{"• Working\n\n› 1. Yes\n  2. No\nx"}); p || n != 0 || err != nil {
			t.Fatal(p, n, err)
		}
	})
	t.Run("an agent at work that never takes it: said so", func(t *testing.T) {
		_, n, err := busy("second task", []string{held})
		var re *RPCError
		if !errors.As(err, &re) || re.Code != "not_submitted" || n != SubmitTries {
			t.Fatal(n, err)
		}
	})
	t.Run("an empty message is not looked at", func(t *testing.T) {
		a := newSubmitAgent("", math.Inf(1))
		if got, err := EnsureSubmitted(a.io, " \n", 0); got || err != nil || a.reads != 0 {
			t.Fatal(got, err, a.reads)
		}
	})
	t.Run("a failing Enter fails the send", func(t *testing.T) {
		a := newSubmitAgent("fix the build", math.Inf(1))
		a.io.Enter = func() error { return errors.New("gone") }
		if _, err := EnsureSubmitted(a.io, "fix the build", 0); err == nil || err.Error() != "gone" {
			t.Fatal(err)
		}
	})
}

// TestSubmitMirrorsNode: the parts of submit.ts this port follows.
func TestSubmitMirrorsNode(t *testing.T) {
	src := readNodeSource(t, "submit.ts")
	for _, want := range []string{
		"export const SUBMIT_SETTLE_MS = 1_500;",
		"export const SUBMIT_TRIES = 3;",
		"const SUBMIT_WATCH_MS = 1_200;",
		"const POLL_MS = 150;",
		"const PASTE_PLACEHOLDER = /\\[(?:(?:Image|Pasted text) #\\d+|Pasted Content \\d+ chars\\])/;",
		"const box = claudeComposer(screen) ?? codexComposer(screen) ?? grokComposer(screen);",
		"return text.replace(/\\x1b/g, '').replace(/\\r\\n?/g, '\\n').split('\\n').join('\\x1b\\r');",
		"return s.replace(/<\\/?pasted_content[^>]*>/g, '').replace(/\\s+/g, '');",
		"return held.includes(sent.slice(0, 40)) || (held.length >= Math.min(sent.length, 12) && sent.includes(held));",
		"if (!text.trim() || /^\\/[\\w:-]+(?:\\s|$)/.test(text.trimStart())) return false;",
		"for (let waited = 0; ; waited += POLL_MS) {",
		"\"The message reached the agent's input box, but Enter didn't send it. It is still there: press Enter in the agent's terminal to send it.\"",
	} {
		if !strings.Contains(src, want) {
			t.Errorf("submit.ts changed: %q gone", want)
		}
	}
}

// Discord: humorce — a pasted `/skill …` reached Claude Code wrapped in
// <pasted_content> and never ran: a one-line command is typed instead.
func TestTypedSlashCommand(t *testing.T) {
	for text, want := range map[string]bool{
		"/skill write the tests":         true,
		"/compact":                       true,
		"  /model opus":                  true,
		"/u/a.png":                       false,
		"/u/a.png /u/b.jpg":              false,
		"/skill one\ntwo":                false,
		"fix /this":                      false,
		"/x " + strings.Repeat("a", 600): false,
	} {
		if got := TypedSlashCommand(text); got != want {
			t.Errorf("TypedSlashCommand(%q) = %v, want %v", text, got, want)
		}
	}
}

func TestSubmitComposerDraftAndClear(t *testing.T) {
	claudeBox := func(body string) string {
		return strings.Join([]string{"● Done.", "──────────", "❯ " + body, "──────────", "  ? for shortcuts"}, "\n")
	}
	codexBox := func(body string) string {
		return strings.Join([]string{"• Ready", "", "› " + body, "", "  gpt-5.4 · 90% left · ~/app"}, "\n")
	}
	piBox := func(body string) string {
		return strings.Join([]string{"──────────", body, "──────────", "~/app"}, "\n")
	}

	if got := ComposerDraft("claude", claudeBox("half typed")); got != "half typed" {
		t.Fatalf("claude draft = %q, want %q", got, "half typed")
	}
	if got := ComposerDraft("claude", claudeBox(`Try "refactor <filepath>"`)); got != "" {
		t.Fatalf("claude placeholder should be ignored, got %q", got)
	}
	if got := ComposerDraft("codex", codexBox("partial note")); got != "partial note" {
		t.Fatalf("codex draft = %q, want %q", got, "partial note")
	}
	if got := ComposerDraft("codex", codexBox("Ask Codex to do anything")); got != "" {
		t.Fatalf("codex placeholder should be ignored, got %q", got)
	}
	if got := ComposerDraft("pi", piBox("/model")); got != "/model" {
		t.Fatalf("pi draft = %q, want %q", got, "/model")
	}
	if got := ComposerDraft("pi", piBox(">")); got != "" {
		t.Fatalf("empty pi prompt should be ignored, got %q", got)
	}
	if got := ComposerDraft("claude", "Do you want to proceed?\n ❯ 1. Yes\n   2. No\n Esc to cancel"); got != "" {
		t.Fatalf("dialog screen should not report a draft, got %q", got)
	}

	if got := ClearDraftBytes("one line", false); got != "\x15\x0b" {
		t.Fatalf("single-line clear = %q", got)
	}
	if got := ClearDraftBytes("/model", true); got != "\x1b\x15\x0b" {
		t.Fatalf("pi slash clear = %q", got)
	}
	if got := ClearDraftBytes("line1\nline2", false); got != "\x15\x0b\x7f\x0b\x15\x0b" {
		t.Fatalf("multi-line clear = %q", got)
	}
}

// Dim makes a file of a paste of 201 characters or of four lines, and its
// model reads the file's name: a brief goes in as several short pastes.
func TestDimPaste(t *testing.T) {
	for in, want := range map[string]string{
		"hi":            "\x1b[200~hi\x1b[201~",
		"a\r\nb\nc":     "\x1b[200~a\nb\nc\x1b[201~",
		"a\nb\nc\nd":    "\x1b[200~a\nb\nc\x1b[201~\x1b[200~\nd\x1b[201~",
		"\n\n\n\n":      "\x1b[200~\n\n\x1b[201~\x1b[200~\n\n\x1b[201~",
		"a\x1b[201~\nb": "\x1b[200~a[201~\nb\x1b[201~",
	} {
		if got := DimPaste(in); got != want {
			t.Errorf("DimPaste(%q) = %q, want %q", in, got, want)
		}
	}
	long := strings.Repeat("字", 450) + "\n- one\n- two\n\n" + strings.Repeat("x y ", 120) + "\nend"
	parts := bracketedPaste.FindAllStringSubmatch(DimPaste(long), -1)
	joined := ""
	for _, p := range parts {
		joined += p[1]
		if n := utf8.RuneCountInString(p[1]); n == 0 || n > 200 || strings.Count(p[1], "\n") > 2 {
			t.Errorf("a part of %d characters, %d breaks", n, strings.Count(p[1], "\n"))
		}
	}
	if joined != long || len(parts) < 5 {
		t.Errorf("%d parts, joined %q", len(parts), joined)
	}
	if got := DimPastes("\x1b[200~a\nb\nc\nd\x1b[201~\r"); got != "\x1b[200~a\nb\nc\x1b[201~\x1b[200~\nd\x1b[201~\r" {
		t.Errorf("DimPastes %q", got)
	}
	for _, same := range []string{"\x1b[200~one line\x1b[201~x", "a\nb\nc\nd", "\x1b[200~" + strings.Repeat("x\n", 15000) + "\x1b[201~"} {
		if got := DimPastes(same); got != same {
			t.Errorf("changed %.40q to %.40q", same, got)
		}
	}
}
