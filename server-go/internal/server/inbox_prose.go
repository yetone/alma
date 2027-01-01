package server

// What a reply asks in its own words. An agent often ends its turn with a
// question in plain text ("A or B? I'd take A"), and then waits as surely as
// one that asks through a tool: that reply is a decision, not something to
// read. A reply that may ask is read once by the tool model, which writes the
// question in a line and the answers it leaves open; without a tool model, or
// with Settings → Chat → Auto suggestions off, it stays something to read.
// The answer goes to the chat as the user's message.

import (
	"context"
	"errors"
	"log"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/yetone/alma/server-go/internal/herdr"
	"github.com/yetone/alma/server-go/internal/inbox"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/lazyre"
	"github.com/yetone/alma/server-go/internal/lead"
	"github.com/yetone/alma/server-go/internal/providers"
	"github.com/yetone/alma/server-go/internal/toolgen"
)

const (
	proseAskPrefix = "prose:"
	proseTail      = 1500 // characters of the reply the model reads, from its end
	proseAskTail   = 600  // and of what the user had said
	proseLook      = 700  // characters a question is looked for in
	proseTime      = 40 * time.Second
	proseCallTime  = 25 * time.Second
	proseNoModel   = 10 * time.Minute // until a tool model is looked for again
	proseAtOnce    = 3
	proseQuestions = 3
	proseOptions   = 6
	proseLineMax   = 200
	proseOptionMax = 120
)

// proseWaits is how long a reply that could not be read is left alone, each
// time; after the last it stays something to read.
var proseWaits = []time.Duration{time.Minute, 5 * time.Minute, 30 * time.Minute}

const proseSystem = `You read the end of a message that an AI agent sent to its user as it stopped working. Say whether the agent now waits for the user to decide something, and what.

"waits" is true only when the work can't go on, or can't go on the right way, until the user answers: the agent asks the user to choose between ways, to allow a next step of the work before it takes it (push, deploy, delete, merge), or for something only the user knows.

"waits" is false for anything else: a report of finished work; a polite offer to do something more that nobody asked for ("Want me to also…?", "Let me know if…"); a question the agent answers itself, asks in passing or quotes from somewhere; steps the user is told to do by themselves; a greeting or small talk. When in doubt, false.

When it waits, write "questions": at most 3, only what the user must decide.
- "question": one short line that can be understood without the message, naming what it is about. No markdown.
- "options": the answers the message leaves open, each a complete short reply the user could send as is, in the user's voice, the one the agent recommends first. Take them from the message; for a yes-or-no question write both answers. Never add a choice that the message doesn't offer. Empty when any answer is possible (a name, a number, a file).
- "multi": true only when several options can be picked together.
Write in the language of the agent's message.

Answer with JSON only: {"waits": true, "questions": [{"question": "...", "options": ["...", "..."], "multi": false}]} or {"waits": false}`

// inboxProse is a reply being read, or that could not be yet.
type inboxProse struct {
	at, next int64
	tries    int
	busy     bool
}

// inboxReply is an unread reply, by its chat and when it came.
type inboxReply struct {
	key string
	at  int64
}

func proseAskID(key string, at int64) string {
	return proseAskPrefix + key + "@" + strconv.FormatInt(at, 10)
}

// proseReply is the reply an ask's id names.
func proseReply(id string) (r inboxReply, ok bool) {
	rest, ok := strings.CutPrefix(id, proseAskPrefix)
	i := strings.LastIndexByte(rest, '@')
	if !ok || i < 0 {
		return r, false
	}
	at, err := strconv.ParseInt(rest[i+1:], 10, 64)
	return inboxReply{rest[:i], at}, err == nil
}

// writeProse asks the tool model; hasModel is false when none is set.
func (s *Server) writeProse() func(ctx context.Context, prompt string) (text string, hasModel bool, err error) {
	return func(ctx context.Context, prompt string) (string, bool, error) {
		st := &providers.Streamer{DB: s.DB}
		if s.Bridge != nil {
			st.ResolveSystemProxy = s.systemProxy
		}
		text, err := s.herdrAskCtx(ctx, &toolgen.Service{DB: s.DB, Net: st}, proseSystem, proseCallTime, prompt)
		return text, err != nil || strings.TrimSpace(text) != "", err
	}
}

