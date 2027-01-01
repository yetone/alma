package threadshttp

// B29: the busy routes (PLAN.md "B29 design", step 4). With ALMA_GO_TURNS=1
// the Go registry (genreg) answers whether a thread is busy: a generation
// running, either owner, or a send Go forwarded whose prepare has not ended
// (B26 claim). These routes decide that here and leave the write to Node,
// which does it in one synchronous step with a re-check (a send Go claimed
// after this answer makes the thread busy there):
//
//	POST /api/threads/:threadId/notify   busy → 409 here; idle → Node writes
//	                                     (B30: Go writes the row, b29.go writeNotice)
//	POST /api/threads/batch-delete       Go's busy threads are skipped
//	                                     (B31: Go deletes the rows, b31.go)
//	PUT  /api/threads/:id/goal           Go's Busy decides the opening turn
//
// Without TURNS (Busy nil) every request is Node's, as before.

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"

	"github.com/yetone/alma/server-go/internal/dbrow"
	"github.com/yetone/alma/server-go/internal/httpx"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/msgtree"
	"github.com/yetone/alma/server-go/internal/router"
)

// GroupB29 is the B29 routes' kill-switch name.
const GroupB29 = "gen-b29"

// noticeMaxLength is threadNotice.ts THREAD_NOTICE_MAX_LENGTH (UTF-16 units).
const noticeMaxLength = 8000

// ClipNoticeText fits generated notices into the same UTF-16 budget as the
// notify route. Keep the last rune intact and mark a cut with an ellipsis.
func ClipNoticeText(text string) string {
	text = jsonx.TrimJS(text)
	remaining, cut := noticeMaxLength, 0
	for i, r := range text {
		if remaining > 0 {
			cut = i // the prefix before this rune still leaves room for "…"
		}
		remaining -= utf16.RuneLen(r)
		if remaining < 0 {
			return text[:cut] + "…"
		}
	}
	return text
}

func registerB29(r *router.Registry, s *Service) {
	r.Handle(http.MethodPut, "/api/threads/:id/goal", GroupB29, true, s.goalSet)
	r.Handle(http.MethodPost, "/api/threads/batch-delete", GroupB29, true, s.batchDelete)
	r.Handle(http.MethodPost, "/api/threads/:threadId/notify", GroupB29, true, s.notify)
}

// noticeText reports whether parseThreadNotice accepts the text for sure:
// it holds a character that is not whitespace in any sense (JS trim's set
// is inside unicode.IsSpace plus U+FEFF), and its UTF-16 length is in range.
// false = let Node answer (its 400, or a case only JS can judge).
func noticeText(text string) bool {
	if len(utf16.Encode([]rune(text))) > noticeMaxLength {
		return false
	}
	return strings.IndexFunc(text, func(r rune) bool { return !unicode.IsSpace(r) && r != 0xFEFF }) >= 0
}

// relay answers Node's {status, body} (a threads-rt core's result).
func relay(w http.ResponseWriter, r *http.Request, out *jsonx.Object) bool {
	status, ok := jsonInt(out.Val("status"))
	if !ok || status < 100 || status > 599 {
		return false
	}
	httpx.JSON(w, r, status, out.Val("body"))
	return true
}

func jsonInt(v any) (int, bool) {
	switch n := v.(type) {
	case float64:
		return int(n), float64(int(n)) == n
	case int:
		return n, true
	case int64:
		return int(n), true
	case json.Number:
		i, err := n.Int64()
		return int(i), err == nil
	}
	return 0, false
}

func (s *Service) threadExists(ctx context.Context, threadID string) (bool, error) {
	db, err := s.db()
	if err != nil {
		return false, err
	}
	var one int
	err = db.QueryRowContext(ctx, `SELECT 1 FROM "chat_threads" WHERE "id" = ?`, threadID).Scan(&one)
	if err != nil {
		return false, nil
	}
	return true, nil
}

