package server

// The inbox (internal/inbox, docs/inbox.md): everything the user has to
// decide and everything to read, over the Alma chats, the bots and the coding
// agents. An entry is worked out from what goes on now, looked at when
// something changes, never on a timer; clients only draw it, and are told of
// a change by one small frame (inbox_changed) on /ws/threads. /ws/inbox
// carries that frame alone, for a phone that shows several computers' inboxes
// and has the chats of one of them.

import (
	"bytes"
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/yetone/alma/server-go/internal/board"
	"github.com/yetone/alma/server-go/internal/herdr"
	"github.com/yetone/alma/server-go/internal/inbox"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/lead"
	"github.com/yetone/alma/server-go/internal/legion"
	"github.com/yetone/alma/server-go/internal/mdline"
	"github.com/yetone/alma/server-go/internal/nooutput"
	"github.com/yetone/alma/server-go/internal/recovery"
	"github.com/yetone/alma/server-go/internal/smallws"
	"github.com/yetone/alma/server-go/internal/wshub"
)

const (
	// inboxLookWait gathers a burst of changes into one look.
	inboxLookWait = 200 * time.Millisecond
	// inboxSettle is how long an agent must read as blocked before its screen
	// is: a terminal redrawn reads so for a moment.
	inboxSettle   = 3 * time.Second
	inboxLookTime = 20 * time.Second
	// inboxReread is how old a screen that was read may get while others change.
	inboxReread = 5 * time.Second
	// inboxReplyWait lets the notification's own words for a reply come first.
	inboxReplyWait = 300 * time.Millisecond
	// inboxEndedFor is how long the end of a turn is its reply's time.
	inboxEndedFor = time.Minute
	// inboxMissing is how long a pane that dropped out of the snapshot keeps its
	// row though nothing says it is only away: Herdr starting again, an agent
	// that isn't recognised for a moment.
	inboxMissing = 20 * time.Second
	// inboxGone is how long what is kept of a pane outlives it.
	inboxGone = 7 * 24 * time.Hour
	// inboxTakeOver is how old an unread reply may be when the inbox first
	// hears of it.
	inboxTakeOver = 3 * 24 * time.Hour
	// inboxAdopted is the meta key of an inbox that took over the clients' own
	// lists of unread chats, once.
	inboxAdopted = "adopted"
	inboxChanged = "inbox_changed"
)

// inboxScreen is what an agent that is blocked shows, read once.
type inboxScreen struct {
	busy, read bool
	at         int64     // when it was read
	hold       int64     // not read before: it was just answered
	ask        *lead.Ask // nil: no choice in it that can be read
	text       string    // what it asks, in a line
	open       bool      // its input box shows: it is done, not asking
}

type inboxHub struct {
	s      *Server
	h      *leadHost
	store  *inbox.Store
	poke   func()
	ws     *wshub.Channel // /ws/inbox
	phones *inboxPhones
	daily  *inboxDaily
	blind  bool // under looking: the terminals could not be seen
	// panes is each agent's pane as it last was, missed when one dropped out
	// of the snapshot, was its status at the last look. All under looking.
	panes  map[string]*herdr.InboxPane
	missed map[string]int64
	was    map[string]string
	// computers is herdr's Computers, lookedAt its LookedAt; tests put others.
	computers func() ([]herdr.Computer, bool)
	lookedAt  func(pane string, at int64) bool
	// panesSeen is the hub's word that something about the terminals changed;
	// most of it (output, titles that spin) is nothing to the inbox.
	panesSeen func()

	looking sync.Mutex // one look at a time

	queueMu sync.Mutex
	queue   []func(context.Context)
	running bool

	mu      sync.Mutex
	items   []inbox.Item
	past    []inbox.Item // what the user was done with, the last first
	looked  bool
	last    string
	rev     int64
	screens map[string]*inboxScreen
	ended   map[string]int64 // thread -> when its turn was told to the clients
	// wordless is the rounds looked at again for their words (wordsWanted).
	wordless map[string]int64
	prs      map[string]*inboxPR // by the chat's key
	// What waits outside of the chats; other than in tests waitingCards,
	// legionAsks and prOfFolder.
	cards    func() []board.Waiting
	pastCard func(id string) *board.Waiting // one that waits no more
	squads   func() []legion.Waiting
	folderPR func(ctx context.Context, pane, cwd string) (pr *inbox.PR, pending, ok bool)
	carded   map[string]bool // the cards in the list as it last was
	// prose is the replies being read for what they ask, or to be read again;
	// answered the asks of those already answered here. writeProse is the tool
	// model, proseOn whether it may read replies and said a terminal's last
	// exchange; tests put others.
	prose      map[string]*inboxProse // by the chat's key
	proseSlots chan struct{}
	answered   map[string]bool
	writeProse func(ctx context.Context, prompt string) (text string, hasModel bool, err error)
	proseOn    func() bool
	said       func(ctx context.Context, pane string) (you, says string, err error)
	wake       *time.Timer
	wakeAt     int64

	closing atomic.Bool
}

func (s *Server) newInbox() *inboxHub {
	b := &inboxHub{s: s, h: &leadHost{s: s}, store: &inbox.Store{DB: s.DB}, screens: map[string]*inboxScreen{}, ended: map[string]int64{},
		panes: map[string]*herdr.InboxPane{}, missed: map[string]int64{}, was: map[string]string{}, prs: map[string]*inboxPR{},
		prose: map[string]*inboxProse{}, proseSlots: make(chan struct{}, proseAtOnce), answered: map[string]bool{}}
	b.computers = func() ([]herdr.Computer, bool) { return s.herdrSvc.Computers() }
	b.lookedAt = func(pane string, at int64) bool { return s.herdrSvc.LookedAt(pane, at) }
	b.cards, b.pastCard, b.squads, b.folderPR = b.waitingCards, b.anyCard, b.legionAsks, b.prOfFolder
	b.writeProse, b.said = s.writeProse(), b.h.herdrExchange
	b.proseOn = func() bool { return storedSettingOn(context.Background(), s.DB(), herdr.RepliesOn) }
	b.poke = later(inboxLookWait, func() {
		ctx, cancel := context.WithTimeout(context.Background(), inboxLookTime)
		defer cancel()
		b.look(ctx)
	})
	b.phones, b.daily = newInboxPhones(s), b.newDaily()
	b.ws = &wshub.Channel{Name: "inbox", Admit: s.admitWS, OnClientOpen: b.greet}
	var mark string
	b.panesSeen = later(inboxLookWait, func() {
		if s.herdrSvc == nil {
			return
		}
		if m := s.herdrSvc.InboxMark(); m != mark {
			mark = m
			b.poke()
		}
	})
	return b
}

