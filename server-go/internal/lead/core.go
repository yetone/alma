// Package lead is electron/lead (docs/lead.md): a conversation that
// directs threads (Alma chats and coding agents in herdr, here or on
// another computer) instead of doing the work. core.go is core.ts: the
// rules that need no I/O (references, states, the lead's Bash gate, and
// the texts a lead and its threads are handed).
package lead

import (
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/lazyre"
)

// Agents is AGENTS; CodingAgents is CODING_AGENTS.
var (
	Agents       = []string{"alma", "claude", "codex", "pi", "omp", "amp", "opencode", "devin", "hermes", "agy", "grok", "codebuddy", "dim"}
	CodingAgents = []string{"claude", "codex", "pi", "omp", "amp", "opencode", "devin", "hermes", "agy", "grok", "codebuddy", "dim"}
)

var agentLabels = map[string]string{
	"alma":      "Alma",
	"claude":    "Claude Code",
	"codex":     "Codex",
	"pi":        "pi",
	"omp":       "omp",
	"amp":       "Amp",
	"opencode":  "OpenCode",
	"devin":     "Devin",
	"hermes":    "Hermes",
	"agy":       "Antigravity",
	"grok":      "Grok Build",
	"codebuddy": "CodeBuddy Code",
	"dim":       "Dim",
}

// AgentLabel is AGENT_LABELS[agent] as a template prints it.
func AgentLabel(agent string) string {
	if l, ok := agentLabels[agent]; ok {
		return l
	}
	return "undefined"
}

// IsAgent is isAgent.
func IsAgent(v any) bool {
	s, ok := v.(string)
	if !ok {
		return false
	}
	_, ok = agentLabels[s]
	return ok
}

// Computer is LeadComputer.
type Computer struct {
	ID    string
	Label string
}

func (c *Computer) json() any {
	if c == nil {
		return nil
	}
	o := jsonx.NewObject()
	o.Set("id", c.ID)
	o.Set("label", c.Label)
	return o
}

// Ref is ParsedRef: Kind "alma" (ThreadID) or "herdr" (Pane, ComputerID,
// "" for this computer).
type Ref struct {
	Kind       string
	ThreadID   string
	Pane       string
	ComputerID string
}

var hostID = lazyre.New(`^[a-f0-9]{16}$`)

func hasJSSpace(s string) bool { return strings.IndexFunc(s, jsonx.IsJSSpace) >= 0 }

// ParseRef is parseRef: alma:<id>, herdr:<pane> or herdr:<computerId>/<pane>;
// nil for anything else.
func ParseRef(v any) *Ref {
	s, ok := v.(string)
	if !ok {
		return nil
	}
	r := jsonx.TrimJS(s)
	if rest, ok := strings.CutPrefix(r, "alma:"); ok {
		id := strings.TrimPrefix(rest, "//thread/")
		if id != "" && !hasJSSpace(id) {
			return &Ref{Kind: "alma", ThreadID: id}
		}
		return nil
	}
	if rest, ok := strings.CutPrefix(r, "herdr:"); ok {
		if slash := strings.IndexByte(rest, '/'); slash > 0 && hostID.MatchString(rest[:slash]) {
			pane := rest[slash+1:]
			if pane != "" && !hasJSSpace(pane) {
				return &Ref{Kind: "herdr", Pane: pane, ComputerID: rest[:slash]}
			}
			return nil
		}
		if rest != "" && !hasJSSpace(rest) {
			return &Ref{Kind: "herdr", Pane: rest}
		}
	}
	return nil
}

// AlmaRef is almaRef.
func AlmaRef(threadID string) string { return "alma:" + threadID }

// HerdrRef is herdrRef.
func HerdrRef(pane, computerID string) string {
	if computerID != "" {
		return "herdr:" + computerID + "/" + pane
	}
	return "herdr:" + pane
}

// openOf is what a client opens for a reference.
func openOf(ref string, computer *Computer) *jsonx.Object {
	o := jsonx.NewObject()
	p := ParseRef(ref)
	if p == nil {
		return o
	}
	if p.Kind == "alma" {
		o.Set("threadId", p.ThreadID)
		return o
	}
	o.Set("pane", p.Pane)
	if p.ComputerID != "" {
		if computer == nil {
			computer = &Computer{ID: p.ComputerID, Label: p.ComputerID}
		}
		o.Set("computer", computer.json())
	}
	return o
}

