package threadshttp

// go-bridge(title): a thread's auto title (server.ts
// scheduleThreadTitleGeneration / generateThreadTitle) and
// POST /api/threads/:id/regenerate-title run here. Go keeps the in-flight
// set, the per-thread attempt counts and the fallback requests Node kept;
// it asks the tool model, writes the title and broadcasts title_generating
// / title_generated through Node's broadcastThreadSync, in Node's order.
//
// Node POSTs {threadId, messages, noFallback} to TitleSchedulePath when it
// would schedule a title and gets {"done":true} (Go took it, or Node's own
// checks would have stopped there) or {"fallback":reason} before anything
// changed (Node runs its own scheduler then). Go leaves a title to Node
// when the tool model is a plugin provider or one toolgen does not build,
// when a cut (text.substring(0, 500), the 48-unit fallback title, the
// 2000-unit custom instructions) would split a surrogate pair, when a
// lone surrogate is in the messages or the settings, and when a message is
// shaped so that Node's code would throw.
//
// Kept out: the [TitleGen] console logs. A request toolgen refuses only
// once it is under way (an unported fetch input) ends as a failed call
// here (title_generating false, no title), where Node would have sent it.
//
// ALMA_NODE_TITLE=1 keeps all of it in Node.

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"sync"

	"github.com/yetone/alma/server-go/internal/acpsession"
	"github.com/yetone/alma/server-go/internal/embeddings"
	"github.com/yetone/alma/server-go/internal/httpx"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/recovery"
	"github.com/yetone/alma/server-go/internal/router"
	"github.com/yetone/alma/server-go/internal/store"
	"github.com/yetone/alma/server-go/internal/titlequotes"
	"github.com/yetone/alma/server-go/internal/toolgen"
	"github.com/yetone/alma/server-go/internal/toolmodel"
)

const (
	// TitleSchedulePath is where Node hands a scheduled title over.
	TitleSchedulePath = "/__alma_go/title/schedule"
	// TitleACPPath is where Node hands an ACP session_info_update title over.
	TitleACPPath = "/__alma_go/title/acp"
	// TitleEnv tells the Node child Go runs titles.
	TitleEnv = "ALMA_GO_TITLE_URL"
	// GroupTitle is the regenerate-title route's kill-switch name.
	GroupTitle = "threads-title"
)

// TitleEnabled is false under ALMA_NODE_TITLE=1.
func TitleEnabled() bool { return os.Getenv("ALMA_NODE_TITLE") != "1" }

// Titles is the title generator's state (Node's threadTitleGeneration*
// fields) and its dependencies.
type Titles struct {
	Gen *toolgen.Service
	// Generic is herdr's IsGenericTurnTitle: a title that names no topic
	// (a continuation filler) never replaces one that does.
	Generic func(string) bool

	mu                sync.Mutex
	inFlight          map[string]bool
	fallbackRequested map[string]bool
	attempts          map[string]int
	pendingACP        map[string]string
}

func (t *Titles) init() {
	if t.inFlight == nil {
		t.inFlight = map[string]bool{}
		t.fallbackRequested = map[string]bool{}
		t.attempts = map[string]int{}
		t.pendingACP = map[string]string{}
	}
}

var errTitleNode = errors.New("title: node")

// titleJob is one generateThreadTitle call, prepared: everything Node
// would compute before its first broadcast.
type titleJob struct {
	threadID          string
	providerID, model string
	noModel           bool // Node returns null before broadcasting
	conversation      string
	custom            string
	fallback          *string // deriveThreadTitleFallback(messages)
	userTurns         int     // the user messages the title is drawn from
}

// titleUpdate is the row update that names a thread title: the title, and
// in metadata the title the generator chose and the user turns it saw, so
// following the conversation (followThreadTitle in electron/server.ts)
// renames only a title no person has changed since.
func titleUpdate(title string, turns int) *jsonx.Object {
	u := jsonx.NewObject()
	u.Set("title", title)
	m := jsonx.NewObject()
	m.Set("autoTitle", title)
	m.Set("autoTitleTurns", turns)
	u.Set("metadata", m)
	return u
}

func titleUpdateWithClear(title string, turns int, existing *jsonx.Object) *jsonx.Object {
	u := titleUpdate(title, turns)
	if existing != nil {
		if meta, _ := jsonx.AsObject(existing.Val("metadata")); meta != nil {
			m, _ := jsonx.AsObject(u.Val("metadata"))
			if meta.Has("autoTitleFallback") {
				m.Set("autoTitleFallback", false)
			}
			if meta.Has("autoTitleByACP") {
				m.Set("autoTitleByACP", false)
			}
		}
	}
	return u
}

func fallbackTitleUpdate(title string, turns int) *jsonx.Object {
	u := titleUpdate(title, turns)
	if m, _ := jsonx.AsObject(u.Val("metadata")); m != nil {
		m.Set("autoTitleFallback", true)
	}
	return u
}

