package refs_test

import (
	"context"
	"database/sql"
	"errors"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/httpx"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/refs"
	"github.com/yetone/alma/server-go/internal/router"
	"github.com/yetone/alma/server-go/internal/schema"
	"github.com/yetone/alma/server-go/internal/store"
)

// G324 on the real schema (refs_test: schema imports refs through msgindex).

func g324Setup(t *testing.T) (*refs.Service, *sql.DB, func(path string) (string, error)) {
	t.Helper()
	t.Setenv(refs.ThreadSearchEnv, "")
	t.Setenv("ALMA_NODE_READ_REPAIR", "")
	refs.G324Env(t, map[string]string{"LANG": "en_SG.UTF-8", "TZ": "UTC"}, "darwin")
	path := filepath.Join(t.TempDir(), "chat_threads.db")
	if _, err := schema.Migrate(context.Background(), path); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO workspaces (id, path, name, created_at, updated_at) VALUES ('w1', ?, 'Proj', 'a', 'a')`, t.TempDir())
	thread := func(id string, path ...string) {
		exec(`INSERT INTO chat_threads (id, title, workspace_id, metadata, created_at, updated_at) VALUES (?, 'T', 'w1', ?, '2026-03-01T10:00:00.000Z', '2026-03-01T10:00:00.000Z')`,
			id, `{"activePath":["`+strings.Join(path, `","`)+`"],"_activePathRebuilt":true,"chronology":{"firstUserMessageAt":"2026-03-01T10:00:00.000Z","lastUserMessageAt":"2026-03-01T10:00:00.000Z","coverage":"active-path"}}`)
	}
	parent := map[string]string{}
	row := func(th, id, msg, at string) {
		t.Helper()
		var p any
		if v := parent[th]; v != "" {
			p = v
		}
		parent[th] = id
		exec(`INSERT INTO chat_messages (id, thread_id, parent_id, message, timestamp, metadata, created_at, updated_at) VALUES (?, ?, ?, ?, ?, '{}', ?, ?)`, id, th, p, msg, at, at, at)
	}
	thread("th", "u1", "a1", "a2", "a3", "a4")
	row("th", "u1", `{"id":"u1","role":"user","parts":[{"type":"text","text":"  Plan the budget review @[Notes](alma://thread/x)\nsecond line"}]}`, "2026-03-01T10:00:00.000Z")
	row("th", "a1", `{"id":"a1","role":"assistant","parts":[{"type":"tool-bash","toolCallId":"call_1","input":{"command":"ls"},"output":"ok"},{"type":"text","text":"Here is the chart:\n`+"```"+`artifact:react:Budget Chart\nexport default function Chart() { return <div/> }\n`+"```"+`"}]}`, "2026-03-01T10:00:10.000Z")
	row("th", "a2", `{"id":"a2","role":"assistant","parts":[{"type":"dynamic-tool","toolName":"web_fetch","toolCallId":"call_2","input":"https://example.invalid"},{"type":"text","text":"<artifact type=\"SVG\" title=\"Logo\"><svg/></artifact>\n\n`+"```"+`html\n<title>Report</title>\n`+"```"+`"}]}`, "2026-03-01T10:00:20.000Z")
	row("th", "a3", `{"id":"a3","role":"assistant","parts":[{"type":"tool-noop","toolCallId":"call_3","input":null}]}`, "2026-03-01T10:00:30.000Z")
	row("th", "a4", `{"id":"a4","role":"assistant","parts":[{"type":"reasoning","text":"hm"},{"type":"tool-Task","toolCallId":"call_4","input":{"prompt":"find"},"output":{"summary":"Found 3 files"}}]}`, "2026-03-01T10:00:40.000Z")
	thread("bad", "b1")
	row("bad", "b1", `{"id":"b1","role":"user","parts":[{"type":"text","text":"x`+"\\"+"ud800"+`"}]}`, "2026-03-01T10:00:00.000Z")

	s := &refs.Service{DB: func() *sql.DB { return db }}
	g := router.New("")
	s.Register(g)
	return s, db, func(path string) (string, error) {
		req := httptest.NewRequest("GET", path, nil)
		w := httptest.NewRecorder()
		err := g.Lookup(req).Handler(w, req, nil, false)
		return strings.TrimSpace(w.Body.String()), err
	}
}

// g324Brief is each result as kind|id|title|subtitle|score.
func g324Brief(t *testing.T, body string) []string {
	t.Helper()
	v, err := jsonx.Parse([]byte(body))
	if err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	var out []string
	for _, r := range v.(*jsonx.Object).Val("results").([]any) {
		o := r.(*jsonx.Object)
		sub, _ := o.Val("subtitle").(string)
		out = append(out, strings.Join([]string{o.Val("kind").(string), o.Val("id").(string), o.Val("title").(string), sub, jsonx.MarshalString(o.Val("score"))}, "|"))
	}
	return out
}

func TestG324ThreadKinds(t *testing.T) {
	_, _, get := g324Setup(t)
	for _, c := range []struct {
		path string
		want []string
	}{
		{"/api/refs/search?kinds=message&threadId=th", []string{
			`message|th/a4|call: {"prompt":"find"}|assistant · 01/03/2026, 10:00:40 am|1`,
			`message|th/a2|<artifact type="SVG" title="Logo"><svg/></artifact>|assistant · 01/03/2026, 10:00:20 am|1`,
			`message|th/a1|Here is the chart:|assistant · 01/03/2026, 10:00:10 am|1`,
			`message|th/u1|Plan the budget review @Notes|user · 01/03/2026, 10:00:00 am|1`,
		}},
		{"/api/refs/search?kinds=message&threadId=th&limitPerKind=2", []string{
			`message|th/a4|call: {"prompt":"find"}|assistant · 01/03/2026, 10:00:40 am|1`,
			`message|th/a2|<artifact type="SVG" title="Logo"><svg/></artifact>|assistant · 01/03/2026, 10:00:20 am|1`,
		}},
		{"/api/refs/search?kinds=artifact&threadId=th", []string{
			`artifact|th/a2/artifact-a2-1|Report|html · html|1`,
			`artifact|th/a2/artifact-a2-0|SVG Image|svg|1`,
			`artifact|th/a1/artifact-a1-0|Budget Chart|react · tsx|1`,
		}},
		{"/api/refs/search?kinds=tool&threadId=th", []string{
			`tool|th/call_4|Task|{"prompt":"find"}|1`,
			`tool|th/call_3|noop|null|1`,
			`tool|th/call_2|web_fetch|https://example.invalid|1`,
			`tool|th/call_1|bash|{"command":"ls"}|1`,
		}},
		{"/api/refs/search?kinds=artifact,tool&threadId=th&q=budget", []string{
			`artifact|th/a1/artifact-a1-0|Budget Chart|react · tsx|80`, // a prefix of the title
		}},
		{"/api/refs/search?kinds=message,artifact,tool&threadId=nope", nil},
	} {
		body, err := get(c.path)
		if err != nil {
			t.Errorf("%s: %v", c.path, err)
			continue
		}
		if got := g324Brief(t, body); strings.Join(got, "\n") != strings.Join(c.want, "\n") {
			t.Errorf("%s:\n got %s\nwant %s", c.path, strings.Join(got, "\n     "), strings.Join(c.want, "\n     "))
		}
	}
	// The full shape of one of each.
	body, err := get("/api/refs/search?kinds=message,tool,artifact&threadId=th&limitPerKind=1")
	want := `{"query":"","results":[` +
		`{"uri":"alma://thread/th/message/a4","kind":"message","id":"th/a4","title":"call: {\"prompt\":\"find\"}","subtitle":"assistant · 01/03/2026, 10:00:40 am","score":1,"meta":{"role":"assistant","createdAt":"2026-03-01T10:00:40.000Z"}},` +
		`{"uri":"alma://artifact/th/a2/artifact-a2-1","kind":"artifact","id":"th/a2/artifact-a2-1","title":"Report","subtitle":"html · html","score":1},` +
		`{"uri":"alma://tool/th/call_4","kind":"tool","id":"th/call_4","title":"Task","subtitle":"{\"prompt\":\"find\"}","score":1}]}`
	if err != nil || body != want {
		t.Errorf("shape:\n got %s %v\nwant %s", body, err, want)
	}
	// A message query scores the message text.
	body, err = get("/api/refs/search?kinds=message&threadId=th&q=budget")
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, b := range g324Brief(t, body) {
		ids = append(ids, strings.Split(b, "|")[1])
	}
	sort.Strings(ids)
	if strings.Join(ids, ",") != "th/a1,th/u1" {
		t.Errorf("q=budget: %v", ids)
	}
}

