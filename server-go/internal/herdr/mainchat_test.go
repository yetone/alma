package herdr

import (
	"fmt"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// leadHC is a core that keeps the labels written on its terminals.
type leadHC struct{ *machinesHC }

func (h *leadHC) Call(method string, params any, timeout time.Duration) (any, error) {
	r, err := h.machinesHC.Call(method, params, timeout)
	if method == "terminal.label" {
		h.ccallHC.mu.Lock()
		defer h.ccallHC.mu.Unlock()
		p := paramMap(params)
		t := h.find(p["terminal"])
		labels := objOf(t.Val("labels")).Clone()
		for _, k := range objOf(p["labels"]).Keys() {
			labels.Set(k, objOf(p["labels"]).Val(k))
		}
		t.Set("labels", labels)
	}
	return r, err
}

func (h *leadHC) labelled() []string {
	h.ccallHC.mu.Lock()
	defer h.ccallHC.mu.Unlock()
	var out []string
	for _, c := range h.calls {
		if l := asList(c); ccStr(l[0]) == "label" {
			out = append(out, ccStr(l[2])+" "+jsonx.MarshalString(l[3]))
		}
	}
	slices.Sort(out)
	return out
}

func newLeadSource(t *testing.T, terminals ...any) (*leadHC, *CoreSource, *atomic.Int64) {
	t.Helper()
	mh, _ := newMachinesSource(t, t.TempDir())
	h := &leadHC{mh}
	h.terminals = terminals
	at := new(atomic.Int64)
	at.Store(1_000_000)
	src := NewCoreSource(h, CoreSourceOptions{
		Home:             t.TempDir(),
		AppRunning:       func() bool { return true },
		ClaudeConfigDirs: func() []string { return nil },
		Processes:        func() (*Processes, error) { return nil, fmt.Errorf("none") },
		Now:              func() float64 { return float64(at.Load()) },
		MirrorDir:        t.TempDir(),
		MachineExec: func(string, string, int) (MachineResult, error) {
			return MachineResult{}, fmt.Errorf("away")
		},
	})
	return h, src, at
}

func parentsOf(t *testing.T, src *CoreSource) map[string]string {
	t.Helper()
	snap, err := src.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, v := range asAnyList(snap.Val("panes")) {
		if p, ok := objOf(v).Val("parent_pane_id").(string); ok {
			out[objOf(v).Val("pane_id").(string)] = p
		}
	}
	return out
}

func wantParents(t *testing.T, src *CoreSource, want map[string]string) {
	t.Helper()
	eventually(t, func() string {
		if got := parentsOf(t, src); fmt.Sprint(got) != fmt.Sprint(want) {
			return fmt.Sprintf("parents = %v, want %v", got, want)
		}
		return ""
	})
}

// eventually waits for wrong to have nothing to say: MainChats and the
// labels are asked for and written beside the snapshot.
func eventually(t *testing.T, wrong func() string) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		say := wrong()
		if say == "" {
			return
		}
		if time.Now().After(end) {
			t.Fatal(say)
		}
	}
}

// wantNoLabels fails when a label was so much as set out to be written.
func wantNoLabels(t *testing.T, src *CoreSource) {
	t.Helper()
	src.mains.mu.Lock()
	defer src.mains.mu.Unlock()
	if len(src.mains.wrote) > 0 {
		t.Fatalf("labels written: %v", src.mains.wrote)
	}
}

// A swarm's workers started before Herdr Core was told whose they are: only
// the Alma of their own computer knows. A computer that has those terminals
// among its own, through hc, listed them flat beside their coordinator.
func TestWorkersNestOnAComputerThatViewsTheirs(t *testing.T) {
	term := func(address string) *jsonx.Object { return farTerm(address, "claude") }
	owner, own, at := newLeadSource(t, term("t1"), term("t2"), term("t3"), term("t4"))
	own.MainChats = func() map[string]string {
		return map[string]string{"hc:t2": "hc:t1", "hc:t3": "hc:t1", "w1:p2": "w1:p1", "hc:t9": "hc:t1"}
	}
	wantParents(t, own, map[string]string{"hc:t2": "hc:t1", "hc:t3": "hc:t1"})
	want := []string{`t2 {"alma.lead":"t1"}`, `t3 {"alma.lead":"t1"}`}
	labelled := func() string {
		if got := owner.labelled(); !slices.Equal(got, want) {
			return fmt.Sprintf("labels written = %q, want each once: %q", got, want)
		}
		return ""
	}
	eventually(t, labelled)
	at.Add(leadLabelRetryMS + 1) // hc has them: nothing to write again
	wantParents(t, own, map[string]string{"hc:t2": "hc:t1", "hc:t3": "hc:t1"})
	wantNoLabels(t, own)
	if say := labelled(); say != "" {
		t.Fatal(say)
	}

	// The other computer has them as box/t1…, beside its own t1.
	far := []any{term("t1"), term("t2")}
	for _, v := range owner.terminals {
		x := objOf(jsonx.DeepClone(v))
		x.Set("address", "box/"+ccStr(x.Val("address")))
		far = append(far, x)
	}
	_, view, _ := newLeadSource(t, far...)
	view.MainChats = func() map[string]string { return nil }
	wantParents(t, view, map[string]string{"hc:box/t2": "hc:box/t1", "hc:box/t3": "hc:box/t1"})
	wantNoLabels(t, view)
}

// A lead here with a thread on another computer: the list here has both.
func TestThreadOnAnotherComputerNestsHere(t *testing.T) {
	_, src, _ := newLeadSource(t, farTerm("t1", "claude"), farTerm("box/t1", "claude"), farTerm("box/t5", "codex"))
	src.MainChats = func() map[string]string { return map[string]string{"hc:box/t5": "hc:t1"} }
	wantParents(t, src, map[string]string{"hc:box/t5": "hc:t1"})
	// Its label would name box's own t1.
	wantNoLabels(t, src)
}

func TestMainChatsKeepWhatHcSays(t *testing.T) {
	kid := farTerm("t2", "claude")
	kid.Set("parent", "t1")
	stray := farTerm("t3", "claude")
	stray.Set("parent", "t1")
	self := farTerm("t4", "claude")
	objOf(self.Val("labels")).Set(LeadLabel, "t4")
	gone := farTerm("t5", "claude")
	objOf(gone.Val("labels")).Set(LeadLabel, "t77")
	_, src, _ := newLeadSource(t, farTerm("t1", "claude"), kid, stray, self, gone)
	// t3's lead is no longer running.
	src.MainChats = func() map[string]string { return map[string]string{"hc:t2": "hc:t1", "hc:t3": "hc:t66"} }
	wantParents(t, src, map[string]string{"hc:t2": "hc:t1", "hc:t3": "hc:t1"})
	wantNoLabels(t, src) // hc had the parents
}

// Services at work under their locks hold no snapshot back.
func TestSnapshotDoesNotWaitForMainChats(t *testing.T) {
	_, src, at := newLeadSource(t, farTerm("t1", "claude"), farTerm("t2", "claude"))
	hold := make(chan struct{})
	var asked atomic.Int32
	src.MainChats = func() map[string]string {
		asked.Add(1)
		<-hold
		return map[string]string{"hc:t2": "hc:t1"}
	}
	for range 3 {
		if got := parentsOf(t, src); len(got) != 0 {
			t.Fatalf("parents = %v before MainChats answered", got)
		}
		at.Add(mainChatsMS + 1)
	}
	if n := asked.Load(); n != 1 {
		t.Fatalf("asked %d times while the first was still out", n)
	}
	close(hold)
	wantParents(t, src, map[string]string{"hc:t2": "hc:t1"})
}