// writeTitle names the thread id; a metadata column updateRow will not
// merge into still gets the title.
func writeTitle(tx dbtx, id, title string, turns int) error {
	return writeTitleObject(tx, id, titleUpdate(title, turns), false)
}

func writeTitleObject(tx dbtx, id string, upd *jsonx.Object, skipUpdatedAt bool) error {
	_, err := updateRow(tx, id, upd, skipUpdatedAt)
	if errors.Is(err, errDefer) {
		title, _ := upd.Val("title").(string)
		u := jsonx.NewObject()
		u.Set("title", title)
		_, err = updateRow(tx, id, u, skipUpdatedAt)
	}
	return err
}

// u16len is a string's JS length.
func u16len(s string) int {
	n := 0
	for _, r := range s {
		if r >= 0x10000 {
			n += 2
		} else {
			n++
		}
	}
	return n
}

// u16cut is s.slice(0, n) in UTF-16 units; ok is false when the cut would
// split a surrogate pair.
func u16cut(s string, n int) (string, bool) {
	k := 0
	for i, r := range s {
		w := 1
		if r >= 0x10000 {
			w = 2
		}
		if k+w > n {
			if k < n {
				return "", false
			}
			return s[:i], true
		}
		k += w
	}
	return s, true
}

// titleMessageText is extractTextFromUIMessage(m); ok false where Node throws.
func titleMessageText(m *jsonx.Object, trim bool) ([]string, bool) {
	parts, has := m.Get("parts")
	if !has || parts == nil {
		return nil, true
	}
	list, ok := parts.([]any)
	if !ok {
		return nil, false
	}
	var out []string
	for _, p := range list {
		if p == nil {
			return nil, false // part.type of null
		}
		po, ok := jsonx.AsObject(p)
		if !ok {
			continue
		}
		if po.Val("type") != "text" {
			continue
		}
		text, ok := po.Val("text").(string)
		if !ok {
			continue
		}
		if trim {
			text = jsonx.TrimJS(text)
		}
		out = append(out, text)
	}
	return out, true
}

// prepareTitle is generateThreadTitle up to its first broadcast, plus the
// fallback title; errTitleNode = Node's to run.
// prepareTitle's latest is how many of the newest messages a title drawn
// from a conversation that already has one reads after the first two:
// 0 for a first title (the first four), 4 to regenerate, 6 to follow the
// conversation (all of them while there are no more than eight).
func (t *Titles) prepareTitle(ctx context.Context, db *sql.DB, threadID string, msgs []any, latest int) (*titleJob, error) {
	job := &titleJob{threadID: threadID}
	if t.Gen == nil || db == nil {
		return nil, errTitleNode
	}
	// x-session-id: a value undici sends as is.
	for i := 0; i < len(threadID); i++ {
		if c := threadID[i]; c < 0x20 || c >= 0x7f {
			return nil, errTitleNode
		}
	}
	objs := make([]*jsonx.Object, len(msgs))
	for i, v := range msgs {
		o, ok := jsonx.AsObject(v)
		if !ok {
			return nil, errTitleNode
		}
		if _, ok := titleMessageText(o, false); !ok {
			return nil, errTitleNode
		}
		objs[i] = o
		if o.Val("role") == "user" {
			job.userTurns++
		}
	}

	// deriveThreadTitleFallback
	for _, o := range objs {
		if o.Val("role") != "user" {
			continue
		}
		texts, _ := titleMessageText(o, true)
		var kept []string
		for _, s := range texts {
			if s != "" {
				kept = append(kept, s)
			}
		}
		if first := strings.Join(kept, " "); first != "" {
			if u16len(first) > 48 {
				cut, ok := u16cut(first, 48)
				if !ok {
					return nil, errTitleNode
				}
				first = cut + "…"
			}
			job.fallback = &first
		}
		break
	}

	// getEffectiveToolModel → parseModelString → getAIModelByProviderId
	res, err := toolmodel.Resolve(db, false)
	if err != nil {
		return nil, errTitleNode
	}
	var model string
	switch m := res.Val("model").(type) {
	case string:
		model = m
	case nil:
	default:
		return nil, errTitleNode
	}
	pid, mid, ok := embeddings.ParseModelString(model)
	if model == "" || !ok {
		job.noModel = true
		return job, nil
	}
	lm, err := t.Gen.Model(ctx, pid, mid, toolgen.Usage{})
	if err != nil {
		return nil, errTitleNode
	}
	if lm == nil {
		job.noModel = true
		return job, nil
	}
	job.providerID, job.model = pid, mid

	// A startup-recovery injection says nothing about the topic.
	kept := objs[:0:0]
	for _, o := range objs {
		if !recovery.Injected(o, nil) {
			kept = append(kept, o)
		}
	}
	objs = kept
	picked := objs
	switch {
	case latest > 0 && len(objs) > 2+latest:
		picked = append(append([]*jsonx.Object{}, objs[:2]...), objs[len(objs)-latest:]...)
	case latest == titleFollowLatest:
	case len(objs) > 4:
		picked = objs[:4]
	}
	lines := make([]string, len(picked))
	var userTexts []string
	for i, o := range picked {
		var role string
		switch v := o.Val("role").(type) {
		case string:
			role = v
		case nil:
			role = "undefined"
			if o.Has("role") {
				role = "null"
			}
		default:
			return nil, errTitleNode
		}
		texts, _ := titleMessageText(o, false)
		if role == "user" {
			userTexts = append(userTexts, texts...)
		}
		text, ok := u16cut(strings.Join(texts, "\n"), 500)
		if !ok {
			return nil, errTitleNode
		}
		lines[i] = role + ": " + text
	}
	job.conversation = strings.Join(lines, "\n\n") + titleLanguageHint(userTexts)

	// chat.titleInstructions; a lone surrogate anywhere in the settings
	// row stays Node's.
	var raw any
	if err := db.QueryRowContext(ctx, `SELECT "settings_data" FROM "app_settings" WHERE "id" = 'default' LIMIT 1`).Scan(&raw); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, errTitleNode
	}
	if s, ok := raw.(string); ok && loneSurrogate.MatchString(s) {
		return nil, errTitleNode
	}
	v, err := toolmodel.Setting(db, "chat", "titleInstructions")
	if err != nil {
		return nil, errTitleNode
	}
	if s, ok := v.(string); ok {
		if job.custom, ok = u16cut(jsonx.TrimJS(s), 2000); !ok {
			return nil, errTitleNode
		}
	}
	return job, nil
}