func (s *Service) notify(w http.ResponseWriter, r *http.Request, body []byte, over bool) error {
	if s.Busy == nil || s.Node == nil {
		return httpx.ErrDefer
	}
	threadID := router.Param(r, "threadId")
	in, ok := jsonBody(r, body, over)
	if !ok {
		return httpx.ErrDefer
	}
	if text, ok := in.Val("text").(string); !ok || !noticeText(text) {
		return httpx.ErrDefer // Node's 400
	}
	if found, err := s.threadExists(r.Context(), threadID); err != nil || !found {
		return httpx.ErrDefer // Node's 404
	}
	if s.Busy(threadID) {
		log.Printf("[gen-b29] notify thread %s: busy in Go (409)", threadID)
		httpx.Error(w, r, http.StatusConflict, "Thread is generating")
		return nil
	}
	if s.BeginWrite != nil {
		// B30: Go writes the row. The gate decides "idle" and opens the
		// write in one step under the registry lock; a send claimed after
		// it waits in forward until end.
		end, ok := s.BeginWrite(threadID)
		if !ok {
			log.Printf("[gen-b30] notify thread %s: busy in Go (409)", threadID)
			httpx.Error(w, r, http.StatusConflict, "Thread is generating")
			return nil
		}
		defer end()
		done, err := s.writeNotice(r.Context(), w, r, threadID, in.Val("text").(string), in.Val("noContext") == true)
		if done {
			return err
		}
		log.Printf("[gen-b30] notify thread %s: Go deferred the write (%v), Node writes", threadID, err)
	}
	log.Printf("[gen-b29] notify thread %s: idle in Go, Node writes", threadID)
	out, err := s.threadsRT(r.Context(), "notify", "threadId", threadID, "body", in, "goBusy", false)
	if err != nil || !relay(w, r, out) {
		// Node may have written the row: never send it again.
		log.Printf("[gen-b29] notify thread %s: Node's write did not answer: %v", threadID, err)
		httpx.Error(w, r, http.StatusInternalServerError, "Notice failed")
	}
	return nil
}

func (s *Service) batchDelete(w http.ResponseWriter, r *http.Request, body []byte, over bool) error {
	if s.Busy == nil || s.BusyIDs == nil || s.Node == nil {
		return httpx.ErrDefer
	}
	in, ok := jsonBody(r, body, over)
	if !ok {
		return httpx.ErrDefer
	}
	// B31: Go deletes the rows itself (b31.go).
	if s.batchDeleteGo(w, r, in) {
		return nil
	}
	busy := s.BusyIDs()
	log.Printf("[gen-b29] batch delete: busy in Go [%s]", strings.Join(busy, ","))
	out, err := s.threadsRT(r.Context(), "batch-delete", "body", in, "goBusy", busy)
	if err != nil || !relay(w, r, out) {
		log.Printf("[gen-b29] batch delete: Node's delete did not answer: %v", err)
		httpx.Error(w, r, http.StatusInternalServerError, "Failed to batch delete threads: the Node bridge answered nothing")
	}
	return nil
}

func (s *Service) goalSet(w http.ResponseWriter, r *http.Request, body []byte, over bool) error {
	if s.Busy == nil || s.Node == nil {
		return httpx.ErrDefer
	}
	threadID := router.Param(r, "id")
	in, ok := jsonBody(r, body, over)
	if !ok {
		return httpx.ErrDefer
	}
	if s.goalSetGo(w, r, threadID, in) { // B31: Go writes it
		return nil
	}
	busy := s.Busy(threadID)
	state := "idle"
	if busy {
		state = "busy"
	}
	log.Printf("[gen-b29] goal thread %s: %s in Go", threadID, state)
	out, err := s.threadsRT(r.Context(), "goal-set", "threadId", threadID, "body", in, "goBusy", busy)
	if err != nil || !relay(w, r, out) {
		log.Printf("[gen-b29] goal thread %s: Node's write did not answer: %v", threadID, err)
		httpx.Error(w, r, http.StatusInternalServerError, "goal failed: the Node bridge answered nothing")
	}
	return nil
}

