package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

func TestUserBubbleFold(t *testing.T) {
	a, ts := liveApp()
	defer i18n.SetLanguage(i18n.Language())
	i18n.SetLanguage("en")
	p := theme.Light()
	const five = "one\ntwo\nthree\nfour\nfive"
	const long = five + "\nsix\nseven\neight\nnine"
	msgs := []api.Message{mustMsg("short", "user", five, 0)}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).FillWidth().Children(func() { a.msgRow(c, p, ts, msgs, 0, false, true) })
	}, 640, 500)
	height := func(text string) float32 {
		t.Helper()
		r, ok := tt.Find(text)
		if !ok {
			t.Fatalf("missing message body: %q", tt.Texts())
		}
		return r.H
	}
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	if tt.HasText("Show all") || tt.HasText("Show less") {
		t.Fatal("exactly five lines should have no toggle")
	}
	preview := height(five)
	msgs[0] = mustMsg("optimistic-1", "user", long, 0)
	tt.Frame()
	if h := height(long); h < preview-.5 || h > preview+.5 || !tt.HasText("Show all") {
		t.Fatalf("collapsed height %.2f, want five lines (%.2f) and a toggle: %q", h, preview, tt.Texts())
	}
	click("Copy")
	if got := tt.Clipboard(); got != long {
		t.Fatalf("copied %q, want the entire message", got)
	}
	click("Show all")
	if height(long) <= preview || !tt.HasText("Show less") {
		t.Fatal("expand did not reveal the rest of the message")
	}
	msgs[0] = mustMsg("server-1", "user", long, 0)
	msgs[0].Metadata.OptimisticID = "optimistic-1"
	tt.Frame()
	if !tt.HasText("Show less") || height(long) <= preview {
		t.Fatal("server echo lost the expanded state")
	}
	click("Show less")
	if h := height(long); h < preview-.5 || h > preview+.5 || !tt.HasText("Show all") {
		t.Fatalf("folding again left %.2f of text", h)
	}
	msgs[0] = mustMsg("reply", "assistant", strings.ReplaceAll(long, "\n", "  \n"), 1)
	tt.Frame()
	if tt.HasText("Show all") || tt.HasText("Show less") || height(long) <= preview {
		t.Fatal("assistant reply was folded")
	}
}

func TestUserBubbleFoldFollowsWrapping(t *testing.T) {
	a, ts := liveApp()
	p := theme.Light()
	m := mustMsg("wrapped", "user", strings.Repeat("visual line ", 22), 0)
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).FillWidth().AlignItems(ui.End).Children(func() { a.mzUserBubble(c, p, ts, &m) })
	}, 900, 600)
	more := i18n.T("herdr.chat.outputMore", "Show all")
	if tt.HasText(more) {
		t.Fatal("wide bubble should fit without a toggle")
	}
	tt.SetSize(240, 600)
	tt.Frame()
	if !tt.HasText(more) {
		t.Fatal("soft wraps alone should fold the narrow bubble")
	}
	tt.SetSize(900, 600)
	tt.Frame()
	if tt.HasText(more) {
		t.Fatal("toggle stayed after widening the bubble")
	}
}
