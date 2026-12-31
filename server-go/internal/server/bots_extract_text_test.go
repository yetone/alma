package server

import (
	"context"
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/personal"
)

func TestExtractTextPartsDropsIntermediateNoOutputSentinels(t *testing.T) {
	cases := []struct {
		name      string
		raw       string
		want      string
		wantQuiet bool
	}{
		{
			name: "leading intermediate sentinels before final reply",
			raw: `{"role":"assistant","parts":[` +
				`{"type":"reasoning","text":"planning"},` +
				`{"type":"tool-File","state":"output-available"},` +
				`{"type":"text","text":"(no output)"},` +
				`{"type":"tool-Bash","state":"output-available"},` +
				`{"type":"text","text":"\n\n(no output)"},` +
				`{"type":"tool-Bash","state":"output-available"},` +
				`{"type":"text","text":"\n\nAll 5 polish items landed and pushed to main."}` +
				`]}`,
			want:      "All 5 polish items landed and pushed to main.",
			wantQuiet: false,
		},
		{
			name: "variant and mid-turn sentinel parts stripped",
			raw: `{"role":"assistant","parts":[` +
				`{"type":"text","text":"(nothing to report)"},` +
				`{"type":"text","text":"First paragraph."},` +
				`{"type":"text","text":"(no output)"},` +
				`{"type":"text","text":"Second paragraph."}` +
				`]}`,
			want:      "First paragraph.\nSecond paragraph.",
			wantQuiet: false,
		},
		{
			name: "intermediate non-whole sentinel text preserved",
			raw: `{"role":"assistant","parts":[` +
				`{"type":"text","text":"Linter finished (no output)"},` +
				`{"type":"text","text":"Ready to merge."}` +
				`]}`,
			want:      "Linter finished (no output)\nReady to merge.",
			wantQuiet: false,
		},
		{
			name: "all parts are sentinels stays quiet",
			raw: `{"role":"assistant","parts":[` +
				`{"type":"text","text":"(no output)"},` +
				`{"type":"tool-Bash","state":"output-available"},` +
				`{"type":"text","text":"\n\n(no output)"}` +
				`]}`,
			want:      "(no output)",
			wantQuiet: true,
		},
		{
			name: "narration followed by trailing sentinel stays quiet",
			raw: `{"role":"assistant","parts":[` +
				`{"type":"text","text":"Let me check first."},` +
				`{"type":"tool-Bash","state":"output-available"},` +
				`{"type":"text","text":"(no output)"}` +
				`]}`,
			want:      "Let me check first.\n(no output)",
			wantQuiet: true,
		},
		{
			name: "single part opening with sentinel plus explanation stays quiet",
			raw: `{"role":"assistant","parts":[` +
				`{"type":"text","text":"(no output)\nThis one is for @dev."}` +
				`]}`,
			want:      "(no output)\nThis one is for @dev.",
			wantQuiet: true,
		},
		{
			name: "intermediate sentinel dropped before text and completion",
			raw: `{"role":"assistant","parts":[` +
				`{"type":"text","text":"(no output)"},` +
				`{"type":"text","text":"Checked the logs."},` +
				`{"type":"tool-AttemptCompletion","input":{"result":"Fixed the bug."}}` +
				`]}`,
			want:      "Checked the logs.\n\nFixed the bug.",
			wantQuiet: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v, err := jsonx.Parse([]byte(tc.raw))
			if err != nil {
				t.Fatal(err)
			}
			mo, ok := jsonx.AsObject(v)
			if !ok {
				t.Fatal("expected json object")
			}
			got := extractTextParts(mo)
			if got != tc.want {
				t.Fatalf("extractTextParts() = %q, want %q", got, tc.want)
			}
			if quiet := personal.OpensQuiet(got); quiet != tc.wantQuiet {
				t.Fatalf("personal.OpensQuiet(%q) = %v, want %v", got, quiet, tc.wantQuiet)
			}
		})
	}
}

func TestMessageTextSkipsIntermediateNoOutput(t *testing.T) {
	db, dir := openBotsServerTestDB(t)
	h := &serverBotHost{s: &Server{cfg: Config{DataDir: dir}, db: db}}
	if _, err := db.Exec(`INSERT INTO chat_threads (id, title, metadata, created_at, updated_at) VALUES ('lane', 'Lane', '{}', 1, 1)`); err != nil {
		t.Fatal(err)
	}
	msg := `{"role":"assistant","parts":[{"type":"text","text":"(no output)"},{"type":"text","text":"\n\n(no output)"},{"type":"text","text":"\n\nDone!"}]}`
	if _, err := db.Exec(`INSERT INTO chat_messages (id, thread_id, slot_id, depth, message, timestamp, metadata, created_at, updated_at) VALUES ('m1', 'lane', 's1', 0, ?, 1, '{}', 1, 1)`, msg); err != nil {
		t.Fatal(err)
	}
	if got := h.MessageText(context.Background(), "m1"); got != "Done!" {
		t.Fatalf("MessageText() = %q, want %q", got, "Done!")
	}
}
