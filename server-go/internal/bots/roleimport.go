package bots

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/yetone/alma/server-go/internal/fileagents"
	"github.com/yetone/alma/server-go/internal/lazyre"
)

// Role files come in collections on GitHub (a repository of hundreds, a
// folder of one, a single file). Given a link, Alma keeps the role files
// behind it in its own folder, ~/.config/alma/agents/<owner>-<repo>, one
// folder a repository, with a note of what it wrote. The same link again
// brings what changed; a file the person edited since is theirs and stays.

const (
	maxRoleZip   = 64 << 20  // the archive GitHub sends
	maxRoleFile  = 256 << 10 // one role file
	maxRoleBytes = 32 << 20  // all of them
	maxRoleFiles = 800       // fileagents reads 1000 in all

	// roleNote is the note in a collection's folder. Its name starts with a
	// dot, so nothing reads it as a role.
	roleNote = ".alma-import.json"
)

var (
	// gitHubBase is where archives come from (tests use their own).
	gitHubBase = "https://github.com"

	roleOwnerRe = lazyre.New(`^[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?$`)
	roleRepoRe  = lazyre.New(`^[A-Za-z0-9_.-]+$`)
	roleRefRe   = lazyre.New(`^[A-Za-z0-9_][A-Za-z0-9_.+-]*$`)

	roleImportMu sync.Mutex
)

// RoleCollection is a repository whose role files the computer keeps.
type RoleCollection struct {
	From  string `json:"from"`  // "owner/repo"
	Count int    `json:"count"` // its files
}

// RoleImport is what bringing in a link did.
type RoleImport struct {
	From    string `json:"from"`
	Added   int    `json:"added"`
	Updated int    `json:"updated"`
	Removed int    `json:"removed"` // gone from the repository since
	Kept    int    `json:"kept"`    // edited here since, left alone
}

// roleLink is a GitHub link to role files.
type roleLink struct {
	owner, repo string
	ref         string // "HEAD": the repository's own branch
	path        string // "" is the whole repository
}

func (l roleLink) from() string { return l.owner + "/" + l.repo }

// parseRoleLink reads a link to a repository, a folder (/tree/…) or a file
// (/blob/…, or the raw one).
func parseRoleLink(s string) (roleLink, bool) {
	s = strings.TrimSpace(s)
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" && u.Scheme != "http" || u.User != nil {
		return roleLink{}, false
	}
	var seg []string
	for _, p := range strings.Split(u.Path, "/") {
		if p == "" {
			continue
		}
		if p == "." || p == ".." || strings.ContainsAny(p, "\\\x00") {
			return roleLink{}, false
		}
		seg = append(seg, p)
	}
	if len(seg) < 2 {
		return roleLink{}, false
	}
	l := roleLink{owner: seg[0], repo: strings.TrimSuffix(seg[1], ".git"), ref: "HEAD"}
	rest := seg[2:]
	switch strings.ToLower(u.Hostname()) {
	case "github.com", "www.github.com":
		if len(rest) >= 2 && (rest[0] == "tree" || rest[0] == "blob") {
			l.ref, l.path = rest[1], strings.Join(rest[2:], "/")
		}
	case "raw.githubusercontent.com":
		if len(rest) > 3 && rest[0] == "refs" && (rest[1] == "heads" || rest[1] == "tags") {
			rest = rest[2:]
		}
		if len(rest) < 2 {
			return roleLink{}, false
		}
		l.ref, l.path = rest[0], strings.Join(rest[1:], "/")
	default:
		return roleLink{}, false
	}
	if !roleOwnerRe.MatchString(l.owner) || !roleRepoRe.MatchString(l.repo) || strings.Trim(l.repo, ".") == "" ||
		!roleRefRe.MatchString(l.ref) {
		return roleLink{}, false
	}
	return l, true
}

// roleFile is a role file out of an archive.
type roleFile struct {
	from string // its path in the repository
	name string // the role's
	data []byte
}

