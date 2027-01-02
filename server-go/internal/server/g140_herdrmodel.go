package server

// G140: herdr's turn titles and chat recaps ask the tool model in Go
// (server.ts summarizeTurn and writeRecap): getEffectiveToolModel →
// parseModelString → getAIModelByProviderId → generateText with a 20 s
// timeout (a turn's title) or 40 s (a recap), trimmed; no tool model, or
// an empty answer, is null, and a failed call is the error herdr logs. A
// model Go does not build (a plugin provider) is asked through Node's
// small-text op, whose own timeout is 30 s. A turn's reply chips
// (server.ts writeReplies) ask it the same way, with a 20 s timeout.

import (
	"context"
	"strings"
	"time"

	"github.com/yetone/alma/server-go/internal/herdr"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/providers"
	"github.com/yetone/alma/server-go/internal/toolgen"
	"github.com/yetone/alma/server-go/internal/toolmodel"
)

// herdrTurnTitleSystem is summarizeTurn's system prompt.
const herdrTurnTitleSystem = `You name a coding-agent conversation or its current task, for a sidebar row and phone notification.
Reply with a short, specific title (3-8 words, or about 6-15 characters in Chinese/Japanese) describing what the agent is actually working on or fixing.
Never output meta or generic filler titles like "继续", "请继续", "用户要求继续", "继续当前任务", "Continue", "Continue task", or "Status check" — if the user message is a short follow-up, infer the concrete topic from the earlier context or the agent's reply.
Use concrete terms from the text itself; never invent a topic it does not mention. Plain text, no HTML or markdown.
Write it in the same language as the user's message (or the agent's reply if the user text has no words). No quotes, no trailing punctuation, no explanation: only the title.`

const (
	herdrTurnTitleTimeout = 20 * time.Second
	herdrRecapTimeout     = 40 * time.Second
	herdrRepliesTimeout   = 20 * time.Second
)

// herdrToolModel is the runtime's SummarizeTurn and WriteRecap, unless the
// options bring their own.
func (s *Server) herdrToolModel(o *herdr.RuntimeOptions) {
	if o.RecapsOn == nil {
		o.RecapsOn = func() bool { return storedSettingOn(context.Background(), s.DB(), herdr.RecapsOn) }
	}
	if o.NewWorkspacesOnTui == nil {
		// storedSettingOn reads true when the settings can't be read: asked
		// whether Herdr Core comes first, so an unread setting keeps it.
		o.NewWorkspacesOnTui = func() bool {
			return !storedSettingOn(context.Background(), s.DB(), func(v *jsonx.Object) bool { return !herdr.NewWorkspacesOnTui(v) })
		}
	}
	if o.NewWorkspacesOnRex == nil {
		o.NewWorkspacesOnRex = func() bool {
			return !storedSettingOn(context.Background(), s.DB(), func(v *jsonx.Object) bool { return !herdr.NewWorkspacesOnRex(v) })
		}
	}
	if o.RepliesOn == nil {
		o.RepliesOn = func() bool { return storedSettingOn(context.Background(), s.DB(), herdr.RepliesOn) }
	}
	if o.SummarizeTurn != nil && o.WriteRecap != nil && o.WriteReplies != nil {
		return
	}
	st := &providers.Streamer{DB: s.DB}
	if s.Bridge != nil {
		st.ResolveSystemProxy = s.systemProxy
	}
	gen := &toolgen.Service{DB: s.DB, Net: st}
	if o.SummarizeTurn == nil {
		title := s.herdrAsk(gen, herdrTurnTitleSystem, herdrTurnTitleTimeout)
		o.SummarizeTurn = func(turn string, done func(string, error)) {
			go func() { done(title(turn)) }()
		}
	}
	if o.WriteRecap == nil {
		o.WriteRecap = s.herdrAsk(gen, herdr.RecapSystem, herdrRecapTimeout)
	}
	if o.WriteReplies == nil {
		o.WriteReplies = func(ctx context.Context, prompt string) (string, bool, error) {
			text, err := s.herdrAskCtx(ctx, gen, herdr.RepliesSystem, herdrRepliesTimeout, prompt)
			// No tool model answers nothing, without an error.
			if err == nil && strings.TrimSpace(text) == "" {
				return "", false, nil
			}
			return text, true, err
		}
	}
}

// herdrAsk asks the tool model with system; "" is null.
func (s *Server) herdrAsk(gen *toolgen.Service, system string, timeout time.Duration) func(prompt string) (string, error) {
	return func(prompt string) (string, error) {
		return s.herdrAskCtx(context.Background(), gen, system, timeout, prompt)
	}
}

// herdrAskCtx is herdrAsk honoring the caller's context for cancellation.
func (s *Server) herdrAskCtx(ctx context.Context, gen *toolgen.Service, system string, timeout time.Duration, prompt string) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	text, inGo, err := genToolText(ctx, gen, s.DB, system, prompt, "", timeout)
	if inGo || s.Bridge == nil {
		return text, err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, toolmodel.CallTimeout(s.DB(), timeout))
	defer cancel()
	text, _, err = s.Bridge.CrystalSmallText(ctx, system, prompt)
	return text, err
}
