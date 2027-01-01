package turns

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/yetone/alma/server-go/ai/openaicompat"
	"github.com/yetone/alma/server-go/internal/compaction"
)

// brokenSummaryServer is an OpenAI-compatible SSE endpoint whose summary
// streams fail part way through (#548): either an error frame after one
// text delta, or a truncated HTTP body (Content-Length larger than what is
// sent). A success stream (after failFirst requests, if any) answers with
// summaryText.
func brokenSummaryServer(t *testing.T, mode string, failFirst int, summaryText string) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		failing := failFirst < 0 || int(n) <= failFirst
		w.Header().Set("Content-Type", "text/event-stream")
		if failing && mode == "truncate" {
			// Promise more bytes than we send, then return: the
			// connection closes mid-body and the client sees EOF.
			w.Header().Set("Content-Length", "100000")
		}
		w.WriteHeader(http.StatusOK)
		fl := w.(http.Flusher)
		if failing {
			fmt.Fprint(w, `data: {"id":"c1","created":1,"model":"m","choices":[{"index":0,"delta":{"content":"## Goal\nShip the rel"}}]}`+"\n\n")
			fl.Flush()
			if mode == "error" {
				fmt.Fprint(w, `data: {"error":{"message":"upstream overloaded","type":"server_error"}}`+"\n\n")
				fl.Flush()
			}
			return
		}
		fmt.Fprintf(w, `data: {"id":"c1","created":1,"model":"m","choices":[{"index":0,"delta":{"content":%q},"finish_reason":"stop"}]}`+"\n\n", summaryText)
		fmt.Fprint(w, "data: [DONE]\n\n")
		fl.Flush()
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

func summaryModelFor(srv *httptest.Server) *openaicompat.ChatModel {
	return openaicompat.New(openaicompat.Settings{Name: "t", BaseURL: srv.URL + "/v1", APIKey: "k"}).ChatModel("m")
}

// A summary stream that fails part way must make generateSummaryText return
// an error, not the partial text that arrived before the failure.
func TestGenerateSummaryTextRejectsFailedStream(t *testing.T) {
	for _, mode := range []string{"error", "truncate"} {
		t.Run(mode, func(t *testing.T) {
			srv, calls := brokenSummaryServer(t, mode, -1, "")
			req, ok := compaction.SummarizationRequest("U: hi", "")
			if !ok {
				t.Fatal("request")
			}
			got, err := generateSummaryText(context.Background(), summaryModelFor(srv), req)
			if err == nil {
				t.Fatalf("generateSummaryText accepted partial summary %q after a failed stream", got)
			}
			if !strings.Contains(err.Error(), "summary stream failed") {
				t.Fatalf("error %q does not say the stream failed", err)
			}
			if calls.Load() != 1 {
				t.Fatalf("%d summary requests, want 1", calls.Load())
			}
		})
	}
}

// compactInputFor builds a conversation big enough to plan a compaction of.
func compactInputFor(t *testing.T) *UICompactInput {
	t.Helper()
	var parts []string
	for i := range 20 {
		parts = append(parts,
			fmt.Sprintf(`{"id":"u%d","role":"user","parts":[{"type":"text","text":"turn %d %s"}]}`, i, i, strings.Repeat("alpha beta gamma delta ", 160)),
			fmt.Sprintf(`{"id":"a%d","role":"assistant","parts":[{"type":"text","text":"reply %d %s"}]}`, i, i, strings.Repeat("epsilon zeta eta theta ", 160)),
		)
	}
	parts = append(parts,
		`{"id":"u-last","role":"user","parts":[{"type":"text","text":"continue"}]}`,
		`{"id":"a-last","role":"assistant","parts":[{"type":"text","text":"ok"}]}`,
	)
	return &UICompactInput{
		Messages:     c4Msgs(t, "["+strings.Join(parts, ",")+"]"),
		SystemPrompt: "system",
		Target:       40_000,
		KeepTurns:    1,
		LogPrefix:    "[ManualCompact]",
	}
}

// End to end: a failed summary stream fails the compaction (after the one
// retry on a smaller transcript) instead of replacing the turns with a
// partial summary.
func TestCompactionFailsOnFailedSummaryStream(t *testing.T) {
	srv, calls := brokenSummaryServer(t, "error", -1, "")
	m := summaryModelFor(srv)
	pl, err := planUICompaction(compactInputFor(t))
	if err != nil {
		t.Fatal(err)
	}
	res := pl.run(context.Background(), func(ctx context.Context, req compaction.Request) (string, error) {
		return generateSummaryText(ctx, m, req)
	})
	if res.Success {
		t.Fatalf("compaction succeeded with a failed summary stream: %q", res.Summary)
	}
	if len(res.CompactedMessageIDs) != 0 {
		t.Fatalf("compaction replaced messages %v after a failed stream", res.CompactedMessageIDs)
	}
	if res.Error == "" {
		t.Fatal("failed compaction has no error")
	}
	if calls.Load() != 2 {
		t.Fatalf("%d summary requests, want 2 (initial + one retry)", calls.Load())
	}
}

// A failed first summary is retried on the smaller transcript, and the
// retry's summary is used when it succeeds.
func TestCompactionRetriesFailedSummaryStream(t *testing.T) {
	srv, calls := brokenSummaryServer(t, "error", 1, "## Summary\nrecovered")
	m := summaryModelFor(srv)
	pl, err := planUICompaction(compactInputFor(t))
	if err != nil {
		t.Fatal(err)
	}
	res := pl.run(context.Background(), func(ctx context.Context, req compaction.Request) (string, error) {
		return generateSummaryText(ctx, m, req)
	})
	if !res.Success {
		t.Fatalf("compaction failed after the retry succeeded: %s", res.Error)
	}
	if !strings.Contains(res.Summary, "recovered") {
		t.Fatalf("summary %q does not carry the retry's text", res.Summary)
	}
	if calls.Load() < 2 {
		t.Fatalf("%d summary requests, want at least 2 (initial + retry)", calls.Load())
	}
}
