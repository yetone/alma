package personal

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/store"
)

func objs(t *testing.T, js string) []*jsonx.Object {
	t.Helper()
	v, err := jsonx.Parse([]byte(js))
	if err != nil {
		t.Fatal(err)
	}
	return objects(v)
}

func ids(l []*jsonx.Object) []string {
	var out []string
	for _, o := range l {
		out = append(out, str(o, "id"))
	}
	return out
}

func TestFirstLine(t *testing.T) {
	for in, want := range map[string]string{
		"## Morning brief\n\n- **3 PRs** need review":                    "Morning brief",
		"\n\n---\n> [Report](https://x.y) is ready: see `out.pdf`\nmore": "Report is ready: see out.pdf",
		"| a | b |\n|---|---|\n| 1 | 2 |":                                "a | b",
		"1. First thing\n2. second":                                      "First thing",
		"":                                                               "",
		"```\n```":                                                       "",
	} {
		if got := FirstLine(in, 200); got != want {
			t.Errorf("FirstLine(%q) = %q, want %q", in, got, want)
		}
	}
	if got := FirstLine("abcdefghij", 5); got != "abcd…" {
		t.Errorf("clip: %q", got)
	}
}

func TestParseTodayRange(t *testing.T) {
	now := time.Date(2026, 11, 25, 3, 0, 0, 0, time.UTC) // 11:00 in +08:00
	tz := 480
	rg, ok := ParseTodayRange("", 1, &tz, now)
	if !ok || isoOf(rg.From) != "2026-11-24T16:00:00.000Z" || isoOf(rg.To) != "2026-11-25T16:00:00.000Z" || !rg.Live() {
		t.Fatalf("today: %v %v %v", isoOf(rg.From), isoOf(rg.To), rg.Live())
	}
	rg, ok = ParseTodayRange("2026-11-24", 1, &tz, now)
	if !ok || isoOf(rg.From) != "2026-11-23T16:00:00.000Z" || rg.Live() {
		t.Fatalf("yesterday: %v %v", isoOf(rg.From), rg.Live())
	}
	rg, _ = ParseTodayRange("2026-11-23", 7, &tz, now)
	if isoOf(rg.From) != "2026-11-16T16:00:00.000Z" || isoOf(rg.To) != "2026-11-23T16:00:00.000Z" {
		t.Fatalf("earlier: %v %v", isoOf(rg.From), isoOf(rg.To))
	}
	if _, ok := ParseTodayRange("nope", 1, &tz, now); ok {
		t.Fatal("bad date accepted")
	}
}

