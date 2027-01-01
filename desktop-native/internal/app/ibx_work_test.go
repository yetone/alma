package app

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
)

// ibxWork is an inbox with work in it: boards' cards, pull requests, a run
// and an operation that stopped.
func ibxWork() ([]api.InboxItem, map[string]api.InboxDetail) {
	legion := &api.LeadAsk{ID: "l1", Source: "legion", Questions: []api.LeadAskQuestion{{
		Question: "The budget of $20 is spent, and two of the five parts are still open.",
		Options:  []api.LeadAskOption{{Label: "Raise the budget", Kind: "raise"}, {Label: "End the operation", Kind: "end"}},
	}}}
	run := &api.LeadAsk{ID: "r1", Source: "run", Title: "Move the queue to SQLite", Questions: []api.LeadAskQuestion{{
		Question: "Two attempts failed on the same test.",
		Options:  []api.LeadAskOption{{Label: "Continue", Kind: "resume"}, {Label: "Stop", Kind: "stop"}},
	}}}
	items := []api.InboxItem{
		{Key: "alma:op", Group: "decide", Source: "alma", Kind: "legion", Title: "Rewrite the checkout", At: ibxAgo(26 * time.Minute),
			Preview: "The budget of $20 is spent, and two of the five parts are still open.",
			Asks:    []api.InboxAsk{ibxAskOf("l1", "alma:op", legion, "Legion")}, Open: api.InboxOpen{ThreadID: "op"}},
		{Key: "card:c3", Group: "decide", Source: "board", Kind: "run", Title: "Move the queue to SQLite", Project: "Release 1.2", At: ibxAgo(8 * time.Minute),
			Preview: "Two attempts failed on the same test.", Asks: []api.InboxAsk{ibxAskOf("r1", "card:c3", run)}, Open: api.InboxOpen{BoardID: "b1", CardID: "c3"}},
		{Key: "alma:fix", Group: "review", Source: "alma", Kind: "reply", Title: "Fix the flicker on open", Project: "alma", At: ibxAgo(4 * time.Minute),
			Preview: "The sidebar no longer flickers.", Open: api.InboxOpen{ThreadID: "fix"},
			Card: &api.InboxCard{ID: "c1", BoardID: "b1", Board: "Release 1.2", Title: "Sidebar flickers when the window opens"},
			PR:   &api.InboxPR{Number: 214, URL: "https://github.com/acme/app/pull/214", Title: "Draw the sidebar before the first frame", Need: "review"}},
		{Key: "card:c2", Group: "review", Source: "board", Kind: "card", Title: "Write the migration guide", Project: "Release 1.2", Agent: "codex", At: ibxAgo(40 * time.Minute),
			Preview: "The guide covers both databases.", Card: &api.InboxCard{ID: "c2", BoardID: "b1", Board: "Release 1.2", Title: "Write the migration guide"}, Open: api.InboxOpen{BoardID: "b1", CardID: "c2"}},
		{Key: "herdr:w1:p7", Group: "review", Source: "herdr", Kind: "pr", Title: "Settings store", Project: "api", Agent: "codex", At: ibxAgo(2 * time.Hour),
			Preview: "#209 Keep settings in one table", Open: api.InboxOpen{Pane: "w1:p7", Tab: "w1:t7", Workspace: "w1"},
			PR: &api.InboxPR{Number: 209, URL: "https://github.com/acme/api/pull/209", Title: "Keep settings in one table", Need: "fail"}},
		{Key: "alma:ready", Group: "review", Source: "alma", Kind: "pr", Title: "Faster search", At: ibxAgo(5 * time.Hour), Seen: true,
			Preview: "#198 Search in one pass", Open: api.InboxOpen{ThreadID: "ready"},
			PR: &api.InboxPR{Number: 198, URL: "https://github.com/acme/app/pull/198", Title: "Search in one pass", Need: "merge"}},
		{Key: "alma:t1", Group: "review", Source: "alma", Kind: "reply", Title: "Compare the three hosts", At: ibxAgo(6 * time.Hour), Preview: "The second is the cheapest.", Open: api.InboxOpen{ThreadID: "t1"}},
	}
	return items, map[string]api.InboxDetail{
		"alma:op|":     {Key: "alma:op", You: "Rewrite the checkout in three weeks.", Says: "Cart, address and payment are done. Receipts and refunds are left."},
		"card:c3|":     {Key: "card:c3", You: "Move the queue to SQLite", Says: "The worker still opens the old file."},
		"alma:fix|":    {Key: "alma:fix", You: "The sidebar flickers when the window opens.", Says: "The sidebar no longer flickers. It was drawn once with no rows and again with them, so the first frame now waits for the list.\n\nChecked on both themes, and with 2,000 chats."},
		"card:c2|":     {Key: "card:c2", You: "Write the migration guide", Says: "The guide covers both databases, with the commands to go back."},
		"herdr:w1:p7|": {Key: "herdr:w1:p7", You: "Keep settings in one table.", Says: "Settings are in one table now, and the old file is read once on the way."},
		"alma:ready|":  {Key: "alma:ready", Says: "Search reads the list once."},
		"alma:t1|":     {Key: "alma:t1", Says: "The second is the cheapest."},
	}
}

