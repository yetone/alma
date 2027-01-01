package mobilepush

import (
	"context"
	"database/sql"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// The phones that follow the inbox get its number and what left it, silently;
// older builds, and phones with notifications off, get nothing.
func TestInboxPush(t *testing.T) {
	db := pushDB(t)
	seedPrefs(t, db, "aa", "ios", `{"level":"all","sound":true,"batch":60,"mirrors":[],"lang":"en","inbox":"count"}`)
	seedPrefs(t, db, "bb", "ios", `{"level":"needs","sound":true,"batch":0,"mirrors":[],"lang":"en","inbox":"wake"}`)
	seedPrefs(t, db, "cc", "android", `{"level":"all","sound":true,"batch":0,"mirrors":[],"lang":"en","inbox":"wake"}`)
	seedPrefs(t, db, "dd", "ios", `{"level":"off","sound":true,"batch":0,"mirrors":[],"lang":"en","inbox":"count"}`)
	seedPrefs(t, db, "ee", "ios", `{"level":"all","sound":true,"batch":0,"mirrors":[],"lang":"en"}`)
	seedPrefs(t, db, "ff", "ios", "")
	var sent []*jsonx.Object
	s := &Sender{DB: func() *sql.DB { return db }, Send: func(f *jsonx.Object) bool { sent = append(sent, f); return true },
		PairingKey: func() string { return "mac1" }, Now: func() time.Time { return time.UnixMilli(1_800_000_000_000) }}

	if !s.Inbox(context.Background(), 2, "c2:1", []Gone{{"alma:t1", 5}, {"herdr:w1:p2", 7}}) || len(sent) != 1 {
		t.Fatal("not sent", len(sent))
	}
	const (
		alma = `{"kind":"inbox","count":"2","far":"c2:1","gone":"alma:t1@5 herdr:w1:p2@7","mac":"mac1"}`
		tail = `"collapseId":"inbox","priority":5,"payload":`
	)
	want := `[{"token":"aa","environment":"production",` + tail + `{"aps":{"badge":2,"content-available":1},"alma":` + alma + `}},` +
		`{"token":"bb","environment":"production",` + tail + `{"aps":{"content-available":1},"alma":` + alma + `}},` +
		`{"token":"cc","environment":"production","platform":"android",` + tail + `{"data":` + alma + `}}]`
	if got := string(jsonx.Marshal(sent[0].Val("notifications"))); got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}

	// Only the number: nothing for Android to do. None left: the number goes.
	sent = nil
	if s.Inbox(context.Background(), 0, "", nil); tokens(sent[0]) != "aa,bb" || !strings.Contains(string(jsonx.Marshal(sent[0])), `"badge":0,`) {
		t.Fatalf("got %s", jsonx.Marshal(sent[0]))
	}

	// Under what APNs takes however much left.
	var many []Gone
	for range 200 {
		many = append(many, Gone{"herdr:hc:" + strings.Repeat("x", 40), 1_800_000_000_000})
	}
	sent = nil
	s.Inbox(context.Background(), 2, "", many)
	list := sent[0].Val("notifications").([]any)
	n, _ := jsonx.AsObject(list[0])
	if size := len(jsonx.Marshal(n.Val("payload"))); size > 4096 {
		t.Fatalf("%d bytes", size)
	}

	if _, err := db.Exec(`DELETE FROM mobile_push_devices WHERE token IN ('aa', 'bb', 'cc')`); err != nil {
		t.Fatal(err)
	}
	sent = nil
	if s.Inbox(context.Background(), 1, "", nil) || len(sent) != 0 {
		t.Fatal("sent to a phone that doesn't follow")
	}
}

func TestTold(t *testing.T) {
	frame, err := jsonx.Parse([]byte(`{"notifications":[
		{"payload":{"aps":{},"alma":{"kind":"question","threadId":"t1"}}},
		{"payload":{"data":{"kind":"question","threadId":"t1"}}},
		{"payload":{"aps":{},"alma":{"kind":"reply","threadId":"t2"}}},
		{"payload":{"aps":{},"alma":{"kind":"agent","threadId":"herdr:w1:p1","paneId":"w1:p1"}}},
		{"payload":{"aps":{},"alma":{"kind":"legion","threadId":"t3","paneId":"w1:p9"}}},
		{"payload":{"aps":{},"alma":{"kind":"agent","threadId":"herdr:w1:p3","paneId":"w1:p3","digest":"3"}}},
		{"payload":{"aps":{},"alma":{"kind":"inbox","count":"1","gone":"alma:t9@1"}}},
		{"payload":{"aps":{"event":"update"}}}]}`))
	if err != nil {
		t.Fatal(err)
	}
	o, _ := jsonx.AsObject(frame)
	if got := Told(o); !slices.Equal(got, []string{"alma:t1", "alma:t2", "herdr:w1:p1"}) {
		t.Fatalf("got %v", got)
	}
}

// The daily reminder: a phone with an inbox gets it whatever it holds for a
// summary, in its own language, unless it wants no notifications at all.
func TestReminderPush(t *testing.T) {
	db := pushDB(t)
	seedPrefs(t, db, "aa", "ios", `{"level":"needs","sound":false,"batch":60,"mirrors":[],"lang":"zh","inbox":"count"}`)
	seedPrefs(t, db, "bb", "android", `{"level":"all","sound":true,"batch":0,"mirrors":[],"lang":"en","inbox":"wake"}`)
	seedPrefs(t, db, "cc", "ios", `{"level":"off","sound":true,"batch":0,"mirrors":[],"lang":"en","inbox":"count"}`)
	seedPrefs(t, db, "dd", "ios", `{"level":"all","sound":true,"batch":0,"mirrors":[],"lang":"en"}`)
	var sent []*jsonx.Object
	s := &Sender{DB: func() *sql.DB { return db }, Send: func(f *jsonx.Object) bool { sent = append(sent, f); return true },
		PairingKey: func() string { return "mac1" }, Now: func() time.Time { return time.UnixMilli(1_800_000_000_000) }}
	if s.Reminder(context.Background(), 0, 0) || len(sent) != 0 {
		t.Fatal("an empty inbox was told")
	}
	if !s.Reminder(context.Background(), 3, 5) || len(sent) != 1 || tokens(sent[0]) != "aa,bb" {
		t.Fatalf("got %s", jsonx.Marshal(sent))
	}
	got := string(jsonx.Marshal(sent[0]))
	for _, want := range []string{`"kind":"reminder"`, "收件箱", "3 件等你决定 · 5 件等你看", "3 waiting for you · 5 to read"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %s in %s", want, got)
		}
	}
	for _, c := range []struct {
		decide, review int
		lang, want     string
	}{{1, 0, "en", "1 waiting for you"}, {0, 2, "en", "2 to read"}, {0, 2, "ja", "未読 2 件"}, {1, 2, "ko", "결정 필요 1개 · 읽을 항목 2개"}} {
		if got := reminderBody(c.decide, c.review, c.lang); got != c.want {
			t.Errorf("%+v: %s", c, got)
		}
	}
}
