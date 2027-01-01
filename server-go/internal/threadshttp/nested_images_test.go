package threadshttp

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/internal/gallery"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/routetest"
)

func TestNestedToolImagesLiveCopy(t *testing.T) {
	db, reg, svc := setupB26(t)
	settled(t, db)
	svc.PublicPort, svc.DataDir = 23001, t.TempDir()
	const original = `{"id":"a","message":{"parts":[{"type":"dynamic-tool","output":{"content":[{"type":"image","mimeType":"image/webp","data":"YQ=="},{"type":"image","mimeType":"image/gif","data":"Yg=="}]}}]}}`
	shared, err := jsonx.Parse([]byte(original))
	if err != nil {
		t.Fatal(err)
	}
	var liveRows []any
	svc.OverlayLive = func(_ string, thread *jsonx.Object) bool {
		liveRows = thread.Val("messages").([]any)
		liveRows[1] = shared
		return true
	}
	got := routetest.Obj(t, reg, "GET", "/api/threads/t?tail=40", "", 200)
	m := js(got.Val("messages").([]any)[1])
	if strings.Contains(m, `"data"`) || !strings.Contains(m, `.webp"`) || !strings.Contains(m, `.gif"`) {
		t.Errorf("live row = %s", m)
	}
	svc.ThreadSync = func(_ context.Context, typ string, data any) error {
		if js(data) != m {
			t.Errorf("%s = %s, want %s", typ, js(data), m)
		}
		return nil
	}
	for _, typ := range []string{"message_added", "message_updated"} {
		svc.broadcast(context.Background(), typ, shared)
	}
	if liveRows[1] != shared || js(shared) != original {
		t.Errorf("mutated live messages: %s", js(liveRows))
	}
}

func TestNestedToolImagesMixedGallery(t *testing.T) {
	db, reg, svc := setupB26(t)
	settled(t, db)
	svc.PublicPort, svc.DataDir = 23001, t.TempDir()
	exec(t, db, `CREATE TABLE gallery_cache_meta (key TEXT PRIMARY KEY, value TEXT NOT NULL)`)
	exec(t, db, `INSERT INTO gallery_cache_meta VALUES ('schema_version', '2')`)
	exec(t, db, `ALTER TABLE gallery_images ADD COLUMN file_path TEXT`)
	flat := filepath.Join(svc.DataDir, "flat.png")
	if err := os.WriteFile(flat, []byte("flat"), 0o600); err != nil {
		t.Fatal(err)
	}
	exec(t, db, `INSERT INTO gallery_images (id, message_id, file_path) VALUES ('a-1', 'a', ?)`, flat)
	const prefix = `http://localhost:23001/api/gallery/cache/`
	const content = `"content":[{"type":"image","mimeType":"image/png","data":"YQ=="}]`
	const msg = `{"id":"a","role":"assistant","parts":[` +
		`{"type":"tool-first","output":{` + content + `}},` +
		`{"type":"file","mediaType":"image/png","url":"` + prefix + `file.png"},` +
		`{"type":"dynamic-tool","output":{` + content + `,"image_cache_file":"flat.png"}}]}`
	exec(t, db, `UPDATE chat_messages SET message = ? WHERE id = 'a'`, msg)
	want := strings.ReplaceAll(msg, `"data":"YQ=="`, `"image_url":"`+prefix+`inline-ca978112ca1bbdca.png"`)
	want = strings.Replace(want, `"image_cache_file":"flat.png"`, `"image_url":"`+prefix+`flat.png"`, 1)
	got := routetest.Obj(t, reg, "GET", "/api/threads/t?tail=40", "", 200)
	if m := js(got.Val("messages").([]any)[1].(*jsonx.Object).Val("message")); m != want {
		t.Errorf("mixed gallery row = %s, want %s", m, want)
	}
}