// noticeOK is threadNoticeCore's 200 body, keys in its order.
type noticeOK struct {
	OK           bool   `json:"ok"`
	MessageID    string `json:"messageId"`
	Deduplicated bool   `json:"deduplicated,omitempty"`
}

// writeNotice (B30) is threadNoticeCore's addMessage: the row Node would
// build (id `${threadId}--${generateId()}`, the trimmed text as one text
// part, metadata {}, slot = id, depth 0) inserted in one transaction with
// its parent read from the activePath, the path append and a re-check of
// is_generating (a turn Node started is busy there before Go hears of it).
// Node then indexes the row and broadcasts message_added (threads-rt
// notice-added). done=false: nothing was written, Node must write it.
func (s *Service) writeNotice(ctx context.Context, w http.ResponseWriter, r *http.Request, threadID, text string, noContext bool) (done bool, err error) {
	db, err := s.db()
	if err != nil {
		return false, err
	}
	ctHoldNotice(threadID, text)
	trimmed := jsonx.TrimJS(text)
	if existingID, gen, matched := noticeBurstDuplicate(ctx, db, threadID, trimmed); gen {
		return false, msgtree.ErrDefer
	} else if matched {
		log.Printf("[gen-b30] notify thread %s: burst-deduplicated identical notice (existing row %s)", threadID, existingID)
		httpx.JSON(w, r, http.StatusOK, noticeOK{OK: true, MessageID: existingID, Deduplicated: true})
		return true, nil
	}
	uiID := dbrow.NewID()
	id := threadID + "--" + uiID
	part := jsonx.NewObject()
	part.Set("type", "text")
	part.Set("text", trimmed)
	msg := jsonx.NewObject()
	msg.Set("id", uiID)
	msg.Set("role", "assistant")
	msg.Set("parts", []any{part})
	// threadNotice.ts threadNoticeMessage: the marker that makes the model
	// read the notice as a user-role message of its own (noticesForModel),
	// so the reply before it — the cached prefix — stays as it was sent.
	meta := jsonx.NewObject()
	meta.Set("threadNotice", true)
	if noContext {
		meta.Set("noContext", true)
	}
	msg.Set("metadata", meta)
	err = msgtree.Insert(ctx, db, msgtree.Request{
		ThreadID: threadID,
		Row: msgtree.Row{
			ID:       id,
			Message:  jsonx.MarshalString(msg),
			Metadata: "{}",
			SlotID:   id,
		},
		AppendToActivePath: true,
		ParentFromPath:     true,
		KeepDepth:          true,
		RequireIdle:        true,
		Role:               "assistant",
	})
	if err != nil {
		// ErrDefer, or the transaction rolled back: nothing was written.
		return false, err
	}
	log.Printf("[gen-b30] notify thread %s: Go wrote row %s", threadID, id)
	s.noticeAdded(ctx, db, threadID, id, "gen-b30")
	httpx.JSON(w, r, http.StatusOK, noticeOK{OK: true, MessageID: id})
	return true, nil
}

// ctNoticeHold (contract tests only, B30): ALMA_CT_ROW_HOLD_MS also holds an
// open notice write whose text carries ctNoticeMarker, so a test can send
// into the thread while Go's write gate is open. Unset (every real launch):
// no hold.
var ctNoticeHold = func() time.Duration {
	ms, err := strconv.Atoi(os.Getenv("ALMA_CT_ROW_HOLD_MS"))
	if err != nil || ms <= 0 {
		return 0
	}
	return time.Duration(ms) * time.Millisecond
}()

const ctNoticeMarker = "ct-hold-notice"

func ctHoldNotice(threadID, text string) {
	if ctNoticeHold == 0 || !strings.Contains(text, ctNoticeMarker) {
		return
	}
	log.Printf("[gen-b30] notify thread %s: test hold %v with the write open", threadID, ctNoticeHold)
	time.Sleep(ctNoticeHold)
}
