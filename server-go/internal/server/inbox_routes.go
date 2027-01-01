package server

// The inbox's routes (docs/inbox.md). Every write answers with the inbox as
// it is after it, so a client never waits for the frame that says so.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/yetone/alma/server-go/internal/board"
	"github.com/yetone/alma/server-go/internal/dbrow"
	"github.com/yetone/alma/server-go/internal/httpx"
	"github.com/yetone/alma/server-go/internal/inbox"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/lead"
	"github.com/yetone/alma/server-go/internal/router"
)

const (
	inboxGroup    = "inbox"
	inboxWSPath   = "/ws/inbox"
	inboxAdoptMax = 200
	// inboxHold is how long a terminal has to draw what follows an answer.
	inboxHold = 1500 * time.Millisecond
)

func (b *inboxHub) register(r *router.Registry) {
	h := func(method, path string, do func(ctx context.Context, b *jsonx.Object) error) {
		r.Handle(method, path, inboxGroup, true, func(w http.ResponseWriter, r *http.Request, body []byte, over bool) error {
			o, ok := httpx.JSONBody(r, body, over)
			if !ok {
				httpx.JSON(w, r, http.StatusBadRequest, errorBody("invalid body"))
				return nil
			}
			// Its own context: an answer that has begun is finished though the
			// phone that sent it went to sleep.
			ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), inboxLookTime)
			defer cancel()
			err := do(ctx, o)
			b.look(ctx)
			status := http.StatusOK
			out := b.payload(ctx)
			if err != nil {
				status = http.StatusInternalServerError
				var le *lead.Error
				if errors.As(err, &le) {
					status = le.Status
				}
				out.Set("error", err.Error())
			}
			httpx.JSON(w, r, status, out)
			return nil
		})
	}
	r.Handle(http.MethodGet, "/api/inbox", inboxGroup, false, func(w http.ResponseWriter, r *http.Request, _ []byte, _ bool) error {
		b.mu.Lock()
		looked := b.looked
		b.mu.Unlock()
		if !looked {
			b.look(r.Context())
		}
		httpx.JSON(w, r, http.StatusOK, b.payload(r.Context()))
		return nil
	})
	r.Handle(http.MethodGet, "/api/inbox/item", inboxGroup, false, func(w http.ResponseWriter, r *http.Request, _ []byte, _ bool) error {
		q := r.URL.Query()
		o, err := b.detail(r.Context(), q.Get("key"), q.Get("ref"))
		if err != nil {
			status := http.StatusBadGateway
			var le *lead.Error
			if errors.As(err, &le) {
				status = le.Status
			}
			httpx.JSON(w, r, status, errorBody(err.Error()))
			return nil
		}
		httpx.JSON(w, r, http.StatusOK, o)
		return nil
	})
	r.HandleWS(inboxWSPath, inboxGroup, b.ws)
	h(http.MethodPost, "/api/inbox/answer", b.answer)
	h(http.MethodPost, "/api/inbox/dismiss", b.dismiss)
	h(http.MethodPost, "/api/inbox/later", b.later)
	h(http.MethodPost, "/api/inbox/read", b.read)
	h(http.MethodPost, "/api/inbox/card", b.card)
	h(http.MethodPost, "/api/inbox/adopt", b.adopt)
}

func errorBody(msg string) *jsonx.Object {
	o := jsonx.NewObject()
	o.Set("error", msg)
	return o
}

func inboxErr(status int, msg string) error { return &lead.Error{Status: status, Msg: msg} }

// core is what this computer's terminals are known by on others; empty
// without herdr.
func (b *inboxHub) core() string {
	if b.s.herdrSvc == nil {
		return ""
	}
	return b.s.herdrSvc.CoreID()
}

