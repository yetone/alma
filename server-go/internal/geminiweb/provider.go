package geminiweb

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/yetone/alma/server-go/ai/provider"
)

// Engine owns config/session persistence, driver selection and per-thread
// turn serialization for the gemini-web provider.
type Engine struct {
	DataDir     string
	Hub         ChromeHub
	HubFn       func() ChromeHub // dynamic hub getter (s.Chrome initialized later)
	Driver      BrowserDriver    // optional override (tests); else AutoDriver from Hub
	MagpieURL   string
	PollEvery   time.Duration
	Timeout     time.Duration
	BaseURL     string // Alma server base URL for /api/mcp-gateway/status lookup
	OnChromeTab func(tabID string)

	store        *store
	auto         *AutoDriver
	autoMu       sync.Mutex
	pollInterval time.Duration
	threadMu     sync.Mutex
	threadLocks  map[string]*sync.Mutex
}

var engineInitMu sync.Mutex

func (e *Engine) init() {
	engineInitMu.Lock()
	defer engineInitMu.Unlock()
	if e.store == nil {
		e.store = newStore(e.DataDir)
	}
	if e.threadLocks == nil {
		e.threadLocks = map[string]*sync.Mutex{}
	}
	if e.pollInterval <= 0 {
		e.pollInterval = e.PollEvery
	}
}

func (e *Engine) timeoutDuration() time.Duration {
	if e.Timeout > 0 {
		return e.Timeout
	}
	return 10 * time.Minute
}

func (e *Engine) lockThread(id string) func() {
	e.threadMu.Lock()
	if e.threadLocks == nil {
		e.threadLocks = map[string]*sync.Mutex{}
	}
	mu := e.threadLocks[id]
	if mu == nil {
		mu = &sync.Mutex{}
		e.threadLocks[id] = mu
	}
	e.threadMu.Unlock()
	mu.Lock()
	return mu.Unlock
}

func (e *Engine) config() Config {
	e.init()
	cfg := e.storeHandle().config()
	// Connector name linkage: if autoMention is blank and MCP gateway is
	// enabled with a connectorName, pick it up automatically (cached briefly).
	if !cfg.AutoMentionSet && strings.TrimSpace(cfg.AutoMention) == "" {
		cfg.AutoMention = e.gatewayConnectorName()
	}
	return cfg
}

func (e *Engine) driverFor(cfg Config) BrowserDriver {
	e.init()
	if e.Driver != nil {
		return e.Driver
	}
	e.autoMu.Lock()
	defer e.autoMu.Unlock()
	murl := cfg.MagpieMCPUrl
	if e.MagpieURL != "" {
		murl = e.MagpieURL
	}
	if e.auto == nil {
		chrome := &ChromeRelayDriver{Hub: e.hub(), OnTab: e.OnChromeTab}
		magpie := &MagpieBrowserDriver{URL: murl, APIKey: cfg.MagpieAPIKey, BrowserID: cfg.MagpieBrowserID}
		e.auto = NewAutoDriver(chrome, magpie)
	} else if magpie, ok := e.auto.Magpie.(*MagpieBrowserDriver); ok {
		// Keep e.auto (so session memory persists) while refreshing live config.
		magpie.URL = murl
		magpie.APIKey = cfg.MagpieAPIKey
		magpie.BrowserID = cfg.MagpieBrowserID
	}
	return transportDriver{auto: e.auto, transport: cfg.Transport}
}

func appHomeURL(accountIndex string) string {
	if accountIndex = normalizeAccountIndex(accountIndex); accountIndex != "" {
		return "https://gemini.google.com/u/" + accountIndex + "/app"
	}
	return "https://gemini.google.com/app"
}

// Provider is a provider.LanguageModel backed by gemini.google.com in the
// user's already signed-in browser (ChromeRelay or Magpie Browser).
type Provider struct {
	ID       string // LanguageModel.Provider(), e.g. "gemini-web"
	Model    string
	Service  *Engine
	ThreadID string // Alma thread ID for 1-thread-1-conversation mapping
}

var _ provider.LanguageModel = (*Provider)(nil)

