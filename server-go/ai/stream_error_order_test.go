package ai

import (
	"context"
	"io"
	"testing"

	"github.com/yetone/alma/server-go/ai/provider"
)

// OnError has the error itself before any reader of the stream has the part:
// a reader keeps the error's text, and what it kept first would stay in
// place of the error (postmortem/882).
func TestStreamTextOnErrorRunsBeforeReaders(t *testing.T) {
	for range 50 {
		m := &scriptedStreamModel{steps: [][]provider.StreamPart{{
			{Type: provider.StreamTextStart, ID: "t"},
			{Type: provider.StreamTextDelta, ID: "t", Delta: "So"},
			{Type: provider.StreamError, Error: io.ErrUnexpectedEOF},
		}}}
		told := make(chan any, 1)
		res := StreamText(context.Background(), StreamTextOptions{
			Model:         m,
			PromptOptions: PromptOptions{Messages: []ModelMessage{UserMessage("hi")}},
			OnError:       func(err any) { told <- err },
		})
		seen := false
		for p := range res.FullStream() {
			if p.Type != "error" {
				continue
			}
			seen = true
			select {
			case err := <-told:
				if err != io.ErrUnexpectedEOF {
					t.Fatalf("OnError got %v", err)
				}
			default:
				t.Fatal("a reader had the error before OnError")
			}
		}
		if !seen {
			t.Fatal("no error part")
		}
	}
}
