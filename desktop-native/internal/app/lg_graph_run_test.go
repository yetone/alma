package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// Use the on-wire graph shape, including a structured result and a large
// identifier which must not pass through a float on its way to Copy.
func lgGraphOpFixture(t *testing.T) api.LegionOpView {
	t.Helper()
	v := lgOpFixture(time.Now())
	v.Squad.Formation, v.Op.Phase = "graph", "battle"
	v.Op.Members[2].State = "done"
	v.Op.Conflicts = nil
	if err := json.Unmarshal([]byte(`{
		"nodes": [
			{"id":"ui","title":"Login form","unitId":"u2","callsign":"bolt","agent":"codex","model":"model-1","task":"Build the login form","deliverable":"Accessible form","state":"running","attempt":1,"ref":"alma:t10"},
			{"id":"api","title":"Login API","unitId":"u3","callsign":"cleo","agent":"claude","state":"approved","attempt":1,"ref":"alma:t11","result":{"artifact":9007199254740993}},
			{"id":"qa","title":"Integration tests","unitId":"u4","callsign":"dune","agent":"alma","task":"Test the sign-in flow","state":"blocked","attempt":0}
		],
		"edges": [{"from":"ui","to":"qa"},{"from":"api","to":"qa"}]
	}`), &v.Op.Graph); err != nil {
		t.Fatal(err)
	}
	return v
}

// The service emits the same report title twice. The first entry records
// the submission attempt, the second its approval. Neither changes on rework.
func TestLegionGraphFeed(t *testing.T) {
	v := lgGraphOpFixture(t)
	v.Op.Graph.Nodes[0].Attempt = 2
	if err := json.Unmarshal([]byte(`[
		{"kind":"plan","data":{"rounds":2,"conflicts":0}},
		{"kind":"report","text":"Login form","data":{"node":"ui","attempt":1}},
		{"kind":"report","text":"Login form","data":{"node":"ui","approved":true}},
		{"kind":"report","text":"Tests passed"}
	]`), &v.Op.Feed); err != nil {
		t.Fatal(err)
	}
	legacy := lgOpFixture(time.Now())
	for _, tc := range []struct{ lang, plan, submitted, approved, rounds string }{
		{"en", "Graph · Nodes 3 · Dependencies 2", "Submitted · Login form · Attempt 1", "Approved · Login form", "drew up 2 rounds"},
		{"zh", "有向图 · 3 个节点 · 2 条依赖", "已提交 · Login form · 第 1 次执行", "已通过 · Login form", "拟定了 2 个回合"},
	} {
		t.Run(tc.lang, func(t *testing.T) {
			fxWithLang(t, tc.lang)
			for i, want := range []string{tc.plan, tc.submitted, tc.approved, "Tests passed"} {
				if got := lgFeedText(&v, v.Op.Feed[i]); got != want {
					t.Errorf("event %d: got %q, want %q", i, got, want)
				}
			}
			if lgFeedText(&legacy, v.Op.Feed[0]) != tc.rounds || lgFeedText(&legacy, v.Op.Feed[1]) != "Login form" {
				t.Error("a built-in formation used graph labels")
			}
		})
	}
}

