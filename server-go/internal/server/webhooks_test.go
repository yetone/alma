package server

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/yetone/alma/server-go/internal/httpx"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/router"
	"github.com/yetone/alma/server-go/internal/routetest"
	"github.com/yetone/alma/server-go/internal/threadshttp"
	"github.com/yetone/alma/server-go/internal/webhooks"
)

func TestWebhookNoticePostsToThread(t *testing.T) {
	db := routetest.DB(t, crystalReadsSchema)
	if _, err := db.Exec(`INSERT INTO chat_threads (id, title, created_at, updated_at) VALUES ('t', 'Jobs', ?, ?)`, crTS, crTS); err != nil {
		t.Fatal(err)
	}
	s := &Server{Registry: router.New(""), db: db}
	s.early.Store(true)
	var added string
	threadshttp.Register(s.Registry, &threadshttp.Service{
		DB:         s.DB,
		Busy:       func(string) bool { return false },
		BeginWrite: func(string) (func(), bool) { return func() {}, true },
		Node: func(_ context.Context, op *jsonx.Object) (*jsonx.Object, error) {
			if op.Val("op") != "notice-added" {
				t.Errorf("unexpected bridge call: %s", jsonx.Marshal(op))
			}
			added, _ = op.Val("messageId").(string)
			return jsonx.NewObject(), nil
		},
	})
	hooks := &webhooks.Service{Path: filepath.Join(t.TempDir(), "webhooks.json"), Deliver: s.webhookDeliver(nil)}
	hooks.Register(s.Registry)
	t.Cleanup(hooks.Close)
	routetest.Want(t, s.Registry, "POST", "/api/webhooks",
		`{"name":"job","target":"notify","threadId":"t","prompt":"{{payload.title}} — {{payload.summary}}"}`, 201)
	routetest.Want(t, s.Registry, "POST", "/api/webhooks/job/test", `{"title":"Build","summary":"Done"}`, 202)
	hooks.Wait()

	var id, text string
	var notice, noContext bool
	if err := db.QueryRow(`SELECT id, json_extract(message, '$.parts[0].text'),
		json_extract(message, '$.metadata.threadNotice'), json_extract(message, '$.metadata.noContext')
		FROM chat_messages WHERE thread_id = 't'`).Scan(&id, &text, &notice, &noContext); err != nil {
		t.Fatal(err)
	}
	if added != id || text != "Build — Done" || !notice || !noContext {
		t.Fatalf("added %q, message %q: %q (notice=%v noContext=%v)", added, id, text, notice, noContext)
	}
	events := jsonx.MarshalString(routetest.Want(t, s.Registry, "GET", "/api/webhooks/events", "", 200))
	if !strings.Contains(events, `"status":"delivered"`) || !strings.Contains(events, `"threadId":"t"`) {
		t.Fatalf("delivery: %s", events)
	}
	// An accepted delivery whose fields are missing must not claim success.
	routetest.Want(t, s.Registry, "PUT", "/api/webhooks/job", `{"prompt":"{{payload.missing}}"}`, 200)
	routetest.Want(t, s.Registry, "POST", "/api/webhooks/job/test", `{}`, 202)
	hooks.Wait()
	events = jsonx.MarshalString(routetest.Want(t, s.Registry, "GET", "/api/webhooks/events", "", 200))
	if !strings.Contains(events, `"status":"failed"`) || !strings.Contains(events, "empty notice") {
		t.Fatalf("empty delivery: %s", events)
	}
	var count int
	if err := db.QueryRow(`SELECT count(*) FROM chat_messages`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("got %d messages, want one: %v", count, err)
	}
}

// Use the real webhook deliverer and internal HTTP routing, with no model
// or personal agent. Only the thread's response is scripted.
func webhookNoticeServer(reply func(id string, body *jsonx.Object) int) *Server {
	s := &Server{Registry: router.New("")}
	s.early.Store(true)
	s.Registry.Handle(http.MethodPost, "/api/threads/:threadId/notify", threadshttp.GroupB29, true,
		func(w http.ResponseWriter, r *http.Request, body []byte, _ bool) error {
			v, err := jsonx.Parse(body)
			if err != nil {
				return err
			}
			in, _ := jsonx.AsObject(v)
			status := reply(router.Param(r, "threadId"), in)
			httpx.JSON(w, r, status, map[string]any{"ok": status == 200})
			return nil
		})
	return s
}

func TestWebhookNoticeWaitsForIdle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		s := webhookNoticeServer(func(id string, body *jsonx.Object) int {
			calls++
			if id != "chat #1" || body.Val("text") != "Build finished" || body.Val("noContext") != true {
				t.Fatalf("notice to %q: %s", id, jsonx.Marshal(body))
			}
			if calls < 3 {
				return http.StatusConflict
			}
			return http.StatusOK
		})
		work := webhooks.Work{Trigger: webhooks.Trigger{Target: webhooks.TargetNotify, ThreadID: "chat #1"}, Text: "Build finished"}
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
		defer cancel()
		start := time.Now()
		thread, err := s.webhookDeliver(nil)(ctx, work)
		if err != nil || thread != "chat #1" || calls != 3 || time.Since(start) == 0 {
			t.Fatalf("delivery to %q in %d attempts: %v", thread, calls, err)
		}
	})
}

func TestWebhookNoticeStopsAtDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		s := webhookNoticeServer(func(string, *jsonx.Object) int {
			calls++
			return http.StatusConflict
		})
		ctx, cancel := context.WithTimeout(t.Context(), 2500*time.Millisecond)
		defer cancel()
		err := s.webhookNotice(ctx, "t", "hello")
		if !errors.Is(err, context.DeadlineExceeded) || calls != 2 {
			t.Fatalf("busy thread: %d attempts, %v", calls, err)
		}
	})
}

func TestWebhookNoticeDoesNotRetryOtherFailures(t *testing.T) {
	for _, status := range []int{404, 500} {
		calls := 0
		s := webhookNoticeServer(func(string, *jsonx.Object) int {
			calls++
			return status
		})
		if err := s.webhookNotice(t.Context(), "missing", "  "); err == nil || calls != 0 {
			t.Fatalf("empty notice: %d attempts, %v", calls, err)
		}
		if err := s.webhookNotice(t.Context(), "missing", "hello"); err == nil || calls != 1 {
			t.Fatalf("HTTP %d: %d attempts, %v", status, calls, err)
		}
	}
}

func TestWebhookNoticeFitsThreadLimit(t *testing.T) {
	prefix := strings.Repeat("界", 7998)
	for _, tc := range []struct{ input, want string }{
		{prefix + "👋", prefix + "👋"},
		{prefix + "👋!", prefix + "…"},
		{prefix + "!👋", prefix + "!…"},
		{prefix + "abc", prefix + "a…"},
	} {
		var got string
		s := webhookNoticeServer(func(_ string, body *jsonx.Object) int {
			got, _ = body.Val("text").(string)
			return http.StatusOK
		})
		if err := s.webhookNotice(t.Context(), "t", tc.input); err != nil || got != tc.want {
			t.Fatalf("suffix %q: got %q, %v", tc.input[len(prefix):], strings.TrimPrefix(got, prefix), err)
		}
	}
}
