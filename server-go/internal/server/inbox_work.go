package server

// inbox_work.go: what waits for the user outside of any chat's own words
// (docs/inbox.md): a board's finished cards and stopped runs, a Legion's
// questions, and the pull requests the agents opened.

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/yetone/alma/server-go/internal/board"
	"github.com/yetone/alma/server-go/internal/herdr"
	"github.com/yetone/alma/server-go/internal/inbox"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/lead"
	"github.com/yetone/alma/server-go/internal/legion"
)

const (
	cardKeyPrefix   = "card:"
	runAskPrefix    = "run:"
	legionAskPrefix = "legion:"

	// inboxPRTime is how long all pull requests that are due may take.
	inboxPRTime = 2 * time.Minute
	// inboxPRNone is when a finished round that has no pull request is looked
	// at once more: the answer may be one from before it was opened.
	inboxPRNone = 150 * time.Second
	// inboxPROpen is how often one that waits for the user is looked at: it may
	// be merged on the web.
	inboxPROpen = 15 * time.Minute
	// inboxPRStale is how old what is known may be when the user looks at it.
	inboxPRStale = time.Minute
	// inboxPRAgain is when one is asked for again that couldn't be read, or
	// whose checks run once more.
	inboxPRAgain = 5 * time.Minute
	// inboxShort is how long an agent may be at work before its pull request
	// and its card leave the list: it is woken by a task it left running many
	// times an hour, and the list mustn't come and go with it.
	inboxShort = 2 * time.Minute
)

// inboxPRWaits is how long to wait for checks that run, each time longer.
var inboxPRWaits = []time.Duration{time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute, 15 * time.Minute, 30 * time.Minute}

// inboxRef is a row's key read: a chat's, or "card:<id>" for a card whose chat
// is not there (any more).
func inboxRef(key string) *lead.Ref {
	if id, ok := strings.CutPrefix(key, cardKeyPrefix); ok {
		if id == "" {
			return nil
		}
		return &lead.Ref{Kind: "card", ThreadID: id}
	}
	return lead.ParseRef(key)
}

func (b *inboxHub) anyCard(id string) *board.Waiting {
	if b.s.boards == nil {
		return nil
	}
	return b.s.boards.AnyCard(id)
}

func (b *inboxHub) waitingCards() []board.Waiting {
	if b.s.boards == nil {
		return nil
	}
	return b.s.boards.Waiting()
}

func (b *inboxHub) legionAsks() []legion.Waiting {
	if b.s.legion == nil {
		return nil
	}
	return b.s.legion.Waiting()
}

func legionAskID(w *legion.Waiting) string { return legionAskPrefix + w.Op + ":" + w.Ask.ID }

// askOfLegion is a Legion's question in the shape every client draws. The
// answers a client has its own words for are named by Kind.
func askOfLegion(w *legion.Waiting) *lead.Ask {
	q := lead.AskQuestion{Question: w.Ask.Text, Custom: w.Words}
	for _, o := range w.Ask.Options {
		x := lead.AskOption{Label: o}
		if !w.Words {
			x.Kind = o
			x.Label = legionAnswers[o]
			if x.Label == "" {
				x.Label = o
			}
		}
		q.Options = append(q.Options, x)
	}
	return &lead.Ask{ID: legionAskID(w), Source: "legion", Questions: []lead.AskQuestion{q}}
}

var legionAnswers = map[string]string{
	"raise": "Raise the budget", "end": "End the operation",
	"once_more": "Once more", "withdraw": "Withdraw",
}

// runAskID changes with the run: what stops it next is another question.
func runAskID(w *board.Waiting) string {
	return runAskPrefix + w.ID + "@" + strconv.FormatInt(w.RunAt, 10)
}

func askOfRun(w *board.Waiting) *lead.Ask {
	return &lead.Ask{ID: runAskID(w), Source: "run", Title: w.Title, Questions: []lead.AskQuestion{{
		Question: w.Run,
		Options:  []lead.AskOption{{Label: "Continue", Kind: "resume"}, {Label: "Stop", Kind: "stop"}},
	}}}
}

