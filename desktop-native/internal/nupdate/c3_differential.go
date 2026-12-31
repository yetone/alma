package nupdate

import (
	"bufio"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Differential downloads, as electron-updater does them for the Electron
// app (auto-updater.ts, update-differential-base.ts):
//
//   - the packager writes <zip>.blockmap next to every update zip: the
//     zip cut into content-defined blocks, each with its size and digest,
//     in electron-builder's blockmap layout (gzipped JSON, version "2");
//   - the updater keeps the last zip it installed (or, 60s after start,
//     the running version's zip — the pre-warm) as the base in its cache
//     dir, cuts it with the same chunker, and downloads only the blocks of
//     the new zip the base lacks, with HTTP Range requests; the rest is
//     copied out of the base. The assembled zip still has to match the
//     feed's sha512, and any failure falls back to the full download;
//   - progress then counts the bytes that actually travel, and the update
//     reports Incremental, which the dialog shows as a chip.
//
// Electron diffs against the old version's published blockmap; here the
// base is cut locally, so any earlier zip works as a base and no old
// blockmap is fetched.

// BlockmapChunker names the chunker and its parameters. A blockmap cut by
// another chunker is never diffed against a local cut.
const BlockmapChunker = "gear-16k-64k-256k"

const (
	c3MinBlock  = 16 << 10
	c3MaxBlock  = 256 << 10
	c3BlockMask = 1<<16 - 1 // a cut every 64 KiB on average
	// c3IncrementalRatio is INCREMENTAL_RATIO_THRESHOLD: a delta of 90% of
	// the zip or more downloads the whole zip instead.
	c3IncrementalRatio = 0.9
	// c3MaxRanges bounds the requests one differential download makes.
	c3MaxRanges = 2000
	// c3RangeSlack merges two ranges this close into one request, gap
	// included.
	c3RangeSlack = 8 << 10
)

// c3Gear is the gear table of the rolling hash: fixed (splitmix64 from a
// constant), so every build cuts the same bytes at the same places.
var c3Gear = func() (g [256]uint64) {
	x := uint64(0x616c6d61) // "alma"
	for i := range g {
		x += 0x9e3779b97f4a7c15
		z := x
		z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
		z = (z ^ (z >> 27)) * 0x94d049bb133111eb
		g[i] = z ^ (z >> 31)
	}
	return
}()

// Blockmap is electron-builder's blockmap (version "2", one file), plus
// the chunker that cut it.
type Blockmap struct {
	Version string          `json:"version"`
	Chunker string          `json:"chunker,omitempty"`
	Files   []BlockmapEntry `json:"files"`
}

// BlockmapEntry is one file of a blockmap.
type BlockmapEntry struct {
	Name      string   `json:"name"`
	Offset    int64    `json:"offset"`
	Checksums []string `json:"checksums"`
	Sizes     []int64  `json:"sizes"`
}

// MakeBlockmap cuts r into content-defined blocks.
func MakeBlockmap(r io.Reader) (*Blockmap, error) {
	e := BlockmapEntry{Name: "file"}
	br := bufio.NewReaderSize(r, 1<<20)
	block := make([]byte, 0, c3MaxBlock)
	var h uint64
	flush := func() {
		if len(block) == 0 {
			return
		}
		sum := sha256.Sum256(block)
		e.Checksums = append(e.Checksums, base64.StdEncoding.EncodeToString(sum[:18]))
		e.Sizes = append(e.Sizes, int64(len(block)))
		block, h = block[:0], 0
	}
	for {
		b, err := br.ReadByte()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		block = append(block, b)
		h = h<<1 + c3Gear[b]
		if n := len(block); n >= c3MaxBlock || n >= c3MinBlock && h&c3BlockMask == 0 {
			flush()
		}
	}
	flush()
	return &Blockmap{Version: "2", Chunker: BlockmapChunker, Files: []BlockmapEntry{e}}, nil
}

// MakeBlockmapFile cuts a file.
func MakeBlockmapFile(path string) (*Blockmap, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return MakeBlockmap(f)
}

// Marshal is the blockmap as published: gzipped JSON.
func (b *Blockmap) Marshal() ([]byte, error) {
	js, err := json.Marshal(b)
	if err != nil {
		return nil, err
	}
	var buf strings.Builder
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(js); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return []byte(buf.String()), nil
}

// ParseBlockmap reads a published blockmap (gzipped or plain JSON).
func ParseBlockmap(data []byte) (*Blockmap, error) {
	if len(data) >= 2 && data[0] == 0x1f && data[1] == 0x8b {
		zr, err := gzip.NewReader(strings.NewReader(string(data)))
		if err != nil {
			return nil, err
		}
		if data, err = io.ReadAll(io.LimitReader(zr, 64<<20)); err != nil {
			return nil, err
		}
	}
	var b Blockmap
	if err := json.Unmarshal(data, &b); err != nil {
		return nil, err
	}
	if len(b.Files) != 1 || len(b.Files[0].Checksums) != len(b.Files[0].Sizes) {
		return nil, errors.New("nupdate: malformed blockmap")
	}
	return &b, nil
}

// size is the bytes the blockmap covers.
func (b *Blockmap) size() int64 {
	var n int64
	for _, s := range b.Files[0].Sizes {
		n += s
	}
	return n
}

// c3Op is one step of assembling the new zip: copy n bytes from the base
// at from, or (base false) download n bytes of the new zip at from.
type c3Op struct {
	base    bool
	from, n int64
}

// c3Plan matches the new blockmap's blocks against the base's.
func c3Plan(next, base *Blockmap) (ops []c3Op, delta int64) {
	have := map[string]int64{}
	var off int64
	be := base.Files[0]
	for i, sum := range be.Checksums {
		key := sum + "/" + strconv.FormatInt(be.Sizes[i], 10)
		if _, ok := have[key]; !ok {
			have[key] = off
		}
		off += be.Sizes[i]
	}
	ne := next.Files[0]
	off = 0
	for i, sum := range ne.Checksums {
		n := ne.Sizes[i]
		if at, ok := have[sum+"/"+strconv.FormatInt(n, 10)]; ok {
			if k := len(ops) - 1; k >= 0 && ops[k].base && ops[k].from+ops[k].n == at {
				ops[k].n += n
			} else {
				ops = append(ops, c3Op{base: true, from: at, n: n})
			}
		} else {
			if k := len(ops) - 1; k >= 0 && !ops[k].base && ops[k].from+ops[k].n == off {
				ops[k].n += n
			} else {
				ops = append(ops, c3Op{from: off, n: n})
			}
			delta += n
		}
		off += n
	}
	return ops, delta
}

// c3BaseName is the base zip in the cache dir (MacUpdater's update.zip).
const c3BaseName = "update.zip"

func (u *Updater) c3BasePath() string {
	if u.Config != nil && x4IsPackage(u.Config.K2Kind) {
		return "" // x4_pkg.go: packages download whole, as upstream
	}
	if p := u.k2BasePath(); p != "" {
		return p // k2_kinds.go: the AppImage itself, or the cached installer
	}
	if u.CacheDir == "" {
		return ""
	}
	return filepath.Join(u.CacheDir, c3BaseName)
}

// Incremental reports whether the download in flight is differential.
func (up *Update) Incremental() bool { return up.incremental.Load() }

// c3Download tries the differential download; an error means the caller
// downloads the whole zip.
func (u *Updater) c3Download(ctx context.Context, up *Update, dst string, progress func(done, total int64)) error {
	basePath := u.c3BasePath()
	if basePath == "" {
		return errors.New("no cache dir")
	}
	st, err := os.Stat(basePath)
	if err != nil || st.Size() == 0 {
		return errors.New("no base zip")
	}
	next, err := u.c3FetchBlockmap(ctx, up.URL+".blockmap")
	if err != nil {
		return fmt.Errorf("blockmap: %w", err)
	}
	if next.Chunker != BlockmapChunker {
		return fmt.Errorf("blockmap cut by %q", next.Chunker)
	}
	if up.File.Size > 0 && next.size() != up.File.Size {
		return fmt.Errorf("blockmap covers %d bytes, the feed says %d", next.size(), up.File.Size)
	}
	base, err := MakeBlockmapFile(basePath)
	if err != nil {
		return err
	}
	ops, delta := c3Plan(next, base)
	if float64(delta) >= c3IncrementalRatio*float64(next.size()) {
		return fmt.Errorf("delta %d of %d bytes: not worth it", delta, next.size())
	}
	ranges := 0
	for _, op := range ops {
		if !op.base {
			ranges++
		}
	}
	if ranges > c3MaxRanges {
		return fmt.Errorf("%d ranges", ranges)
	}
	bf, err := os.Open(basePath)
	if err != nil {
		return err
	}
	defer bf.Close()
	f, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := f.Truncate(next.size()); err != nil {
		return err
	}
	up.incremental.Store(true)
	// Base blocks are copied in place; the rest are ranges, fetched in
	// parallel (fd1_parallel.go). One request covers a download and any
	// that follow within c3RangeSlack; the copies in between come from the
	// response.
	var jobs []pdJob
	var gaps, at int64
	for i := 0; i < len(ops); i++ {
		op := ops[i]
		if op.base {
			if _, err := io.Copy(io.NewOffsetWriter(f, at), io.NewSectionReader(bf, op.from, op.n)); err != nil {
				return err
			}
			at += op.n
			continue
		}
		j := i
		end := op.from + op.n
		for j+2 < len(ops) && ops[j+1].base && ops[j+1].n <= c3RangeSlack && !ops[j+2].base {
			gaps += ops[j+1].n
			end = ops[j+2].from + ops[j+2].n
			j += 2
		}
		for pos := op.from; pos < end; pos += pdSegment {
			segEnd := min(pos+pdSegment, end)
			jobs = append(jobs, pdJob{from: pos, end: segEnd, at: at + (pos - op.from)})
		}
		at += end - op.from
		i = j
	}
	// The bytes that travel include the gaps.
	total := delta + gaps
	var done int64
	if progress != nil {
		progress(0, total)
	}
	if err := u.pdRun(ctx, up.URL, f, jobs, func(n int64) {
		done += n
		if progress != nil {
			progress(min(done, total), total)
		}
	}); err != nil {
		return err
	}
	if progress != nil {
		progress(total, total)
	}
	if err := pdCheckSHA512(f, up.File.SHA512); err != nil {
		return fmt.Errorf("after patching: %w", err)
	}
	return f.Close()
}

func (u *Updater) c3FetchBlockmap(ctx context.Context, raw string) (*Blockmap, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return nil, err
	}
	resp, err := u.client().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: %s", raw, resp.Status)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return nil, err
	}
	return ParseBlockmap(b)
}

