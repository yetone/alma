package herdrtranscript

// Dim Alpha's (`dima`) sessions as a chat.
//
// Dim keeps no transcript file: every session is a timeline of events in its
// SQLite database, <home>/rust/dimcode.sqlite (timeline_events, one row per
// event; the words of an answer are one row that grows while they stream).
// The events are read into Claude Code's transcript lines, written to a copy
// the chat follows as it follows Claude Code's file:
//
//	input/message, once input/applied → a user line with the text
//	step/thinking, step/text           → an assistant line with a thinking / text block
//	step/tool-call                     → an assistant line with a tool_use block per call,
//	                                     under the name and input of Claude Code's matching tool
//	step/tool-completed, tool-result   → a user line with a tool_result block
//	turn/end                           → a notice when the turn failed or was stopped
//
// A timeline only gains events, so a copy reads on from where it was.

import (
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/lazyre"
	"github.com/yetone/alma/server-go/internal/nodepath"
)

// dimHomes are the folders Dim's channels keep their data in, the alpha's
// first: it is the one `dima` starts.
var dimHomes = []string{".dimcode-alpha", ".dimcode-nightly", ".dimcode"}

// DimDb is Dim's database: $DIMCODE_HOME's (env, when absolute), else that of
// the channel written to last; "" when there is none.
func DimDb(env, home string) string {
	file := func(dir string) string { return filepath.Join(dir, "rust", "dimcode.sqlite") }
	if dir := jsonx.TrimJS(env); dir != "" && nodepath.IsAbs(dir) {
		return file(dir)
	}
	best, newest := "", int64(-1)
	for _, name := range dimHomes {
		db := file(filepath.Join(home, name))
		fi, err := os.Stat(db)
		if err != nil {
			continue
		}
		at := fi.ModTime().UnixNano()
		if wal, err := os.Stat(db + "-wal"); err == nil {
			at = max(at, wal.ModTime().UnixNano())
		}
		if at > newest {
			best, newest = db, at
		}
	}
	return best
}

