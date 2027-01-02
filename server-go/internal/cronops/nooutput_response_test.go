package cronops

import (
	"context"
	"database/sql"
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/routetest"
)

// Yetone/alma#219: a Check in reply that says only the no-output sentinel
// must be quiet (so cron skips delivery instead of posting it into the main
// conversation as an assistant message). Models put JS whitespace inside the
// brackets, which Go's \s does not match.
func TestResponseQuietOnNoOutputSentinel(t *testing.T) {
	db := routetest.DB(t, effortSchema)
	if _, err := db.Exec(`INSERT INTO chat_threads (id, title, metadata, created_at, updated_at)
		VALUES ('cron-thread', 'Check in', '{}', '2026-12-26T01:30:00.000Z', '2026-12-26T01:30:00.000Z')`); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		text string
		want bool
	}{
		{"(no output)", true},
		{"（无输出）", true},
		{"(\u3000no output\u3000)", true},
		{"(\u00a0无输出\u00a0)", true},
		{"（\u3000无输出\u3000）", true},
		{"The linter is clean (no output from eslint)", false},
	} {
		msg := jsonx.Marshal(map[string]any{
			"role":  "assistant",
			"parts": []any{map[string]any{"type": "text", "text": c.text}},
		})
		if _, err := db.Exec(`INSERT INTO chat_messages (id, thread_id, message, timestamp, created_at, updated_at)
			VALUES ('m1', 'cron-thread', ?, '2026-12-26T01:30:00.000Z', '2026-12-26T01:30:00.000Z', '2026-12-26T01:30:00.000Z')`, msg); err != nil {
			t.Fatal(err)
		}
		ops := &Ops{DB: func() *sql.DB { return db }}
		resp, err := ops.response(context.Background(), obj("messageId", "m1"))
		if err != nil {
			t.Fatal(err)
		}
		if resp.Val("quiet") != c.want || resp.Val("quietFinal") != c.want {
			t.Errorf("%q: quiet=%v quietFinal=%v, want %v", c.text, resp.Val("quiet"), resp.Val("quietFinal"), c.want)
		}
		if _, err := db.Exec(`DELETE FROM chat_messages WHERE id = 'm1'`); err != nil {
			t.Fatal(err)
		}
	}
}