// payload is GET /api/inbox.
func (b *inboxHub) payload(ctx context.Context) *jsonx.Object {
	fresh, core := b.store.Meta(ctx, inboxAdopted) == "", b.core()
	b.mu.Lock()
	defer b.mu.Unlock()
	o := b.countsLocked()
	list := make([]any, len(b.items))
	for i := range b.items {
		list[i] = b.items[i].JSON()
	}
	o.Set("items", list)
	past := make([]any, len(b.past))
	for i := range b.past {
		past[i] = b.past[i].JSON()
	}
	o.Set("read", past)
	if core != "" {
		o.Set("core", core)
	}
	// It can say once a day what waits (inbox_daily.go): a phone that is
	// newer than its computer has nothing to set there.
	o.Set("daily", true)
	if fresh {
		// Asks one client that keeps its own list of unread chats for it.
		o.Set("adopt", true)
	}
	return o
}

func refOf(v any) (string, *lead.Ref, error) {
	s, _ := v.(string)
	p := inboxRef(s)
	if p == nil || p.ComputerID != "" {
		return "", nil, inboxErr(http.StatusBadRequest, "no such chat")
	}
	return s, p, nil
}

// inboxKeys is a body's chats: "keys", or the one "key".
func inboxKeys(o *jsonx.Object) ([]string, error) {
	list, _ := o.Val("keys").([]any)
	if v, ok := o.Get("key"); ok {
		list = append(list, v)
	}
	if len(list) == 0 || len(list) > 5000 {
		return nil, inboxErr(http.StatusBadRequest, "keys are required")
	}
	out := make([]string, 0, len(list))
	for _, v := range list {
		k, _, err := refOf(v)
		if err != nil {
			return nil, err
		}
		if !slices.Contains(out, k) {
			out = append(out, k)
		}
	}
	return out, nil
}

// kept is the question or the approval with this id, as it was asked.
func (b *inboxHub) kept(ctx context.Context, id string) (*inbox.Asked, error) {
	list, err := b.store.Asked(ctx)
	if err != nil {
		return nil, err
	}
	for i := range list {
		if list[i].ID == id {
			return &list[i], nil
		}
	}
	return nil, nil
}

var errInboxMoved = inboxErr(http.StatusConflict, "it asks something else now")

// answer sends the user's answer to what is still asked: {ref, ask, answers},
// ask being its id, answers one {selected, text} for each question. 409 when
// it was answered elsewhere, or asks something else by now.
func (b *inboxHub) answer(ctx context.Context, o *jsonx.Object) error {
	ref, p, err := refOf(o.Val("ref"))
	if err != nil {
		return err
	}
	id, _ := o.Val("ask").(string)
	if mine, err := b.answerWork(ctx, id, o.Val("answers")); mine {
		return err
	}
	if mine, err := b.answerProse(ctx, id, o.Val("answers")); mine {
		return err
	}
	a, err := b.kept(ctx, id)
	if err != nil {
		return err
	}
	if a != nil {
		ask := askOfRequest(a.Kind, a.Request)
		if ask == nil || p.Kind != "alma" || p.ThreadID != a.ThreadID {
			return errInboxMoved
		}
		answers, err := lead.ReadAnswers(ask, o.Val("answers"))
		if err != nil {
			return err
		}
		if a.Expired {
			return b.answerLate(ctx, a, ask, answers)
		}
		if err := b.h.AnswerChild(ctx, p, ask, answers); err != nil {
			return err
		}
		return b.store.DropAsked(ctx, id)
	}
	if p.Kind != "herdr" {
		return errInboxMoved
	}
	ask, err := b.h.ChildAsk(ctx, p)
	if err != nil {
		return inboxErr(http.StatusBadGateway, "could not look at the terminal: "+err.Error())
	}
	if ask == nil || ask.ID != id {
		b.readAgain(p.Pane, 0)
		return errInboxMoved
	}
	answers, err := lead.ReadAnswers(ask, o.Val("answers"))
	if err != nil {
		return err
	}
	err = b.h.AnswerChild(ctx, p, ask, answers)
	b.readAgain(p.Pane, inboxHold)
	if err != nil {
		return err
	}
	return b.store.SetMark(ctx, ref, func(m *inbox.Mark) { m.Read, m.Kept = time.Now().UnixMilli(), 0 })
}

