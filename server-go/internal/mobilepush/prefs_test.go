package mobilepush

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// The goldens electron/mobile-push.prefs.test.ts pins Node's notify to
// (X: @Orz_C).
const (
	goldenQuietMesh = `[{"token":"TOKA","environment":"production","collapseId":"COLLAPSE","payload":{"aps":{"alert":{"title":"codex · api","body":"Finished"},"interruption-level":"passive","thread-id":"herdr:hc:box/t7","category":"herdr.done"},"alma":{"kind":"agent","threadId":"herdr:hc:box/t7","paneId":"hc:box/t7","mesh":"core-b|t7","quiet":"1"}}},` +
		`{"token":"FCM","environment":"production","platform":"android","collapseId":"COLLAPSE","payload":{"data":{"title":"codex · api","body":"Finished","category":"herdr.done","kind":"agent","threadId":"herdr:hc:box/t7","paneId":"hc:box/t7","mesh":"core-b|t7","quiet":"1"}}}]`
	goldenDigest = `[{"token":"TOKA","environment":"production","collapseId":"digest","payload":{"aps":{"alert":{"title":"3 条更新","body":"codex · api · claude · web"},"sound":"alma-chime.wav","thread-id":"alma.digest"},"alma":{"kind":"agent","threadId":"herdr:t3","paneId":"t3","digest":"3"}}}]`
)

func seedPrefs(t *testing.T, db *sql.DB, token, platform, prefs string) {
	t.Helper()
	at := "2026-01-01T00:00:00.000Z"
	var p any
	if prefs != "" {
		p = prefs
	}
	if _, err := db.Exec(`INSERT INTO mobile_push_devices (token, platform, environment, created_at, updated_at, notify_prefs) VALUES (?, ?, 'production', ?, ?, ?)`, token, platform, at, at, p); err != nil {
		t.Fatal(err)
	}
}

func done(pane, title string) Content {
	return Content{ThreadID: "herdr:" + pane, Title: title, Body: "Finished", Kind: "agent", Category: "herdr.done", Data: [][2]string{{"paneId", pane}}}
}

func blocked(pane string) Content {
	return Content{ThreadID: "herdr:" + pane, Title: "claude", Body: "Needs your input", Kind: "agent", Data: [][2]string{{"paneId", pane}}}
}

func tokens(f *jsonx.Object) string {
	if f == nil {
		return ""
	}
	var out []string
	for _, n := range f.Val("notifications").([]any) {
		o, _ := jsonx.AsObject(n)
		out = append(out, o.Val("token").(string)[:2])
	}
	return strings.Join(out, ",")
}

func TestParsePrefs(t *testing.T) {
	parse := func(s string) *Prefs {
		v, err := jsonx.Parse([]byte(s))
		if err != nil {
			t.Fatal(err)
		}
		return ParsePrefs(v)
	}
	if parse(`null`) != nil || parse(`"all"`) != nil {
		t.Fatal("not an object")
	}
	p := parse(`{"level":"needs","sound":false,"batch":15,"mirrors":["a","a",7,""],"lang":"zh"}`)
	if got := writePrefs(p); got != `{"level":"needs","sound":false,"batch":15,"mirrors":["a"],"lang":"zh"}` {
		t.Fatalf("got %v", got)
	}
	if got := writePrefs(parse(`{"level":"loud","batch":7}`)); got != `{"level":"all","sound":true,"batch":0,"mirrors":[],"lang":"en"}` {
		t.Fatalf("defaults %v", got)
	}
	bad := "{bad"
	if readPrefs(&bad).Level != "all" || readPrefs(nil) != nil {
		t.Fatal("stored")
	}
}

func TestUrgent(t *testing.T) {
	if !Urgent(Content{Kind: "question"}) || !Urgent(blocked("t1")) || Urgent(done("t1", "x")) || Urgent(Content{Kind: "reply"}) {
		t.Fatal("urgent")
	}
	if Urgent(Content{Kind: "legion", Data: [][2]string{{"legionOp", "o"}}}) || !Urgent(Content{Kind: "legion", Data: [][2]string{{"legionAsk", "a"}}}) {
		t.Fatal("legion")
	}
}

