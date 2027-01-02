package app

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/yetone/alma/desktop-native/internal/i18n"
)

// quickasr: the on-device engine that writes while you speak
// (whisper.provider "quickasr"). It runs Qwen3-ASR and Cohere Transcribe
// from the quickasr npm package, in a Node helper as whisper.node does
// (speech_whisper.go), with one difference: a stream sends text whenever it
// has some, so the answers are read all the time and handed to the request
// they carry the id of.
//
// Bots and other server-side transcription know only Whisper and the cloud
// providers. They read this provider as "local", and whisper.model stays a
// Whisper model: quickasr's own is whisper.quickasrModel.

const (
	qaProvider  = "quickasr"
	qaMarker    = "@@alma-quickasr "
	qaModelPath = "whisper.quickasrModel"
	// qaChunkPath is the seconds of speech in each step of a stream, 1 to
	// 4; qaChunkOff transcribes once, when the recording stops.
	qaChunkPath    = "whisper.quickasrChunk"
	qaChunkDefault = 2
	qaChunkMax     = 4
	qaChunkOff     = 0
	// qaIdle is how long an unused helper keeps its model in memory. The
	// microphone opens before the model loads, so a reload loses no speech.
	qaIdle = 5 * time.Minute
)

// qaCohereLangs are the languages Cohere Transcribe 2 knows. Qwen3-ASR knows
// all of whisperLanguages.
var qaCohereLangs = []string{"auto", "ar", "de", "en", "es", "fr", "it", "ja", "ko", "nl", "pl", "pt", "vi", "zh"}

// qaEngine loads a model and transcribes. Tests replace qaNewEngine.
type qaEngine interface {
	// Load loads the model, unless it is already the one loaded.
	Load(model string) error
	// Stream starts a live transcription of audio at rate; on gets each
	// step's text: commit is final, tail replaces the last tail.
	Stream(language string, chunk, rate int, on func(commit, tail string)) qaStream
	Transcribe(wav []byte, language string) (string, error)
	Close()
}

type qaStream interface {
	Push(samples []float32)
	// Finish waits for the rest of the text and returns all of it.
	Finish() (string, error)
	Cancel()
}

var qaNewEngine = func(ctx context.Context) qaEngine { return &qaHelper{ctx: ctx} }

// qaPlatforms are the systems the quickasr package has builds for.
var qaPlatforms = map[string]bool{
	"darwin/arm64": true, "darwin/amd64": true, "linux/amd64": true, "linux/arm64": true, "windows/amd64": true,
}

// qaSupported reports whether quickasr runs here: elsewhere (and in a
// browser) Settings does not offer it, and a provider setting synced from
// another computer means Whisper. A variable so tests can pretend.
var qaSupported = func() bool {
	return !webBuild && qaPlatforms[runtime.GOOS+"/"+runtime.GOARCH] && qaOSSupported()
}

