package server

import (
	"context"
	"strings"
	"testing"
)

// A reply that says only "(no output)" is hidden by every client, so no
// phone buzzes for it: not the reply's own push, not an overview that is
// the sentinel, not the personal agent's pushPhone (a herdr · alma run's
// "(no output)" reached the desktop as a notification).
func TestReplyNotifySkipsNoOutput(t *testing.T) {
	s, db, sent := pushServer(t)
	ctx := context.Background()
	t.Setenv("ALMA_MOBILE_PUSH_IGNORE_IDLE", "1")
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO chat_threads (id, title) VALUES ('t1', 'herdr · alma')`)
	exec(`INSERT INTO chat_messages (id, message, metadata) VALUES ('silent', ?, NULL), ('zh', ?, '{}'), ('notice', ?, ?), ('real', ?, NULL), ('ends', ?, NULL), ('tool', ?, NULL)`,
		`{"role":"assistant","parts":[{"type":"step-start"},{"type":"text","text":"(no output)"}]}`,
		`{"role":"assistant","parts":[{"type":"reasoning","text":"…"},{"type":"text","text":"（无输出）"}]}`,
		`{"role":"assistant","parts":[{"type":"text","text":"Checked it twice. (no output)"}]}`, `{"personal":{"type":"message"}}`,
		`{"role":"assistant","parts":[{"type":"text","text":"Deployed."}]}`,
		`{"role":"assistant","parts":[{"type":"text","text":"Ran the linter, the second time (no output)"}]}`,
		`{"role":"assistant","parts":[{"type":"text","text":"(no output)"},{"type":"tool-bash","input":{}}]}`,
	)
	for _, c := range []struct{ msg, overview string }{
		{"silent", ""},
		{"silent", "Watched the pane"}, // an overview does not make it say something
		{"zh", ""},
		{"notice", ""},
		{"real", "  (no output) "}, // the overview is the sentinel
		{"real", ""},
		{"ends", ""},
		{"tool", ""}, // a real reply (a tool call), but its preview would be the sentinel
	} {
		if err := s.replyNotifyGo(ctx, db, "t1", c.msg, c.overview); err != nil {
			t.Fatalf("%s: %v", c.msg, err)
		}
	}
	for _, body := range []string{"（无输出）", "**no output**", "Done: tests pass"} {
		s.pushPhoneGo(ctx, "t1", "Alma", body, "m1")
	}
	want := []string{
		"reply|herdr · alma|Deployed.",
		"reply|herdr · alma|Ran the linter, the second time (no output)",
		"reply|Alma|Done: tests pass",
	}
	if got := strings.Join(*sent, "\n"); got != strings.Join(want, "\n") {
		t.Fatalf("sent\n%s\nwant\n%s", got, strings.Join(want, "\n"))
	}
}
