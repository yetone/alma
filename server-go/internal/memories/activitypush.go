package memories

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"os"
	"strconv"
	"strings"

	"github.com/yetone/alma/server-go/internal/dbrow"
	"github.com/yetone/alma/server-go/internal/embeddings"
	"github.com/yetone/alma/server-go/internal/httpx"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/nodebridge"
	"github.com/yetone/alma/server-go/internal/store"
	"github.com/yetone/alma/server-go/internal/toolgen"
)

// go-bridge(activity-memory): G322. The activity analyzer's memory push
// (pushActivityMemory in electron/services/activityAnalyzer.ts, reached
// through /__alma_go/activity/memory-push) runs here: each candidate is
// embedded with the default local model, checked against similar memories
// by the tool model (addMemoryWithLLMDedup) and stored. It woke Node once
// an hour on an idle Mac.
//
// Node still takes the push, or the rest of it from the candidate Go
// stopped at, when:
//   - ALMA_NODE_ACTIVITY_MEMORY=1 (the kill switch);
//   - Go does not run the default local model, or it is not downloaded
//     (Node downloads it);
//   - the model is a plugin provider's, or a request Go does not port;
//   - the memory store is not Go's to read (no DB, a readiness error);
//   - the push has a shape the analyzer does not send.

// ActivityEmbed is the default local model (localembed.Runner.Embed with
// model ""): an error wrapping localembed.ErrNode leaves the text to Node.
type ActivityEmbed func(ctx context.Context, text string) ([]float32, error)

var importanceByType = map[string]float64{"feedback": 0.8, "user": 0.8, "project": 0.7, "reference": 0.7}

type activityCandidate struct {
	typ, content string
	why          *string
	raw          any
}

