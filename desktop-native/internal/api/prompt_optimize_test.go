package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOptimizePromptStreamSSEAndJSONFallback(t *testing.T) {
	// 1. Streaming SSE response with deltas + cleaned done event.
	t.Run("sse", func(t *testing.T) {
		var gotReq PromptOptimizeRequest
		var gotAccept string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotAccept = r.Header.Get("Accept")
			_ = json.NewDecoder(r.Body).Decode(&gotReq)
			w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
			fl, _ := w.(http.Flusher)
			for _, line := range []string{
				`data: {"delta":"Fix "}`,
				`data: {"delta":"auth.go"}`,
				`data: {"done":true,"prompt":"Fix token TTL in auth.go.","model":"openai:gpt-4o-mini"}`,
			} {
				_, _ = fmt.Fprintf(w, "%s\n\n", line)
				if fl != nil {
					fl.Flush()
				}
			}
		}))
		defer srv.Close()

		cl := NewClient(srv.URL)
		var deltas []string
		res, err := cl.OptimizePromptStream(context.Background(), PromptOptimizeRequest{
			Prompt:      "fix auth",
			ThreadID:    "th-1",
			Mode:        "chat",
			Attachments: []string{"file: auth.go"},
		}, func(d string) { deltas = append(deltas, d) })
		if err != nil {
			t.Fatalf("OptimizePromptStream error: %v", err)
		}
		if !gotReq.Stream || !strings.Contains(gotAccept, "text/event-stream") {
			t.Fatalf("expected stream=true & Accept SSE, got stream=%v accept=%q", gotReq.Stream, gotAccept)
		}
		if len(gotReq.Attachments) != 1 || gotReq.Attachments[0] != "file: auth.go" {
			t.Fatalf("attachments not forwarded: %+v", gotReq.Attachments)
		}
		if strings.Join(deltas, "") != "Fix auth.go" {
			t.Fatalf("unexpected deltas: %v", deltas)
		}
		if res.Prompt != "Fix token TTL in auth.go." || res.Model != "openai:gpt-4o-mini" {
			t.Fatalf("unexpected response: %+v", res)
		}
	})

	// 2. Legacy server returning application/json falls back cleanly.
	t.Run("json fallback", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(PromptOptimizeResponse{Prompt: "Fallback rewrite", Model: "p:m"})
		}))
		defer srv.Close()

		cl := NewClient(srv.URL)
		res, err := cl.OptimizePromptStream(context.Background(), PromptOptimizeRequest{Prompt: "rewrite"}, nil)
		if err != nil {
			t.Fatalf("json fallback error: %v", err)
		}
		if res.Prompt != "Fallback rewrite" || res.Model != "p:m" {
			t.Fatalf("unexpected fallback response: %+v", res)
		}
	})

	// 3. SSE error event surfaces as *api.Error.
	t.Run("sse error event", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = fmt.Fprint(w, "data: {\"error\":\"upstream failed\"}\n\n")
		}))
		defer srv.Close()

		cl := NewClient(srv.URL)
		_, err := cl.OptimizePromptStream(context.Background(), PromptOptimizeRequest{Prompt: "hi"}, nil)
		var apiErr *Error
		if !errors.As(err, &apiErr) || apiErr.Message != "upstream failed" {
			t.Fatalf("expected api.Error(upstream failed), got %v", err)
		}
	})

	// 4. Truncated SSE stream without a done event fails with io.ErrUnexpectedEOF.
	t.Run("truncated sse without done", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
			_, _ = fmt.Fprint(w, "data: {\"delta\":\"incomplete chunk\"}\n\n")
		}))
		defer srv.Close()

		cl := NewClient(srv.URL)
		_, err := cl.OptimizePromptStream(context.Background(), PromptOptimizeRequest{Prompt: "hi"}, nil)
		if !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Fatalf("expected io.ErrUnexpectedEOF for truncated SSE without done, got %v", err)
		}
	})
}
