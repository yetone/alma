package legion

// cost.go is cost.ts: what a herdr agent has spent since a time, from its
// session file (Claude Code's usage records; Codex's token counts).

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// Pricing is a ModelPricing: dollars per million tokens.
type Pricing struct {
	Input, Output, CacheRead, CacheWrite float64
}

// PricingOf reads a ModelPricing; nil for none.
func PricingOf(v any) *Pricing {
	o, ok := jsonx.AsObject(v)
	if !ok {
		return nil
	}
	n := func(k string) float64 { f, _ := o.Val(k).(float64); return f }
	return &Pricing{Input: n("input"), Output: n("output"), CacheRead: n("cacheRead"), CacheWrite: n("cacheWrite")}
}

// Usage is a TokenUsage.
type Usage struct {
	Input, Output, CachedInput, CacheWriteInput float64
}

// Cost is calculateCost(u, p).totalCost.
func Cost(u Usage, p *Pricing) float64 {
	if p == nil {
		return 0
	}
	var in, out, read, write float64
	if p.Input != 0 {
		in = u.Input / 1_000_000 * p.Input
	}
	if p.Output != 0 {
		out = u.Output / 1_000_000 * p.Output
	}
	if p.CacheRead != 0 && u.CachedInput != 0 {
		read = u.CachedInput / 1_000_000 * p.CacheRead
	}
	if p.CacheWrite != 0 && u.CacheWriteInput != 0 {
		write = u.CacheWriteInput / 1_000_000 * p.CacheWrite
	}
	return in + out + read + write
}

// CostOfTotals is calculateCostOfTotals(u, p).totalCost: Cost for a usage as
// Alma records it, whose Input counts every token sent, cached ones too. Those
// are taken out of Input first, so that each is paid for once. A model without
// a cache price of its own pays the input price for them.
func CostOfTotals(u Usage, p *Pricing) float64 {
	if p == nil {
		return 0
	}
	q := *p
	if q.CacheRead == 0 {
		q.CacheRead = q.Input
	}
	if q.CacheWrite == 0 {
		q.CacheWrite = q.Input
	}
	u.Input = math.Max(0, u.Input-u.CachedInput-u.CacheWriteInput)
	return Cost(u, &q)
}

const sessionMaxBytes = 64 << 20

// SessionCost sums the session's usage records at or after since (ms);
// ok false when the file is not one it reads.
func SessionCost(file string, since int64, price func(model string) *Pricing) (float64, bool) {
	st, err := os.Stat(file)
	if err != nil || st.Size() > sessionMaxBytes {
		return 0, false
	}
	return NewSessionMeter(file, since).Read(price)
}

// SessionMeter adds up what a session has spent as its file grows: every
// Read goes on where the last one ended, so a long session is not read again
// from its start. The agents a Claude Code session starts write files of
// their own beside it, and are counted with it.
type SessionMeter struct {
	since   int64
	main    *costTail
	subs    map[string]*costTail
	counted map[string]bool
	total   float64
	seen    bool
}

// NewSessionMeter counts file's usage records at or after since (ms).
func NewSessionMeter(file string, since int64) *SessionMeter {
	return &SessionMeter{since: since, main: &costTail{file: file}, subs: map[string]*costTail{}, counted: map[string]bool{}}
}

// File is the session file it reads.
func (s *SessionMeter) File() string { return s.main.file }

// Read takes in what was written since the last Read; ok false while the
// session has no usage record it can count.
func (s *SessionMeter) Read(price func(model string) *Pricing) (float64, bool) {
	s.main.read(s, price)
	names, _ := filepath.Glob(filepath.Join(globQuote(strings.TrimSuffix(s.main.file, ".jsonl")), "subagents", "*.jsonl"))
	for _, f := range names {
		t := s.subs[f]
		if t == nil {
			t = &costTail{file: f}
			s.subs[f] = t
		}
		t.read(s, price)
	}
	return s.total, s.seen
}