// readRoleZip is the role files at or under l.path in GitHub's archive of
// the repository, one a name: of two with the same name, the one nearer the
// top.
func readRoleZip(data []byte, l roleLink) ([]roleFile, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, berr(502, "GitHub sent something that isn't an archive: "+err.Error())
	}
	type entry struct {
		rel string
		f   *zip.File
	}
	var all []entry
	for _, f := range zr.File {
		// Everything is in one folder, "<repo>-<commit>/".
		_, rel, ok := strings.Cut(f.Name, "/")
		if !ok || !f.Mode().IsRegular() || !strings.EqualFold(path.Ext(rel), ".md") ||
			f.UncompressedSize64 > maxRoleFile || !cleanRel(rel) {
			continue
		}
		if l.path != "" && rel != l.path && !strings.HasPrefix(rel, l.path+"/") {
			continue
		}
		all = append(all, entry{rel, f})
	}
	sort.SliceStable(all, func(i, j int) bool {
		a, b := strings.Count(all[i].rel, "/"), strings.Count(all[j].rel, "/")
		if a != b {
			return a < b
		}
		return all[i].rel < all[j].rel
	})
	var out []roleFile
	seen, total := map[string]bool{}, 0
	for _, e := range all {
		rc, err := e.f.Open()
		if err != nil {
			continue
		}
		b, err := io.ReadAll(io.LimitReader(rc, maxRoleFile+1))
		rc.Close()
		if err != nil || len(b) > maxRoleFile {
			continue
		}
		name, _, ok := fileagents.Role(string(b))
		if !ok || seen[strings.ToLower(name)] {
			continue
		}
		if total += len(b); total > maxRoleBytes || len(out) == maxRoleFiles {
			return nil, berr(413, "There are too many role files behind this link: link to one of its folders.")
		}
		seen[strings.ToLower(name)] = true
		out = append(out, roleFile{e.rel, name, b})
	}
	if len(out) == 0 {
		return nil, berr(422, "No role files behind this link: a role file is a markdown file that starts with a name and a description.")
	}
	return out, nil
}

// cleanRel says whether rel is a plain path inside the archive, none of it
// hidden.
func cleanRel(rel string) bool {
	if strings.ContainsAny(rel, "\\\x00") {
		return false
	}
	for _, p := range strings.Split(rel, "/") {
		if p == "" || strings.HasPrefix(p, ".") {
			return false
		}
	}
	return true
}

// roleFilePath is where a role file is kept in its collection's folder: its
// own path, with what Windows can't have in a name replaced, and no deeper
// than fileagents looks.
func roleFilePath(rel string) string {
	seg := strings.Split(rel, "/")
	if len(seg) > 3 {
		seg = append(seg[:2:2], strings.Join(seg[2:], "-"))
	}
	for i, p := range seg {
		p = strings.Map(func(r rune) rune {
			if r < 0x20 || strings.ContainsRune(`<>:"|?*`, r) {
				return '-'
			}
			return r
		}, p)
		p = strings.TrimRight(p, " .")
		base, _, _ := strings.Cut(strings.ToUpper(p), ".")
		switch strings.TrimRight(base, "0123456789") {
		case "CON", "PRN", "AUX", "NUL", "COM", "LPT":
			p = "_" + p
		case "":
			if p == "" {
				p = "_"
			}
		}
		seg[i] = p
	}
	return strings.Join(seg, "/")
}

// roleNoteFile is one file in a collection's note.
type roleNoteFile struct {
	Path string `json:"path"` // in the repository
	File string `json:"file"` // in the folder
	Sum  string `json:"sum"`  // of what was written
}

type roleNoteData struct {
	From  string         `json:"from"`
	Files []roleNoteFile `json:"files"`
}

