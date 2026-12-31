package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/api"
)

type catDragRig struct {
	*testing.T
	a      *App
	tt     *ui.Tester
	posted chan func()

	mu           sync.Mutex
	bots         []api.BotProfile
	savedCats    []string
	catUpdates   []catBotUpdate
	orderPuts    [][]string
	settingsPuts [][]string
}

type catBotUpdate struct {
	id       string
	category string
}

func newCatDragRig(t *testing.T, bots []api.BotProfile, savedCats []string, view func(a *App, c *ui.Context)) *catDragRig {
	t.Helper()
	r := &catDragRig{
		T:         t,
		posted:    make(chan func(), 128),
		bots:      slices.Clone(bots),
		savedCats: slices.Clone(savedCats),
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.mu.Lock()
		defer r.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case req.Method == "PUT" && req.URL.Path == "/api/bots/order":
			var body struct {
				IDs []string `json:"ids"`
			}
			_ = json.NewDecoder(req.Body).Decode(&body)
			r.orderPuts = append(r.orderPuts, body.IDs)
			_, _ = w.Write([]byte(`{"success":true}`))
		case req.Method == "PUT" && strings.HasPrefix(req.URL.Path, "/api/bots/"):
			id := strings.TrimPrefix(req.URL.Path, "/api/bots/")
			var body map[string]any
			_ = json.NewDecoder(req.Body).Decode(&body)
			if raw, ok := body["category"]; ok {
				cat, _ := raw.(string)
				r.catUpdates = append(r.catUpdates, catBotUpdate{id: id, category: cat})
				for i := range r.bots {
					if r.bots[i].ID == id {
						r.bots[i].Category = cat
						_ = json.NewEncoder(w).Encode(r.bots[i])
						return
					}
				}
			}
			_, _ = w.Write([]byte(`{}`))
		case req.Method == "PUT" && req.URL.Path == "/api/settings":
			var body map[string]any
			_ = json.NewDecoder(req.Body).Decode(&body)
			if u, ok := body["ui"].(map[string]any); ok {
				if raw, ok := u[sbBotCategoriesUIKey].([]any); ok {
					next := make([]string, 0, len(raw))
					for _, item := range raw {
						if s, ok := item.(string); ok {
							next = append(next, s)
						}
					}
					r.savedCats = next
					r.settingsPuts = append(r.settingsPuts, slices.Clone(next))
				}
			}
			_, _ = w.Write([]byte(`{"success":true}`))
		case req.URL.Path == "/api/bots":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"bots":      r.bots,
				"proposals": []any{},
				"arranged":  true,
			})
		case req.URL.Path == "/api/rooms":
			_, _ = w.Write([]byte(`{"rooms":[]}`))
		case req.URL.Path == "/api/threads":
			_, _ = w.Write([]byte(`[]`))
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	t.Cleanup(srv.Close)

	a, _ := liveApp()
	a.easytierMode = true
	a.post = func(fn func()) { r.posted <- fn }
	a.client = api.NewClient(srv.URL)
	a.sidebarShown = true
	catsAny := make([]any, len(savedCats))
	for i, c := range savedCats {
		catsAny[i] = c
	}
	a.settingsTree = map[string]any{
		"ui": map[string]any{
			sbBotsUIKey:          map[string]any{"bots": true, "rooms": true},
			sbBotCategoriesUIKey: catsAny,
		},
	}
	r.a = a
	if view == nil {
		r.tt = ui.NewTester(a.View, 1100, 760)
	} else {
		r.tt = ui.NewTester(func(c *ui.Context) { view(a, c) }, 1100, 760)
	}
	r.frames(4)
	r.until("bots loaded", func() bool { return a.bots.loaded })
	return r
}

func (r *catDragRig) frames(n int) {
	for range n {
		r.tt.Advance(16 * time.Millisecond)
		r.tt.Frame()
	}
}

func (r *catDragRig) drain() {
	for {
		select {
		case fn := <-r.posted:
			fn()
			r.tt.Frame()
		default:
			return
		}
	}
}

func (r *catDragRig) until(what string, cond func() bool) {
	r.Helper()
	end := time.After(5 * time.Second)
	for {
		r.drain()
		if cond() {
			r.frames(6)
			return
		}
		select {
		case fn := <-r.posted:
			fn()
			r.tt.Frame()
		case <-time.After(10 * time.Millisecond):
			r.frames(1)
		case <-end:
			r.Fatalf("timed out: %s", what)
		}
	}
}

func (r *catDragRig) findInSidebar(text string) (ui.Rect, bool) {
	for _, at := range r.tt.FindAll(text) {
		if at.X < 300 {
			return at, true
		}
	}
	return ui.Rect{}, false
}

func (r *catDragRig) midSidebar(text string) (float32, float32) {
	r.Helper()
	at, ok := r.findInSidebar(text)
	if !ok {
		r.Fatalf("no sidebar %q: %v", text, r.tt.Texts())
	}
	return at.X + at.W/2, at.Y + at.H/2
}

