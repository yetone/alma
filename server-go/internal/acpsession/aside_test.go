package acpsession

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/ai/jsjson"
)

type asideRig struct {
	*mgrRig
	s      *Session
	h      UpdateHooks
	posted chan string
	busy   bool
}

func newAsideRig(t *testing.T, command string) *asideRig {
	quiet, claude := asideQuiet, asideQuietClaude
	asideQuiet, asideQuietClaude = 30*time.Millisecond, time.Hour
	t.Cleanup(func() { asideQuiet, asideQuietClaude = quiet, claude })
	r := &asideRig{mgrRig: newRig(t), posted: make(chan string, 8)}
	r.s = r.session("t1", SessionConfig{Command: command})
	r.h = UpdateHooks{
		HookContext: func() (string, bool) { return "", false },
		OnAside: func(thread, text string) bool {
			if r.busy {
				r.posted <- "busy"
				r.busy = false
				return false
			}
			r.posted <- thread + ": " + text
			return true
		},
		streams: func() bool { return true },
	}
	return r
}

func (r *asideRig) send(update string) string {
	out := r.m.observeUpdate(r.s, r.h, jobj(r.t, `{"sessionId":"sid","update":`+update+`}`))
	return jsjson.MarshalString(out)
}

func (r *asideRig) say(text string) string {
	return r.send(`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":` + jsjson.MarshalString(text) + `}}`)
}

func (r *asideRig) prompt(during func()) {
	r.m.Prompt(context.Background(), r.s, "sid", func() (any, error) {
		if during != nil {
			during()
		}
		return nil, nil
	})
}

func (r *asideRig) want(text string) {
	r.t.Helper()
	select {
	case got := <-r.posted:
		if got != text {
			r.t.Fatalf("posted %q, want %q", got, text)
		}
	case <-time.After(5 * time.Second):
		r.t.Fatalf("nothing posted, want %q", text)
	}
}

func (r *asideRig) wantNone() {
	r.t.Helper()
	select {
	case got := <-r.posted:
		r.t.Fatalf("posted %q", got)
	case <-time.After(150 * time.Millisecond):
	}
}

const (
	followUpEnd = `{"sessionUpdate":"usage_update","used":10,"size":100,"cost":{"amount":1,"currency":"USD"},"_meta":{"_claude/origin":{"kind":"task-notification"}}}`
	usageOnly   = `{"sessionUpdate":"usage_update","used":10,"size":100}`
)

// Claude Code hears of a background job's end after the turn and reports it
// (yetone/alma#1586): one message, once it has finished.
func TestAsideClaudeReportsItsBackgroundJob(t *testing.T) {
	r := newAsideRig(t, "claude-agent-acp")
	r.say("Welcome") // before any prompt: a greeting, not a report
	r.send(followUpEnd)
	r.prompt(func() { r.say("Started the job.") })
	r.send(followUpEnd)
	r.wantNone()

	r.advance(45 * time.Minute)
	r.say("The job is done. ")
	r.say("Reading its log.")
	r.send(`{"sessionUpdate":"tool_call","toolCallId":"c1","title":"Read","status":"pending"}`)
	r.send(`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"a subagent's"},"_meta":{"claudeCode":{"parentToolUseId":"c0"}}}`)
	r.send(usageOnly)
	r.wantNone()
	r.say("All 12 files passed.\n")
	r.send(followUpEnd)
	r.want("t1: The job is done. Reading its log.\n\nAll 12 files passed.")

	r.say(noAnswer)
	r.send(followUpEnd)
	r.wantNone()
}

// A prompt that starts before the words are in the chat has them at the head
// of its reply, once.
func TestAsideGoesBeforeTheNextReply(t *testing.T) {
	r := newAsideRig(t, "claude-agent-acp")
	r.prompt(nil)
	r.advance(time.Minute)
	r.say("The job is done.")
	var first, second string
	r.prompt(func() {
		r.h.streams = func() bool { return false } // a /compact before the prompt: only collected
		if out := r.say("Compacted"); strings.Contains(out, "job") {
			t.Errorf("the words went to an answer nobody sees: %s", out)
		}
		r.h.streams = func() bool { return true }
		first, second = r.say("Yes"), r.say(", 12.")
	})
	if !strings.Contains(first, `"text":"The job is done.\n\nYes"`) || !strings.Contains(second, `"text":", 12."`) {
		t.Fatalf("reply: %s then %s", first, second)
	}
	r.send(followUpEnd)
	r.wantNone()
}

// Another agent has no end mark: it is finished when it has gone quiet. The
// rest of a reply that comes just after its prompt is not new.
func TestAsideOfAnotherAgent(t *testing.T) {
	r := newAsideRig(t, "some-acp")
	r.prompt(nil)
	r.say(" (rest")
	r.advance(time.Second)
	r.say(" of it)")
	r.wantNone()
	r.advance(3 * time.Second)
	r.busy = true
	r.say("Build finished.")
	r.want("busy")
	r.want("t1: Build finished.")
	r.wantNone()
}

// A run nobody watches ends at its reply on purpose, and a secret stays one.
func TestAsideUnwatchedAndSecret(t *testing.T) {
	r := newAsideRig(t, "claude-agent-acp")
	r.m.d.Redact = func(s string) string { return strings.ReplaceAll(s, "hunter2", "***") }
	unwatched := true
	r.m.d.EndAtReply = func(string) bool { return unwatched }
	r.prompt(nil)
	r.advance(time.Minute)
	r.say("an old notice, nothing new")
	r.send(followUpEnd)
	r.wantNone()
	unwatched = false
	r.say("The password is hunter2.")
	r.send(followUpEnd)
	r.want("t1: The password is ***.")
}