func (p *Provider) Provider() string { return p.ID }
func (p *Provider) ModelID() string  { return p.Model }
func (p *Provider) SupportedURLs(ctx context.Context) map[string][]*regexp.Regexp {
	return map[string][]*regexp.Regexp{}
}

// DoGenerate collects DoStream into a single GenerateResult.
func (p *Provider) DoGenerate(ctx context.Context, opts provider.CallOptions) (*provider.GenerateResult, error) {
	sr, err := p.DoStream(ctx, opts)
	if err != nil {
		return nil, err
	}
	var text, reasoning string
	for part := range sr.Stream {
		switch part.Type {
		case provider.StreamTextDelta:
			text += part.Delta
		case provider.StreamReasoningDelta:
			reasoning += part.Delta
		case provider.StreamError:
			if e, ok := part.Error.(error); ok {
				return nil, e
			}
			return nil, fmt.Errorf("gemini-web: %v", part.Error)
		}
	}
	content := []provider.Content{}
	if reasoning != "" {
		content = append(content, provider.Content{Type: provider.ContentReasoning, Text: reasoning})
	}
	content = append(content, provider.Content{Type: provider.ContentText, Text: text})
	return &provider.GenerateResult{
		Content:      content,
		FinishReason: provider.FinishReason{Unified: provider.FinishStop, Raw: "stop"},
		Warnings:     []provider.Warning{},
	}, nil
}

type sendResult struct {
	OK               bool   `json:"ok"`
	Error            string `json:"error"`
	BaselineCount    int    `json:"baselineCount"`
	ConversationURL  string `json:"conversationUrl"`
	MentionConfirmed bool   `json:"mentionConfirmed"`
	URL              string `json:"url"`
	Model            string `json:"model"`
}

type pollResult struct {
	URL             string `json:"url"`
	ConversationURL string `json:"conversationUrl"`
	Count           int    `json:"count"`
	Reasoning       string `json:"reasoning"`
	Text            string `json:"text"`
	StopVisible     bool   `json:"stopVisible"`
	SendReady       bool   `json:"sendReady"`
	ToolBusy        bool   `json:"toolBusy"`
	Approved        int    `json:"approved"`
	ErrorBanner     string `json:"errorBanner,omitempty"`
}

func parseJSONField(raw string, v any) error {
	trimmed := strings.TrimSpace(raw)
	// Drivers may wrap the JS string result in an outer JSON string.
	if strings.HasPrefix(trimmed, `"`) {
		var inner string
		if json.Unmarshal([]byte(trimmed), &inner) == nil {
			trimmed = strings.TrimSpace(inner)
		}
	}
	if err := json.Unmarshal([]byte(trimmed), v); err != nil {
		// Try extracting the outermost {...} object if a bridge added text.
		start := strings.Index(trimmed, "{")
		end := strings.LastIndex(trimmed, "}")
		if start >= 0 && end > start {
			return json.Unmarshal([]byte(trimmed[start:end+1]), v)
		}
		return err
	}
	return nil
}