// almaState is an Alma chat's run-status state as a thread state.
func almaState(runState string, waitsOnUser, answered, missing bool) string {
	if missing {
		return "missing"
	}
	if waitsOnUser {
		return "needs_you"
	}
	switch runState {
	case "running":
		if answered {
			return "working"
		}
		return "starting"
	case "done", "error", "stopped":
		return runState
	}
	return "idle"
}

// herdrPane is what herdrState reads of a chat.
type herdrPane struct {
	agent  string // "" = none
	status string
}

// herdrState is a herdr chat's status as a thread state; fresh = asked to
// start a short while ago.
func herdrState(pane *herdrPane, online, fresh bool) string {
	or := func(s string) string {
		if fresh {
			return "starting"
		}
		return s
	}
	if !online {
		return or("idle")
	}
	if pane == nil {
		return or("missing")
	}
	if pane.agent == "" {
		return or("stopped")
	}
	switch pane.status {
	case "working":
		return "working"
	case "blocked":
		return "needs_you"
	case "done":
		// Asked again a moment ago: the done is the turn before's.
		return or("done")
	}
	return or("idle")
}

func isStopped(s string) bool { return s != "working" && s != "starting" }

// ── The lead's Bash gate ─────────────────────────────────────────────

var leadPrograms = map[string]bool{}

func init() {
	for _, p := range strings.Fields("alma head tail grep egrep jq wc sort uniq cut tr cat echo printf sed date sleep true column nl fold") {
		leadPrograms[p] = true
	}
	for _, p := range strings.Fields(`get-content gc select-string sls select-object select measure-object measure
		convertfrom-json out-string out-null write-output start-sleep get-date format-list format-table`) {
		leadPSPrograms[p] = true
	}
}

// leadPSPrograms is LEAD_PS_PROGRAMS: PowerShell's read-only cmdlets a lead
// on Windows may pipe through, lower-cased (PowerShell does not mind the
// case). None may take a script block ({ … }), which runs code.
var leadPSPrograms = map[string]bool{}

// jsWS is JavaScript's \s as a character class body.
const jsWS = `\t\n\v\f\r \x{a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}\x{feff}`

var (
	harmlessRedirect = lazyre.New(`(?i)^(\d?>&\d|\d?>[` + jsWS + `]*/dev/null|&>[` + jsWS + `]*/dev/null|\d?>[` + jsWS + `]*\$null\b)`)
	shellBlock       = lazyre.New(`^(\(|\{|if |for |while |until |case |function )`)
	sedInPlace       = lazyre.New(`(^|[` + jsWS + `])-[a-zA-Z]*i`)
	sedQuiet         = lazyre.New(`(^|[` + jsWS + `])-[a-zA-Z]*n`)
	almaRefused      = lazyre.New(`^(run|exec|shell|computer|browser (click|type|eval))\b`)
	winLauncher      = lazyre.New(`(?i)\.(exe|cmd)$`)
	assignWord       = lazyre.New(`^[A-Za-z_][A-Za-z0-9_]*=`)
)

func isIdentStart(c byte) bool { return c == '_' || ('A' <= c && c <= 'Z') || ('a' <= c && c <= 'z') }
func isIdent(c byte) bool      { return isIdentStart(c) || ('0' <= c && c <= '9') }

// heredocEnd is /<<-?\s*(['"]?)([A-Za-z_][A-Za-z0-9_]*)\1/.exec(line)?.[2]
// (the line has no newline).
func heredocEnd(line string) (string, bool) {
	for i := 0; i+1 < len(line); i++ {
		if line[i] != '<' || line[i+1] != '<' {
			continue
		}
		j := i + 2
		if j < len(line) && line[j] == '-' {
			j++
		}
		rest := strings.TrimLeftFunc(line[j:], jsonx.IsJSSpace)
		j = len(line) - len(rest)
		var q byte
		if j < len(line) && (line[j] == '\'' || line[j] == '"') {
			q = line[j]
			j++
		}
		if j >= len(line) || !isIdentStart(line[j]) {
			continue
		}
		k := j + 1
		for k < len(line) && isIdent(line[k]) {
			k++
		}
		if q != 0 && (k >= len(line) || line[k] != q) {
			continue
		}
		return line[j:k], true
	}
	return "", false
}