// inboxPoke has the inbox look again: something it lists may have changed.
func (s *Server) inboxPoke() {
	if s.inbox != nil {
		s.inbox.poke()
	}
}

func (s *Server) inboxPanesSeen() {
	if s.inbox != nil {
		s.inbox.panesSeen()
	}
}

// do runs what is written down off the path of who tells it, one after the
// other: an ask is kept before it is dropped.
func (b *inboxHub) do(f func(context.Context)) {
	b.queueMu.Lock()
	defer b.queueMu.Unlock()
	b.queue = append(b.queue, f)
	if b.running {
		return
	}
	b.running = true
	go func() {
		for {
			b.queueMu.Lock()
			if len(b.queue) == 0 {
				b.running = false
				b.queueMu.Unlock()
				return
			}
			next := b.queue[0]
			b.queue = b.queue[1:]
			b.queueMu.Unlock()
			ctx, cancel := context.WithTimeout(context.Background(), inboxLookTime)
			next(ctx)
			cancel()
		}
	}()
}

func almaKey(threadID string) string { return lead.AlmaRef(threadID) }
func herdrKey(pane string) string    { return lead.HerdrRef(pane, "") }

// asked keeps a question or an approval as it is asked, and drops it once it
// is answered. One whose time ran out stays, expired; so does one that Alma
// stopping cut off (Store.Open).
func (b *inboxHub) asked(kind string, ev []byte) {
	v, err := jsonx.Parse(ev)
	if err != nil {
		return
	}
	o, ok := jsonx.AsObject(v)
	if !ok {
		return
	}
	var write func(context.Context) error
	if o.Val("type") == "show" {
		req, ok := jsonx.AsObject(o.Val("request"))
		if !ok {
			return
		}
		id, _ := req.Val("requestId").(string)
		tid, _ := req.Val("threadId").(string)
		if id == "" || tid == "" {
			return
		}
		a := inbox.Asked{ID: id, Kind: kind, ThreadID: tid, Request: jsonx.MarshalString(req), At: time.Now().UnixMilli()}
		write = func(ctx context.Context) error { return b.store.AddAsked(ctx, a) }
	} else if dec, ok := jsonx.AsObject(o.Val("decision")); ok {
		if b.closing.Load() {
			return // Alma stopping takes them back; the user didn't answer
		}
		id, _ := dec.Val("requestId").(string)
		if reason := dec.Val("reason"); reason == "timeout" || reason == "no-window" {
			write = func(ctx context.Context) error { return b.store.ExpireAsked(ctx, id) }
		} else {
			write = func(ctx context.Context) error { return b.store.DropAsked(ctx, id) }
		}
	} else {
		return
	}
	b.do(func(ctx context.Context) {
		if err := write(ctx); err != nil && !errors.Is(err, inbox.ErrNoDB) {
			log.Printf("[Inbox] %s: %v", kind, err)
		}
		b.poke()
	})
}

// frameTypeOf is the type of a /ws/threads frame, read off its first bytes:
// most frames are pieces of a reply, and none of the inbox's business.
func frameTypeOf(frame []byte) string {
	rest, ok := bytes.CutPrefix(frame, []byte(`{"type":"`))
	if !ok {
		return ""
	}
	if i := bytes.IndexByte(rest, '"'); i > 0 {
		return string(rest[:i])
	}
	return ""
}

// threadEvent hears every frame the clients get, and those of the rooms'
// lanes, which they don't.
func (b *inboxHub) threadEvent(frame []byte) {
	typ := frameTypeOf(frame)
	switch typ {
	case "generation_completed", "generation_error", "message_added", "thread_read", "thread_deleted", "thread_updated":
	default:
		return
	}
	// Who wrote a user's row: a routine, a lead's report and startup recovery
	// have theirs too.
	type meta struct {
		Source    any `json:"source"`
		Automated any `json:"automated"`
		From      any `json:"fromThreadId"`
	}
	var f struct {
		Data struct {
			ID        string          `json:"id"`
			ThreadID  string          `json:"threadId"`
			MessageID string          `json:"assistantMessageId"`
			Error     json.RawMessage `json:"error"`
			Metadata  meta            `json:"metadata"`
			Message   struct {
				Role     string `json:"role"`
				Metadata meta   `json:"metadata"`
				Parts    []struct {
					Text string `json:"text"`
				} `json:"parts"`
			} `json:"message"`
		} `json:"data"`
	}
	if json.Unmarshal(frame, &f) != nil {
		return
	}
	now, tid := time.Now().UnixMilli(), f.Data.ThreadID
	switch typ {
	case "generation_completed", "generation_error":
		if tid == "" {
			return
		}
		b.mu.Lock()
		for id, at := range b.ended {
			if now-at > inboxEndedFor.Milliseconds() {
				delete(b.ended, id)
			}
		}
		b.ended[tid] = now
		b.mu.Unlock()
		var word string
		if json.Unmarshal(f.Data.Error, &word) != nil {
			var e struct{ Message string }
			_ = json.Unmarshal(f.Data.Error, &e)
			word = e.Message
		}
		time.AfterFunc(inboxReplyWait, func() {
			ctx, cancel := context.WithTimeout(context.Background(), inboxLookTime)
			defer cancel()
			db := b.s.DB()
			if db == nil || b.s.isRoomLane(ctx, tid) {
				return
			}
			var err error
			if typ == "generation_error" {
				err = b.failed(ctx, db, tid, word, now)
			} else if f.Data.MessageID != "" {
				err = b.replied(ctx, db, tid, f.Data.MessageID, "", now)
			}
			if err != nil && !errors.Is(err, errReplyNotifyNode) {
				log.Printf("[Inbox] thread %s: %v", tid, err)
			}
		})
		return
	case "message_added":
		if f.Data.Message.Role != "user" || !b.has(almaKey(tid)) {
			return
		}
		for _, m := range []meta{f.Data.Metadata, f.Data.Message.Metadata} {
			if source, _ := m.Source.(string); recovery.AutomatedSource(source) || m.Automated == true || m.From != nil {
				return
			}
		}
		for _, p := range f.Data.Message.Parts {
			if p.Text != "" {
				if recovery.EnvelopeText(p.Text) {
					return
				}
				break
			}
		}
		// Who writes in a chat has read it, and answered there what it asked
		// too late.
		b.do(func(ctx context.Context) {
			_ = b.store.SetMark(ctx, almaKey(tid), func(m *inbox.Mark) { m.Read, m.Kept = max(m.Read, now), 0 })
			_ = b.store.DropExpired(ctx, tid)
			b.poke()
		})
		return
	case "thread_deleted":
		if id := cmp.Or(f.Data.ID, tid); id != "" {
			b.do(func(ctx context.Context) {
				_ = b.store.Forget(ctx, almaKey(id), id)
				b.poke()
			})
		}
		return
	case "thread_updated":
		if !b.has(almaKey(f.Data.ID)) {
			return
		}
	}
	b.poke()
}

