package herdr

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

func runLiveActivityCase(t *testing.T, c *jsonx.Object, dir string) any {
	if c.Has("state") {
		var turns map[string]string
		if o := objOf(c.Val("turns")); o != nil {
			turns = map[string]string{}
			for _, k := range o.Keys() {
				turns[k] = jsonx.ToString(o.Val(k))
			}
		}
		return ActivityState(c.Val("state"), turns, nil)
	}
	file := filepath.Join(dir, "data", "live-activity.json")
	if s, ok := c.Val("file").(string); ok {
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	clock := 1_000_000_000_000.0
	sent := []any{}
	var timers []psTimer
	tclock, seq := 0.0, 0
	o := LiveActivityOptions{
		File: file,
		Send: func(p *jsonx.Object) { sent = append(sent, p) },
		Now:  func() float64 { return clock },
		After: func(ms float64, f func()) func() {
			seq++
			stopped := new(bool)
			timers = append(timers, psTimer{due: tclock + ms, seq: seq, f: f, stopped: stopped})
			return func() { *stopped = true }
		},
	}
	a := NewLiveActivity(o)
	steps := []any{}
	for _, sv := range asList(c.Val("steps")) {
		st := objOf(sv)
		if n, ok := st.Val("now").(float64); ok {
			clock = n
			continue
		}
		sent = []any{}
		switch {
		case st.Has("register"):
			a.Register(objOf(st.Val("register")), st.Val("snap"))
		case st.Has("update"):
			a.Update(st.Val("update"))
		case st.Has("title"):
			tt := asList(st.Val("title"))
			a.SetTurnTitle(jsonx.ToString(tt[0]), jsonx.ToString(tt[1]))
		case st.Has("unregister"):
			tok, _ := st.Val("unregister").(string)
			a.Unregister(tok)
		case st.Has("advance"):
			target := tclock + st.Val("advance").(float64)
			for {
				sort.SliceStable(timers, func(i, j int) bool {
					if timers[i].due != timers[j].due {
						return timers[i].due < timers[j].due
					}
					return timers[i].seq < timers[j].seq
				})
				if len(timers) == 0 || timers[0].due > target {
					break
				}
				next := timers[0]
				timers = timers[1:]
				if *next.stopped {
					continue
				}
				tclock = next.due
				next.f()
			}
			tclock = target
		case st.Has("reload"):
			a = NewLiveActivity(o)
		default:
			t.Fatalf("unknown step %s", jsonx.MarshalString(sv))
		}
		var fileOut any
		if raw, err := os.ReadFile(file); err == nil {
			fileOut = string(raw)
		}
		a.mu.Lock()
		pending := a.pending != nil
		a.mu.Unlock()
		steps = append(steps, obj("sent", sent, "active", a.Active(), "pending", pending, "file", fileOut))
	}
	return steps
}

// TestLiveActivityGolden: live-activity.ts (activityState and
// HerdrLiveActivity) and its Go port draw the same content-state and push
// the same updates, for every case in testdata/liveactivity-cases.json
// (liveactivity.golden.test.ts writes the golden).
func TestLiveActivityGolden(t *testing.T) {
	raw, err := os.ReadFile("testdata/liveactivity-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := jsonx.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	cases := asList(ccGet(doc, "cases"))
	goldenRaw, err := os.ReadFile("testdata/liveactivity-golden.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	golden := strings.Split(strings.TrimSuffix(string(goldenRaw), "\n"), "\n")
	if len(golden) != len(cases) {
		t.Fatalf("golden has %d lines, cases %d", len(golden), len(cases))
	}
	root := t.TempDir()
	for i, cv := range cases {
		c := objOf(cv)
		dir := filepath.Join(root, "c"+jsonx.FormatNumber(float64(i)))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		got := jsonx.MarshalString(obj("name", c.Val("name"), "out", runLiveActivityCase(t, c, dir)))
		if got != golden[i] {
			t.Errorf("case %d %v:\n go: %s\n ts: %s", i, c.Val("name"), got, golden[i])
		}
	}
}

// TestLiveActivityMirrorsNode: the lines of live-activity.ts this port
// follows are still there (a change to them is a change to port).
func TestLiveActivityMirrorsNode(t *testing.T) {
	src := readNodeSource(t, "live-activity.ts")
	for _, want := range []string{
		"const LISTED = 3;",
		"const TITLE_MAX = 80;",
		"title: (turns?.get(p.pane_id) || p.turn_title || (tab ? tab.label || `Tab ${tab.number ?? ''}`.trim() : '')).slice(0, TITLE_MAX),",
		"workspace: snap.workspaces?.find(w => w.workspace_id === p.workspace_id)?.label || '',",
		"agent: agent ? agent.charAt(0).toUpperCase() + agent.slice(1) : '',",
		"const listed = [...blocked, ...working].slice(0, LISTED).map(row);",
		"const UPDATE_GAP_MS = 3_000;",
		"const LINGER_S = 15 * 60;",
		"if (panes) for (const id of this.turns.keys()) if (!panes.some(p => p.pane_id === id)) this.turns.delete(id);",
		"const urgent = state.blocked > this.lastBlocked;",
		"const wait = this.sentAt + UPDATE_GAP_MS - this.now();",
		"const aps: Record<string, unknown> = { timestamp, event: end ? 'end' : 'update', 'content-state': state };",
		"if (end) aps['dismissal-date'] = timestamp + LINGER_S;",
		"this.send({ ...token, payload: { aps }, priority: urgent || end ? 10 : 5 });",
		"if (token && this.token?.token !== token) return;",
	} {
		if !strings.Contains(src, want) {
			t.Errorf("live-activity.ts no longer has %q", want)
		}
	}
}
