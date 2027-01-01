package herdrtranscript

// ZCode CLI's sessions as a chat.
//
// ZCode keeps its sessions in SQLite, ~/.zcode/cli/db/db.sqlite: the session,
// message and part tables. A message's data is its role and time; its parts
// are text, reasoning, file, tool and the run's bookkeeping. The rows are read
// into Claude Code's transcript lines, written to a copy the chat follows as
// it follows Claude Code's file. The copy only grows while a turn streams:
// a text or reasoning block is written once it is final, a tool call once its
// input is whole and its result once it finished.

import (
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/lazyre"
	"github.com/yetone/alma/server-go/internal/nodepath"
)

// ZCodeDb is ZCode's session database: $ZCODE_SESSION_DB_PATH (else
// $ZCODE_SESSION_DB), when it is set, else ~/.zcode/cli/db/db.sqlite.
func ZCodeDb(env, home string) string {
	if p := jsonx.TrimJS(env); p != "" {
		if strings.HasPrefix(p, "~/") || strings.HasPrefix(p, "~\\") {
			p = filepath.Join(home, p[2:])
		}
		if nodepath.IsAbs(p) {
			return filepath.Clean(p)
		}
		return filepath.Join(home, p)
	}
	return filepath.Join(home, ".zcode", "cli", "db", "db.sqlite")
}

var reZCodeSession = lazyre.New(`^sess_[A-Za-z0-9_-]+$`)

// ZCodeCopiesDir is where the copies are written.
func ZCodeCopiesDir() string { return filepath.Join(nodeTmpdir(), "alma-zcode-history") }

type zPart struct {
	id string
	d  *jsonx.Object
}

func zPartType(d *jsonx.Object) string { return grokStr(get(d, "type")) }

// zOrderParts orders an assistant message's blocks as ZCode's own reader
// does: when every text, reasoning and tool block carries a blockIndex they
// are read in that order, the other parts keeping their places.
func zOrderParts(list []zPart) {
	var at []int
	var blocks []zPart
	var indexes []float64
	for i, p := range list {
		t := zPartType(p.d)
		if t != "text" && t != "reasoning" && t != "tool" {
			continue
		}
		b, ok := get(p.d, "blockIndex").(float64)
		if !ok {
			return
		}
		at = append(at, i)
		blocks = append(blocks, p)
		indexes = append(indexes, b)
	}
	if len(blocks) < 2 {
		return
	}
	idx := make([]int, len(blocks))
	for i := range idx {
		idx[i] = i
	}
	sort.SliceStable(idx, func(a, b int) bool { return indexes[idx[a]] < indexes[idx[b]] })
	sorted := make([]zPart, len(blocks))
	for i, k := range idx {
		sorted[i] = blocks[k]
	}
	for i, pos := range at {
		list[pos] = sorted[i]
	}
}

// zcodeShown reports whether a message takes part in the conversation the
// chat draws: not a compaction summary or a reminder ZCode put in the model's
// context, and not hidden by its own semantics.
func zcodeShown(d *jsonx.Object, user bool) bool {
	if jsonx.Truthy(get(d, "summary")) {
		return false
	}
	sem, hasSem := get(d, "semantics").(*jsonx.Object)
	if hasSem && sem != nil {
		tr := grokStr(get(sem, "transcriptVisibility"))
		ui := grokStr(get(sem, "uiVisibility"))
		if tr == "hidden" || ui == "hidden" || ui == "debug" {
			return false
		}
		// A visible semantics record decides: workflow_launch is synthetic
		// yet a person's own action, and shows.
		return true
	}
	if !user {
		return true
	}
	if jsonx.Truthy(get(d, "synthetic")) {
		return false
	}
	if grokStr(get(d, "visibility")) == "model-only" {
		return false
	}
	return grokStr(get(d, "source")) == ""
}

