package nupdate

import (
	"bytes"
	"context"
	"crypto/sha512"
	"encoding/base64"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func c3Random(seed int64, n int) []byte {
	b := make([]byte, n)
	rand.New(rand.NewSource(seed)).Read(b)
	return b
}

// c3Edit inserts and overwrites a few spots, as a new build changes a
// few files of a zip.
func c3Edit(old []byte) []byte {
	next := append([]byte{}, old[:len(old)/3]...)
	next = append(next, c3Random(99, 5000)...) // an insertion shifts what follows
	next = append(next, old[len(old)/3:]...)
	copy(next[len(next)*3/4:], c3Random(7, 3000))
	return next
}

func TestC3BlockmapStable(t *testing.T) {
	data := c3Random(1, 3<<20)
	a, err := MakeBlockmap(bytes.NewReader(data))
	must(t, err)
	if a.size() != int64(len(data)) {
		t.Fatalf("covers %d of %d", a.size(), len(data))
	}
	for _, s := range a.Files[0].Sizes {
		if s > c3MaxBlock {
			t.Fatalf("block of %d", s)
		}
	}
	if n := len(a.Files[0].Sizes); n < 10 || n > 200 {
		t.Fatalf("%d blocks for 3 MiB", n)
	}
	raw, err := a.Marshal()
	must(t, err)
	b, err := ParseBlockmap(raw)
	must(t, err)
	if b.Chunker != BlockmapChunker || strings.Join(b.Files[0].Checksums, ",") != strings.Join(a.Files[0].Checksums, ",") {
		t.Fatal("round trip changed the blockmap")
	}
	// An insertion only disturbs the blocks around it.
	next, err := MakeBlockmap(bytes.NewReader(c3Edit(data)))
	must(t, err)
	_, delta := c3Plan(next, a)
	if delta > 1<<20 {
		t.Fatalf("delta %d bytes for a 8 KB change", delta)
	}
}

// c3Server serves files with Range support (http.ServeContent) and counts
// the bytes it sends.
type c3Server struct {
	srv   *httptest.Server
	files map[string][]byte
	sent  atomic.Int64
	noRng bool
}

func newC3Server(t *testing.T) *c3Server {
	s := &c3Server{files: map[string][]byte{}}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, ok := s.files[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		if s.noRng {
			r.Header.Del("Range")
		}
		cw := &c3Counter{ResponseWriter: w, n: &s.sent}
		http.ServeContent(cw, r, filepath.Base(r.URL.Path), time.Time{}, bytes.NewReader(b))
	}))
	t.Cleanup(s.srv.Close)
	return s
}

type c3Counter struct {
	http.ResponseWriter
	n *atomic.Int64
}

func (c *c3Counter) Write(b []byte) (int, error) {
	c.n.Add(int64(len(b)))
	return c.ResponseWriter.Write(b)
}

func c3Update(t *testing.T, s *c3Server, u *Updater, next []byte, blockmap bool) *Update {
	name := ArtifactName("1.1.0", runtime.GOOS, runtime.GOARCH, "zip")
	s.files["/feeds/"+name] = next
	if blockmap {
		bm, err := MakeBlockmap(bytes.NewReader(next))
		must(t, err)
		raw, err := bm.Marshal()
		must(t, err)
		s.files["/feeds/"+name+".blockmap"] = raw
	}
	sum := sha512.Sum512(next)
	return &Update{Version: "1.1.0", URL: s.srv.URL + "/feeds/" + name, u: u,
		File: File{URL: name, SHA512: base64.StdEncoding.EncodeToString(sum[:]), Size: int64(len(next))}}
}

func TestC3DifferentialDownload(t *testing.T) {
	old := c3Random(2, 4<<20)
	next := c3Edit(old)
	s := newC3Server(t)
	cache := t.TempDir()
	must(t, os.WriteFile(filepath.Join(cache, c3BaseName), old, 0o644))
	u := &Updater{CacheDir: cache}
	up := c3Update(t, s, u, next, true)
	dst := filepath.Join(t.TempDir(), "update.zip")
	var last, total int64
	sawIncremental := false
	must(t, u.download(context.Background(), up, dst, func(d, n int64) {
		last, total = d, n
		sawIncremental = sawIncremental || up.Incremental()
	}))
	got, _ := os.ReadFile(dst)
	if !bytes.Equal(got, next) {
		t.Fatal("assembled zip differs")
	}
	if !sawIncremental || !up.Incremental() {
		t.Fatal("not reported incremental")
	}
	if total >= int64(len(next))/4 || last != total {
		t.Fatalf("progress %d/%d for a %d byte zip", last, total, len(next))
	}
	if sent := s.sent.Load(); sent > int64(len(next))/4 {
		t.Fatalf("sent %d bytes of %d", sent, len(next))
	}

	// The installed zip becomes the next base.
	u.c3KeepBase(dst)
	if b, _ := os.ReadFile(filepath.Join(cache, c3BaseName)); !bytes.Equal(b, next) {
		t.Fatal("base not replaced")
	}
}

