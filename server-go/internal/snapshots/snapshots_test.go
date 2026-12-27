package snapshots

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

func ignores(pattern, path string) bool {
	src, ok := compileIgnoreGlob(pattern)
	return ok && regexp.MustCompile(src).MatchString(path)
}

// snapshotIgnore.test.ts's cases.
func TestCompileIgnoreGlob(t *testing.T) {
	cases := []struct {
		pattern, path string
		want          bool
	}{
		{"*.log", "debug.log", true}, {"*.log", "logs/app/debug.log", true}, {"*.log", "debug.log.txt", false},
		{"secret", "a/secret", true}, {"secret", "a/secret/key.pem", true}, {"secret", "a/secrets", false},
		{"data/", "src/data", true},
		{"data/raw", "data/raw", true}, {"data/raw", "data/raw/x.csv", true}, {"data/raw", "src/data/raw", false},
		{"/models", "models/a.bin", true}, {"/models", "src/models", false},
		{"datasets/**", "datasets", true}, {"datasets/**", "datasets/a/b.parquet", true}, {"datasets/**", "src/datasets", false},
		{"**/fixtures", "fixtures", true}, {"**/fixtures", "a/b/fixtures/x.json", true},
		{"a/**/b", "a/b", true}, {"a/**/b", "a/x/y/b", true}, {"a/*/b", "a/x/b", true}, {"a/*/b", "a/x/y/b", false},
		{"file?.txt", "file1.txt", true}, {"*.[ch]", "src/main.c", true}, {"*.[ch]", "src/main.go", false},
		{"a.b", "aXb", false}, {"[!a]x", "bx", true}, {"[!a]x", "ax", false},
	}
	for _, c := range cases {
		if got := ignores(c.pattern, c.path); got != c.want {
			t.Errorf("%q on %q = %v, want %v", c.pattern, c.path, got, c.want)
		}
	}
	for _, p := range []any{"", "   ", "# note", "!keep.log", "/", float64(42)} {
		if _, ok := compileIgnoreGlob(p); ok {
			t.Errorf("%v compiled", p)
		}
	}
	if g := CompileIgnoreGlobs("*.log"); len(g) != 0 {
		t.Errorf("string patterns: %d", len(g))
	}
	if g := CompileIgnoreGlobs([]any{"*.log", float64(7), "", "tmp"}); len(g) != 2 {
		t.Errorf("mixed patterns: %d", len(g))
	}
	if g := CompileIgnoreGlobs([]any{"*.log", "[z-a]"}); g != nil {
		t.Errorf("an uncompilable glob kept %d", len(g))
	}
}

