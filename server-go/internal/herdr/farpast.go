package herdr

// The closed chats of a computer that has no Alma of its own: a server
// reached over SSH, with hc on it and nothing else. Nobody there keeps a
// list, so this computer's has them: what it archived itself (archivePane,
// whose entries name the computer) and the sessions Claude Code and Codex
// keep in the folders open on it, like the ones of this computer's folders
// (runtime_past.go).

import (
	"context"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/yetone/alma/server-go/internal/herdrtranscript"
	"github.com/yetone/alma/server-go/internal/jsonx"
)

const (
	farPastKey = " past"
	// farPastFolders is how many of a computer's folders are looked through,
	// farPastFiles how many of its Codex sessions, newest first.
	farPastFolders = 24
	farPastFiles   = 400
	// farPastGood is how long they are good for, as this computer's own are.
	farPastGood = 30 * time.Second
)

// farPastChat is a session found there, and the folder it is of.
type farPastChat struct {
	PastSession
	folder string
}

// farAlone is whether what an owner said means that the computer has no Alma
// to ask, and this one's may do it.
func farAlone(e *FarError) bool { return e.Code == "no_alma" || e.Code == "no_curl" }

// past reads the sessions of machine's folders anew when they are older than
// good; none of one that has an Alma, whose own list is
// asked for (farArchives).
func (m *farMerges) past(machine string, good time.Duration) *farKept {
	return m.look(machine+farPastKey, good, func() (any, bool) {
		if m.sessions == nil {
			return nil, false
		}
		m.wait(context.Background(), m.archive(machine, farCountAgain), false)
		m.mu.Lock()
		alone := m.alone[machine]
		m.mu.Unlock()
		if !alone {
			return []farPastChat(nil), true
		}
		return m.sessions(machine)
	})
}

// farPastOf is the past chat with id on another computer, as last read.
func (r *Runtime) farPastOf(id string) *jsonx.Object {
	for _, c := range r.farPastChats(context.Background(), false) {
		if jsSame(c.Val("id"), id) {
			return c
		}
	}
	return nil
}

// farPastRows are the past chats on machine as the archived list has them,
// but the ones a tab holds or the list has.
func (r *Runtime) farPastRows(machine string, found []farPastChat, skip map[string]bool) []*jsonx.Object {
	var out []*jsonx.Object
	spaces := r.machineSpaces(machine)
	for _, c := range found {
		w, open := spaces[c.folder]
		if !open || skip[c.Agent+"\n"+c.Session] {
			continue
		}
		out = append(out, obj(
			"id", PastID(c.Agent, c.Session),
			"archived_at", c.Updated,
			"reason", "past",
			"workspace_id", w.WorkspaceID,
			"workspace", w.Workspace,
			"folder", c.folder,
			"tab", "",
			"title", c.Title,
			"agent", c.Agent,
			"session", c.Session,
			"cwd", c.folder,
			"args", []any{},
			"last_active_at", c.Updated,
			"machine", machine,
		))
	}
	return out
}

// farPastChats are the past chats on the connected computers without an Alma,
// as last read; wait has them read anew first, unless ctx ends before.
func (r *Runtime) farPastChats(ctx context.Context, wait bool) []*jsonx.Object {
	m := r.farMerges()
	m.mu.Lock()
	var names []string
	if all := m.kept[""]; all != nil {
		names, _ = all.v.([]string)
	}
	m.mu.Unlock()
	if wait {
		names = m.machines(ctx)
	}
	if len(names) == 0 {
		return nil
	}
	reads := make([]*farKept, len(names))
	if wait {
		for i, name := range names {
			reads[i] = m.past(name, farPastGood)
		}
	}
	here := r.PastChats()
	r.pastMu.Lock()
	skip := r.pastSkipLocked(r.snapshot(), r.o.Now())
	r.pastMu.Unlock()
	for _, c := range here {
		skip[pastKeyOf(c)] = true
	}
	var out []*jsonx.Object
	for i, name := range names {
		var found []farPastChat
		if wait {
			found, _ = m.wait(ctx, reads[i], true).([]farPastChat)
		} else {
			m.mu.Lock()
			if k := m.kept[name+farPastKey]; k != nil {
				found, _ = k.v.([]farPastChat)
			}
			m.mu.Unlock()
		}
		// Servers that share a home folder have the same sessions: one row each.
		for _, c := range r.farPastRows(name, found, skip) {
			skip[pastKeyOf(c)] = true
			out = append(out, c)
		}
	}
	return out
}

