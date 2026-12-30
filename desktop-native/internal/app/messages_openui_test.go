package app

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

const openUIExample = `root = Card([CardHeader("Counter"), TextContent("Count " + $n), Buttons([Button("+1", @Set($n, $n + 1)), Button("Next", @ToAssistant("Continue"))])])
$n = 2`

const openUITickets = `root = Card([CardHeader("Tickets"), TextContent("Total " + (5 * $qty)), Buttons([Button("-1", @Set($qty, $qty - 1)), Button("+1", @Set($qty, $qty + 1))])])
$qty = 2`

func TestOpenUIBotBubble(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", t.TempDir()+"/ui-prefs.json")
	fence := "```openui\n" + openUITickets + "\n```"
	for _, tc := range []struct {
		dm    bool
		after string
	}{{true, "\n\nAfter the card."}, {true, ""}, {false, ""}} {
		a, ts := liveApp()
		m := mustMsg("bot", "assistant", fence+tc.after, 1)
		r := botIMRow{msg: &m, dm: tc.dm, tail: true}
		p := theme.Dark()
		tt := ui.NewTester(func(c *ui.Context) { a.botIMRowView(c, p, ts, &r, 700) }, 700, 700)
		botIMPump(tt)
		if len(a.bpg().widgets) != 1 || strings.Contains(strings.Join(tt.Texts(), " "), "CardHeader") {
			t.Fatalf("IM reply with dm=%v showed code instead of one card: %v", tc.dm, tt.Texts())
		}
		m.Message.Parts = append(m.Message.Parts, api.Part{Type: "text", Text: fence})
		botIMPump(tt)
		if len(a.bpg().widgets) != 2 {
			t.Fatalf("two separate parts gave %d cards", len(a.bpg().widgets))
		}
		if a.msgPass.m != nil {
			t.Fatal("IM message leaked to another row")
		}
		a.Close()
	}
}

func TestOpenUIReply(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", t.TempDir()+"/ui-prefs.json")
	a, ts := liveApp()
	defer delete(bpgStates, a)
	p := theme.Light()
	md := a.msgMarkdown(p)
	if md.think.Code["openui"] != nil || md.prose.Code["mermaid"] == nil {
		t.Fatal("unexpected Markdown handlers")
	}
	fence := "\n\n```openui\n" + openUIExample + "\n```\n\n"
	for _, tc := range []struct {
		text  string
		live  bool
		count int
	}{
		{"Hello **Markdown** $a+b$\n\n```js\n1+1\n```", false, 0},
		{"Before" + fence + "After", false, 1},
		{"Before" + fence + "After" + fence, false, 2},
		{"Before" + fence + "After" + fence, true, 2},
		{"Before\n\n```openui\nroot = Card([", true, 1},
		{"Before\n\n```openui\nroot = Card([", false, 0},
	} {
		m := mustMsg("a1", "assistant", tc.text, 1)
		tt := ui.NewTester(func(c *ui.Context) {
			a.msgAssistant(c, p, ts, &m, nil, tc.live, false)
		}, 780, 920)
		a.bpg().widgets = map[string]*bpgWidget{}
		for range 36 {
			tt.Advance(40 * time.Millisecond)
			tt.Frame()
		}
		if n := len(a.bpg().widgets); n != tc.count {
			t.Errorf("live %t: got %d cards want %d, text %v", tc.live, n, tc.count, tt.Texts())
		}
		for _, w := range a.bpg().widgets {
			if w.html != openUIPage || w.thread != "t1" {
				t.Fatal("wrong widget or thread")
			}
			a.draft["t1"] = "Existing draft"
			a.current = "t2"
			w.prompt("Stale")
			a.current = "t1"
			w.prompt("Continue")
			if a.draft["t1"] != "Existing draft\nContinue" {
				t.Fatal("lost draft")
			}
		}
		if m.Message.Parts[0].Text != tc.text {
			t.Fatal("message changed")
		}
	}
}

func TestOpenUIHint(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", t.TempDir()+"/ui-prefs.json")
	a, _ := liveApp()
	normal := map[string]any{"threadId": "t1"}
	a.ux34Sender("t1", nil, "generate_response", normal)
	if normal["ephemeralContext"] != openUIHint {
		t.Fatal("missing display instructions")
	}
	pre := map[string]any{"ephemeralContext": "existing"}
	a.ux34Sender("t1", nil, "generate_response", pre)
	if pre["ephemeralContext"] != "existing" {
		t.Fatal("overwrote context")
	}
	quick := map[string]any{"fromQuickChat": true}
	a.ux34Sender("t1", nil, "generate_response", quick)
	if quick["ephemeralContext"] != nil {
		t.Fatal("changed quick chat")
	}
	stop := map[string]any{}
	a.ux34Sender("t1", nil, "stop_generation", stop)
	if stop["ephemeralContext"] != nil {
		t.Fatal("changed stop")
	}
	if strings.Contains(openUIUpdate("</script>\n\"", false), "</script>") {
		t.Fatal("unescaped language string")
	}
}