// zcodeLines reads a session's messages and parts into Claude Code's lines.
func zcodeLines(c *ocConn, id string) ([]CopyLine, error) {
	cwd := ""
	if rows, err := c.all("SELECT directory FROM session WHERE id = ?", id); err == nil && len(rows) > 0 {
		cwd = ocString(rows[0][0])
	}
	messages, err := c.all("SELECT id, data FROM message WHERE session_id = ? ORDER BY time_created, id", id)
	if err != nil {
		return nil, err
	}
	partOrder := "time_created, id"
	if c.hasColumn("part", "sequence") {
		partOrder = "sequence IS NULL, sequence, time_created, id"
	}
	partRows, err := c.all("SELECT id, message_id, data FROM part WHERE session_id = ? ORDER BY "+partOrder, id)
	if err != nil {
		return nil, err
	}
	byMessage := map[string][]zPart{}
	for _, p := range partRows {
		v, ok := ocParse(p[2])
		if !ok {
			continue
		}
		mid := ocString(p[1])
		key := "null"
		if p[0] != nil {
			key = ocString(p[0])
		}
		byMessage[mid] = append(byMessage[mid], zPart{id: key, d: grokObj(v)})
	}
	e := &ocEmit{session: id, cwd: cwd, out: []CopyLine{}}
	for _, m := range messages {
		parsed, ok := ocParse(m[1])
		if !ok {
			continue
		}
		mid := ocString(m[0])
		d := grokObj(parsed)
		role := grokStr(get(d, "role"))
		tm := grokObj(get(d, "time"))
		at, err := ocISO(get(tm, "created"))
		if err != nil {
			return nil, err
		}
		list := byMessage[mid]
		if role == "user" {
			if !zcodeShown(d, true) {
				continue
			}
			var texts []string
			var files []any
			for _, p := range list {
				if is(p.d, "type", "text") && !jsonx.Truthy(get(p.d, "synthetic")) && !jsonx.Truthy(get(p.d, "ignored")) {
					texts = append(texts, grokStr(get(p.d, "text")))
				}
				if is(p.d, "type", "file") {
					files = append(files, p.d)
				}
			}
			for _, f := range ocFileNames(files) {
				texts = append(texts, "["+f+"]")
			}
			e.user(mid, at, strings.Join(texts, "\n"))
			continue
		}
		if role != "assistant" || !zcodeShown(d, false) {
			continue
		}
		zOrderParts(list)
		model := ocModel{
			id:       orUndef(grokStr(get(d, "modelId"))),
			provider: grokStr(get(d, "providerId")),
			variant:  grokStr(get(d, "reasoningLevel")),
		}
		ended := ocEnded(tm, d)
		for i, p := range list {
			final := ended || i < len(list)-1
			pt := grokObj(get(p.d, "time"))
			when, err := ocISO(get(pt, "start"))
			if err != nil {
				return nil, err
			}
			when = orDefault(when, at)
			switch zPartType(p.d) {
			case "text":
				text := grokStr(get(p.d, "text"))
				if !final || jsonx.TrimJS(text) == "" || jsonx.Truthy(get(p.d, "synthetic")) || jsonx.Truthy(get(p.d, "ignored")) {
					continue
				}
				e.assistant(p.id, when, model, obj("type", "text", "text", text))
			case "reasoning":
				text := grokStr(get(p.d, "text"))
				if !final || jsonx.TrimJS(text) == "" {
					continue
				}
				e.assistant(p.id, when, model, obj("type", "thinking", "thinking", text))
			case "tool":
				state := grokObj(get(p.d, "state"))
				done, err := ocISO(get(grokObj(get(state, "time")), "end"))
				if err != nil {
					return nil, err
				}
				e.tool(p.id, when, model, grokStr(get(p.d, "callID")), grokStr(get(p.d, "tool")), state, done)
			}
		}
		if errv := get(d, "error"); jsonx.Truthy(errv) {
			done, err := ocISO(get(tm, "completed"))
			if err != nil {
				return nil, err
			}
			e.error(mid+":error", orDefault(done, at), ocErrorText(errv))
		}
	}
	return e.out, nil
}

// ZCodeHistoryCopy is transcript-shaped copy of a ZCode session, brought up
// to date; ok=false when the database has no such session or the copy can't
// be written.
func ZCodeHistoryCopy(id, db, dir string) (string, bool) {
	if db == "" || !reZCodeSession.MatchString(id) {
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
	if rows, err := c.all("SELECT 1 FROM session WHERE id = ?", id); err != nil || len(rows) == 0 {
		return "", false
	}
	lines, err := zcodeLines(c, id)
	if err != nil {
		return "", false
	}
	if (len(lines) > 0 || !there) && !syncCopy(file, dir, lines, &ocSeen) {
		return "", false
	}
	ocStamps.set(file, stamp)
	ocStamps.trim()
	return file, true
}

// ZCodeSessionCandidate is one of the sessions ZCode CLI wrote.
type ZCodeSessionCandidate = OpencodeSessionCandidate

var zcodeListed jsMapCache[ocFoundList]

// ZCodeSessionsFor is the sessions people have in cwd (every folder's, for
// ""), updated at or after since (ms), newest first, read again only when
// the database has changed.
func ZCodeSessionsFor(cwd string, since float64, db string) []OpencodeSessionCandidate {
	if db == "" {
		return nil
	}
	ocMu.Lock()
	defer ocMu.Unlock()
	stamp, ok := ocDBStamp(db)
	if !ok {
		return nil
	}
	known, ok := zcodeListed.get(db)
	if !ok || known.stamp != stamp {
		list, ok := zcodeSessions(db)
		if !ok {
			return nil
		}
		known = ocFoundList{stamp: stamp, list: list}
		zcodeListed.set(db, known)
		zcodeListed.trim()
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

// ZCodeSessionTitle returns the title ZCode CLI stored for id in db, "" when
// missing. Reuses ZCodeSessionsFor's stamp-validated cache.
func ZCodeSessionTitle(id, db string) string {
	if !reZCodeSession.MatchString(id) || db == "" {
		return ""
	}
	for _, s := range ZCodeSessionsFor("", 0, db) {
		if s.ID == id {
			return s.Title
		}
	}
	return ""
}

// zcodeSessions is every root, unarchived session ZCode CLI holds, newest
// first.
func zcodeSessions(db string) ([]OpencodeSessionCandidate, bool) {
	c := ocOpen(db)
	if c == nil {
		return nil, false
	}
	defer c.close()
	rows, err := c.all("SELECT id, COALESCE(title, ''), time_updated, COALESCE(directory, '') FROM session WHERE parent_id IS NULL AND time_archived IS NULL")
	if err != nil {
		return nil, false
	}
	var out []OpencodeSessionCandidate
	for _, r := range rows {
		if id := ocString(r[0]); reZCodeSession.MatchString(id) {
			out = append(out, OpencodeSessionCandidate{ID: id, Title: ocString(r[1]), TimeUpdated: max(0, ocNum(r[2])), cwd: ocString(r[3])})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].TimeUpdated > out[j].TimeUpdated })
	return out, true
}
