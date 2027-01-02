package turns

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/internal/nodebridge"
)

// A stream cut in a later step, after tools ran (postmortem/882): its error
// must reach the finish as undici's "terminated", whoever captured it first,
// and the turn must go on through the retry shell.

func cutStep(parts ...string) func(http.ResponseWriter, http.Flusher) {
	return func(w http.ResponseWriter, f http.Flusher) {
		for _, p := range parts {
			io.WriteString(w, p)
			f.Flush()
		}
		panic(http.ErrAbortHandler)
	}
}

func wantTerminated(t *testing.T, e *nodebridge.TurnError) {
	t.Helper()
	if e == nil || e.Name != "TypeError" || e.Message != "terminated" || e.Cause == nil || e.Cause.Code != "UND_ERR_SOCKET" {
		t.Fatalf("captured = %+v, want undici's terminated (UND_ERR_SOCKET)", e)
	}
}

// TestRunToolsThenCut: two steps of tools, then a step whose body is cut.
// Which of the two captures comes first is a race, so it runs many times.
func TestRunToolsThenCut(t *testing.T) {
	call := func(id string) func(http.ResponseWriter, http.Flusher) {
		return sse(chunk(`{"role":"assistant","tool_calls":[{"index":0,"id":"`+id+`","type":"function","function":{"name":"echo","arguments":"{\"text\":\"hi\"}"}}]}`, ""),
			chunk(`{}`, "tool_calls"))
	}
	for name, cut := range map[string]func(http.ResponseWriter, http.Flusher){
		"reasoning begun": cutStep(chunk(`{"role":"assistant","reasoning_content":"let me"}`, "")),
		"text begun":      cutStep(chunk(`{"role":"assistant","content":"So"}`, "")),
	} {
		t.Run(name, func(t *testing.T) {
			for range 15 {
				l := &llm{script: []func(http.ResponseWriter, http.Flusher){call("call_1"), call("call_2"), cut}}
				b, th := newFakeBridge(), &fakeThreads{}
				_, fin := startTurn(t, l, b, th, func(p map[string]any) {
					p["tools"] = []any{map[string]any{"name": "echo", "type": "function", "inputSchema": map[string]any{
						"type": "object", "properties": map[string]any{"text": map[string]any{"type": "string"}}}}}
				})
				if fin.Error != nil || fin.Outcome == nil {
					t.Fatalf("finish = %+v, error = %+v", fin, fin.Error)
				}
				wantTerminated(t, fin.CapturedError)
				if !isRetryableTurnError(fin.CapturedError) {
					t.Fatal("the cut is not retryable")
				}
				if len(b.tools) != 2 {
					t.Fatalf("tools ran %d times, want 2", len(b.tools))
				}
			}
		})
	}
}

// TestCaptureCutOrder: the UI stream's reader and streamText's onError run
// on their own goroutines. Either may capture a cut first; the cut's own
// error stays, and an earlier error that is more than text is not lost.
func TestCaptureCutOrder(t *testing.T) {
	text := errors.New("unexpected EOF")
	first := errors.New("first")
	for name, tc := range map[string]struct {
		do   func(*turn)
		want string
	}{
		"text, then the cut": {func(tr *turn) { tr.captureUIText(text); tr.onStreamError(io.ErrUnexpectedEOF) }, "terminated"},
		"the cut, then text": {func(tr *turn) { tr.onStreamError(io.ErrUnexpectedEOF); tr.captureUIText(text) }, "terminated"},
		"an error, then the cut": {func(tr *turn) {
			tr.setCaptured(first, false)
			tr.captureUIText(text)
			tr.onStreamError(io.ErrUnexpectedEOF)
		}, "first"},
		"text alone": {func(tr *turn) { tr.captureUIText(text); tr.captureUIText(first) }, "unexpected EOF"},
	} {
		t.Run(name, func(t *testing.T) {
			tr := &turn{p: &nodebridge.TurnPrepareResponse{TurnID: "tu"}}
			tc.do(tr)
			got := capturedTurnError(tr.captured)
			if got.Message != tc.want {
				t.Fatalf("captured = %+v, want %q", got, tc.want)
			}
			if tc.want == "terminated" {
				wantTerminated(t, got)
			}
		})
	}
}

func finishCut(t *testing.T, rig *localRetryRig, captured *nodebridge.TurnError) *nodebridge.TurnFinishResponse {
	t.Helper()
	end := "error"
	o := &nodebridge.TurnOutcome{MessageStorageID: "th--b", TotalUsage: usageJSON(100), TurnEndReason: &end}
	resp, err := (localBridge{rig.tr}).TurnFinish(context.Background(), nodebridge.TurnFinishRequest{Outcome: o, CapturedError: captured})
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

// TestLocalRetryCutAfterTools: the turn goes on from the steps it finished.
// Its row stays, nothing says it ended, and the next attempt starts over its
// count of failures in a row. The bare text an error chunk carries is enough.
func TestLocalRetryCutAfterTools(t *testing.T) {
	for name, captured := range map[string]*nodebridge.TurnError{
		"the cut":   toTurnError(io.ErrUnexpectedEOF),
		"its words": {Name: "Error", Message: "unexpected EOF"},
	} {
		t.Run(name, func(t *testing.T) {
			rig := localRetryTurn(t)
			rig.tr.wroteStep.Store(true)
			resp := finishCut(t, rig, captured)
			if resp.EndState != "" || len(resp.GenerationError) > 0 || len(resp.Completed) > 0 {
				t.Fatalf("a retry ends nothing: %+v", resp)
			}
			if rig.tr.localRetry == nil {
				t.Fatal("not retried")
			}
			if !rig.tr.localRetry.next.Progressed {
				t.Fatalf("next = %+v, want progressed", rig.tr.localRetry.next)
			}
			if len(rig.dropped) != 0 {
				t.Fatalf("finished steps were dropped: %v", rig.dropped)
			}
			if ty := rig.th.types(); strings.Contains(ty, "generation_error") || strings.Contains(ty, "generation_completed") {
				t.Fatal(ty)
			}
		})
	}
}

// TestLocalRetryCutGivesUp: with the retries used up, the turn ends and says
// why; the row with its finished steps stays.
func TestLocalRetryCutGivesUp(t *testing.T) {
	rig := localRetryTurn(t)
	rig.tr.retryState = nodebridge.TurnRetryState{Attempt: 100, Failures: 100}
	resp := finishCut(t, rig, toTurnError(io.ErrUnexpectedEOF))
	if rig.tr.localRetry != nil {
		t.Fatal("retried past its budget")
	}
	if resp.EndState == "" || !strings.Contains(string(resp.GenerationError), `"error":"`) {
		t.Fatalf("the failure is silent: %+v", resp)
	}
	if len(rig.dropped) != 0 {
		t.Fatalf("finished steps were dropped: %v", rig.dropped)
	}
}