func TestNestedToolImagesFallback(t *testing.T) {
	db, _, svc := setupB26(t)
	settled(t, db)
	check := func(parts string) {
		t.Helper()
		msg := `{"id":"a","role":"assistant","parts":[` + parts + `]}`
		exec(t, db, `UPDATE chat_messages SET message = ? WHERE id = 'a'`, msg)
		row := svc.TurnAssistantForBroadcast(context.Background(), "a")
		if row == nil || js(row.Val("message")) != msg {
			t.Errorf("expected unchanged message %s, got %s", msg, js(row))
		}
	}
	const output = `"output":{"content":[{"type":"image","mimeType":"image/gif","data":"YQ=="}]}`
	const valid = `{"type":"tool-x",` + output + `}`
	svc.PublicPort = 23001
	check(valid) // No DataDir.
	svc.DataDir, svc.PublicPort = t.TempDir(), 0
	check(valid)
	svc.PublicPort = 23001
	check(`{"type":"tool-x","state":"input-available",` + output + `},{"type":"text",` + output + `}`)
	check(`{"type":"dynamic-tool","output":{"content":[null,` +
		`{"type":"image","mimeType":"image/png","data":""},` +
		`{"type":"image","mimeType":"image/png","data":"YQ==!"},` +
		`{"type":"image","mimeType":"image/png","data":"YR=="},` +
		`{"type":"image","mimeType":"image/png","data":"YQ\n=="},` +
		`{"type":"image","mimeType":"image/png","data":"_w=="},` +
		`{"type":"image","mimeType":"image/svg+xml","data":"YQ=="},` +
		`{"type":"file","mimeType":"image/png","data":"YQ=="}]}}`)
	// A regular file in place of the cache directory forces a write failure.
	if err := os.WriteFile(filepath.Join(svc.DataDir, "gallery_cache"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	check(valid)
}

func TestNestedToolImagesForRenderer(t *testing.T) {
	db, reg, svc := setupB26(t)
	settled(t, db) // No gallery_cache_meta table.
	svc.PublicPort, svc.DataDir = 23001, t.TempDir()
	const msg = `{"id":"a","role":"assistant","parts":[{"type":"tool-shot","state":"output-available","output":{"ok":true,"content":[{"type":"text","text":"before"},{"type":"image","mimeType":"image/png","data":"aGVsbG8=","width":3}]}},{"type":"dynamic-tool","output":{"content":[{"type":"image","mimeType":"image/jpeg","data":"d29ybGQ="}]}}]}`
	exec(t, db, `UPDATE chat_messages SET message = ? WHERE id = 'a'`, msg)
	const prefix = "http://localhost:23001/api/gallery/cache/"
	const png, jpg = "inline-2cf24dba5fb0a30e.png", "inline-486ea46224d1bb4f.jpg"
	want := strings.Replace(msg, `"data":"aGVsbG8=","width":3`, `"width":3,"image_url":"`+prefix+png+`"`, 1)
	want = strings.Replace(want, `"data":"d29ybGQ="`, `"image_url":"`+prefix+jpg+`"`, 1)
	got := routetest.Obj(t, reg, "GET", "/api/threads/t?tail=40", "", 200)
	if got.Val("messagesTotal") != float64(2) {
		t.Fatal("expected paginated response")
	}
	if m := js(got.Val("messages").([]any)[1].(*jsonx.Object).Val("message")); m != want {
		t.Errorf("tail = %s", m)
	}
	row := svc.TurnAssistantForBroadcast(context.Background(), "a")
	if row == nil || js(row.Val("message")) != want {
		t.Errorf("broadcast = %s", js(row))
	}
	gallery.RegisterCache(reg, svc.DataDir)
	for name, contents := range map[string]string{png: "hello", jpg: "world"} {
		rec, err := routetest.Do(t, reg, "GET", "/api/gallery/cache/"+name, "")
		if err != nil || rec.Code != 200 || rec.Body.String() != contents {
			t.Errorf("failed to retrieve %s from the gallery: %v, %v", name, rec, err)
		}
	}
	var stored string
	if err := db.QueryRow(`SELECT message FROM chat_messages WHERE id = 'a'`).Scan(&stored); err != nil || stored != msg {
		t.Fatalf("stored row changed: %s %v", stored, err)
	}
}
