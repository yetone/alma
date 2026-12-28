package herdr

// accounts.go keeps the person's further logins of Claude Code and Codex
// (a work and a private subscription) and says which one a chat is on.
//
// Both agents keep a login, its sessions and its settings in one folder,
// ~/.claude and ~/.codex, or the one $CLAUDE_CONFIG_DIR / $CODEX_HOME names.
// An account is such a folder with a name; the default login is no account
// and stays where it is. Alma never reads or moves a login: the agent signs
// in by itself, in its own terminal, the first time it starts there.
//
// A session can only be opened again from the folder it lies in, so the
// session a chat opens says its account (Where). Restarting a chat, waking,
// branching and reopening it hold no word about accounts and still come back
// on the right one.

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/yetone/alma/server-go/internal/herdrtranscript"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/lazyre"
)

// AccountLabel is the terminal label that holds the id of the account its
// agent was started on.
const AccountLabel = "alma.account"

// AgentAccount is one further login.
type AgentAccount struct {
	ID    string // short, never changes
	Name  string // what the person calls it
	Agent string // "claude", "codex", or "agy"
	// Dir is the agent's folder, exactly as it is given to the agent:
	// Claude Code names its keychain entry after this very text, Codex reads
	// CODEX_HOME from it, and Antigravity (agy) isolates its .gemini state
	// and credentials under HOME/USERPROFILE.
	Dir string
}

// accountVar is the variable that gives agent another folder, "" for an
// agent that has no accounts here.
func accountVar(agent string) string {
	switch agent {
	case "claude":
		return "CLAUDE_CONFIG_DIR"
	case "codex":
		return "CODEX_HOME"
	case "agy":
		return "HOME"
	}
	return ""
}

// AccountEnv returns the environment variable overrides that isolate an agent
// process to x on goos. Returns nil for unsupported agents or an empty Dir.
func AccountEnv(x AgentAccount, goos string) map[string]string {
	if x.Dir == "" {
		return nil
	}
	switch x.Agent {
	case "claude":
		return map[string]string{"CLAUDE_CONFIG_DIR": x.Dir}
	case "codex":
		return map[string]string{"CODEX_HOME": x.Dir}
	case "agy":
		// Force file-backed OAuth storage so isolated HOME directories never
		// hit macOS Keychain (which has no login.keychain-db in the isolated
		// home and would pop a blocking "Keychain Not Found" system dialog).
		if goos == "windows" {
			return map[string]string{
				"USERPROFILE":                      x.Dir,
				"AGY_CLI_FORCE_FILE_TOKEN_STORAGE": "1",
			}
		}
		return map[string]string{
			"HOME":                             x.Dir,
			"AGY_CLI_FORCE_FILE_TOKEN_STORAGE": "1",
		}
	}
	return nil
}

// DefaultAccountsFile returns the shared accounts.json path for this computer.
func DefaultAccountsFile(home, sharedDir string) string {
	if sharedDir == "" {
		if home == "" {
			return ""
		}
		sharedDir = HerdrSharedDir(home)
	}
	return filepath.Join(sharedDir, "accounts.json")
}

// AgentAccounts is the list, in a file every server on this herdr reads.
type AgentAccounts struct {
	file, home string
	now        func() float64

	mu     sync.Mutex
	list   []AgentAccount // replaced, never written into
	stamp  string
	looked float64
	// where: the account each session was found on ("" for the default
	// login), and until when the sessions found nowhere are not looked for.
	where map[string]string
	miss  map[string]float64
}

// NewAgentAccounts reads file ("" keeps the list for this run only).
func NewAgentAccounts(file, home string, now func() float64) *AgentAccounts {
	a := &AgentAccounts{file: file, home: home, now: now, where: map[string]string{}, miss: map[string]float64{}}
	if a.now == nil {
		a.now = func() float64 { return float64(time.Now().UnixMilli()) }
	}
	a.mu.Lock()
	a.read()
	a.mu.Unlock()
	return a
}

func (a *AgentAccounts) read() {
	a.looked, a.stamp = a.now(), fileStamp(a.file)
	a.set(readAccounts(a.file))
}