func newIbxWorkRig(t *testing.T) *ibxRig { return newIbxRigOf(t, ibxWork) }

// looked is long enough on a row to have looked at it.
func (g *ibxRig) looked() { g.a.ibx.shownAt = time.Now().Add(-2 * time.Second) }

// calledBack waits until the server has had n writes, and the page the list
// that came back with the last.
func (g *ibxRig) calledBack(n int) {
	g.t.Helper()
	g.until("the server", func() bool { return len(g.sent()) == n })
	g.until("its answer", func() bool {
		g.mu.Lock()
		defer g.mu.Unlock()
		return g.a.ibx.rev == g.rev
	})
	g.settle()
}

// A card is accepted from the inbox, or sent back with what is missing.
func TestInboxCardAnswered(t *testing.T) {
	g := newIbxWorkRig(t)
	g.open()
	g.a.ibxPick("alma:fix")
	g.read()
	for _, want := range []string{"Boards › Release 1.2", "Sidebar flickers when the window opens", "Accept", "Send back: what's still missing?", "Keep in review", "#214", "Waits for review"} {
		if !g.tt.HasText(want) && !strings.Contains(strings.Join(g.tt.Texts(), "\n"), want) {
			t.Fatalf("no %q in %q", want, g.tt.Texts())
		}
	}
	if g.tt.HasText("Done") || g.tt.HasText("Don't answer") {
		t.Fatalf("a card offers two ways to be done: %q", g.tt.Texts())
	}
	g.key(ui.Key1)
	g.said()
	g.key(ui.KeyEnter)
	g.calledBack(1)
	g.said("card c1 done")
	g.sel("card:c2")
	g.read()
	if strings.Count(strings.Join(g.tt.Texts(), "\n"), "Release 1.2") < 1 || g.tt.HasText("Boards › Release 1.2") {
		t.Fatalf("the board said twice: %q", g.tt.Texts())
	}
	g.key(ui.Key2)
	g.tt.Type("no word on Windows")
	g.settle()
	if !g.tt.HasText("Send back") {
		t.Fatalf("the button doesn't say it goes back: %q", g.tt.Texts())
	}
	g.key(ui.KeyEnter)
	g.calledBack(2)
	g.said("card c1 done", "card c2 send no word on Windows")
	g.sel("herdr:w1:p7")
}

// Work looked at stays, quietly, and no longer counts; E puts it away, and
// Undo brings it back as it was.
func TestInboxWorkStays(t *testing.T) {
	g := newIbxWorkRig(t)
	g.open()
	g.a.ibxPick("herdr:w1:p7")
	g.read()
	g.looked()
	g.a.ibxPick("alma:t1")
	g.calledBack(1)
	g.said("read herdr:w1:p7 seen")
	if it := g.a.ibxItem("herdr:w1:p7"); it == nil || !it.Seen {
		t.Fatalf("a pull request went once looked at: %+v", it)
	}
	if n := ibxNews(ibxLists(g.a.ibx.data, nil, nowMs())[ibxSecReview]); n != 3 {
		t.Fatalf("%d new rows, want 3", n)
	}
	g.a.ibxPick("herdr:w1:p7")
	g.read()
	g.looked()
	g.a.ibxPick("alma:t1") // seen before: nothing to say
	g.settle()
	g.said("read herdr:w1:p7 seen")
	g.a.ibxPick("herdr:w1:p7")
	g.read()
	g.key(ui.KeyE)
	g.calledBack(2)
	g.said("read herdr:w1:p7 seen", "read herdr:w1:p7")
	if g.a.ibxItem("herdr:w1:p7") != nil || !g.tt.HasText("“Settings store” put away") {
		t.Fatalf("not put away: %q", g.tt.Texts())
	}
	g.tt.Key(ui.Cmd, ui.KeyZ)
	g.until("the undo", func() bool { it := g.a.ibxItem("herdr:w1:p7"); return it != nil && !it.Seen })
	g.settle()
	g.said("read herdr:w1:p7 seen", "read herdr:w1:p7", "read herdr:w1:p7 unread")
}