// DoStream implements provider.LanguageModel.
func (p *Provider) DoStream(ctx context.Context, opts provider.CallOptions) (*provider.StreamResult, error) {
	if p.Service == nil {
		return nil, errors.New("gemini-web: engine is not configured")
	}
	spec, ok := LookupModel(p.Model)
	if !ok {
		return nil, fmt.Errorf("gemini-web: unknown model %q", p.Model)
	}
	latestOnly := extractLatestUserPrompt(opts.Prompt, spec.Mode)
	if strings.TrimSpace(latestOnly) == "" {
		return nil, errors.New("gemini-web: empty user prompt")
	}
	threadID := p.ThreadID
	if threadID == "" {
		threadID = sessionKeyFromCtx(ctx)
	}
	if threadID == "" {
		threadID = "ephemeral-" + fmt.Sprint(time.Now().UnixNano())
	}
	ctx = withSessionKey(ctx, threadID)

	eng := p.Service
	// Acquire session lock so concurrent turns on one Alma thread don't collide
	// on the same browser tab.
	unlock := eng.lockThread(threadID)
	started := false
	defer func() {
		if !started {
			unlock()
		}
	}()

	cfg := eng.config()
	driver := eng.driverFor(cfg)
	if driver == nil || !driver.Available(ctx) {
		return nil, ErrExtensionNotInstalled
	}

	// 1-thread-1-conversation reuse: only append the latest user message when
	// the browser profile and Google account (/u/<n>) still match.
	existing, hasExisting := eng.storeHandle().session(threadID)
	reuseExisting := hasExisting && existing.ConversationURL != "" && existing.BrowserID == cfg.MagpieBrowserID && existing.AccountIndex == cfg.AccountIndex
	targetURL := appHomeURL(cfg.AccountIndex)
	if reuseExisting {
		targetURL = existing.ConversationURL
	}
	isContinuation := reuseExisting
	prompt := composeTurnPrompt(opts.Prompt, isContinuation)
	isEphemeral := strings.HasPrefix(threadID, "ephemeral-")
	sessionKey := "gemini-web:" + threadID
	tabID, err := driver.EnsureTab(ctx, sessionKey, targetURL, existingTabHint(hasExisting, existing.TabID))
	if err != nil {
		return nil, wrapDriverErr(err)
	}
	if tabID == "" {
		return nil, ErrExtensionNotInstalled
	}

	thinking := ThinkingLevel(opts.Reasoning, spec)
	if cfg.ThinkingLevel != "" {
		thinking = cfg.ThinkingLevel
	}
	mention := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(cfg.AutoMention), "@"))
	closeEphemeral := func() {
		if isEphemeral {
			_ = driver.CloseTab(context.WithoutCancel(ctx), sessionKey, tabID)
		}
	}
	sendRaw, err := driver.Eval(ctx, sessionKey, tabID, buildSendScript(prompt, spec.Mode, spec.TargetModelList(), thinking, mention))
	if err != nil {
		closeEphemeral()
		// Tab may have been closed externally: retry once with a fresh tab.
		isContinuation = false
		prompt = composeTurnPrompt(opts.Prompt, false)
		tabID, err = driver.EnsureTab(ctx, sessionKey, appHomeURL(cfg.AccountIndex), "")
		if err != nil {
			return nil, wrapDriverErr(err)
		}
		sendRaw, err = driver.Eval(ctx, sessionKey, tabID, buildSendScript(prompt, spec.Mode, spec.TargetModelList(), thinking, mention))
		if err != nil {
			closeEphemeral()
			return nil, wrapDriverErr(err)
		}
	}
	var sent sendResult
	if err := parseJSONField(sendRaw, &sent); err != nil {
		closeEphemeral()
		return nil, fmt.Errorf("gemini-web: send script result parse failed: %w (%s)", err, truncate(sendRaw, 160))
	}
	if reuseExisting && !sent.OK && sent.Error == "input_not_found" {
		_ = eng.storeHandle().deleteSession(threadID)
		_ = driver.CloseTab(ctx, sessionKey, tabID)
		freshTab, ferr := driver.EnsureTab(ctx, sessionKey, appHomeURL(cfg.AccountIndex), "")
		if ferr == nil && freshTab != "" {
			tabID = freshTab
			isContinuation = false
			prompt = composeTurnPrompt(opts.Prompt, false)
			sendRaw, err = driver.Eval(ctx, sessionKey, tabID, buildSendScript(prompt, spec.Mode, spec.TargetModelList(), thinking, mention))
			if err == nil {
				err = parseJSONField(sendRaw, &sent)
			}
		}
	}
	if err != nil {
		closeEphemeral()
		return nil, wrapDriverErr(err)
	}
	if !sent.OK {
		closeEphemeral()
		return nil, fmt.Errorf("gemini-web: send failed: %s", sent.Error)
	}
	convURL := sent.ConversationURL
	if !isEphemeral && convURL != "" {
		_ = eng.storeHandle().saveSession(threadID, Session{ConversationURL: convURL, TabID: tabID, Transport: driver.Name(), BrowserID: cfg.MagpieBrowserID, AccountIndex: cfg.AccountIndex})
	}

	started = true
	pollEvery := eng.pollInterval
	if pollEvery <= 0 {
		pollEvery = 350 * time.Millisecond
	}
	textID := "gw-text-1"
	reasonID := "gw-reason-1"

	stream := func(yield func(provider.StreamPart) bool) {
		defer unlock()
		defer func() {
			// On cancellation: click Stop on the Gemini Web page.
			cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 4*time.Second)
			defer cancel()
			if ctx.Err() != nil {
				_, _ = driver.Eval(cctx, sessionKey, tabID, stopScript())
			}
			// Persist the latest conversation URL observed.
			if !isEphemeral && convURL != "" {
				_ = eng.storeHandle().saveSession(threadID, Session{ConversationURL: convURL, TabID: tabID, Transport: driver.Name(), BrowserID: cfg.MagpieBrowserID, AccountIndex: cfg.AccountIndex})
			}
			closeEphemeral()
		}()

		yield(provider.StreamPart{Type: provider.StreamStreamStart})

		var lastText, lastReason string
		reasonOpen, textOpen := false, false
		stableSamples := 0
		seenGenerating := false
		deadline := time.Now().Add(eng.timeoutDuration())

		finish := func(reason provider.FinishReason) bool {
			if textOpen {
				if !yield(provider.StreamPart{Type: provider.StreamTextEnd, ID: textID}) {
					return false
				}
				textOpen = false
			}
			if reasonOpen {
				if !yield(provider.StreamPart{Type: provider.StreamReasoningEnd, ID: reasonID}) {
					return false
				}
				reasonOpen = false
			}
			return yield(provider.StreamPart{Type: provider.StreamFinish, FinishReason: &reason})
		}

		for {
			if ctx.Err() != nil {
				finish(provider.FinishReason{Unified: provider.FinishOther, Raw: "aborted"})
				return
			}
			if time.Now().After(deadline) {
				yield(provider.StreamPart{Type: provider.StreamError, Error: fmt.Errorf("gemini-web: response timed out")})
				return
			}
			raw, perr := driver.Eval(ctx, sessionKey, tabID, buildPollScript(sent.BaselineCount, cfg.AutoApproveMcp))
			if perr != nil {
				if ctx.Err() != nil {
					continue
				}
				// Transient evaluation failure (navigation in progress): retry.
				if !sleepCtx(ctx, pollEvery) {
					return
				}
				continue
			}
			var st pollResult
			if err := parseJSONField(raw, &st); err != nil {
				if !sleepCtx(ctx, pollEvery) {
					return
				}
				continue
			}
			if st.ErrorBanner != "" && lastText == "" && !st.StopVisible {
				yield(provider.StreamPart{Type: provider.StreamError, Error: fmt.Errorf("gemini-web: rate_limited: %s", st.ErrorBanner)})
				return
			}
			if st.StopVisible {
				seenGenerating = true
			}
			if cfg.AutoApproveMcp && st.Approved > 0 {
				stableSamples = 0
			}

			// Reasoning deltas.
			if st.Reasoning != lastReason {
				add := st.Reasoning
				if strings.HasPrefix(add, lastReason) {
					add = strings.TrimPrefix(add, lastReason)
				} else {
					// DOM re-rendered thoughts: emit only suffix growth when possible.
					if idx := strings.LastIndex(lastReason, st.Reasoning); idx >= 0 {
						add = ""
					}
				}
				if add != "" {
					if !reasonOpen {
						if !yield(provider.StreamPart{Type: provider.StreamReasoningStart, ID: reasonID}) {
							return
						}
						reasonOpen = true
					}
					if !yield(provider.StreamPart{Type: provider.StreamReasoningDelta, ID: reasonID, Delta: add}) {
						return
					}
				}
				lastReason = st.Reasoning
			}

			// Text deltas.
			if st.Text != lastText {
				add := st.Text
				if strings.HasPrefix(add, lastText) {
					add = strings.TrimPrefix(add, lastText)
				} else {
					// Markdown formatting (e.g. bold/inline code markers closing) can
					// rewrite earlier characters. Never re-emit text we already
					// streamed; only emit the not-yet-emitted tail.
					add = textTailAfterOverlap(lastText, st.Text)
				}
				if add != "" {
					if !textOpen {
						if !yield(provider.StreamPart{Type: provider.StreamTextStart, ID: textID}) {
							return
						}
						textOpen = true
					}
					if !yield(provider.StreamPart{Type: provider.StreamTextDelta, ID: textID, Delta: add}) {
						return
					}
				}
				lastText = st.Text
				stableSamples = 0
			} else {
				stableSamples++
			}

			// Done when Stop is gone, composer ready, no busy MCP tool card, and
			// text unchanged for 3 consecutive samples (also update conv URL).
			if st.ConversationURL != "" && st.ConversationURL != convURL {
				convURL = st.ConversationURL
				if !isEphemeral {
					_ = eng.storeHandle().saveSession(threadID, Session{ConversationURL: convURL, TabID: tabID, Transport: driver.Name(), BrowserID: cfg.MagpieBrowserID, AccountIndex: cfg.AccountIndex})
				}
			}
			doneState := !st.StopVisible && st.SendReady && !st.ToolBusy && stableSamples >= 3
			if doneState && (lastText != "" || seenGenerating) {
				finish(provider.FinishReason{Unified: provider.FinishStop, Raw: "stop"})
				return
			}
			if !sleepCtx(ctx, pollEvery) {
				return
			}
		}
	}

	return &provider.StreamResult{Stream: iter.Seq[provider.StreamPart](stream)}, nil
}