// set takes list as the accounts there are, with mu held.
func (a *AgentAccounts) set(list []AgentAccount) {
	if len(list) == 0 && len(a.list) == 0 {
		return
	}
	a.list = list
	clear(a.where)
	clear(a.miss)
	var claude, codex, agy []string
	names := map[string]string{}
	for _, x := range list {
		names[filepath.Clean(x.Dir)] = x.Name
		switch x.Agent {
		case "claude":
			claude = append(claude, x.Dir)
		case "codex":
			codex = append(codex, x.Dir)
		case "agy":
			agy = append(agy, x.Dir)
		}
	}
	herdrtranscript.SetAccountDirs(claude, codex)
	herdrtranscript.SetAgyAccountDirs(agy)
	herdrtranscript.SetAccountNames(names)
}

// List is every account, in the order they were added. Not to be written.
func (a *AgentAccounts) List() []AgentAccount {
	if a == nil {
		return nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	// Another server on this herdr may have changed the file.
	if now := a.now(); a.file != "" && now-a.looked >= 2_000 {
		a.looked = now
		if s := fileStamp(a.file); s != a.stamp {
			a.read()
		}
	}
	return a.list
}

// Get is the account with id.
func (a *AgentAccounts) Get(id string) (AgentAccount, bool) {
	for _, x := range a.List() {
		if x.ID == id {
			return x, true
		}
	}
	return AgentAccount{}, false
}

func readAccounts(file string) []AgentAccount {
	if file == "" {
		return nil
	}
	o := readObject(file)
	if o == nil {
		return nil
	}
	items, _ := o.Val("accounts").([]any)
	var out []AgentAccount
	for _, i := range items {
		x := objOf(i)
		if x == nil {
			continue
		}
		c := AgentAccount{ID: jsStr(x.Val("id")), Name: jsStr(x.Val("name")), Agent: jsStr(x.Val("agent")), Dir: jsStr(x.Val("dir"))}
		if c.ID == "" || c.Name == "" || accountVar(c.Agent) == "" || accountDirWhy(c.Dir) != "" {
			continue
		}
		out = append(out, c)
	}
	return out
}

func (a *AgentAccounts) save(list []AgentAccount) error {
	if a.file != "" {
		items := make([]any, 0, len(list))
		for _, x := range list {
			items = append(items, obj("id", x.ID, "name", x.Name, "agent", x.Agent, "dir", x.Dir))
		}
		if err := writeWhole(a.file, strconv.Itoa(os.Getpid()), jsonx.Marshal(obj("accounts", items))); err != nil {
			return err
		}
	}
	a.stamp, a.looked = fileStamp(a.file), a.now()
	a.set(list)
	return nil
}

// badAccount is a request the person can put right. Code tells a client that
// words it in the person's language which: "bad_request", "account_folder"
// (a folder that can't be one) or "account_taken" (another account's).
type badAccount struct{ Code, Msg string }

func (e badAccount) Error() string { return e.Msg }

func badFolder(msg string) error { return badAccount{"account_folder", msg} }

// accountDirWhy is why dir can't be an agent's folder, "" when it can: it is
// typed at a shell, which a line break would end early.
func accountDirWhy(dir string) string {
	if !filepath.IsAbs(dir) {
		return "the folder must be a full path"
	}
	if strings.IndexFunc(dir, unicode.IsControl) >= 0 || strings.Contains(dir, `"`) || !utf8.ValidString(dir) {
		return "the folder's name can't be used"
	}
	return ""
}

func accountName(name string) (string, error) {
	name = strings.Join(strings.Fields(name), " ")
	if name == "" {
		return "", badAccount{"bad_request", "a name is required"}
	}
	if utf8.RuneCountInString(name) > 40 || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return "", badAccount{"bad_request", "the name is too long"}
	}
	return name, nil
}

var notSlug = lazyre.New(`[^a-z0-9]+`)