// pastKeyOf is a listed chat's key among the sessions to skip.
func pastKeyOf(chat *jsonx.Object) string {
	return jsonx.ToString(chat.Val("agent")) + "\n" + jsonx.ToString(chat.Val("session"))
}

// machineSpaces are this computer's workspaces on machine, by folder.
func (r *Runtime) machineSpaces(machine string) map[string]PastFolder {
	out := map[string]PastFolder{}
	for _, w := range objsIn(ccGet(r.snapshot(), "workspaces")) {
		folder, _ := w.Val("folder").(string)
		if w.Val("machine") != machine || !strings.HasPrefix(folder, "/") {
			continue
		}
		if _, had := out[folder]; had {
			continue
		}
		id, _ := w.Val("workspace_id").(string)
		label, _ := w.Val("label").(string)
		out[folder] = PastFolder{WorkspaceID: id, Workspace: label, Folder: folder}
	}
	return out
}

// machineWorkspace is the workspace a chat of folder on machine goes back to:
// its own, else one of the same folder there; "" for none.
func machineWorkspace(snap any, id, machine, folder string) string {
	same := ""
	for _, w := range objsIn(ccGet(snap, "workspaces")) {
		if w.Val("machine") != machine {
			continue
		}
		wid, _ := w.Val("workspace_id").(string)
		if wid == id && id != "" {
			return wid
		}
		if f, _ := w.Val("folder").(string); same == "" && f != "" && trimSlash(f) == trimSlash(folder) {
			same = wid
		}
	}
	return same
}

// farPastRead is farMerges.sessions: the past sessions of the folders open
// on machine, read there in one command.
func (r *Runtime) farPastRead(machine string) (any, bool) {
	if r.CoreSource == nil || r.CoreSource.MachineExec() == nil {
		return nil, false
	}
	var folders []string
	for f := range r.machineSpaces(machine) {
		folders = append(folders, f)
	}
	if len(folders) == 0 {
		return []farPastChat(nil), true
	}
	sort.Strings(folders)
	if len(folders) > farPastFolders {
		folders = folders[:farPastFolders]
	}
	res, err := r.CoreSource.MachineExec()(machine, farPastScript(folders), 20)
	if err != nil || res.Code != 0 {
		return nil, false
	}
	return parseFarPast(jsonx.DecodeUTF8(res.Stdout), folders)
}