func roleSum(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// roleHome is Alma's own folder of role files.
func roleHome() (string, error) {
	home := roleRoots.Home
	if home == "" {
		h, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		home = h
	}
	return filepath.Join(home, ".config", "alma", "agents"), nil
}

func readRoleNote(root *os.Root) (n roleNoteData, ok bool) {
	b, err := root.ReadFile(roleNote)
	if err != nil || json.Unmarshal(b, &n) != nil || n.From == "" {
		return roleNoteData{}, false
	}
	return n, true
}

func writeRoleNote(root *os.Root, n roleNoteData) error {
	b, err := json.MarshalIndent(n, "", "  ")
	if err != nil {
		return err
	}
	return root.WriteFile(roleNote, append(b, '\n'), 0o644)
}

// roleUntouched says whether the file is still what Alma wrote.
func roleUntouched(root *os.Root, f roleNoteFile) bool {
	b, err := root.ReadFile(filepath.FromSlash(f.File))
	return err == nil && roleSum(b) == f.Sum
}

// removeRoleFile removes a file Alma wrote and the folders it leaves empty.
func removeRoleFile(root *os.Root, file string) {
	if root.Remove(filepath.FromSlash(file)) != nil {
		return
	}
	for d := path.Dir(file); d != "."; d = path.Dir(d) {
		if root.Remove(filepath.FromSlash(d)) != nil {
			return
		}
	}
}

// ListRoleCollections is the repositories whose role files Alma keeps.
func ListRoleCollections() []RoleCollection {
	out := []RoleCollection{}
	home, err := roleHome()
	if err != nil {
		return out
	}
	es, _ := os.ReadDir(home)
	for _, e := range es {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		root, err := os.OpenRoot(filepath.Join(home, e.Name()))
		if err != nil {
			continue
		}
		if n, ok := readRoleNote(root); ok {
			out = append(out, RoleCollection{From: n.From, Count: len(n.Files)})
		}
		root.Close()
	}
	return out
}

// ImportRoles keeps the role files behind a GitHub link. fetch reads a URL
// with the person's network settings.
func ImportRoles(ctx context.Context, link string, fetch func(ctx context.Context, url string) (status int, body []byte, err error)) (*RoleImport, error) {
	l, ok := parseRoleLink(link)
	if !ok {
		return nil, berr(400, "Not a link to a GitHub repository, folder or file.")
	}
	status, body, err := fetch(ctx, gitHubBase+"/"+l.owner+"/"+l.repo+"/archive/"+l.ref+".zip")
	switch {
	case err != nil:
		return nil, berr(502, "GitHub can't be reached: "+err.Error())
	case status == http.StatusNotFound:
		return nil, berr(404, "GitHub has no public repository or branch at this link.")
	case status != http.StatusOK:
		return nil, berr(502, "GitHub answered "+http.StatusText(status)+".")
	case len(body) > maxRoleZip:
		return nil, berr(413, "This repository is too big to bring in.")
	}
	files, err := readRoleZip(body, l)
	if err != nil {
		return nil, err
	}

	roleImportMu.Lock()
	defer roleImportMu.Unlock()
	home, err := roleHome()
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(home, l.owner+"-"+l.repo)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(dir) // no link in the folder leads out of it
	if err != nil {
		return nil, err
	}
	defer root.Close()

	note, _ := readRoleNote(root)
	had := map[string]roleNoteFile{}
	for _, f := range note.Files {
		had[f.Path] = f
	}
	res := &RoleImport{From: l.from()}
	next := roleNoteData{From: l.from()}
	taken := map[string]bool{}
	now := map[string]bool{}
	for _, f := range files {
		at := roleFilePath(f.from)
		if taken[strings.ToLower(at)] {
			continue
		}
		taken[strings.ToLower(at)] = true
		now[f.from] = true
		sum := roleSum(f.data)
		old, known := had[f.from]
		_, statErr := root.Lstat(filepath.FromSlash(at))
		switch there := statErr == nil; {
		case there && !known, there && !roleUntouched(root, old):
			// Someone's own file, or one they changed.
			res.Kept++
			if known {
				next.Files = append(next.Files, old)
			}
			continue
		case there && old.Sum == sum:
			next.Files = append(next.Files, old)
			continue
		case there:
			res.Updated++
		default:
			res.Added++
		}
		if d := path.Dir(at); d != "." {
			if err := root.MkdirAll(filepath.FromSlash(d), 0o755); err != nil {
				return nil, err
			}
		}
		if err := root.WriteFile(filepath.FromSlash(at), f.data, 0o644); err != nil {
			return nil, err
		}
		next.Files = append(next.Files, roleNoteFile{Path: f.from, File: at, Sum: sum})
	}
	for _, f := range note.Files {
		switch {
		case now[f.Path]:
		case l.path != "" && f.Path != l.path && !strings.HasPrefix(f.Path, l.path+"/"):
			next.Files = append(next.Files, f) // outside what was asked for
		case roleUntouched(root, f):
			removeRoleFile(root, f.File)
			res.Removed++
		}
	}
	if err := writeRoleNote(root, next); err != nil {
		return nil, err
	}
	return res, nil
}

// RemoveRoles takes a repository's role files off the computer again. One
// the person edited stays, as their own.
func RemoveRoles(from string) (*RoleImport, error) {
	roleImportMu.Lock()
	defer roleImportMu.Unlock()
	none := berr(404, "No role files from "+from+" here.")
	owner, repo, ok := strings.Cut(from, "/")
	if !ok || !roleOwnerRe.MatchString(owner) || !roleRepoRe.MatchString(repo) {
		return nil, none
	}
	home, err := roleHome()
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(home, owner+"-"+repo)
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, none
	}
	defer root.Close()
	note, ok := readRoleNote(root)
	if !ok || !strings.EqualFold(note.From, from) {
		return nil, none
	}
	res := &RoleImport{From: note.From}
	for _, f := range note.Files {
		if !roleUntouched(root, f) {
			if _, err := root.Lstat(filepath.FromSlash(f.File)); err == nil {
				res.Kept++
			}
			continue
		}
		removeRoleFile(root, f.File)
		res.Removed++
	}
	if err := root.Remove(roleNote); err != nil {
		return nil, err
	}
	root.Close()
	os.Remove(dir) // only when nothing is left in it
	return res, nil
}