// Exercise the same view cache for a member's chat and for the Legion page.
// A successful action must repaint both without waiting for a socket event.
func TestLegionGraphRunActions(t *testing.T) {
	fxWithLang(t, "en")
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "ui-prefs.json"))
	fs := &lgOpServer{view: lgGraphOpFixture(t), bodies: map[string]map[string]any{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		action, graph := strings.CutPrefix(req.URL.Path, "/api/legion/graph/")
		if !graph {
			fs.ServeHTTP(w, req)
			return
		}
		fs.mu.Lock()
		defer fs.mu.Unlock()
		var b map[string]any
		err := json.NewDecoder(req.Body).Decode(&b)
		nodes := fs.view.Op.Graph.Nodes
		if err != nil || req.Method != http.MethodPost || b["op"] != "op1" || b["node"] != "ui" || b["view"] != true || b["attempt"] != float64(nodes[0].Attempt) {
			t.Errorf("unexpected %s %s: %v (%v)", req.Method, action, b, err)
			http.Error(w, "bad action", http.StatusBadRequest)
			return
		}
		fs.bodies[action] = b
		n := &nodes[0]
		dev, qa := &fs.view.Op.Members[1], &fs.view.Op.Members[3]
		switch action {
		case "submit":
			n.Result, _ = json.Marshal(b["result"])
			n.State, dev.State = "review", "done"
		case "approve":
			n.State = "approved"
			nodes[2].State, nodes[2].Attempt, nodes[2].Ref = "running", 1, "alma:t12"
			qa.Ref, qa.N, qa.State = nodes[2].Ref, 4, "working"
		case "rework":
			n.State, n.Attempt, n.LastResult, n.Result = "running", 2, n.Result, nil
			n.Ref, dev.Ref, dev.State = "alma:t13", "alma:t13", "working"
			n.Why, _ = b["why"].(string)
			nodes[2].State, nodes[2].Ref = "blocked", ""
			qa.Ref, qa.N, qa.State = "", 0, "pending"
		default:
			t.Errorf("unknown graph action %q", action)
			http.NotFound(w, req)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(fs.view)
	}))
	defer srv.Close()
	a := New()
	defer a.cancel()
	posted := make(chan func(), 64)
	a.post = func(fn func()) { posted <- fn }
	a.client, a.current = api.NewClient(srv.URL), "t9"
	p := theme.Light()
	tt := ui.NewTester(func(c *ui.Context) {
		c.SetTheme(p.UI())
		ui.Column(c).Width(720).Height(1000).Background(p.Background).Children(func() {
			a.lgSquadBar(c, p, "alma:t9", 0)
			a.lgDockTab(c, p)
		})
	}, 720, 1000)
	tt.SetScale(2)
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatalf("%v\n%s", err, strings.Join(tt.Texts(), "\n"))
		}
		// A switch builds both nodes until the old one has folded shut.
		tt.Frame()
		tt.Advance(foldWatch)
		tt.Frame()
	}
	has := func(label string) bool { _, ok := tt.Find(label); return ok }
	want := func(labels ...string) {
		t.Helper()
		for _, label := range labels {
			if !tt.HasText(label) {
				t.Fatalf("missing %q in\n%s", label, strings.Join(tt.Texts(), "\n"))
			}
		}
	}
	wait := func(label string) {
		t.Helper()
		lgRunUntil(t, tt, posted, label, func() bool { return has(label) })
	}
	body := func(action string) map[string]any {
		fs.mu.Lock()
		defer fs.mu.Unlock()
		return fs.bodies[action]
	}
	wait("1/3 approved")
	if has("Debrief") || has("Round 1") {
		t.Fatalf("incomplete graph shows a legacy action: %v", tt.Texts())
	}
	want("Waiting on inputs", "Login API", "Integration tests")
	// The page also has this operation cached.
	st := a.lgb()
	st.ops["op:op1"] = &lgOpEntry{view: st.ops["ref:alma:t9"].view, at: time.Now()}

	click("Login form")
	want("Build the login form", "Accessible form", "Open chat", "Submit result")
	click("Submit result")
	click("Submit")
	if body("submit") != nil {
		t.Fatal("submitted without a result")
	}
	click("Describe what you delivered…")
	tt.Type("Form and keyboard navigation")
	tt.Frame()
	click("Submit")
	wait("Needs review")
	want("Needs attention · 1", "Form and keyboard navigation")
	if b := body("submit"); b["result"] != "Form and keyboard navigation" || b["why"] != nil {
		t.Fatalf("submit body: %v", b)
	}
	if node := st.ops["op:op1"].view.Op.Graph.Nodes[0]; node.State != "review" {
		t.Fatal("the page still shows the old state", node.State)
	}
	artThumbShot(t, tt, "legion-graph-review")

	click("Integration tests")
	want("Dependencies", "9007199254740993")
	if has("Approve") || has("Submit result") || has("Form and keyboard navigation") {
		t.Fatalf("a blocked node exposed an action or unapproved input: %v", tt.Texts())
	}
	click("Copy")
	if !strings.Contains(tt.Clipboard(), "9007199254740993") {
		t.Fatalf("copied result %q", tt.Clipboard())
	}
	click("Needs attention · 1")
	want("Approve", "Form and keyboard navigation")
	click("Approve")
	wait("2/3 approved")
	click("Integration tests")
	want("Form and keyboard navigation", "9007199254740993", "Submit result")
	artThumbShot(t, tt, "legion-graph-join")

	// Jump directly from the test to the source of a regression.
	links := tt.FindAll("Login form")
	link := links[len(links)-1]
	tt.ClickAt(link.X+link.W/2, link.Y+link.H/2)
	tt.Frame()
	wait("Build the login form")
	click("Rework")
	want("What needs to change?", "Rework also resets")
	click("What needs to change?")
	tt.Type("Test password expiry")
	tt.Frame()
	click("Rework")
	wait("1/3 approved")
	if b := body("rework"); b["why"] != "Test password expiry" || b["result"] != nil {
		t.Fatalf("rework body: %v", b)
	}
	want("Attempt 2", "Test password expiry", "Previous result", "Waiting on inputs")
	artThumbShot(t, tt, "legion-graph-rework")
	click("Integration tests")
	if has("Form and keyboard navigation") {
		t.Fatal("superseded result still exposed as a current input")
	}

	// The member failed elsewhere. An explicit reload and an event use
	// the same endpoint and neither can start another member.
	fs.mu.Lock()
	fs.view.Op.Graph.Nodes[0].State, fs.view.Op.Graph.Nodes[0].Why = "failed", "No credentials"
	fs.mu.Unlock()
	click("Refresh")
	wait("Failed")
	click("Needs attention · 1")
	want("No credentials", "Rework")
	if has("Submit result") || has("Approve") {
		t.Fatal("failed node offered an invalid action")
	}
	fs.mu.Lock()
	for i := range fs.view.Op.Graph.Nodes {
		n := &fs.view.Op.Graph.Nodes[i]
		n.State, n.Why, n.Result = "approved", "", json.RawMessage(`"All checks passed"`)
	}
	fs.mu.Unlock()
	a.lgOnEvent(api.Event{Type: "legion_changed"})
	wait("3/3 approved")
	want("Debrief", "All checks passed")
	if has("Needs attention · 1") {
		t.Fatal("approved work still asks for attention")
	}
}

