package mobilepush

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/routetest"
)

// The goldens electron/mobile-push.golden.test.ts pins Node's notify to.
const (
	goldenQuestion = `[{"token":"TOKA","environment":"production","collapseId":"question:t1","payload":{"aps":{"alert":{"title":"My thread","body":"Hello world"},"sound":"alma-chime.wav","thread-id":"t1"},"alma":{"kind":"question","threadId":"t1","mac":"abcd1234abcd1234","requestId":"r1"}}},` +
		`{"token":"FCM","environment":"development","platform":"android","collapseId":"question:t1","payload":{"data":{"title":"My thread","body":"Hello world","kind":"question","threadId":"t1","mac":"abcd1234abcd1234","requestId":"r1"}}}]`
	goldenAgent = `[{"token":"TOKA","environment":"production","collapseId":"COLLAPSE","payload":{"aps":{"alert":{"title":"Alma","body":"BODY"},"sound":"alma-chime.wav","thread-id":"TID","category":"herdr.yn"},"alma":{"kind":"agent","threadId":"TID","paneId":"p1"}}}]`
	goldenReply = `[{"token":"TOKA","environment":"production","collapseId":"reply:t1:m1","payload":{"aps":{"alert":{"title":"Alma","body":"Reminder 1"},"sound":"alma-chime.wav","thread-id":"t1"},"alma":{"kind":"reply","threadId":"t1","messageId":"m1"}}},` +
		`{"token":"FCM","environment":"development","platform":"android","payload":{"data":{"title":"Alma","body":"Reminder 1","kind":"reply","threadId":"t1","messageId":"m1"}}}]`
)

func pushDB(t *testing.T) *sql.DB {
	t.Helper()
	return routetest.DB(t, schema)
}

func seedDevice(t *testing.T, db *sql.DB, token, platform, env, at string) {
	t.Helper()
	if _, err := db.Exec(`INSERT INTO mobile_push_devices (token, platform, environment, created_at, updated_at) VALUES (?, ?, ?, ?, ?)`, token, platform, env, at, at); err != nil {
		t.Fatal(err)
	}
}