func TestC3DifferentialFallsBack(t *testing.T) {
	old := c3Random(3, 2<<20)
	next := c3Edit(old)
	for _, tc := range []struct {
		name            string
		base, blockmap  bool
		noRanges, wrong bool
	}{
		{name: "no base", blockmap: true},
		{name: "no blockmap", base: true},
		{name: "no ranges", base: true, blockmap: true, noRanges: true},
		{name: "wrong base", base: true, blockmap: true, wrong: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newC3Server(t)
			s.noRng = tc.noRanges
			cache := t.TempDir()
			if tc.base {
				must(t, os.WriteFile(filepath.Join(cache, c3BaseName), old, 0o644))
			}
			u := &Updater{CacheDir: cache}
			up := c3Update(t, s, u, next, tc.blockmap)
			want := next
			if tc.wrong {
				// The zip differs from what its blockmap says in a block
				// the base has: patching ends in a sha512 mismatch, and
				// the full download still lands.
				want = append([]byte{}, next...)
				want[100] ^= 0xff
				s.files["/feeds/"+up.File.URL] = want
				sum := sha512.Sum512(want)
				up.File.SHA512 = base64.StdEncoding.EncodeToString(sum[:])
			}
			dst := filepath.Join(t.TempDir(), "update.zip")
			var total int64
			must(t, u.download(context.Background(), up, dst, func(_, n int64) { total = n }))
			got, _ := os.ReadFile(dst)
			if !bytes.Equal(got, want) {
				t.Fatal("download differs")
			}
			if up.Incremental() || total != int64(len(next)) {
				t.Fatalf("incremental %v, total %d", up.Incremental(), total)
			}
		})
	}
}

func TestC3Prewarm(t *testing.T) {
	old := c3Random(4, 1<<20)
	s := newC3Server(t)
	name := ArtifactName("1.0.0", runtime.GOOS, runtime.GOARCH, "zip")
	s.files["/feeds/"+name] = old
	cache := t.TempDir()
	c := &Config{URL: s.srv.URL + "/feeds/", Channel: DefaultChannel, Product: Product, Version: "1.0.0", GOOS: runtime.GOOS, GOARCH: runtime.GOARCH}
	u := &Updater{Config: c, CacheDir: cache}
	// A partial pre-warm resumes where it stopped.
	must(t, os.WriteFile(filepath.Join(cache, c3BaseName+".prewarm"), old[:300000], 0o644))
	must(t, u.Prewarm(context.Background()))
	if b, _ := os.ReadFile(filepath.Join(cache, c3BaseName)); !bytes.Equal(b, old) {
		t.Fatal("pre-warmed base differs")
	}
	if sent := s.sent.Load(); sent != int64(len(old))-300000 {
		t.Fatalf("resumed with %d bytes", sent)
	}
	// Populated: nothing more.
	must(t, u.Prewarm(context.Background()))
	if sent := s.sent.Load(); sent != int64(len(old))-300000 {
		t.Fatalf("fetched again: %d", sent)
	}
	// No cache dir: off.
	if err := (&Updater{Config: c}).Prewarm(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestC3DifferentialSplitsLargeRangeJobs(t *testing.T) {
	prevSeg := pdSegment
	pdSegment = 64 << 10
	t.Cleanup(func() { pdSegment = prevSeg })

	old := c3Random(11, 2<<20)
	next := append([]byte{}, old...)
	copy(next[256<<10:768<<10], c3Random(22, 512<<10))

	var rangeHits atomic.Int64
	files := map[string][]byte{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, ok := files[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Range") != "" {
			rangeHits.Add(1)
		}
		http.ServeContent(w, r, filepath.Base(r.URL.Path), time.Time{}, bytes.NewReader(b))
	}))
	t.Cleanup(srv.Close)

	cache := t.TempDir()
	must(t, os.WriteFile(filepath.Join(cache, c3BaseName), old, 0o644))
	u := &Updater{CacheDir: cache}
	name := ArtifactName("1.2.0", runtime.GOOS, runtime.GOARCH, "zip")
	files["/feeds/"+name] = next
	bm, err := MakeBlockmap(bytes.NewReader(next))
	must(t, err)
	rawBM, err := bm.Marshal()
	must(t, err)
	files["/feeds/"+name+".blockmap"] = rawBM
	sum := sha512.Sum512(next)
	up := &Update{
		Version: "1.2.0",
		URL:     srv.URL + "/feeds/" + name,
		u:       u,
		File: File{
			URL:    name,
			SHA512: base64.StdEncoding.EncodeToString(sum[:]),
			Size:   int64(len(next)),
		},
	}
	dst := filepath.Join(t.TempDir(), "update.zip")
	must(t, u.download(context.Background(), up, dst, nil))
	got, err := os.ReadFile(dst)
	must(t, err)
	if !bytes.Equal(got, next) {
		t.Fatal("downloaded bytes mismatch")
	}
	if !up.Incremental() {
		t.Fatal("expected incremental download")
	}
	if hits := rangeHits.Load(); hits <= 1 {
		t.Fatalf("expected large contiguous delta split into multiple Range requests, got %d", hits)
	}
}