func TestLegionGraphRunActionGates(t *testing.T) {
	v := lgGraphOpFixture(t)
	op := &v.Op
	n := &op.Graph.Nodes[0]
	if !lgGraphCanOrder(op, "ada") || !lgGraphCanOrder(op, "bolt") || lgGraphCanOrder(op, "dune") || lgGraphCanDebrief(op) {
		t.Fatal("orders and debrief do not respect graph state")
	}
	if !lgGraphCanAct(op, n, "submit") || lgGraphCanAct(op, n, "approve") || !lgGraphCanAct(op, n, "rework") {
		t.Fatal("the running node must accept work or rework only")
	}
	op.Paused = true
	if !lgGraphCanAct(op, n, "submit") || lgGraphCanAct(op, n, "rework") || lgGraphCanOrder(op, "bolt") {
		t.Fatal("a soft pause only permits finishing the current step")
	}
	op.PausedWhy = "stop"
	if lgGraphCanAct(op, n, "submit") {
		t.Fatal("stopped operation accepted a submission")
	}
	op.Paused, op.Phase = false, "briefing"
	if lgGraphCanAct(op, n, "submit") || lgGraphCanOrder(op, "ada") {
		t.Fatal("submission before confirmation")
	}
	op.Phase = "battle"
	for i := range op.Graph.Nodes {
		op.Graph.Nodes[i].State = "approved"
	}
	if !lgGraphCanDebrief(op) {
		t.Fatal("approved graph cannot finish")
	}
	op.State = "won"
	if lgGraphCanAct(op, n, "rework") || lgGraphCanDebrief(op) || lgGraphCanOrder(op, "ada") {
		t.Fatal("history must be read-only")
	}
	op.Graph = nil
	if !lgGraphCanDebrief(op) || !lgGraphCanOrder(op, "dune") {
		t.Fatal("legacy formations gained graph restrictions")
	}
}