func TestRegisterKeepsPrefs(t *testing.T) {
	f := setup(t)
	const post = "/api/mobile/push-devices"
	prefs := func() string {
		var p sql.NullString
		if err := f.db.QueryRow(`SELECT notify_prefs FROM mobile_push_devices`).Scan(&p); err != nil {
			t.Fatal(err)
		}
		return p.String
	}
	f.want(t, "POST", post, `{"token":"`+tokA+`","deviceId":"phone-0001","notify":{"level":"needs"}}`, 200, `{"ok":true,"environment":"production","pushCapable":false}`)
	f.want(t, "POST", post, `{"token":"`+tokA+`","deviceId":"phone-0001"}`, 200, `{"ok":true,"environment":"production","pushCapable":false}`)
	if got := prefs(); !strings.Contains(got, `"level":"needs"`) {
		t.Fatalf("kept %q", got)
	}
	// A new token for the same phone carries them over.
	f.want(t, "POST", post, `{"token":"`+tokB+`","deviceId":"phone-0001"}`, 200, `{"ok":true,"environment":"production","pushCapable":false}`)
	if got := prefs(); !strings.Contains(got, `"level":"needs"`) {
		t.Fatalf("carried %q", got)
	}
	f.want(t, "POST", post, `{"token":"`+tokB+`","deviceId":"phone-0001","notify":{"sound":false}}`, 200, `{"ok":true,"environment":"production","pushCapable":false}`)
	if got := prefs(); got != `{"level":"all","sound":false,"batch":0,"mirrors":[],"lang":"en"}` {
		t.Fatalf("replaced %q", got)
	}
}

func TestNotifyFollowsPrefs(t *testing.T) {
	db := pushDB(t)
	var sent []*jsonx.Object
	s := &Sender{DB: func() *sql.DB { return db }, Send: func(f *jsonx.Object) bool { sent = append(sent, f); return true }}
	ctx := context.Background()
	seedPrefs(t, db, tokA, "ios", `{"level":"off"}`)
	seedPrefs(t, db, tokB, "ios", `{"level":"needs","mirrors":["core-b"]}`)
	seedPrefs(t, db, tokC, "ios", "")
	if f, _ := s.Notify(ctx, done("t1", "codex")); tokens(f) != "cc" {
		t.Fatalf("done to %q", tokens(f))
	}
	if f, _ := s.Notify(ctx, blocked("t1")); tokens(f) != "bb,cc" {
		t.Fatalf("blocked to %q", tokens(f))
	}
	// A terminal of the mesh that its own computer pushes to this phone.
	remote := blocked("hc:box/t7")
	remote.Mesh = &Mesh{Core: "core-b", Key: "core-b|t7"}
	f, _ := s.Notify(ctx, remote)
	if tokens(f) != "cc" {
		t.Fatalf("remote to %q", tokens(f))
	}
	n, _ := jsonx.AsObject(f.Val("notifications").([]any)[0])
	if n.Val("collapseId") != MeshCollapseID("core-b|t7") || MeshCollapseID("core-b|t7") != "agent:m:76df710577a4e435" {
		t.Fatalf("collapse %v", n.Val("collapseId"))
	}
	remote.Mesh.Own = true
	if f, _ := s.Notify(ctx, remote); tokens(f) != "bb,cc" {
		t.Fatalf("own to %q", tokens(f))
	}
}

func TestQuietMeshMatchesNode(t *testing.T) {
	db := pushDB(t)
	s := &Sender{DB: func() *sql.DB { return db }, Send: func(*jsonx.Object) bool { return true }}
	seedPrefs(t, db, tokA, "ios", `{"sound":false}`)
	seedPrefs(t, db, fcm, "android", `{"sound":false}`)
	c := done("hc:box/t7", "codex · api")
	c.Mesh = &Mesh{Core: "core-b", Key: "core-b|t7"}
	f, err := s.Notify(context.Background(), c)
	if err != nil || f == nil {
		t.Fatal(f, err)
	}
	want := strings.NewReplacer("TOKA", tokA, "FCM", fcm, "COLLAPSE", MeshCollapseID("core-b|t7")).Replace(goldenQuietMesh)
	if got := string(jsonx.Marshal(f.Val("notifications"))); got != want {
		t.Fatalf("\n got %s\nwant %s", got, want)
	}
}

