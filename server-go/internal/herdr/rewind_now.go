package herdr

// POST /api/herdr/rewind (index.ts rewind, rewindNow and the route): a
// chat taken back to before one of the user's messages, its conversation,
// its code or both. The conversation goes on in a new session cut before
// the message; the message comes back for the composer. agy rewinds its
// own conversation through its /rewind list.

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/yetone/alma/server-go/internal/herdrtranscript"
	"github.com/yetone/alma/server-go/internal/httpx"
	"github.com/yetone/alma/server-go/internal/jsonx"
)

// rewindRun is a rewind under way: done closes when it is over.
type rewindRun struct {
	done chan struct{}
	out  *jsonx.Object
	err  error
}

// Rewind is rewind: one rewind per pane at a time, a second caller
// getting the first one's answer.
func (r *Runtime) Rewind(pane, message, mode string) (*jsonx.Object, error) {
	r.holdMu.Lock()
	if run := r.rewinding[pane]; run != nil {
		r.holdMu.Unlock()
		<-run.done
		return run.out, run.err
	}
	run := &rewindRun{done: make(chan struct{})}
	if r.rewinding == nil {
		r.rewinding = map[string]*rewindRun{}
	}
	r.rewinding[pane] = run
	r.holdMu.Unlock()
	run.out, run.err = r.rewindNow(pane, message, mode)
	r.holdMu.Lock()
	delete(r.rewinding, pane)
	r.holdMu.Unlock()
	if !errors.Is(run.err, errRewindDefer) {
		r.setRestarting(pane, false)
		r.Hub.Kick()
	}
	close(run.done)
	return run.out, run.err
}

// rewindStatus is paneStatus: the pane's agent_status ("unknown" for
// none), "" with no such pane.
func (r *Runtime) rewindStatus(pane string) string {
	p := r.PaneSession(pane)
	if p == nil {
		return ""
	}
	if s := p.Val("agent_status"); jsonx.Truthy(s) {
		return jsonx.ToString(s)
	}
	return "unknown"
}

func (r *Runtime) rewindNow(pane, message, mode string) (*jsonx.Object, error) {
	cps := r.o.Checkpoints
	if cps == nil {
		return nil, errRewindDefer
	}
	found, err := r.rewindTarget(pane, message)
	if err != nil {
		return nil, err
	}
	agy := found.hasAgent && found.agent == "agy"
	ctx := context.Background()
	logf := func(format string, args ...any) { log.Printf("[herdr] rewind "+pane+": "+format, args...) }
	agentName := func(none string) string {
		if found.hasAgent {
			return found.agent
		}
		return none
	}
	point, cwd := found.point, found.cwd
	wantCode, wantChat := mode != "conversation", mode != "code"
	if r.rewindStatus(pane) == "working" {
		return nil, &RPCError{Code: "agent_busy", Message: agentName("the agent") + " is working; stop it first"}
	}
	tree := ""
	if wantCode {
		after, before := CheckpointWindow(point)
		if cwd != "" {
			if cp := CheckpointFor(cps.List(ctx, cwd), after, before); cp != nil {
				tree = cp.Tree
			}
		}
		// agy puts its own edits back; a snapshot only adds what it didn't track.
		if tree == "" && !(agy && wantChat) {
			return nil, &RPCError{Code: "no_checkpoint", Message: "no snapshot of the code from then"}
		}
	}
	if wantChat && !isResumable(found.agent) && !agy {
		return nil, &RPCError{Code: "unsupported_agent", Message: agentName("this agent") + " can't be rewound"}
	}
	result := obj("ok", true, "text", point.Text)
	if point.Images != nil {
		result.Set("images", herdrtranscript.ImagesJS(point.Images))
	}
	result.Set("conversation", wantChat)
	result.Set("code", wantCode)

	if !wantChat {
		ch, _, err := cps.Restore(ctx, cwd, tree)
		if err != nil {
			return nil, err
		}
		logf("code back to %s (%v files)", tree, ch.Files)
		result.Set("files", ch.Files)
		return result, nil
	}

	if r.Sleep.Has(pane) {
		if err := r.Calls.WakePane(pane); err != nil {
			return nil, err
		}
	}

	if agy {
		// agy rewinds its own conversation, and puts back the files it changed since.
		var keep *Checkpoint
		if mode == "conversation" && cwd != "" {
			if keep, err = cps.Snapshot(ctx, cwd); err != nil {
				return nil, err
			}
		}
		if mode == "conversation" && keep == nil {
			return nil, &RPCError{Code: "unsupported", Message: "agy can only rewind its conversation together with its files here"}
		}
		back := len(found.points) - found.index
		if err := r.agyRewind(pane, back, point.Text); err != nil {
			return nil, err
		}
		if step, ok := herdrtranscript.AgyPointStep(point.ID); ok {
			_, _ = found.t.AgyRewoundTo(step)
		}
		if keep != nil {
			if _, _, err := cps.Restore(ctx, cwd, keep.Tree); err != nil {
				return nil, err
			}
		} else if tree != "" && cwd != "" {
			if _, _, err := cps.Restore(ctx, cwd, tree); err != nil {
				return nil, err
			}
		}
		logf("agy rewound %d back (%s)", back, mode)
		return result, nil
	}

	file := found.t.Path
	now := time.UnixMilli(int64(r.o.Now()))
	var fork Fork
	switch found.t.Format {
	case herdrtranscript.Codex:
		fork, err = ForkCodex(file, point.At, "", now)
	case herdrtranscript.Pi:
		fork, err = ForkPi(file, point.ID, "", now)
	default:
		fork, err = ForkClaude(file, point.At, "")
	}
	if err != nil {
		return nil, err
	}
	logf("%s forked %s → %s", found.agent, filepath.Base(file), filepath.Base(fork.File))
	d := AgentDeps{Call: r.Calls.Call, Pause: r.Calls.pause, Kill: r.Calls.Kill, SessionOf: r.Calls.SessionOf}
	r.setRestarting(pane, true)
	launch, err := SleepAgent(d, pane, nil)
	if err != nil {
		_ = os.Remove(fork.File)
		return nil, err
	}
	files, hasFiles := 0.0, false
	if tree != "" && cwd != "" {
		ch, _, err := cps.Restore(ctx, cwd, tree)
		if err != nil {
			return nil, err
		}
		files, hasFiles = ch.Files, true
	}
	// Below the seq the new pi's extension starts at, above the old one's.
	launchedAt := r.o.Now()
	launch.Session = fork.Session
	if _, err := StartSession(d.Call, d.Pause, r.Calls.randHex, pane, launch); err != nil {
		return nil, err
	}
	// The chat follows the new session now, not once the agent's hook says so.
	var report *jsonx.Object
	switch found.agent {
	case "claude":
		report = herdrtranscript.ClaudeSessionReport(pane, fork.SessionID, r.o.Now())
	case "codex":
		report = obj("pane_id", pane, "source", "herdr:codex", "agent", "codex", "seq", r.o.Now()*1_000_000, "agent_session_id", fork.SessionID)
	default:
		kind := "pi"
		if found.agent == "omp" {
			kind = "omp"
		}
		report = herdrtranscript.PiSessionReport(pane, fork.SessionID, launchedAt*1000, kind)
	}
	if _, err := r.Calls.Call("pane.report_agent_session", report, 2*time.Second); err != nil {
		logf("naming the new session failed: %v", err)
	}
	if hasFiles {
		logf("%s reopened at %s, %v files back", found.agent, fork.SessionID, files)
	} else {
		logf("%s reopened at %s", found.agent, fork.SessionID)
	}
	result.Set("session_id", fork.SessionID)
	if hasFiles {
		result.Set("files", files)
	}
	return result, nil
}