// qaHelperJS is the helper. Requests run in order; a stream is answered when
// it is over, and what comes for it meanwhile (push, finish, cancel) needs no
// answer.
const qaHelperJS = `
const fs = require('fs');
const qa = require(process.env.ALMA_QUICKASR_MODULE);
const out = o => process.stdout.write('@@alma-quickasr ' + JSON.stringify(o) + '\n');
let model = null, loaded = '', stream = null, streamID = 0, streamOver = Promise.resolve();
const aborts = new Set();
const fail = (id, err) => out({ id, ok: false, code: (err && err.code) || '', error: String((err && err.message) || err) });
const language = l => l && l !== 'auto' ? { language: l } : {};

async function pump(s, id) {
	let text = '';
	try {
		for (let u; (u = await s.next()) !== null;) {
			text += u.commit;
			out({ id, event: 'text', commit: u.commit, tail: u.tail });
		}
		out({ id, ok: true, value: text.trim() });
	} catch (err) {
		s.cancel();
		fail(id, err);
	} finally {
		if (stream === s) stream = null;
		s.close();
	}
}

async function download(r) {
	const ac = new AbortController();
	aborts.add(ac);
	const go = () => qa.downloadModel(r.model, {
		signal: ac.signal,
		onProgress: (done, total) => out({ id: r.id, event: 'progress', done, total }),
	});
	try {
		try {
			await go();
		} catch (err) {
			// As for Whisper's models: the mirror when Hugging Face does not
			// answer. The part already here is kept.
			if (ac.signal.aborted || process.env.HF_ENDPOINT) throw err;
			process.stderr.write('download failed (' + err.message + '), trying hf-mirror.com\n');
			process.env.HF_ENDPOINT = 'https://hf-mirror.com';
			try { await go(); } finally { delete process.env.HF_ENDPOINT; }
		}
	} finally {
		aborts.delete(ac);
	}
}

async function handle(r) {
	switch (r.type) {
	case 'list':
		return qa.listModels().map(m => ({ name: m.name, downloaded: m.downloaded }));
	case 'delete': {
		const m = qa.listModels().find(m => m.name === r.model);
		if (m && m.path) await fs.promises.rm(m.path, { recursive: true, force: true });
		return null;
	}
	case 'load': {
		await streamOver;
		if (model && loaded === r.model) return null;
		if (model) model.close();
		model = null; loaded = '';
		model = await qa.Model.load(await qa.findModel(r.model), r.cpu ? { device: 'cpu' } : {});
		loaded = r.model;
		process.stderr.write('loaded ' + model.name + ' on ' + model.device + '\n');
		return null;
	}
	case 'transcribe':
		await streamOver;
		if (!model) throw new Error('no model loaded');
		return (await model.transcribe(Buffer.from(r.audio, 'base64'), language(r.language))).trim();
	case 'stream':
		await streamOver;
		if (!model) throw new Error('no model loaded');
		stream = model.stream({ ...language(r.language), chunkSec: r.chunk, sampleRate: r.rate });
		streamID = r.id;
		streamOver = pump(stream, r.id);
		return undefined;
	case 'push': if (stream && streamID === r.stream) stream.push(Buffer.from(r.audio, 'base64')); return undefined;
	case 'finish': if (stream && streamID === r.stream) stream.finish(); return undefined;
	case 'cancel': if (stream && streamID === r.stream) stream.cancel(); return undefined;
	}
}

let chain = Promise.resolve();
require('readline').createInterface({ input: process.stdin }).on('line', line => {
	let r;
	try { r = JSON.parse(line); } catch { return; }
	if (r.type === 'download') {
		download(r).then(() => out({ id: r.id, ok: true }), err => fail(r.id, err));
		return;
	}
	chain = chain.then(() => handle(r)).then(
		value => { if (value !== undefined) out({ id: r.id, ok: true, value }); },
		err => { if (r.id) fail(r.id, err); });
}).on('close', () => {
	for (const ac of aborts) ac.abort();
	if (stream) stream.cancel();
	const end = () => process.exit(0);
	setTimeout(end, 1500);
	if (!aborts.size) chain.then(() => streamOver).then(end, end);
});
`

var qaErrExited = errors.New("quickasr helper exited")

// qaErrNoModel is quickasr's code for a model that is not on this machine.
const qaErrNoModel = "QUICKASR_ERR_NOT_FOUND"

type qaReply struct {
	ID           int             `json:"id"`
	Event        string          `json:"event"`
	Commit, Tail string          `json:"-"`
	Done         float64         `json:"done"`
	Total        float64         `json:"total"`
	OK           bool            `json:"ok"`
	Value        json.RawMessage `json:"value"`
	Code         string          `json:"code"`
	Error        string          `json:"error"`
}

// UnmarshalJSON reads commit and tail too (one tag cannot name two fields).
func (r *qaReply) UnmarshalJSON(b []byte) error {
	type plain qaReply
	t := struct {
		*plain
		C string `json:"commit"`
		T string `json:"tail"`
	}{plain: (*plain)(r)}
	if err := json.Unmarshal(b, &t); err != nil {
		return err
	}
	r.Commit, r.Tail = t.C, t.T
	return nil
}

// qaCall is a request waiting for its answer.
type qaCall struct {
	on   func(qaReply) // events; called on the reader's goroutine
	done chan struct{}
	val  json.RawMessage
	err  error
}

// qaHelper is the helper process, started by the first request, stopped
// after qaIdle without one, and with the app's context.
type qaHelper struct {
	ctx context.Context

	mu     sync.Mutex
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	nextID int
	calls  map[int]*qaCall
	idle   *time.Timer
	model  string // the last one asked for, loaded again after a crash
	loaded bool   // in the process running now
	cpu    bool   // the graphics card failed
}

