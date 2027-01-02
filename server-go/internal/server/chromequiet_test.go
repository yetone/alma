package server

import (
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

func TestTurnOver(t *testing.T) {
	for frame, want := range map[string]string{
		`{"type":"generation_completed","data":{"threadId":"a"}}`:                              "a",
		`{"type":"generation_error","data":{"threadId":"a","error":"x"}}`:                      "a",
		`{"type":"thread_generating","data":{"id":"a","isGenerating":false}}`:                  "a",
		`{"type":"thread_generating","data":{"id":"a","isGenerating":true}}`:                   "",
		`{"type":"thread_generating","data":{"id":"a","isGenerating":false,"reason":"reset"}}`: "",
		`{"type":"thread_generating","data":{"id":"a"}}`:                                       "",
		`{"type":"message_added","data":{"threadId":"a"}}`:                                     "",
		`{"type":"generation_completed","data":"odd"}`:                                         "",
	} {
		if got := turnOver([]byte(frame)); got != want {
			t.Errorf("%s: %q, want %q", frame, got, want)
		}
	}
}

func TestPaneOver(t *testing.T) {
	status := func(typ, to string) *jsonx.Object {
		change := jsonx.NewObject()
		change.Set("pane_id", "w1:p2")
		change.Set("to", to)
		msg := jsonx.NewObject()
		msg.Set("type", typ)
		msg.Set("change", change)
		return msg
	}
	for _, c := range []struct{ typ, to, want string }{
		{"status", "idle", "w1:p2"},
		{"status", "done", "w1:p2"},
		{"status", "working", ""},
		{"status", "blocked", ""}, // it goes on after the user's answer
		{"tabs", "idle", ""},
	} {
		if got := paneOver(status(c.typ, c.to)); got != c.want {
			t.Errorf("%s to %s: %q, want %q", c.typ, c.to, got, c.want)
		}
	}
	if got := paneOver(jsonx.NewObject()); got != "" {
		t.Errorf("an empty message: %q", got)
	}
}
