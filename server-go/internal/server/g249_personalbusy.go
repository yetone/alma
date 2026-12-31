package server

// G249: the personal main conversation's busy fork in Go (threads
// busyfork.go hooks it into the steer of a live Go turn). Node's WS
// handler ran it once goTurnSteerAdd handed the frame back
// ("personal-main"), which woke Node for every message sent to the
// personal agent while it worked (native.log: "steer of go turn …
// handed to Node (personal-main)", then "outcome fork"). Ported from
// electron/server.ts forkBusyMainTurn / answerBusyMainTurn /
// dispatchBusyRun.

import (
	"context"
	"database/sql"
	"encoding/json"
	"log"
	"strings"
	"time"

	"github.com/yetone/alma/server-go/internal/cronops"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/personal"
	"github.com/yetone/alma/server-go/internal/threads"
	"github.com/yetone/alma/server-go/internal/threadshttp"
	"github.com/yetone/alma/server-go/internal/toolgen"
	"github.com/yetone/alma/server-go/internal/toolmodel"
)

// personalSmallText uses the quick reply override only for the first busy
// answer. Other small completions and the main-model retry keep their route.
func personalSmallText(ctx context.Context, gen *toolgen.Service, dbf func() *sql.DB, system, prompt string, opts personal.SmallTextOptions) (string, bool, bool) {
	if !opts.QuickReply || opts.Model != "" {
		return genSmallText(ctx, gen, dbf, system, prompt, opts.Model, "[Personal] small model failed")
	}
	if gen == nil || dbf == nil {
		return "", false, false
	}
	db := dbf()
	if db == nil {
		return "", false, false
	}
	model, thinking, err := toolmodel.QuickReplyChoice(db)
	if err != nil {
		return "", false, false
	}
	text, inGo, err := genToolTextWithUsage(ctx, gen, dbf, system, prompt, model, 30*time.Second, toolgen.Usage{AuxThinking: thinking})
	if err != nil {
		log.Printf("[Personal] quick reply model failed: %v", err)
	}
	return text, text != "", inGo
}

// busyAgent is the personal agent as the fork uses it (*personal.Agent).
type busyAgent interface {
	SideReplyFor(ctx context.Context, userMessageID, text, context_ string) (personal.SideReply, bool)
	ReplyTarget(ctx context.Context, threadID string, opts *jsonx.Object) any
}

// busyAnswerGo runs answerBusyMainTurn (void, in Node); tests run it inline.
var busyAnswerGo = func(f func()) { go f() }

// personalAgentOf is the started personal agent, nil for none.
func (s *Server) personalAgentOf() busyAgent {
	if s.Personal == nil {
		return nil
	}
	if a := s.Personal.Current(); a != nil {
		return a
	}
	return nil
}

// personalBusyFork is threads.BusyForkFunc over ths and agentOf.
func (s *Server) personalBusyFork(ths *threadshttp.Service, agentOf func() busyAgent) threads.BusyForkFunc {
	return func(ctx context.Context, threadID string, userMessage, metadata json.RawMessage,
		push func(ctx context.Context, typ string, data any) error, committed func(threadID, rowID, message string),
		requeue func(rowID string, msg *jsonx.Object)) (bool, string) {
		agent := agentOf()
		if agent == nil {
			return false, "personal agent"
		}
		if ths == nil || ths.Reindex == nil {
			return false, "off"
		}
		text, why := busyForkText(userMessage)
		if why != "" || text == "" {
			return false, why
		}
		// A reply to an earlier message: the side reply and the run need
		// the quote too, or "this" in the text is a guess.
		var metaObj *jsonx.Object
		if len(metadata) > 0 {
			if v, err := jsonx.Parse(metadata); err == nil {
				if o, ok := jsonx.AsObject(v); ok {
					metaObj = o
				}
			}
		}
		note, err := threadshttp.ReplyOrCitesNote(metaObj)
		if err != nil {
			return false, "replyTo excerpt"
		}
		askText := text
		if note != "" {
			askText = note + "\n\n" + text
		}
		// The context is read before the write; it is a courtesy.
		context_ := ""
		if rows, ok := s.personalActivePath(ctx, threadID); ok {
			// The reply in progress is only in memory until it ends: without
			// it the side reply knows nothing of what is being said now.
			if ths.OverlayLive != nil {
				th := jsonx.NewObject()
				th.Set("messages", rows)
				ths.OverlayLive(threadID, th)
			}
			context_ = cronops.RecentConversation(rows)
		}
		out, msg, _, why := ths.SavePersonalBusyUser(ctx, threadID, userMessage, metadata, push, committed)
		if why != "" {
			return false, why
		}
		savedID, _ := out.Val("id").(string)
		if out.Val("broadcast") != true {
			ths.PersonalBusyIndexed(ctx, threadID, savedID)
		}
		log.Printf("[Personal] thread %s: row %s appended to the main path by Go", threadID, savedID)
		busyAnswerGo(func() {
			bg := context.Background()
			if err := s.answerBusyMain(bg, ths, agent, threadID, savedID, askText, context_, push, func() { requeue(savedID, msg) }); err != nil {
				log.Printf("[Personal] side reply failed: %v", err)
				// Nothing took it: the main conversation's next turn answers it.
				_, err := ths.UpdateMessageMetadataWith(bg, savedID, func(cur any) (*jsonx.Object, error) {
					if o, ok := jsonx.AsObject(cur); ok && jsonx.Truthy(o.Val("personalDispatch")) {
						return nil, errBusyDispatched
					}
					return busyPatch("personalBusy", false), nil
				})
				if err != nil && err != errBusyDispatched {
					log.Printf("[Personal] thread %s: personalBusy of %s not cleared: %v", threadID, savedID, err)
				}
			}
		})
		return true, ""
	}
}