func TestBuildToday(t *testing.T) {
	now := time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC)
	tz := 0
	rg, _ := ParseTodayRange("", 1, &tz, now)
	runs := objs(t, `[
		{"id":"old","kind":"routine","title":"Yesterday","status":"done","startedAt":"2026-11-24T08:00:00.000Z","completedAt":"2026-11-24T08:01:00.000Z","summary":"old news"},
		{"id":"brief","kind":"routine","title":"Morning brief","status":"done","startedAt":"2026-11-25T08:00:00.000Z","completedAt":"2026-11-25T08:02:00.000Z","summary":"## Morning brief\nThree PRs wait","reportMessageId":"m1"},
		{"id":"hb","kind":"routine","title":"Heartbeat","status":"done","startedAt":"2026-11-25T09:00:00.000Z","completedAt":"2026-11-25T09:00:10.000Z","summary":"Nothing to report"},
		{"id":"hb2","kind":"routine","title":"Heartbeat","status":"done","startedAt":"2026-11-25T09:30:00.000Z","completedAt":"2026-11-25T09:30:10.000Z","summary":"HEARTBEAT_OK"},
		{"id":"skip","kind":"routine","title":"Budget","status":"skipped","startedAt":"2026-11-25T10:00:00.000Z","completedAt":"2026-11-25T10:00:00.000Z","summary":"over budget"},
		{"id":"fail","kind":"dispatch","title":"Deploy","status":"failed","startedAt":"2026-11-25T10:10:00.000Z","completedAt":"2026-11-25T10:20:00.000Z","error":"wrangler: 401\nstack"},
		{"id":"wait","kind":"dispatch","title":"Pay invoice","status":"waiting","startedAt":"2026-11-25T10:30:00.000Z"},
		{"id":"ign","kind":"inbound","title":"Mail: promo","status":"done","startedAt":"2026-11-25T10:40:00.000Z","completedAt":"2026-11-25T10:40:01.000Z","summary":"ignored","inbound":{"source":"email","action":"ignore","interrupt":false,"reason":"promo"}},
		{"id":"herdr","kind":"dispatch","title":"herdr · hunch","status":"done","startedAt":"2026-11-25T11:00:00.000Z","completedAt":"2026-11-25T11:30:00.000Z","summary":"Clips re-recorded","herdr":{"paneId":"p1","workspaceId":"w1"}},
		{"id":"live","kind":"dispatch","title":"Still going","status":"running","startedAt":"2026-11-25T11:50:00.000Z","lastStep":"read the morning report","threadId":"t-live"},
		{"id":"live2","kind":"routine","title":"Morning brief","status":"running","startedAt":"2026-11-25T11:55:00.000Z","milestone":"Three sites checked, two to go"}
	]`)
	aps := objs(t, `[
		{"id":"a1","runId":"wait","threadId":"t9","category":"spend","action":"pay $40","summary":"Pay $40 to Acme","status":"pending","createdAt":"2026-11-25T10:31:00.000Z","messageId":"m9"},
		{"id":"a0","category":"web","action":"x","status":"denied","createdAt":"2026-11-25T10:00:00.000Z"}
	]`)
	res := BuildToday(runs, aps, rg)
	if got := ids(res.Attention); len(got) != 2 || got[0] != "approval:a1" || got[1] != "fail" {
		t.Fatalf("attention %v", got)
	}
	if got := ids(res.Items); len(got) != 2 || got[0] != "herdr" || got[1] != "brief" {
		t.Fatalf("items %v", got)
	}
	if got := ids(res.Quiet); len(got) != 4 {
		t.Fatalf("quiet %v", got)
	}
	if res.Running != 2 {
		t.Fatalf("running %d", res.Running)
	}
	// The runs still going are rows: newest first, each with where it is.
	if got := ids(res.Active); len(got) != 2 || got[0] != "live2" || got[1] != "live" {
		t.Fatalf("active %v", got)
	}
	if str(res.Active[0], "status") != "running" || str(res.Active[0], "title") != "Morning brief" ||
		str(res.Active[0], "summary") != "Three sites checked, two to go" || str(res.Active[0], "at") != "2026-11-25T11:55:00.000Z" {
		t.Fatalf("active row %s", res.Active[0])
	}
	if str(res.Active[1], "summary") != "read the morning report" || str(res.Active[1], "runThreadId") != "t-live" ||
		str(res.Active[1], "startedAt") != "2026-11-25T11:50:00.000Z" {
		t.Fatalf("active row %s", res.Active[1])
	}
	ap := res.Attention[0]
	if str(ap, "title") != "Pay invoice" || str(ap, "summary") != "Pay $40 to Acme" || str(ap, "messageId") != "m9" {
		t.Fatalf("approval row %s", ap)
	}
	if str(res.Attention[1], "summary") != "wrangler: 401" || str(res.Attention[1], "failure") != "auth" {
		t.Fatalf("failed row %s", res.Attention[1])
	}
	if s := str(res.Items[1], "summary"); s != "Three PRs wait" { // the heading only repeats the title
		t.Fatalf("brief summary %q", s)
	}
	if str(res.Items[0], "herdrPaneId") != "p1" {
		t.Fatalf("herdr row %s", res.Items[0])
	}
	// Yesterday: no live approvals, only its own run.
	y, _ := ParseTodayRange("2026-11-24", 1, &tz, now)
	res = BuildToday(runs, aps, y)
	if len(res.Attention) != 0 || len(res.Items) != 1 || res.Running != 0 || len(res.Active) != 0 {
		t.Fatalf("yesterday %v %v %d", ids(res.Attention), ids(res.Items), res.Running)
	}
}

func TestEnrichTodayKeepsRunningRowWithoutReport(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "a.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.Exec(`CREATE TABLE chat_messages (id TEXT PRIMARY KEY, thread_id TEXT, message TEXT, metadata TEXT, created_at TEXT)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO chat_messages VALUES (?, ?, ?, ?, ?)`, "old", "main",
		`{"role":"assistant","parts":[{"type":"text","text":"An earlier report"}]}`, `{}`, "2026-11-25T11:55:05.000Z"); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC)
	tz := 0
	rg, _ := ParseTodayRange("", 1, &tz, now)
	runs := objs(t, `[{"id":"live","kind":"routine","title":"Evening sweep","status":"running","threadId":"main","startedAt":"2026-11-25T11:55:00.000Z","milestone":"Three sites checked, two to go"}]`)
	res := BuildToday(runs, nil, rg)
	EnrichToday(context.Background(), db, "main", rg, res)
	if len(res.Active) != 1 {
		t.Fatalf("active %v", ids(res.Active))
	}
	o := res.Active[0]
	if o.Has("messageId") || o.Has("threadId") || o.Has("files") || str(o, "runThreadId") != "main" || str(o, "summary") != "Three sites checked, two to go" {
		t.Fatalf("running row %s", o)
	}
}