func TestG324ThreadKindsDefer(t *testing.T) {
	_, _, get := g324Setup(t)
	isDefer := func(path string) bool {
		t.Helper()
		_, err := get(path)
		return errors.Is(err, httpx.ErrDefer)
	}
	if !isDefer("/api/refs/search?kinds=tool&threadId=bad") {
		t.Error("a lone surrogate: want a defer")
	}
	// A locale Go does not format: only the message kind defers.
	refs.G324Env(t, map[string]string{"LANG": "ko_KR.UTF-8", "TZ": "UTC"}, "darwin")
	if !isDefer("/api/refs/search?kinds=message&threadId=th") {
		t.Error("ko_KR: want a defer")
	}
	if isDefer("/api/refs/search?kinds=artifact,tool&threadId=th") {
		t.Error("ko_KR: artifact and tool need no date")
	}
	refs.G324Env(t, map[string]string{"LANG": "en_US.UTF-8", "TZ": "UTC"}, "windows")
	if !isDefer("/api/refs/search?kinds=message&threadId=th") {
		t.Error("Windows with TZ: want a defer")
	}
	refs.G324Env(t, map[string]string{"LANG": "ko_KR.UTF-8", "(user)": "en-US"}, "windows")
	if isDefer("/api/refs/search?kinds=message&threadId=th") {
		t.Error("Windows en-US: want Go's (G462)")
	}
	t.Setenv(refs.ThreadSearchEnv, "1")
	if !isDefer("/api/refs/search?kinds=tool&threadId=th") {
		t.Error("kill switch: want a defer")
	}
}