func (r *catDragRig) dragTo(sx, sy, tx, ty float32, midCheck func()) {
	r.Helper()
	r.tt.Press(sx, sy)
	r.frames(1)
	r.tt.Move(sx, sy+6)
	r.frames(3)
	if midCheck != nil {
		midCheck()
	}
	for i := 1; i <= 8; i++ {
		nx := sx + (tx-sx)*float32(i)/8
		ny := sy + (ty-sy)*float32(i)/8
		r.tt.Move(nx, ny)
		r.frames(1)
	}
	r.frames(4)
	r.tt.Release(tx, ty)
	r.frames(6)
}

func (r *catDragRig) botCat(id string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, b := range r.bots {
		if b.ID == id {
			return b.Category
		}
	}
	return ""
}

func (r *catDragRig) orderPutCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.orderPuts)
}

func (r *catDragRig) lastSettingsCats() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.settingsPuts) == 0 {
		return nil
	}
	return slices.Clone(r.settingsPuts[len(r.settingsPuts)-1])
}

func TestPixSidebarDragBotBetweenCategories(t *testing.T) {
	bots := []api.BotProfile{
		{ID: "alma", Slug: "alma", Name: "Pix", Enabled: true, IsDefault: true},
		{ID: "b1", Slug: "b1", Name: "WorkBot", Category: "工作", Enabled: true},
		{ID: "b2", Slug: "b2", Name: "StudyBot", Category: "学习", Enabled: true},
		{ID: "b3", Slug: "b3", Name: "PlainBot", Category: "", Enabled: true},
	}
	r := newCatDragRig(t, bots, []string{"工作", "灵感", "学习"}, nil)

	// 1. Drag WorkBot onto "学习" header -> moves to "学习", no bogus order PUT.
	sx, sy := r.midSidebar("WorkBot")
	var destX, destY float32
	r.tt.Press(sx, sy)
	r.frames(1)
	r.tt.Move(sx, sy+6)
	r.frames(4)
	destX, destY = r.midSidebar("学习")
	for i := 1; i <= 8; i++ {
		r.tt.Move(sx+(destX-sx)*float32(i)/8, sy+6+(destY-(sy+6))*float32(i)/8)
		r.frames(1)
	}
	r.frames(3)
	r.tt.Release(destX, destY)
	r.frames(6)
	r.until("WorkBot moved to 学习", func() bool { return r.botCat("b1") == "学习" })
	if n := r.orderPutCount(); n != 0 {
		t.Fatalf("expected 0 /api/bots/order PUTs on cross-category move, got %d", n)
	}

	// 2. Drag PlainBot -> empty saved category "灵感" dynamically appears -> drop onto "灵感".
	sx, sy = r.midSidebar("PlainBot")
	r.tt.Press(sx, sy)
	r.frames(1)
	r.tt.Move(sx, sy+6)
	r.frames(4)
	destX, destY = r.midSidebar("灵感")
	for i := 1; i <= 8; i++ {
		r.tt.Move(sx+(destX-sx)*float32(i)/8, sy+6+(destY-(sy+6))*float32(i)/8)
		r.frames(1)
	}
	r.frames(3)
	r.tt.Release(destX, destY)
	r.frames(6)
	r.until("PlainBot moved to 灵感", func() bool { return r.botCat("b3") == "灵感" })

	// 3. Drag StudyBot -> empty "未分类" dynamically appears -> drop onto "未分类".
	sx, sy = r.midSidebar("StudyBot")
	r.tt.Press(sx, sy)
	r.frames(1)
	r.tt.Move(sx, sy+6)
	r.frames(4)
	destX, destY = r.midSidebar(botUncategorizedLabel)
	for i := 1; i <= 8; i++ {
		r.tt.Move(sx+(destX-sx)*float32(i)/8, sy+6+(destY-(sy+6))*float32(i)/8)
		r.frames(1)
	}
	r.frames(3)
	r.tt.Release(destX, destY)
	r.frames(6)
	r.until("StudyBot moved to 未分类", func() bool { return r.botCat("b2") == "" })

	// 4. Drag WorkBot directly onto PlainBot (in "灵感") -> moves to "灵感".
	sx, sy = r.midSidebar("WorkBot")
	r.tt.Press(sx, sy)
	r.frames(1)
	r.tt.Move(sx, sy+6)
	r.frames(4)
	destX, destY = r.midSidebar("PlainBot")
	for i := 1; i <= 8; i++ {
		r.tt.Move(sx+(destX-sx)*float32(i)/8, sy+6+(destY-(sy+6))*float32(i)/8)
		r.frames(1)
	}
	r.frames(3)
	r.tt.Release(destX, destY)
	r.frames(6)
	r.until("WorkBot moved onto PlainBot category 灵感", func() bool { return r.botCat("b1") == "灵感" })
	if n := r.orderPutCount(); n != 0 {
		t.Fatalf("expected 0 /api/bots/order PUTs on tile-to-tile cross-category move, got %d", n)
	}
}

