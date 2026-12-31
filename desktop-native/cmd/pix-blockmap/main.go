package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/yetone/alma/desktop-native/internal/nupdate"
)

func generateBlockmap(zipPath, outPath string) (writtenBytes int, blocks int, totalSize int64, err error) {
	bm, err := nupdate.MakeBlockmapFile(zipPath)
	if err != nil {
		return 0, 0, 0, err
	}
	data, err := bm.Marshal()
	if err != nil {
		return 0, 0, 0, err
	}
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return 0, 0, 0, err
	}
	tmp := outPath + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return 0, 0, 0, err
	}
	if err := os.Chmod(tmp, 0o644); err != nil {
		_ = os.Remove(tmp)
		return 0, 0, 0, err
	}
	if err := os.Rename(tmp, outPath); err != nil {
		_ = os.Remove(tmp)
		return 0, 0, 0, err
	}
	if len(bm.Files) > 0 {
		blocks = len(bm.Files[0].Sizes)
		for _, sz := range bm.Files[0].Sizes {
			totalSize += sz
		}
	}
	return len(data), blocks, totalSize, nil
}

func main() {
	if len(os.Args) < 2 || len(os.Args) > 3 {
		fmt.Fprintf(os.Stderr, "usage: %s <zip-path> [output-blockmap-path]\n", os.Args[0])
		os.Exit(2)
	}
	zipPath := os.Args[1]
	outPath := zipPath + ".blockmap"
	if len(os.Args) == 3 {
		outPath = os.Args[2]
	}
	writtenBytes, blocks, totalSize, err := generateBlockmap(zipPath, outPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "pix-blockmap: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("Wrote %s (%d bytes, %d blocks, covers %d bytes)\n", outPath, writtenBytes, blocks, totalSize)
}