var (
	proseCode  = lazyre.New("(?s)```.*?(?:```|$)")
	proseQuote = lazyre.New(`(?m)^\s*>.*$`)
	proseMark  = lazyre.New(`？|\?(?:[^\w/=&%.-]|$)`)
	proseWords = lazyre.New(`(?i)\b(?:let me know (?:which|whether|what|how)|which (?:one|option|way)|your (?:call|choice|decision|approval|go-ahead)|waiting (?:for|on) you|up to you|please (?:confirm|choose|decide|pick)|need you to|need your|tell me (?:which|whether|what|how|if)|say the word)\b` +
		`|[请請]你?(?:确认|確認|选|選|决定|決定|定夺|告诉我|告訴我|指示|回复|回覆)|等你|你[来來]?(?:定|选|選|决定|決定)|由你|需要你|听你的|聽你的|要不要|是否` +
		`|教えて|選んで|決めて|ご(?:確認|判断|指示)|お選び|(?:です|ます|しょう)か` +
		`|알려 ?주|선택해|결정해|확인해 ?주|까요`)
)

// mayAsk is whether a reply's end could be a question to the user, so that
// most replies are never read by a model.
func mayAsk(says string) bool {
	s := proseCode.ReplaceAllString(says, "\n")
	s = strings.TrimSpace(proseQuote.ReplaceAllString(s, ""))
	if n := utf8.RuneCountInString(s); n > proseLook {
		s = string([]rune(s)[n-proseLook:])
	}
	return proseMark.MatchString(s) || proseWords.MatchString(s)
}

func prosePrompt(you, says string) string {
	tail := func(s string, n int) string {
		s = strings.TrimSpace(s)
		if c := utf8.RuneCountInString(s); c > n {
			s = "…" + string([]rune(s)[c-n:])
		}
		return s
	}
	var b strings.Builder
	if you = tail(you, proseAskTail); you != "" {
		b.WriteString("What the user had asked for:\n\"\"\"\n" + you + "\n\"\"\"\n\n")
	}
	b.WriteString("The end of the agent's message:\n\"\"\"\n" + tail(says, proseTail) + "\n\"\"\"\n\nJSON:")
	return b.String()
}

// plainMarks goes first: a line that starts bold is no list item.
var plainMarks = strings.NewReplacer("**", "", "`", "")

// parseProse is the model's answer as it is kept: the questions, "" for a
// reply that asks nothing. ok is false for one that can't be understood.
func parseProse(raw string) (questions string, ok bool) {
	i, j := strings.IndexByte(raw, '{'), strings.LastIndexByte(raw, '}')
	if i < 0 || j < i {
		return "", false
	}
	v, err := jsonx.Parse([]byte(raw[i : j+1]))
	if err != nil {
		return "", false
	}
	o, _ := jsonx.AsObject(v)
	if o == nil {
		return "", false
	}
	if o.Val("waits") != true {
		return "", o.Val("waits") == false
	}
	list, _ := o.Val("questions").([]any)
	var out []any
	for _, v := range list {
		q, _ := jsonx.AsObject(v)
		if q == nil || len(out) == proseQuestions {
			continue
		}
		s, _ := q.Val("question").(string)
		if s = clipRunes(herdr.CleanReply(plainMarks.Replace(s)), proseLineMax); s == "" {
			continue
		}
		options := []any{}
		had := map[string]bool{}
		given, _ := q.Val("options").([]any)
		for _, v := range given {
			l, _ := v.(string)
			l = herdr.CleanReply(plainMarks.Replace(l))
			if n := utf8.RuneCountInString(l); n == 0 || n > proseOptionMax || had[strings.ToLower(l)] || len(options) == proseOptions {
				continue
			}
			had[strings.ToLower(l)] = true
			options = append(options, l)
		}
		if len(options) == 1 {
			options = []any{} // nothing to choose between
		}
		x := jsonx.NewObject()
		x.Set("question", s)
		x.Set("options", options)
		x.Set("multi", q.Val("multi") == true && len(options) > 1)
		out = append(out, x)
	}
	if len(out) == 0 {
		return "", false
	}
	return jsonx.MarshalString(out), true
}