func TestPixSidebarDragBotIntoCollapsedCategory(t *testing.T) {
	bots := []api.BotProfile{
		{ID: "alma", Slug: "alma", Name: "Pix", Enabled: true, IsDefault: true},
		{ID: "b1", Slug: "b1", Name: "WorkBot", Category: "工作", Enabled: true},
		{ID: "b2", Slug: "b2", Name: "StudyBot", Category: "学习", Enabled: true},
	}
	r := newCatDragRig(t, bots, []string{"工作", "学习"}, nil)
	r.a.bots.catCollapsed = map[string]bool{"学习": true}
	r.a.sbTouch()
	r.frames(4)

	sx, sy := r.midSidebar("WorkBot")
	tx, ty := r.midSidebar("学习")
	r.dragTo(sx, sy, tx, ty, nil)
	r.until("WorkBot moved to collapsed 学习", func() bool { return r.botCat("b1") == "学习" })
	if r.a.bots.catCollapsed["学习"] {
		t.Fatalf("expected collapsed target category 学习 to auto-expand on drop")
	}
}

func TestPixSidebarDragCategoryHeadersToReorder(t *testing.T) {
	bots := []api.BotProfile{
		{ID: "alma", Slug: "alma", Name: "Pix", Enabled: true, IsDefault: true},
		{ID: "b1", Slug: "b1", Name: "WorkBot", Category: "工作", Enabled: true},
		{ID: "b2", Slug: "b2", Name: "StudyBot", Category: "学习", Enabled: true},
		{ID: "b3", Slug: "b3", Name: "PlainBot", Category: "", Enabled: true},
	}
	r := newCatDragRig(t, bots, []string{"工作", "灵感", "学习"}, nil)

	sx, sy := r.midSidebar("学习")
	tx, ty := r.midSidebar("工作")
	r.dragTo(sx, sy, tx, ty, nil)
	r.until("category order saved", func() bool {
		return slices.Equal(r.lastSettingsCats(), []string{"学习", "工作", "灵感"})
	})
	if r.a.bots.catCollapsed != nil && r.a.bots.catCollapsed["学习"] {
		t.Fatalf("dragging 学习 header should not toggle collapse")
	}
	studyRect, ok1 := r.findInSidebar("学习")
	workRect, ok2 := r.findInSidebar("工作")
	uncatRect, ok3 := r.findInSidebar(botUncategorizedLabel)
	if !ok1 || !ok2 || !ok3 {
		t.Fatalf("expected all visible category headers after reorder, got ok=%v,%v,%v", ok1, ok2, ok3)
	}
	if !(studyRect.Y < workRect.Y && workRect.Y < uncatRect.Y) {
		t.Fatalf("unexpected header Y order: 学习=%.1f 工作=%.1f 未分类=%.1f", studyRect.Y, workRect.Y, uncatRect.Y)
	}
}

func TestPixSidebarDragUncategorizedBotWhenEmptyCategoryExists(t *testing.T) {
	bots := []api.BotProfile{
		{ID: "alma", Slug: "alma", Name: "Pix", Enabled: true, IsDefault: true},
		{ID: "b3", Slug: "b3", Name: "PlainBot", Category: "", Enabled: true},
	}
	r := newCatDragRig(t, bots, []string{"工作"}, nil)

	sx, sy := r.midSidebar("PlainBot")
	r.tt.Press(sx, sy)
	r.frames(1)
	r.tt.Move(sx, sy+6)
	r.frames(4)
	tx, ty := r.midSidebar("工作")
	for i := 1; i <= 8; i++ {
		r.tt.Move(sx+(tx-sx)*float32(i)/8, sy+6+(ty-(sy+6))*float32(i)/8)
		r.frames(1)
	}
	r.frames(3)
	r.tt.Release(tx, ty)
	r.frames(6)
	r.until("PlainBot moved into 工作", func() bool { return r.botCat("b3") == "工作" })
}

func TestPixSettingsDragCategoryRowsToReorder(t *testing.T) {
	bots := []api.BotProfile{
		{ID: "alma", Slug: "alma", Name: "Pix", Enabled: true, IsDefault: true},
		{ID: "b1", Slug: "b1", Name: "WorkBot", Category: "工作", Enabled: true},
	}
	r := newCatDragRig(t, bots, []string{"工作", "学习", "灵感"}, func(a *App, c *ui.Context) {
		p := a.palette(c)
		ui.Column(c).Fill().Padding(24).Children(func() {
			a.settingsBots(c, p)
		})
	})
	r.frames(4)

	findRow := func(label string) (float32, float32) {
		r.Helper()
		for _, at := range r.tt.FindAll(label) {
			if at.Y > 100 {
				return at.X + at.W/2, at.Y + at.H/2
			}
		}
		r.Fatalf("no settings category row %q: %v", label, r.tt.Texts())
		return 0, 0
	}
	sx, sy := findRow("灵感")
	tx, ty := findRow("工作")
	r.dragTo(sx, sy, tx, ty, nil)
	r.until("settings category order saved", func() bool {
		return slices.Equal(r.lastSettingsCats(), []string{"灵感", "工作", "学习"})
	})
}
