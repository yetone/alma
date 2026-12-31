package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// G153: byPane() then cardWithBoard() for a chat a card started.
func TestG153BoardByPaneCard(t *testing.T) {
	file := filepath.Join(t.TempDir(), "boards.json")
	load := func(body string) ([]*jsonx.Object, []*jsonx.Object) {
		t.Helper()
		os.WriteFile(file, []byte(body), 0o644)
		boards, cards, ok := boardsIdleLoad(file)
		if !ok {
			t.Fatal("load deferred")
		}
		return boards, cards
	}
	panesOf := func(src string) func() (map[string]*jsonx.Object, bool) {
		return func() (map[string]*jsonx.Object, bool) {
			if src == "" {
				return nil, true // herdr offline
			}
			v, err := jsonx.Parse([]byte(src))
			if err != nil {
				t.Fatal(err)
			}
			return herdrPanesIdle(v.(*jsonx.Object))
		}
	}
	view := func(boards, cards []*jsonx.Object, id, panes string) string {
		t.Helper()
		o, ok := boardByPaneIdle(boards, cards, id, panesOf(panes))
		if !ok {
			return "defer"
		}
		return jsonx.MarshalString(o)
	}

	boards, cards := load(`{"boards":[{"id":"b0","name":"Other"},{"id":"b1","name":"Alma","parallel":0}],"cards":[
		{"id":"c1","boardId":"b1","title":"Old run","column":"review","chat":{"paneId":"w1:p1"},"startedAt":"2026-01-01T00:00:00.000Z"},
		{"id":"c2","boardId":"b1","column":"done","chat":{"paneId":"w1:p2"}},
		{"id":"c3","boardId":"b1","title":"T","column":"done","chat":{"paneId":"w1:p1","status":"old","workspace":"Alma"},"attachments":null,"startedAt":"2026-02-01T00:00:00.000Z","history":[{"at":"x"}],"needsYou":true},
		{"id":"c4","boardId":"b1","column":"review","chat":{"paneId":"w1:p3"},"attachments":[{"name":"a.png"}]}]}`)
	const board = `{"id":"b1","name":"Alma","parallel":0,"counts":{"todo":0,"doing":0,"review":2,"done":2,"needsYou":0}}`
	const panes = `{"panes":[
		{"pane_id":"w1:p1","agent":"claude","agent_status":"idle","turn_title":"","terminal_title_stripped":"Fix it"},
		{"pane_id":"w1:p2","agent":null,"agent_status":"idle","turn_title":"Shell"},
		{"pane_id":"w1:p3","agent":"codex","agent_status":"","turn_title":"Ship"}]}`
	for _, c := range []struct{ id, panes, want string }{
		// The latest started; needsYou and status keep their places.
		{"w1:p1", panes, `{"card":{"id":"c3","boardId":"b1","title":"T","column":"done","attachments":[],"startedAt":"2026-02-01T00:00:00.000Z","history":[{"at":"x"}],"needsYou":false,"chat":{"paneId":"w1:p1","status":"idle","workspace":"Alma","title":"Fix it"}},"board":` + board + `}`},
		// herdr offline: unknown, no title.
		{"w1:p1", "", `{"card":{"id":"c3","boardId":"b1","title":"T","column":"done","attachments":[],"startedAt":"2026-02-01T00:00:00.000Z","history":[{"at":"x"}],"needsYou":false,"chat":{"paneId":"w1:p1","status":"unknown","workspace":"Alma"}},"board":` + board + `}`},
		// No agent in the pane: gone, with its title.
		{"w1:p2", panes, `{"card":{"id":"c2","boardId":"b1","column":"done","attachments":[],"chat":{"paneId":"w1:p2","status":"gone","title":"Shell"},"needsYou":false},"board":` + board + `}`},
		// An agent with no status: unknown.
		{"w1:p3", panes, `{"card":{"id":"c4","boardId":"b1","column":"review","attachments":[{"name":"a.png"}],"chat":{"paneId":"w1:p3","status":"unknown","title":"Ship"},"needsYou":false},"board":` + board + `}`},
		// No pane: gone.
		{"w1:p3", `{"panes":[]}`, `{"card":{"id":"c4","boardId":"b1","column":"review","attachments":[{"name":"a.png"}],"chat":{"paneId":"w1:p3","status":"gone"},"needsYou":false},"board":` + board + `}`},
		// A snapshot with no panes: herdr as offline.
		{"w1:p3", `{"workspaces":[]}`, `{"card":{"id":"c4","boardId":"b1","column":"review","attachments":[{"name":"a.png"}],"chat":{"paneId":"w1:p3","status":"unknown"},"needsYou":false},"board":` + board + `}`},
		{"w1:p3", `{"panes":{}}`, "defer"},
		{"w1:p3", `{"panes":[{"pane_id":1}]}`, "defer"},
		{"w1:p9", panes, `{"card":null,"board":null}`},
	} {
		if got := view(boards, cards, c.id, c.panes); got != c.want {
			t.Errorf("%s %s:\n got %s\nwant %s", c.id, c.panes, got, c.want)
		}
	}
	// Started together: the first of them.
	boards, cards = load(`{"boards":[{"id":"b1","name":"Alma","parallel":0}],"cards":[
		{"id":"c1","boardId":"b1","column":"done","chat":{"paneId":"w1:p1"},"startedAt":"2026-01-01T00:00:00.000Z"},
		{"id":"c2","boardId":"b1","column":"done","chat":{"paneId":"w1:p1"},"startedAt":"2026-01-01T00:00:00.000Z"},
		{"id":"c3","boardId":"b1","column":"done","chat":{"paneId":"w1:p1"}}]}`)
	if got := view(boards, cards, "w1:p1", ""); !strings.HasPrefix(got, `{"card":{"id":"c1",`) {
		t.Fatal(got)
	}
	for name, body := range map[string]string{
		"startedAt not ISO":    `{"boards":[{"id":"b1","name":"A","parallel":0}],"cards":[{"id":"c1","boardId":"b1","column":"done","chat":{"paneId":"w1:p1"},"startedAt":"Jan 1"}]}`,
		"startedAt a number":   `{"boards":[{"id":"b1","name":"A","parallel":0}],"cards":[{"id":"c1","boardId":"b1","column":"done","chat":{"paneId":"w1:p1"},"startedAt":1}]}`,
		"an earlier same id":   `{"boards":[{"id":"b1","name":"A","parallel":0}],"cards":[{"id":"c1","boardId":"b1","column":"done"},{"id":"c1","boardId":"b1","column":"done","chat":{"paneId":"w1:p1"}}]}`,
		"an id findCard trims": `{"boards":[{"id":"b1","name":"A","parallel":0}],"cards":[{"id":" c1","boardId":"b1","column":"done","chat":{"paneId":"w1:p1"}}]}`,
		"a number id":          `{"boards":[{"id":"b1","name":"A","parallel":0}],"cards":[{"id":1,"boardId":"b1","column":"done","chat":{"paneId":"w1:p1"}}]}`,
	} {
		boards, cards = load(body)
		if got := view(boards, cards, "w1:p1", ""); got != "defer" {
			t.Errorf("%s: %s", name, got)
		}
	}
	// herdr's panes are Node's: defer.
	boards, cards = load(`{"boards":[{"id":"b1","name":"A","parallel":0}],"cards":[{"id":"c1","boardId":"b1","column":"done","chat":{"paneId":"w1:p1"}}]}`)
	if _, ok := boardByPaneIdle(boards, cards, "w1:p1", func() (map[string]*jsonx.Object, bool) { return nil, false }); ok {
		t.Fatal("answered without herdr")
	}
	if got := (&Server{}).boardByPaneViewOrDefer(boards, cards, "w1:p1"); got != "defer" {
		t.Fatal(got)
	}
}

