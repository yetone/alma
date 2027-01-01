package snapshots

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

func waitEvict(t *testing.T, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for idle snapshot cache eviction")
	}
}

func TestIdleEvictDropsMemoryAndReloadsMtimes(t *testing.T) {
	root := t.TempDir()
	write(t, root, "a.txt", "hello")
	write(t, root, "b.txt", "world")

	s := Get(root)
	evicted := make(chan struct{}, 4)
	s.idleAfter = 25 * time.Millisecond
	s.onEvict = func() { evicted <- struct{}{} }
	t.Cleanup(func() {
		s.op.Lock()
		s.disarmIdle()
		s.op.Unlock()
	})

	snap1, err := s.Create("first")
	if err != nil {
		t.Fatal(err)
	}
	if snap1.Added != 2 {
		t.Fatalf("first: %+v", snap1)
	}

	waitEvict(t, evicted)

	s.op.Lock()
	if s.current != nil || s.mtime != nil || s.configGlobs != nil || !s.cacheEvicted {
		s.op.Unlock()
		t.Fatalf("cache not cleared after idle: current=%v mtime=%v globs=%v evicted=%v",
			s.current != nil, len(s.mtime), len(s.configGlobs), s.cacheEvicted)
	}
	s.op.Unlock()

	// Prove scan-cache.json is restored on reload (zero re-hashing for matching mtimes):
	// rewrite a.txt with the exact same mtime, while updating b.txt with a new mtime.
	aPath := filepath.Join(root, "a.txt")
	aInfo, err := os.Stat(aPath)
	if err != nil {
		t.Fatal(err)
	}
	write(t, root, "a.txt", "HELLO")
	if err := os.Chtimes(aPath, aInfo.ModTime(), aInfo.ModTime()); err != nil {
		t.Fatal(err)
	}
	write(t, root, "b.txt", "WORLD!")
	future := time.Now().Add(time.Hour)
	if err := os.Chtimes(filepath.Join(root, "b.txt"), future, future); err != nil {
		t.Fatal(err)
	}

	snap2, err := s.Create("second")
	if err != nil {
		t.Fatal(err)
	}
	if snap2.Added != 0 || snap2.Modified != 1 || snap2.Deleted != 0 || snap2.ParentID != snap1.ID {
		t.Fatalf("second after idle reload: %+v (want modified=1 only, reusing a.txt mtime)", snap2)
	}
	waitEvict(t, evicted)
}

func TestIdleEvictExternalIndexWriteDropsMtimes(t *testing.T) {
	root := t.TempDir()
	write(t, root, "a.txt", "alpha")

	s := Get(root)
	evicted := make(chan struct{}, 4)
	s.idleAfter = 25 * time.Millisecond
	s.onEvict = func() { evicted <- struct{}{} }
	t.Cleanup(func() {
		s.op.Lock()
		s.disarmIdle()
		s.op.Unlock()
	})

	if _, err := s.Create("first"); err != nil {
		t.Fatal(err)
	}
	waitEvict(t, evicted)

	// Simulate another process (e.g. Node rollback) rewriting index.json while idle.
	b, err := os.ReadFile(s.indexPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.indexPath, append(b, ' '), 0o644); err != nil {
		t.Fatal(err)
	}

	// Rewrite a.txt keeping its original mtime: because index.json changed externally,
	// scan-cache.json must NOT be trusted and a.txt must be re-hashed.
	aPath := filepath.Join(root, "a.txt")
	aInfo, err := os.Stat(aPath)
	if err != nil {
		t.Fatal(err)
	}
	write(t, root, "a.txt", "ALPHA")
	if err := os.Chtimes(aPath, aInfo.ModTime(), aInfo.ModTime()); err != nil {
		t.Fatal(err)
	}

	snap2, err := s.Create("after external index write")
	if err != nil {
		t.Fatal(err)
	}
	if snap2.Modified != 1 {
		t.Fatalf("expected external index.json write to invalidate mtime cache and re-hash a.txt, got %+v", snap2)
	}
	waitEvict(t, evicted)
}

