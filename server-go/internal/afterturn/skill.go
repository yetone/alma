package afterturn

// G5c-4 / G12: finalizeTurn's analyzeAndExtractSkill for a Go turn. The
// gate: the skillExtraction settings, the incognito check, the thread's
// cumulative tool-call parts (isToolCallPart: 'tool-<name>' and
// 'dynamic-tool', and the legacy 'tool-invocation') and the last analysis'
// count, which a re-analysis must at least double. A turn the gate skips
// only logs, as in Node. A turn that passes it is analyzed here
// (skillextract.go: the analysis and generation requests, the save into the
// personal skills directory, skillsManager's refresh through
// internal/skills, the progress frames and the metadata writes).
// Kill switch ALMA_NODE_GEN_SKILLS=1 (or ALMA_NODE_GEN_OWNER=1 /
// ALMA_NODE_GEN_REGISTRY=1): a passing turn goes to Node's own
// analyzeAndExtractSkill (threads-rt after-turn-node 'skill'), as do a row
// or setting Go cannot read as Node does.

import (
	"context"
	"database/sql"
	"log"
	"math"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/toolmodel"
)

// SkillsInGo: G12's skill analysis runs in Go (kill switch
// ALMA_NODE_GEN_SKILLS=1, implied by ALMA_NODE_GEN_OWNER=1 and
// ALMA_NODE_GEN_REGISTRY=1).
func SkillsInGo() bool {
	return os.Getenv("ALMA_NODE_GEN_SKILLS") != "1" && os.Getenv("ALMA_NODE_GEN_OWNER") != "1" &&
		os.Getenv("ALMA_NODE_GEN_REGISTRY") != "1"
}

// skill runs the gate for a Go turn and the analysis of a passing one.
func (s *Service) skill(threadID, messageID string) {
	ctx, cancel := background(threadID)
	defer cancel()
	g := checkSkillGate(ctx, s.DB(), threadID)
	switch {
	case !g.pass:
	case s.skillQuiet(ctx, s.DB(), threadID, time.Now()): // not wanted (skillquiet.go)
	case g.why != "analysis" || s.Skills == nil || s.WriteQuiet == nil || s.Broadcast == nil || !SkillsInGo():
		s.toNode(ctx, StepSkill, threadID, messageID, g.why)
	default:
		if err := s.extractSkill(ctx, threadID, messageID, g); err != nil {
			s.toNode(ctx, StepSkill, threadID, messageID, "skills: "+err.Error())
		}
	}
}

// gate is the gate's outcome and the counts the analysis goes on with.
type gate struct {
	pass  bool
	why   string
	total int
	last  float64
}

// skillGate is analyzeAndExtractSkill before its analysis: pass true when
// Node runs it (why says so), false when it skipped with Node's log line.
func skillGate(ctx context.Context, db *sql.DB, threadID string) (pass bool, why string) {
	g := checkSkillGate(ctx, db, threadID)
	return g.pass, g.why
}

func checkSkillGate(ctx context.Context, db *sql.DB, threadID string) gate {
	pass, why, total, last := skillGateCounts(ctx, db, threadID)
	return gate{pass, why, total, last}
}

func skillGateCounts(ctx context.Context, db *sql.DB, threadID string) (pass bool, why string, total int, last float64) {
	if db == nil {
		return true, "no database", 0, 0
	}
	enabled, min, ok := skillSettings(db)
	if !ok {
		return true, "settings", 0, 0
	}
	if !enabled {
		log.Print("[SkillExtraction] Disabled in settings")
		return false, "", 0, 0
	}
	var incognito, favorited, pinnedOrder sql.NullInt64
	var runKind sql.NullString
	const threadQuery = `SELECT is_incognito, is_favorited, favorite_pinned_order,
		CASE WHEN json_valid(metadata) THEN json_extract(metadata, '$.personalRun.kind') END
		FROM chat_threads WHERE id = ? LIMIT 1`
	switch err := db.QueryRowContext(ctx, threadQuery, threadID).Scan(&incognito, &favorited, &pinnedOrder, &runKind); {
	case err == sql.ErrNoRows:
	case err != nil:
		return true, "thread", 0, 0
	}
	if incognito.Valid && incognito.Int64 != 0 {
		log.Print("[SkillExtraction] Skipping - incognito thread")
		return false, "", 0, 0
	}
	// The parent receives a report without the skill card. Match the sidebar's
	// bgRunTucked rule for dispatches, leaving automatic saves alone.
	if runKind.String == "dispatch" && favorited.Int64 == 0 && !pinnedOrder.Valid && !skillAutoSave(db) {
		log.Print("[SkillExtraction] Skipping - background dispatch")
		return false, "", 0, 0
	}
	total, last, ok = skillToolCalls(ctx, db, threadID)
	if !ok {
		return true, "messages", 0, 0
	}
	if float64(total) < min {
		log.Printf("[SkillExtraction] Skipping - only %d cumulative tool calls (min: %s)", total, jsNum(min))
		return false, "", 0, 0
	}
	// A re-analysis waits until the thread has at least doubled its tool
	// calls since the last one (and gained min or more).
	if fresh, need := float64(total)-last, math.Max(min, last); last > 0 && fresh < need {
		log.Printf("[SkillExtraction] Skipping - only %s new tool calls since last analysis at %s (need %s)", jsNum(fresh), jsNum(last), jsNum(need))
		return false, "", 0, 0
	}
	return true, "analysis", total, last
}

