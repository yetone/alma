package server

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"github.com/yetone/alma/server-go/internal/agentprofile"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/personal"
	"github.com/yetone/alma/server-go/internal/turnprep"
)

// G7 part 6c(b), the borrowed values: the three facts the turn_prompt
// frame's prompt and history sections carry from Node's process (nowMs,
// activityRecorder, ephemeralContext), read in Go. Where Node's frame has
// them they stay the frame's (the compare's byte match needs Node's clock),
// and Go's own reading is checked against them:
//
//	[GoPrepare] thread …: borrowed <name> agrees with Go
//	[GoPrepare] thread …: borrowed <name> differs from Go (<what>)
//
// Without Node's section Go's own is used. Kill ALMA_NODE_GEN_BORROWED=1
// (Node's values are then borrowed unchecked, as before).
func borrowedInGo() bool { return os.Getenv("ALMA_NODE_GEN_BORROWED") != "1" }

// borrowedClockSlack bounds how far Node's nowMs may sit from Go's entry
// clock for the clock to count as the same turn's.
const borrowedClockSlack = 5 * time.Second

// goEphemeral is the ephemeral context prepareTurn folds into an entered
// send, as Go reads it:
//
//   - the send's own (base: opts.ephemeralContext, G27 slice 5's thread
//     send; a client's entered send carries none);
//   - the background-completion drain (drainBgCompletionsForUserTurn) and
//     the resumable-harness notice, for a send with a text part, after it;
//   - personalAgent.contextFor, put first;
//   - a lead chat's leadService.contextFor, before that (G221).
//
// The drain's queue and isHarnessRunning are Node's: with no Node they are
// empty and false, and while Node runs Go reads them so too (the check
// against Node's text tells).
func threadIsolated(ctx context.Context, db *sql.DB, threadID string) bool {
	if db == nil || threadID == "" {
		return false
	}
	var meta sql.NullString
	if err := db.QueryRowContext(ctx, `SELECT "metadata" FROM "chat_threads" WHERE "id" = ?`, threadID).Scan(&meta); err != nil || !meta.Valid || meta.String == "" {
		return false
	}
	v, err := jsonx.Parse([]byte(meta.String))
	if err != nil {
		return false
	}
	o, ok := jsonx.AsObject(v)
	return ok && o.Val("isolated") == true
}

// shouldSuppressThinEphemeral mirrors Node's shouldSuppressEphemeralTemplates
// (P0-24 / Wave 3.2 P1-1): on DSH thinPrompt turns with chat.dshThinPrompt
// enabled (default true), suppress generic personal/lead boilerplate templates
// in ephemeralContext while honoring chat.dshThinPrompt=false rollback and
// leaving non-DSH agents untouched.
func shouldSuppressThinEphemeral(ctx context.Context, db *sql.DB, threadID, explicitModel string) bool {
	if db == nil {
		return false
	}
	modelStr := strings.TrimSpace(explicitModel)
	if modelStr == "" && threadID != "" {
		_ = db.QueryRowContext(ctx, `SELECT COALESCE(model, '') FROM chat_threads WHERE id = ?`, threadID).Scan(&modelStr)
	}
	if modelStr == "" {
		return false
	}
	providerID := modelStr
	if idx := strings.IndexByte(modelStr, ':'); idx > 0 {
		providerID = modelStr[:idx]
	}
	var typ, acpCmd string
	if err := db.QueryRowContext(ctx, `SELECT COALESCE(type, ''), COALESCE(acp_command, '') FROM providers WHERE id = ?`, providerID).Scan(&typ, &acpCmd); err != nil {
		return false
	}
	if typ != "acp" {
		return false
	}
	if !agentprofile.ForCommand(acpCmd, acpCmd).ThinPrompt {
		return false
	}
	return idleDshThinPromptEnabled(ctx, db)
}

func (s *Server) goEphemeral(ctx context.Context, db *sql.DB, threadID string, hasText bool, source, base string) (string, string) {
	return s.goEphemeralForModel(ctx, db, threadID, "", hasText, source, base)
}

func (s *Server) goEphemeralForModel(ctx context.Context, db *sql.DB, threadID, model string, hasText bool, source, base string) (string, string) {
	e := base
	// generateChatResponse folds the notice into a turn of a user message
	// that is not background-resume's.
	if hasText && source != "background-resume" {
		// Node's fold-in catches a failed read and goes on without it.
		if notice, err := harnessNotice(ctx, db, threadID); err == nil && notice != "" {
			if e != "" {
				e = e + "\n\n" + notice
			} else {
				e = notice
			}
		}
	}
	suppressThin := shouldSuppressThinEphemeral(ctx, db, threadID, model)
	if !suppressThin && !threadIsolated(ctx, db, threadID) && s.Personal != nil {
		if a := s.Personal.Current(); a != nil {
			if p, _ := a.ContextFor(ctx, threadID, source); p != "" {
				if companionPersonaOff(ctx, db) {
					p = personal.WithoutPersonalVoice(p)
				}
				if e != "" {
					e = p + "\n\n" + e
				} else {
					e = p
				}
			}
		}
	}
	// G221: a lead chat's roster and standing instructions, put first
	// (prepareTurn's lead step, after the personal one).
	// For DSH thinPrompt turns (suppressThin=true), strip the verbose How:
	// manual and retain only a compact <=3-line / <=300-cp <lead_roster>.
	if s.leads != nil {
		if l, ok := s.leads.ContextFor(threadID); ok && l != "" {
			if suppressThin {
				l = agentprofile.CompactLeadRosterForThinPrompt(l)
			}
			if l != "" {
				if e != "" {
					e = l + "\n\n" + e
				} else {
					e = l
				}
			}
		}
	}
	return e, ""
}

