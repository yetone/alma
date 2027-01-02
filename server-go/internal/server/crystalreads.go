package server

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"os"
	"time"

	"github.com/yetone/alma/server-go/internal/embeddings"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/memories"
	"github.com/yetone/alma/server-go/internal/nodebridge"
	"github.com/yetone/alma/server-go/internal/refs"
	"github.com/yetone/alma/server-go/internal/threadshttp"
	"github.com/yetone/alma/server-go/internal/toolgen"
	"github.com/yetone/alma/server-go/internal/toolmodel"
)

// CrystalReadsEnv keeps crystal's 'turns' and 'brief-material' questions
// in Node (go-bridge(crystal) in electron/crystal/goBridge.ts), as does
// G12b's ALMA_NODE_GEN_MEMORY=1 (memories.InGo).
const CrystalReadsEnv = "ALMA_NODE_CRYSTAL_READS"

func crystalReadsInGo() bool { return os.Getenv(CrystalReadsEnv) != "1" && memories.InGo() }

// crystalSmallTextInGo gates crystal's op only: S4b's time clues share
// smallText and keep their own kill switch (ALMA_NODE_GEN_TIME_CLUES).
func crystalSmallTextInGo() bool { return os.Getenv(CrystalSmallTextEnv) != "1" && memories.InGo() }

// crystalMaxTurnsPerRun is MAX_TURNS_PER_RUN in electron/crystal/goBridge.ts.
const crystalMaxTurnsPerRun = 3

// crystalReads answers the extractor's and the brief pipeline's thread
// reads from the database: getThreadWithMessages through
// threadshttp.ReadThread, which defers wherever Node's read would write.
// Every defer, and anything Node would answer differently, asks Node.
type crystalReads struct {
	*nodebridge.Client
	DB  func() *sql.DB
	Gen *toolgen.Service // the tool model's generateText (small-text)
	Now func() time.Time
	// GoEmbedResident is localembed.Runner.EmbedResident; nil: Node only.
	GoEmbedResident func(ctx context.Context, texts []string, required string) ([][]float64, string, bool)
}

// CrystalEmbedLocal is op 'embed-local', answered by a resident model in Go
// or, failing that, in Node.
func (c *crystalReads) CrystalEmbedLocal(ctx context.Context, texts []string) ([][]float64, bool, error) {
	v, ready, _, err := c.CrystalEmbedResident(ctx, texts, "")
	return v, ready, err
}

// CrystalEmbedResident uses a resident model without loading another one.
func (c *crystalReads) CrystalEmbedResident(ctx context.Context, texts []string, required string) ([][]float64, bool, string, error) {
	if c.GoEmbedResident != nil {
		if v, model, handled := c.GoEmbedResident(ctx, texts, required); handled {
			return v, true, model, nil
		}
	}
	return c.Client.CrystalEmbedResident(ctx, texts, required)
}

// readThread is getThreadWithMessages(id): ok false sends the op to Node.
func (c *crystalReads) readThread(ctx context.Context, id string) (t *jsonx.Object, ok bool) {
	if c.DB == nil || !crystalReadsInGo() {
		return nil, false
	}
	db := c.DB()
	if db == nil {
		return nil, false
	}
	// getThreadWithMessages reads a thread whose turn is running too (its
	// stored rows): the extractor runs after one turn's end, maybe while
	// the next streams. Its lazy repairs are made first (G261).
	t, err := threadshttp.ReadThreadRepaired(ctx, db, id)
	if err != nil {
		return nil, false
	}
	return t, true
}

func (c *crystalReads) anchorProcessed(ctx context.Context, id string) (bool, error) {
	var one int
	err := c.DB().QueryRowContext(ctx, `SELECT 1 FROM crystal_processed_anchors WHERE anchor_id = ?`, id).Scan(&one)
	if err == sql.ErrNoRows {
		return false, nil
	}
	return err == nil, err
}

