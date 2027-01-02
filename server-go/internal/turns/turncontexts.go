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
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/yetone/alma/server-go/ai"
	"github.com/yetone/alma/server-go/internal/nodebridge"
	"github.com/yetone/alma/server-go/internal/turnprep"
	"github.com/yetone/alma/server-go/internal/turnprompt"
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

// The scope marker is internal to the saved context (turnContext.ts).
var scopedCatalogTag = regexp.MustCompile(`^<other_skills:((?:acp:)?[a-f0-9]{64})>
`)
var savedCatalog = regexp.MustCompile(`

<other_skills:((?:acp:)?[a-f0-9]{64})>
([\s\S]*?)
</other_skills>`)

var catalogName = regexp.MustCompile(`^- "([^"]+)"`)

func catalogKeys(block string) []string {
	var keys []string
	for line := range strings.SplitSeq(block, "\n") {
		if !strings.HasPrefix(line, "- ") {
			continue
		}
		if m := catalogName.FindStringSubmatch(line); m != nil {
			keys = append(keys, strings.ToLower(m[1]))
		} else {
			keys = append(keys, "")
		}
	}
	return keys
}

func scopeCatalogContext(c turnContext, scope string, visibleKeys map[string]bool) turnContext {
	c.dynamic = savedCatalog.ReplaceAllStringFunc(c.dynamic, func(block string) string {
		match := savedCatalog.FindStringSubmatch(block)
		if match[1] != scope {
			return ""
		}
		if visibleKeys == nil {
			return block
		}
		body := match[2]
		if body != "(empty)" && (len(visibleKeys) == 0 ||
			slices.ContainsFunc(catalogKeys(body), func(key string) bool { return !visibleKeys[key] })) {
			return ""
		}
		return "\n\n<other_skills>\n" + body + "\n</other_skills>"
	})
	return c
}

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
// That no task is left is only news to a history that names some.
func newOnceBlocks(once []string, earlier []turnContext) []string {
	var out []string
next:
	for _, block := range once {
		tag := block[:strings.IndexByte(block, '>')+1]
		if scopedCatalogTag.MatchString(block) {
			tag = "<other_skills:"
		}
		for i := len(earlier) - 1; i >= 0; i-- {
			if !strings.Contains(earlier[i].dynamic, "\n\n"+tag) {
				continue
			}
			if !strings.Contains(earlier[i].dynamic, "\n\n"+block) {
				out = append(out, block)
			}
			continue next
		}
		if scopedCatalogTag.ReplaceAllString(block, "<other_skills>\n") == turnprep.EmptyOtherSkillsBlock {
			continue
		}
		if block != turnprompt.NoTasksBlock ||
			slices.ContainsFunc(earlier, func(c turnContext) bool { return strings.Contains(c.dynamic, inlineTasksHead) }) {
			out = append(out, block)
		}
	}
	return out
}

// inlineTasksHead starts the task list as a turn's context carried it before
// it was a once block.
const inlineTasksHead = "\n\nACTIVE TASKS — "

// fileMemoryHeads is how the file memory starts in a turn's context
// (persona.Context.FileMemoryContext, turnprompt's plainMemory), and
// afterFileMemory what can stand right behind it there.
var (
	fileMemoryHeads = []string{"\n\nFILE-BASED MEMORY — ", "\n\nMEMORY — What you remember from earlier conversations:"}
	afterFileMemory = []string{
		"\n\nTHREAD ID - ", "\n\nPARENT THREAD — ", "\n\nTELEGRAM GROUPS — ", "\n\nACTIVE DISCORD CHANNELS — ",
		"\n\nTELEGRAM GROUPS DIRECTORY:", "\n\n## Recent activity context", "\n\n## Relevant past activity (matched to your message)", "\n\n<",
	}
)

// fileMemoryStands is turnContext.ts's: the last file memory the history
// carries is this one, whole. An older copy does not count: a note changed
// and changed back is what the model must hear again.
func fileMemoryStands(fileMemory string, earlier []turnContext) bool {
	at := slices.IndexFunc(fileMemoryHeads, func(h string) bool { return strings.HasPrefix(fileMemory, h) })
	if at < 0 {
		return false
	}
	for i := len(earlier) - 1; i >= 0; i-- {
		_, said, has := strings.Cut(earlier[i].dynamic, fileMemoryHeads[at])
		if !has {
			continue
		}
		rest, same := strings.CutPrefix(fileMemoryHeads[at]+said, fileMemory)
		return same && (rest == "" || slices.ContainsFunc(afterFileMemory, func(s string) bool { return strings.HasPrefix(rest, s) }))
	}
	return false
}

// placeTurnContexts is turnContext.ts's: the saved contexts go into the
// earlier user messages (paired by order when the counts match), the current
// one gets its saved context or the fresh one minus what the history already
// says, plus the once blocks it does not. ok=false: no user message or no id (Node's null).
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
	var catalog, scope string
	for _, block := range once {
		if m := scopedCatalogTag.FindStringSubmatch(block); m != nil {
			catalog, scope = block, m[1]
			break
		}
	}
	visibleKeys := map[string]bool{}
	for _, key := range catalogKeys(catalog) {
		if key != "" {
			visibleKeys[key] = true
		}
	}
	// ACP receives the last user message even when the replay drops the
	// previous catalog. Render one copy there and keep stored history sparse.
	earlierScope := scope
	acp := strings.HasPrefix(scope, "acp:")
	if acp {
		earlierScope = ""
	}
	var earlier []turnContext
	if len(users) == len(userIDs) {
		for i := 0; i < len(users)-1; i++ {
			c, has := saved[userIDs[i]]
			if !has {
				continue
			}
			// A block omitted from the model still counts for the once
			// comparison when a revoked skill makes the snapshot ineligible.
			applyTurnContext(&msgs[users[i]], scopeCatalogContext(c, earlierScope, visibleKeys))
			earlier = append(earlier, c)
		}
	}
	if kept, has := saved[currentID]; has {
		ctx = scopeCatalogContext(kept, scope, nil)
		if catalog != "" && len(newOnceBlocks([]string{catalog}, append(earlier, kept))) > 0 {
			ctx.dynamic = savedCatalog.ReplaceAllString(ctx.dynamic, "") + "\n\n" + catalog
		}
	} else {
		memory, dynamic := fresh.memory, fresh.dynamic
		if fileMemoryStands(fileMemory, earlier) {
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
	current := ctx
	if acp && !strings.Contains(current.dynamic, catalog) {
		current.dynamic += "\n\n" + catalog
	}
	applyTurnContext(&msgs[users[len(users)-1]], scopeCatalogContext(current, scope, visibleKeys))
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