func TestIdleEvictReArmsWhileOpBusyAndPruneKeepsObjects(t *testing.T) {
	root := t.TempDir()
	write(t, root, "a.txt", "keep-me")

	s := Get(root)
	evicted := make(chan struct{}, 4)
	s.idleAfter = 30 * time.Millisecond
	s.onEvict = func() { evicted <- struct{}{} }
	t.Cleanup(func() {
		s.op.Lock()
		s.disarmIdle()
		s.op.Unlock()
	})

	if _, err := s.Create("first"); err != nil {
		t.Fatal(err)
	}
	// Hold s.op across the first idle deadline (as background Prune does).
	s.op.Lock()
	time.Sleep(60 * time.Millisecond)
	select {
	case <-evicted:
		s.op.Unlock()
		t.Fatal("evicted while s.op was held")
	default:
	}
	s.op.Unlock()

	// Once s.op is free, the re-armed timer completes the eviction.
	waitEvict(t, evicted)

	// Prune while s.current == nil still protects every object referenced by index.json.
	if _, _, err := s.Prune(time.Now().Add(48 * time.Hour)); err != nil {
		t.Fatal(err)
	}
	idx, _ := jsonx.AsObject(readJSON(t, s.indexPath))
	hash, _ := idx.Val("a.txt").(string)
	if _, err := os.Stat(s.objectPath(hash)); err != nil {
		t.Fatalf("live object removed by Prune after idle eviction: %v", err)
	}
}

func TestIdleEvictThenRollbackAndWorkspaceTrash(t *testing.T) {
	root := filepath.Join(t.TempDir(), "ws")
	write(t, root, "a.txt", "v1")

	s := Get(root)
	evicted := make(chan struct{}, 4)
	s.idleAfter = 25 * time.Millisecond
	s.onEvict = func() { evicted <- struct{}{} }
	t.Cleanup(func() {
		s.op.Lock()
		s.disarmIdle()
		s.op.Unlock()
	})

	snap1, err := s.Create("v1")
	if err != nil {
		t.Fatal(err)
	}
	waitEvict(t, evicted)

	write(t, root, "a.txt", "v2")
	res, err := s.Rollback(snap1.ID)
	if err != nil || res.Val("success") != true {
		t.Fatalf("rollback after idle eviction failed: %v %v", res, err)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "a.txt")); string(b) != "v1" {
		t.Fatalf("a.txt after rollback = %q, want v1", b)
	}
	// Rollback removed stale scan-cache.json.
	if _, err := os.Stat(filepath.Join(s.dir, mtimesFile)); !os.IsNotExist(err) {
		t.Fatalf("scan-cache.json should be removed on rollback, err=%v", err)
	}
	waitEvict(t, evicted)

	// Trashing and recreating the workspace while idle-evicted starts cleanly from scratch.
	if err := os.RemoveAll(root); err != nil {
		t.Fatal(err)
	}
	write(t, root, "fresh.txt", "new")
	snap2, err := s.Create("fresh")
	if err != nil {
		t.Fatal(err)
	}
	if snap2.Added != 1 || snap2.Deleted != 0 || snap2.ParentID != nil {
		t.Fatalf("fresh snapshot after trash: %+v", snap2)
	}
	waitEvict(t, evicted)
}

func TestIdleEvictReleasesLargeIndexHeap(t *testing.T) {
	const nFiles = 100_000
	root := t.TempDir()
	s := Get(root)
	evicted := make(chan struct{}, 2)
	s.idleAfter = 20 * time.Millisecond
	s.onEvict = func() { evicted <- struct{}{} }
	t.Cleanup(func() {
		s.op.Lock()
		s.disarmIdle()
		s.op.Unlock()
	})

	idx := jsonx.NewObject()
	mtimes := make(map[string]int64, nFiles)
	for i := range nFiles {
		rel := fmt.Sprintf("packages/service-%02d/src/components/module_%05d.tsx", i%20, i)
		idx.Set(rel, fmt.Sprintf("%064x", i))
		mtimes[rel] = int64(1_700_000_000_000 + i)
	}

	s.op.Lock()
	s.initialized = true
	s.current = idx
	s.mtime = mtimes
	idx = nil
	mtimes = nil
	runtime.GC()
	runtime.GC()
	var warm runtime.MemStats
	runtime.ReadMemStats(&warm)
	s.armIdle()
	s.op.Unlock()

	waitEvict(t, evicted)

	runtime.GC()
	runtime.GC()
	var after runtime.MemStats
	runtime.ReadMemStats(&after)

	var freed uint64
	if warm.HeapAlloc > after.HeapAlloc {
		freed = warm.HeapAlloc - after.HeapAlloc
	}
	t.Logf("snapshots idle evict (%d files): warm=%.1f MiB, after=%.1f MiB, freed=%.1f MiB",
		nFiles, float64(warm.HeapAlloc)/(1<<20), float64(after.HeapAlloc)/(1<<20), float64(freed)/(1<<20))
	if freed < 15<<20 {
		t.Fatalf("expected >= 15 MiB freed for %d-file index+mtime cache, got %.1f MiB", nFiles, float64(freed)/(1<<20))
	}
}