// Add makes an account. dir "" is a new folder beside the default one,
// named after the account.
func (a *AgentAccounts) Add(agent, name, dir string) (AgentAccount, error) {
	if accountVar(agent) == "" {
		return AgentAccount{}, badAccount{"bad_request", "accounts are for claude, codex and agy"}
	}
	name, err := accountName(name)
	if err != nil {
		return AgentAccount{}, err
	}
	a.List()
	a.mu.Lock()
	defer a.mu.Unlock()
	taken := func(d string) bool {
		return slices.ContainsFunc(a.list, func(x AgentAccount) bool { return sameFolder(x.Dir, d) })
	}
	base := filepath.Join(a.home, "."+agent)
	if dir = strings.TrimSpace(dir); dir != "" {
		if dir == "~" || strings.HasPrefix(dir, "~/") || strings.HasPrefix(dir, `~\`) {
			dir = filepath.Join(a.home, dir[1:])
		}
		if why := accountDirWhy(dir); why != "" {
			return AgentAccount{}, badFolder(why)
		}
		dir = filepath.Clean(dir)
		if sameFolder(dir, base) || (agent == "agy" && (sameFolder(dir, filepath.Join(a.home, ".gemini")) || sameFolder(dir, filepath.Join(a.home, ".gemini", "antigravity-cli")))) {
			return AgentAccount{}, badFolder("that folder is the default account's")
		}
		if sameFolder(dir, a.home) {
			return AgentAccount{}, badFolder("choose a folder of its own for the account")
		}
		if taken(dir) {
			return AgentAccount{}, badAccount{"account_taken", "that folder is another account's"}
		}
	} else {
		// A folder of that name that is no account now is taken as it is:
		// an account removed and added again is still signed in.
		stem := base
		if slug := strings.Trim(notSlug.ReplaceAllString(strings.ToLower(name), "-"), "-"); slug != "" {
			stem += "-" + slug
			dir = stem
		}
		for n := 2; dir == "" || taken(dir); n++ {
			dir = stem + "-" + strconv.Itoa(n)
		}
	}
	if st, err := os.Stat(dir); err == nil && !st.IsDir() {
		return AgentAccount{}, badFolder("that is a file, not a folder")
	} else if err != nil {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return AgentAccount{}, badFolder("the folder can't be made: " + err.Error())
		}
		shareAccountFiles(agent, a.home, base, dir)
	}
	x := AgentAccount{ID: a.freeID(), Name: name, Agent: agent, Dir: dir}
	return x, a.save(append(slices.Clone(a.list), x))
}

func (a *AgentAccounts) freeID() string {
	for {
		b := make([]byte, 4)
		_, _ = rand.Read(b)
		id := hex.EncodeToString(b)
		if !slices.ContainsFunc(a.list, func(x AgentAccount) bool { return x.ID == id }) {
			return id
		}
	}
}

// shareAccountFiles links the person's own instructions and skills into a
// new account's folder, so the agent works there as it does on the default
// login. Not its settings: they can name a gateway or a key, which would
// answer in the account's place. For Antigravity (which isolates via HOME),
// link common developer dotfiles (.gitconfig, .ssh, .npmrc, .netrc) from home
// so tools spawned inside sessions keep working while .gemini stays isolated.
// A link that can't be made (Windows without developer mode) is left out.
func shareAccountFiles(agent, home, from, to string) {
	if agent == "agy" {
		for _, n := range []string{".gitconfig", ".ssh", ".npmrc", ".netrc"} {
			if _, err := os.Stat(filepath.Join(home, n)); err == nil {
				_ = os.Symlink(filepath.Join(home, n), filepath.Join(to, n))
			}
		}
		return
	}
	names := []string{"CLAUDE.md", "skills", "agents", "commands"}
	if agent == "codex" {
		names = []string{"AGENTS.md", "skills", "prompts"}
	}
	for _, n := range names {
		if _, err := os.Stat(filepath.Join(from, n)); err == nil {
			_ = os.Symlink(filepath.Join(from, n), filepath.Join(to, n))
		}
	}
}

// Rename gives the account another name; its folder stays.
func (a *AgentAccounts) Rename(id, name string) (AgentAccount, error) {
	name, err := accountName(name)
	if err != nil {
		return AgentAccount{}, err
	}
	a.List()
	a.mu.Lock()
	defer a.mu.Unlock()
	i := slices.IndexFunc(a.list, func(x AgentAccount) bool { return x.ID == id })
	if i < 0 {
		return AgentAccount{}, errNoAccount
	}
	list := slices.Clone(a.list)
	list[i].Name = name
	return list[i], a.save(list)
}

// Remove forgets the account. Its folder, with the login and the chats,
// stays on disk.
func (a *AgentAccounts) Remove(id string) error {
	a.List()
	a.mu.Lock()
	defer a.mu.Unlock()
	i := slices.IndexFunc(a.list, func(x AgentAccount) bool { return x.ID == id })
	if i < 0 {
		return errNoAccount
	}
	return a.save(slices.Delete(slices.Clone(a.list), i, i+1))
}

var errNoAccount error = badAccount{"bad_request", "no such account"}

// Where is the account whose folder holds agent's session ("" with found:
// the default login's; not found: in none of them, as before a chat's first
// message).
func (a *AgentAccounts) Where(agent, session string) (id string, found bool) {
	list := a.List()
	if len(list) == 0 || accountVar(agent) == "" || !herdrtranscript.ValidSessionID(session) {
		return "", false
	}
	key := agent + ":" + session
	a.mu.Lock()
	id, found = a.where[key]
	missing := a.miss[key] > a.now()
	a.mu.Unlock()
	if found || missing {
		return id, found
	}
	if a.holds(agent, filepath.Join(a.home, "."+agent), session) {
		found = true
	} else {
		for _, x := range list {
			if x.Agent == agent && a.holds(agent, x.Dir, session) {
				id, found = x.ID, true
				break
			}
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.where)+len(a.miss) > 4096 {
		clear(a.where)
		clear(a.miss)
	}
	if found {
		a.where[key] = id
		delete(a.miss, key)
	} else {
		a.miss[key] = a.now() + 5_000
	}
	return id, found
}

// holds: whether the agent's folder dir has the session.
func (a *AgentAccounts) holds(agent, dir, session string) bool {
	switch agent {
	case "codex":
		file, _ := herdrtranscript.FindCodexRecord(session, []string{dir})
		return file != ""
	case "claude":
		return herdrtranscript.ClaudeTranscriptIn(dir, session) != ""
	default:
		return false
	}
}

// For is the account agent is to be started on with args: the one whose
// folder holds the session args open, else asked, else none.
func (a *AgentAccounts) For(agent string, args []string, asked string) (AgentAccount, bool, error) {
	var want AgentAccount
	if asked != "" {
		x, ok := a.Get(asked)
		if !ok || x.Agent != agent {
			return AgentAccount{}, false, &RPCError{Code: "no_account", Message: "that account isn't there any more"}
		}
		want = x
	}
	if session := openedSession(agent, args); session != "" {
		if want.ID != "" && a.holds(agent, want.Dir, session) {
			return want, true, nil
		}
		if id, found := a.Where(agent, session); found {
			// "": the default login's.
			x, ok := a.Get(id)
			return x, ok, nil
		}
	}
	return want, want.ID != "", nil
}

// openedSession is the session an agent's arguments open, "" for none.
func openedSession(agent string, args []string) string {
	for i, w := range args {
		if agent == "codex" {
			if (w == "resume" || w == "fork") && i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
				return args[i+1]
			}
			continue
		}
		if v, ok := strings.CutPrefix(w, "--resume="); ok {
			return v
		}
		if (w == "--resume" || w == "-r") && i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
			return args[i+1]
		}
	}
	return ""
}

// onAccount is line, an agent's command as it is typed at shell (the
// program's name), with the account's folder given to that one command: what
// is started at the same prompt later is on the default login again.
func onAccount(shell, line string, x AgentAccount) string {
	name := accountVar(x.Agent)
	if x.Agent == "agy" && (shell == "pwsh" || shell == "powershell" || shell == "cmd") {
		name = "USERPROFILE"
	}
	switch shell {
	case "pwsh", "powershell":
		// finally: Ctrl+C ends the line early, and the variable must not
		// stay behind.
		if x.Agent == "agy" {
			return "$almaWas=$env:" + name + "; $almaTok=$env:AGY_CLI_FORCE_FILE_TOKEN_STORAGE; $env:" + name + "='" + strings.ReplaceAll(x.Dir, "'", "''") +
				"'; $env:AGY_CLI_FORCE_FILE_TOKEN_STORAGE='1'; try { " + line + " } finally { $env:" + name + "=$almaWas; $env:AGY_CLI_FORCE_FILE_TOKEN_STORAGE=$almaTok }"
		}
		return "$almaWas=$env:" + name + "; $env:" + name + "='" + strings.ReplaceAll(x.Dir, "'", "''") +
			"'; try { " + line + " } finally { $env:" + name + "=$almaWas }"
	case "cmd":
		if x.Agent == "agy" {
			return `set "` + name + "=" + x.Dir + `" && set "AGY_CLI_FORCE_FILE_TOKEN_STORAGE=1" && ` + line + ` & set "` + name + `=" & set "AGY_CLI_FORCE_FILE_TOKEN_STORAGE="`
		}
		return `set "` + name + "=" + x.Dir + `" && ` + line + ` & set "` + name + `="`
	case "csh", "tcsh":
		if x.Agent == "agy" {
			return "env " + name + "=" + shellQuote(x.Dir) + " AGY_CLI_FORCE_FILE_TOKEN_STORAGE=1 " + line
		}
		return "env " + name + "=" + shellQuote(x.Dir) + " " + line
	}
	if x.Agent == "agy" {
		return name + "=" + shellQuote(x.Dir) + " AGY_CLI_FORCE_FILE_TOKEN_STORAGE=1 " + line
	}
	return name + "=" + shellQuote(x.Dir) + " " + line
}

// shellNameOf is the shell in t's foreground, as shells names it.
func shellNameOf(t *jsonx.Object) string {
	fg := objOf(t.Val("foreground"))
	name, _ := strAt(fg, "name")
	if name == "" {
		if argv := strsOf(val(fg, "argv")); len(argv) > 0 {
			name = argv[0]
		}
	}
	return programName(name)
}

func readObject(file string) *jsonx.Object {
	b, err := os.ReadFile(file)
	if err != nil {
		return nil
	}
	v, err := jsonx.Parse(b)
	if err != nil {
		return nil
	}
	return objOf(v)
}

// accountLogin is what the folder says about its login: whether the agent
// has signed in there, and as whom when it says so.
func accountLogin(x AgentAccount) (signedIn bool, email string) {
	if x.Agent == "agy" {
		cliDir := filepath.Join(x.Dir, ".gemini", "antigravity-cli")
		for _, tok := range []string{"antigravity-oauth-token", "antigravity-oauth-token-unified"} {
			if _, err := os.Stat(filepath.Join(cliDir, tok)); err == nil {
				return true, ""
			}
		}
		if entries, err := os.ReadDir(filepath.Join(cliDir, "conversations")); err == nil && len(entries) > 0 {
			return true, ""
		}
		return false, ""
	}
	if x.Agent == "codex" {
		o := readObject(filepath.Join(x.Dir, "auth.json"))
		if o == nil {
			return false, ""
		}
		token := jsStr(val(objOf(o.Val("tokens")), "id_token"))
		if parts := strings.Split(token, "."); len(parts) == 3 {
			if b, err := base64.RawURLEncoding.DecodeString(parts[1]); err == nil {
				if v, err := jsonx.Parse(b); err == nil {
					email = jsStr(val(objOf(v), "email"))
				}
			}
		}
		return true, email
	}
	o := readObject(filepath.Join(x.Dir, ".claude.json"))
	if in := objOf(val(o, "oauthAccount")); in != nil {
		return true, jsStr(in.Val("emailAddress"))
	}
	_, err := os.Stat(filepath.Join(x.Dir, ".credentials.json"))
	return err == nil, ""
}

// accountFolderName is what a second folder of an agent is usually called.
var accountFolderName = lazyre.New(`^\.(claude|codex|agy)[-_.][\w.-]+$`)

// Found is the folders in the home folder that look like further logins the
// person set up by hand and that are no accounts yet, to be offered.
func (a *AgentAccounts) Found() []AgentAccount {
	list := a.List()
	entries, err := os.ReadDir(a.home)
	if err != nil {
		return nil
	}
	var out []AgentAccount
	for _, e := range entries {
		m := accountFolderName.FindStringSubmatch(e.Name())
		if m == nil {
			continue
		}
		x := AgentAccount{Agent: m[1], Dir: filepath.Join(a.home, e.Name()), Name: strings.TrimLeft(e.Name()[len(m[1])+1:], "-_.")}
		if x.Name == "" || slices.ContainsFunc(list, func(y AgentAccount) bool { return sameFolder(x.Dir, y.Dir) }) {
			continue
		}
		// Signed in: a backup or an editor's folder isn't.
		if in, _ := accountLogin(x); in {
			out = append(out, x)
		}
	}
	return out
}

// DefaultLogin checks whether the agent's system default folder (~/.claude,
// ~/.codex, or home for agy) holds a local login on disk.
func (a *AgentAccounts) DefaultLogin(agent string) (signedIn bool, email string) {
	if a == nil || a.home == "" {
		return false, ""
	}
	dir := filepath.Join(a.home, "."+agent)
	if agent == "agy" {
		dir = a.home
	}
	return accountLogin(AgentAccount{Agent: agent, Dir: dir})
}
// paneJSON is what a pane shows of its account.
func (x AgentAccount) paneJSON() *jsonx.Object { return obj("id", x.ID, "name", x.Name) }
