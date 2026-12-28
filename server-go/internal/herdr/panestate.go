package herdr

// What index.ts keeps of each pane beside herdr's snapshot: the machine a
// herdr-core pane is on (remoteAddress), the session file a local pi or omp
// holds open (heldPi, checkHeldPi) and the minute its chat was last active
// (lastActiveMinute).

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/yetone/alma/server-go/internal/herdrtranscript"
	"github.com/yetone/alma/server-go/internal/jsonx"
)

// CoreRemoteAddress is remoteAddress: the address of a herdr-core pane on
// another machine, "" for one on this machine or without herdr-core.
func CoreRemoteAddress(hasCore bool, paneID string) string {
	if !hasCore || !isCoreID(paneID) {
		return ""
	}
	address := fromCoreID(paneID)
	if MachineOf(address) == "" {
		return ""
	}
	return address
}

// HeldPiSession is the session file a pi or omp holds open.
type HeldPiSession struct{ ID, File string }

// HeldPi is heldPi and checkHeldPi: which session file each local pi and omp
// pane's agent holds open, looked at most every 10 s.
type HeldPi struct {
	// CallDirect is callDirect (pane.process_info).
	CallDirect    func(method string, params any, timeout time.Duration) (any, error)
	RemoteAddress func(paneID string) string
	Redecorate    func()
	// Lsof runs lsof with args and answers what it wrote ("" on failure).
	Lsof func(args ...string) string
	// GOOS is process.platform as Go names it; Home is os.homedir().
	GOOS  string
	Home  string
	Now   func() float64
	Spawn func(func())

	mu   sync.Mutex
	held map[string]HeldPiSession
	at   float64
	busy bool
}

// Get is heldPi.get.
func (h *HeldPi) Get(paneID string) (HeldPiSession, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	s, ok := h.held[paneID]
	return s, ok
}

// openFiles is openFilesOf: each process's open files.
func (h *HeldPi) openFiles(pids []float64) func(pid float64) []string {
	if h.GOOS == "linux" {
		out := map[float64][]string{}
		for _, pid := range pids {
			dir := "/proc/" + jsonx.FormatNumber(pid) + "/fd"
			ents, err := os.ReadDir(dir)
			if err != nil {
				continue
			}
			files := []string{}
			for _, e := range ents {
				if l, err := os.Readlink(filepath.Join(dir, e.Name())); err == nil {
					files = append(files, l)
				}
			}
			out[pid] = files
		}
		return func(pid float64) []string { return out[pid] }
	}
	list := make([]string, len(pids))
	for i, p := range pids {
		list[i] = jsonx.FormatNumber(p)
	}
	text := ""
	if h.Lsof != nil {
		text = h.Lsof("-nP", "-Fpn", "-p", strings.Join(list, ","))
	}
	return herdrtranscript.ParseLsofFiles(text).Files
}

// Check is checkHeldPi: looks again, unless it did in the last 10 s, and
// redecorates when a pane's held session changed.
func (h *HeldPi) Check(snapshot any) {
	h.mu.Lock()
	if h.GOOS == "windows" || h.busy || h.Now()-h.at < 10_000 {
		h.mu.Unlock()
		return
	}
	h.busy = true
	h.at = h.Now()
	h.mu.Unlock()
	run := func() {
		defer func() {
			h.mu.Lock()
			h.busy = false
			h.mu.Unlock()
		}()
		h.check(snapshot)
	}
	if h.Spawn != nil {
		h.Spawn(run)
	} else {
		go run()
	}
}

