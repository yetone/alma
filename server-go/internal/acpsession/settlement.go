package acpsession

import (
	"slices"
	"sync"

	"github.com/yetone/alma/server-go/ai"
	"github.com/yetone/alma/server-go/ai/jsjson"
	"github.com/yetone/alma/server-go/internal/lazyre"
)

// toolPartSettlement.ts: what a tool part becomes when its turn ends without
// a result, and the results ACP agents report only through tool_call_update.

// NoToolResultRecorded is NO_TOOL_RESULT_RECORDED.
const NoToolResultRecorded = "No result was recorded for this tool call (the turn ended before its output reached Alma)."

const maxSideChannelResults = 2000

// SideChannelResult is a result reported through tool_call_update.
type SideChannelResult struct {
	Output  any
	IsError bool
}

type sideEntry struct {
	res SideChannelResult
	seq uint64
}

type sideKey struct {
	threadID, toolCallID string
}

// All threads share one bound and sequence, but never a lookup key.
type sideStore struct {
	mu    sync.Mutex
	seq   uint64
	order []sideKey
	m     map[sideKey]sideEntry
}

// SideChannel is one thread's view of the bounded result store.
type SideChannel struct {
	*sideStore
	threadID string
}

// NewSideChannel returns an empty store.
func NewSideChannel() *SideChannel {
	return &SideChannel{sideStore: &sideStore{m: map[sideKey]sideEntry{}}}
}

// ForThread binds both reads and writes, including duplicate-ID fallback.
func (c *SideChannel) ForThread(threadID string) *SideChannel {
	return &SideChannel{sideStore: c.sideStore, threadID: threadID}
}

var dupSuffixRE = lazyre.New(`_dup_\d+$`)

// Seq returns the current monotonic write sequence number.
func (c *SideChannel) Seq() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.seq
}

// Record is recordSideChannelToolResult.
func (c *SideChannel) Record(toolCallID string, r SideChannelResult) {
	if toolCallID == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.seq++
	key := sideKey{c.threadID, toolCallID}
	c.removeLocked(key)
	c.m[key] = sideEntry{res: r, seq: c.seq}
	c.order = append(c.order, key)
	for len(c.order) > maxSideChannelResults {
		delete(c.m, c.order[0])
		c.order = c.order[1:]
	}
}

func (c *SideChannel) removeLocked(key sideKey) {
	if _, ok := c.m[key]; ok {
		delete(c.m, key)
		i := slices.Index(c.order, key)
		c.order = slices.Delete(c.order, i, i+1)
	}
}

// Delete removes any stale cached result for toolCallID (and its base id when
// suffixed) so a reused ACP tool call id never inherits a previous run's output.
func (c *SideChannel) Delete(toolCallID string) {
	if toolCallID == "" {
		return
	}
	base := dupSuffixRE.ReplaceAllString(toolCallID, "")
	c.mu.Lock()
	defer c.mu.Unlock()
	c.removeLocked(sideKey{c.threadID, toolCallID})
	if base != toolCallID {
		c.removeLocked(sideKey{c.threadID, base})
	}
}

// Get is getSideChannelToolResult: the id, else its _dup_N base.
func (c *SideChannel) Get(toolCallID string) (SideChannelResult, bool) {
	return c.GetSince(toolCallID, 0)
}

// GetSince returns a recorded result only if it was written strictly after minSeq.
func (c *SideChannel) GetSince(toolCallID string, minSeq uint64) (SideChannelResult, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.m[sideKey{c.threadID, toolCallID}]; ok && e.seq > minSeq {
		return e.res, true
	}
	base := dupSuffixRE.ReplaceAllString(toolCallID, "")
	if base != toolCallID {
		if e, ok := c.m[sideKey{c.threadID, base}]; ok && e.seq > minSeq {
			return e.res, true
		}
	}
	return SideChannelResult{}, false
}

// Clear drops this thread's results without resetting the sequence.
func (c *SideChannel) Clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.order = slices.DeleteFunc(c.order, func(key sideKey) bool {
		if key.threadID != c.threadID {
			return false
		}
		delete(c.m, key)
		return true
	})
}

// IsUnfinishedToolState: input-streaming or input-available.
func IsUnfinishedToolState(s string) bool { return s == "input-streaming" || s == "input-available" }

func hasOutput(v any) bool {
	if v == nil || jsjson.IsUndefined(v) || v == ai.JSNull {
		return false
	}
	s, isStr := v.(string)
	return !isStr || s != ""
}

// Settled is a settled part's state, output (nil = dropped) and error text.
type Settled struct {
	State     string
	Output    any
	ErrorText string
}

// SettleUnfinishedToolPart is settleUnfinishedToolPart over a part's state
// and output; a finished part comes back as it is.
func SettleUnfinishedToolPart(state string, output any, side *SideChannelResult) Settled {
	if !IsUnfinishedToolState(state) {
		return Settled{State: state, Output: output}
	}
	if side != nil {
		if side.IsError {
			text, _ := side.Output.(string)
			if text == "" {
				text = "Tool execution failed"
			}
			return Settled{State: "output-error", Output: output, ErrorText: text}
		}
		out := side.Output
		if out == nil || jsjson.IsUndefined(out) {
			out = ""
		}
		return Settled{State: "output-available", Output: out}
	}
	if hasOutput(output) {
		return Settled{State: "output-available", Output: output}
	}
	return Settled{State: "output-error", ErrorText: NoToolResultRecorded}
}
