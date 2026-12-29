package turns

// go-bridge(turncontexts), request build R1: a Go-driven turn's turn
// contexts (electron/turnContext.ts placeTurnContexts and the save that
// follows it in prepareTurnRequest) are placed here, before the prompt-cache
// markers, as prepare placed them before its own. With
// ALMA_GO_TURN_CONTEXTS=1 in Node's env a goDriven prepare whose markers are
// Go's (and whose model is not a Gemini image model) sends `turnContexts`
// ({userIds, memory, dynamic, fileMemory, once}: the user message ids and the
// fresh context) instead of placing them; a prepare Node ends up streaming
// itself places them at streamTurn's start (applyDeferredTurnContexts).
//
// Kill switch ALMA_NODE_GEN_TURN_CONTEXTS=1 (or ALMA_NODE_GEN_OWNER=1 /
// ALMA_NODE_GEN_REGISTRY=1): Go does not set the env and Node places them.

import (
	"context"
	"database/sql"
	"log"
	"os"
	"strings"
	"time"

	"github.com/yetone/alma/server-go/ai"
	"github.com/yetone/alma/server-go/internal/nodebridge"
)

// TurnContextsEnv tells Node that Go places a Go-driven turn's contexts.
const TurnContextsEnv = "ALMA_GO_TURN_CONTEXTS"

// TurnContextsEnabled: request build slice R1 is on.
func TurnContextsEnabled() bool {
	return os.Getenv("ALMA_NODE_GEN_TURN_CONTEXTS") != "1" && os.Getenv("ALMA_NODE_GEN_OWNER") != "1" &&
		os.Getenv("ALMA_NODE_GEN_REGISTRY") != "1"
}

// TurnContextsChildEnv sets TurnContextsEnv=1 when Go streams turns and R1 is on.
func TurnContextsChildEnv(env []string, goTurns bool) []string {
	out := env[:0:0]
	for _, kv := range env {
		if !strings.HasPrefix(kv, TurnContextsEnv+"=") {
			out = append(out, kv)
		}
	}
	if goTurns && TurnContextsEnabled() {
		out = append(out, TurnContextsEnv+"=1")
	}
	return out
}

// turnContext is turnContext.ts's TurnContext.
type turnContext struct{ memory, dynamic string }

// applyTurnContext is turnContext.ts's: the memory as a text part (or a
// prefix) of its own, then the `[Context: …]` block on the first text part.
func applyTurnContext(m *ai.ModelMessage, c turnContext) {
	if c.memory != "" {
		if !m.HasParts() {
			m.Content = c.memory + "\n\n" + m.Content
		} else {
			m.Parts = append([]ai.ModelPart{ai.TextPart(c.memory)}, m.Parts...)
		}
	}
	if c.dynamic == "" {
		return
	}
	block := "[Context: " + c.dynamic + "]\n\n"
	if !m.HasParts() {
		m.Content = block + m.Content
		return
	}
	for i := range m.Parts {
		if m.Parts[i].Type == "text" {
			parts := append([]ai.ModelPart{}, m.Parts...)
			parts[i].Text = block + parts[i].Text
			m.Parts = parts
			return
		}
	}
	// contextBlock.trimEnd(): the block ends in "]" before its "\n\n".
	m.Parts = append([]ai.ModelPart{ai.TextPart("[Context: " + c.dynamic + "]")}, m.Parts...)
}

// newOnceBlocks is turnContext.ts's: the once blocks (each "<tag>…</tag>")
// the history does not already say, judged by the last block of the kind.
func newOnceBlocks(once []string, earlier []turnContext) []string {
	var out []string
next:
	for _, block := range once {
		tag := block[:strings.IndexByte(block, '>')+1]
		for i := len(earlier) - 1; i >= 0; i-- {
			if !strings.Contains(earlier[i].dynamic, "\n\n"+tag) {
				continue
			}
			if strings.Contains(earlier[i].dynamic, "\n\n"+block) {
				continue next
			}
			break
		}
		out = append(out, block)
	}
	return out
}

// afterFileMemory are the dynamic-context sections that can follow the
// file-memory block. The block has no closing tag, so this tells where it
// ended in an earlier turn.
var afterFileMemory = []string{
	"\n\nTHREAD ID - ",
	"\n\nPARENT THREAD — ",
	"\n\nTELEGRAM GROUPS — ",
	"\n\nACTIVE DISCORD CHANNELS — ",
	"\n\nTELEGRAM GROUPS DIRECTORY:",
	"\n\n## Recent activity context",
	"\n\n## Relevant past activity (matched to your message)",
	"\n\n<",
}

// fileMemoryHeaders identify a file-memory block in a dynamic context (the
// default agent's, a bot's own, and plain chat's).
var fileMemoryHeaders = []string{
	"\n\nFILE-BASED MEMORY — ",
	"\n\nMEMORY — What you remember from earlier conversations:",
}

// fileMemorySource is turnContext.ts fileMemorySource: the source marker of a
// file-memory block without a known header (tests and future formats), the
// first sentence of its first line. The date and path after it may change from
// day to day or bot to bot.
func fileMemorySource(fileMemory string) string {
	body := strings.TrimPrefix(fileMemory, "\n\n")
	line, _, _ := strings.Cut(body, "\n")
	if stop := strings.Index(line, ". "); stop >= 0 {
		return line[:stop+1]
	}
	return line
}