// askOfProse is what a reply asks, nil for nothing.
func askOfProse(r inboxReply, questions string) *lead.Ask {
	if questions == "" {
		return nil
	}
	v, err := jsonx.Parse([]byte(questions))
	if err != nil {
		return nil
	}
	a := &lead.Ask{ID: proseAskID(r.key, r.at), Source: "prose"}
	list, _ := v.([]any)
	for _, v := range list {
		o, _ := jsonx.AsObject(v)
		if o == nil {
			continue
		}
		s, _ := o.Val("question").(string)
		q := lead.AskQuestion{Question: s, Multi: o.Val("multi") == true, Custom: true}
		options, _ := o.Val("options").([]any)
		for _, v := range options {
			if l, ok := v.(string); ok {
				q.Options = append(q.Options, lead.AskOption{Label: l})
			}
		}
		a.Questions = append(a.Questions, q)
	}
	if len(a.Questions) == 0 {
		return nil
	}
	return a
}

// readReplies has the replies nobody read for a question yet read, each on
// its own goroutine; again is when to look again.
func (b *inboxHub) readReplies(list []inboxReply, now int64) (again int64) {
	if len(list) == 0 || !b.proseOn() {
		return 0
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, r := range list {
		x := b.prose[r.key]
		if x == nil || x.at != r.at {
			x = &inboxProse{at: r.at}
			b.prose[r.key] = x
		}
		if x.busy || x.tries > len(proseWaits) {
			continue
		}
		if x.next > now {
			if x.tries > 0 && (again == 0 || x.next < again) {
				again = x.next
			}
			continue
		}
		x.busy = true
		go b.readReply(r, x)
	}
	return again
}

var (
	errNoToolModel = errors.New("no tool model")
	errNoWords     = errors.New("its words can't be found")
)

func (b *inboxHub) readReply(r inboxReply, x *inboxProse) {
	b.proseSlots <- struct{}{}
	defer func() { <-b.proseSlots }()
	if b.closing.Load() {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), proseTime)
	defer cancel()
	// A look that began before the last answer was written down still lists
	// the reply: it isn't asked about twice.
	var questions string
	known, err := b.store.Proses(ctx)
	if p, ok := known[r.key]; err == nil && (!ok || p.At != r.at) {
		if questions, err = b.questionsIn(ctx, inboxRef(r.key)); err == nil {
			err = b.store.SetProse(ctx, r.key, r.at, questions)
		}
	}
	now := time.Now().UnixMilli()
	b.mu.Lock()
	x.busy = false
	switch {
	case err == nil:
		if b.prose[r.key] == x {
			delete(b.prose, r.key)
		}
	case errors.Is(err, errNoToolModel):
		x.next = now + proseNoModel.Milliseconds()
	default:
		if x.tries < len(proseWaits) {
			x.next = now + proseWaits[x.tries].Milliseconds()
		}
		x.tries++
	}
	b.mu.Unlock()
	noModel := errors.Is(err, errNoToolModel)
	if err != nil && !noModel && !errors.Is(err, errNoWords) {
		log.Printf("[Inbox] reading what %s asks: %v", r.key, err)
	}
	if err == nil && questions != "" || err != nil && !noModel {
		b.poke() // the row changes, or the next try is timed
	}
}

// questionsIn reads a chat's last reply for what it asks the user.
func (b *inboxHub) questionsIn(ctx context.Context, p *lead.Ref) (string, error) {
	you, says, err := b.exchange(ctx, p)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(says) == "" {
		return "", errNoWords // not written yet, or an agent that keeps none
	}
	if !mayAsk(says) {
		return "", nil
	}
	raw, has, err := b.writeProse(ctx, prosePrompt(you, says))
	if err != nil {
		return "", err
	}
	if !has {
		return "", errNoToolModel
	}
	questions, ok := parseProse(raw)
	if !ok {
		return "", errors.New("the tool model's answer can't be understood")
	}
	return questions, nil
}