// globQuote keeps a folder's own *, ? and [ from being read as a pattern.
func globQuote(p string) string {
	if filepath.Separator == '\\' {
		return p
	}
	return strings.NewReplacer(`\`, `\\`, `*`, `\*`, `?`, `\?`, `[`, `\[`).Replace(p)
}

// costTail is one file and how far it has been read.
type costTail struct {
	file  string
	off   int64
	model string // Codex's, named once a turn
}

func (t *costTail) read(s *SessionMeter, price func(model string) *Pricing) {
	f, err := os.Open(t.file)
	if err != nil {
		return
	}
	defer f.Close()
	// A file that got shorter was written anew. What it was is spent, and its
	// messages are known by their ids.
	if st, err := f.Stat(); err != nil || st.Size() < t.off {
		t.off = 0
	}
	if _, err := f.Seek(t.off, io.SeekStart); err != nil {
		return
	}
	r := bufio.NewReaderSize(f, 1<<16)
	for {
		line, err := r.ReadBytes('\n')
		if err != nil {
			// The last line may still be being written: only a whole one counts.
			if len(line) > 0 && t.line(s, line, price) {
				t.off += int64(len(line))
			}
			return
		}
		t.off += int64(len(line))
		t.line(s, line, price)
	}
}

// line counts one record; false when it is not whole JSON.
func (t *costTail) line(s *SessionMeter, line []byte, price func(model string) *Pricing) bool {
	if !bytes.Contains(line, []byte("usage")) && !bytes.Contains(line, []byte("token_count")) && !bytes.Contains(line, []byte("turn_context")) {
		return json.Valid(line)
	}
	n := func(v any) float64 {
		if f, ok := v.(float64); ok && f > 0 && !math.IsInf(f, 0) {
			return f
		}
		return 0
	}
	get := func(v any, path ...string) any {
		for _, k := range path {
			o, ok := jsonx.AsObject(v)
			if !ok {
				return nil
			}
			v = o.Val(k)
		}
		return v
	}
	v, err := jsonx.Parse(line)
	if err != nil {
		return false
	}
	e, ok := jsonx.AsObject(v)
	if !ok {
		return true
	}
	at, hasAt := int64(0), false
	if ts, ok := e.Val("timestamp").(string); ok {
		at, hasAt = parseTime(ts)
	}
	if e.Val("type") == "turn_context" {
		if m, ok := get(e, "payload", "model").(string); ok {
			t.model = m
		}
	}
	if e.Val("type") == "event_msg" && get(e, "payload", "type") == "token_count" {
		u := get(e, "payload", "info", "last_token_usage")
		if !jsonx.Truthy(u) || !hasAt || at < s.since {
			return true
		}
		s.seen = true
		cached := n(get(u, "cached_input_tokens"))
		s.total += Cost(Usage{Input: math.Max(0, n(get(u, "input_tokens"))-cached), Output: n(get(u, "output_tokens")), CachedInput: cached}, price(t.model))
		return true
	}
	m := e.Val("message")
	u := get(m, "usage")
	if !jsonx.Truthy(u) || !hasAt || at < s.since {
		return true
	}
	once := func(id string) bool {
		if id == "" {
			return true
		}
		if s.counted[id] {
			return false
		}
		s.counted[id] = true
		return true
	}
	model, _ := get(m, "model").(string)
	// pi and omp: the entry has the id, and the message its own price.
	if e.Val("type") == "message" && get(m, "role") == "assistant" {
		id, _ := e.Val("id").(string)
		if !once(id) {
			return true
		}
		s.seen = true
		if c, ok := get(u, "cost", "total").(float64); ok && c > 0 && !math.IsInf(c, 0) {
			s.total += c
			return true
		}
		s.total += Cost(Usage{
			Input:           n(get(u, "input")),
			Output:          n(get(u, "output")),
			CachedInput:     n(get(u, "cacheRead")),
			CacheWriteInput: n(get(u, "cacheWrite")),
		}, price(model))
		return true
	}
	if e.Val("type") != "assistant" {
		return true
	}
	id, _ := get(m, "id").(string)
	if !once(id) {
		return true
	}
	s.seen = true
	s.total += Cost(Usage{
		Input:           n(get(u, "input_tokens")),
		Output:          n(get(u, "output_tokens")),
		CachedInput:     n(get(u, "cache_read_input_tokens")),
		CacheWriteInput: n(get(u, "cache_creation_input_tokens")),
	}, price(model))
	return true
}

// parseTime is Date.parse for the ISO stamps session files carry.
func parseTime(s string) (int64, bool) {
	s = strings.TrimSpace(s)
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t.UnixMilli(), true
	}
	// No zone: local time, as Date.parse reads a date-time; a bare date is UTC.
	if t, err := time.ParseInLocation("2006-01-02T15:04:05.999999999", s, time.Local); err == nil {
		return t.UnixMilli(), true
	}
	if t, err := time.Parse("2006-01-02", s); err == nil {
		return t.UnixMilli(), true
	}
	return 0, false
}