// farPastShell prints, for each session found, a line of the tab-separated
// "C" (Claude Code) or "X" (Codex), the folder's number, when it was last
// written and its id, then lines of its file, each after an "L ". A last "Z"
// says that it ran to its end.
//
// A folder may be a link: an agent writes down where it leads.
const farPastShell = `export LC_ALL=C
T=$(printf '\t')
if [ "$(uname)" = Darwin ]; then how=-f what="%m$T%N"; else how=-c what="%Y$T%n"; fi
files() { # the .jsonl files under $1, newest first
  find "$@" -type f -name '*.jsonl' -mtime -%DAYS% -exec stat "$how" "$what" {} + 2>/dev/null | sort -rn
}
claude() { # folder's number, its name among the projects
  for c in "${CLAUDE_CONFIG_DIR:-$HOME/.claude}" "$HOME/.claude"; do
    [ -d "$c/projects/$2" ] || continue
    files "$c/projects/$2" -maxdepth 1 | head -n %MANY% | while IFS="$T" read -r t f; do
      id=${f##*/}
      printf 'C\t%s\t%s\t%s\n' "$1" "$t" "${id%.jsonl}"
      head -c 262144 "$f" | grep -o '"entrypoint":"[^"]*"' | head -n 1 | sed 's/^/L /'
      head -c 262144 "$f" | grep '"type":"user"\|"type":"summary"\|"type":"custom-title"' | grep -v '"isMeta":true\|"tool_result"' | head -n 8 | cut -c1-4000 | sed 's/^/L /'
      echo
    done
    [ "$c" = "$HOME/.claude" ] && break
  done
}
codex() {
  for h in "${CODEX_HOME:-$HOME/.codex}" "$HOME/.codex"; do
    [ -d "$h/sessions" ] || continue
    files "$h/sessions" | head -n %FILES% | while IFS="$T" read -r t f; do
      m=$(head -c 4000 "$f" | head -n 1)
      case $m in
        *'"source":"exec"'*|*'"source":{'*|*'"thread_source":"subagent"'*|*'"thread_source":"guardian_review"'*|*'"thread_source":"memory_consolidation"'*) continue ;;
      esac
      n=
      %CASES%
      [ -n "$n" ] || continue
      eval "had=\${n$n:-0}"
      [ "$had" -lt %MANY% ] || continue
      eval "n$n=$((had+1))"
      id=${f##*/}
      id=${id%.jsonl}
      printf 'X\t%s\t%s\t%s\n' "$n" "$t" "$id"
      id=$(printf '%s' "$id" | cut -c29-64)
      [ -n "$id" ] && grep -F "$id" "$h/session_index.jsonl" 2>/dev/null | tail -n 1 | cut -c1-1000 | sed 's/^/L /'
      head -c 2097152 "$f" | grep '"type":"user_message"' | head -n 1 | cut -c1-4000 | sed 's/^/L /'
      echo
    done
    [ "$h" = "$HOME/.codex" ] && break
  done
}
%FOLDERS%
codex
echo Z
`

// farPastScript is farPastShell for these folders.
func farPastScript(folders []string) string {
	var each, cases strings.Builder
	for i, f := range folders {
		n := strconv.Itoa(i)
		project := herdrtranscript.ClaudeProjectDir(f)
		each.WriteString("r" + n + "=$(cd " + machineShq(f) + " 2>/dev/null && pwd -P)\n")
		each.WriteString("claude " + n + " " + machineShq(project) + "\n")
		each.WriteString("p=$(printf '%s' \"$r" + n + "\" | sed 's/[^A-Za-z0-9]/-/g')\n")
		each.WriteString("[ -n \"$p\" ] && [ \"$p\" != " + machineShq(project) + " ] && claude " + n + " \"$p\"\n")
		// As it is in the line: JSON in quotes, and where it leads.
		quoted := strings.TrimSuffix(strings.TrimPrefix(jsonx.MarshalString(f), `"`), `"`)
		cases.WriteString("[ -z \"$n\" ] && case $m in *" + machineShq(`"cwd":"`+quoted+`"`) + "*) n=" + n + " ;; esac\n")
		cases.WriteString("[ -z \"$n\" ] && [ -n \"$r" + n + "\" ] && case $m in *\"\\\"cwd\\\":\\\"$r" + n + "\\\"\"*) n=" + n + " ;; esac\n")
	}
	return strings.NewReplacer(
		"%DAYS%", strconv.Itoa(PastMaxAgeMs/(24*60*60*1000)),
		"%MANY%", strconv.Itoa(PastPerFolder),
		"%FILES%", strconv.Itoa(farPastFiles),
		"%CASES%", cases.String(),
		"%FOLDERS%", each.String(),
	).Replace(farPastShell)
}