const titleInstructions = `You are a helpful assistant that generates concise, descriptive titles for chat conversations.
Generate a short title (3-8 words) that captures the main topic or purpose of the conversation.
The title should be clear and informative, not generic.
IMPORTANT: The title MUST be in the same language as the user's message. If the user writes in Chinese, respond with a Chinese title. If the user writes in Japanese, respond with a Japanese title. If the user writes in English, respond with an English title. And so on for any other language.
Do NOT use quotes around the title.
Do NOT include any explanation, just output the title directly.`

// titleLanguage is electron/title-language.ts titleLanguage: the language
// of the user messages as far as their script tells — Chinese, Japanese or
// Korean — or "" (Latin text, fewer than two CJK characters). The title
// prompt names it, since a small tool model handed a Chinese chat and the
// instruction "the same language as the user's message" still answered in
// Japanese, both written in kanji. (Discord: Lifesign)
func titleLanguage(texts []string) string {
	han, kana, hangul := 0, 0, 0
	for _, text := range texts {
		for _, c := range text {
			switch {
			case c >= 0x4e00 && c <= 0x9fff, c >= 0x3400 && c <= 0x4dbf, c >= 0xf900 && c <= 0xfaff, c >= 0x20000 && c <= 0x2ffff:
				han++
			case c >= 0x3040 && c <= 0x30ff && c != 0x30fb, c >= 0x31f0 && c <= 0x31ff, c >= 0xff66 && c <= 0xff9f:
				kana++
			case c >= 0xac00 && c <= 0xd7af, c >= 0x1100 && c <= 0x11ff, c >= 0x3130 && c <= 0x318f:
				hangul++
			}
		}
	}
	switch {
	case han+kana+hangul < 2:
		return ""
	case hangul > han+kana:
		return "Korean"
	case kana > 0 && kana*10 >= han+kana: // Japanese prose is rarely under a tenth kana; Chinese has none.
		return "Japanese"
	case han > 0:
		return "Chinese"
	}
	return ""
}

// TitleLanguageHint is titleLanguageHint for other prompts (G162: a
// board card's name).
func TitleLanguageHint(texts []string) string { return titleLanguageHint(texts) }

// titleLanguageHint is the line the title prompt ends with for
// titleLanguage's answer ("" for none).
func titleLanguageHint(texts []string) string {
	if lang := titleLanguage(texts); lang != "" {
		return "\n\nThe user writes in " + lang + ": write the title in " + lang + "."
	}
	return ""
}

func titleEvent(id string, title *string, generating bool) *jsonx.Object {
	o := jsonx.NewObject()
	o.Set("id", id)
	if title != nil {
		o.Set("title", *title)
	}
	o.Set("isGeneratingTitle", generating)
	return o
}