func (b *inboxHub) has(key string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	for i := range b.items {
		if b.items[i].Key == key {
			return true
		}
	}
	return false
}

// ours reports whether what a chat says is news here: the rules of its
// notification (replyNotifyGo), whether or not a phone is paired. main is the
// bot's own conversation.
func (b *inboxHub) ours(ctx context.Context, db *sql.DB, threadID string) (ok, main bool, err error) {
	skip, main, err := b.s.personalReplyNotify(ctx, threadID)
	if err == nil && skip {
		return false, main, nil
	}
	if b.s.sideChats.Has(threadID) || b.s.isLeadChildThread(ctx, db, threadID) {
		return false, main, nil
	}
	var one int
	err = db.QueryRowContext(ctx, `SELECT 1 FROM channel_mappings WHERE thread_id = ? AND COALESCE(attached, 0) = 0 LIMIT 1`, threadID).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return true, main, nil
	}
	return false, main, err
}

// saidInItsChat reports whether threadID is the hidden chat a routine runs in
// for another chat: what it answers is posted there word for word, and that is
// the one row to read (GitHub: alma-releases#1200). A run that fails posts
// nothing, so its own row stays (failed).
func saidInItsChat(ctx context.Context, db *sql.DB, threadID string) (bool, error) {
	var meta sql.NullString
	err := db.QueryRowContext(ctx, `SELECT "metadata" FROM "chat_threads" WHERE "id" = ?`, threadID).Scan(&meta)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	v, err := jsonx.Parse([]byte(meta.String))
	if err != nil {
		return false, nil
	}
	m, ok := jsonx.AsObject(v)
	return ok && jsonx.Truthy(m.Val("isCron")) && jsonx.Truthy(m.Val("cronFor")), nil
}

// replied notes a finished reply. at is when the clients were told, 0 for not
// known: one that has the chat open says that it is read right after, and that
// has to be later than this.
func (b *inboxHub) replied(ctx context.Context, db *sql.DB, threadID, messageID, overview string, at int64) error {
	was, err := b.store.Event(ctx, almaKey(threadID))
	if err != nil {
		return err
	}
	if was.MessageID == messageID && overview == "" {
		return nil // told twice: by its turn and by its notification
	}
	if at == 0 {
		if at, err = b.toldAt(ctx, db, threadID, messageID); err != nil {
			return err
		}
	}
	ok, main, err := b.ours(ctx, db, threadID)
	if err != nil || !ok {
		return err
	}
	if sent, err := saidInItsChat(ctx, db, threadID); err != nil || sent {
		return err
	}
	if silent, err := silentReply(ctx, db, messageID); err != nil || silent {
		return err
	}
	preview := mdline.All(overview)
	if preview == "" {
		text, err := replyText(ctx, db, messageID)
		if err != nil {
			return err
		}
		preview = mdline.Opening(text)
	}
	if preview = previewClamp(preview); preview == "" || nooutput.IsWholeSentinel(preview) {
		return nil
	}
	if main {
		if of, err := b.s.personalRepeatOf(ctx, threadID, messageID); err == nil && of != "" {
			return nil
		}
	}
	return b.happened(ctx, inbox.Event{Key: almaKey(threadID), State: "finished", At: at, MessageID: messageID, Preview: preview})
}

// failed notes a turn that ended in an error.
func (b *inboxHub) failed(ctx context.Context, db *sql.DB, threadID, word string, at int64) error {
	ok, _, err := b.ours(ctx, db, threadID)
	if err != nil || !ok {
		return err
	}
	return b.happened(ctx, inbox.Event{Key: almaKey(threadID), State: "failed", At: at, Preview: previewClamp(collapseJS(firstParagraph(word)))})
}

func (b *inboxHub) happened(ctx context.Context, e inbox.Event) error {
	if err := b.store.SetEvent(ctx, e); err != nil {
		return err
	}
	b.poke()
	return nil
}

// toldAt is when the clients got a reply that no turn just ended with: a
// room's, or a routine's post.
func (b *inboxHub) toldAt(ctx context.Context, db *sql.DB, threadID, messageID string) (int64, error) {
	now := time.Now().UnixMilli()
	b.mu.Lock()
	at := b.ended[threadID]
	b.mu.Unlock()
	if at > 0 && now-at < inboxEndedFor.Milliseconds() {
		return at, nil
	}
	var ts sql.NullString
	err := db.QueryRowContext(ctx, `SELECT "timestamp" FROM "chat_messages" WHERE "id" = ?`, messageID).Scan(&ts)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	if at = isoMs(ts.String); at > 0 && at <= now && now-at < inboxEndedFor.Milliseconds() {
		return at, nil
	}
	return now, nil
}

// inboxThread is what a row says of an Alma chat.
type inboxThread struct {
	title, project       string
	readAt               int64
	snoozedAt, snoozedTo int64
	archived             bool
}

func isoMs(v any) int64 {
	s, _ := v.(string)
	if s == "" {
		return 0
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return 0
	}
	return t.UnixMilli()
}

