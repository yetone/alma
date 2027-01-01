package acphost

import (
	"context"
	"regexp"
	"strconv"
	"sync"
	"sync/atomic"

	"github.com/yetone/alma/server-go/ai/acp"
	"github.com/yetone/alma/server-go/ai/provider"
	"github.com/yetone/alma/server-go/internal/acpsession"
	"github.com/yetone/alma/server-go/internal/nodebridge"
)

// G279c-2c: acp-summary-model.ts. A summary model on an ACP provider runs
// each summariser call in an agent session of its own, started for that
// call and stopped after it — never the thread's session, which is the one
// that is full (a Claude Code chat at 975K of 1M could not answer the
// transcript put on top of it; Discord: xiaoyumuxi), and a fresh session
// per call keeps an earlier summary out of the next.

// SummarySessionMark is ACP_SUMMARY_SESSION_MARK.
const SummarySessionMark = "#alma-summary-"

var summarySeq atomic.Int64

// SummarySessionKey is acpSummarySessionKey: the key a summariser call
// runs under, never a thread id.
func SummarySessionKey(threadID string) string {
	return threadID + SummarySessionMark + strconv.FormatInt(summarySeq.Add(1), 10)
}

// runSummaryStop runs a summary session's cleanup (Node: a dispose it does
// not wait for); tests run it in place.
var runSummaryStop = func(f func()) { go f() }

// SummaryModel is acpSummaryLanguageModelV3 on the Go host: a carries
// the agent's session config (no level or Fast: getAIModel's summary call
// passes neither).
func (h *Host) SummaryModel(threadID, providerID, modelID string, a *nodebridge.TurnACP) provider.LanguageModel {
	c := *a
	c.ReasoningEffort, c.FastMode = "", nil
	c.Config.Ultracode = false
	c.Config.UltracodeEffort = ""
	return &summaryModel{h: h, threadID: threadID, providerID: providerID, modelID: modelID, turnACP: c}
}

type summaryModel struct {
	h                             *Host
	threadID, providerID, modelID string
	turnACP                       nodebridge.TurnACP
}

func (m *summaryModel) Provider() string { return "acp" }
func (m *summaryModel) ModelID() string  { return m.modelID }
func (m *summaryModel) SupportedURLs(context.Context) map[string][]*regexp.Regexp {
	return map[string][]*regexp.Regexp{}
}

// open starts the call's session. Its context names the session, not the
// turn the summary is made for: the agent's tool calls are no part of the
// turn's message.
func (m *summaryModel) open(ctx context.Context) (context.Context, string, provider.LanguageModel, error) {
	key := SummarySessionKey(m.threadID)
	sctx := acpsession.WithTurn(ctx, key, "")
	c := m.turnACP
	lm, err := m.h.Model(sctx, &nodebridge.TurnPrepareResponse{ThreadID: key, ProviderID: m.providerID, ModelID: m.modelID, ACP: &c}, nil)
	if err != nil {
		m.h.stopSummary(key, nil)
		return nil, "", nil, err
	}
	return sctx, key, lm, nil
}

func (m *summaryModel) DoGenerate(ctx context.Context, opts provider.CallOptions) (*provider.GenerateResult, error) {
	sctx, key, lm, err := m.open(ctx)
	if err != nil {
		return nil, err
	}
	defer m.h.stopSummary(key, lm)
	return lm.DoGenerate(sctx, opts)
}

// DoStream ends the session with the stream: read to the end, failed, or
// given up (the consumer stopped, or ctx ended before it was read).
func (m *summaryModel) DoStream(ctx context.Context, opts provider.CallOptions) (*provider.StreamResult, error) {
	sctx, key, lm, err := m.open(ctx)
	if err != nil {
		return nil, err
	}
	res, err := lm.DoStream(sctx, opts)
	if err != nil {
		m.h.stopSummary(key, lm)
		return nil, err
	}
	var once sync.Once
	stop := func() { once.Do(func() { m.h.stopSummary(key, lm) }) }
	unwatch := context.AfterFunc(ctx, stop)
	inner := res.Stream
	out := *res
	out.Stream = func(yield func(provider.StreamPart) bool) {
		defer func() {
			unwatch()
			stop()
		}()
		if inner == nil {
			return
		}
		for part := range inner {
			if !yield(part) {
				return
			}
		}
	}
	return &out, nil
}

// stopSummary is cleanupLocalSessions(key): the call's agent stopped and
// what the host kept for it dropped.
func (h *Host) stopSummary(key string, lm provider.LanguageModel) {
	am, _ := lm.(*acp.Model)
	runSummaryStop(func() {
		h.mgr.CleanupThread(key)
		h.mu.Lock()
		delete(h.sources, key)
		delete(h.resets, key)
		if am != nil {
			delete(h.pins, am)
			delete(h.targets, am)
		}
		h.mu.Unlock()
	})
}