func TestG324Files(t *testing.T) {
	s, db, get := g324Setup(t)
	now := time.Date(2026, 3, 5, 0, 0, 0, 0, time.UTC)
	s.Now = func() time.Time { return now }
	tree, err := jsonx.Parse([]byte(`[
		{"name":"src","path":"src","type":"directory","children":[
			{"name":"main.go","path":"src/main.go","type":"file","size":1,"modifiedAt":"2026-03-02T00:00:00.000Z"},
			{"name":"util","path":"src/util","type":"directory","children":[
				{"name":"x.go","path":"src/util/x.go","type":"file","size":1,"modifiedAt":"2026-03-03T00:00:00.000Z"}]}]},
		{"name":"README.md","path":"README.md","type":"file","size":1,"modifiedAt":"2026-03-01T00:00:00.000Z"}]`))
	if err != nil {
		t.Fatal(err)
	}
	dotted, err := jsonx.Parse([]byte(`[
		{"name":".github","path":".github","type":"directory","children":[
			{"name":"ci.yml","path":".github/ci.yml","type":"file","size":1}]},
		{"name":".env","path":".env","type":"file","size":1},
		{"name":"README.md","path":"README.md","type":"file","size":1}]`))
	if err != nil {
		t.Fatal(err)
	}
	calls, remote := 0, false
	s.FileTree = func(_ context.Context, p string, hidden bool) ([]any, bool, error) {
		if hidden {
			return dotted.([]any), false, nil
		}
		calls++
		if remote {
			return nil, true, nil
		}
		return tree.([]any), false, nil
	}
	body, err := get("/api/refs/search?kinds=file&threadId=th")
	want := `{"query":"","results":[` +
		`{"uri":"alma://file/w1/src/util/x.go","kind":"file","id":"w1/src/util/x.go","title":"x.go","subtitle":"src/util","score":1,"meta":{"path":"src/util/x.go","isDir":false,"workspaceId":"w1","modifiedAt":"2026-03-03T00:00:00.000Z"}},` +
		`{"uri":"alma://file/w1/src/main.go","kind":"file","id":"w1/src/main.go","title":"main.go","subtitle":"src","score":1,"meta":{"path":"src/main.go","isDir":false,"workspaceId":"w1","modifiedAt":"2026-03-02T00:00:00.000Z"}},` +
		`{"uri":"alma://file/w1/README.md","kind":"file","id":"w1/README.md","title":"README.md","subtitle":"Proj","score":1,"meta":{"path":"README.md","isDir":false,"workspaceId":"w1","modifiedAt":"2026-03-01T00:00:00.000Z"}}]}`
	if err != nil || body != want {
		t.Errorf("no query:\n got %s %v\nwant %s", body, err, want)
	}
	body, err = get("/api/refs/search?kinds=file&workspaceId=w1&q=util")
	if err != nil {
		t.Fatal(err)
	}
	got := g324Brief(t, body)
	if len(got) != 2 || got[0] != "file|w1/src/util|util/|src|99" || !strings.HasPrefix(got[1], "file|w1/src/util/x.go|x.go|src/util|") {
		t.Errorf("q=util: %v", got)
	}
	if calls != 1 {
		t.Errorf("tree read %d times; the 8s cache keeps one", calls)
	}
	// A hidden file is found by its name with the dot (alma-releases#1148),
	// and the plain list, kept beside it, still leaves it out.
	for q, want := range map[string]string{
		".env":                  "file|w1/.env|.env|Proj|100",
		".github/ci":            "file|w1/.github/ci.yml|ci.yml|.github|72",
		url.QueryEscape("."):    "file|w1/.env|.env|Proj|80",
		url.QueryEscape("env"):  "",
		url.QueryEscape("../x"): "",
	} {
		body, err := get("/api/refs/search?kinds=file&workspaceId=w1&q=" + q)
		if err != nil {
			t.Fatal(err)
		}
		switch got := g324Brief(t, body); {
		case want == "" && slices.ContainsFunc(got, func(s string) bool { return strings.Contains(s, "/.") }):
			t.Errorf("q=%s lists hidden files: %v", q, got)
		case want != "" && !slices.Contains(got, want):
			t.Errorf("q=%s: %v; want %s", q, got, want)
		}
	}
	now = now.Add(9 * time.Second)
	remote = true
	if _, err := get("/api/refs/search?kinds=file&workspaceId=w1"); !errors.Is(err, httpx.ErrDefer) {
		t.Errorf("a remote tree: %v; want a defer", err)
	}
	if calls != 2 {
		t.Errorf("tree read %d times after the TTL", calls)
	}
	// A workspace on a remote host, or no FileTree: Node's.
	remote = false
	if _, err := db.Exec(`UPDATE workspaces SET remote_host_id = 'h1' WHERE id = 'w1'`); err == nil {
		if _, err := get("/api/refs/search?kinds=file&workspaceId=w1"); !errors.Is(err, httpx.ErrDefer) {
			t.Errorf("remote_host_id: %v; want a defer", err)
		}
		db.Exec(`UPDATE workspaces SET remote_host_id = NULL WHERE id = 'w1'`)
	}
	s.FileTree = nil
	if _, err := get("/api/refs/search?kinds=file&workspaceId=w1"); !errors.Is(err, httpx.ErrDefer) {
		t.Errorf("no FileTree: %v; want a defer", err)
	}
	if body, err := get("/api/refs/search?kinds=file"); err != nil || body != `{"query":"","results":[]}` {
		t.Errorf("no workspace: %s %v", body, err)
	}
}