// generate is generateThreadTitle from its first broadcast: the title
// written (or the one a rename left), nil for Node's null. follow is
// generateThreadTitle's follow: the title expected may stay, and nothing
// says a title is being generated.
func (s *Service) generateTitle(ctx context.Context, db *sql.DB, job *titleJob, expected string, follow bool) *string {
	if job.noModel {
		return nil
	}
	id := job.threadID
	done := func() {
		if !follow {
			s.broadcast(ctx, "title_generating", titleEvent(id, nil, false))
		}
	}
	if !follow {
		s.broadcast(ctx, "title_generating", titleEvent(id, nil, true))
	}
	instructions := titleInstructions
	prompt := "Generate a concise title for this conversation:"
	if follow {
		instructions += "\n\nThe conversation already has a title. If it still fits what the conversation is now mainly about, output the current title exactly as it is. Only when the main task or topic has clearly changed, output a new title."
		prompt = "Current title: " + expected + "\n\nKeep it or give a new title for this conversation:"
	}
	if job.custom != "" {
		instructions += "\n\nThe user's own instructions for titles, which take precedence over the above:\n" + job.custom
	}
	text, ok, err := s.Titles.Gen.TextHeaders(ctx, job.providerID, job.model, instructions,
		prompt+"\n\n"+job.conversation,
		map[string]string{"x-session-id": id}, toolgen.Usage{MinReasoning: true})
	if err != nil || !ok {
		if err != nil {
			log.Printf("[TitleGen] Title generation failed: %v", err)
		}
		done()
		return nil
	}
	title := titlequotes.UnquoteTitle(text)
	if title == "" || u16len(title) > 100 {
		done()
		return nil
	}
	var kept *string
	stays := follow && (strings.TrimSpace(title) == strings.TrimSpace(expected) || (s.Titles.Generic != nil && s.Titles.Generic(title)))
	err = writeTx(context.WithoutCancel(ctx), db, func(tx *sql.Tx) error {
		cur, err := threadsTable.One(tx, `WHERE "id" = ?`, id)
		if err != nil {
			return err
		}
		if cur != nil {
			ct, _ := cur.Val("title").(string)
			if ct != expected {
				kept = &ct
				return nil
			}
		}
		if stays {
			// Still fits (or a generic continuation filler came back):
			// only note how far the check got.
			u := titleUpdate(expected, job.userTurns)
			u.Delete("title")
			_, err := updateRow(tx, id, u, true)
			if errors.Is(err, errDefer) {
				return nil
			}
			return err
		}
		if follow {
			_, err := updateRow(tx, id, titleUpdateWithClear(title, job.userTurns, cur), true)
			return err
		}
		return writeTitleObject(tx, id, titleUpdateWithClear(title, job.userTurns, cur), false)
	})
	if err != nil {
		log.Printf("[TitleGen] Title update failed for %s", id)
		done()
		return nil
	}
	if kept != nil {
		done()
		return kept
	}
	if stays {
		return nil
	}
	s.broadcast(ctx, "title_generated", titleEvent(id, &title, false))
	return &title
}

// titleFollowTurns is THREAD_TITLE_FOLLOW_TURNS: the user turns between
// two checks of whether a thread's title still fits.
const (
	titleFollowTurns  = 4
	titleFollowLatest = 6
)

// FollowTitle is followThreadTitle (electron/server.ts) for a turn whose
// finish Node never sees (a Node-less turn): with Settings → General →
// Title follows the conversation on, every few user turns it asks the
// tool model whether the title the model chose still fits, and renames
// the thread when the topic has clearly moved on. A title a person chose
// (no longer metadata.autoTitle) is never touched. Before this a Node-less
// turn never ran the check, so the setting did nothing (Discord: ɴᴇᴋᴏ).
func (s *Service) FollowTitle(ctx context.Context, threadID string) {
	db, err := s.db()
	if err != nil || s.Titles == nil || s.ThreadSync == nil || threadID == "" {
		return
	}
	if v, err := toolmodel.Setting(db, "chat", "titleFollowsConversation"); err != nil || v != true {
		return
	}
	var cur *jsonx.Object
	if err := readTx(ctx, db, func(tx dbtx) error {
		var err error
		cur, err = threadsTable.One(tx, `WHERE "id" = ?`, threadID)
		return err
	}); err != nil || cur == nil {
		return
	}
	title, _ := cur.Val("title").(string)
	if title == "" || title == "New Chat" {
		return
	}
	meta, _ := jsonx.AsObject(cur.Val("metadata"))
	if meta == nil {
		return
	}
	if auto, _ := meta.Val("autoTitle").(string); auto != title {
		return
	}
	seen := 1.0
	if n, ok := meta.Val("autoTitleTurns").(float64); ok {
		seen = n
	}
	msgs, raw, reason := threadMessages(ctx, db, threadID)
	if reason != "" || loneSurrogate.Match(raw) {
		return
	}
	msgs = withoutRecovery(msgs)
	turns := 0
	for _, m := range msgs {
		if o, ok := jsonx.AsObject(m); ok && o.Val("role") == "user" {
			turns++
		}
	}
	if float64(turns) < seen+titleFollowTurns {
		return
	}
	t := s.Titles
	t.mu.Lock()
	t.init()
	if t.inFlight[threadID] {
		t.mu.Unlock()
		return
	}
	job, err := t.prepareTitle(ctx, db, threadID, msgs, titleFollowLatest)
	if err != nil || job.noModel {
		t.mu.Unlock()
		return
	}
	t.inFlight[threadID] = true
	t.mu.Unlock()
	go func() {
		defer func() {
			t.mu.Lock()
			delete(t.inFlight, threadID)
			delete(t.pendingACP, threadID)
			t.mu.Unlock()
		}()
		s.generateTitle(context.Background(), db, job, title, true)
	}()
}