// The next row rides the detail open. With reduced motion it moves at once.
func TestLegionGraphRunFold(t *testing.T) {
	fxWithLang(t, "en")
	a := New()
	defer a.cancel()
	v := lgGraphOpFixture(t)
	u := a.lgb().opUI(v.Op.ID)
	p := theme.Light()
	tt := ui.NewTester(func(c *ui.Context) {
		c.SetTheme(p.UI())
		a.lgGraphRun(c, p, &v, u)
	}, 600, 800)
	tt.SetRendering(false)
	tt.Frame()
	tt.Advance(time.Second)
	f := foldFrames{t, tt}
	const below = "Waiting on inputs"
	shut := f.y(below)
	u.graph.open = "ui"
	tt.Frame()
	tt.Advance(100 * time.Millisecond)
	mid := f.y(below)
	tt.Advance(foldWatch)
	open := f.y(below)
	if shut < 0 || !(shut < mid && mid < open) {
		t.Fatalf("row under the detail moved from %.1f through %.1f to %.1f", shut, mid, open)
	}
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	u.graph.open = ""
	tt.Frame()
	if y := f.y(below); y != shut || tt.HasText("Submit result") {
		t.Fatalf("reduced motion left the detail open at %.1f, want %.1f", y, shut)
	}
}

// A rework from another client can move straight to a fresh running attempt
// between two polls. Never offer the old draft as that attempt's result.
func TestLegionGraphRunNewAttempt(t *testing.T) {
	fxWithLang(t, "en")
	a := New()
	defer a.cancel()
	v := lgGraphOpFixture(t)
	st := a.lgb()
	u := st.opUI(v.Op.ID)
	u.graph.open = "ui"
	u.graph.drafts = map[string]*lgGraphRunDraft{
		"ui": {action: "submit", attempt: 1, state: "running", text: "Superseded result"},
	}
	p := theme.Light()
	tt := ui.NewTester(func(c *ui.Context) {
		c.SetTheme(p.UI())
		a.lgGraphRun(c, p, &v, u)
	}, 600, 750)
	tt.Frame()
	if _, ok := tt.Find("Describe what you delivered…"); !ok || u.graph.drafts["ui"] == nil || u.graph.drafts["ui"].text != "Superseded result" {
		t.Fatal("the pending result was lost", tt.Texts())
	}
	v = lgGraphOpFixture(t)
	v.Op.Graph.Nodes[0].Attempt = 2
	tt.Frame()
	if _, ok := tt.Find("Describe what you delivered…"); ok || u.graph.drafts["ui"] != nil || !tt.HasText("Submit result") {
		t.Fatal("the draft survived a new attempt", tt.Texts())
	}
	page := &lgOpEntry{view: &v, seq: 7, fetching: true}
	chat := &lgOpEntry{view: &v, seq: 3}
	other := &lgOpEntry{seq: 1, fetching: true}
	st.ops["op:op1"], st.ops["ref:alma:t9"], st.ops["op:other"] = page, chat, other
	st.lgRefreshGraph("op1", false)
	if page.seq != 8 || !page.stale || chat.seq != 3 || chat.stale || other.seq != 1 || other.stale {
		t.Fatal("a successful action must invalidate only its outstanding polls")
	}
	page.fetching = false
	st.lgRefreshGraph("op1", true)
	if !chat.stale || other.stale {
		t.Fatal("refresh did not reach all views of the same operation")
	}
}