// answerLate is the answer to a question whose turn is over: a message of the
// user's in that chat, with the question, which begins a new turn.
func (b *inboxHub) answerLate(ctx context.Context, a *inbox.Asked, ask *lead.Ask, answers []lead.AskAnswer) error {
	if a.Kind != "question" || slices.ContainsFunc(ask.Questions, func(q lead.AskQuestion) bool { return q.Secret }) {
		return inboxErr(http.StatusConflict, "it no longer waits for this answer")
	}
	if err := b.sayToAlma(ctx, a.ThreadID, lateAnswer(ask, answers)); err != nil {
		return err
	}
	return b.store.DropAsked(ctx, a.ID)
}

// sayToAlma is a message of the user's in an Alma chat.
func (b *inboxHub) sayToAlma(ctx context.Context, threadID, text string) error {
	if b.sendToRoom(ctx, threadID, text) {
		return nil
	}
	if status, out := b.h.SendAlma(ctx, threadID, text, "", "", ""); status/100 != 2 {
		msg := "the message could not be sent"
		if o, ok := jsonx.AsObject(out); ok {
			if s, ok := o.Val("error").(string); ok && s != "" {
				msg = s
			}
		}
		return inboxErr(http.StatusBadGateway, msg)
	}
	return nil
}

// lateAnswer is each question with its answer under it.
func lateAnswer(ask *lead.Ask, answers []lead.AskAnswer) string {
	var parts []string
	for i, q := range ask.Questions {
		var said []string
		for _, n := range answers[i].Selected {
			said = append(said, q.Options[n-1].Label)
		}
		if answers[i].Text != "" {
			said = append(said, answers[i].Text)
		}
		question := "> " + strings.ReplaceAll(strings.TrimSpace(q.Question), "\n", "\n> ")
		parts = append(parts, question+"\n\n"+strings.Join(said, ", "))
	}
	return strings.Join(parts, "\n\n")
}

// sendToRoom sends to a room of bots, which hears its owner through the
// clients' own frame; false for any other chat.
func (b *inboxHub) sendToRoom(ctx context.Context, threadID, text string) bool {
	if b.s.Bots == nil || !b.s.Bots.IsRoom(ctx, threadID) {
		return false
	}
	frame := map[string]any{"type": "generate_response", "data": map[string]any{
		"threadId": threadID,
		"userMessage": map[string]any{"id": dbrow.NewID(), "role": "user",
			"parts": []any{map[string]any{"type": "text", "text": text}}},
	}}
	raw, err := json.Marshal(frame)
	return err == nil && b.s.handleBotRoomSend(raw)
}

// dismiss is "won't answer": {ref, ask}. A question is declined, so its turn
// goes on; a choice on a screen stays there, and out of the inbox.
func (b *inboxHub) dismiss(ctx context.Context, o *jsonx.Object) error {
	ref, p, err := refOf(o.Val("ref"))
	if err != nil {
		return err
	}
	id, _ := o.Val("ask").(string)
	if id == "" {
		return inboxErr(http.StatusBadRequest, "ask is required")
	}
	if mine, err := b.dismissWork(ctx, id); mine {
		return err
	}
	if mine, err := b.dismissProse(ctx, id); mine {
		return err
	}
	a, err := b.kept(ctx, id)
	if err != nil {
		return err
	}
	switch {
	case a == nil && p.Kind == "herdr":
		return b.store.SetMark(ctx, ref, func(m *inbox.Mark) { m.Dismissed = id })
	case a == nil:
		return errInboxMoved
	case a.Expired:
		return b.store.DropAsked(ctx, id)
	case a.Kind != "question":
		return inboxErr(http.StatusBadRequest, "an approval is allowed or denied")
	}
	no := jsonx.NewObject()
	no.Set("action", "decline")
	if b.s.Questions == nil || !b.s.Questions.Respond(id, no) {
		return errInboxMoved
	}
	return b.store.DropAsked(ctx, id)
}