// start runs the helper; h.mu is held.
func (h *qaHelper) start() error {
	if h.cmd != nil {
		return nil
	}
	node, module := spFindModule("quickasr", "ALMA_QUICKASR_NODE", "ALMA_QUICKASR_MODULE")
	if node == "" || module == "" {
		return errors.New("quickasr not available")
	}
	cmd := exec.CommandContext(h.ctx, node, "-e", qaHelperJS)
	cmd.Env = append(os.Environ(), "ALMA_QUICKASR_MODULE="+module)
	gd1HideConsole(cmd)
	cmd.Stderr = &spLogWriter{out: func(s string) { log.Printf("quickasr: %s", s) }}
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	// The end of its input stops the helper, which stops a download's curl.
	cmd.Cancel = in.Close
	cmd.WaitDelay = 3 * time.Second
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("quickasr not available: %w", err)
	}
	h.cmd, h.stdin, h.loaded, h.calls = cmd, in, false, map[int]*qaCall{}
	go h.read(cmd, out, h.calls)
	return nil
}

// read hands the helper's answers out until it exits; then every request
// left fails.
func (h *qaHelper) read(cmd *exec.Cmd, out io.Reader, calls map[int]*qaCall) {
	rd := bufio.NewReaderSize(out, 64<<10)
	for {
		line, err := rd.ReadString('\n')
		if err != nil {
			break
		}
		s, ok := strings.CutPrefix(line, qaMarker)
		if !ok {
			continue
		}
		var r qaReply
		if json.Unmarshal([]byte(s), &r) != nil {
			continue
		}
		h.mu.Lock()
		c := calls[r.ID]
		if c != nil && r.Event == "" {
			delete(calls, r.ID)
			h.rest()
		}
		h.mu.Unlock()
		switch {
		case c == nil:
		case r.Event != "":
			if c.on != nil {
				c.on(r)
			}
		default:
			c.val = r.Value
			if !r.OK {
				c.err = qaError(r)
			}
			close(c.done)
		}
	}
	h.mu.Lock()
	if h.cmd == cmd {
		h.cmd, h.stdin, h.loaded = nil, nil, false
	}
	left := make([]*qaCall, 0, len(calls))
	for id, c := range calls {
		left = append(left, c)
		delete(calls, id)
	}
	h.mu.Unlock()
	_ = cmd.Wait()
	for _, c := range left {
		c.err = qaErrExited
		close(c.done)
	}
}

func qaError(r qaReply) error {
	switch {
	case r.Code == qaErrNoModel:
		return errors.New(i18n.T("speech.modelNotDownloaded", "Speech model not downloaded. Go to Settings > Speech to download."))
	case r.Error == "":
		return errors.New("quickasr request failed")
	}
	return errors.New(r.Error)
}

// rest starts the idle clock when nothing is being asked; h.mu is held.
func (h *qaHelper) rest() {
	if h.idle != nil {
		h.idle.Stop()
		h.idle = nil
	}
	if len(h.calls) > 0 || h.cmd == nil {
		return
	}
	cmd := h.cmd
	h.idle = time.AfterFunc(qaIdle, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		if h.cmd == cmd && len(h.calls) == 0 {
			h.stop()
		}
	})
}

// stop lets the helper go; the next request starts another. h.mu is held.
func (h *qaHelper) stop() {
	if h.cmd == nil {
		return
	}
	h.stdin.Close()
	proc := h.cmd.Process
	h.cmd, h.stdin, h.loaded = nil, nil, false
	time.AfterFunc(3*time.Second, func() { _ = proc.Kill() })
}

// send writes one line; h.mu is held.
func (h *qaHelper) send(req map[string]any) error {
	b, _ := json.Marshal(req)
	if h.stdin == nil {
		return qaErrExited
	}
	if _, err := h.stdin.Write(append(b, '\n')); err != nil {
		return qaErrExited
	}
	return nil
}

// ask sends a request; the answer comes to the call returned.
func (h *qaHelper) ask(req map[string]any, on func(qaReply)) (int, *qaCall) {
	h.mu.Lock()
	defer h.mu.Unlock()
	c := &qaCall{on: on, done: make(chan struct{})}
	if err := h.start(); err != nil {
		c.err = err
		close(c.done)
		return 0, c
	}
	h.nextID++
	id := h.nextID
	req["id"] = id
	h.calls[id] = c
	h.rest()
	if err := h.send(req); err != nil {
		delete(h.calls, id)
		c.err = err
		close(c.done)
	}
	return id, c
}