// stripHeredocs is heredoc bodies out of a command: what is fed in, not
// what runs. In PowerShell (ps) a literal here-string (@' … '@) is one
// too: its markers go with it, so `'@ | alma lead spawn "t" --file -` is
// checked as the pipe it is.
func stripHeredocs(command string, ps bool) string {
	var out []string
	end, in, here := "", false, false
	for _, line := range strings.Split(command, "\n") {
		if here {
			if strings.HasPrefix(line, "'@") {
				here = false
				out = append(out, line[2:])
			}
			continue
		}
		if in {
			if jsonx.TrimJS(line) == end {
				in = false
			}
			continue
		}
		if t := strings.TrimRightFunc(line, jsonx.IsJSSpace); ps && hereStringOpens(t) {
			out = append(out, t[:len(t)-2])
			here = true
			continue
		}
		out = append(out, line)
		if e, ok := heredocEnd(line); ok {
			end, in = e, true
		}
	}
	return strings.Join(out, "\n")
}

// hereStringOpens is /(^|[\s=(])@'\s*$/ on a line already trimmed at
// its end.
func hereStringOpens(t string) bool {
	if !strings.HasSuffix(t, "@'") {
		return false
	}
	head := t[:len(t)-2]
	if head == "" {
		return true
	}
	r, _ := utf8.DecodeLastRuneInString(head)
	return r == '=' || r == '(' || jsonx.IsJSSpace(r)
}

type scanned struct {
	segments, substitutions []string
	writes, backtick        bool
}

// scan splits a command into simple commands at top-level | ; && || & and
// newlines, keeping quotes. In PowerShell (ps) a backslash escapes
// nothing: "C:\dir\" ends at its last quote.
func scan(cmd string, ps bool) scanned {
	var out scanned
	var cur strings.Builder
	var q byte
	push := func() {
		if t := jsonx.TrimJS(cur.String()); t != "" {
			out.segments = append(out.segments, t)
		}
		cur.Reset()
	}
	for i := 0; i < len(cmd); i++ {
		c := cmd[i]
		if q == '\'' {
			cur.WriteByte(c)
			if c == '\'' {
				q = 0
			}
			continue
		}
		if c == '\\' && !ps && i+1 < len(cmd) {
			cur.WriteByte(c)
			cur.WriteByte(cmd[i+1])
			i++
			continue
		}
		if c == '`' {
			out.backtick = true
			cur.WriteByte(c)
			continue
		}
		// $( … ), and in PowerShell a bare ( … ) or @( … ) outside quotes,
		// which runs too: balanced, its inside checked as a command of its own.
		paren := -1
		if c == '$' && i+1 < len(cmd) && cmd[i+1] == '(' {
			paren = i + 1
		} else if ps && q == 0 && c == '(' {
			paren = i
		}
		if paren >= 0 {
			depth := 0
			j := paren
			var iq byte
			for ; j < len(cmd); j++ {
				d := cmd[j]
				if iq != 0 {
					if d == iq {
						iq = 0
					}
					continue
				}
				if d == '"' || d == '\'' {
					iq = d
				} else if d == '(' {
					depth++
				} else if d == ')' {
					depth--
					if depth == 0 {
						break
					}
				}
			}
			out.substitutions = append(out.substitutions, cmd[paren+1:min(j, len(cmd))])
			cur.WriteString("SUBST")
			i = j
			continue
		}
		if q == '"' {
			cur.WriteByte(c)
			if c == '"' {
				q = 0
			}
			continue
		}
		if c == '"' || c == '\'' {
			q = c
			cur.WriteByte(c)
			continue
		}
		if c == '>' {
			k := i
			if i > 0 && (('0' <= cmd[i-1] && cmd[i-1] <= '9') || cmd[i-1] == '&') {
				k--
			}
			if !harmlessRedirect.MatchString(cmd[k:]) {
				out.writes = true
			}
			cur.WriteByte(c)
			continue
		}
		if c == '|' || c == ';' || c == '\n' || c == '&' {
			if c == '&' && i > 0 && cmd[i-1] == '>' {
				cur.WriteByte(c)
				continue
			}
			push()
			if (c == '|' || c == '&') && i+1 < len(cmd) && cmd[i+1] == c {
				i++
			}
			continue
		}
		cur.WriteByte(c)
	}
	push()
	return out
}