func TestDigestMatchesNode(t *testing.T) {
	db := pushDB(t)
	var sent []*jsonx.Object
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	type timer struct {
		at time.Time
		f  func()
	}
	var timers []timer
	s := &Sender{
		DB:    func() *sql.DB { return db },
		Send:  func(f *jsonx.Object) bool { sent = append(sent, f); return true },
		Now:   func() time.Time { return now },
		After: func(d time.Duration, f func()) { timers = append(timers, timer{now.Add(d), f}) },
	}
	advance := func(d time.Duration) {
		now = now.Add(d)
		for len(timers) > 0 && !timers[0].at.After(now) {
			t := timers[0]
			timers = timers[1:]
			t.f()
		}
	}
	ctx := context.Background()
	seedPrefs(t, db, tokA, "ios", `{"batch":5,"lang":"zh"}`)
	if f, _ := s.Notify(ctx, done("t0", "first")); f == nil {
		t.Fatal("first held")
	}
	advance(time.Minute)
	for _, c := range []Content{done("t1", "claude · web"), done("t2", "codex · api")} {
		if f, _ := s.Notify(ctx, c); f != nil {
			t.Fatal("not held")
		}
	}
	// What waits on the user never waits.
	if f, _ := s.Notify(ctx, blocked("t9")); f == nil {
		t.Fatal("urgent held")
	}
	if f, _ := s.Notify(ctx, done("t3", "codex · api")); f != nil {
		t.Fatal("not held")
	}
	advance(4*time.Minute - time.Millisecond)
	if len(sent) != 2 {
		t.Fatalf("early: %d", len(sent))
	}
	advance(time.Millisecond)
	if len(sent) != 3 {
		t.Fatalf("flushed: %d", len(sent))
	}
	want := strings.NewReplacer("TOKA", tokA).Replace(goldenDigest)
	if got := string(jsonx.Marshal(sent[2].Val("notifications"))); got != want {
		t.Fatalf("\n got %s\nwant %s", got, want)
	}
	// The next one in the new window waits; alone, it goes as itself.
	advance(time.Minute)
	if f, _ := s.Notify(ctx, done("t4", "pi")); f != nil {
		t.Fatal("not held")
	}
	advance(4 * time.Minute)
	n, _ := jsonx.AsObject(sent[3].Val("notifications").([]any)[0])
	if len(sent) != 4 || n.Val("collapseId") != "agent:herdr:t4" {
		t.Fatalf("lone: %d %v", len(sent), n.Val("collapseId"))
	}
	// A quiet window later, the first goes at once again.
	advance(10 * time.Minute)
	if f, _ := s.Notify(ctx, done("t5", "pi")); f == nil {
		t.Fatal("held after a quiet window")
	}

	// Batched reply summaries still collapse under "digest", while a lone held reply keeps its per-message collapseId.
	advance(10 * time.Minute)
	reply := func(id, body string) Content {
		return Content{ThreadID: "main", Title: "Alma", Body: body, Kind: "reply", Data: [][2]string{{"messageId", id}}}
	}
	f0, _ := s.Notify(ctx, reply("m0", "first"))
	n0, _ := jsonx.AsObject(f0.Val("notifications").([]any)[0])
	if n0.Val("collapseId") != "reply:main:m0" {
		t.Fatalf("first reply collapseId: %v", n0.Val("collapseId"))
	}
	if f, _ := s.Notify(ctx, reply("m1", "second")); f != nil {
		t.Fatal("second reply not held")
	}
	if f, _ := s.Notify(ctx, reply("m2", "third")); f != nil {
		t.Fatal("third reply not held")
	}
	advance(5 * time.Minute)
	nd, _ := jsonx.AsObject(sent[len(sent)-1].Val("notifications").([]any)[0])
	if nd.Val("collapseId") != "digest" {
		t.Fatalf("batched replies collapseId: %v", nd.Val("collapseId"))
	}
	advance(time.Minute)
	if f, _ := s.Notify(ctx, reply("m3", "fourth")); f != nil {
		t.Fatal("fourth reply not held")
	}
	advance(4 * time.Minute)
	nl, _ := jsonx.AsObject(sent[len(sent)-1].Val("notifications").([]any)[0])
	if nl.Val("collapseId") != "reply:main:m3" {
		t.Fatalf("lone held reply collapseId: %v", nl.Val("collapseId"))
	}
}