func TestLegionGraphRunNarrow(t *testing.T) {
	for _, lang := range []string{"en", "zh", "zh-TW", "ja", "ru", "ko", "vi", "tr"} {
		t.Run(lang, func(t *testing.T) {
			fxWithLang(t, lang)
			a := New()
			defer a.cancel()
			a.client = api.NewClient("")
			v := lgGraphOpFixture(t)
			a.lgb().ops["ref:alma:t10"] = &lgOpEntry{view: &v, at: time.Now()}
			n := &v.Op.Graph.Nodes[0]
			n.Title = strings.Repeat("Login form ", 10)
			n.Task = strings.Repeat("Build the login form. ", 120)
			n.State, n.Result = "review", json.RawMessage(`"Use tab to move between fields."`)
			u := a.lgb().opUI(v.Op.ID)
			u.graph.open = n.ID
			p := theme.Light()
			if lang == "zh" || lang == "ko" {
				p = theme.Dark()
			}
			tt := ui.NewTester(func(c *ui.Context) {
				c.SetTheme(p.UI())
				ui.Column(c).Width(360).Height(960).Padding(12, 14).Background(p.Background).Children(func() {
					a.lgSquadBar(c, p, "alma:t10", 0)
					a.lgBattle(c, p, &v)
				})
			}, 360, 960)
			tt.SetDark(p.Dark)
			tt.SetScale(2)
			for range 3 {
				tt.Advance(200 * time.Millisecond)
				tt.Frame()
			}
			artThumbShot(t, tt, "legion-graph-narrow-"+lang)
			open, ok1 := tt.Find(i18n.T("legion.bar.open", "Open the battle"))
			wait, ok2 := tt.Find(i18n.T("legion.graphLive.attention", "Needs attention · {{n}}", "n", "1"))
			if !ok1 || !ok2 || open.X+open.W > wait.X || open.W < 60 || wait.X+wait.W > 346 {
				t.Errorf("squad bar overlaps its action: %+v, %+v", open, wait)
			}
			for _, label := range []string{
				i18n.T("legion.graphLive.approve", "Approve"), i18n.T("legion.tl.rework", "Rework"),
				i18n.T("legion.graphLive.blocked", "Waiting on inputs"), i18n.T("legion.m.open", "Open chat"),
			} {
				r, ok := tt.Find(label)
				if !ok || r.X < 14 || r.X+r.W > 346 || r.Y+r.H > 850 {
					t.Errorf("unreachable %q button or status at %+v", label, r)
				}
			}
			// The same graph is used for the briefing and for the read-only
			// operation record. Neither can change or approve the result.
			v.Op.Phase = "briefing"
			tt.Frame()
			tt.Frame()
			_, approval := tt.Find(i18n.T("legion.graphLive.approve", "Approve"))
			if goBtn, ok := tt.Find(i18n.T("legion.brief.go", "Go")); !ok || goBtn.X+goBtn.W > 346 || approval {
				t.Errorf("briefing did not gate work behind confirmation: %+v", goBtn)
			}
			u.graph.open = ""
			v = lgGraphOpFixture(t)
			for i := range v.Op.Graph.Nodes {
				v.Op.Graph.Nodes[i].State = "approved"
			}
			tt.Frame()
			tt.Frame()
			if deb, ok := tt.Find(i18n.T("legion.op.debrief", "Debrief")); !ok || deb.X+deb.W > 346 {
				t.Errorf("unreachable Debrief after final approval: %+v", deb)
			}
			v.Op.State, u.graph.open = "won", "api"
			tt.Frame()
			tt.Frame()
			// Only the timeline legend still says "Rework".
			if !tt.HasText("9007199254740993") || len(tt.FindAll(i18n.T("legion.tl.rework", "Rework"))) != 1 {
				t.Errorf("expected a read-only result in the operation record: %v", tt.Texts())
			}
		})
	}
}