// ActivityMemoryPush answers the analyzer's push in Go; node is the bridge
// (nodebridge.ActivityMemoryPush) and isNode says an embed error is Node's.
func (s *Service) ActivityMemoryPush(embed ActivityEmbed, isNode func(error) bool, node func(ctx context.Context, body json.RawMessage) error) func(ctx context.Context, body json.RawMessage) error {
	return func(ctx context.Context, body json.RawMessage) error {
		// toNode names why Node takes the push (no memory content): the
		// push wakes a parked Node, and the log is how a wake is traced.
		toNode := func(why string) error {
			log.Printf("[ActivityAnalyzer] memory push left to Node: %s", why)
			return node(httpx.WithDeferWhy(ctx, activityWhy(why)), body)
		}
		if os.Getenv("ALMA_NODE_ACTIVITY_MEMORY") == "1" || (s.Embed == nil && embed == nil) || s.Gen == nil || loneSurrogate.Match(body) {
			return toNode("kill switch, or no embedder or tool model")
		}
		v, err := jsonx.Parse(body)
		if err != nil {
			return toNode("body is not JSON")
		}
		push, ok := jsonx.AsObject(v)
		if !ok {
			return toNode("body is not an object")
		}
		sessionID, ok1 := push.Val("sessionId").(string)
		model, ok2 := push.Val("model").(string)
		list, ok3 := push.Val("candidates").([]any)
		var project string
		switch p := push.Val("project").(type) {
		case nil:
		case string:
			project = jsonx.TrimJS(p)
		default:
			ok1 = false
		}
		if !ok1 || !ok2 || !ok3 {
			return toNode("push shape")
		}
		cands := make([]activityCandidate, len(list))
		for i, e := range list {
			o, ok := jsonx.AsObject(e)
			if !ok {
				return toNode("candidate is not an object")
			}
			c := activityCandidate{raw: e}
			c.typ, ok1 = o.Val("type").(string)
			c.content, ok2 = o.Val("content").(string)
			if _, known := importanceByType[c.typ]; !ok1 || !ok2 || !known {
				return toNode("candidate type")
			}
			switch w := o.Val("why").(type) {
			case nil:
			case string:
				c.why = &w
			default:
				return toNode("candidate why")
			}
			cands[i] = c
		}
		rest := func(i int, why string) error {
			log.Printf("[ActivityAnalyzer] memory push left to Node from candidate %d: %s", i, why)
			out := push.Clone()
			tail := make([]any, 0, len(cands)-i)
			for _, c := range cands[i:] {
				tail = append(tail, c.raw)
			}
			out.Set("candidates", tail)
			return node(httpx.WithDeferWhy(ctx, why), json.RawMessage(jsonx.Marshal(out)))
		}

		// The bridge: parseModelString, then getAIModelByProviderId.
		pid, mid, ok := embeddings.ParseModelString(model)
		if !ok {
			return nil
		}
		if m, err := s.Gen.Model(ctx, pid, mid, toolgen.Usage{}); err != nil {
			return toNode("tool model: " + err.Error())
		} else if m == nil {
			return nil
		}
		// memoryService.isReady()
		if s.DB == nil || s.Ready == nil {
			return toNode("no DB")
		}
		db := s.DB()
		if db == nil {
			return toNode("no DB")
		}
		ready, err := s.Ready(ctx)
		if err != nil {
			return toNode("readiness: " + err.Error())
		}
		if !ready || len(cands) == 0 {
			return nil
		}
		p := &activityPush{s: s, db: db, pid: pid, mid: mid}
		for i, c := range cands {
			content := jsonx.TrimJS(c.content)
			if content == "" {
				continue
			}
			var (
				emb *nodebridge.MemoryEmbedding
				vec []float32
			)
			useLocalFallback := true
			if s.Embed != nil {
				e, err := s.Embed(ctx, &content)
				if err != nil {
					why := "the embedding model is Node's"
					if d := httpx.DeferWhy(err); d != "" {
						why += ": " + d
					}
					return rest(i, why)
				}
				if !e.NoProvider {
					useLocalFallback = false
					if e.Failed || e.Unusual {
						log.Printf("[ActivityAnalyzer] memory embedding unavailable, skipping memory push: %s", e.Restore)
						return nil
					}
					v, ok := queryVector(e.JSON)
					if !ok || len(v) == 0 || len(v) != e.Dims {
						return rest(i, "a non-finite embedding")
					}
					emb, vec = e, v
				}
			}
			if useLocalFallback {
				if embed == nil {
					return rest(i, "no embedding model")
				}
				v, err := embed(ctx, content)
				if err != nil && isNode != nil && isNode(err) {
					why := "the embedding model is Node's"
					if d := httpx.DeferWhy(err); d != "" {
						why += ": " + d // G374d: which case, a fixed phrase
					}
					return rest(i, why)
				}
				e, vecOK := activityEmbedding(v)
				if err != nil || !vecOK {
					if err == nil {
						return rest(i, "a non-finite embedding") // a vector Node would write as JSON nulls
					}
					log.Printf("[ActivityAnalyzer] local embedding unavailable, skipping memory push: %v", err)
					return nil
				}
				emb, vec = e, v
			}
			meta := jsonx.NewObject()
			meta.Set("source", "auto")
			if project != "" {
				meta.Set("tags", []any{c.typ, "project:" + project})
			} else {
				meta.Set("tags", []any{c.typ})
			}
			meta.Set("importance", importanceByType[c.typ])
			if c.why != nil {
				if why := jsonx.TrimJS(*c.why); why != "" {
					meta.Set("rationale", why)
				}
			}
			meta.Set("activitySource", activitySource)
			meta.Set("activitySessionId", sessionID)
			skipped, reason, err := p.add(ctx, content, emb, vec, meta)
			switch {
			case errors.Is(err, errDefer):
				return rest(i, "the dedup is Node's")
			case err != nil:
				log.Printf("[ActivityAnalyzer] addMemoryWithLLMDedup failed: %v", err)
			case skipped:
				log.Printf("[ActivityAnalyzer] dedup skipped candidate (%s): %s", c.typ, reason)
			}
		}
		return nil
	}
}

// activityWhy is the wake reason's why for a push left to Node (G374d): the
// logged why without an error's text.
func activityWhy(why string) string {
	for _, k := range []string{"tool model", "readiness"} {
		if strings.HasPrefix(why, k+": ") {
			return k
		}
	}
	return why
}

// activityEmbedding is JSON.stringify(embedding) of a vector sqlite-vec
// reads back as the same floats.
func activityEmbedding(v []float32) (*nodebridge.MemoryEmbedding, bool) {
	if len(v) == 0 {
		return nil, false
	}
	arr := make([]any, len(v))
	for i, x := range v {
		f := float64(x)
		if math.IsInf(f, 0) || math.IsNaN(f) {
			return nil, false
		}
		arr[i] = f
	}
	return &nodebridge.MemoryEmbedding{JSON: string(jsonx.Marshal(arr)), Dims: len(arr)}, true
}