func (b *inboxHub) threads(ctx context.Context, db *sql.DB, ids map[string]bool) (map[string]*inboxThread, error) {
	out := map[string]*inboxThread{}
	for id := range ids {
		var title, meta, ws sql.NullString
		var temp sql.NullInt64
		err := db.QueryRowContext(ctx, `SELECT t."title", t."metadata", w."name", w."is_temporary" FROM "chat_threads" t
			LEFT JOIN "workspaces" w ON w."id" = t."workspace_id" WHERE t."id" = ?`, id).Scan(&title, &meta, &ws, &temp)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		t := &inboxThread{title: strings.TrimSpace(title.String)}
		if temp.Int64 == 0 {
			t.project = ws.String
		}
		if v, err := jsonx.Parse([]byte(meta.String)); err == nil {
			if m, ok := jsonx.AsObject(v); ok {
				if f, ok := m.Val("readAt").(float64); ok {
					t.readAt = int64(f)
				}
				t.snoozedAt, t.snoozedTo = isoMs(m.Val("snoozedAt")), isoMs(m.Val("snoozedUntil"))
				t.archived = m.Val("gtdStatus") == "archived"
			}
		}
		out[id] = t
	}
	return out, nil
}

// bots is the bots' own chats and rooms by thread, with the name each goes by.
func (b *inboxHub) bots(ctx context.Context, db *sql.DB) map[string]string {
	out := map[string]string{}
	add := func(q string) {
		rows, err := db.QueryContext(ctx, q)
		if err != nil {
			return
		}
		defer rows.Close()
		for rows.Next() {
			var id, name string
			if rows.Scan(&id, &name) == nil && id != "" {
				out[id] = name
			}
		}
	}
	add(`SELECT dm_thread_id, name FROM bots WHERE COALESCE(dm_thread_id, '') != ''`)
	add(`SELECT thread_id, title FROM bot_rooms`)
	return out
}

// askOfRequest is a kept question or approval as the clients draw it.
func askOfRequest(kind, request string) *lead.Ask {
	v, err := jsonx.Parse([]byte(request))
	if err != nil {
		return nil
	}
	r, ok := jsonx.AsObject(v)
	if !ok {
		return nil
	}
	if kind == "approval" {
		return askOfApproval(r)
	}
	return askOfQuestion(r)
}

// askLine is what an ask says in a row.
func askLine(a *lead.Ask) string {
	if a == nil {
		return ""
	}
	first := func(list ...string) string {
		for _, s := range list {
			if s = collapseJS(s); s != "" {
				return previewClamp(s)
			}
		}
		return ""
	}
	q := ""
	if len(a.Questions) > 0 {
		q = a.Questions[0].Question
	}
	if a.Source == "question" {
		return first(q, a.Title)
	}
	if a.Source == "approval" {
		return first(a.Detail, a.Code, a.Title)
	}
	return first(q, a.Title, a.Detail)
}

// pendingAsks is the requests that wait now, by id.
func (b *inboxHub) pendingAsks() map[string]bool {
	out := map[string]bool{}
	add := func(list []any) {
		for _, v := range list {
			if r, ok := jsonx.AsObject(v); ok {
				if id, ok := r.Val("requestId").(string); ok {
					out[id] = true
				}
			}
		}
	}
	if b.s.Questions != nil {
		add(b.s.Questions.Pending())
	}
	if b.s.Approvals != nil {
		add(b.s.Approvals.Pending())
	}
	return out
}

// look works the entries out, and tells the clients when they changed.
func (b *inboxHub) look(ctx context.Context) {
	b.looking.Lock()
	defer b.looking.Unlock()
	items, past, wake, err := b.collect(ctx)
	if err != nil {
		if !errors.Is(err, inbox.ErrNoDB) && ctx.Err() == nil {
			log.Printf("[Inbox] look: %v", err)
		}
		return
	}
	inbox.Sort(items)
	list := make([]any, len(items))
	for i := range items {
		list[i] = items[i].JSON()
	}
	now := jsonx.MarshalString(list)
	for i := range past { // not its title: a terminal's changes all the time
		now += "\n" + past[i].Key + "@" + strconv.FormatInt(past[i].ReadAt, 10) + strconv.FormatBool(past[i].Back)
	}
	b.mu.Lock()
	changed := !b.looked || now != b.last
	first, before := !b.looked, b.items
	b.items, b.past, b.last, b.looked = items, past, now, true
	if changed {
		b.rev++
	}
	b.wakeLocked(wake)
	data := b.countsLocked()
	b.mu.Unlock()
	if !changed {
		return
	}
	b.phones.changed(before, items, b.blind, b.core())
	b.ws.Broadcast(smallws.Frame(inboxChanged, data, time.Now()), nil)
	if !(first && len(items) == 0) && b.s.Threads != nil {
		_ = b.s.Threads.Broadcast(ctx, inboxChanged, json.RawMessage(jsonx.Marshal(data)), nil)
	}
}

// greet tells a client that connects to /ws/inbox how the inbox stands: what
// changed while it was away sent it no frame.
func (b *inboxHub) greet(c *wshub.Client) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.looked {
		c.Send(smallws.Frame(inboxChanged, b.countsLocked(), time.Now()))
	} else {
		b.poke()
	}
	return nil
}

// wakeLocked looks again at at, when something put off comes back.
func (b *inboxHub) wakeLocked(at int64) {
	if at == b.wakeAt {
		return
	}
	if b.wake != nil {
		b.wake.Stop()
		b.wake = nil
	}
	if b.wakeAt = at; at > 0 && !b.closing.Load() {
		b.wake = time.AfterFunc(time.Until(time.UnixMilli(at))+50*time.Millisecond, b.poke)
	}
}

func (b *inboxHub) countsLocked() *jsonx.Object {
	decide, review, put := inbox.Counts(b.items)
	o := jsonx.NewObject()
	o.Set("rev", float64(b.rev))
	o.Set("decide", float64(decide))
	o.Set("review", float64(review))
	o.Set("later", float64(put))
	return o
}