// fileMemoryBlockStart is turnContext.ts fileMemoryBlockStart: where the
// file-memory block starts in dynamic, or -1 when it carries none.
func fileMemoryBlockStart(dynamic, fileMemory string) int {
	for _, header := range fileMemoryHeaders {
		if at := strings.Index(dynamic, header); at >= 0 {
			return at
		}
	}
	source := fileMemorySource(fileMemory)
	if source == "" {
		return -1
	}
	at := strings.Index(dynamic, source)
	if at < 0 {
		return -1
	}
	if strings.HasPrefix(fileMemory, "\n\n") && at >= 2 && dynamic[at-2:at] == "\n\n" {
		return at - 2
	}
	return at
}

// earlierFileMemoryMatches is turnContext.ts earlierFileMemoryMatches:
// whether the most recent file-memory block in the visible history is exactly
// fileMemory. Turns that carried no block (it was unchanged) are skipped; a
// block that was compacted away, came from another source, or changed means
// the current block is sent again.
func earlierFileMemoryMatches(fileMemory string, earlier []turnContext) bool {
	for i := len(earlier) - 1; i >= 0; i-- {
		dynamic := earlier[i].dynamic
		start := fileMemoryBlockStart(dynamic, fileMemory)
		if start < 0 {
			continue
		}
		if !strings.HasPrefix(dynamic[start:], fileMemory) {
			return false
		}
		rest := dynamic[start+len(fileMemory):]
		if rest == "" {
			return true
		}
		for _, prefix := range afterFileMemory {
			if strings.HasPrefix(rest, prefix) {
				return true
			}
		}
		return false
	}
	return false
}

// placeTurnContexts is turnContext.ts's: the saved contexts go into the
// earlier user messages (paired by order when the counts match), the current
// one gets its saved context or the fresh one minus the file memory when the
// last visible file-memory block is identical, minus retrieved memories when
// an earlier turn already carries the same text, plus the once blocks it does
// not. ok=false: no user message or no id (Node's null).
func placeTurnContexts(msgs []ai.ModelMessage, userIDs []string, saved map[string]turnContext, fresh turnContext, fileMemory string, once []string) (ctx turnContext, isNew, ok bool) {
	var users []int
	for i := range msgs {
		if msgs[i].Role == "user" {
			users = append(users, i)
		}
	}
	if len(users) == 0 || len(userIDs) == 0 {
		return turnContext{}, false, false
	}
	currentID := userIDs[len(userIDs)-1]
	var earlier []turnContext
	if len(users) == len(userIDs) {
		for i := 0; i < len(users)-1; i++ {
			c, has := saved[userIDs[i]]
			if !has {
				continue
			}
			applyTurnContext(&msgs[users[i]], c)
			earlier = append(earlier, c)
		}
	}
	if kept, has := saved[currentID]; has {
		ctx = kept
	} else {
		memory, dynamic := fresh.memory, fresh.dynamic
		if fileMemory != "" && earlierFileMemoryMatches(fileMemory, earlier) {
			dynamic = strings.Replace(dynamic, fileMemory, "", 1)
		}
		if memory != "" {
			for _, c := range earlier {
				if c.memory == memory {
					memory = ""
					break
				}
			}
		}
		for _, block := range newOnceBlocks(once, earlier) {
			dynamic += "\n\n" + block
		}
		ctx = turnContext{memory: memory, dynamic: dynamic}
		isNew = true
	}
	applyTurnContext(&msgs[users[len(users)-1]], ctx)
	return ctx, isNew, true
}

// readTurnContexts is databaseService.getTurnContexts (empty without a db).
func readTurnContexts(ctx context.Context, db *sql.DB, threadID string) (map[string]turnContext, error) {
	out := map[string]turnContext{}
	if db == nil {
		return out, nil
	}
	rows, err := db.QueryContext(ctx, `SELECT message_id, memory, dynamic FROM turn_contexts WHERE thread_id = ?`, threadID)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, memory, dynamic string
		if err := rows.Scan(&id, &memory, &dynamic); err != nil {
			return out, err
		}
		out[id] = turnContext{memory: memory, dynamic: dynamic}
	}
	return out, rows.Err()
}

// placeTurnContextsInGo is prepareTurnRequest's block: read, place, and
// save the current context when it is new (the first one sent wins). Node's
// read and save throw into prepare's error path; Go's are logged and the
// turn goes on (with what it could read).
func (t *turn) placeTurnContextsInGo(msgs []ai.ModelMessage, in *nodebridge.TurnContextsWire) []ai.ModelMessage {
	p := t.p
	var db *sql.DB
	if t.r.DB != nil {
		db = t.r.DB()
	}
	saved, err := readTurnContexts(t.ctx, db, p.ThreadID)
	if err != nil {
		log.Printf("[turncontexts] go turn %s: reading the saved contexts failed: %v", p.TurnID, err)
	}
	placed, isNew, ok := placeTurnContexts(msgs, in.UserIDs, saved, turnContext{memory: in.Memory, dynamic: in.Dynamic}, in.FileMemory, in.Once)
	if ok && isNew && db != nil {
		id := in.UserIDs[len(in.UserIDs)-1]
		if _, err := db.ExecContext(t.ctx, `INSERT OR IGNORE INTO turn_contexts (message_id, thread_id, memory, dynamic, created_at) VALUES (?, ?, ?, ?, ?)`,
			id, p.ThreadID, placed.memory, placed.dynamic, time.Now().UTC().Format("2006-01-02T15:04:05.000Z")); err != nil {
			log.Printf("[turncontexts] go turn %s: saving the context of %s failed: %v", p.TurnID, id, err)
		}
	}
	log.Printf("[turncontexts] go turn %s: turn contexts placed in Go (saved %d, new %t)", p.TurnID, len(saved), ok && isNew)
	return msgs
}