// later puts chats off, as their own lists do: {keys, until}, Unix ms, null to
// bring them back.
func (b *inboxHub) later(ctx context.Context, o *jsonx.Object) error {
	keys, err := inboxKeys(o)
	if err != nil {
		return err
	}
	now := time.Now()
	f, _ := o.Val("until").(float64)
	until := time.UnixMilli(int64(f))
	back := f <= 0 || !until.After(now)
	for _, k := range keys {
		p := inboxRef(k)
		err := b.store.SetMark(ctx, k, func(m *inbox.Mark) {
			m.Put, m.Later = 0, 0
			if !back {
				m.Put = now.UnixMilli()
				if p.Kind == "card" {
					m.Later = until.UnixMilli()
				}
			}
		})
		if err != nil {
			return err
		}
		if p.Kind == "card" {
			continue
		}
		body := jsonx.NewObject()
		var status int
		if p.Kind == "alma" {
			m := jsonx.NewObject()
			if back {
				m.Set("snoozedUntil", nil)
				m.Set("snoozedAt", nil)
				m.Set("snoozeReason", nil)
			} else {
				m.Set("snoozedUntil", until.UTC().Format(time.RFC3339))
				// To the millisecond: what was asked in the same second was put
				// off with it.
				m.Set("snoozedAt", now.UTC().Format("2006-01-02T15:04:05.000Z"))
			}
			body.Set("metadata", m)
			body.Set("skipUpdatedAt", true)
			status, _ = b.s.selfCall(ctx, http.MethodPut, threadPath(p.ThreadID, ""), body)
		} else {
			tab := b.tabOf(p.Pane)
			if tab == "" {
				return inboxErr(http.StatusNotFound, "no such chat")
			}
			body.Set("tab", tab)
			if back {
				body.Set("until", nil)
			} else {
				body.Set("until", float64(until.UnixMilli()))
			}
			status, _ = b.s.selfCall(ctx, http.MethodPut, "/api/herdr/later", body)
		}
		if status/100 != 2 {
			return inboxErr(http.StatusBadGateway, "it could not be put off")
		}
	}
	return nil
}

func (b *inboxHub) tabOf(pane string) string {
	if b.s.herdrSvc != nil {
		list, _ := b.s.herdrSvc.InboxPanes()
		for i := range list {
			if list[i].ID == pane {
				return list[i].Tab
			}
		}
	}
	return ""
}

// read marks chats as read, or with unread as not: {keys, seen?, unread?, at?}.
// An Alma chat's own readAt moves with it, so every list agrees. A card or a
// pull request in the row is done with here too, unless it was only seen.
func (b *inboxHub) read(ctx context.Context, o *jsonx.Object) error {
	keys, err := inboxKeys(o)
	if err != nil {
		return err
	}
	now := time.Now().UnixMilli()
	unread := o.Val("unread") == true
	at := now
	if f, ok := o.Val("at").(float64); ok && f > 0 {
		at = min(now, int64(f))
	}
	if !unread {
		// An approval that ran out has nothing to answer: it was seen.
		for _, id := range b.seenOf(keys) {
			if err := b.store.DropAsked(ctx, id); err != nil {
				return err
			}
		}
	}
	for _, k := range keys {
		back := unread && !b.has(k)
		if back {
			if err := b.again(ctx, k); err != nil {
				return err
			}
		}
		err := b.store.SetMark(ctx, k, func(m *inbox.Mark) {
			if back {
				m.Dismissed = ""
			}
			if unread {
				m.Kept = now + 1
			} else {
				m.Read, m.Kept = max(m.Read, at), 0
			}
		})
		if err != nil {
			return err
		}
		if err := b.markWork(ctx, k, unread, o.Val("seen") == true); err != nil {
			return err
		}
		if p := inboxRef(k); p.Kind == "alma" && !unread {
			body := jsonx.NewObject()
			body.Set("at", float64(at))
			if status, _ := b.s.selfCall(ctx, http.MethodPost, threadPath(p.ThreadID, "/read"), body); status/100 != 2 && status != http.StatusNotFound {
				log.Printf("[Inbox] read of %s: %d", p.ThreadID, status)
			}
		}
	}
	return nil
}

// seenOf is the approvals that ran out in these rows, a lead's threads' too.
func (b *inboxHub) seenOf(keys []string) (ids []string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, it := range b.items {
		if !slices.Contains(keys, it.Key) {
			continue
		}
		for _, a := range it.Asks {
			if a.Expired && a.Kind == "approval" {
				ids = append(ids, a.ID)
			}
		}
	}
	return ids
}

