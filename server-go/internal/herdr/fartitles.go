package herdr

// The titles of the chats on the other computers hc is connected to. agy,
// grok, pi and omp write a chat's title in their own files and leave the
// terminal's alone, so the title up there is the shell's from before they
// ran: every such chat was called "me@mac: ~/project" in this computer's
// list (PM-813). That computer's own Alma reads the files; here they are
// read through hc, by the same rules.

import (
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"maps"
	"regexp"
	"strings"
	"sync"

	"github.com/yetone/alma/server-go/internal/herdrtranscript"
)

const (
	// farTitleSoonMS is how soon a file that didn't have the title is looked
	// at again; each look that brings nothing doubles it, to farTitleIdleMS.
	farTitleSoonMS = 5_000
	// farTitleIdleMS is how long a title stands before its file is looked at
	// again.
	farTitleIdleMS = 30_000
	// farTitleRetryMS is the longest wait between tries of a computer that
	// can't be read.
	farTitleRetryMS = 300_000
	// farTitleKeepMS is how long a file nobody asks about is kept.
	farTitleKeepMS = 600_000
	// farTitleMax is the most one file may unpack to.
	farTitleMax = 32 << 20
)

// farTitleWhole prints "T <sum>" for a file and, unless the sum is the one
// had, the file, packed when that computer can. "T" alone is no such file.
const farTitleWhole = `f=%f
if [ -f "$f" ]; then
s=$(cksum <"$f") || exit 3
echo "T $s"
[ "$s" = '%s' ] || gzip -c <"$f" 2>/dev/null || cat "$f"
else echo T; fi`

// farTitleLines is farTitleWhole of a pi or omp session's lines that name it,
// from the parts readPiSessionTitle reads.
const farTitleLines = `f=%f
if [ -f "$f" ]; then
n=$(wc -c <"$f") || exit 3
b=$(if [ "$n" -le 524288 ]; then cat "$f"; else head -c 16384 "$f"; echo; tail -c 262144 "$f"; fi | LC_ALL=C grep -E '^\{.*"type" *: *"(title|title_change|session|session_info)"')
s=$(printf %s "$b" | cksum)
echo "T $s"
[ "$s" = '%s' ] || printf '%s\n' "$b"
else echo T; fi`

func farTitleScript(form, file, had string) string {
	return strings.NewReplacer("%f", machineShq(file), "'%s'", "'"+had+"'").Replace(form)
}

// FarTitles keeps the titles of the other computers' chats.
type FarTitles struct {
	// Changed hears that a title did (nil: nobody).
	Changed func()

	now   func() float64
	async func(func())

	mu    sync.Mutex
	files map[string]*farTitleFile
}

// farTitleFile is what is known of one file with titles: agy's has all its
// chats', the others' one.
type farTitleFile struct {
	sum     string            // of the text last taken in, "" for none
	titles  map[string]string // by session id in lower case
	ids     map[string]bool   // the chats asked about
	usedAt  float64
	askedAt float64
	asked   bool // at least once
	quiet   int  // looks in a row that brought nothing
	fails   int
	running bool
}

func newFarTitles(now func() float64, async func(func())) *FarTitles {
	if now == nil {
		now = sleepNowMS
	}
	return &FarTitles{now: now, async: async, files: map[string]*farTitleFile{}}
}

// farTitleWait is wait doubled times times, at most most.
func farTitleWait(wait float64, times int, most float64) float64 {
	for ; times > 0 && wait < most; times-- {
		wait *= 2
	}
	return min(wait, most)
}

// due is whether the file is to be read now for a chat it has title for.
func (l *farTitleFile) due(now float64, title string) bool {
	wait := float64(farTitleIdleMS)
	switch {
	case l.running:
		return false
	case !l.asked:
		return true
	case l.fails > 0:
		wait = farTitleWait(farTitleSoonMS, l.fails-1, farTitleRetryMS)
	case title == "":
		wait = farTitleWait(farTitleSoonMS, l.quiet-1, farTitleIdleMS)
	}
	return now-l.askedAt >= wait
}

// Title is the title agent's session has on m, "" while it is unknown. It
// never waits: a title read later is told to Changed.
func (f *FarTitles) Title(m *RemoteMachine, address, agent, session string) string {
	if !reTranscriptID.MatchString(session) {
		return ""
	}
	id := strings.ToLower(session)
	key, root := m.Name+"\n"+agent+"\n"+id, ""
	if agent == "agy" {
		if root = m.agyRoot(address); root == "" {
			return ""
		}
		key = m.Name + "\n" + agent + "\n" + root
	}
	now := f.now()
	f.mu.Lock()
	l := f.files[key]
	if l == nil {
		maps.DeleteFunc(f.files, func(_ string, l *farTitleFile) bool { return !l.running && now-l.usedAt > farTitleKeepMS })
		l = &farTitleFile{ids: map[string]bool{}}
		f.files[key] = l
	}
	l.usedAt = now
	title := l.titles[id]
	if !l.ids[id] {
		l.ids[id] = true
		if title == "" {
			l.quiet = 0
		}
	}
	due := l.due(now, title)
	if due {
		l.asked, l.running, l.askedAt = true, true, now
	}
	had := l.sum
	f.mu.Unlock()
	if due {
		f.async(func() {
			if f.read(l, m, agent, session, root, had) && f.Changed != nil {
				f.Changed()
			}
		})
	}
	return title
}