var reDimSession = lazyre.New(`^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)

// DimTool is a Dim tool call under the name and input of Claude Code's
// matching tool, which the clients know how to draw.
func DimTool(name string, a *jsonx.Object) (string, *jsonx.Object) {
	file := getU(a, "path")
	switch name {
	case "exec":
		return "Bash", obj("command", getU(a, "command"), "description", getU(a, "title"), "timeout", getU(a, "timeoutMs"), "run_in_background", getU(a, "runInBackground"))
	case "read":
		return "Read", obj("file_path", file, "offset", getU(a, "offset"), "limit", getU(a, "limit"))
	case "write":
		return "Write", obj("file_path", file, "content", getU(a, "content"))
	case "edit":
		edits := []any{}
		list, _ := get(a, "edits").([]any)
		for _, e := range list {
			o := grokObj(e)
			edits = append(edits, obj("old_string", orDefault(getU(o, "oldText"), ""), "new_string", orDefault(getU(o, "newText"), "")))
		}
		if len(edits) == 1 {
			one := grokObj(edits[0])
			return "Edit", obj("file_path", file, "old_string", get(one, "old_string"), "new_string", get(one, "new_string"))
		}
		return "MultiEdit", obj("file_path", file, "edits", edits)
	case "glob":
		return "Glob", obj("pattern", getU(a, "pattern"), "path", file)
	case "grep":
		return "Grep", obj("pattern", getU(a, "pattern"), "path", file, "glob", orDefault(getU(a, "glob"), getU(a, "include")))
	case "web_fetch":
		return "WebFetch", obj("url", getU(a, "url"))
	case "skill":
		return "Skill", obj("skill", getU(a, "skill_name"))
	case "ask_user":
		return "AskUserQuestion", obj("questions", getU(a, "questions"))
	case "agent":
		// A member given a task; its other actions (list, read, close) keep
		// Dim's own name.
		if prompt := grokStr(get(a, "prompt")); prompt != "" && is(a, "action", "request") {
			who := grokStr(get(grokObj(get(a, "profile")), "name"))
			return "Task", obj("description", orDefault(getU(a, "title"), orUndef(who)), "prompt", prompt, "subagent_type", orUndef(who))
		}
	}
	return name, a
}

// dimInput is a message sent and not yet taken up by the model.
type dimInput struct {
	at   any
	text string
}

// dimRead is how far a session's timeline has been read, and what of it
// counts for the rows after.
type dimRead struct {
	branch  string
	next    int64 // the first row still to read
	waiting map[string]dimInput
	model   ocModel
	usage   *jsonx.Object // of the request being read, once it is known
}

// dimWords is an answer's words (or its thoughts) gathered from rows that
// follow each other.
type dimWords struct {
	kind, key string
	at        any
	row       int64
	text      strings.Builder
}

// dimWanted are the events a chat is made of; the others' bodies (prompts,
// whole contexts) are not read.
const dimWanted = `'input/message','input/applied','input/deleted','input/withdraw','model/call','model/usage','step/text','step/thinking','step/tool-call','step/tool-completed','step/tool-result','turn/end','context/compaction'`

// dimConfigured is what a chat needs of a session's settings, in the shape of
// the event it comes from: the model. The rest of the event (the whole
// system prompt) is not read.
const dimConfigured = `CASE WHEN json_valid(body) THEN json_object('record', json_object('event', json_object(
'id', json_extract(body, '$.record.event.id'), 'create_at', json_extract(body, '$.record.event.create_at'),
'data', json_object('settings', json_object('providerId', json_extract(body, '$.record.event.data.settings.providerId'),
'modelId', json_extract(body, '$.record.event.data.settings.modelId'),
'config', json_object('reasoning', json_object('effort', json_extract(body, '$.record.event.data.settings.config.reasoning.effort')))))))) END`

// dimLines reads a session's timeline on from r.next and gives the lines it
// finds, oldest first; r is moved on to the first row that can still change.
func dimLines(c *ocConn, id string, r *dimRead) ([]CopyLine, error) {
	rows, err := c.all("SELECT sequence, kind, CASE WHEN kind IN ("+dimWanted+") THEN body WHEN kind = 'context/configured' THEN "+dimConfigured+" END FROM timeline_events WHERE session_id = ? AND branch_id = ? AND sequence >= ? ORDER BY sequence", id, r.branch, r.next)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	cwd := ""
	if at, err := c.all("SELECT cwd FROM session_catalog WHERE session_id = ?", id); err == nil && len(at) > 0 {
		cwd = ocString(at[0][0])
	}
	e := &ocEmit{session: id, cwd: cwd, out: []CopyLine{}}
	var providers map[string]dimProvider
	modelOf := func(o *jsonx.Object) ocModel {
		if providers == nil {
			if providers = dimProviders(c); providers == nil {
				providers = map[string]dimProvider{}
			}
		}
		return ocModel{id: orUndef(grokStr(get(o, "modelId"))), provider: dimHandleOf(providers, grokStr(get(o, "providerId"))), variant: dimEffort(o)}
	}
	var words *dimWords
	say := func(key string, at any, block *jsonx.Object) {
		e.assistant(key, at, r.model, block)
		if r.usage != nil {
			grokObj(get(e.out[len(e.out)-1].Line, "message")).Set("usage", r.usage)
		}
	}
	flush := func() {
		if words == nil {
			return
		}
		w := words
		words = nil
		if text := w.text.String(); jsonx.TrimJS(text) != "" {
			if w.kind == "step/thinking" {
				say(w.key, w.at, obj("type", "thinking", "thinking", text))
			} else {
				say(w.key, w.at, obj("type", "text", "text", text))
			}
		}
	}
	for _, row := range rows {
		seq, _ := row[0].(int64)
		kind := ocString(row[1])
		r.next = seq + 1
		if row[2] == nil {
			// Words end where the step goes on past them, not where
			// something else is noted while they stream.
			if strings.HasPrefix(kind, "step/") || strings.HasPrefix(kind, "turn/") {
				flush()
			}
			continue
		}
		parsed, ok := ocParse(row[2])
		if !ok {
			continue
		}
		body := grokObj(parsed)
		events := []any{get(body, "record")}
		if list, ok := get(body, "records").([]any); ok {
			events = list
		}
		for _, v := range events {
			ev := grokObj(get(grokObj(v), "event"))
			key := grokStr(get(ev, "id"))
			at, err := ocISO(get(ev, "create_at"))
			if err != nil || key == "" {
				continue
			}
			d := grokObj(get(ev, "data"))
			switch kind {
			case "step/text", "step/thinking":
				if words != nil && words.kind != kind {
					flush()
				}
				if words == nil {
					words = &dimWords{kind: kind, key: key, at: at, row: seq}
				}
				words.text.WriteString(grokStr(get(d, "delta")))
			case "input/message":
				if text := dimPasted(dimUserText(d), c.path); text != "" {
					r.waiting[key] = dimInput{at: at, text: text}
				}
			case "input/applied":
				flush()
				in := grokStr(get(d, "input_id"))
				if w, ok := r.waiting[in]; ok {
					e.user(in, w.at, w.text)
					delete(r.waiting, in)
				}
			case "input/deleted", "input/withdraw":
				delete(r.waiting, grokStr(get(d, "input_id")))
			case "model/call":
				flush()
				r.usage = nil
				r.model = modelOf(grokObj(get(d, "request")))
			case "context/configured":
				// Written at the start and by every window the session is
				// opened in again: news only when the model is another one.
				flush()
				if m := modelOf(grokObj(get(d, "settings"))); m != r.model {
					e.switched(key, at, m)
					r.model = m
				}
			case "model/usage":
				r.usage = dimUsage(grokObj(get(d, "usage")))
				flush()
			case "step/tool-call":
				flush()
				calls, _ := get(d, "calls").([]any)
				for _, v := range calls {
					call := grokObj(v)
					name, input := DimTool(grokStr(get(call, "name")), grokObj(get(call, "input")))
					id := dimCallID(key, call, "id")
					say(id, at, obj("type", "tool_use", "id", id, "name", name, "input", input))
				}
			case "step/tool-completed":
				dimResult(e, at, dimCallID(grokStr(get(d, "call_event_id")), d, "call_id"), grokObj(get(d, "result")))
			case "step/tool-result":
				results, _ := get(d, "results").([]any)
				for _, v := range results {
					o := grokObj(v)
					dimResult(e, at, dimCallID(grokStr(get(d, "call_event_id")), o, "call_id"), grokObj(get(o, "result")))
				}
			case "context/compaction":
				flush()
				e.push(key, []any{"type", "system", "subtype", "compact_boundary"}, at, "content", "Conversation compacted")
			case "turn/end":
				flush()
				switch grokStr(get(d, "status")) {
				case "failed":
					e.error(key, at, grokStr(get(d, "error")))
				case "cancelled":
					e.user(key, at, "[Request interrupted by user]")
				}
			}
		}
	}
	// Words still streaming: read again with what follows.
	if words != nil {
		r.next = words.row
	}
	return e.out, nil
}

// dimCallID is a call's id in the copy: with its event's, since some models
// number their calls afresh in every answer.
func dimCallID(event string, o *jsonx.Object, key string) string {
	return event + ":" + grokStr(get(o, key))
}

func dimResult(e *ocEmit, at any, id string, result *jsonx.Object) {
	failed, _ := get(result, "isError").(bool)
	e.result(id+":result", at, id, dimText(get(result, "content")), failed)
}

// dimText is the text of a tool's result: a string, or blocks.
func dimText(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	list, _ := v.([]any)
	var texts []string
	for _, b := range list {
		if s := grokStr(get(grokObj(b), "text")); s != "" {
			texts = append(texts, s)
		}
	}
	return strings.Join(texts, "\n")
}

// dimPasteNote is what Dim sends its model in place of a long paste: the
// file it keeps the words in.
var dimPasteNote = lazyre.New(`\[Pasted text: ([^\n]+?) \(\d+ lines\)\]`)

// dimPasteMost is the longest paste a chat shows in full.
const dimPasteMost = 1 << 20

// dimPasted is text with the long pastes in it as what was pasted. Only a
// file Dim itself put next to its database is read: the words around it are
// anyone's.
func dimPasted(text, db string) string {
	if db == "" || !strings.Contains(text, "[Pasted text: ") {
		return text
	}
	home, err := filepath.EvalSymlinks(db + ".session-files")
	if err != nil {
		return text
	}
	return dimPasteNote.ReplaceAllStringFunc(text, func(note string) string {
		name := note[len("[Pasted text: "):strings.LastIndex(note, " (")]
		real, err := filepath.EvalSymlinks(name)
		if err != nil || filepath.Base(real) != "paste.txt" {
			return note
		}
		if in, err := filepath.Rel(home, real); err != nil || !filepath.IsLocal(in) {
			return note
		}
		st, err := os.Stat(real)
		if err != nil || !st.Mode().IsRegular() || st.Size() > dimPasteMost {
			return note
		}
		b, err := os.ReadFile(real)
		if err != nil {
			return note
		}
		return string(b)
	})
}

// dimUserText is what a person sent: "" for the states Dim itself puts in
// (<dim-state …>, which come without a user or as blocks of their own).
func dimUserText(d *jsonx.Object) string {
	list, _ := get(grokObj(get(d, "user")), "content").([]any)
	var parts []string
	for _, v := range list {
		b := grokObj(v)
		switch grokStr(get(b, "type")) {
		case "text":
			if s := grokStr(get(b, "text")); s != "" && !(strings.HasPrefix(s, "<dim-") && strings.HasSuffix(strings.TrimSpace(s), ">")) {
				parts = append(parts, s)
			}
		case "attachment":
			if s := grokStr(get(b, "name")); s != "" {
				parts = append(parts, "["+s+"]")
			}
		case "image":
			parts = append(parts, "[Image]")
		}
	}
	return strings.Join(parts, "\n")
}

// dimEffort is the thinking level of a request or of a session's settings.
func dimEffort(o *jsonx.Object) string {
	return grokStr(get(grokObj(get(grokObj(get(o, "config")), "reasoning")), "effort"))
}

// dimUsage is a request's tokens as Claude Code writes them: its input
// without what was read from the cache.
func dimUsage(u *jsonx.Object) *jsonx.Object {
	n := func(key string) float64 {
		if v, ok := get(u, key).(float64); ok && v > 0 {
			return v
		}
		return 0
	}
	in, out := n("promptTokens"), n("completionTokens")
	if in == 0 && out == 0 {
		return nil
	}
	read := min(in, n("cacheReadTokens"))
	return obj("input_tokens", in-read, "cache_read_input_tokens", read, "output_tokens", out)
}

// DimCopiesDir is where the copies are written.
func DimCopiesDir() string { return filepath.Join(nodeTmpdir(), "alma-dim-history") }

var (
	// Under ocMu, as OpenCode's copies are.
	dimReads  jsMapCache[*dimRead] // how far each copy's session has been read
	dimListed jsMapCache[ocFoundList]
)

// DimHistoryCopy is a transcript-shaped copy of a Dim session, brought up to
// date; ok=false when the database has no such session or the copy can't be
// written.
func DimHistoryCopy(id, db, dir string) (string, bool) {
	if db == "" || !reDimSession.MatchString(id) {
		return "", false
	}
	ocMu.Lock()
	defer ocMu.Unlock()
	stamp, ok := ocDBStamp(db)
	if !ok {
		return "", false
	}
	file := filepath.Join(dir, id+".jsonl")
	there := exists(file)
	if s, ok := ocStamps.get(file); ok && s == stamp && there {
		return file, true
	}
	c := ocOpen(db)
	if c == nil {
		return "", false
	}
	defer c.close()
	r, known := dimReads.get(file)
	if !known || !there {
		found, err := c.all("SELECT 1 FROM timeline_branches WHERE session_id = ? AND branch_id = 'main'", id)
		if err != nil || len(found) == 0 {
			return "", false
		}
		r = &dimRead{branch: "main"}
	}
	// What was read counts once its lines are in the copy.
	next := *r
	next.waiting = map[string]dimInput{}
	for k, v := range r.waiting {
		next.waiting[k] = v
	}
	lines, err := dimLines(c, id, &next)
	if err != nil {
		return "", false
	}
	if (len(lines) > 0 || !there) && !syncCopy(file, dir, lines, &ocSeen) {
		return "", false
	}
	dimReads.set(file, &next)
	dimReads.trim()
	ocStamps.set(file, stamp)
	ocStamps.trim()
	return file, true
}

// dimTitle is the topic in a terminal's title (`DIM | <topic>`, after a mark
// while it works or waits), and whether it is cut: only the topic's start.
func dimTitle(paneTitle string) (topic string, cut bool) {
	t := strings.TrimLeftFunc(paneTitle, func(r rune) bool { return unicode.IsSpace(r) || strings.ContainsRune("◐◓◑◒●", r) })
	t, ok := strings.CutPrefix(t, "DIM | ")
	if !ok {
		return "", false
	}
	t = strings.TrimSpace(t)
	if s, ok := strings.CutSuffix(t, "…"); ok {
		return s, true
	}
	return t, false
}

// DimTitleMatches reports whether a Dim terminal's title names a session:
// its title on one line, cut at 20 characters.
func DimTitleMatches(paneTitle, sessionTitle string) bool {
	want, cut := dimTitle(paneTitle)
	have := strings.Join(strings.FieldsFunc(sessionTitle, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }), " ")
	if want == "" || have == "" {
		return false
	}
	if cut {
		return utf8.RuneCountInString(have) > 20 && strings.HasPrefix(have, want)
	}
	return have == want
}

// DimSessionsFor is the sessions people have in cwd (every folder's, for
// "") updated at or after since (ms), newest first, read again only when the
// database has changed. A session no title was given yet has its first
// message as one, as Dim's own terminal title does.
func DimSessionsFor(cwd string, since float64, db string) []OpencodeSessionCandidate {
	if db == "" {
		return nil
	}
	ocMu.Lock()
	defer ocMu.Unlock()
	stamp, ok := ocDBStamp(db)
	if !ok {
		return nil
	}
	key := db
	known, ok := dimListed.get(key)
	if !ok || known.stamp != stamp {
		list, ok := dimSessions(db)
		if !ok {
			return nil
		}
		known = ocFoundList{stamp: stamp, list: list}
		dimListed.set(key, known)
		dimListed.trim()
	}
	dirs := map[string]bool{}
	if cwd != "" {
		if runtime.GOOS == "windows" {
			dirs[OpencodeWinDir(cwd)] = true
		} else {
			for _, d := range ocPosixDirs(cwd) {
				dirs[d] = true
			}
		}
	}
	var out []OpencodeSessionCandidate
	for _, s := range known.list {
		at := s.cwd
		if runtime.GOOS == "windows" {
			at = OpencodeWinDir(at)
		}
		if s.TimeUpdated >= since && (cwd == "" || dirs[at]) {
			out = append(out, s)
		}
	}
	return out
}

// DimSessionsNamed is the sessions of every folder a terminal's title names,
// newest first.
func DimSessionsNamed(paneTitle, db string) []OpencodeSessionCandidate {
	if want, _ := dimTitle(paneTitle); want == "" {
		return nil
	}
	var out []OpencodeSessionCandidate
	for _, s := range DimSessionsFor("", 0, db) {
		if DimTitleMatches(paneTitle, s.Title) {
			out = append(out, s)
		}
	}
	return out
}

// dimSessions is every session a person holds: not a member's of a team Dim
// leads, not one of Dim's own, not an archived one. Newest first.
func dimSessions(db string) ([]OpencodeSessionCandidate, bool) {
	c := ocOpen(db)
	if c == nil {
		return nil, false
	}
	defer c.close()
	rows, err := c.all(`SELECT c.session_id, COALESCE(NULLIF(TRIM(m.title), ''), c.preview), c.updated_at_ms, c.cwd
FROM session_catalog c JOIN agent_sessions s ON s.session_id = c.session_id
LEFT JOIN session_metadata m ON m.session_id = c.session_id
WHERE s.leader_session_id IS NULL AND s.archived_at_ms IS NULL AND s.origin NOT IN ('internal', 'automation')`)
	if err != nil {
		return nil, false
	}
	var out []OpencodeSessionCandidate
	for _, r := range rows {
		if id := ocString(r[0]); reDimSession.MatchString(id) {
			out = append(out, OpencodeSessionCandidate{ID: id, Title: ocString(r[1]), TimeUpdated: max(0, ocNum(r[2])), cwd: ocString(r[3])})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].TimeUpdated > out[j].TimeUpdated })
	return out, true
}