// answerWork is answer for an ask no chat waits with: false for any other.
func (b *inboxHub) answerWork(ctx context.Context, id string, v any) (bool, error) {
	switch {
	case strings.HasPrefix(id, legionAskPrefix):
		for _, w := range b.squads() {
			if legionAskID(&w) != id {
				continue
			}
			answers, err := lead.ReadAnswers(askOfLegion(&w), v)
			if err != nil {
				return true, err
			}
			said := strings.TrimSpace(answers[0].Text)
			if said == "" {
				var picked []string
				for _, n := range answers[0].Selected {
					picked = append(picked, w.Ask.Options[n-1])
				}
				said = strings.Join(picked, ", ")
			}
			o := jsonx.NewObject()
			o.Set("op", w.Op)
			o.Set("ask", w.Ask.ID)
			o.Set("answer", said)
			_, err = b.s.legion.Answer(ctx, o)
			return true, workErr(err)
		}
		return true, errInboxMoved
	case strings.HasPrefix(id, runAskPrefix):
		for _, w := range b.cards() {
			if w.Run == "" || runAskID(&w) != id {
				continue
			}
			answers, err := lead.ReadAnswers(askOfRun(&w), v)
			if err != nil {
				return true, err
			}
			o := jsonx.NewObject()
			if slices.Contains(answers[0].Selected, 2) {
				_, err = b.s.boards.StopCardRun(w.ID, o)
			} else {
				o.Set("resume", true)
				_, err = b.s.boards.PauseCardRun(w.ID, o)
			}
			return true, workErr(err)
		}
		return true, errInboxMoved
	}
	return false, nil
}

// dismissWork is dismiss for such an ask. One that takes words is closed, so
// the commander goes on by itself; any other stays where it is, and out of the
// inbox.
func (b *inboxHub) dismissWork(ctx context.Context, id string) (bool, error) {
	switch {
	case strings.HasPrefix(id, legionAskPrefix):
		for _, w := range b.squads() {
			if legionAskID(&w) == id && w.Words {
				o := jsonx.NewObject()
				o.Set("op", w.Op)
				o.Set("ask", w.Ask.ID)
				o.Set("dismiss", true)
				_, err := b.s.legion.Answer(ctx, o)
				return true, workErr(err)
			}
		}
	case strings.HasPrefix(id, runAskPrefix):
	default:
		return false, nil
	}
	return true, b.store.SetMark(ctx, dismissKey(id), func(m *inbox.Mark) { m.Dismissed = id })
}

// dismissKey is where it is kept that the user won't answer such an ask.
func dismissKey(id string) string {
	at := strings.LastIndexByte(id, '@')
	if strings.HasPrefix(id, runAskPrefix) && at > 0 {
		return id[:at]
	}
	return id
}