// U on a row looked at makes it new again.
func TestInboxSeenKeptUnread(t *testing.T) {
	g := newIbxWorkRig(t)
	g.open()
	g.a.ibxPick("alma:ready")
	g.read()
	g.key(ui.KeyU)
	g.calledBack(1)
	g.said("read alma:ready unread")
}

// Mark all read reads the replies, and only looks at the work.
func TestInboxReadAllKeepsWork(t *testing.T) {
	g := newIbxWorkRig(t)
	g.open()
	g.a.ibxReadAll(ibxSecReview)
	g.calledBack(2)
	calls := strings.Join(g.sent(), "; ")
	if !strings.Contains(calls, "read alma:fix,card:c2,herdr:w1:p7 seen") || !strings.Contains(calls, "read alma:t1") {
		t.Fatalf("sent %q", calls)
	}
	if n := ibxNews(ibxLists(g.a.ibx.data, nil, nowMs())[ibxSecReview]); n != 0 {
		t.Fatalf("%d still new", n)
	}
	g.a.ibx.data.Items = g.a.ibx.data.Items[2:]
	if n := g.a.ibxBadge(); n != 0 {
		t.Fatalf("badge %d with nothing new", n)
	}
}

// An operation and a run that stopped are answered as questions are.
func TestInboxLegionAndRun(t *testing.T) {
	i18n.SetLanguage("zh")
	t.Cleanup(func() { i18n.SetLanguage("en") })
	g := newIbxWorkRig(t)
	g.open()
	g.sel("alma:op")
	if !g.tt.HasText("追加预算") || !g.tt.HasText("到此为止") {
		t.Fatalf("the answers aren't in the user's language: %q", g.tt.Texts())
	}
	g.key(ui.Key1)
	g.key(ui.KeyEnter)
	g.calledBack(1)
	g.sel("card:c3")
	g.read()
	if n := strings.Count(strings.Join(g.tt.Texts(), "\n"), "Move the queue to SQLite"); n != 4 { // the row and the page, each its label and its words
		t.Fatalf("the card's name %d times: %q", n, g.tt.Texts())
	}
	if !g.tt.HasText("继续") || !g.tt.HasText("停止") || !g.tt.HasText("打开卡片") {
		t.Fatalf("the run's answers: %q", g.tt.Texts())
	}
	g.key(ui.Key2)
	g.key(ui.KeyEnter)
	g.calledBack(2)
	g.said("answer alma:op [{[1] }]", "answer card:c3 [{[2] }]")
}

// A card with no chat opens on its board.
func TestInboxOpensCard(t *testing.T) {
	g := newIbxWorkRig(t)
	g.open()
	g.a.ibxPick("card:c2")
	g.read()
	if !g.tt.HasText("Open card") {
		t.Fatalf("no way to the card: %q", g.tt.Texts())
	}
	g.a.ibxOpen(*g.a.ibxItem("card:c2"))
	st := g.a.bdSt()
	if g.a.cvRoute() != bdRoute || st.boardID != "b1" || st.wantCard != "c2" {
		t.Fatalf("route %q board %q card %q", g.a.cvRoute(), st.boardID, st.wantCard)
	}
}

// TestInboxWorkShots draws the inbox with work in it (ALMA_SHOT).
func TestInboxWorkShots(t *testing.T) {
	for _, lang := range []string{"en", "zh"} {
		for _, dark := range []bool{false, true} {
			i18n.SetLanguage(lang)
			t.Cleanup(func() { i18n.SetLanguage("en") })
			g := newIbxWorkRig(t)
			g.tt.SetScale(2)
			g.tt.SetDark(dark)
			shot := func(s string) {
				mode := "light"
				if dark {
					mode = "dark"
				}
				botIMShot(t, g.tt, "inbox-work-"+s+"-"+lang+"-"+mode+".png")
			}
			g.open()
			g.key(ui.Key1)
			shot("legion")
			for key, name := range map[string]string{"card:c3": "run", "alma:fix": "chat", "card:c2": "card", "herdr:w1:p7": "pr", "alma:ready": "seen"} {
				g.a.ibxPick(key)
				g.read()
				if name == "card" {
					g.key(ui.Key1)
				}
				shot(name)
			}
			g.a.ibx.ctx = &ibxCtx{key: "alma:fix", x: 150, y: 260}
			g.settle()
			shot("menu")
		}
	}
}