// ServeTitleSchedule answers Node's scheduleThreadTitleGeneration.
func (s *Service) ServeTitleSchedule(w http.ResponseWriter, r *http.Request) {
	answer := func(k string, v any) {
		o := jsonx.NewObject()
		o.Set(k, v)
		httpx.JSON(w, r, 200, o)
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, 256<<20))
	if err != nil {
		answer("fallback", "read")
		return
	}
	v, err := jsonx.Parse(raw)
	in, ok := jsonx.AsObject(v)
	if err != nil || !ok {
		answer("fallback", "body")
		return
	}
	threadID, _ := in.Val("threadId").(string)
	msgs, isList := in.Val("messages").([]any)
	if !isList {
		answer("fallback", "off")
		return
	}
	if reason := s.scheduleTitle(r.Context(), threadID, msgs, raw, in.Val("noFallback") == true); reason != "" {
		answer("fallback", reason)
		return
	}
	answer("done", true)
}

// ServeTitleACP answers Node's applyAcpTitleInGo when an ACP session running
// in Node reports session_info_update while Go owns title scheduling.
func (s *Service) ServeTitleACP(w http.ResponseWriter, r *http.Request) {
	answer := func(done bool) {
		o := jsonx.NewObject()
		o.Set("done", done)
		httpx.JSON(w, r, 200, o)
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		answer(false)
		return
	}
	v, err := jsonx.Parse(raw)
	in, ok := jsonx.AsObject(v)
	if err != nil || !ok {
		answer(false)
		return
	}
	threadID, _ := in.Val("threadId").(string)
	title, _ := in.Val("title").(string)
	if threadID == "" || s.Titles == nil || s.ThreadSync == nil {
		answer(false)
		return
	}
	_ = s.ApplyACPSessionTitle(context.WithoutCancel(r.Context()), threadID, title)
	answer(true)
}

func (t *Titles) acpTitleEligible(cur *jsonx.Object, title string, followOn bool) (meta *jsonx.Object, isInitial, needTurnGuard, ok bool) {
	if cur == nil {
		return nil, false, false, false
	}
	curTitle, _ := cur.Val("title").(string)
	meta, _ = jsonx.AsObject(cur.Val("metadata"))
	if meta != nil && meta.Val("titleByUser") == true {
		return nil, false, false, false
	}
	isDefault := strings.TrimSpace(curTitle) == "" || curTitle == "New Chat"
	isAuto := meta != nil && meta.Val("autoTitle") == curTitle
	isFallback := isAuto && meta.Val("autoTitleFallback") == true
	if !isDefault && !isAuto {
		return nil, false, false, false
	}
	isInitial = isDefault || isFallback
	if !isInitial {
		if !followOn {
			return nil, false, false, false
		}
		if strings.TrimSpace(title) == strings.TrimSpace(curTitle) {
			return nil, false, false, false
		}
		if t.Generic != nil && t.Generic(title) {
			return nil, false, false, false
		}
		needTurnGuard = meta == nil || meta.Val("autoTitleByACP") != true
	} else if !isFallback && strings.TrimSpace(title) == strings.TrimSpace(curTitle) {
		return nil, false, false, false
	}
	return meta, isInitial, needTurnGuard, true
}

