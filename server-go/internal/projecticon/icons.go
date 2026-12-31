package projecticon

import (
	"encoding/base64"
	"path/filepath"
	"slices"
	"sync"
	"time"
)

// keep is KEEP_MS.
const keep = 10 * time.Minute

// keepStill is how long an answer stands while its folder's stamp does
// (stamper): listing a big checkout's files and scaling its pictures again
// every ten minutes found the same logo.
const keepStill = 6 * time.Hour

// stamper is Files that can say cheaply whether a folder is as it was.
type stamper interface {
	// RootStands is whether root is still the checkout cwd is in.
	RootStands(cwd, root string) bool
	// Stamp changes when files are added to the checkout at root or taken
	// from it; "" when it can't tell.
	Stamp(root string) string
}

// PaneSpace is a pane's folder: on this machine (Machine ""), or on
// another of hc's.
type PaneSpace struct {
	Workspace string
	Cwd       string
	Machine   string
}

type rootEntry struct {
	at   time.Time
	once sync.Once
	root string
	ok   bool
}

type iconEntry struct {
	at    time.Time
	stamp string
	once  sync.Once
	icon  *Icon
}

// Icons is HerdrProjectIcons: every workspace's logo, one look per folder,
// kept ten minutes.
type Icons struct {
	// Find is findProjectIcon (nil: Find).
	Find func(root string, files Files) *Icon
	// FilesOn is where a machine's folders are read ("" is this one); nil
	// when that machine can't be read.
	FilesOn func(machine string) Files
	Now     func() time.Time

	mu     sync.Mutex
	byRoot map[string]*iconEntry
	rootOf map[string]*rootEntry
}

func (c *Icons) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

func (c *Icons) root(files Files, machine, cwd string) (string, bool) {
	key := machine + "\x00" + cwd
	c.mu.Lock()
	if c.rootOf == nil {
		c.rootOf = map[string]*rootEntry{}
	}
	e := c.rootOf[key]
	if e != nil && c.now().Sub(e.at) >= keep {
		st, ok := files.(stamper)
		e.once.Do(func() {}) // looked for ten minutes ago: e.root is there to read
		if !ok || c.now().Sub(e.at) >= keepStill || !e.ok || !st.RootStands(cwd, e.root) {
			e = nil
		}
	}
	if e == nil {
		e = &rootEntry{at: c.now()}
		c.rootOf[key] = e
	}
	c.mu.Unlock()
	e.once.Do(func() { e.root, e.ok = safeRoot(files, cwd) })
	return e.root, e.ok
}

func (c *Icons) icon(files Files, machine, root string) *Icon {
	key := machine + "\x00" + root
	c.mu.Lock()
	if c.byRoot == nil {
		c.byRoot = map[string]*iconEntry{}
	}
	e := c.byRoot[key]
	stamp := ""
	if st, ok := files.(stamper); ok && (e == nil || c.now().Sub(e.at) >= keep) {
		stamp = st.Stamp(root)
	}
	if e == nil || (c.now().Sub(e.at) >= keep && (stamp == "" || stamp != e.stamp || c.now().Sub(e.at) >= keepStill)) {
		e = &iconEntry{at: c.now(), stamp: stamp}
		c.byRoot[key] = e
	}
	c.mu.Unlock()
	e.once.Do(func() {
		find := c.Find
		if find == nil {
			find = Find
		}
		e.icon = safeFind(find, root, files)
	})
	return e.icon
}

// ForFolder is forFolder: the logo of the project in dir as a data: URL, ""
// for none. A project may be a part of a bigger checkout (apps/web): its own
// logo first, then the checkout's.
func (c *Icons) ForFolder(files Local, dir string) string {
	dir = filepath.Clean(dir)
	var icon *Icon
	if !tooWide(dir, files.home()) {
		icon = c.icon(files, "", dir)
	}
	if icon == nil {
		root, ok := c.root(files, "", dir)
		if !ok || root == dir {
			return ""
		}
		if real, err := filepath.EvalSymlinks(dir); err == nil && real == root {
			return ""
		}
		if icon = c.icon(files, "", root); icon == nil {
			return ""
		}
	}
	return icon.url()
}

func (i *Icon) url() string {
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(i.PNG)
}

// safeRoot and safeFind are the .catch(() => null)s.
func safeRoot(files Files, cwd string) (root string, ok bool) {
	defer func() {
		if recover() != nil {
			root, ok = "", false
		}
	}()
	return files.Root(cwd)
}

func safeFind(find func(string, Files) *Icon, root string, files Files) (icon *Icon) {
	defer func() {
		if recover() != nil {
			icon = nil
		}
	}()
	return find(root, files)
}

// Entry is one workspace's logo.
type Entry struct {
	Workspace string
	URL       string
}

// ForPanes is forPanes: each workspace's logo as a data: URL, in the order
// the workspaces first appear. A workspace's folder is the checkout most of
// its panes are in.
func (c *Icons) ForPanes(panes []PaneSpace) []Entry {
	type count struct {
		n       int
		machine string
		files   Files
		root    string
		order   int
	}
	filesOn := c.FilesOn
	if filesOn == nil {
		filesOn = func(m string) Files {
			if m != "" {
				return nil
			}
			return Local{}
		}
	}
	filesBy := map[string]Files{}
	for _, p := range panes {
		if _, ok := filesBy[p.Machine]; !ok {
			filesBy[p.Machine] = filesOn(p.Machine)
		}
	}
	roots := make([]struct {
		root string
		ok   bool
	}, len(panes))
	var wg sync.WaitGroup
	for i, p := range panes {
		files := filesBy[p.Machine]
		if files == nil {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			roots[i].root, roots[i].ok = c.root(files, p.Machine, p.Cwd)
		}()
	}
	wg.Wait()
	var order []string
	counts := map[string]map[string]*count{}
	for i, p := range panes {
		if !roots[i].ok {
			continue
		}
		m := counts[p.Workspace]
		if m == nil {
			m = map[string]*count{}
			counts[p.Workspace] = m
			order = append(order, p.Workspace)
		}
		key := p.Machine + "\x00" + roots[i].root
		if m[key] == nil {
			m[key] = &count{machine: p.Machine, files: filesBy[p.Machine], root: roots[i].root, order: len(m)}
		}
		m[key].n++
	}
	urls := make([]string, len(order))
	for i, ws := range order {
		all := make([]*count, 0, len(counts[ws]))
		for _, v := range counts[ws] {
			all = append(all, v)
		}
		slices.SortFunc(all, func(a, b *count) int {
			if a.n != b.n {
				return b.n - a.n
			}
			if d := jsLen(a.root) - jsLen(b.root); d != 0 {
				return d
			}
			return a.order - b.order
		})
		top := all[0]
		wg.Add(1)
		go func() {
			defer wg.Done()
			if icon := c.icon(top.files, top.machine, top.root); icon != nil {
				urls[i] = icon.url()
			}
		}()
	}
	wg.Wait()
	out := []Entry{}
	for i, ws := range order {
		if urls[i] != "" {
			out = append(out, Entry{ws, urls[i]})
		}
	}
	return out
}
