package app

import (
	"context"
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// qaFakeModule is a quickasr package whose stream says how much audio it
// got, and which dies on the graphics card when told to.
const qaFakeModule = `
const list = [{ name: 'm1', downloaded: true, path: process.env.QA_DIR + '/m1' }, { name: 'm2', downloaded: false, path: process.env.QA_DIR + '/m2' }];
class Stream {
	constructor(o) { this.o = o; this.n = 0; this.q = []; this.w = null; }
	emit(u) { if (this.w) { const w = this.w; this.w = null; w(u); } else this.q.push(u); }
	push(b) { this.n += b.length / 2; this.emit({ commit: '', tail: 'n' + this.n }); }
	finish() { this.emit({ commit: ' got ' + this.n + ' at ' + this.o.sampleRate + ' in ' + this.o.chunkSec + (this.o.language || ''), tail: '' }); this.emit(null); }
	cancel() { this.emit(null); }
	next() { return this.q.length ? Promise.resolve(this.q.shift()) : new Promise(r => { this.w = r; }); }
	close() {}
}
exports.listModels = () => list;
exports.findModel = async m => { if (m === 'm2') { const e = new Error('no'); e.code = 'QUICKASR_ERR_NOT_FOUND'; throw e; } return m; };
exports.downloadModel = async (m, o) => {
	o.onProgress(1, 4);
	if (!process.env.HF_ENDPOINT) throw new Error('unreachable');
	o.onProgress(4, 4);
};
exports.Model = { load: async (p, o) => ({ name: p, device: o.device || 'gpu', close() {},
	stream: s => new Stream(s),
	transcribe: async (a, s) => { if (process.env.QA_CRASH && o.device !== 'cpu') process.exit(9); return ' ' + (o.device || 'gpu') + ' ' + a.length + ' ' + (s.language || 'auto') + ' '; } }) };
`

func qaFakeHelper(t *testing.T) *qaHelper {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("no node")
	}
	dir := t.TempDir()
	mod := filepath.Join(dir, "quickasr")
	os.MkdirAll(mod, 0o755)
	os.WriteFile(filepath.Join(mod, "package.json"), []byte(`{"name":"quickasr","main":"index.js"}`), 0o644)
	os.WriteFile(filepath.Join(mod, "index.js"), []byte(qaFakeModule), 0o644)
	os.MkdirAll(filepath.Join(dir, "m1"), 0o755)
	os.MkdirAll(filepath.Join(dir, "m2"), 0o755)
	t.Setenv("QA_DIR", dir)
	t.Setenv("HF_ENDPOINT", "")
	t.Setenv("ALMA_QUICKASR_NODE", node)
	t.Setenv("ALMA_QUICKASR_MODULE", mod)
	h := &qaHelper{ctx: t.Context()}
	t.Cleanup(h.Close)
	return h
}

func TestQaHelper(t *testing.T) {
	h := qaFakeHelper(t)
	if err := h.Load("m2"); err == nil || !strings.HasPrefix(err.Error(), "Speech model not downloaded") {
		t.Fatalf("a missing model: %v", err)
	}
	if err := h.Load("m1"); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var tails []string
	s := h.Stream("zh", 3, spRate, func(_, tail string) { mu.Lock(); tails = append(tails, tail); mu.Unlock() })
	s.Push(make([]float32, 100))
	s.Push(make([]float32, 50))
	if got, err := s.Finish(); err != nil || got != "got 150 at 48000 in 3zh" {
		t.Fatalf("%q %v", got, err)
	}
	mu.Lock()
	if strings.Join(tails, ",") != "n100,n150," {
		t.Errorf("updates %q", tails)
	}
	mu.Unlock()
	h.Stream("auto", 2, spRate, func(string, string) {}).Cancel()
	// A stream left to finish does not hold up the next request.
	if got, err := h.Transcribe(make([]byte, 46), "auto"); err != nil || got != "gpu 46 auto" {
		t.Fatalf("%q %v", got, err)
	}
}

