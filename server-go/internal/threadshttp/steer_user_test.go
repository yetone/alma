package threadshttp

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// TestSteerMetadata: {...messageOriginMetadata(withNormalizedReplyTo(meta)),
// steering: true}, key order as the spread writes it; what Go cannot
// reproduce falls back.
func TestSteerMetadata(t *testing.T) {
	for _, c := range []struct{ in, want, why string }{
		{"", `{"source":"app","sentAtTimeZone":"unknown","steering":true,"steeringState":"queued"}`, ""},
		{"null", `{"source":"app","sentAtTimeZone":"unknown","steering":true,"steeringState":"queued"}`, ""},
		{`{"sentAtTimeZone":"Asia/Shanghai","x":1}`, `{"sentAtTimeZone":"Asia/Shanghai","x":1,"source":"app","steering":true,"steeringState":"queued"}`, ""},
		{`{"source":"ios","sentAtTimeZone":""}`, `{"source":"app","sentAtTimeZone":"unknown","steering":true,"steeringState":"queued"}`, ""},
		{`{"sentAtTimeZone":7}`, `{"sentAtTimeZone":"unknown","source":"app","steering":true,"steeringState":"queued"}`, ""},
		{`{"replyTo":{"messageId":" m1 ","threadId":"t","role":"user","excerpt":"hi there","extra":1},"a":2}`,
			`{"a":2,"replyTo":{"messageId":"m1","threadId":"t","role":"user","excerpt":"hi there"},"source":"app","sentAtTimeZone":"unknown","steering":true,"steeringState":"queued"}`, ""},
		{`{"replyTo":{"messageId":"optimistic-1"},"a":2}`, `{"a":2,"source":"app","sentAtTimeZone":"unknown","steering":true,"steeringState":"queued"}`, ""},
		{`{"replyTo":null}`, `{"source":"app","sentAtTimeZone":"unknown","steering":true,"steeringState":"queued"}`, ""},
		{`{"replyTo":{"messageId":"m","role":"bot"}}`, `{"replyTo":{"messageId":"m","threadId":"","role":"assistant","excerpt":""},"source":"app","sentAtTimeZone":"unknown","steering":true,"steeringState":"queued"}`, ""},
		{`{"replyTo":{"messageId":"m","excerpt":"# heading"}}`, `{"replyTo":{"messageId":"m","threadId":"","role":"assistant","excerpt":"heading"},"source":"app","sentAtTimeZone":"unknown","steering":true,"steeringState":"queued"}`, ""},
		{`{"replyTo":{"messageId":"m","excerpt":"\ufffd"}}`, "", "replyTo excerpt"},
		{`{"sentAtTimeZone":"US/Pacific"}`, "", "time zone"},
		{`[1]`, "", "metadata"},
		{`"s"`, "", "metadata"},
	} {
		meta, why := steerMetadata(json.RawMessage(c.in))
		if why != c.why {
			t.Errorf("%s: why %q, want %q", c.in, why, c.why)
			continue
		}
		if why == "" {
			if got := string(jsonx.Marshal(meta)); got != c.want {
				t.Errorf("%s:\n got %s\nwant %s", c.in, got, c.want)
			}
		}
	}
}

func TestSteerParticipation(t *testing.T) {
	parts := func(s string) []any {
		v, _ := jsonx.Parse([]byte(s))
		return v.([]any)
	}
	meta := func(s string) *jsonx.Object {
		v, _ := jsonx.Parse([]byte(s))
		o, _ := jsonx.AsObject(v)
		return o
	}
	for _, c := range []struct {
		parts, meta string
		want        bool
	}{
		{`[{"type":"text","text":"hi"}]`, `{}`, true},
		{`[]`, `{}`, true},
		{`[{"type":"file"},{"type":"text","text":"[System Event - CronJob \"x\"] run"}]`, `{}`, false},
		{`[{"type":"text","text":"hi"},{"type":"text","text":"[System Event - CronJob \"x\"]"}]`, `{}`, true},
		{`[{"type":"text","text":"hi"}]`, `{"automated":true}`, false},
		{`[{"type":"text","text":"hi"}]`, `{"isCompactionIndicator":1}`, false},
		{`[{"type":"text","text":"hi"}]`, `{"automated":0}`, true},
	} {
		if got := steerParticipation(parts(c.parts), meta(c.meta)); got != c.want {
			t.Errorf("%s %s: %v, want %v", c.parts, c.meta, got, c.want)
		}
	}
}