// exchange is what the user said last in a chat, and what it answered.
func (b *inboxHub) exchange(ctx context.Context, p *lead.Ref) (you, says string, err error) {
	if p.Kind == "alma" {
		you, says = lastExchange(b.h.AlmaMessages(ctx, p.ThreadID, inboxDetailMessages))
		return you, says, nil
	}
	return b.said(ctx, p.Pane)
}

// answerProse sends the answer to what a reply asks: a message of the user's
// in that chat. mine is false for any other ask.
func (b *inboxHub) answerProse(ctx context.Context, id string, v any) (mine bool, err error) {
	r, ok := proseReply(id)
	if !ok {
		return false, nil
	}
	// The row is there only while the reply is unread and nothing came after
	// it. The second of two clients that answer at once is too late.
	b.mu.Lock()
	waits := !b.answered[id] && slices.ContainsFunc(b.items, func(it inbox.Item) bool {
		return slices.ContainsFunc(it.Asks, func(a inbox.Ask) bool { return a.ID == id })
	})
	if waits {
		b.answered[id] = true
	}
	b.mu.Unlock()
	if !waits {
		return true, errInboxMoved
	}
	sent := false
	defer func() {
		if !sent {
			b.mu.Lock()
			delete(b.answered, id)
			b.mu.Unlock()
		}
	}()
	kept, err := b.store.Proses(ctx)
	if err != nil {
		return true, err
	}
	ask := askOfProse(r, kept[r.key].Questions)
	if ask == nil || kept[r.key].At != r.at {
		return true, errInboxMoved
	}
	answers, err := lead.ReadAnswers(ask, v)
	if err != nil {
		return true, err
	}
	if err := b.say(ctx, inboxRef(r.key), proseAnswer(ask, answers)); err != nil {
		return true, err
	}
	sent = true
	return true, b.readReplyOf(ctx, r.key)
}

// proseAnswer is the user's message: only the answer, right under the
// question; several each with its own.
func proseAnswer(ask *lead.Ask, answers []lead.AskAnswer) string {
	if len(ask.Questions) > 1 {
		return lateAnswer(ask, answers)
	}
	var said []string
	for _, n := range answers[0].Selected {
		said = append(said, ask.Questions[0].Options[n-1].Label)
	}
	out := strings.Join(said, "\n")
	if t := answers[0].Text; t != "" {
		if out != "" {
			out += "\n\n"
		}
		out += t
	}
	return out
}

// say is a message of the user's in a chat of either kind.
func (b *inboxHub) say(ctx context.Context, p *lead.Ref, text string) error {
	if p.Kind == "alma" {
		return b.sayToAlma(ctx, p.ThreadID, text)
	}
	body := jsonx.NewObject()
	body.Set("text", text)
	body.Set("pane", p.Pane)
	out, err := b.h.herdrCall(ctx, p, http.MethodPost, "task", body)
	if err != nil {
		return err
	}
	e, failed := jsonx.AsObject(out.Val("error"))
	if !failed {
		return nil
	}
	if code := e.Val("code"); code == "busy" || code == "agent_blocked" {
		return errInboxMoved
	}
	msg, _ := e.Val("message").(string)
	if msg == "" {
		msg = "the message could not be sent"
	}
	return inboxErr(http.StatusBadGateway, msg)
}

// dismissProse is a question the user won't answer: its reply was read.
func (b *inboxHub) dismissProse(ctx context.Context, id string) (mine bool, err error) {
	r, ok := proseReply(id)
	if !ok {
		return false, nil
	}
	return true, b.readReplyOf(ctx, r.key)
}

// readReplyOf marks a chat's reply read; its card and its pull request still
// wait.
func (b *inboxHub) readReplyOf(ctx context.Context, key string) error {
	o := jsonx.NewObject()
	o.Set("key", key)
	o.Set("seen", true)
	return b.read(ctx, o)
}