func TestNotifyMatchesNode(t *testing.T) {
	db := pushDB(t)
	var sent []*jsonx.Object
	open := true
	mac := "abcd1234abcd1234"
	s := &Sender{
		DB:         func() *sql.DB { return db },
		Send:       func(f *jsonx.Object) bool { sent = append(sent, f); return open },
		PairingKey: func() string { return mac },
		Now:        func() time.Time { return time.UnixMilli(1_800_000_000_000) },
	}
	ctx := context.Background()

	// No phones: nothing built, nothing sent.
	if f, err := s.Notify(ctx, Content{ThreadID: "t1", Title: "T", Body: "B", Kind: "reply"}); f != nil || err != nil || len(sent) != 0 {
		t.Fatalf("no devices: %v %v %d", f, err, len(sent))
	}
	seedDevice(t, db, tokA, "ios", "production", "2026-01-01T00:00:00.000Z")
	seedDevice(t, db, fcm, "android", "development", "2026-01-02T00:00:00.000Z")

	f, err := s.Notify(ctx, Content{ThreadID: "t1", Title: "  My\n thread  ", Body: "Hello   world", Kind: "question", Data: [][2]string{{"requestId", "r1"}}})
	if err != nil || f == nil {
		t.Fatal(f, err)
	}
	if f.Val("t") != "push" || f.Val("id") != "p1-mywpiww0" {
		t.Fatalf("frame %s", jsonx.Marshal(f))
	}
	want := strings.NewReplacer("TOKA", tokA, "FCM", fcm).Replace(goldenQuestion)
	if got := string(jsonx.Marshal(f.Val("notifications"))); got != want {
		t.Fatalf("question\n got %s\nwant %s", got, want)
	}

	// The category, an empty title, a long body, a long collapse id; no
	// pairing key: no mac. Only the iOS phone.
	if _, err := db.Exec(`DELETE FROM mobile_push_devices WHERE token = ?`, fcm); err != nil {
		t.Fatal(err)
	}
	mac = ""
	tid := "herdr:" + strings.Repeat("p", 70)
	f, _ = s.Notify(ctx, Content{ThreadID: tid, Title: " \n ", Body: strings.Repeat("x", 200), Kind: "agent", Category: "herdr.yn", Data: [][2]string{{"paneId", "p1"}}})
	want = strings.NewReplacer("TOKA", tokA, "COLLAPSE", ("agent:" + tid)[:64], "TID", tid, "BODY", strings.Repeat("x", 179)+"…").Replace(goldenAgent)
	if got := string(jsonx.Marshal(f.Val("notifications"))); got != want || f.Val("id") != "p2-mywpiww0" {
		t.Fatalf("agent\n got %s\nwant %s", got, want)
	}

	// Over the APNs payload cap: the body is cut to 100.
	f, _ = s.Notify(ctx, Content{ThreadID: "t1", Title: "T", Body: strings.Repeat("word ", 30), Kind: "agent", Data: [][2]string{{"screen", strings.Repeat("y", 3600)}}})
	n, _ := jsonx.AsObject(f.Val("notifications").([]any)[0])
	p, _ := jsonx.AsObject(n.Val("payload"))
	aps, _ := jsonx.AsObject(p.Val("aps"))
	alert, _ := jsonx.AsObject(aps.Val("alert"))
	if alert.Val("body") != strings.Repeat("word ", 19)+"word…" {
		t.Fatalf("capped body %q", alert.Val("body"))
	}

	// An empty body sends nothing; a closed socket: nil.
	before := len(sent)
	if f, _ := s.Notify(ctx, Content{ThreadID: "t1", Title: "T", Body: " \n\t", Kind: "reply"}); f != nil || len(sent) != before {
		t.Fatal("empty body sent")
	}

	// Reply with messageId matches Node's golden (iOS + Android) and isolates per-message collapseIds.
	seedDevice(t, db, fcm, "android", "development", "2026-01-02T00:00:00.000Z")
	f, err = s.Notify(ctx, Content{ThreadID: "t1", Title: "Alma", Body: "Reminder 1", Kind: "reply", Data: [][2]string{{"messageId", "m1"}}})
	if err != nil || f == nil {
		t.Fatal(f, err)
	}
	want = strings.NewReplacer("TOKA", tokA, "FCM", fcm).Replace(goldenReply)
	if got := string(jsonx.Marshal(f.Val("notifications"))); got != want {
		t.Fatalf("reply\n got %s\nwant %s", got, want)
	}
	f2, _ := s.Notify(ctx, Content{ThreadID: "t1", Title: "Alma", Body: "Reminder 2", Kind: "reply", Data: [][2]string{{"messageId", "m2"}}})
	n1, _ := jsonx.AsObject(f.Val("notifications").([]any)[0])
	n2, _ := jsonx.AsObject(f2.Val("notifications").([]any)[0])
	if n1.Val("collapseId") != "reply:t1:m1" || n2.Val("collapseId") != "reply:t1:m2" {
		t.Fatalf("reply collapseIds: %v vs %v", n1.Val("collapseId"), n2.Val("collapseId"))
	}

	open = false
	if f, _ := s.Notify(ctx, Content{ThreadID: "t1", Title: "T", Body: "B", Kind: "reply"}); f != nil {
		t.Fatal("closed socket returned a frame")
	}
}

func TestAndroidOfflineReplyKeys(t *testing.T) {
	s := &Sender{}
	d := device{platform: "android"}
	c := Content{ThreadID: "chat", Kind: "reply", Title: "Alma", Body: "News"}
	if got := s.build(d, c, false, false).Val("collapseId"); got != "reply:chat" {
		t.Fatalf("legacy reply: %v", got)
	}
	for _, id := range []string{"1", "2", "3", "4", "5", "1"} {
		c.Data = [][2]string{{"messageId", id}}
		n := s.build(d, c, false, false)
		if n.Has("collapseId") || !strings.Contains(jsonx.MarshalString(n), `"messageId":"`+id+`"`) {
			t.Fatalf("offline reply %s: %s", id, jsonx.MarshalString(n))
		}
	}
	if got := s.build(d, c, false, true).Val("collapseId"); got != "digest" {
		t.Fatalf("digest: %v", got)
	}
}