func (b *inboxHub) collect(ctx context.Context) (items, past []inbox.Item, wake int64, err error) {
	db := b.s.DB()
	if db == nil {
		return nil, nil, 0, inbox.ErrNoDB
	}
	events, err := b.store.Events(ctx)
	if err != nil {
		return nil, nil, 0, err
	}
	marks, err := b.store.Marks(ctx)
	if err != nil {
		return nil, nil, 0, err
	}
	kept, err := b.store.Asked(ctx)
	if err != nil {
		return nil, nil, 0, err
	}
	proses, err := b.store.Proses(ctx)
	if err != nil {
		return nil, nil, 0, err
	}
	now := time.Now().UnixMilli()
	soon := func(at int64) {
		if at > now && (wake == 0 || at < wake) {
			wake = at
		}
	}

	panes := map[string]*herdr.InboxPane{}
	if b.s.herdrSvc != nil {
		list, ok := b.s.herdrSvc.InboxPanes()
		b.blind = !ok
		var until int64
		panes, until = b.hold(list, ok, now)
		soon(until)
		if ok {
			if err := b.rounds(ctx, marks, panes, events, now); err != nil {
				return nil, nil, 0, err
			}
			again := b.lookAtScreens(panes, events, now)
			soon(again)
		}
	}
	if marks, err = b.store.Marks(ctx); err != nil { // rounds may have set some
		return nil, nil, 0, err
	}
	cards, squads := b.cards(), b.squads()
	if b.blind {
		// Where a card's chat is can't be told yet.
		cards = slices.DeleteFunc(cards, func(w board.Waiting) bool { return w.Pane != "" && panes[w.Pane] == nil })
	}

	leads := map[string]string{}
	if b.s.leads != nil {
		leads = b.s.leads.Leads()
	}
	// chain is ref with everything over it: the thread, its lead, that lead's
	// lead. The last is the one conversation the user has them all in.
	chain := func(ref string) []string {
		out := []string{ref}
		for {
			next := leads[ref]
			if next == "" {
				if p := lead.ParseRef(ref); p != nil && p.Kind == "herdr" && p.ComputerID == "" && panes[p.Pane] != nil && panes[p.Pane].Up != "" {
					next = herdrKey(panes[p.Pane].Up)
				}
			}
			// Two leads can be on each other's list.
			if next == "" || slices.Contains(out, next) {
				return out
			}
			if p := lead.ParseRef(next); p == nil || p.ComputerID != "" || p.Kind == "herdr" && panes[p.Pane] == nil {
				return out // the lead is not here (any more)
			}
			out = append(out, next)
			ref = next
		}
	}

	pasts, err := b.store.Pasts(ctx)
	if err != nil {
		return nil, nil, 0, err
	}
	need := map[string]bool{}
	want := func(ref string) {
		if p := lead.ParseRef(ref); p != nil && p.Kind == "alma" {
			need[p.ThreadID] = true
		}
	}
	pending := b.pendingAsks()
	for _, a := range kept {
		for _, ref := range chain(almaKey(a.ThreadID)) {
			want(ref)
		}
	}
	for k := range events {
		want(k)
	}
	for i := range pasts {
		want(pasts[i].Key)
	}
	for _, key := range b.listed() { // one that leaves now is kept (left)
		want(key)
	}
	for id := range panes {
		for _, ref := range chain(herdrKey(id)) {
			want(ref)
		}
	}
	for i := range squads {
		for _, ref := range chain(squads[i].Lead) {
			want(ref)
		}
	}
	threads, err := b.threads(ctx, db, need)
	if err != nil {
		return nil, nil, 0, err
	}
	bots := b.bots(ctx, db)
	folders, until := b.folders(events, marks, panes, threads, leads, now)
	soon(until)
	soon(b.lookAtPRs(folders, now))
	cardOf := map[string]*board.Waiting{}
	for i := range cards {
		cardOf[cards[i].ID] = &cards[i]
	}

	byKey := map[string]*inbox.Item{}
	var order []string
	made := func(key string, over bool) *inbox.Item {
		p := inboxRef(key)
		if p == nil || p.ComputerID != "" {
			return nil
		}
		it := &inbox.Item{Key: key}
		if p.Kind == "card" {
			w := cardOf[p.ThreadID]
			if w == nil && over {
				w = b.pastCard(p.ThreadID)
			}
			if w == nil {
				return nil
			}
			it.Source, it.Title, it.Project, it.Agent = "board", w.Title, w.Board, w.Agent
			it.BoardID, it.CardID = w.BoardID, w.ID
			if at := marks[key].Later; at > now {
				it.Later = at
			}
		} else if p.Kind == "alma" {
			t := threads[p.ThreadID]
			if t == nil {
				return nil
			}
			it.Source, it.ThreadID, it.Title, it.Project = "alma", p.ThreadID, t.title, t.project
			if name, ok := bots[p.ThreadID]; ok {
				it.Source, it.Project = "bot", ""
				if name != "" {
					it.Title = name
				}
			}
			if t.snoozedTo > now {
				it.Later = t.snoozedTo
			}
		} else {
			x := panes[p.Pane]
			if x == nil {
				return nil
			}
			it.Source, it.Pane, it.Tab, it.Workspace, it.Mesh = "herdr", x.ID, x.Tab, x.Workspace, x.Mesh
			it.Title, it.Project, it.Agent = x.Title, x.Project, x.Agent
			if x.Later > now {
				it.Later = x.Later
			}
		}
		for _, l := range leads {
			it.Lead = it.Lead || l == key
		}
		return it
	}
	row := func(key string) *inbox.Item {
		it := byKey[key]
		if it == nil {
			if it = made(key, false); it != nil {
				byKey[key] = it
				order = append(order, key)
			}
		}
		return it
	}
	name := func(ref string) string {
		p := lead.ParseRef(ref)
		if p == nil {
			return ""
		}
		if p.Kind == "alma" {
			if t := threads[p.ThreadID]; t != nil {
				return t.title
			}
			return ""
		}
		if x := panes[p.Pane]; x != nil {
			return x.Title
		}
		return ""
	}
	// add puts one ask in its row, and brings the row back from Later unless
	// it was put off with it. What a chat asked when the user marked it Done
	// is done with too.
	add := func(ref string, a inbox.Ask, kind, line string) {
		over := chain(ref)
		top := over[len(over)-1]
		if p, main := lead.ParseRef(ref), lead.ParseRef(top); p != nil && main != nil && p.Kind == "herdr" && main.Kind == "herdr" {
			if x := panes[main.Pane]; x != nil && slices.Contains(x.DoneAsked, p.Pane) {
				return
			}
		}
		it := row(top)
		if it == nil {
			return
		}
		a.Ref = ref
		// Which of the lead's threads asks, under which project's lead.
		for _, r := range over[:len(over)-1] {
			if n := name(r); n != "" {
				a.From = append([]string{n}, a.From...)
			}
		}
		if len(it.Asks) == 0 || a.At < it.At {
			it.At, it.Kind, it.Preview = a.At, kind, line
		}
		it.Group = inbox.Decide
		it.Asks = append(it.Asks, a)
		if it.Later > 0 {
			put := a.At <= marks[it.Key].Put
			if it.Source == "herdr" {
				if p := lead.ParseRef(ref); p.Kind == "herdr" {
					for _, id := range panes[it.Pane].LaterAsked {
						put = put || id == p.Pane
					}
				}
			} else if it.ThreadID != "" {
				put = put || a.At <= threads[it.ThreadID].snoozedAt
			}
			if !put {
				it.Later = 0
			}
		}
	}

	for _, a := range kept {
		if !a.Expired && !pending[a.ID] {
			continue // answered; its row goes in a moment
		}
		if threads[a.ThreadID] == nil {
			_ = b.store.DropAsked(ctx, a.ID)
			continue
		}
		// Nothing is left to allow of an approval that ran out: it is there to
		// be seen, once.
		if a.Expired && a.Kind == "approval" {
			if m := marks[almaKey(a.ThreadID)]; a.At <= max(m.Read, threads[a.ThreadID].readAt) {
				_ = b.store.DropAsked(ctx, a.ID)
				continue
			}
		}
		ask := askOfRequest(a.Kind, a.Request)
		if ask == nil {
			continue
		}
		kind := a.Kind
		if a.Expired {
			kind = "expired"
		}
		// Too late, an answer is a message in the chat: a password has no
		// place there.
		late := a.Expired && (a.Kind == "approval" || slices.ContainsFunc(ask.Questions, func(q lead.AskQuestion) bool { return q.Secret }))
		add(almaKey(a.ThreadID), inbox.Ask{ID: a.ID, Kind: a.Kind, At: a.At, Expired: a.Expired, ReadOnly: late, View: ask.JSON()}, kind, askLine(ask))
	}
	for _, id := range slices.Sorted(maps.Keys(panes)) {
		sc := b.screenOf(id)
		if sc == nil || !sc.read || sc.open {
			continue
		}
		ref := herdrKey(id)
		// One that can't be read is told from the next by when it began.
		a := inbox.Ask{ID: "screen@" + strconv.FormatInt(events[ref].At, 10), At: events[ref].At}
		if sc.ask != nil {
			a.ID, a.View = sc.ask.ID, sc.ask.JSON()
		} else {
			a.ReadOnly = true
		}
		if marks[ref].Dismissed == a.ID {
			continue
		}
		add(ref, a, "screen", sc.text)
	}
	for i := range squads {
		w := &squads[i]
		id := legionAskID(w)
		if marks[dismissKey(id)].Dismissed == id {
			continue
		}
		ask := askOfLegion(w)
		a := inbox.Ask{ID: id, Kind: "legion", At: w.Ask.At, View: ask.JSON()}
		if w.From != "" {
			a.From = []string{w.From}
		}
		add(w.Lead, a, "legion", askLine(ask))
	}
	// cardRow is the row a card is in: its chat's, while that is one the user
	// has in a list.
	carded := map[string]bool{}
	busy := func(w *board.Waiting, id string) bool {
		x := panes[id]
		if x == nil {
			return false
		}
		at, until := b.atWork(x, events[herdrKey(id)], b.carded[w.ID], now)
		soon(until)
		return at
	}
	cardRow := func(w *board.Waiting) string {
		if x := panes[w.Pane]; x != nil && x.Up == "" && leads[herdrKey(w.Pane)] == "" {
			return herdrKey(w.Pane)
		}
		return cardKeyPrefix + w.ID
	}
	for i := range cards {
		w := &cards[i]
		key := cardRow(w)
		// One of its agents asks, or goes on: that comes first.
		if id := runAskID(w); w.Run != "" && !slices.ContainsFunc(w.RunPanes, func(id string) bool { return busy(w, id) }) && marks[dismissKey(id)].Dismissed != id {
			ask := askOfRun(w)
			add(key, inbox.Ask{ID: id, Kind: "run", At: w.RunAt, View: ask.JSON()}, "run", askLine(ask))
			carded[w.ID] = true
		}
	}

	var replies []inboxReply // not read for a question yet
	for key, e := range events {
		m := marks[key]
		at, preview := e.Unread()
		if e.State == "read" && m.Kept != 0 {
			at, preview = e.At, e.Preview
		}
		if at == 0 {
			continue
		}
		p := lead.ParseRef(key)
		if p == nil {
			continue
		}
		seen := m.Read
		if p.Kind == "alma" {
			t := threads[p.ThreadID]
			if t == nil || t.archived {
				continue
			}
			seen = max(seen, t.readAt)
		} else if x := panes[p.Pane]; x == nil || x.Up != "" {
			continue
		}
		if max(at, m.Kept) <= seen || leads[key] != "" {
			continue
		}
		if it := row(key); it != nil && it.Group == "" {
			// It ends with a question, unless the agent went on since.
			if at == e.At && e.State != "failed" {
				r := inboxReply{key, at}
				if x, read := proses[key]; !read || x.At != at {
					replies = append(replies, r)
				} else if ask := askOfProse(r, x.Questions); ask != nil {
					add(key, inbox.Ask{ID: ask.ID, Kind: "question", At: at, View: ask.JSON()}, "question", askLine(ask))
					continue
				}
			}
			it.Group, it.Kind, it.At, it.Preview = inbox.Review, "reply", at, preview
			if e.State == "failed" {
				it.Kind = "failed"
			}
			if it.ThreadID != "" && at > threads[it.ThreadID].snoozedAt {
				it.Later = 0 // news since it was put off
			}
		}
	}

	// What is left when the reply was read. It is done with when it is
	// accepted or merged, or when the user says so here.
	seen := map[string]bool{}
	slices.SortStableFunc(cards, func(x, y board.Waiting) int { return cmp.Compare(y.Review, x.Review) })
	for i := range cards {
		w := &cards[i]
		key := cardRow(w)
		c := &inbox.Card{ID: w.ID, BoardID: w.BoardID, Board: w.Board, Title: w.Title, At: w.Review}
		m := marks[cardKeyPrefix+w.ID]
		if w.Review == 0 || busy(w, w.Pane) || m.Done == c.Sign() {
			continue
		}
		if it := byKey[key]; it != nil && it.Card != nil {
			key = cardKeyPrefix + w.ID // its chat went on to another card
		}
		it := row(key)
		if it == nil {
			continue
		}
		it.Card = c
		carded[w.ID] = true
		if it.Group == "" {
			it.Group, it.Kind, it.At, it.Preview = inbox.Review, "card", c.At, previewClamp(mdline.Opening(w.Reply))
			// One that lies there for long is no news on the first look either.
			seen[key] = m.Seen == c.Sign() || now-c.At > inboxGone.Milliseconds()
			if it.Later > 0 && c.At > marks[key].Put && it.Source == "board" {
				it.Later = 0
			}
		}
	}
	type opened struct {
		key   string
		at    int64
		pr    *inbox.PR
		since int64
	}
	var prs []opened
	for key := range events {
		if pr, at, since := b.prOf(key); pr != nil && marks[key].Done != pr.Sign() {
			prs = append(prs, opened{key, at, pr, since})
		}
	}
	// Several chats may stand on its branch: it is the last one's.
	slices.SortFunc(prs, func(x, y opened) int {
		return cmp.Or(cmp.Compare(y.at, x.at), cmp.Compare(x.key, y.key))
	})
	shown := map[string]bool{}
	for _, o := range prs {
		if shown[o.pr.URL] {
			continue
		}
		it := row(o.key)
		if it == nil {
			continue
		}
		shown[o.pr.URL] = true
		it.PR = o.pr
		looked := marks[o.key].Seen == o.pr.Sign()
		if t := threads[it.ThreadID]; !looked && t != nil && t.readAt > o.since {
			// Read in the chat itself, where it shows too.
			looked = true
			if err := b.store.SetMark(ctx, o.key, func(m *inbox.Mark) { m.Seen = o.pr.Sign() }); err != nil {
				return nil, nil, 0, err
			}
		}
		switch {
		case it.Group == "":
			it.Group, it.Kind, it.At = inbox.Review, "pr", o.at
			it.Preview = "#" + strconv.FormatFloat(o.pr.Number, 'f', -1, 64) + " " + o.pr.Title
			seen[o.key] = looked
		case it.Kind == "card":
			seen[o.key] = seen[o.key] && looked
		}
	}

	soon(b.readReplies(replies, now))

	b.carded = carded
	for _, k := range order {
		it := byKey[k]
		if it.Group == "" {
			continue
		}
		it.Seen = seen[k]
		slices.SortStableFunc(it.Asks, func(x, y inbox.Ask) int { return cmp.Compare(x.At, y.At) })
		// An approval nobody waits for any more is only there to be seen.
		only := len(it.Asks) > 0
		for _, a := range it.Asks {
			only = only && a.Expired && a.Kind == "approval"
		}
		if only {
			it.Group = inbox.Review
		}
		soon(it.Later)
		items = append(items, *it)
	}
	if past, err = b.left(ctx, &inboxNow{
		items: items, pasts: pasts, events: events, marks: marks, panes: panes, threads: threads, leads: leads, cards: cardOf,
		made: func(key string) *inbox.Item { return made(key, true) }, at: now,
	}); err != nil {
		return nil, nil, 0, err
	}
	return items, past, wake, nil
}