// skillAutoSave is skillExtraction.autoSave: true saves an extracted skill
// at once; anything else (the default) leaves it a suggestion.
func skillAutoSave(db *sql.DB) bool {
	v, err := toolmodel.Setting(db, "skillExtraction", "autoSave")
	return err == nil && v == true
}

// skillSettings is getSkillExtractionSettings: enabled ?? true (as a
// truthiness) and minToolCalls ?? 5; ok false where the comparison would
// not be a number's (Node runs it).
func skillSettings(db *sql.DB) (enabled bool, min float64, ok bool) {
	e, err := toolmodel.Setting(db, "skillExtraction", "enabled")
	if err != nil {
		return false, 0, false
	}
	m, err := toolmodel.Setting(db, "skillExtraction", "minToolCalls")
	if err != nil {
		return false, 0, false
	}
	enabled = e == nil || jsonx.Truthy(e)
	switch x := m.(type) {
	case nil:
		min = 5
	case float64:
		min = x
	default:
		return false, 0, false
	}
	return enabled, min, true
}

// skillToolCalls counts the thread's tool-call parts and the
// largest skillExtractionToolCallCount of an analyzed row; ok false for a
// row Node would read differently or throw on.
func skillToolCalls(ctx context.Context, db *sql.DB, threadID string) (total int, last float64, ok bool) {
	rows, err := db.QueryContext(ctx, `SELECT "message", "metadata" FROM "chat_messages" WHERE "thread_id" = ?`, threadID)
	if err != nil {
		return 0, 0, false
	}
	defer rows.Close()
	for rows.Next() {
		var msgText, metaText sql.NullString
		if err := rows.Scan(&msgText, &metaText); err != nil {
			return 0, 0, false
		}
		if !msgText.Valid {
			return 0, 0, false
		}
		mv, err := jsonx.Parse([]byte(msgText.String))
		if err != nil {
			return 0, 0, false
		}
		msg, isObj := jsonx.AsObject(mv)
		if !isObj {
			return 0, 0, false
		}
		if parts := msg.Val("parts"); jsonx.Truthy(parts) {
			list, isArr := parts.([]any)
			if !isArr {
				return 0, 0, false // for..of over a non-array
			}
			for _, p := range list {
				if isToolCallPart(p) {
					total++
				}
			}
		}
		if !metaText.Valid {
			continue
		}
		v, err := jsonx.Parse([]byte(metaText.String))
		if err != nil {
			return 0, 0, false
		}
		meta, isObj := jsonx.AsObject(v)
		if !isObj {
			if v == nil {
				continue
			}
			return 0, 0, false
		}
		if !jsonx.Truthy(meta.Val("skillExtractionAnalyzed")) {
			continue
		}
		switch c := meta.Val("skillExtractionToolCallCount").(type) {
		case float64:
			if c != 0 && !math.IsNaN(c) {
				last = math.Max(last, c)
			}
		default:
			if jsonx.Truthy(c) {
				return 0, 0, false // Math.max of a non-number
			}
		}
	}
	return total, last, rows.Err() == nil
}

// isToolCallPart is skill-extraction.ts's isToolCallPart: a part whose
// type is a string starting 'tool-' (AI SDK 5's tool-<name>, the legacy
// tool-invocation) or 'dynamic-tool'.
func isToolCallPart(p any) bool {
	po, ok := jsonx.AsObject(p)
	if !ok {
		return false
	}
	t, ok := po.Val("type").(string)
	return ok && (strings.HasPrefix(t, "tool-") || t == "dynamic-tool")
}

// jsNum is String(n) for the numbers the log lines print.
func jsNum(f float64) string {
	if f == math.Trunc(f) && math.Abs(f) < 1e21 {
		return strconv.FormatFloat(f, 'f', -1, 64)
	}
	return strconv.FormatFloat(f, 'g', -1, 64)
}