// commandOf is commandOf: the program a simple command runs, past VAR=x
// assignments, and what it is given; "" for none. A Windows path or
// launcher counts as its name (C:\Users\me\.local\bin\alma.cmd, .\alma.exe).
func commandOf(segment string) (prog, args string) {
	words := strings.FieldsFunc(segment, jsonx.IsJSSpace)
	k := 0
	for k < len(words) && assignWord.MatchString(words[k]) {
		k++
	}
	w := ""
	if k < len(words) {
		w = words[k]
		args = strings.Join(words[k+1:], " ")
	}
	if w != "" && (w[0] == '\'' || w[0] == '"') {
		w = w[1:]
	}
	if w != "" && (w[len(w)-1] == '\'' || w[len(w)-1] == '"') {
		w = w[:len(w)-1]
	}
	if i := strings.LastIndexAny(w, `/\`); i >= 0 {
		w = w[i+1:]
	}
	return winLauncher.ReplaceAllString(w, ""), args
}

// BashRefusal is leadBashRefusal: "" when a lead may run this Bash
// command, else why not. A lead directs; its threads do the work.
func BashRefusal(command string) string { return bashRefusal(command, 0, false) }

// ShellRefusal is leadBashRefusal(command, 0, ps): BashRefusal for a
// PowerShell command when ps.
func ShellRefusal(command string, ps bool) string { return bashRefusal(command, 0, ps) }

func bashRefusal(command string, depth int, ps bool) string {
	if depth > 4 {
		return "too deeply nested"
	}
	if ps {
		command = stripUTF8Encoding(command)
	}
	s := scan(stripHeredocs(command, ps), ps)
	if s.backtick {
		return "backticks are not allowed in a lead; use $( … )"
	}
	if s.writes {
		return "a lead does not write files (no > redirection)"
	}
	for _, seg := range s.segments {
		if shellBlock.MatchString(seg) {
			return "shell blocks are not allowed in a lead"
		}
		prog, args := commandOf(seg)
		if prog == "" {
			continue
		}
		if leadPSPrograms[strings.ToLower(prog)] {
			if strings.Contains(seg, "{") {
				return "a lead does not run script blocks"
			}
			continue
		}
		if !leadPrograms[prog] {
			return "`" + prog + "` is not available to a lead"
		}
		if prog == "sed" && (sedInPlace.MatchString(seg) || !sedQuiet.MatchString(seg)) {
			return "a lead runs sed only as `sed -n` (no -i)"
		}
		if prog == "alma" && almaRefused.MatchString(args) {
			return "a lead does not run that alma command; hand the work to a thread"
		}
	}
	for _, sub := range s.substitutions {
		if why := bashRefusal(sub, depth+1, ps); why != "" {
			return why
		}
	}
	return ""
}

// psUTF8Statement is PS_UTF8_STATEMENT: a PowerShell statement that sets
// the pipe's (or console's) text encoding to UTF-8, a whole statement
// between ; or newlines.
var psUTF8Statement = lazyre.New(`(?i)(^|[;\n])[ \t]*(?:(?:\$OutputEncoding|\[(?:System\.)?Console\]::(?:Output|Input)Encoding)[ \t]*=[ \t]*)+` +
	`(?:\[(?:System\.)?Text\.UTF8Encoding\]::new\([ \t]*(?:\$(?:false|true))?[ \t]*\)|\[(?:System\.)?Text\.Encoding\]::UTF8|New-Object[ \t]+(?:System\.)?Text\.UTF8Encoding(?:[ \t]+\$(?:false|true))?)` +
	`[ \t\r]*(;|\n|$)`)

// stripUTF8Encoding is stripUtf8Encoding: a PowerShell command without
// the statements that make its pipe UTF-8. Windows PowerShell pipes text
// to a program (`@'…'@ | alma lead spawn "t" --file -`) in ASCII unless
// $OutputEncoding says otherwise, and every Chinese character of a brief
// reached the thread as '?'; the lead's own fix was refused (X: @lingran7031).
func stripUTF8Encoding(command string) string {
	for {
		next := psUTF8Statement.ReplaceAllString(command, "${1}${2}")
		if next == command {
			return command
		}
		command = next
	}
}

// BashDenial is leadBashDenial.
func BashDenial(why string) string {
	return "Refused: " + why + ". This conversation is a lead: it plans, starts threads and follows them, and does not do the work itself. " +
		"Start a thread for it: `alma lead spawn [--agent claude|codex|alma] [--workspace WS] [--cwd DIR] \"<title>\" \"<everything it needs>\"`, " +
		"or read a thread with `alma lead read <n>`."
}

// ── Texts ───────────────────────────────────────────────────────────

func len16(s string) int { return len(utf16.Encode([]rune(s))) }

// slice16 is s.slice(0, n) in UTF-16 units.
func slice16(s string, n int) string {
	u := utf16.Encode([]rune(s))
	if n >= len(u) {
		return s
	}
	return string(utf16.Decode(u[:max(n, 0)]))
}

func trimEndJS(s string) string { return strings.TrimRightFunc(s, jsonx.IsJSSpace) }

// clip is clip(s, n).
func clip(s string, n int) string {
	t := jsonx.TrimJS(s)
	if len16(t) > n {
		return trimEndJS(slice16(t, n-1)) + "…"
	}
	return t
}

// clipEnds is clipEnds(s, n): a long text by its start and, twice as much,
// its end, where a report says what was checked and a chat what it asks.
func clipEnds(s string, n int) string {
	t := jsonx.TrimJS(s)
	u := utf16.Encode([]rune(t))
	if len(u) <= n {
		return t
	}
	mark := "\n[…]\n"
	head := (n - len16(mark)) / 3
	tail := len(u) - (n - len16(mark) - head)
	// Not through a character of two units.
	if u[head-1]&0xfc00 == 0xd800 {
		head--
	}
	if u[tail]&0xfc00 == 0xdc00 {
		tail++
	}
	return trimEndJS(string(utf16.Decode(u[:head]))) + mark + jsonx.TrimJS(string(utf16.Decode(u[tail:])))
}

// reportItem is ReportItem.
type reportItem struct {
	n         int
	title     string
	agent     string
	computer  string // "" = null
	state     string
	lastReply *string
	asks      string // what it waits for ("" = not known)
	pull      string // its pull request, in a line ("" = none known)
}

var stateWords = map[string]string{
	"starting":  "is starting",
	"working":   "is working",
	"needs_you": "needs the user (a permission prompt or a question)",
	"done":      "finished",
	"idle":      "stopped",
	"error":     "stopped with an error",
	"stopped":   "was stopped",
	"missing":   "is gone (its chat was closed)",
}

func itoa(n int) string { return jsonx.FormatNumber(float64(n)) }

// reportShare is how much of each thread's last reply goes in one report
// to the lead.
func reportShare(threads int) int {
	return max(1_200, min(3_000, 12_000/max(threads, 1)))
}

// reportText is the message a lead gets when threads stop.
func reportText(items []reportItem, remaining int) string {
	head := "A thread"
	if len(items) != 1 {
		head = itoa(len(items)) + " threads"
	}
	lines := []string{"<lead-report> " + head + " of yours stopped."}
	for _, it := range items {
		where := "Alma"
		if it.agent != "alma" {
			where = AgentLabel(it.agent)
			if it.computer != "" {
				where += " on " + it.computer
			}
		}
		lines = append(lines, "", "#"+itoa(it.n)+" \""+it.title+"\" ("+where+") "+stateWords[it.state]+".")
		if it.lastReply != nil && *it.lastReply != "" {
			lines = append(lines, "Its last reply:\n"+clipEnds(*it.lastReply, reportShare(len(items))))
		}
		if it.asks != "" {
			lines = append(lines, "It asks the user:\n"+clipEnds(it.asks, reportShare(len(items))))
		}
		if it.pull != "" {
			lines = append(lines, it.pull)
		}
	}
	left := "No other thread is working."
	if remaining > 0 {
		verb := "s are"
		if remaining == 1 {
			verb = " is"
		}
		left = itoa(remaining) + " other thread" + verb + " still working."
	}
	lines = append(lines, "", left,
		"Decide what comes next. A thread that says it is done without saying what it ran and what that showed goes back (`alma lead send <n>`). Otherwise follow up, start more threads, read one in full (`alma lead read <n>`), or tell the user where things stand: one digest of all the threads, in place of your last one; one line when nothing changed for them. </lead-report>")
	return strings.Join(lines, "\n")
}

// childBrief is the first message of a thread a lead starts. When isolated is
// true, the parent lead's title and ref are intentionally withheld so the child
// runs as a clean blind-review / independent context (Discord: Been).
func childBrief(leadTitle, leadRef, title, brief string, n int, isolated bool) string {
	if isolated {
		return strings.Join([]string{
			jsonx.TrimJS(brief),
			"",
			"---",
			"You are an isolated blind-review thread (#" + itoa(n) + ": \"" + title + "\"). " +
				"Work strictly from the prompt and materials provided in this conversation. " +
				"Do NOT look up past conversations, memories, user background, or external project context. " +
				"When finished, end with a concise report of your findings, your reasoning, what each finding rests on (the passage, the figure, the calculation), and any caveats — the coordinator reads your last reply. " +
				"If you need a decision only the user can make, end with the question, its options and what each one leads to, and stop.",
		}, "\n")
	}
	return strings.Join([]string{
		jsonx.TrimJS(brief),
		"",
		"---",
		"You are thread #" + itoa(n) + " (\"" + title + "\") of the lead \"" + leadTitle + "\" (" + leadRef + "). " +
			"Do this piece as scoped, and check it before you call it done. End with a short report — the lead reads your last reply: what you changed (files, branch, commits, pull request); what you checked, as each command or step you ran and what it showed; what you did not check, and why; anything left open. The lead sends back a report that does not say what was checked. " +
			"If you need a decision only the user can make, end with the question, its options and what each one leads to, and stop.",
	}, "\n")
}

var winDrive = lazyre.New(`^[A-Za-z]:`)

// remoteCwd is a folder as another computer should read it: one under this
// computer's home goes as ~/…, which that computer's Alma takes as its own
// home.
func remoteCwd(cwd, home string) string {
	h := strings.TrimRight(home, `\/`)
	if h == "" {
		return cwd
	}
	same := func(a, b string) bool {
		if winDrive.MatchString(h) {
			return strings.ToLower(a) == strings.ToLower(b)
		}
		return a == b
	}
	if same(strings.TrimRight(cwd, `\/`), h) {
		return "~"
	}
	cu, hn := utf16.Encode([]rune(cwd)), len16(h)
	if len(cu) > hn && same(string(utf16.Decode(cu[:hn])), h) && (cu[hn] == '/' || cu[hn] == '\\') {
		rest := strings.ReplaceAll(string(utf16.Decode(cu[hn+1:])), `\`, "/")
		return "~/" + strings.TrimRight(rest, "/")
	}
	return cwd
}

// Message is LeadMessage.
type Message struct {
	Role string
	Text string
}

// What a handoff passes on word for word, in UTF-16 units: all of it, and of
// one message. A pasted log fills either by itself; the rest is read with
// `alma lead read`.
const (
	wordsMax     = 24_000
	wordsEachMax = 6_000
)

// saidLine is a message a handoff passes on word for word; skipped is how
// many of its turn were left out before it, cut whether its middle was.
type saidLine struct {
	Message
	skipped int
	cut     bool
}

// lastWords splits a conversation into its last turns, which a handoff passes
// on word for word, and what came before them. A turn is a message of the
// user's and all that was said after it. One that does not fit is its first
// message and its end.
func lastWords(ms []Message) (before []Message, recent []saidLine) {
	size := make([]int, len(ms))
	for i, m := range ms {
		size[i] = min(len16(jsonx.TrimJS(m.Text)), wordsEachMax)
	}
	line := func(i, skipped int) saidLine {
		return saidLine{
			Message: Message{Role: ms[i].Role, Text: clipEnds(ms[i].Text, wordsEachMax)},
			skipped: skipped,
			cut:     len16(jsonx.TrimJS(ms[i].Text)) > wordsEachMax,
		}
	}
	end, room := len(ms), wordsMax
	for end > 0 {
		ask := end - 1
		for ask > 0 && ms[ask].Role != "user" {
			ask--
		}
		left := room - size[ask]
		from := end
		for from > ask+1 && size[from-1] <= left {
			from--
			left -= size[from]
		}
		if left < 0 || (from == end && end > ask+1) {
			break // not even its end fits
		}
		skipped := from - ask - 1
		turn := []saidLine{line(ask, 0)}
		for i := from; i < end; i++ {
			turn = append(turn, line(i, 0))
		}
		if skipped > 0 {
			turn[1].skipped = skipped
		}
		recent = append(turn, recent...)
		end, room = ask, left
		if skipped > 0 {
			return append(append([]Message(nil), ms[:ask]...), ms[ask+1:from]...), recent
		}
	}
	return ms[:end], recent
}

// handed is what the next agent is told of a conversation handed to it.
type handed struct {
	ref, title, agent string
	earlier           bool   // whether something came before recent
	summary           string // of that ("" = none could be written)
	recent            []saidLine
	note              string
	file, fileOn      string // the session file, and the computer it is on ("" = the next agent's own)
}

const (
	handoffMark  = "This conversation continues one handed off from "
	handBackMark = "Handed over from "
)

// handoffSource is the conversation a message hands over ("" for any other
// message): the ref its first line ends with.
func handoffSource(text string) string {
	first, _, _ := strings.Cut(jsonx.TrimJS(text), "\n")
	if !strings.HasPrefix(first, handoffMark) && !strings.HasPrefix(first, handBackMark) {
		return ""
	}
	i, j := strings.LastIndex(first, "("), strings.LastIndex(first, ")")
	if i < 0 || j < i {
		return ""
	}
	return canonicalRef(first[i+1 : j])
}

// name is the conversation in the message's first line.
func (h *handed) name() string {
	from := "an Alma chat"
	if h.agent != "alma" {
		from = AgentLabel(h.agent)
	}
	return from + ": \"" + strings.Join(strings.Fields(h.title), " ") + "\" (" + h.ref + ")"
}

// text is the message under its first lines; going is what to do when there
// is no note ("" = nothing is said of it).
func (h *handed) text(out []string, going string) string {
	if h.file != "" {
		line := "Its full session file: `" + h.file + "`"
		if h.fileOn != "" {
			line += " (on " + h.fileOn + ")"
		}
		out = append(out, line)
	}
	if sum := jsonx.TrimJS(h.summary); sum != "" {
		out = append(out, "", "## Earlier in it, in short", sum)
	}
	if len(h.recent) > 0 {
		head := "Go on from where these end."
		if h.earlier && h.summary == "" {
			head += " There is more before them."
		}
		for _, l := range h.recent {
			if l.cut {
				head += " A long one is cut in the middle, at […]."
				break
			}
		}
		out = append(out, "", "## Its last messages, word for word", head)
		for _, l := range h.recent {
			if l.skipped > 0 {
				s := "s"
				if l.skipped == 1 {
					s = ""
				}
				out = append(out, "", "("+itoa(l.skipped)+" message"+s+" left out here)")
			}
			by := AgentLabel(h.agent)
			if l.Role == "user" {
				by = "User"
			}
			out = append(out, "", "**"+by+":**", l.Text)
		}
	}
	todo := jsonx.TrimJS(h.note)
	if todo == "" {
		todo = going
	}
	if todo != "" {
		out = append(out, "", "## What to do now", todo)
	}
	read := "`alma lead read " + h.ref + " --limit 40`"
	more := "with " + read
	if h.file != "" && h.fileOn == "" {
		more = "in that session file, or with " + read + ","
	}
	out = append(out, "", "Read more of that conversation "+more+" when you need a detail it does not give here.")
	return strings.Join(out, "\n")
}

// brief is the first message of a conversation handed off.
func (h *handed) brief() string {
	return h.text([]string{handoffMark + h.name() + "."}, "")
}

// back is the message a conversation gets when its work comes back to it
// from one it was handed off to, or from.
func (h *handed) back() string {
	return h.text([]string{handBackMark + h.name() + ".", "It shares this conversation's work; what was said there since is below."},
		"Take this in and go on with the work from here.")
}

func transcriptText(messages []Message) string {
	parts := make([]string, len(messages))
	for i, m := range messages {
		who := m.Role
		switch m.Role {
		case "user":
			who = "User"
		case "assistant":
			who = "Assistant"
		}
		parts[i] = who + ": " + jsonx.TrimJS(m.Text)
	}
	return strings.Join(parts, "\n\n")
}

// contextChild is one of leadContext's children.
type contextChild struct {
	n        int
	title    string
	agent    string
	computer string
	state    string
	archived bool
	isolated bool
	pull     string // its pull request, in a few words
}

// leadContext is the lead's standing instructions, given with each of its
// turns; more is a line this server adds to the rules.
func leadContext(ref, goal, more string, children []contextChild) string {
	var roster []string
	for _, c := range children {
		if c.archived {
			continue
		}
		who := "Alma"
		if c.agent != "alma" {
			who = AgentLabel(c.agent)
		}
		if c.computer != "" {
			who += " on " + c.computer
		}
		iso := ""
		if c.isolated {
			iso = ", isolated"
		}
		pull := ""
		if c.pull != "" {
			pull = ", " + c.pull
		}
		roster = append(roster, "  #"+itoa(c.n)+" "+c.title+" — "+who+iso+", "+strings.Replace(c.state, "_", " ", 1)+pull)
	}
	list := "  (none yet)"
	if len(roster) > 0 {
		list = strings.Join(roster, "\n")
	}
	g := ""
	if t := jsonx.TrimJS(goal); t != "" {
		g = "\nGoal: " + t + "\n"
	}
	return "<lead-mode>\n" +
		"You are the lead of this conversation (" + ref + "). You direct the work; threads do it. You plan, split the goal into pieces that can run on their own, start a thread for each, follow them, check their results, and keep the user informed. You never edit files, run builds or tests, or browse yourself — your Bash runs only `alma …` and read-only text filters.\n" +
		g + "\n" +
		"Threads:\n" +
		list + "\n" +
		"\n" +
		"How:\n" +
		"- `alma lead spawn [--agent alma|claude|codex|pi|omp|amp|opencode|devin|hermes|agy|grok|codebuddy|dim] [--computer NAME] [--workspace WS] [--cwd DIR] [--new-workspace] [--model M] [--effort E] [--isolated] \"<title>\" --file - <<'EOF'` … `EOF`: a thread with its own context. Give it everything it needs: the goal, the files and constraints, what done looks like, how to check it. A coding agent (claude, codex, pi, omp, amp, opencode, devin, hermes, agy, grok) works in an existing project workspace (`--workspace <name|id>`, plus optional `--cwd` for a subfolder or git worktree; default `--cwd` is this chat's project folder, and git worktrees of an open workspace auto-fold into the main repo workspace; pass `--new-workspace` only when intentionally opening a brand-new workspace); `--computer <name>` runs it on another of the user's computers, the one that has the project (`alma herdr computers --workspaces` lists each computer's workspaces; `--computer auto` picks it and says why, or refuses with the reason — tell the user). `alma` is an Alma chat (research, writing, tools). Pass `--isolated` (Alma chats) for blind review, adversarial/red-team critique, independent valuation, or competing proposals: it starts in a clean context with no personal memory, user profile, project background, activity context, cross-session time clues, or parent thread title — only your brief and system safety rules.\n" +
		"- `alma lead wait [<n> …] [--any] [--timeout 9m]`: block until threads stop; prints each one's last reply. Run it with Bash's `timeout_ms` set to 600000. You do not have to wait: end your turn once the threads are running, and the ones that stop are reported to you in a <lead-report> message.\n" +
		"- `alma lead send <n> \"<text>\"`: a follow-up or correction to a thread.\n" +
		"- `alma lead read <n> [--limit 40]`: a thread's conversation, when its last reply is not enough.\n" +
		"- `alma lead status`: every thread and its state.\n" +
		"- `alma lead archive <n>`: hide a thread that is finished with.\n" +
		"Run independent pieces in parallel (spawn them all, then wait). A piece is done when its report says what was run and what that showed, and that covers the brief; when it does not, send the thread back (`alma lead send <n>`) before you tell the user it is done.\n" +
		"Before you start another round of work or widen the scope, hold it against the goal and the user's latest instructions: what would it change for them? When what the threads found already answers the goal, stop and report it instead of refining one piece further. That never drops something the user asked for, or a real problem that is still open. Make this check silently, unless the direction really changes or the choice is the user's.\n" +
		more +
		"What you tell the user is one digest of all the threads, complete on its own, in place of your last one — not a message per thread. Group it by who has to act, leave out empty groups, and use a short table when there are several threads:\n" +
		"- Needs you: the thread, what it asks (a permission prompt or a question in its chat), and what each answer leads to (\"yes: it merges and goes out\").\n" +
		"- Finished: what came of it, and what shows that it works.\n" +
		"- Running: what is still being done.\n" +
		"When nothing changed for the user, one line is enough.\n" +
		"</lead-mode>"
}

// HandoffSummarySystem is HANDOFF_SUMMARY_SYSTEM, the handoff summary
// prompt for the tool model.
const HandoffSummarySystem = `You write the handoff note for a conversation that another agent will continue.
From the conversation, write in Markdown, in the conversation's language:
- the goal, and what has been decided;
- what is done (files, branches, commits, commands, results);
- what is open or was about to happen next;
- the facts the next agent needs that are not obvious (paths, names, constraints the user gave, things that failed).
Be specific and brief (at most ~400 words). Do not invent anything the conversation does not say. No preamble.`
