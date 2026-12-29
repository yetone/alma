//go:build z3real

package app

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// Drive a real reply and the embedded untrusted WebView without a server.
func TestZ3RealOpenUIReply(t *testing.T) {
	t.Run("chat", func(t *testing.T) { testOpenUIReplyView(t, false) })
	t.Run("bubble", func(t *testing.T) { testOpenUIReplyView(t, true) })
}

func testOpenUIReplyView(t *testing.T, bubble bool) {
	t.Setenv("ALMA_NATIVE_PREFS", t.TempDir()+"/ui-prefs.json")
	a, ts := liveApp()
	m := mustMsg("a2", "assistant", "Before\n\n```openui\n"+openUIExample+"\n```\n\nAfter", 1)
	p := theme.Light()
	var tt *ui.Tester
	var w *bpgWidget
	var view *mygo.WebView
	mygo.RunOnMain(func() {
		a.win = z3RealWin
		tt = ui.NewTester(func(c *ui.Context) {
			if bubble {
				a.botIMRowView(c, p, ts, &botIMRow{msg: &m, dm: true, tail: true}, 700)
			} else {
				a.msgAssistant(c, p, ts, &m, nil, false, false)
			}
		}, 700, 880)
	})
	defer mygo.RunOnMain(func() {
		for _, card := range a.bpg().widgets {
			card.destroy()
		}
		a.win = nil
		a.Close()
	})
	var seen string
	for i := 0; i < 160; i++ {
		mygo.RunOnMain(func() {
			tt.Advance(35 * time.Millisecond)
			tt.Frame()
			for _, card := range a.bpg().widgets {
				w = card
				view = w.view
			}
		})
		if view != nil {
			result, err := view.Page().Eval("document.body.innerText")
			if err == nil {
				seen, _ = result.(string)
			}
			if strings.Contains(seen, "Count 2") {
				break
			}
		}
		time.Sleep(40 * time.Millisecond)
	}
	if w == nil || view == nil || !strings.Contains(seen, "Count 2") {
		t.Fatalf("No card, text %q", seen)
	}
	if _, err := view.Page().Eval("document.querySelector('button').click()"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(220 * time.Millisecond)
	if v, _ := view.Page().Eval("document.body.innerText.includes('Count 3')"); v != true {
		t.Fatalf("no click")
	}
	if _, err := view.Page().Eval("document.querySelectorAll('button')[1].click()"); err != nil {
		t.Fatal(err)
	}
	var height float32
	var draft, prose string
	for i := 0; i < 20; i++ {
		mygo.RunOnMain(func() { tt.Frame(); height = w.height; draft = a.draft["t1"]; prose = strings.Join(tt.Texts(), " ") })
		if draft != "" && height > 50 {
			break
		}
		time.Sleep(80 * time.Millisecond)
	}
	if height <= 50 || draft != "Continue" || !strings.Contains(prose, "Before") || !strings.Contains(prose, "After") {
		t.Fatalf("height %v draft %q prose %q", height, draft, prose)
	}
	t.Logf("height %.1f, %s, draft: %s", height, prose, draft)
	if !bubble {
		return
	}
	mygo.RunOnMain(func() {
		m = mustMsg("tickets", "assistant", "```openui\n"+openUITickets+"\n```", 1)
	})
	var placed bool
	for i := 0; i < 120; i++ {
		mygo.RunOnMain(func() {
			tt.Advance(40 * time.Millisecond)
			tt.Frame()
			for k, card := range a.bpg().widgets {
				if strings.HasPrefix(k, "openui/tickets/") {
					view = card.view
					placed = tt.WebViewAt(310, 55) != nil
				}
			}
		})
		if placed && view != nil {
			if ok, _ := view.Page().Eval("document.body.innerText.includes('Total 10')"); ok == true {
				break
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !placed || view == nil {
		t.Fatal("standalone IM card has no usable width or height")
	}
	for _, step := range []struct {
		idx  int
		want string
	}{{1, "Total 15"}, {0, "Total 10"}} {
		_, err := view.Page().Eval("document.querySelectorAll('button')[" + strconv.Itoa(step.idx) + "].click()")
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(180 * time.Millisecond)
		if v, _ := view.Page().Eval("document.body.innerText"); v == nil || !strings.Contains(v.(string), step.want) {
			t.Fatalf("wanted %s, got %v", step.want, v)
		}
		t.Log("tickets", step.want)
	}
}