// countThreadUserTurns counts non-recovery user messages in threadID without
// loading or JSON-parsing multi-MB assistant / tool-output message payloads.
func countThreadUserTurns(ctx context.Context, db *sql.DB, threadID string) int {
	var cleanCount, suspectCount int
	err := db.QueryRowContext(ctx, `SELECT
		COUNT(CASE
			WHEN octet_length("message") <= ?
				AND json_valid("message")
				AND json_extract("message", '$.role') = 'user'
				AND COALESCE(CASE WHEN "metadata" IS NOT NULL AND json_valid("metadata") THEN json_extract("metadata", '$.isRecoveryInjected') END, 0) != 1
				AND COALESCE(CASE WHEN "metadata" IS NOT NULL AND json_valid("metadata") THEN json_extract("metadata", '$.source') END, '') != 'recovery'
				AND instr("message", '[System: The app was restarted') = 0
			THEN 1 END),
		COUNT(CASE
			WHEN octet_length("message") > ?
				OR (octet_length("message") <= ?
					AND json_valid("message")
					AND json_extract("message", '$.role') = 'user'
					AND COALESCE(CASE WHEN "metadata" IS NOT NULL AND json_valid("metadata") THEN json_extract("metadata", '$.isRecoveryInjected') END, 0) != 1
					AND COALESCE(CASE WHEN "metadata" IS NOT NULL AND json_valid("metadata") THEN json_extract("metadata", '$.source') END, '') != 'recovery'
					AND instr("message", '[System: The app was restarted') > 0)
			THEN 1 END)
		FROM "chat_messages" WHERE "thread_id" = ?`, store.BigMessage, store.BigMessage, store.BigMessage, threadID).Scan(&cleanCount, &suspectCount)
	if err != nil {
		return 1
	}
	count := cleanCount
	if suspectCount > 0 {
		rows, err := db.QueryContext(ctx, `SELECT "message", "metadata" FROM "chat_messages"
			WHERE "thread_id" = ?
			  AND (octet_length("message") > ?
				OR (octet_length("message") <= ?
					AND json_valid("message")
					AND json_extract("message", '$.role') = 'user'
					AND COALESCE(CASE WHEN "metadata" IS NOT NULL AND json_valid("metadata") THEN json_extract("metadata", '$.isRecoveryInjected') END, 0) != 1
					AND COALESCE(CASE WHEN "metadata" IS NOT NULL AND json_valid("metadata") THEN json_extract("metadata", '$.source') END, '') != 'recovery'
					AND instr("message", '[System: The app was restarted') > 0))`, threadID, store.BigMessage, store.BigMessage)
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				var rawMsg, rawMeta sql.NullString
				if rows.Scan(&rawMsg, &rawMeta) != nil {
					continue
				}
				msg, perr := jsonx.Parse([]byte(rawMsg.String))
				if perr != nil {
					continue
				}
				mo, ok := jsonx.AsObject(msg)
				if !ok || mo.Val("role") != "user" {
					continue
				}
				var meta any
				if rawMeta.Valid && rawMeta.String != "" {
					meta, _ = jsonx.Parse([]byte(rawMeta.String))
				}
				if !recovery.Injected(mo, meta) {
					count++
				}
			}
		}
	}
	if count > 0 {
		return count
	}
	return 1
}

// ApplyACPSessionTitle consumes an ACP session_info_update title notification
// for threadID:
//   - never overwrites user-renamed titles (metadata.titleByUser == true) or
//     explicit non-default titles that do not match metadata.autoTitle;
//   - applies once when the thread still has its default ("New Chat" / empty)
//     or deterministic fallback title (metadata.autoTitleFallback == true);
//   - updates subsequent auto-titles only when chat.titleFollowsConversation
//     is enabled, the title changed, and it is not a generic filler;
//   - stashes the update when a direct tool-model generation is in flight so
//     the two never race, rescuing the thread if the tool model fails.
func (s *Service) ApplyACPSessionTitle(ctx context.Context, threadID, rawTitle string) bool {
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		return false
	}
	title, ok := acpsession.CleanSessionTitle(rawTitle)
	if !ok || threadID == "" || s == nil || s.Titles == nil || s.ThreadSync == nil {
		return false
	}
	db, err := s.db()
	if err != nil || db == nil {
		return false
	}
	t := s.Titles
	t.mu.Lock()
	t.init()
	if t.inFlight[threadID] {
		t.pendingACP[threadID] = title
		t.mu.Unlock()
		return false
	}
	t.mu.Unlock()

	followOn := false
	if v, err := toolmodel.Setting(db, "chat", "titleFollowsConversation"); err == nil && v == true {
		followOn = true
	}
	var preCur *jsonx.Object
	if err := readTx(ctx, db, func(tx dbtx) error {
		var err error
		preCur, err = threadsTable.One(tx, `WHERE "id" = ?`, threadID)
		return err
	}); err != nil || preCur == nil {
		return false
	}
	preMeta, _, preNeedTurnGuard, ok := t.acpTitleEligible(preCur, title, followOn)
	if !ok {
		return false
	}

	userTurns := countThreadUserTurns(ctx, db, threadID)
	if preNeedTurnGuard {
		seen := 1.0
		if preMeta != nil {
			if n, ok := preMeta.Val("autoTitleTurns").(float64); ok {
				seen = n
			}
		}
		if float64(userTurns) <= seen {
			return false
		}
	}

	t.mu.Lock()
	if t.inFlight[threadID] {
		t.pendingACP[threadID] = title
		t.mu.Unlock()
		return false
	}
	t.mu.Unlock()

	wrote := false
	if err := writeTx(ctx, db, func(tx *sql.Tx) error {
		cur, err := threadsTable.One(tx, `WHERE "id" = ?`, threadID)
		if err != nil || cur == nil {
			return err
		}
		meta, isInitial, needTurnGuard, eligible := t.acpTitleEligible(cur, title, followOn)
		if !eligible {
			return nil
		}
		if needTurnGuard {
			seen := 1.0
			if meta != nil {
				if n, ok := meta.Val("autoTitleTurns").(float64); ok {
					seen = n
				}
			}
			if float64(userTurns) <= seen {
				return nil
			}
		}

		upd := jsonx.NewObject()
		upd.Set("title", title)
		m := jsonx.NewObject()
		m.Set("autoTitle", title)
		m.Set("autoTitleTurns", userTurns)
		m.Set("autoTitleByACP", true)
		if meta != nil && meta.Has("autoTitleFallback") {
			m.Set("autoTitleFallback", false)
		}
		upd.Set("metadata", m)
		if err := writeTitleObject(tx, threadID, upd, !isInitial); err != nil {
			return err
		}
		wrote = true
		return nil
	}); err != nil {
		log.Printf("[TitleGen] ACP session title update failed for %s: %v", threadID, err)
		return false
	}
	if !wrote {
		return false
	}
	t.mu.Lock()
	delete(t.attempts, threadID)
	t.mu.Unlock()
	s.broadcast(ctx, "title_generated", titleEvent(threadID, &title, false))
	return true
}