// TestSaveSteerUserReplyNote: the turn in progress reads what a steer replies
// to or quotes, word for word as a later turn's history does; the saved row
// holds only the message, so the history reads the note once.
func TestSaveSteerUserReplyNote(t *testing.T) {
	const typed = `{"type":"text","text":"why this?"}`
	for name, c := range map[string]struct{ meta, note string }{
		"reply":            {`{"replyTo":{"messageId":"a1","threadId":"t","role":"assistant","excerpt":"Use Go"}}`, "> Use Go"},
		"cites":            {`{"cites":[{"messageId":"a1","role":"assistant","text":"First"},{"messageId":"a2","role":"assistant","text":"Second"}]}`, "quoting 2 passages"},
		"cite with a note": {`{"cites":[{"messageId":"a1","role":"assistant","text":"Which language?","note":"Go"}]}`, "The user's reply to this passage: Go"},
		"plain":            {`{}`, ""},
	} {
		t.Run(name, func(t *testing.T) {
			db, _, svc := setupB26(t)
			svc.PersistImages = func(b []byte) ([]byte, bool) { return b, true }
			svc.Reindex = func(context.Context, *sql.DB, string) (bool, error) { return true, nil }
			ctx := context.Background()
			thread(t, db, "t", "T", `{"activePath":["t--u"],"_activePathRebuilt":true,"chronology":`+chron0+`}`)
			row(t, db, "t--u", "t", "", t0, userHello)
			out, msg, _, why := svc.SaveSteerUser(ctx, "t", json.RawMessage(`{"role":"user","parts":[`+typed+`]}`), json.RawMessage(c.meta),
				func(context.Context, string, any) error { return nil }, func(string, string, string) {})
			if why != "" {
				t.Fatal(why)
			}
			var saved string
			if err := db.QueryRow(`SELECT message FROM chat_messages WHERE id = ?`, out.Val("id")).Scan(&saved); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(saved, `"parts":[`+typed+`]`) {
				t.Errorf("saved row %s", saved)
			}
			hist, err := TurnMessages(ctx, db, "t", TurnHistoryInput{HostZone: "UTC"})
			if err != nil || len(hist.Messages) != 2 {
				t.Fatalf("history %+v, %v", hist, err)
			}
			v, _ := jsonx.Parse(jsonx.Marshal(hist.Messages[1]))
			o, _ := jsonx.AsObject(v)
			later := o.Val("parts").([]any)[1:] // after the sent-at line
			got := jsonx.MarshalString(msg.Val("parts"))
			if want := jsonx.MarshalString(later); got != want {
				t.Errorf("queued %s, history %s", got, want)
			}
			if c.note == "" {
				if got != `[`+typed+`]` {
					t.Errorf("queued %s", got)
				}
			} else if strings.Count(got, c.note) != 1 || !strings.HasSuffix(got, `,`+typed+`]`) {
				t.Errorf("queued %s, want the note %q then the message", got, c.note)
			}
		})
	}
}

func TestMarkSteeringState(t *testing.T) {
	db, _, svc := setupB26(t)
	thread(t, db, "t1", "T1", `{"activePath":["t1--user-steer-1","t1--user-steer-2"]}`)
	message(t, db, "t1--user-steer-1", "t1", "", "2026-01-01T00:00:01.000Z", "2026-01-01T00:00:01.000Z")
	message(t, db, "t1--user-steer-2", "t1", "", "2026-01-01T00:00:02.000Z", "2026-01-01T00:00:02.000Z")
	exec(t, db, `UPDATE chat_messages SET metadata = '{"steering":true}' WHERE id IN ('t1--user-steer-1','t1--user-steer-2')`)

	var events []string
	push := func(_ context.Context, typ string, data any) error {
		events = append(events, typ+":"+string(jsonx.Marshal(data)))
		return nil
	}

	updated := svc.MarkSteeringState(context.Background(), "t1", []string{"user-steer-1", "t1--user-steer-2"}, "delivered", push)
	if len(updated) != 2 || len(events) != 2 {
		t.Fatalf("updated=%v events=%d", updated, len(events))
	}
	if !strings.Contains(events[0], `"steeringState":"delivered"`) {
		t.Fatalf("event 0 missing steeringState: %s", events[0])
	}
	// Idempotent: re-marking the same state does not re-broadcast.
	if dup := svc.MarkSteeringState(context.Background(), "t1", []string{"user-steer-1"}, "delivered", push); len(dup) != 0 || len(events) != 2 {
		t.Fatalf("duplicate mark produced updated=%v events=%d", dup, len(events))
	}
	// Updating to dropped overwrites steeringState and broadcasts.
	if dropped := svc.MarkSteeringState(context.Background(), "t1", []string{"user-steer-2"}, "dropped", push); len(dropped) != 1 || len(events) != 3 {
		t.Fatalf("dropped mark produced updated=%v events=%d", dropped, len(events))
	}
	if !strings.Contains(events[2], `"steeringState":"dropped"`) {
		t.Fatalf("event 2 missing dropped state: %s", events[2])
	}
}