// hold is the agents' panes with those that only dropped out of sight, as
// they last were, and when to look again. The list must not empty and fill
// as a connection comes and goes: a pane stays while Herdr can't be read or
// its computer isn't connected, and else for a moment when nothing says it
// was closed.
func (b *inboxHub) hold(list []herdr.InboxPane, ok bool, now int64) (panes map[string]*herdr.InboxPane, again int64) {
	panes = map[string]*herdr.InboxPane{}
	here := map[string]bool{} // the computers something is listed of
	for i := range list {
		x := &list[i]
		panes[x.ID] = x
		here[x.Computer()] = true
	}
	var up map[string]bool // the other computers, connected or not; asked once
	known := false
	away := func(name string) bool {
		if name == "" || here[name] {
			return false
		}
		if up == nil {
			var all []herdr.Computer
			all, known = b.computers()
			up = map[string]bool{}
			for _, c := range all {
				up[c.Name] = c.Up
			}
		}
		on, added := up[name]
		return !known || added && !on
	}
	soon := func(at int64) {
		if again == 0 || at < again {
			again = at
		}
	}
	hold := inboxMissing.Milliseconds()
	for id, x := range b.panes {
		if panes[id] != nil {
			delete(b.missed, id)
			continue
		}
		if b.missed[id] == 0 {
			b.missed[id] = now
		}
		switch name := x.Computer(); {
		case !ok: // the hub says when it can be read again
		case away(name):
			// The moment counts from when it is back, which nobody says while
			// no pane of it is listed.
			b.missed[id] = now
			soon(now + hold)
		case here[name] && !b.s.herdrSvc.Listed(id), now-b.missed[id] >= hold:
			delete(b.missed, id)
			continue // closed
		default:
			soon(b.missed[id] + hold)
		}
		kept := *x
		kept.Away = true
		panes[id] = &kept
	}
	b.panes = maps.Clone(panes)
	return panes, again
}