type activityPush struct {
	s        *Service
	db       *sql.DB
	pid, mid string
}

// add is memoryService.addMemoryWithLLMDedup(content, embedding, llmModel,
// {metadata}): no thread, message or user, and every user's memories are
// candidates (userIds undefined).
func (p *activityPush) add(ctx context.Context, content string, emb *nodebridge.MemoryEmbedding, vec []float32, meta *jsonx.Object) (skipped bool, reason string, err error) {
	var results []any
	err = writeTx(ctx, p.db, func(tx *sql.Tx) error {
		return store.WithScanCache(tx, func() (err error) {
			results, err = searchTx(p.db, tx, vec, searchOpts{limit: 5, threshold: 0.3, skipAccessUpdate: true})
			return err
		})
	})
	if err != nil {
		return false, "", err
	}
	if len(results) > 0 {
		cands := make([]*sleepMemory, len(results))
		lines := make([]string, len(results))
		log.Printf("[Memory] Dedup: %d similar candidate(s)", len(results))
		for i, r := range results {
			m, err := toSleepMemory(r)
			if err != nil {
				return false, "", errDefer
			}
			cands[i] = m
			tag, err := durabilityTag(m)
			if err != nil {
				return false, "", err
			}
			score, _ := m.row.Val("score").(float64)
			log.Printf("[Memory]   %d. score=%s: %q...", i+1, strconv.FormatFloat(score, 'f', 3, 64), jsSubstring(m.content, 60))
			lines[i] = strconv.Itoa(i+1) + ". " + tag + " " + m.content + " " + memoryTemporalContext(m)
		}
		self := &sleepMemory{createdAt: dbrow.Now(), metadata: meta}
		prompt := memoryTimeRules + "\n\nNew memory to add: \"" + content + "\" " + memoryTemporalContext(self) + "\n\nExisting memories in the database:\n" + strings.Join(lines, "\n") + dedupTail
		text, ok, err := p.s.Gen.Prompt(ctx, p.pid, p.mid, prompt, toolgen.Usage{})
		switch {
		case errors.Is(err, toolgen.ErrNode):
			return false, "", errDefer
		case err == nil && !ok:
			err = errors.New("tool model unavailable")
		}
		if err != nil {
			log.Printf("[Memory] Dedup LLM call failed, proceeding with add: %v", err)
		} else {
			log.Printf("[Memory] Dedup LLM response: %s", text)
			if span := objectSpan.FindString(text); span != "" {
				v, err := jsonx.Parse([]byte(span))
				if err != nil {
					log.Print("[Memory] Failed to parse dedup response, proceeding with add")
				} else if o, ok := jsonx.AsObject(v); ok && o.Val("isDuplicate") == true {
					reason := dupReason(o, cands)
					log.Printf("[Memory] Skipping duplicate — %s", reason)
					return true, reason, nil
				}
			}
		}
	}
	err = writeTx(ctx, p.db, func(tx *sql.Tx) error {
		_, err := insertMemory(tx, content, emb, addOpts{metadata: meta})
		return err
	})
	return false, "", err
}

// dupReason is `parsed.reason || (dup ? 'duplicate of #N' : 'LLM marked
// as duplicate')`.
func dupReason(o *jsonx.Object, cands []*sleepMemory) string {
	switch r := o.Val("reason").(type) {
	case string:
		if r != "" {
			return r
		}
	case float64:
		if r != 0 && !math.IsNaN(r) {
			return jsNumber(r)
		}
	case bool:
		if r {
			return "true"
		}
	case nil:
	default:
		return string(jsonx.Marshal(r))
	}
	if n, ok := o.Val("duplicateOf").(float64); ok && n-1 >= 0 && n == math.Trunc(n) && int(n-1) < len(cands) {
		return fmt.Sprintf("duplicate of #%d", int(n))
	}
	return "LLM marked as duplicate"
}

func jsNumber(f float64) string {
	return string(jsonx.Marshal(f))
}

// jsSubstring is s.substring(0, n) in UTF-16 units.
func jsSubstring(s string, n int) string {
	units := 0
	for i, r := range s {
		w := 1
		if r > 0xFFFF {
			w = 2
		}
		if units+w > n {
			return s[:i]
		}
		units += w
	}
	return s
}