func TestEnrichToday(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "a.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.Exec(`CREATE TABLE chat_messages (id TEXT PRIMARY KEY, thread_id TEXT, message TEXT, metadata TEXT, created_at TEXT)`); err != nil {
		t.Fatal(err)
	}
	text := func(role, s string) string {
		return `{"role":"` + role + `","parts":[{"type":"text","text":"` + s + `"}]}`
	}
	for _, r := range [][5]string{
		{"u0", "main", text("user", "record the clips"), `{}`, "2026-11-25T07:00:00.000Z"},
		{"m1", "main", text("assistant", "Clips done"), `{}`, "2026-11-25T11:30:01.000Z"},
		{"f1", "main", `{"role":"assistant","parts":[]}`, `{"endResources":[{"type":"file","path":"/x/01.mp4","title":"01.mp4"}]}`, "2026-11-25T11:30:02.000Z"},
		{"f2", "main", `{"role":"assistant","parts":[]}`, `{"endResources":[{"type":"file","path":"/x/02.mp4","title":"02.mp4"}]}`, "2026-11-25T11:30:03.000Z"},
		{"m2", "main", text("assistant", "Pushed"), `{"endResources":[{"type":"file","path":"/x/03.mp4"}]}`, "2026-11-25T11:31:00.000Z"},
		{"r1", "main", text("assistant", "Brief: three PRs"), `{}`, "2026-11-25T08:01:30.000Z"},
		{"o1", "other", text("assistant", "elsewhere"), `{}`, "2026-11-25T08:01:31.000Z"},
	} {
		if _, err := db.Exec(`INSERT INTO chat_messages VALUES (?, ?, ?, ?, ?)`, r[0], r[1], r[2], r[3], r[4]); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC)
	tz := 0
	rg, _ := ParseTodayRange("", 1, &tz, now)
	runs := objs(t, `[
		{"id":"brief","kind":"routine","title":"Brief","status":"done","threadId":"main","startedAt":"2026-11-25T08:00:00.000Z","completedAt":"2026-11-25T08:01:20.000Z","summary":"Brief: three PRs"},
		{"id":"herdr","kind":"dispatch","title":"herdr","status":"done","startedAt":"2026-11-25T11:00:00.000Z","completedAt":"2026-11-25T11:30:00.000Z","summary":"Clips done","reportMessageId":"m1"}
	]`)
	res := BuildToday(runs, nil, rg)
	EnrichToday(context.Background(), db, "main", rg, res)
	h, b := res.Items[0], res.Items[1]
	if str(h, "threadId") != "main" || jsonx.MarshalString(h.Val("files")) != `[{"path":"/x/01.mp4","title":"01.mp4"},{"path":"/x/02.mp4","title":"02.mp4"}]` {
		t.Fatalf("herdr row %s", h)
	}
	if str(b, "messageId") != "r1" || b.Has("files") {
		t.Fatalf("routine in main %s", b)
	}
}

func TestGist(t *testing.T) {
	for _, c := range [][2]string{
		// A spoken opener goes; a correction keeps only what it corrected to.
		{"有条新的：Tutti 昨天...不对，今天 09:50 发来合同修改意见，需要你周五前回复。", "Tutti 今天 09:50 发来合同修改意见，需要你周五前回复。"},
		// A lead-in gives way to the first thing it introduces.
		{"今天最值得知道的几条：\n\n1. **OpenAI** 发布了新的推理模型\n2. 其它", "OpenAI 发布了新的推理模型"},
		{"有两件事需要你看一下：\n- 报销单被退回\n- 周会改期", "报销单被退回"},
		// A lone lead-in keeps its words, not its colon or dots.
		{"今天收件箱里有 3 件值得留意的事：", "今天收件箱里有 3 件值得留意的事"},
		{"Heads up: the deploy finished...", "the deploy finished"},
		{"The call is at 9pm, no wait, 10pm tonight", "The call is at 10pm tonight"},
		{"Three PRs wait for review; the sync moved to 11:00.", "Three PRs wait for review; the sync moved to 11:00."},
		{"好的", "好的"},
	} {
		if got := Gist(c[0], "", 200); got != c[1] {
			t.Errorf("Gist(%q) = %q, want %q", c[0], got, c[1])
		}
	}
	if got := Gist("# 邮件重要事项巡检\n有条新的：报销单被退回", "邮件重要事项巡检", 200); got != "报销单被退回" {
		t.Errorf("title skip: %q", got)
	}
}

func TestReadFailure(t *testing.T) {
	for _, c := range []struct {
		in, kind string
		retries  int
		reason   string
	}{
		{"[Failed after 3 retries] Failed after 3 attempts. Last error: AI_APICallError: Too Many Requests", "rateLimit", 3, "Too Many Requests"},
		{"[Failed after 2 retries] AI_RetryError: Failed after 3 attempts. Last error: AI_APICallError: Overloaded", "overloaded", 2, "Overloaded"},
		{"Failed after 3 attempts. Last error: fetch failed", "network", 3, "fetch failed"},
		{"wrangler: Authentication error [code: 10000] — the API token expired\nstack", "auth", 0, "wrangler: Authentication error [code: 10000] — the API token expired"},
		{"429 You exceeded your current quota", "quota", 0, "429 You exceeded your current quota"},
		{"邮箱没有授权，读不到收件箱", "", 0, "邮箱没有授权，读不到收件箱"},
	} {
		kind, retries, reason := ReadFailure(c.in)
		if kind != c.kind || retries != c.retries || reason != c.reason {
			t.Errorf("ReadFailure(%q) = %q, %d, %q; want %q, %d, %q", c.in, kind, retries, reason, c.kind, c.retries, c.reason)
		}
	}
}