type busyErr string

func (e busyErr) Error() string { return string(e) }

const errBusyDispatched = busyErr("dispatched")

func busyPatch(k string, v any) *jsonx.Object {
	p := jsonx.NewObject()
	p.Set(k, v)
	return p
}

// busyForkText is forkBusyMainTurn's check and text: a user message of
// text parts only, joined by newlines and trimmed ("" with no why: not
// the fork's). why != "": Node's (a part's text that is not a string).
func busyForkText(userMessage json.RawMessage) (string, string) {
	v, err := jsonx.Parse(userMessage)
	um, ok := jsonx.AsObject(v)
	if err != nil || !ok || um.Val("role") != "user" {
		return "", ""
	}
	parts, _ := um.Val("parts").([]any)
	if len(parts) == 0 {
		return "", ""
	}
	texts := make([]string, 0, len(parts))
	for _, p := range parts {
		po, ok := jsonx.AsObject(p)
		if !ok || po.Val("type") != "text" {
			return "", ""
		}
		switch t := po.Val("text").(type) {
		case string:
			texts = append(texts, t)
		case nil:
			texts = append(texts, "")
		default:
			return "", "text"
		}
	}
	return jsonx.TrimJS(strings.Join(texts, "\n")), ""
}

// answerBusyMainTurn: a side reply, else the turn in progress (requeue).
func (s *Server) answerBusyMain(ctx context.Context, ths *threadshttp.Service, agent busyAgent, threadID, savedID, text, context_ string,
	push func(ctx context.Context, typ string, data any) error, requeue func()) error {
	// Work gets the "on it" ack before the turn in progress takes it.
	side, sideOK := agent.SideReplyFor(ctx, savedID, text, context_)
	say := func(reply, runID string) error {
		// Quotes the message it answers once other rows landed under it.
		replyTo := agent.ReplyTarget(ctx, threadID, busyPatch("to", savedID))
		_, err := ths.PersonalSay(ctx, threadID, reply, runID, replyTo, push)
		return err
	}
	switch {
	case sideOK && (side.Same || side.Work):
		// Work goes to the turn in progress too, as a steer: it stays in
		// this conversation, where its answer and any permission it asks
		// for show. A background run of its own opened a second
		// conversation beside this one, and the user had to go into it to
		// find its prompts (Discord: fan).
		if side.Reply != "" {
			if err := say(side.Reply, ""); err != nil {
				return err
			}
		}
		log.Printf("[Personal] busy main conversation: folded into the turn in progress (work %v)", side.Work)
	case sideOK:
		if err := say(side.Reply, ""); err != nil {
			return err
		}
		log.Printf("[Personal] busy main conversation: answered on the side")
		return nil
	}
	// The turn in progress takes it, or a turn of its own if it ended.
	if _, err := ths.UpdateMessageMetadata(ctx, savedID, busyPatch("personalBusy", false)); err != nil {
		return err
	}
	requeue()
	return nil
}