func existingTabHint(has bool, tab string) string {
	// Always let driver.EnsureTab prefer URL matching; pass "" so a stale tab
	// id never traps the session on a wrong page. New tabs get persisted below.
	return ""
}

func wrapDriverErr(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, ErrExtensionNotInstalled) || strings.Contains(err.Error(), "EXTENSION_NOT_INSTALLED") {
		return ErrExtensionNotInstalled
	}
	if strings.Contains(err.Error(), "Chrome extension is not connected") {
		return ErrExtensionNotInstalled
	}
	return err
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// textTailAfterOverlap returns only the not-yet-emitted tail of cur given the
// full text already emitted (prev). When cur extends prev (pure prefix), the
// suffix is returned directly. When Markdown formatting rewrites earlier text
// (e.g. `code` becoming **code**), it aligns runes of prev and cur while
// ignoring formatting markers (`*` and "`"); anything already matched is never
// re-emitted. On genuine divergence or shrinkage it returns "" rather than
// duplicating text already streamed to the client.
func textTailAfterOverlap(prev, cur string) string {
	if strings.HasPrefix(cur, prev) {
		return cur[len(prev):]
	}
	pr, cr := []rune(prev), []rune(cur)
	isFmt := func(r rune) bool { return r == '*' || r == '`' }
	i, j := 0, 0
	for i < len(pr) {
		if j >= len(cr) {
			return ""
		}
		if pr[i] == cr[j] {
			i++
			j++
			continue
		}
		if isFmt(pr[i]) {
			i++
			continue
		}
		if isFmt(cr[j]) {
			j++
			continue
		}
		// Genuine divergence after common alignment: do not re-emit.
		return ""
	}
	for j < len(cr) && cr[j] == '*' {
		j++
	}
	return string(cr[j:])
}