// ScheduleCompletionTitle (G5a) is finalizeTurn's completion-pass
// scheduleThreadTitleGeneration(threadId, freshMessages) for a Go turn:
// the thread's rows as getMessagesByThreadId reads them. It answers ""
// when the title is taken care of, else the reason Node's own scheduler
// should run it (nothing changed).
func (s *Service) ScheduleCompletionTitle(ctx context.Context, threadID string) string {
	db, err := s.db()
	if err != nil || threadID == "" {
		return "off"
	}
	msgs, raw, reason := threadMessages(ctx, db, threadID)
	if reason != "" {
		return reason
	}
	return s.scheduleTitle(ctx, threadID, msgs, raw, false)
}

// threadMessages is getMessagesByThreadId's messages, their stored text
// and "" — or the reason they could not be read.
func threadMessages(ctx context.Context, db *sql.DB, threadID string) ([]any, []byte, string) {
	rows, err := db.QueryContext(ctx, `SELECT "message" FROM "chat_messages" WHERE "chat_messages"."thread_id" = ? ORDER BY "chat_messages"."timestamp" ASC`, threadID)
	if err != nil {
		return nil, nil, "read"
	}
	defer rows.Close()
	msgs := []any{}
	var raw []byte
	for rows.Next() {
		var text sql.NullString
		if err := rows.Scan(&text); err != nil {
			return nil, nil, "read"
		}
		// The stored text is JSON.stringify's: a lone surrogate is escaped
		// there as it would be in Node's request body.
		raw = append(raw, text.String...)
		v, err := jsonx.Parse([]byte(text.String))
		if err != nil {
			return nil, nil, "body"
		}
		msgs = append(msgs, v)
	}
	if rows.Err() != nil {
		return nil, nil, "read"
	}
	return msgs, raw, ""
}

// scheduleTitle is scheduleThreadTitleGeneration's checks and hand-off:
// "" = Go took it (or the checks stopped there), else the fallback reason.
func (s *Service) scheduleTitle(ctx context.Context, threadID string, msgs []any, raw []byte, noFallback bool) string {
	msgs = withoutRecovery(msgs)
	if len(msgs) == 0 {
		return ""
	}
	db, derr := s.db()
	if s.Titles == nil || derr != nil || s.ThreadSync == nil || threadID == "" {
		return "off"
	}
	t := s.Titles
	t.mu.Lock()
	defer t.mu.Unlock()
	t.init()

	var cur *jsonx.Object
	if err := readTx(ctx, db, func(tx dbtx) error {
		var err error
		cur, err = threadsTable.One(tx, `WHERE "id" = ?`, threadID)
		return err
	}); err != nil {
		return "thread"
	}
	if cur == nil || cur.Val("title") != "New Chat" {
		return ""
	}
	if t.inFlight[threadID] {
		if !noFallback {
			t.fallbackRequested[threadID] = true
		}
		return ""
	}
	if t.attempts[threadID] >= 2 && noFallback {
		return ""
	}
	if loneSurrogate.Match(raw) {
		return "surrogate"
	}
	job, err := t.prepareTitle(ctx, db, threadID, msgs, 0)
	if err != nil {
		return "unported"
	}
	if t.attempts[threadID] >= 2 {
		// Both tries are spent — often by user-message passes, which never
		// write the fallback (a stopped first reply has no completion pass,
		// and the next send's early pass takes the second try). A pass that
		// may name the chat names it from its first message, so it never
		// stays "New Chat" for good (Discord: xiaoyumuxi).
		if !noFallback && job.fallback != nil && s.writeFallbackTitle(ctx, db, threadID, *job.fallback) {
			delete(t.attempts, threadID)
		}
		return ""
	}
	t.attempts[threadID]++
	t.inFlight[threadID] = true

	go func() {
		ctx := context.Background()
		title := s.generateTitle(ctx, db, job, "New Chat", false)
		t.mu.Lock()
		delete(t.inFlight, threadID)
		requested := t.fallbackRequested[threadID]
		delete(t.fallbackRequested, threadID)
		pendingACP := t.pendingACP[threadID]
		delete(t.pendingACP, threadID)
		if title != nil {
			delete(t.attempts, threadID)
			t.mu.Unlock()
			return
		}
		t.mu.Unlock()
		if pendingACP != "" && s.ApplyACPSessionTitle(ctx, threadID, pendingACP) {
			return
		}
		if noFallback && !requested {
			return
		}
		if job.fallback == nil {
			return
		}
		if s.writeFallbackTitle(ctx, db, threadID, *job.fallback) {
			t.mu.Lock()
			delete(t.attempts, threadID)
			t.mu.Unlock()
		}
	}()
	return ""
}