func (h *HeldPi) check(snapshot any) {
	type paneFg struct {
		id  string
		fg  []float64
		has bool
	}
	var order []paneFg
	for _, pv := range asAnyList(ccGet(snapshot, "panes")) {
		p := objOf(pv)
		if p == nil {
			continue
		}
		agent, _ := p.Val("agent").(string)
		id := jsonx.ToString(p.Val("pane_id"))
		if !herdrtranscript.IsPiAgent(agent) || (h.RemoteAddress != nil && h.RemoteAddress(id) != "") {
			continue
		}
		var info any
		if h.CallDirect != nil {
			if r, err := h.CallDirect("pane.process_info", obj("pane_id", p.Val("pane_id")), 2*time.Second); err == nil {
				info = r
			}
		}
		fg := []float64{}
		for _, f := range asAnyList(routeField(info, "process_info", "foreground_processes")) {
			n := jsonx.ToNumber(ccGet(f, "pid"))
			if !math.IsNaN(n) && !math.IsInf(n, 0) && n == math.Trunc(n) && n > 0 {
				fg = append(fg, n)
			}
		}
		if len(fg) == 0 {
			continue
		}
		// A Map keyed by pane: a pane listed again keeps its first place.
		dup := false
		for i := range order {
			if order[i].id == id {
				order[i].fg = fg
				dup = true
			}
		}
		if !dup {
			order = append(order, paneFg{id: id, fg: fg, has: true})
		}
	}
	all := []float64{}
	seenPid := map[float64]bool{}
	for _, o := range order {
		for _, pid := range o.fg {
			if !seenPid[pid] {
				seenPid[pid] = true
				all = append(all, pid)
			}
		}
	}
	open := func(float64) []string { return nil }
	if len(all) > 0 {
		open = h.openFiles(all)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.held == nil {
		h.held = map[string]HeldPiSession{}
	}
	changed := false
	seen := map[string]bool{}
	for _, o := range order {
		termID := o.id
		if isCoreID(o.id) {
			termID = fromCoreID(o.id)
		}
		var found *HeldPiSession
		for _, pid := range o.fg {
			if ext := herdrtranscript.ReadPiPidSession(pid, herdrtranscript.PiPidSessionOpts{Home: h.Home, TerminalID: termID}); ext != nil {
				found = &HeldPiSession{ID: ext.SessionID, File: ext.SessionFile}
				break
			}
		}
		if found == nil {
			files := []string{}
			for _, pid := range o.fg {
				files = append(files, open(pid)...)
			}
			if id, file, ok := herdrtranscript.HeldPiSession(files, h.Home); ok {
				found = &HeldPiSession{ID: id, File: file}
			}
		}
		if found == nil {
			continue
		}
		seen[o.id] = true
		if had, ok := h.held[o.id]; !ok || had.ID != found.ID {
			h.held[o.id] = *found
			changed = true
		}
	}
	for id := range h.held {
		if !seen[id] {
			delete(h.held, id)
			changed = true
		}
	}
	if changed && h.Redecorate != nil {
		h.mu.Unlock()
		h.Redecorate()
		h.mu.Lock()
	}
}

// LastActive is lastActiveMinute: the minute a pane's chat was last active,
// its last message where the file's own time doesn't tell, else its session
// file's last write, or its last use in this run before there is a file.
type LastActive struct {
	// Session is the pane's agent_session.value (nil for none);
	// TranscriptPath is transcriptFor's file (ok false for an error);
	// LastUsed is lastUsed.get (0 for none).
	Session        func(paneID string) any
	TranscriptPath func(paneID string) (string, bool)
	LastUsed       func(paneID string) float64
	// Said is when the last message in a pane's session file was written
	// (ok false: go by the file's own time). Claude Code touches the file
	// of every session left open once an hour, with nothing new in it.
	// Asked again only once the file changed. Nil: never.
	Said func(paneID string) (float64, bool)
	Now  func() float64

	mu      sync.Mutex
	written map[string]lastWrite
}

type lastWrite struct {
	at, checked float64
	key         any
	// The file at was read from, as it was then.
	file  string
	mtime float64
	size  int64
}

// Prune forgets the panes ids doesn't have (noteUse's writtenAt).
func (l *LastActive) Prune(ids map[string]bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for id := range l.written {
		if !ids[id] {
			delete(l.written, id)
		}
	}
}

// Minute is lastActiveMinute (ok false for undefined).
func (l *LastActive) Minute(paneID string) (float64, bool) {
	now := l.Now()
	var key any = ""
	if l.Session != nil {
		if v := l.Session(paneID); v != nil {
			key = v
		}
	}
	l.mu.Lock()
	w, ok := l.written[paneID]
	l.mu.Unlock()
	if !ok || !jsSame(w.key, key) || now-w.checked > 60_000 {
		next := lastWrite{checked: now, key: key}
		if l.TranscriptPath != nil {
			if file, ok := l.TranscriptPath(paneID); ok {
				if st, err := os.Stat(file); err == nil {
					next.file, next.mtime, next.size = file, mtimeMS(st), st.Size()
					if next.file == w.file && next.mtime == w.mtime && next.size == w.size {
						next.at = w.at
					} else {
						next.at = next.mtime
						if l.Said != nil {
							if at, ok := l.Said(paneID); ok {
								next.at = at
							}
						}
					}
				}
			}
		}
		w = next
		l.mu.Lock()
		if l.written == nil {
			l.written = map[string]lastWrite{}
		}
		l.written[paneID] = w
		l.mu.Unlock()
	}
	used := 0.0
	if l.LastUsed != nil {
		used = l.LastUsed(paneID)
	}
	// What the session file says is the chat's last word; opening or focusing a
	// chat moves no time (Discord: Cerk). Use only stands in while there
	// is no file yet.
	t := w.at
	if t <= 0 {
		t = used
	}
	if t > 0 {
		return math.Floor(t/60_000) * 60_000, true
	}
	return 0, false
}