// adopt takes over a client's own list of unread chats, once: {keys}. What
// finished before the inbox was there is known to no one else.
func (b *inboxHub) adopt(ctx context.Context, o *jsonx.Object) error {
	if b.store.Meta(ctx, inboxAdopted) != "" {
		return nil
	}
	db := b.s.DB()
	if db == nil {
		return inbox.ErrNoDB
	}
	events, err := b.store.Events(ctx)
	if err != nil {
		return err
	}
	list, _ := o.Val("keys").([]any)
	since := time.Now().Add(-inboxTakeOver).UnixMilli()
	for _, v := range list[:min(len(list), inboxAdoptMax)] {
		k, p, err := refOf(v)
		if err != nil || p.Kind != "alma" || events[k].Key != "" {
			continue
		}
		var id, ts string
		err = db.QueryRowContext(ctx, `SELECT "id", "timestamp" FROM "chat_messages" WHERE "thread_id" = ? AND "parent_tool_call_id" IS NULL
			AND json_valid("message") AND json_extract("message", '$.role') = 'assistant'
			AND NOT COALESCE(json_extract(CASE WHEN json_valid("metadata") THEN "metadata" END, '$.isCompactionIndicator'), 0)
			AND NOT COALESCE(json_extract(CASE WHEN json_valid("metadata") THEN "metadata" END, '$.isCompactionSummary'), 0)
			ORDER BY "timestamp" DESC LIMIT 1`, p.ThreadID).Scan(&id, &ts)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		if at := isoMs(ts); at >= since {
			if err := b.replied(ctx, db, p.ThreadID, id, "", at); err != nil {
				return err
			}
		}
	}
	return b.store.SetMeta(ctx, inboxAdopted, time.Now().UTC().Format(time.RFC3339))
}

// detail is what the reader shows beside the ask: the user's last words and
// the reply after them, whole. ref is one of the lead's threads, when that is
// the one that asks.
func (b *inboxHub) detail(ctx context.Context, key, ref string) (*jsonx.Object, error) {
	if ref == "" {
		ref = key
	}
	ref, p, err := refOf(ref)
	if err != nil {
		return nil, err
	}
	var you, says string
	if p.Kind == "card" {
		cards := b.cards()
		var w *board.Waiting
		if i := slices.IndexFunc(cards, func(w board.Waiting) bool { return w.ID == p.ThreadID }); i >= 0 {
			w = &cards[i]
		} else if w = b.pastCard(p.ThreadID); w == nil {
			return nil, inboxErr(http.StatusNotFound, "no such card")
		}
		you, says = w.Body, w.Reply
	} else {
		if you, says, err = b.exchange(ctx, p); err != nil {
			return nil, inboxErr(http.StatusBadGateway, "could not read the chat: "+err.Error())
		}
		if p.Kind == "herdr" {
			// Its screen may ask the next question by now, with nothing to tell so.
			b.poke()
		}
	}
	o := jsonx.NewObject()
	o.Set("key", key)
	o.Set("ref", ref)
	o.Set("you", clipRunes(you, inboxYouMax))
	o.Set("says", clipRunes(says, inboxSaysMax))
	if p.Kind != "card" {
		if pr := b.h.ChildPR(ctx, p); pr != nil {
			o.Set("pr", pr)
		}
		b.prAgain(key)
	}
	return o, nil
}

const (
	inboxDetailMessages = 12
	inboxYouMax         = 600
	inboxSaysMax        = 60_000
)

// lastExchange is the last thing the user said and what was said after it.
func lastExchange(msgs []lead.Message) (you, says string) {
	for i := len(msgs) - 1; i >= 0; i-- {
		t := strings.TrimSpace(msgs[i].Text)
		if t == "" {
			continue
		}
		if msgs[i].Role == "assistant" {
			if says == "" {
				says = t
			}
			continue
		}
		return t, says
	}
	return "", says
}

func clipRunes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return strings.TrimSpace(string(r[:n])) + "…"
}