// c3KeepBase makes an installed zip the base of the next differential
// download; without a cache dir it is just removed.
func (u *Updater) c3KeepBase(zipPath string) {
	basePath := u.c3BasePath()
	if basePath == "" {
		os.Remove(zipPath)
		return
	}
	if err := os.MkdirAll(u.CacheDir, 0o755); err == nil {
		if os.Rename(zipPath, basePath) == nil {
			return
		}
		// Another volume: copy.
		tmp := basePath + ".tmp"
		if err := c3CopyFile(zipPath, tmp); err == nil && os.Rename(tmp, basePath) == nil {
			os.Remove(zipPath)
			return
		}
		os.Remove(tmp)
	}
	os.Remove(zipPath)
}

func c3CopyFile(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(to)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// Prewarm is prewarmUpdateCache: with no base yet (a fresh install), it
// fetches the running version's zip into the cache, resuming a partial
// one, so the first update can already be differential. It leaves a base
// that landed meanwhile, and stands back while an update downloads.
func (u *Updater) Prewarm(ctx context.Context) error {
	c := u.Config
	basePath := u.c3BasePath()
	if c == nil || basePath == "" {
		return nil
	}
	if u.c3InFlight.Load() > 0 {
		return nil
	}
	if st, err := os.Stat(basePath); err == nil && st.Size() > 0 {
		return nil
	}
	feedURL, err := checkURL(c.FeedURL())
	if err != nil {
		return err
	}
	ref, _ := url.Parse(ArtifactName(c.Version, c.GOOS, c.GOARCH, k2ArtifactExt(c))) // k2_kinds.go
	src := feedURL.ResolveReference(ref).String()
	if err := os.MkdirAll(u.CacheDir, 0o755); err != nil {
		return err
	}
	staging := basePath + ".prewarm"
	var have int64
	if st, err := os.Stat(staging); err == nil {
		have = st.Size()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, src, nil)
	if err != nil {
		return err
	}
	if have > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", have))
	}
	resp, err := u.client().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	flags := os.O_CREATE | os.O_WRONLY
	switch {
	case resp.StatusCode == http.StatusPartialContent && have > 0:
		flags |= os.O_APPEND
	case resp.StatusCode == http.StatusRequestedRangeNotSatisfiable && have > 0:
		// Already whole.
		resp.Body.Close()
		return u.c3FinishPrewarm(staging, basePath)
	case resp.StatusCode == http.StatusOK:
		flags |= os.O_TRUNC
	default:
		return fmt.Errorf("nupdate: pre-warm %s: %s", src, resp.Status)
	}
	f, err := os.OpenFile(staging, flags, 0o644)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, resp.Body); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return u.c3FinishPrewarm(staging, basePath)
}

func (u *Updater) c3FinishPrewarm(staging, basePath string) error {
	if st, err := os.Stat(basePath); u.c3InFlight.Load() > 0 || err == nil && st.Size() > 0 {
		// A newer base landed while pre-warming.
		os.Remove(staging)
		return nil
	}
	if err := os.Rename(staging, basePath); err != nil {
		return err
	}
	log.Printf("updater: cache pre-warmed for v%s; the next update can be differential", u.Config.Version)
	return nil
}
