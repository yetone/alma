package turns

// Glob (glob.ts, local workspace): fast-glob with {dot, onlyFiles:false,
// followSymbolicLinks:false, unique, suppressErrors}, then an lstat per match.
// Patterns are matched with picomatch's rules for the common syntax -- *, ?,
// **, [classes] and {a,b} braces. Extglobs, negation, escapes, POSIX classes,
// brace ranges, a trailing slash and any path that leaves the cwd go to Node.

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/yetone/alma/server-go/ai/jsjson"
)

type globSeg struct {
	globstar bool
	re       *regexp.Regexp
	lit      string // a static segment
	static   bool
}

type globPattern struct {
	base string // the leading static segments ("" = cwd)
	segs []globSeg
}

func (w *nativeWorkspace) glob(ctx context.Context, in *jsjson.Object) (any, error) {
	pattern, ok := stringField(in, "pattern")
	if !ok || pattern == "" {
		return nil, errNativeFallback
	}
	target := "."
	if v, present := in.Get("path"); present && v != nil && !jsjson.IsUndefined(v) {
		if target, ok = v.(string); !ok {
			return nil, errNativeFallback
		}
	}
	limit, has, ok := intField(in, "limit")
	if !ok || (has && (limit <= 0 || limit > 2000)) {
		return nil, errNativeFallback
	}
	if !has {
		limit = 200
	}
	includeStats, ok := boolField(in, "includeStats", true)
	if !ok {
		return nil, errNativeFallback
	}
	if _, iso := isBotIsolatedRoot(w.root); iso && globPatternEscapes(pattern) {
		return nil, &nativeToolError{Msg: "Access denied: this bot is isolated to its own workspace folder (" + w.root + ")"}
	}
	pats, ok := compileGlob(pattern)
	if !ok {
		return nil, errNativeFallback
	}
	cwd, err := w.resolve(target)
	if err != nil {
		return nil, err
	}

	seen := map[string]bool{}
	var found []string
	add := func(rel string) bool {
		if !seen[rel] {
			seen[rel] = true
			found = append(found, rel)
		}
		return len(found) >= limit
	}
	for _, p := range pats {
		if len(found) >= limit {
			break
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if len(p.segs) == 0 {
			// A static pattern: the entry itself, if it exists.
			if _, err := os.Lstat(filepath.Join(cwd, filepath.FromSlash(p.base))); err == nil {
				add(p.base)
			}
			continue
		}
		if done, err := globWalk(ctx, cwd, p, add); err != nil {
			return nil, err
		} else if done {
			break
		}
	}

	matches := make([]any, 0, len(found))
	for _, rel := range found {
		abs := filepath.Join(cwd, filepath.FromSlash(rel))
		if err := checkBotPathAllowed(w.root, w.botConfigDir, abs); err != nil {
			continue
		}
		st, err := os.Lstat(abs)
		if err != nil {
			return nil, errNativeFallback
		}
		typ := "other"
		switch {
		case st.IsDir():
			typ = "directory"
		case st.Mode().IsRegular():
			typ = "file"
		case st.Mode()&os.ModeSymlink != 0:
			typ = "symlink"
		}
		// Windows: Go reports a junction or other reparse point as irregular,
		// where Node's lstat may call it a symlink.
		if nativeWindows && typ == "other" {
			return nil, errNativeFallback
		}
		m := jsjson.Obj("path", w.rel(abs), "type", typ)
		if includeStats {
			if !st.IsDir() {
				m.Set("size", float64(st.Size()))
			}
			m.Set("modifiedAt", jsISOTime(st.ModTime()))
		}
		matches = append(matches, m)
	}
	return jsjson.Obj("cwd", w.rel(cwd), "pattern", pattern, "matches", matches), nil
}

// jsISOTime is Date.prototype.toISOString of a file time (ms precision, UTC).
func jsISOTime(t time.Time) string {
	ms := t.UnixMilli()
	return time.UnixMilli(ms).UTC().Format("2006-01-02T15:04:05.000Z")
}

// globWalk reads the tree breadth-first from the pattern's base (the base
// itself may be a symlink, as fs.readdir follows it; nothing below is
// followed) and reports every entry whose path matches.
func globWalk(ctx context.Context, cwd string, p globPattern, add func(string) bool) (bool, error) {
	type dir struct {
		rel  string   // relative to cwd, slash-separated ("" = cwd)
		segs []string // path segments below the base
	}
	queue := []dir{{rel: p.base}}
	for len(queue) > 0 {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		d := queue[0]
		queue = queue[1:]
		entries, err := globReadDir(filepath.Join(cwd, filepath.FromSlash(d.rel)))
		if err != nil {
			continue // suppressErrors
		}
		for _, e := range entries {
			rel := e.Name()
			if d.rel != "" {
				rel = d.rel + "/" + e.Name()
			}
			segs := append(append([]string(nil), d.segs...), e.Name())
			if globMatch(p.segs, segs, false) && add(rel) {
				return true, nil
			}
			if e.IsDir() && globMatch(p.segs, segs, true) {
				queue = append(queue, dir{rel: rel, segs: segs})
			}
		}
	}
	return false, nil
}

// globReadDir lists a directory. On Windows it keeps the file system's order
// (NTFS: case-insensitive), as fs.readdir does, rather than Go's byte order.
func globReadDir(dir string) ([]os.DirEntry, error) {
	if !nativeWindows {
		return os.ReadDir(dir)
	}
	f, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return f.ReadDir(-1)
}

// globMatch: the path matches the segments (prefix: some path below it could).
func globMatch(ps []globSeg, xs []string, prefix bool) bool {
	if len(xs) == 0 {
		if prefix {
			return true
		}
		for _, p := range ps {
			if !p.globstar {
				return false
			}
		}
		return true
	}
	if len(ps) == 0 {
		return false
	}
	if ps[0].globstar {
		return globMatch(ps[1:], xs, prefix) || globMatch(ps, xs[1:], prefix)
	}
	if ps[0].static {
		if ps[0].lit != xs[0] {
			return false
		}
	} else if !ps[0].re.MatchString(xs[0]) {
		return false
	}
	return globMatch(ps[1:], xs[1:], prefix)
}

// compileGlob expands braces and splits each pattern into a static base and
// its matching segments; ok=false sends the call to Node.
func compileGlob(pattern string) ([]globPattern, bool) {
	if strings.ContainsAny(pattern, "\\()|") || strings.HasPrefix(pattern, "!") {
		return nil, false
	}
	// Windows: C:/x/* is an absolute pattern to fast-glob.
	if nativeWindows && strings.Contains(pattern, ":") {
		return nil, false
	}
	expanded, ok := expandBraces(pattern, 0)
	if !ok {
		return nil, false
	}
	var out []globPattern
	for _, p := range expanded {
		for strings.HasPrefix(p, "./") {
			p = p[2:]
		}
		if p == "" || strings.HasPrefix(p, "/") || strings.HasSuffix(p, "/") {
			return nil, false
		}
		var gp globPattern
		var base []string
		dynamic := false
		for _, s := range strings.Split(p, "/") {
			if s == "" || s == "." || s == ".." {
				return nil, false
			}
			if s == "**" {
				dynamic = true
				gp.segs = append(gp.segs, globSeg{globstar: true})
				continue
			}
			if !strings.ContainsAny(s, "*?[]{}") {
				if !dynamic {
					base = append(base, s)
				} else {
					gp.segs = append(gp.segs, globSeg{static: true, lit: s})
				}
				continue
			}
			re, ok := globSegRegexp(s)
			if !ok {
				return nil, false
			}
			dynamic = true
			gp.segs = append(gp.segs, globSeg{re: re})
		}
		// The base dir is read; the matcher sees the paths below it.
		gp.base = strings.Join(base, "/")
		out = append(out, gp)
	}
	return out, true
}

// globSegRegexp: one path segment of picomatch syntax as an anchored regexp.
func globSegRegexp(s string) (*regexp.Regexp, bool) {
	var b strings.Builder
	b.WriteString("^")
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch c {
		case '*':
			b.WriteString("[^/]*")
		case '?':
			b.WriteString("[^/]")
		case '[':
			j := i + 1
			neg := false
			if j < len(s) && (s[j] == '!' || s[j] == '^') {
				neg = true
				j++
			}
			start := j
			for j < len(s) && s[j] != ']' {
				j++
			}
			if j >= len(s) || j == start {
				return nil, false
			}
			body := s[start:j]
			if strings.Contains(body, "[") {
				return nil, false
			}
			b.WriteString("[")
			if neg {
				b.WriteString("^/")
			}
			for k := 0; k < len(body); k++ {
				if body[k] == '-' && k > 0 && k < len(body)-1 {
					b.WriteByte('-')
					continue
				}
				b.WriteString(regexp.QuoteMeta(body[k : k+1]))
			}
			b.WriteString("]")
			i = j
		case ']', '^', '$':
			return nil, false
		default:
			b.WriteString(regexp.QuoteMeta(string(c)))
		}
	}
	b.WriteString("$")
	re, err := regexp.Compile(b.String())
	return re, err == nil
}