// rounds follows the agents' rounds: one that goes from working to done has
// something to read. One that turns idle is a terminal the user looked at.
func (b *inboxHub) rounds(ctx context.Context, marks map[string]inbox.Mark, panes map[string]*herdr.InboxPane, events map[string]inbox.Event, now int64) error {
	b.mu.Lock()
	watched := b.looked
	b.mu.Unlock()
	var set []inbox.Event
	was := b.was
	b.was = map[string]string{}
	for id, x := range panes {
		if x.Away || x.Cut {
			b.was[id] = was[id]
			continue
		}
		b.was[id] = x.Status
		key := herdrKey(id)
		e, had := events[key]
		if x.Status == "done" && e.State == "read" {
			had = false
		}
		switch x.Status {
		case "working", "blocked":
			if e.State != x.Status {
				n := inbox.Event{Key: key, State: x.Status, At: now}
				n.HeldAt, n.HeldPreview = e.Unread()
				set = append(set, n)
			}
		case "done":
			if e.State == "old" {
				continue
			}
			if e.State == "finished" {
				// Its words weren't found when it ended: once more.
				if e.Preview == "" && x.Up == "" && b.wordsWanted(key, e.At) {
					set = append(set, e)
				}
				continue
			}
			n := inbox.Event{Key: key, State: "finished", At: now}
			// It ended while nobody watched: when it last wrote.
			if !had || !watched {
				if at := b.s.herdrSvc.LastWrote(id); at > 0 && at < now {
					n.At = max(at, e.At)
				}
			}
			if !had && now-n.At > inboxTakeOver.Milliseconds() {
				n.State = "old"
			}
			set = append(set, n)
		default:
			// One that turns idle was looked at. One that is idle as Alma
			// starts, or because it was put to sleep, says nothing of the
			// user: only Herdr.app's own list does.
			turned := x.Status == "idle" && !x.Asleep && slices.Contains([]string{"working", "blocked", "done"}, was[id])
			if at, _ := e.Unread(); at > 0 && !turned && !b.lookedAt(id, at) {
				continue
			}
			if x.Status == "idle" {
				if e.State == "finished" {
					e.State = "read"
					set = append(set, e)
					if err := b.prSeen(ctx, key); err != nil {
						return err
					}
					continue
				}
				if e.State == "working" || e.State == "blocked" {
					set = append(set, inbox.Event{Key: key, State: "read", At: now})
					continue
				}
				if e.State == "read" && now-max(e.At, marks[key].Kept) <= inboxTakeOver.Milliseconds() {
					continue
				}
			}
			if had {
				if err := b.store.DropEvent(ctx, key); err != nil {
					return err
				}
				delete(events, key)
			}
		}
	}
	// What each said, a few at a time: many may have ended while Alma was not
	// running.
	var wg sync.WaitGroup
	slots := make(chan struct{}, 4)
	for i := range set {
		pane := lead.ParseRef(set[i].Key).Pane
		if set[i].State != "finished" || panes[pane].Up != "" {
			continue
		}
		wg.Add(1)
		go func(e *inbox.Event) {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			e.Preview = previewClamp(mdline.Opening(b.lastSaid(ctx, pane)))
		}(&set[i])
	}
	wg.Wait()
	for _, e := range set {
		if err := b.store.SetEvent(ctx, e); err != nil {
			return err
		}
		events[e.Key] = e
	}
	// A pane that is gone. Not at once: herdr starting again has none yet.
	for key, e := range events {
		p := lead.ParseRef(key)
		if p != nil && p.Kind == "herdr" && panes[p.Pane] == nil && now-e.At > inboxGone.Milliseconds() {
			if err := b.store.Forget(ctx, key, ""); err != nil {
				return err
			}
			delete(events, key)
		}
	}
	return nil
}