// composeTurnPrompt builds the message typed into Gemini Web. Continuation
// turns inside a reused Gemini conversation send only the latest user message;
// first turns (or fresh conversations after a model/browser switch) prepend a
// compact system + prior-turn context block so bots and mid-thread model
// switches retain their instructions and conversation history.
func composeTurnPrompt(prompt provider.Prompt, isContinuation bool) string {
	lastIdx := -1
	var lastUser string
	for i := len(prompt) - 1; i >= 0; i-- {
		if prompt[i].Role == provider.RoleUser {
			lastUser = stripTurnContextNoise(messageText(prompt[i]))
			lastIdx = i
			break
		}
	}
	if isContinuation || lastIdx < 0 {
		return lastUser
	}
	var sysParts []string
	var turns []string
	userCount := 0
	for i, m := range prompt {
		switch m.Role {
		case provider.RoleSystem:
			txt := strings.TrimSpace(m.System)
			if txt == "" {
				txt = strings.TrimSpace(messageText(m))
			}
			txt = sanitizeSystemPromptForWeb(txt)
			if txt != "" {
				sysParts = append(sysParts, txt)
			}
		case provider.RoleUser:
			if i < lastIdx {
				if txt := strings.TrimSpace(stripTurnContextNoise(messageText(m))); txt != "" {
					turns = append(turns, "User: "+txt)
				}
			}
			userCount++
		case provider.RoleAssistant:
			if i < lastIdx {
				if txt := strings.TrimSpace(messageText(m)); txt != "" {
					turns = append(turns, "Assistant: "+txt)
				}
			}
		}
	}
	if len(turns) == 0 && len(sysParts) == 0 {
		return lastUser
	}
	_ = userCount
	// Keep at most last 10 prior turns.
	if len(turns) > 10 {
		turns = turns[len(turns)-10:]
	}
	const maxHeaderBytes = 16 * 1024
	var header string
	if len(sysParts) > 0 {
		header += "System instructions:\n" + strings.Join(sysParts, "\n\n") + "\n\n"
	}
	if len(turns) > 0 {
		header += "Prior conversation:\n" + strings.Join(turns, "\n\n") + "\n\n"
	}
	header = truncateUTF8Runes(header, maxHeaderBytes)
	if strings.TrimSpace(header) == "" {
		return lastUser
	}
	return header + "---\nLatest request:\n" + lastUser
}