// read takes a file in: whether a title asked about changed.
func (f *FarTitles) read(l *farTitleFile, m *RemoteMachine, agent, session, root, had string) bool {
	var sum string
	var titles map[string]string
	file, form, err := m.titleFile(agent, session, root)
	if err == nil && file != "" {
		sum, titles, err = askFarTitles(m, file, form, had, agent, strings.ToLower(session))
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	l.running = false
	if err != nil {
		// What is known stays: a computer out of reach for a moment didn't
		// rename its chats.
		l.fails++
		return false
	}
	l.fails = 0
	if titles == nil {
		l.quiet++ // the same text, or no file yet
		return false
	}
	changed := false
	for id := range l.ids {
		changed = changed || titles[id] != l.titles[id]
	}
	if changed {
		l.quiet = 0
	} else {
		l.quiet++
	}
	l.sum, l.titles = sum, titles
	return changed
}

var errFarTitles = errors.New("no titles in the answer")

// askFarTitles is the file's sum and, when it isn't had, its titles; nil
// titles for the same text or no file.
func askFarTitles(m *RemoteMachine, file, form, had, agent, id string) (string, map[string]string, error) {
	res, err := m.exec(m.Name, farTitleScript(form, file, had), 15)
	if err != nil {
		return "", nil, err
	}
	if res.Code != 0 {
		return "", nil, errFarTitles
	}
	// A login shell may have said something first.
	text := append([]byte("\n"), res.Stdout...)
	var line, body []byte
	for {
		at := bytes.Index(text, []byte("\nT"))
		if at < 0 {
			return "", nil, errFarTitles
		}
		line, body, _ = bytes.Cut(text[at+1:], []byte("\n"))
		line = bytes.TrimRight(line, "\r")
		if string(line) == "T" {
			return had, nil, nil
		}
		if len(line) > 2 && line[1] == ' ' && farSum.Match(bytes.TrimSpace(line[2:])) {
			break
		}
		text = text[at+2:]
	}
	sum := string(bytes.TrimSpace(line[2:]))
	if sum == had {
		return sum, nil, nil
	}
	if bytes.HasPrefix(body, []byte{0x1f, 0x8b}) {
		z, err := gzip.NewReader(bytes.NewReader(body))
		if err != nil {
			return "", nil, err
		}
		if body, err = io.ReadAll(io.LimitReader(z, farTitleMax)); err != nil {
			return "", nil, err
		}
	}
	title, ok := "", true
	switch agent {
	case "agy":
		titles, ok := herdrtranscript.AgyMetaTitles(body)
		if !ok {
			return "", nil, errFarTitles
		}
		return sum, titles, nil
	case "grok":
		title, ok = herdrtranscript.GrokSummaryTitle(body)
	default:
		title = herdrtranscript.PiTitleOf(string(body))
	}
	if !ok {
		return "", nil, errFarTitles
	}
	return sum, map[string]string{id: title}, nil
}

// agyRoot is the app data folder of the agy in a terminal, "" when the last
// look didn't find one.
func (r *RemoteMachine) agyRoot(address string) string {
	l := r.currentLook()
	if l == nil || l.Agy == nil {
		return ""
	}
	a, _ := l.Agy.Get(address)
	return a.Root
}

// titleFile is the file on the machine a session's title is in and how it is
// read; "" when there is none yet. root is agy's app data folder.
func (r *RemoteMachine) titleFile(agent, session, root string) (file, form string, err error) {
	if agent == "agy" {
		return posixJoin(root, "cache", "conversation_metadata.json"), farTitleWhole, nil
	}
	file, err = r.TranscriptPath(agent, session, "")
	if err != nil || file == "" {
		return "", "", err
	}
	if agent == "grok" {
		if posixBase(file) != "chat_history.jsonl" {
			return "", "", nil // a subagent's transcript has no summary
		}
		return posixJoin(posixDir(file), "summary.json"), farTitleWhole, nil
	}
	return file, farTitleLines, nil
}

// RemoteTitle is the title of the chat an agent on another computer is in,
// "" while it is unknown.
func (s *CoreSource) RemoteTitle(address, agent, session string) string {
	name := MachineOf(address)
	if name == "" || session == "" {
		return ""
	}
	s.mu.Lock()
	m := s.machines[name]
	s.mu.Unlock()
	if m == nil || m.Unreadable() {
		return ""
	}
	// herdr may name a pi's session by its file.
	if herdrtranscript.IsPiAgent(agent) {
		if f := herdrtranscript.PiSessionFileName(posixBase(session)); f != nil {
			session = f.ID
		}
	}
	return s.FarTitles.Title(m, address, agent, session)
}

// shellPromptTitle is a terminal title that is only the shell's prompt, as
// zsh and bash set it: "me@mac: ~/project".
var shellPromptTitle = regexp.MustCompile(`^[^\s@:/]+@[^\s@:/]+: ?[~/]`)