var farCodexID = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// parseFarPast reads what farPastScript printed; false when it was cut off,
// which would take chats off the list that are still there.
func parseFarPast(text string, folders []string) ([]farPastChat, bool) {
	out := []farPastChat{}
	seen := map[string]bool{}
	ended := false
	var at *farPastChat
	var lines []string
	done := func() {
		if at == nil {
			return
		}
		c, body := *at, strings.Join(lines, "\n")
		at, lines = nil, nil
		ok := false
		if c.Agent == "claude" {
			var head ClaudeSessionHead
			head, ok = ParseClaudeSessionHead(farClaudeCut.ReplaceAllStringFunc(body, farClaudeAsk))
			c.Title = head.Title
		} else {
			c.Title = farCodexTitle(body)
			ok = c.Title != ""
		}
		if key := c.Agent + "\n" + c.Session; ok && !seen[key] {
			seen[key] = true
			out = append(out, c)
		}
	}
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		if l, ok := strings.CutPrefix(line, "L "); ok {
			if at != nil {
				lines = append(lines, l)
			}
			continue
		}
		done()
		if line == "Z" {
			ended = true
			continue
		}
		f := strings.Split(line, "\t")
		if len(f) != 4 || f[0] != "C" && f[0] != "X" {
			continue // a login shell's own words
		}
		n, err := strconv.Atoi(f[1])
		sec, badTime := strconv.ParseFloat(f[2], 64)
		if err != nil || badTime != nil || n < 0 || n >= len(folders) {
			continue
		}
		c := farPastChat{PastSession{Agent: "claude", Session: f[3], Updated: sec * 1000}, folders[n]}
		if f[0] == "X" {
			c.Agent, c.Session = "codex", farCodexID.FindString(f[3])
		}
		if !reTranscriptID.MatchString(c.Session) {
			continue
		}
		at = &c
	}
	done()
	return out, ended
}

// farClaudeCut is a line whose text was cut off, to its end.
var farClaudeCut = regexp.MustCompile(`(?m)^\{.*?"(?:content|text)":"(?:[^"\\]|\\.)*\\?$`)

// farClaudeAsk is such a line with the text it has left.
func farClaudeAsk(line string) string {
	i := strings.Index(line, `":"`)
	for _, k := range []string{`"content":"`, `"text":"`} {
		if at := strings.Index(line, k); at >= 0 {
			i = at + len(k) - 3
			break
		}
	}
	return `{"type":"user","message":{"role":"user","content":` + farCutJSON(line[i+2:]) + `}}`
}

// farCodexTitle is what a Codex session is called: the name it was given,
// else its first ask.
func farCodexTitle(body string) string {
	name, ask := "", ""
	for _, line := range strings.Split(body, "\n") {
		v, err := jsonx.Parse([]byte(line))
		if err != nil {
			if m := farCodexCut.FindStringSubmatch(line); m != nil && ask == "" {
				if s, err := jsonx.Parse([]byte(m[1])); err == nil {
					ask, _ = s.(string)
				} else if s, err := jsonx.Parse([]byte(farCutJSON(m[1]))); err == nil {
					ask, _ = s.(string)
				}
			}
			continue
		}
		o := objOf(v)
		if s, _ := val(o, "thread_name").(string); s != "" {
			name = s
		}
		if p := objOf(val(o, "payload")); p != nil && ask == "" {
			ask, _ = p.Val("message").(string)
		}
	}
	if name == "" {
		name = jsonx.TrimJS(pastImage.ReplaceAllString(ask, ""))
	}
	return pastOneLine(name)
}

// farCodexCut is the ask in a line that was cut off.
var farCodexCut = regexp.MustCompile(`"type":"user_message","message":("(?:[^"\\]|\\.)*"?)`)

// farCutJSON closes a string that was cut off, without the escape it may
// have been cut in.
func farCutJSON(s string) string {
	s = strings.TrimSuffix(s, `"`)
	if i := strings.LastIndexByte(s, '\\'); i >= 0 && len(s)-i < 6 {
		for i > 0 && s[i-1] == '\\' {
			i--
		}
		s = s[:i]
	}
	return s + `"`
}
