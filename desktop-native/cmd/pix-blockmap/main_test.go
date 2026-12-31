package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/yetone/alma/desktop-native/internal/nupdate"
)

func TestGenerateBlockmapRoundTrip(t *testing.T) {
	dir := t.TempDir()
	zipPath := filepath.Join(dir, "pix-test.zip")
	outPath := zipPath + ".blockmap"
	payload := bytes.Repeat([]byte("pix-differential-ota-test-payload-"), 12000)
	if err := os.WriteFile(zipPath, payload, 0o644); err != nil {
		t.Fatal(err)
	}

	writtenBytes, blocks, totalSize, err := generateBlockmap(zipPath, outPath)
	if err != nil {
		t.Fatalf("generateBlockmap failed: %v", err)
	}
	if writtenBytes <= 0 || blocks <= 0 || totalSize != int64(len(payload)) {
		t.Fatalf("unexpected stats: written=%d blocks=%d total=%d want=%d", writtenBytes, blocks, totalSize, len(payload))
	}

	info, err := os.Stat(outPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o644 {
		t.Fatalf("expected mode 0644, got %o", info.Mode().Perm())
	}

	raw, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := nupdate.ParseBlockmap(raw)
	if err != nil {
		t.Fatalf("ParseBlockmap failed: %v", err)
	}
	if parsed.Version != "2" {
		t.Fatalf("expected version 2, got %q", parsed.Version)
	}
	if parsed.Chunker != nupdate.BlockmapChunker {
		t.Fatalf("expected chunker %q, got %q", nupdate.BlockmapChunker, parsed.Chunker)
	}
	var covered int64
	for _, sz := range parsed.Files[0].Sizes {
		covered += sz
	}
	if covered != int64(len(payload)) {
		t.Fatalf("expected covered=%d, got %d", len(payload), covered)
	}
}