func TestReplyCollapseID(t *testing.T) {
	if got := ReplyCollapseID("my3426odzatux3u9hgx", "efbcced7"); got != "reply:my3426odzatux3u9hgx:efbcced7" {
		t.Fatalf("short: %q", got)
	}
	longThread := "550e8400-e29b-41d4-a716-446655440000"
	a := ReplyCollapseID(longThread, "6ba7b810-9dad-11d1-80b4-00c04fd430c8")
	b := ReplyCollapseID(longThread, "6ba7b810-9dad-11d1-80b4-00c04fd430c9")
	if a != "reply:h:a57d27f0aae4d977" {
		t.Fatalf("long hash: %q", a)
	}
	if len(a) > 64 || a == b {
		t.Fatalf("long cap/distinct: %q vs %q", a, b)
	}
	cjk := ReplyCollapseID(strings.Repeat("线程", 10), strings.Repeat("消息", 5))
	if len(cjk) > 64 || !strings.HasPrefix(cjk, "reply:h:") {
		t.Fatalf("cjk: %q (%d bytes)", cjk, len(cjk))
	}
}

func TestCut(t *testing.T) {
	for _, c := range []struct {
		in   string
		max  int
		want string
	}{
		{"  a \n b  ", 10, "a b"},
		{"abcdef", 6, "abcdef"},
		{"abcdefg", 6, "abcde…"},
		{"abcd efg", 6, "abcd…"},
		// The cut lands between a pair's halves: the first half is dropped.
		{"abcd😀xyz", 6, "abcd…"},
		{"abc😀xyz", 6, "abc😀…"},
	} {
		if got := cut(c.in, c.max); got != c.want {
			t.Errorf("cut(%q, %d) = %q, want %q", c.in, c.max, got, c.want)
		}
	}
}

func TestPairingKey(t *testing.T) {
	// mobilePairingKey('ABC-123') in Node.
	if got := PairingKey("  ABC-123\n"); got != "4d156d7bc9c38c00" {
		t.Fatalf("key %q", got)
	}
	if PairingKey(" \n") != "" {
		t.Fatal("empty code has a key")
	}
}

func TestHandleResultPrunes(t *testing.T) {
	db := pushDB(t)
	tokD := strings.Repeat("d", 64)
	for _, tok := range []string{tokA, tokB, tokC, tokD, fcm} {
		seedDevice(t, db, tok, "ios", "production", "2026-01-01T00:00:00.000Z")
	}
	s := &Sender{DB: func() *sql.DB { return db }}
	ctx := context.Background()
	s.HandleResult(ctx, parse(t, `{"t":"pushed","id":"p1","unsupported":true,"results":[{"token":"`+tokA+`","status":410}]}`))
	s.HandleResult(ctx, parse(t, `{"t":"pushed","id":"p2","results":[
		{"token":"`+strings.ToUpper(tokA)+`","status":410},
		{"token":"`+tokB+`","status":400,"reason":"BadDeviceToken"},
		{"token":"`+tokC+`","status":400,"reason":"PayloadTooLarge"},
		{"token":"`+tokD+`","status":404},
		{"token":"`+fcm+`","status":404,"reason":"UNREGISTERED"},
		{"token":"nope","status":410},
		"junk"]}`))
	var left []string
	rows, err := db.Query(`SELECT token FROM mobile_push_devices ORDER BY token`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var tok string
		_ = rows.Scan(&tok)
		left = append(left, tok[:1])
	}
	// tokA (410, any case), tokB (dead reason) and the FCM token (404) go;
	// tokC (another 400) and tokD (an APNs token's 404) stay.
	if strings.Join(left, ",") != "c,d" {
		t.Fatalf("left %v", left)
	}
	if has, err := HasDevices(ctx, db); !has || err != nil {
		t.Fatal(has, err)
	}
	_, _ = db.Exec(`DELETE FROM mobile_push_devices`)
	if has, err := HasDevices(ctx, db); has || err != nil {
		t.Fatal(has, err)
	}
}

func parse(t *testing.T, s string) *jsonx.Object {
	t.Helper()
	v, err := jsonx.Parse([]byte(s))
	if err != nil {
		t.Fatal(err)
	}
	o, _ := jsonx.AsObject(v)
	return o
}