func write(t *testing.T, root, rel, body string) {
	t.Helper()
	p := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readJSON(t *testing.T, p string) any {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	v, err := jsonx.Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestCreate(t *testing.T) {
	root := t.TempDir()
	write(t, root, "a.txt", "hello")
	write(t, root, "src/main.go", "package x")
	write(t, root, "layout.tsx", "ignored by /out/")
	write(t, root, "node_modules/x/y.js", "ignored")
	write(t, root, "app.log", "ignored by config")
	write(t, root, ".gitignore", "foo")
	s := Get(root)
	if Get(root) != s {
		t.Fatal("Get made two services for one root")
	}
	one, err := s.Create("first")
	if err != nil {
		t.Fatal(err)
	}
	if one.Added != 2 || one.ParentID != nil {
		t.Fatalf("first: %+v", one)
	}
	if b, _ := os.ReadFile(filepath.Join(root, ".gitignore")); string(b) != "foo" {
		t.Errorf(".gitignore %q (non-git dir must stay untouched)", b)
	}
	cfg, _ := os.ReadFile(filepath.Join(root, ".alma-snapshots/config.json"))
	if want := "{\n  \"version\": 1,\n  \"ignorePatterns\": [\n    \"node_modules/**\",\n    \".git/**\",\n    \"dist/**\",\n    \"build/**\",\n    \".next/**\",\n    \"*.log\"\n  ]\n}"; string(cfg) != want {
		t.Errorf("config.json %q", cfg)
	}
	write(t, root, "a.txt", "changed")
	write(t, root, "b.txt", "new")
	os.Remove(filepath.Join(root, "src/main.go"))
	two, err := s.Create("second")
	if err != nil {
		t.Fatal(err)
	}
	if two.Added != 1 || two.Modified != 1 || two.Deleted != 1 || two.ParentID != one.ID {
		t.Fatalf("second: %+v (first %s)", two, one.ID)
	}
	snap, _ := jsonx.AsObject(readJSON(t, filepath.Join(root, ".alma-snapshots/snapshots", two.ID+".json")))
	if got := snap.Keys(); len(got) != 6 || got[0] != "id" || got[5] != "index" {
		t.Errorf("snapshot keys %v", got)
	}
	idx, _ := jsonx.AsObject(snap.Val("index"))
	if idx.Len() != 2 {
		t.Errorf("index %s", jsonx.MarshalString(idx))
	}
	hash, _ := idx.Val("a.txt").(string)
	gz, err := os.ReadFile(filepath.Join(root, ".alma-snapshots/objects", hash[:2], hash[2:]))
	if err != nil {
		t.Fatal(err)
	}
	zr, err := gzip.NewReader(bytes.NewReader(gz))
	if err != nil {
		t.Fatal(err)
	}
	if body, _ := io.ReadAll(zr); string(body) != "changed" {
		t.Errorf("a.txt object %q", body)
	}
	hist, _ := readJSON(t, filepath.Join(root, ".alma-snapshots/history.json")).([]any)
	if len(hist) != 2 {
		t.Fatalf("history %d", len(hist))
	}
	if m, _ := jsonx.AsObject(hist[1]); m.Has("index") || m.Val("id") != two.ID {
		t.Errorf("history[1] %s", jsonx.MarshalString(m))
	}
}

func TestCreateTooLargeAndShared(t *testing.T) {
	root := t.TempDir()
	for _, n := range []string{"a", "b", "c"} {
		write(t, root, n, n)
	}
	defer func(n int) { MaxSnapshotFiles = n }(MaxSnapshotFiles)
	MaxSnapshotFiles = 2
	s := Get(root)
	if _, err := s.Create("x"); err == nil {
		t.Fatal("a too-large workspace was snapshotted")
	}
	MaxSnapshotFiles = 100
	if _, err := s.Create("x"); err == nil {
		t.Fatal("the too-large backoff did not hold")
	}
	s.tooLargeAt = s.tooLargeAt.Add(-tooLargeRetry)
	var wg sync.WaitGroup
	ids := make([]string, 4)
	for i := range ids {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if snap, err := s.Create("y"); err == nil {
				ids[i] = snap.ID
			}
		}(i)
	}
	wg.Wait()
	for _, id := range ids {
		if id == "" {
			t.Fatalf("a concurrent create failed: %v", ids)
		}
	}
}

// TestCreateAfterWorkspaceTrashed: a deleted thread's workspace goes to the
// trash and a new thread of the same title gets the same path; the Service
// Get keeps for that root snapshots it again from scratch.
func TestCreateAfterWorkspaceTrashed(t *testing.T) {
	root := filepath.Join(t.TempDir(), "ok-8")
	write(t, root, "a.txt", "hello")
	s := Get(root)
	if _, err := s.Create("first"); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(root); err != nil {
		t.Fatal(err)
	}
	write(t, root, "b.txt", "new")
	snap, err := s.Create("again")
	if err != nil {
		t.Fatal(err)
	}
	if snap.Added != 1 || snap.Deleted != 0 || snap.ParentID != nil {
		t.Fatalf("after the trash: %+v", snap)
	}
	if _, err := os.Stat(filepath.Join(root, ".alma-snapshots/snapshots", snap.ID+".json")); err != nil {
		t.Fatal(err)
	}
}

// A restart (a new Service for the root) reuses the hashes of files that
// did not change instead of reading the whole workspace again; a changed
// file is still hashed, and an index.json someone else wrote since drops
// the cache.
func TestMtimeCacheAcrossRestarts(t *testing.T) {
	root := t.TempDir()
	write(t, root, "a.txt", "a")
	write(t, root, "b.txt", "b")
	write(t, root, "gone.txt", "x")
	if _, err := Get(root).Create("first"); err != nil {
		t.Fatal(err)
	}
	os.Remove(filepath.Join(root, "gone.txt"))
	if _, err := Get(root).Create("second"); err != nil {
		t.Fatal(err)
	}
	restart := func() *Service {
		regMu.Lock()
		delete(registry, root)
		regMu.Unlock()
		return Get(root)
	}
	s := restart()
	if err := s.initialize(); err != nil {
		t.Fatal(err)
	}
	if len(s.mtime) != 2 || s.mtime["gone.txt"] != 0 {
		t.Fatalf("cache after a restart: %v", s.mtime)
	}
	// A file whose content changes keeps its mtime only if the clock did
	// not move; set it apart so the cache cannot vouch for it.
	write(t, root, "b.txt", "B")
	future := time.Now().Add(time.Hour)
	os.Chtimes(filepath.Join(root, "b.txt"), future, future)
	snap, err := s.Create("third")
	if err != nil {
		t.Fatal(err)
	}
	if snap.Modified != 1 || snap.Added != 0 {
		t.Fatalf("third: %+v", snap)
	}
	// Someone else rewrites index.json (Node's rollback): the cache no
	// longer matches it.
	b, _ := os.ReadFile(filepath.Join(root, ".alma-snapshots/index.json"))
	os.WriteFile(filepath.Join(root, ".alma-snapshots/index.json"), append(b, ' '), 0o644)
	s = restart()
	if err := s.initialize(); err != nil {
		t.Fatal(err)
	}
	if len(s.mtime) != 0 {
		t.Fatalf("cache for an index written elsewhere: %v", s.mtime)
	}
}

// Start registers the scan before it returns: Await waits for it, and a
// root never snapshotted does not wait at all.
func TestStartAndAwait(t *testing.T) {
	root := t.TempDir()
	write(t, root, "a.txt", "a")
	if err := Await(context.Background(), filepath.Join(root, "never")); err != nil {
		t.Fatal(err)
	}
	s := Get(root)
	s.op.Lock() // hold the scan
	got := make(chan *Snapshot, 1)
	stamped := false
	s.Start("bg", func(snap *Snapshot, err error) {
		if err != nil {
			t.Error(err)
		}
		time.Sleep(50 * time.Millisecond) // the turn's id stamp
		stamped = true
		got <- snap
	})
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := Await(ctx, root); err == nil {
		t.Fatal("Await returned while the snapshot was held")
	}
	s.op.Unlock()
	if err := Await(context.Background(), root); err != nil {
		t.Fatal(err)
	}
	if !stamped {
		t.Fatal("Await returned before Start's done")
	}
	select {
	case snap := <-got:
		if snap == nil || snap.Added != 1 {
			t.Fatalf("background snapshot: %+v", snap)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("done never called")
	}
}

func TestCreateContextCanceled(t *testing.T) {
	root := t.TempDir()
	write(t, root, "a.txt", "hello")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Get(root).CreateContext(ctx, "canceled"); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if err := Await(context.Background(), root); err != nil {
		t.Fatal(err)
	}
}