// wordsWanted is whether nothing looked for the words of the round key ended at
// yet, since Alma started.
func (b *inboxHub) wordsWanted(key string, at int64) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.wordless[key] == at {
		return false
	}
	if b.wordless == nil {
		b.wordless = map[string]int64{}
	}
	b.wordless[key] = at
	return true
}

// lastSaid is an agent's last words in its latest round, "" for none.
func (b *inboxHub) lastSaid(ctx context.Context, pane string) string {
	_, says, _ := b.h.herdrExchange(ctx, pane)
	return says
}

func (b *inboxHub) screenOf(pane string) *inboxScreen {
	b.mu.Lock()
	defer b.mu.Unlock()
	if sc := b.screens[pane]; sc != nil {
		c := *sc
		return &c
	}
	return nil
}

// lookAtScreens reads what the blocked agents ask, each on its own goroutine,
// and says when one has been blocked long enough to be read.
func (b *inboxHub) lookAtScreens(panes map[string]*herdr.InboxPane, events map[string]inbox.Event, now int64) (again int64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for id := range b.screens {
		if x := panes[id]; x == nil || x.Status != "blocked" {
			delete(b.screens, id)
		}
	}
	for id, x := range panes {
		if x.Status != "blocked" || x.Quota || x.Away || x.Cut {
			continue
		}
		if at := events[herdrKey(id)].At + inboxSettle.Milliseconds(); at > now {
			if again == 0 || at < again {
				again = at
			}
			continue
		}
		sc := b.screens[id]
		if sc == nil {
			sc = &inboxScreen{}
			b.screens[id] = sc
		}
		if sc.hold > now {
			if again == 0 || sc.hold < again {
				again = sc.hold
			}
			continue
		}
		// It may ask the next of several questions without working between.
		if sc.busy || sc.read && now-sc.at < inboxReread.Milliseconds() {
			continue
		}
		sc.busy = true
		go b.readScreen(id, sc)
	}
	return again
}

func (b *inboxHub) readScreen(pane string, sc *inboxScreen) {
	ctx, cancel := context.WithTimeout(context.Background(), inboxLookTime)
	defer cancel()
	text, err := b.h.screenText(ctx, &lead.Ref{Kind: "herdr", Pane: pane})
	var ask *lead.Ask
	line, open := "", false
	if err == nil {
		if c := herdr.ReadChoice(text); c != nil {
			ask = askOfScreen(c)
			line = askLine(ask)
		} else {
			line, open = previewClamp(herdr.AlertAsk(text)), herdr.InputBoxShows(text)
		}
	}
	id := func(a *lead.Ask) string {
		if a == nil {
			return ""
		}
		return a.ID
	}
	b.mu.Lock()
	changed := !sc.read || id(sc.ask) != id(ask) || sc.text != line || sc.open != open
	sc.busy, sc.read, sc.at = false, true, time.Now().UnixMilli()
	sc.ask, sc.text, sc.open = ask, line, open
	b.mu.Unlock()
	if changed {
		b.poke()
	}
}

// readAgain reads an agent's screen afresh, after wait: it was just answered,
// or shows something else than was thought.
func (b *inboxHub) readAgain(pane string, wait time.Duration) {
	b.mu.Lock()
	b.screens[pane] = &inboxScreen{hold: time.Now().Add(wait).UnixMilli()}
	b.mu.Unlock()
	b.poke()
}

// start opens what is kept, and looks: what was asked before this start is
// asked by nobody any more.
func (b *inboxHub) start(ctx context.Context) {
	if err := b.store.Open(ctx); err != nil && !errors.Is(err, inbox.ErrNoDB) {
		log.Printf("[Inbox] open: %v", err)
	}
	b.poke()
	b.daily.changed(inboxDailyStart)
}

func (b *inboxHub) stop() {
	b.closing.Store(true)
	b.phones.stop()
	b.daily.stop()
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.wake != nil {
		b.wake.Stop()
	}
}