// companionPersonaOff is Settings → Chat → Companion persona off, as
// turn-prompt reads it (chat.companionEnabled exactly false); a failed read
// is on.
func companionPersonaOff(ctx context.Context, db *sql.DB) bool {
	if db == nil {
		return false
	}
	var raw string
	if db.QueryRowContext(ctx, `SELECT settings_data FROM app_settings WHERE id = 'default'`).Scan(&raw) != nil {
		return false
	}
	v, err := jsonx.Parse([]byte(raw))
	if err != nil {
		return false
	}
	o, ok := jsonx.AsObject(v)
	if !ok {
		return false
	}
	chat, ok := jsonx.AsObject(o.Val("chat"))
	if !ok {
		return false
	}
	on, isBool := chat.Val("companionEnabled").(bool)
	return isBool && !on
}

// harnessNotice is prepareTurn's resumable sprint-harness notice
// (getResumableHarnessMissionForThread, getSprintsByMissionId).
func harnessNotice(ctx context.Context, db *sql.DB, threadID string) (string, error) {
	var id, title, status string
	err := db.QueryRowContext(ctx, `SELECT id, title, status FROM agent_missions
		WHERE thread_id = ? AND harness_mode = 'sprint-harness' AND status IN ('running','failed')
		ORDER BY created_at DESC LIMIT 1`, threadID).Scan(&id, &title, &status)
	if err == sql.ErrNoRows {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var total, passed int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(status = 'passed'), 0) FROM mission_sprints WHERE mission_id = ?`, id).Scan(&total, &passed); err != nil {
		return "", err
	}
	progress := "not yet planned"
	if total > 0 {
		progress = fmt.Sprintf("%d/%d sprints passed", passed, total)
	}
	return `<system-notice>This thread has an unfinished sprint-harness mission: "` + title + `" ` +
		`(status: ` + status + `, ` + progress + `). If the user asks to continue that work, ` +
		`invoke the Task tool with handoff.harness set to { "enabled": true, "resume": true } — the ` +
		`mission reopens and resumes from its first unfinished sprint. Do NOT redo or hand-patch the ` +
		`work outside the harness; passed sprints are preserved. If the user instead asks for a NEW ` +
		`task, omit the resume flag so a fresh mission is planned.</system-notice>`, nil
}

func logBorrowed(threadID, name string, agrees bool, what string) {
	if agrees {
		log.Printf("[GoPrepare] thread %s: borrowed %s agrees with Go", threadID, name)
		return
	}
	log.Printf("[GoPrepare] thread %s: borrowed %s differs from Go (%s)", threadID, name, what)
}

// turnBorrowed fills bi's NowMs, Activity and Ephemeral for the entered
// send e from Node's frame in (its prompt and history sections) and Go's
// own reading of each.
func (s *Server) turnBorrowed(ctx context.Context, db *sql.DB, threadID string, e turnprep.EnteredSend, in *jsonx.Object, bi *turnprep.BodyInputs) {
	check := borrowedInGo()
	goNow := time.Now().UnixMilli()
	bi.NowMs = goNow
	if p, ok := jsonx.AsObject(in.Val("prompt")); ok && p.Has("nowMs") {
		bi.NowMs = p.Val("nowMs")
		if check {
			n, isNum := p.Val("nowMs").(float64)
			lo, hi := e.AtMs-borrowedClockSlack.Milliseconds(), goNow+borrowedClockSlack.Milliseconds()
			logBorrowed(threadID, "nowMs", isNum && int64(n) >= lo && int64(n) <= hi,
				fmt.Sprintf("node %v, Go's entry %d to %d", p.Val("nowMs"), e.AtMs, goNow))
		}
	}
	h, hasHistory := jsonx.AsObject(in.Val("history"))
	if !check {
		if hasHistory {
			if h.Has("activityRecorder") {
				bi.Activity = h.Val("activityRecorder")
			}
			if v, ok := h.Val("ephemeralContext").(string); ok && v != "" {
				bi.Ephemeral = v
			}
		}
		return
	}
	goAct := !bi.Isolated && activityRecorderOn(ctx, db)
	goEph, ephWhy := s.goEphemeralForModel(ctx, db, threadID, e.Model, e.HasText, e.Source(), e.Ephemeral)
	bi.Activity, bi.Ephemeral = goAct, goEph
	if !hasHistory {
		return
	}
	if h.Has("activityRecorder") {
		node := h.Val("activityRecorder")
		bi.Activity = node
		logBorrowed(threadID, "activityRecorder", node == goAct, fmt.Sprintf("node %v, Go %v", node, goAct))
	}
	// Node's text stays the turn's: the background-completion drain is
	// Node's queue, which Go cannot see.
	node, _ := h.Val("ephemeralContext").(string)
	bi.Ephemeral = node
	if node != "" {
		log.Printf("[GoPrepare] thread %s: body borrows the ephemeral context (%d chars)", threadID, len(node))
	}
	what := fmt.Sprintf("node %d chars, Go %d chars", len(node), len(goEph))
	if ephWhy != "" {
		what = ephWhy
	}
	logBorrowed(threadID, "ephemeralContext", ephWhy == "" && node == goEph, what)
}
