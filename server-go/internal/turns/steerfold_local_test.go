package turns

import (
	"context"
	"database/sql"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/routetest"
)

// localFoldTurn is a Node-less turn with Go's queue (ids, bodies) and a
// bubble th--a: every Node call fails the test (noNodeBridge), and the
// runner has no steer_folded pusher (recThreads is none).
func localFoldTurn(t *testing.T, bubble string) (*turn, *recThreads, *sql.DB, *[]string, *[][]string) {
	t.Helper()
	db := routetest.DB(t, `CREATE TABLE chat_threads (id TEXT PRIMARY KEY, metadata TEXT);
CREATE TABLE chat_messages (id TEXT PRIMARY KEY, message TEXT, metadata TEXT, updated_at TEXT);
CREATE TABLE gallery_images (id TEXT PRIMARY KEY, message_id TEXT);`)
	ctx := context.Background()
	for _, q := range []string{
		`INSERT INTO chat_threads VALUES ('th', '{"activePath":["u1","th--a"]}')`,
		`INSERT INTO gallery_images VALUES ('g1', 'th--a')`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO chat_messages VALUES ('th--a', ?, NULL, 'old')`, bubble); err != nil {
		t.Fatal(err)
	}
	tr := nodeLessTurn(t, db, t.TempDir())
	th := &recThreads{}
	tr.r.Threads = th
	queue := []string{"s1", "s2"}
	bodies := []json.RawMessage{
		json.RawMessage(`{"id":"s1","role":"user","parts":[{"type":"text","text":"wait"}]}`),
		json.RawMessage(`{"id":"s2","role":"user","parts":[{"type":"text","text":"use Go"}]}`),
	}
	tr.r.SteerBodies = func(string) ([]string, []json.RawMessage) { return queue, bodies }
	var taken [][]string
	tr.r.SteerTake = func(thread string, ids []string) {
		if thread != "th" {
			t.Errorf("take on %s", thread)
		}
		taken = append(taken, ids)
	}
	var reindexed []string
	tr.r.RowReindex = func(_ context.Context, _ *sql.DB, id string) (bool, error) {
		reindexed = append(reindexed, id)
		return true, nil
	}
	tr.r.BroadcastRow = func(_ context.Context, id string) *jsonx.Object {
		o := jsonx.NewObject()
		o.Set("id", id)
		return o
	}
	return tr, th, db, &reindexed, &taken
}

// TestSteerFoldLocal: a Node-less turn's fold runs in Go with no Node frame —
// the queue's ids are taken, the old bubble's streaming parts settled
// (written, its gallery rows synced, reindexed, message_updated), and the
// new bubble follows the active path.
func TestSteerFoldLocal(t *testing.T) {
	tr, th, db, reindexed, taken := localFoldTurn(t,
		`{"id":"a","role":"assistant","parts":[{"type":"reasoning","text":"r","state":"streaming"},{"type":"text","text":"x","state":"streaming"},{"type":"tool-y","state":"output-available"}]}`)
	buf := captureLog(t)
	f, why := tr.foldSteersInGo()
	if f == nil {
		t.Fatalf("fold refused: %s", why)
	}
	if len(f.steers) != 2 || !strings.HasPrefix(f.storageID, "th--") || f.storageID != "th--"+f.uiMessageID {
		t.Fatalf("fold %+v", f)
	}
	if !reflect.DeepEqual(*taken, [][]string{{"s1", "s2"}}) {
		t.Fatalf("taken %v", *taken)
	}
	var ins map[string]any
	if err := json.Unmarshal(f.insert, &ins); err != nil || ins["parentId"] != "th--a" || ins["depth"] != 2.0 || ins["appendToActivePath"] != true {
		t.Fatalf("insert options %s", f.insert)
	}
	var msg, at string
	if err := db.QueryRow(`SELECT message, updated_at FROM chat_messages WHERE id = 'th--a'`).Scan(&msg, &at); err != nil {
		t.Fatal(err)
	}
	if want := `{"id":"a","role":"assistant","parts":[{"type":"reasoning","text":"r","state":"done"},{"type":"text","text":"x","state":"done"},{"type":"tool-y","state":"output-available"}]}`; msg != want || at == "old" {
		t.Fatalf("settled row %s (%s)", msg, at)
	}
	var n int
	db.QueryRow(`SELECT COUNT(*) FROM gallery_images WHERE message_id = 'th--a'`).Scan(&n)
	if n != 0 {
		t.Fatal("gallery rows of the settled bubble kept")
	}
	if !reflect.DeepEqual(*reindexed, []string{"th--a"}) {
		t.Fatalf("reindexed %v", *reindexed)
	}
	if len(th.sent) != 1 || th.sent[0].typ != "message_updated" || !strings.Contains(th.sent[0].data, `"th--a"`) {
		t.Fatalf("broadcasts %+v", th.sent)
	}
	if !strings.Contains(buf.String(), "run in Go (Node-less turn)") {
		t.Fatal(buf.String())
	}
}

func TestSteerFoldAnnotatesOnlyTheProviderCopy(t *testing.T) {
	tr, _, _, _, _ := localFoldTurn(t, `{"id":"a","role":"assistant","parts":[]}`)
	_, queued := tr.r.SteerBodies("th")
	tr.r.SteerForModel = func(_ context.Context, threadID string, body json.RawMessage) json.RawMessage {
		if threadID != "th" {
			t.Fatalf("unexpected thread %q", threadID)
		}
		return json.RawMessage(strings.Replace(string(body), `"parts":[`, `"parts":[{"type":"text","text":"note"},`, 1))
	}
	f, why := tr.foldSteersInGo()
	if f == nil || len(f.steers) != 2 {
		t.Fatalf("fold: %+v %s", f, why)
	}
	for i, text := range []string{"wait", "use Go"} {
		parts := f.steers[i].Parts
		if len(parts) != 2 || parts[0].Text != "note" || parts[1].Text != text || strings.Contains(string(queued[i]), "note") {
			t.Errorf("steer %d: model %+v, queued %s", i, parts, queued[i])
		}
	}
}

// TestSteerFoldLocalNoSettle: a bubble with nothing streaming is not
// written; one Go would not write as Node does leaves the fold undone,
// the queue untouched.
func TestSteerFoldLocalNoSettle(t *testing.T) {
	tr, th, db, _, taken := localFoldTurn(t, `{"role":"assistant","parts":[{"type":"text","text":"x","state":"done"}]}`)
	if f, why := tr.foldSteersInGo(); f == nil {
		t.Fatalf("fold refused: %s", why)
	}
	var at string
	db.QueryRow(`SELECT updated_at FROM chat_messages WHERE id = 'th--a'`).Scan(&at)
	if at != "old" || len(th.sent) != 0 || len(*taken) != 1 {
		t.Fatalf("updated %s, broadcasts %v, taken %v", at, th.sent, *taken)
	}

	tr, th, _, _, taken = localFoldTurn(t,
		`{"role":"assistant","parts":[{"type":"text","text":"x","state":"streaming"},{"type":"file","url":"data:image/png;base64,AA"}]}`)
	if f, why := tr.foldSteersInGo(); f != nil || why != "settle: images" {
		t.Fatalf("fold %v, %q", f, why)
	}
	if len(*taken) != 0 || len(th.sent) != 0 {
		t.Fatal("a refused fold took the queue")
	}

	tr, _, _, _, _ = localFoldTurn(t, `{"parts":[]}`)
	tr.r.SteerTake = nil
	if f, why := tr.foldSteersInGo(); f != nil || why != "no local take" {
		t.Fatalf("no take: %v %q", f, why)
	}
}