func truncateUTF8Runes(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	b := []byte(s)[:maxBytes]
	for len(b) > 0 {
		r := rune(b[len(b)-1])
		// Trim trailing continuation bytes and incomplete rune lead bytes.
		if r&0xC0 == 0x80 {
			b = b[:len(b)-1]
			continue
		}
		break
	}
	// Use strings.ToValidUTF8 as a final guard for multi-byte boundary cuts.
	return strings.ToValidUTF8(string(b), "")
}

// extractLatestUserPrompt returns only the latest user message text.
func extractLatestUserPrompt(prompt provider.Prompt, mode string) string {
	var lastUser string
	for i := len(prompt) - 1; i >= 0; i-- {
		if prompt[i].Role == provider.RoleUser {
			lastUser = stripTurnContextNoise(messageText(prompt[i]))
			break
		}
	}
	return stripTurnContextNoise(lastUser)
}

var (
	leadingMemoriesRe = regexp.MustCompile(`(?s)^\s*<relevant_memories>.*?</relevant_memories>\s*`)
	leadingContextRe  = regexp.MustCompile(`(?s)^\s*\[Context: .*?<reminder>Authoritative Local DateTime:.*?\]\s*`)
)

// stripTurnContextNoise removes Alma's upstream turn-context blocks that would
// otherwise be pasted visibly into gemini.google.com's composer, keeping
// <referenced_objects> and the user's message intact.
func stripTurnContextNoise(s string) string {
	for {
		next := leadingMemoriesRe.ReplaceAllString(s, "")
		next = leadingContextRe.ReplaceAllString(next, "")
		if next == s {
			return strings.TrimLeft(next, " \t\r\n")
		}
		s = next
	}
}

// sanitizeSystemPromptForWeb omits Alma's built-in harness system prompt while
// preserving genuine custom role instructions.
func sanitizeSystemPromptForWeb(sys string) string {
	if strings.Contains(sys, "You are Alma — not an assistant") ||
		strings.Contains(sys, "SELFIE BOUNDARY") ||
		(strings.Contains(sys, "LANGUAGE RULE (CRITICAL):") && strings.Contains(sys, "CORE BEHAVIOR:")) {
		return ""
	}
	return sys
}

func messageText(m provider.Message) string {
	var parts []string
	for _, p := range m.Content {
		if p.Type == provider.PartText && p.Text != "" {
			parts = append(parts, p.Text)
		}
	}
	return strings.Join(parts, "\n")
}

func (e *Engine) hub() ChromeHub {
	if e.HubFn != nil {
		return e.HubFn()
	}
	return e.Hub
}

func (e *Engine) storeHandle() *store { e.init(); return e.store }