func (s *Server) boardByPaneViewOrDefer(boards, cards []*jsonx.Object, id string) string {
	if o, ok := s.boardByPaneView(boards, cards, id); ok {
		return jsonx.MarshalString(o)
	}
	return "defer"
}

// board.ts cardView()/cardWithBoard()/panes() as ported.
func TestG153BoardByPaneNodeSource(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("..", "..", "..", "electron", "board", "board.ts"))
	if err != nil {
		t.Skip(err)
	}
	for _, want := range []string{
		"            .sort((a, b) => (b.startedAt ?? '').localeCompare(a.startedAt ?? ''))[0];",
		"        const card = this.findCard(id);\n        const panes = this.panes();\n        const board = this.boards.find(b => b.id === card.boardId)!;\n        return { card: this.cardView(card, panes), board: this.boardView(board, panes) };",
		"const c = this.cards.find(x => x.id === id.trim() && this.shown(x));",
		"        if (!host?.online()) return null;\n        const snap = host.snapshot() as { panes?: SnapPane[] } | null;\n        if (!snap?.panes) return null;\n        return new Map(snap.panes.map(p => [p.pane_id, p]));",
		"        const { chat, ...fields } = c;\n        const rest = { ...fields, attachments: c.attachments ?? [] };\n        if (!chat) return { ...rest, needsYou: c.column === 'doing' && c.execution?.status === 'waiting' };",
		"        const status = !panes ? 'unknown' : !pane ? 'gone' : pane.agent ? pane.agent_status || 'unknown' : 'gone';\n        const title = pane?.turn_title || pane?.terminal_title_stripped || undefined;",
		"            chat: { ...chat, status, ...(title ? { title } : {}) },\n            needsYou: status === 'blocked' && c.column === 'doing',",
	} {
		if !strings.Contains(string(src), want) {
			t.Errorf("board.ts lost %q", want)
		}
	}
}