// expandBraces: {a,b} alternatives (nested too); a brace with no top-level
// comma stays literal, as in picomatch. Ranges ({1..3}) go to Node.
func expandBraces(p string, depth int) ([]string, bool) {
	if depth > 8 {
		return nil, false
	}
	for i := 0; i < len(p); i++ {
		if p[i] != '{' {
			continue
		}
		level, j := 0, i
		var commas []int
		for ; j < len(p); j++ {
			switch p[j] {
			case '{':
				level++
			case '}':
				level--
			case ',':
				if level == 1 {
					commas = append(commas, j)
				}
			}
			if level == 0 {
				break
			}
		}
		if j >= len(p) {
			return nil, false // unbalanced
		}
		inner := p[i+1 : j]
		if strings.Contains(inner, "..") {
			return nil, false
		}
		if len(commas) == 0 {
			if strings.ContainsAny(inner, "{}") {
				return nil, false
			}
			continue // literal
		}
		var alts []string
		prev := i + 1
		for _, c := range commas {
			alts = append(alts, p[prev:c])
			prev = c + 1
		}
		alts = append(alts, p[prev:j])
		var out []string
		for _, a := range alts {
			sub, ok := expandBraces(p[:i]+a+p[j+1:], depth+1)
			if !ok {
				return nil, false
			}
			out = append(out, sub...)
			if len(out) > 256 {
				return nil, false
			}
		}
		return out, true
	}
	if strings.Contains(p, "}") && !strings.Contains(p, "{") {
		return nil, false
	}
	return []string{p}, true
}