func TestQaHelperCrashFallsBackToCPU(t *testing.T) {
	h := qaFakeHelper(t)
	t.Setenv("QA_CRASH", "1")
	if err := h.Load("m1"); err != nil {
		t.Fatal(err)
	}
	if got, err := h.Transcribe(make([]byte, 46), "en"); err != nil || got != "cpu 46 en" {
		t.Fatalf("%q %v", got, err)
	}
}

func TestQaHelperModels(t *testing.T) {
	h := qaFakeHelper(t)
	if got, err := h.Downloaded(); err != nil || strings.Join(got, ",") != "m1" {
		t.Fatalf("%q %v", got, err)
	}
	var last float64
	if err := h.Download("m2", func(done, total float64) { last = done / total }); err != nil || last != 1 {
		t.Fatalf("the mirror was not tried: %v, %v", err, last)
	}
	if err := h.Delete("m1"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(os.Getenv("QA_DIR"), "m1")); !os.IsNotExist(err) {
		t.Error("m1 is still there")
	}
	if _, err := os.Stat(filepath.Join(os.Getenv("QA_DIR"), "m2")); err != nil {
		t.Error("m2 went too")
	}
}

// TestQaReal dictates speech in real time through the quickasr package:
// ALMA_QUICKASR_NODE, ALMA_QUICKASR_MODULE, ALMA_QUICKASR_WAV (16 kHz mono)
// and optionally ALMA_QUICKASR_MODEL.
func TestQaReal(t *testing.T) {
	file := os.Getenv("ALMA_QUICKASR_WAV")
	if file == "" {
		t.Skip("ALMA_QUICKASR_WAV not set")
	}
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	pcm := make([]float32, (len(b)-44)/2)
	for i := range pcm {
		pcm[i] = float32(int16(binary.LittleEndian.Uint16(b[44+2*i:]))) / 32768
	}
	pcm = spResample(pcm, spWhisperRate, spRate)
	model := os.Getenv("ALMA_QUICKASR_MODEL")
	h := &qaHelper{ctx: context.Background()}
	t.Cleanup(h.Close)
	// The first round is a cold start: it also loads the model.
	for i, chunk := range []float64{2, 1, 2, 4, 0} {
		r := newQaRig(t, map[string]any{"quickasrChunk": chunk, "quickasrModel": model})
		qaNewEngine = func(context.Context) qaEngine { return h }
		began := time.Now()
		r.a.spStart("k")
		r.until(t, "recording", func() bool { return r.a.sp.phase == spRecording })
		go func() {
			tick := time.NewTicker(20 * time.Millisecond)
			defer tick.Stop()
			for i := 0; i < len(pcm); i += spRate / 50 {
				<-tick.C
				r.mic(pcm[i:min(len(pcm), i+spRate/50)])
			}
			r.post <- r.a.spStop
		}()
		first, changes, seen := time.Duration(0), 0, ""
		var stopped time.Time
		end := time.Now().Add(time.Duration(len(pcm)/spRate)*time.Second + 30*time.Second)
		for stopped.IsZero() || r.a.sp.phase != spIdle {
			select {
			case fn := <-r.post:
				fn()
			case <-time.After(time.Until(end)):
				t.Fatal("never ended")
			}
			if d := r.a.draft["k"]; d != seen {
				if seen == "" {
					first = time.Since(began)
				}
				seen = d
				changes++
			}
			if r.a.sp.phase == spProcessing && stopped.IsZero() {
				stopped = time.Now()
			}
		}
		if r.a.sp.err != "" || seen == "" {
			t.Fatalf("chunk %v: %q, error %q", chunk, seen, r.a.sp.err)
		}
		t.Logf("round %d, chunk %v: first text %v, %d changes, %v after the stop: %s", i, chunk, first.Round(10*time.Millisecond), changes, time.Since(stopped).Round(10*time.Millisecond), seen)
	}
}