// agyRewind is agyRewind: agy's own /rewind, back messages from the end,
// checked against the message's text on its list before it is picked.
func (r *Runtime) agyRewind(pane string, back int, text string) error {
	const timeout = 10 * time.Second
	send := func(keys ...string) error {
		l := make([]any, len(keys))
		for i, k := range keys {
			l[i] = k
		}
		_, err := r.Calls.Call("pane.send_keys", obj("pane_id", pane, "keys", l), timeout)
		return err
	}
	screen := func() (string, error) {
		res, err := r.Calls.Call("pane.read", obj("pane_id", pane, "source", "visible"), timeout)
		if err != nil {
			return "", err
		}
		var text any
		if o := objOf(res); o != nil {
			if read := objOf(o.Val("read")); read != nil {
				text = read.Val("text")
			}
		}
		if text == nil {
			return "", nil
		}
		return jsonx.ToString(text), nil
	}
	if err := send("ctrl+u"); err != nil {
		return err
	}
	if _, err := r.Calls.Call("pane.send_text", obj("pane_id", pane, "text", "/rewind"), timeout); err != nil {
		return err
	}
	r.Calls.pause(300)
	if err := send("enter"); err != nil {
		return err
	}
	row, up := "", false
	for waited := 0; waited < 4_000 && !up; waited += 250 {
		r.Calls.pause(250)
		sc, err := screen()
		if err != nil {
			return err
		}
		row, up = AgySelectedRow(sc)
	}
	if !up {
		return &RPCError{Code: "rewind_failed", Message: "agy's rewind list didn't open"}
	}
	if err := send(AgyRewindKeys(back)...); err != nil {
		return err
	}
	r.Calls.pause(300)
	sc, err := screen()
	if err != nil {
		return err
	}
	if row, _ = AgySelectedRow(sc); row == "" || !AgyRowMatches(row, text) {
		if err := send("escape"); err != nil {
			return err
		}
		return &RPCError{Code: "rewind_failed", Message: "agy's rewind list doesn't show that message where expected"}
	}
	if err := send("enter"); err != nil {
		return err
	}
	r.Calls.pause(800)
	// The composer gets the message; agy's own input box stays empty.
	return send("ctrl+u")
}

// rewindRoute is POST /api/herdr/rewind {pane_id, message_id, mode?}.
func (s *Service) rewindRoute(w http.ResponseWriter, r *http.Request, body []byte, over bool) error {
	b, ok := b88Body(r, body, over)
	if !ok {
		return httpx.ErrDefer
	}
	pane, _ := b.Val("pane_id").(string)
	message, _ := b.Val("message_id").(string)
	mode := "both"
	if m, _ := b.Val("mode").(string); m == "conversation" || m == "code" {
		mode = m
	}
	if pane == "" || message == "" {
		rpcError(w, r, http.StatusBadRequest, "bad_request", "expected {pane_id, message_id, mode?}")
		return nil
	}
	out, err := s.Runtime.Rewind(pane, message, mode)
	if errors.Is(err, errRewindDefer) {
		return httpx.ErrDefer
	}
	if err != nil {
		re := &RPCError{}
		if !errors.As(err, &re) {
			re = &RPCError{Code: "rewind_failed", Message: err.Error()}
		}
		log.Printf("[herdr] rewind %s failed: %s %s", pane, re.Code, re.Message)
		status := http.StatusOK
		if re.Code == "herdr_unavailable" {
			status = http.StatusBadGateway
		}
		rpcError(w, r, status, re.Code, re.Message)
		return nil
	}
	httpx.JSON(w, r, http.StatusOK, out)
	return nil
}