// markWork is read for the card and the pull request in a row: both as they
// are in the list now.
func (b *inboxHub) markWork(ctx context.Context, key string, unread, only bool) error {
	marks := map[string]string{}
	b.mu.Lock()
	for i := range b.items {
		if it := &b.items[i]; it.Key == key {
			if it.Card != nil {
				marks[cardKeyPrefix+it.Card.ID] = it.Card.Sign()
			}
			if it.PR != nil {
				marks[key] = it.PR.Sign()
			}
		}
	}
	b.mu.Unlock()
	if unread {
		// It may be out of the list: the user takes back that it was done.
		marks = map[string]string{key: ""}
		if x := b.cardOfRow(key); x != "" {
			marks[x] = ""
		}
	}
	for k, sign := range marks {
		err := b.store.SetMark(ctx, k, func(m *inbox.Mark) {
			m.Seen = sign
			if !only {
				m.Done = sign
			}
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// cardOfRow is the mark's key of the card whose chat key is, "" for none.
func (b *inboxHub) cardOfRow(key string) string {
	for _, w := range b.cards() {
		if w.Pane != "" && herdrKey(w.Pane) == key {
			return cardKeyPrefix + w.ID
		}
	}
	return ""
}

// card is what the user says to a card in review: {id, do: "done"} accepts it,
// {do: "send", text} sends it back with a word.
func (b *inboxHub) card(_ context.Context, o *jsonx.Object) error {
	id, _ := o.Val("id").(string)
	if id == "" || b.s.boards == nil {
		return inboxErr(http.StatusBadRequest, "no such card")
	}
	in := jsonx.NewObject()
	var err error
	switch o.Val("do") {
	case "done":
		in.Set("column", "done")
		_, err = b.s.boards.UpdateCard(id, in, board.From{})
	case "send":
		in.Set("text", o.Val("text"))
		_, err = b.s.boards.SendCard(id, in, board.From{})
	default:
		return inboxErr(http.StatusBadRequest, "do is done or send")
	}
	return workErr(err)
}

// workErr is a board's or a Legion's error with the status its own page has.
func workErr(err error) error {
	switch e := err.(type) {
	case nil:
		return nil
	case *board.Error:
		return inboxErr(e.Status, e.Message)
	case *legion.Error:
		return inboxErr(e.Status, e.Msg)
	}
	return inboxErr(http.StatusBadGateway, err.Error())
}

// ── pull requests ───────────────────────────────────────────────────

// inboxPR is what is known of one chat's pull request. It is asked for when a
// round of the chat ends, never while it works.
type inboxPR struct {
	busy  bool
	round int64 // the end of the round it was looked for after
	next  int64 // when to look again; 0 for not by itself
	read  int64 // when it was last looked at
	tries int
	since int64     // when it was first seen as it is
	pr    *inbox.PR // nil: none that waits for the user
	of    int64     // the round pr was found after
}

// inboxFolder is a chat whose round ended, and where it works.
type inboxFolder struct {
	key, cwd string // cwd "" for an Alma chat: looked up
	round    int64
	done     string // the Sign the user is done with
}

// prOf is the pull request known of a chat, the end of the round it was looked
// for after, and since when it is as it is.
func (b *inboxHub) prOf(key string) (pr *inbox.PR, round, since int64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if p := b.prs[key]; p != nil {
		return p.pr, p.round, p.since
	}
	return nil, 0, 0
}

// atWork is whether an agent is at work, so that what waits of it for the
// user can wait longer; e is its event. One whose row is in the list has a
// moment first: until is when that is over, 0 for none.
func (b *inboxHub) atWork(x *herdr.InboxPane, e inbox.Event, listed bool, now int64) (at bool, until int64) {
	if x.Cut || x.Status != "working" && x.Status != "blocked" {
		return false, 0
	}
	if t := e.At + inboxShort.Milliseconds(); listed && x.Status == "working" && e.State == "working" && now < t {
		return false, t
	}
	return true, 0
}

// prSeen is that the user looked at the chat itself, its pull request with it.
func (b *inboxHub) prSeen(ctx context.Context, key string) error {
	pr, _, _ := b.prOf(key)
	if pr == nil {
		return nil
	}
	return b.store.SetMark(ctx, key, func(m *inbox.Mark) { m.Seen = pr.Sign() })
}

// prAgain has a chat's pull request looked at now: the user is at it, and it
// may have been merged on the web.
func (b *inboxHub) prAgain(key string) {
	b.mu.Lock()
	p := b.prs[key]
	due := p != nil && !p.busy && time.Now().UnixMilli()-p.read > inboxPRStale.Milliseconds()
	if due {
		p.next = 1
	}
	b.mu.Unlock()
	if due {
		b.poke()
	}
}

// lookAtPRs asks for the pull requests that are due, off the look's path, and
// says when the next one is.
func (b *inboxHub) lookAtPRs(list []inboxFolder, now int64) (again int64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	here := map[string]bool{}
	var due []inboxFolder
	for _, c := range list {
		here[c.key] = true
		p := b.prs[c.key]
		if p == nil {
			p = &inboxPR{}
			b.prs[c.key] = p
		}
		if p.busy {
			continue
		}
		if p.round != c.round {
			p.round, p.next, p.tries = c.round, now, 0
		}
		switch {
		case p.next == 0 || p.next > 1 && p.pr != nil && p.pr.Sign() == c.done:
		case p.next <= now:
			p.busy = true
			due = append(due, c)
		case again == 0 || p.next < again:
			again = p.next
		}
	}
	for key := range b.prs {
		if !here[key] {
			delete(b.prs, key)
		}
	}
	if len(due) > 0 {
		go b.readPRs(due)
	}
	return again
}

func (b *inboxHub) readPRs(due []inboxFolder) {
	ctx, cancel := context.WithTimeout(context.Background(), inboxPRTime)
	defer cancel()
	var wg sync.WaitGroup
	slots := make(chan struct{}, 4)
	for _, c := range due {
		wg.Add(1)
		go func() {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			p, cwd := lead.ParseRef(c.key), c.cwd
			if cwd == "" {
				cwd = b.h.folderOf(ctx, p)
			}
			pr, pending, ok := b.folderPR(ctx, p.Pane, cwd)
			b.prRead(c, pr, pending, ok)
		}()
	}
	wg.Wait()
	b.poke()
}

func (b *inboxHub) prRead(c inboxFolder, pr *inbox.PR, pending, ok bool) {
	now := time.Now().UnixMilli()
	b.mu.Lock()
	defer b.mu.Unlock()
	p := b.prs[c.key]
	if p == nil {
		return
	}
	if !ok || pr == nil && pending && p.pr != nil && p.of == c.round {
		// Its checks run once more, or it couldn't be read: it waits as before.
		p.busy, p.next, p.read = false, now+inboxPRAgain.Milliseconds(), now
		return
	}
	p.of = c.round
	if pr != nil && (p.pr == nil || p.pr.Sign() != pr.Sign()) {
		p.since = now
	}
	p.busy, p.pr, p.next, p.read = false, pr, 0, now
	switch {
	case pr != nil:
		p.next = now + inboxPROpen.Milliseconds()
	case pending && p.tries < len(inboxPRWaits):
		p.next = now + inboxPRWaits[p.tries].Milliseconds()
		p.tries++
	case !pending && p.tries == 0:
		p.next = now + inboxPRNone.Milliseconds()
		p.tries++
	}
}

func (b *inboxHub) prOfFolder(ctx context.Context, pane, cwd string) (pr *inbox.PR, pending, ok bool) {
	if b.s.herdrSvc == nil {
		return nil, false, true
	}
	return b.s.herdrSvc.InboxPR(ctx, pane, cwd)
}

// folders is the chats whose pull request may wait for the user: their last
// round ended in the last days, and nothing goes on in them now; until is when
// one that just began something is at work.
func (b *inboxHub) folders(events map[string]inbox.Event, marks map[string]inbox.Mark, panes map[string]*herdr.InboxPane,
	threads map[string]*inboxThread, leads map[string]string, now int64) (out []inboxFolder, until int64) {
	for key, e := range events {
		pr, round, _ := b.prOf(key)
		if e.State == "working" && pr != nil {
			e.State, e.At = "read", round
		}
		if e.State != "finished" && e.State != "read" || now-e.At > inboxTakeOver.Milliseconds() || leads[key] != "" {
			continue
		}
		p := lead.ParseRef(key)
		if p == nil {
			continue
		}
		c := inboxFolder{key: key, round: e.At, done: marks[key].Done}
		if p.Kind == "alma" {
			// Only a project's chats work in a folder of the user's.
			if t := threads[p.ThreadID]; t == nil || t.archived || t.project == "" {
				continue
			}
		} else {
			x := panes[p.Pane]
			if x == nil || x.Up != "" || x.Cwd == "" {
				continue
			}
			at, t := b.atWork(x, events[key], pr != nil, now)
			if at {
				continue
			}
			if t > 0 && (until == 0 || t < until) {
				until = t
			}
			c.cwd = x.Cwd
		}
		out = append(out, c)
	}
	return out, until
}