// wait is c's answer. Past timeout (0: none) the helper is stopped.
func (h *qaHelper) wait(c *qaCall, timeout time.Duration) (json.RawMessage, error) {
	if timeout <= 0 {
		<-c.done
		return c.val, c.err
	}
	t := time.NewTimer(timeout)
	defer t.Stop()
	select {
	case <-c.done:
		return c.val, c.err
	case <-t.C:
	}
	log.Printf("quickasr: a request ran past %v; stopping the helper", timeout)
	h.mu.Lock()
	if h.cmd != nil {
		_ = h.cmd.Process.Kill()
	}
	h.mu.Unlock()
	return nil, spErrTimeout()
}

func (h *qaHelper) call(req map[string]any, on func(qaReply), timeout time.Duration) (json.RawMessage, error) {
	_, c := h.ask(req, on)
	return h.wait(c, timeout)
}

// stepDown answers a helper that died: once more, on the processor. It is
// false when it already was.
func (h *qaHelper) stepDown(during string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.cpu || h.ctx.Err() != nil {
		return false
	}
	log.Printf("quickasr: helper exited during %s; retrying with CPU", during)
	h.cpu = true
	return true
}

func (h *qaHelper) Load(model string) error {
	for {
		h.mu.Lock()
		if h.loaded && h.model == model {
			h.mu.Unlock()
			return nil
		}
		h.model = model
		cpu := h.cpu
		h.mu.Unlock()
		_, err := h.call(map[string]any{"type": "load", "model": model, "cpu": cpu}, nil, 0)
		if err == nil {
			h.mu.Lock()
			h.loaded = h.cmd != nil
			h.mu.Unlock()
			return nil
		}
		if !errors.Is(err, qaErrExited) || !h.stepDown("load") {
			return err
		}
	}
}

func (h *qaHelper) Transcribe(wav []byte, language string) (string, error) {
	h.mu.Lock()
	model := h.model
	h.mu.Unlock()
	for {
		// The helper may have been stopped since (qaIdle), or have died.
		if err := h.Load(model); err != nil {
			return "", err
		}
		v, err := h.call(map[string]any{"type": "transcribe", "audio": base64.StdEncoding.EncodeToString(wav), "language": language}, nil, spTranscribeTimeout(wav))
		if errors.Is(err, qaErrExited) && h.stepDown("transcription") {
			continue
		}
		if err != nil {
			return "", err
		}
		var s string
		_ = json.Unmarshal(v, &s)
		return s, nil
	}
}

func (h *qaHelper) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.stop()
}

type qaHelperStream struct {
	h  *qaHelper
	id int
	c  *qaCall
}

func (h *qaHelper) Stream(language string, chunk, rate int, on func(commit, tail string)) qaStream {
	id, c := h.ask(map[string]any{"type": "stream", "language": language, "chunk": chunk, "rate": rate}, func(r qaReply) {
		if r.Event == "text" {
			on(r.Commit, r.Tail)
		}
	})
	return &qaHelperStream{h: h, id: id, c: c}
}

// tell sends what needs no answer; a helper that is gone shows in Finish.
func (s *qaHelperStream) tell(req map[string]any) {
	req["stream"] = s.id
	s.h.mu.Lock()
	defer s.h.mu.Unlock()
	select {
	case <-s.c.done: // over: the id may be another helper's by now
	default:
		_ = s.h.send(req)
	}
}

func (s *qaHelperStream) Push(samples []float32) {
	b := make([]byte, 2*len(samples))
	for i, v := range samples {
		binary.LittleEndian.PutUint16(b[2*i:], uint16(int16(max(-1, min(1, v))*32767)))
	}
	s.tell(map[string]any{"type": "push", "audio": base64.StdEncoding.EncodeToString(b)})
}

func (s *qaHelperStream) Finish() (string, error) {
	s.tell(map[string]any{"type": "finish"})
	v, err := s.h.wait(s.c, 2*time.Minute)
	if err != nil {
		if errors.Is(err, qaErrExited) {
			s.h.stepDown("a stream")
		}
		return "", err
	}
	var t string
	_ = json.Unmarshal(v, &t)
	return t, nil
}

func (s *qaHelperStream) Cancel() { s.tell(map[string]any{"type": "cancel"}) }