// writeFallbackTitle names a chat still called "New Chat" fb (its first
// user message, cut) and broadcasts it; false when nothing was written.
func (s *Service) writeFallbackTitle(ctx context.Context, db *sql.DB, threadID, fb string) bool {
	wrote := false
	if err := writeTx(ctx, db, func(tx *sql.Tx) error {
		cur, err := threadsTable.One(tx, `WHERE "id" = ?`, threadID)
		if err != nil || cur == nil || cur.Val("title") != "New Chat" {
			return err
		}
		if err := writeTitleObject(tx, threadID, fallbackTitleUpdate(fb, 1), false); err != nil {
			return err
		}
		wrote = true
		return nil
	}); err != nil {
		log.Printf("[TitleGen] Scheduled title generation failed for %s", threadID)
		return false
	}
	if wrote {
		s.broadcast(ctx, "title_generated", titleEvent(threadID, &fb, false))
	}
	return wrote
}

// regenerateTitle is POST /api/threads/:id/regenerate-title.
func (s *Service) regenerateTitle(w http.ResponseWriter, r *http.Request, body []byte, over bool) error {
	if len(body) > 0 || over {
		if _, ok := jsonBody(r, body, over); !ok {
			return httpx.ErrDefer
		}
	}
	db, err := s.writeDB()
	if err != nil || s.Titles == nil {
		return httpx.ErrDefer
	}
	t := s.Titles
	id := router.Param(r, "id")
	var thread, full *jsonx.Object
	surrogate := false
	if err := readTx(r.Context(), db, func(tx dbtx) error {
		var err error
		if thread, err = threadsTable.One(tx, `WHERE "id" = ?`, id); err != nil || thread == nil {
			return err
		}
		rows, err := tx.Query(`SELECT "message" FROM "chat_messages" WHERE "thread_id" = ?`, id)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var m any
			if err := rows.Scan(&m); err != nil {
				return err
			}
			if s, ok := m.(string); ok && loneSurrogate.MatchString(s) {
				surrogate = true
			}
		}
		if err := rows.Err(); err != nil {
			return err
		}
		full, err = readThread(tx, id)
		return err
	}); err != nil {
		return httpx.ErrDefer
	}
	if thread == nil {
		httpx.Error(w, r, 404, "Thread not found")
		return nil
	}
	t.mu.Lock()
	t.init()
	busy := t.inFlight[id]
	t.mu.Unlock()
	if busy {
		httpx.Error(w, r, 409, "A title is already being generated")
		return nil
	}
	var msgs []any
	if full != nil {
		list, _ := full.Val("messages").([]any)
		for _, row := range list {
			ro, _ := jsonx.AsObject(row)
			if ro == nil {
				return httpx.ErrDefer
			}
			msgs = append(msgs, ro.Val("message"))
		}
	}
	if len(msgs) == 0 {
		httpx.Error(w, r, 400, "The thread has no messages yet")
		return nil
	}
	from, ok := thread.Val("title").(string)
	if !ok || surrogate {
		return httpx.ErrDefer
	}
	job, err := t.prepareTitle(r.Context(), db, id, msgs, 4)
	if err != nil {
		return httpx.ErrDefer
	}
	t.mu.Lock()
	if t.inFlight[id] {
		t.mu.Unlock()
		httpx.Error(w, r, 409, "A title is already being generated")
		return nil
	}
	t.inFlight[id] = true
	t.mu.Unlock()
	defer func() {
		t.mu.Lock()
		delete(t.inFlight, id)
		delete(t.pendingACP, id)
		t.mu.Unlock()
	}()
	title := s.generateTitle(context.WithoutCancel(r.Context()), db, job, from, false)
	if title == nil || *title == "" {
		httpx.Error(w, r, 502, "No title came back; check the tool model in Settings")
		return nil
	}
	o := jsonx.NewObject()
	o.Set("title", *title)
	httpx.JSON(w, r, 200, o)
	return nil
}

func registerTitle(r *router.Registry, s *Service) {
	if s.Titles != nil {
		r.Handle(http.MethodPost, "/api/threads/:id/regenerate-title", GroupTitle, true, s.regenerateTitle)
	}
}

// withoutRecovery is scheduleThreadTitleGeneration's
// messages.filter(m => !isRecoveryInjected(m)).
func withoutRecovery(msgs []any) []any {
	out := make([]any, 0, len(msgs))
	for _, m := range msgs {
		if !recovery.Injected(m, nil) {
			out = append(out, m)
		}
	}
	return out
}