// CrystalTurns is op 'turns': the thread's user rows not yet in
// crystal_processed_anchors; the last three carry their text and day.
func (c *crystalReads) CrystalTurns(ctx context.Context, threadID string) (*nodebridge.CrystalTurns, error) {
	if out, ok := c.crystalTurns(ctx, threadID); ok {
		return out, nil
	}
	if crystalReadsInGo() {
		log.Printf("[GoCrystalReads] turns %s: node", threadID)
	}
	return c.Client.CrystalTurns(ctx, threadID)
}

func (c *crystalReads) crystalTurns(ctx context.Context, threadID string) (*nodebridge.CrystalTurns, bool) {
	t, ok := c.readThread(ctx, threadID)
	if !ok {
		return nil, false
	}
	if t == nil {
		return &nodebridge.CrystalTurns{}, true
	}
	msgs, _ := t.Val("messages").([]any)
	type userRow struct {
		id  string
		msg any
		ts  any
	}
	var unprocessed []userRow
	for _, v := range msgs {
		row, ok := jsonx.AsObject(v)
		if !ok {
			return nil, false
		}
		m := row.Val("message")
		if m == nil {
			return nil, false // row.message.role throws in Node
		}
		mo, isObj := jsonx.AsObject(m)
		if !isObj || mo.Val("role") != "user" {
			continue
		}
		id, ok := row.Val("id").(string)
		if !ok {
			return nil, false
		}
		done, err := c.anchorProcessed(ctx, id)
		if err != nil {
			return nil, false
		}
		if !done {
			unprocessed = append(unprocessed, userRow{id, m, row.Val("timestamp")})
		}
	}
	out := &nodebridge.CrystalTurns{Found: true}
	firstRead := max(len(unprocessed)-crystalMaxTurnsPerRun, 0)
	for i, r := range unprocessed {
		turn := nodebridge.CrystalTurn{ID: r.id}
		if i >= firstRead {
			text, ok := refs.UIMessageText(r.msg)
			if !ok {
				return nil, false
			}
			day, ok := c.day(r.ts)
			if !ok {
				return nil, false
			}
			turn.Read, turn.Text, turn.Day = true, text, day
		}
		out.Rows = append(out.Rows, turn)
	}
	return out, true
}

// day is String(row.timestamp ?? new Date().toISOString()).slice(0, 10);
// ok false where the slice of UTF-16 units is not a byte slice.
func (c *crystalReads) day(ts any) (string, bool) {
	var s string
	switch v := ts.(type) {
	case nil:
		now := time.Now
		if c.Now != nil {
			now = c.Now
		}
		return now().UTC().Format("2006-01-02"), true
	case string:
		s = v
	default:
		return "", false
	}
	n := min(len(s), 10)
	for i := 0; i < n; i++ {
		if s[i] >= 0x80 {
			return "", false
		}
	}
	return s[:n], true
}

// BriefMaterial is op 'brief-material': each user or assistant row's role
// and uiMessageText, in order.
func (c *crystalReads) BriefMaterial(ctx context.Context, threadID string) ([]nodebridge.BriefRow, bool, error) {
	if rows, found, ok := c.briefMaterial(ctx, threadID); ok {
		return rows, found, nil
	}
	if crystalReadsInGo() {
		log.Printf("[GoCrystalReads] brief-material %s: node", threadID)
	}
	return c.Client.BriefMaterial(ctx, threadID)
}

func (c *crystalReads) briefMaterial(ctx context.Context, threadID string) (rows []nodebridge.BriefRow, found, ok bool) {
	t, ok := c.readThread(ctx, threadID)
	if !ok {
		return nil, false, false
	}
	if t == nil {
		return nil, false, true
	}
	msgs, _ := t.Val("messages").([]any)
	rows = []nodebridge.BriefRow{}
	for _, v := range msgs {
		row, ok := jsonx.AsObject(v)
		if !ok {
			return nil, false, false
		}
		mo, isObj := jsonx.AsObject(row.Val("message"))
		if !isObj {
			continue
		}
		role, _ := mo.Val("role").(string)
		if role != "user" && role != "assistant" {
			continue
		}
		text, ok := refs.UIMessageText(mo)
		if !ok {
			return nil, false, false
		}
		rows = append(rows, nodebridge.BriefRow{Role: role, Text: text})
	}
	return rows, true, true
}

// CrystalSmallTextEnv keeps crystal's 'small-text' op in Node.
const CrystalSmallTextEnv = "ALMA_NODE_CRYSTAL_SMALLTEXT"

// CrystalSmallText is op 'small-text' (crystalSmallText in
// electron/server.ts): getEffectiveToolModel → parseModelString →
// getAIModelByProviderId → generateText({ model, system, prompt }) with a
// 30 s timeout, trimmed; ok false is Node's null (no tool model, an empty
// answer, or a failed call). A model Go does not build (a plugin provider,
// toolgen.ErrNode) is Node's call.
func (c *crystalReads) CrystalSmallText(ctx context.Context, system, prompt string) (string, bool, error) {
	if crystalSmallTextInGo() {
		if text, ok, inGo := c.smallText(ctx, system, prompt); inGo {
			return text, ok, nil
		}
	}
	if crystalSmallTextInGo() {
		log.Printf("[GoCrystalReads] small-text: node")
	}
	return c.Client.CrystalSmallText(ctx, system, prompt)
}

func (c *crystalReads) smallText(ctx context.Context, system, prompt string) (text string, ok, inGo bool) {
	if os.Getenv(CrystalSmallTextEnv) == "1" {
		return "", false, false
	}
	return genSmallText(ctx, c.Gen, c.DB, system, prompt, "", "[Crystal] small-model call failed")
}

// genSmallText is the small-model call crystalSmallText and personal's
// smallText lambda share: model (else getEffectiveToolModel's) →
// parseModelString → getAIModelByProviderId → generateText with a 30 s
// timeout, trimmed. inGo false is a case Go does not answer (no database, a
// tool-model shape JS would treat differently, a model Go does not build).
func genSmallText(ctx context.Context, gen *toolgen.Service, dbf func() *sql.DB, system, prompt, model, failLog string) (text string, ok, inGo bool) {
	text, inGo, err := genToolText(ctx, gen, dbf, system, prompt, model, 30*time.Second)
	if err != nil {
		log.Printf("%s: %v", failLog, err)
		return "", false, true
	}
	return text, text != "", inGo
}

// genToolText is genSmallText with its timeout (the user's own limit when
// set: toolmodel.CallTimeout), and the failed call as err (inGo true then);
// "" is null.
func genToolText(ctx context.Context, gen *toolgen.Service, dbf func() *sql.DB, system, prompt, model string, timeout time.Duration) (text string, inGo bool, err error) {
	if gen == nil || dbf == nil {
		return "", false, nil
	}
	db := dbf()
	if db == nil {
		return "", false, nil
	}
	if model == "" {
		res, err := toolmodel.Resolve(db, false)
		if err != nil {
			return "", false, nil
		}
		switch m := res.Val("model").(type) {
		case string:
			model = m
		case nil:
		default:
			return "", false, nil
		}
	}
	if model == "" {
		return "", true, nil
	}
	pid, mid, ok := embeddings.ParseModelString(model)
	if !ok {
		return "", true, nil
	}
	lm, err := gen.Model(ctx, pid, mid, toolgen.Usage{})
	if err != nil {
		return "", false, nil
	}
	if lm == nil {
		return "", true, nil
	}
	tctx, cancel := context.WithTimeout(ctx, toolmodel.CallTimeout(db, timeout))
	defer cancel()
	raw, ok, err := gen.Text(tctx, pid, mid, system, prompt, toolgen.Usage{})
	if errors.Is(err, toolgen.ErrNode) {
		return "", false, nil
	}
	if err != nil {
		return "", true, err
	}
	if !ok {
		return "", true, nil
	}
	return jsonx.TrimJS(raw), true, nil
}
