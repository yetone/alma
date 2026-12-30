package app

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// A helper that never answers (Discord: tangcuyu: a Linux transcription
// that ran for minutes) ends in an error once the request's time is up,
// instead of keeping the mic's spinner forever; the next request starts a
// fresh helper.
func TestWhisperRequestPastItsDeadlineStopsTheHelper(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in helper is a shell script")
	}
	dir := t.TempDir()
	node := filepath.Join(dir, "node")
	if err := os.WriteFile(node, []byte("#!/bin/sh\necho 'whisper_init: stderr goes to the log' >&2\nexec sleep 60\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ALMA_WHISPER_NODE", node)
	t.Setenv("ALMA_WHISPER_MODULE", dir)
	w := &spNodeWhisper{ctx: context.Background()}
	defer w.Close()
	start := time.Now()
	_, err := w.call(map[string]any{"type": "transcribe"}, 300*time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "too long") {
		t.Fatalf("err = %v, want the timeout error", err)
	}
	if d := time.Since(start); d > 10*time.Second {
		t.Fatalf("took %v to give up", d)
	}
	if w.cmd != nil {
		t.Fatal("the helper is still kept after the timeout")
	}
	// A helper that dies by itself is not reported as a timeout.
	if err := os.WriteFile(node, []byte("#!/bin/sh\nexit 3\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := w.call(map[string]any{"type": "init"}, time.Minute); err == nil || strings.Contains(err.Error(), "too long") {
		t.Fatalf("err = %v, want the worker-exited error", err)
	}
}

func TestWhisperTimeoutGrowsWithTheRecording(t *testing.T) {
	short := spTranscribeTimeout(spWAV(make([]float32, spWhisperRate), spWhisperRate))
	long := spTranscribeTimeout(spWAV(make([]float32, 60*spWhisperRate), spWhisperRate))
	if short < 2*time.Minute || long < short+5*time.Minute {
		t.Fatalf("timeouts %v (1 s) and %v (60 s)", short, long)
	}
	if n := spThreads(); n < 1 || n > 8 {
		t.Fatalf("spThreads() = %d", n)
	}
}

func TestWhisperLogWriterSendsWholeLines(t *testing.T) {
	var got []string
	l := &spLogWriter{}
	l.out = func(s string) { got = append(got, s) }
	l.Write([]byte("a\nb"))
	l.Write([]byte("c\r\n\nd"))
	if strings.Join(got, "|") != "a|bc" {
		t.Fatalf("lines %q", got)
	}
}

func writeFakeWhisperPackages(t *testing.T, vkJS, cpuJS string) string {
	t.Helper()
	root := t.TempDir()
	nm := filepath.Join(root, "node_modules", "@fugood")
	for pkg, body := range map[string]string{
		"whisper.node":                  `module.exports = { initWhisper: async () => { throw new Error('unexpected wrapper fallback'); } };`,
		"node-whisper-win32-x64-vulkan": vkJS,
		"node-whisper-win32-x64":        cpuJS,
	} {
		dir := filepath.Join(nm, pkg)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"name":"@fugood/`+pkg+`","version":"1.1.3","main":"index.js"}`), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "index.js"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return filepath.Join(nm, "whisper.node")
}

func TestWhisperHelperVulkanSelectionAndFallback(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("no node")
	}
	wav := spWAV(make([]float32, spWhisperRate/10), spWhisperRate)
	makeBindingJS := func(tag string) string {
		return `
class WhisperContext {
	constructor(opts) { this.opts = opts; }
	transcribeData(_ab, opts) {
		const keys = Object.keys(opts).join(',');
		return { promise: Promise.resolve({ isAborted: false, result: '` + tag + `:gpu=' + this.opts.useGpu + ':lang=' + opts.language + ':keys=' + keys }) };
	}
	async release() {}
}
module.exports = { WhisperContext };
`
	}

	t.Run("windows uses vulkan first and normalizes auto/explicit/.en languages", func(t *testing.T) {
		mod := writeFakeWhisperPackages(t, makeBindingJS("vulkan"), makeBindingJS("cpu"))
		t.Setenv("ALMA_WHISPER_NODE", node)
		t.Setenv("ALMA_WHISPER_MODULE", mod)
		t.Setenv("ALMA_WHISPER_PLATFORM", "win32")
		t.Setenv("ALMA_WHISPER_ARCH", "x64")
		t.Setenv("ALMA_WHISPER_CPU", "")

		w := &spNodeWhisper{ctx: context.Background()}
		defer w.Close()
		if err := w.Init("/models/ggml-small.bin"); err != nil {
			t.Fatal(err)
		}
		got, err := w.Transcribe(wav, "auto")
		if err != nil {
			t.Fatal(err)
		}
		if got != "vulkan:gpu=true:lang=auto:keys=maxThreads,language" {
			t.Fatalf("got %q", got)
		}
		got, err = w.Transcribe(wav, "zh")
		if err != nil {
			t.Fatal(err)
		}
		if got != "vulkan:gpu=true:lang=zh:keys=maxThreads,language" {
			t.Fatalf("got %q", got)
		}
		if err := w.Init("/models/ggml-base.en.bin"); err != nil {
			t.Fatal(err)
		}
		got, err = w.Transcribe(wav, "auto")
		if err != nil {
			t.Fatal(err)
		}
		if got != "vulkan:gpu=true:lang=en:keys=maxThreads,language" {
			t.Fatalf("got %q", got)
		}
	})

	t.Run("windows falls back to cpu when vulkan dll fails to load", func(t *testing.T) {
		mod := writeFakeWhisperPackages(t, `throw new Error('ERR_DLOPEN_FAILED: vulkan-1.dll not found');`, makeBindingJS("cpu"))
		t.Setenv("ALMA_WHISPER_NODE", node)
		t.Setenv("ALMA_WHISPER_MODULE", mod)
		t.Setenv("ALMA_WHISPER_PLATFORM", "win32")
		t.Setenv("ALMA_WHISPER_ARCH", "x64")
		t.Setenv("ALMA_WHISPER_CPU", "")

		w := &spNodeWhisper{ctx: context.Background()}
		defer w.Close()
		if err := w.Init("/models/ggml-small.bin"); err != nil {
			t.Fatal(err)
		}
		got, err := w.Transcribe(wav, "zh")
		if err != nil {
			t.Fatal(err)
		}
		if got != "cpu:gpu=false:lang=zh:keys=maxThreads,language" {
			t.Fatalf("got %q", got)
		}
	})

	t.Run("windows falls back to cpu package when vulkan WhisperContext init throws", func(t *testing.T) {
		vkFail := `class WhisperContext { constructor() { throw new Error('vkCreateDevice failed'); } } module.exports = { WhisperContext };`
		mod := writeFakeWhisperPackages(t, vkFail, makeBindingJS("cpu"))
		t.Setenv("ALMA_WHISPER_NODE", node)
		t.Setenv("ALMA_WHISPER_MODULE", mod)
		t.Setenv("ALMA_WHISPER_PLATFORM", "win32")
		t.Setenv("ALMA_WHISPER_ARCH", "x64")
		t.Setenv("ALMA_WHISPER_CPU", "")

		w := &spNodeWhisper{ctx: context.Background()}
		defer w.Close()
		if err := w.Init("/models/ggml-small.bin"); err != nil {
			t.Fatal(err)
		}
		got, err := w.Transcribe(wav, "auto")
		if err != nil {
			t.Fatal(err)
		}
		if got != "cpu:gpu=false:lang=auto:keys=maxThreads,language" {
			t.Fatalf("got %q", got)
		}
	})

	t.Run("ALMA_WHISPER_CPU=1 skips vulkan completely", func(t *testing.T) {
		mod := writeFakeWhisperPackages(t, `throw new Error('vulkan should not be loaded');`, makeBindingJS("cpu"))
		t.Setenv("ALMA_WHISPER_NODE", node)
		t.Setenv("ALMA_WHISPER_MODULE", mod)
		t.Setenv("ALMA_WHISPER_PLATFORM", "win32")
		t.Setenv("ALMA_WHISPER_ARCH", "x64")
		t.Setenv("ALMA_WHISPER_CPU", "1")

		w := &spNodeWhisper{ctx: context.Background()}
		defer w.Close()
		if err := w.Init("/models/ggml-small.bin"); err != nil {
			t.Fatal(err)
		}
		got, err := w.Transcribe(wav, "auto")
		if err != nil {
			t.Fatal(err)
		}
		if got != "cpu:gpu=false:lang=auto:keys=maxThreads,language" {
			t.Fatalf("got %q", got)
		}
	})
}

func TestWhisperHelperCrashRecoversOnCPU(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("no node")
	}
	wav := spWAV(make([]float32, spWhisperRate/10), spWhisperRate)

	t.Run("recovers when GPU helper crashes during init", func(t *testing.T) {
		vkCrash := `process.exit(139);`
		cpuOK := `
class WhisperContext {
	constructor(opts) { this.opts = opts; }
	transcribeData(_ab, opts) { return { promise: Promise.resolve({ isAborted: false, result: 'cpu-after-init-crash:' + opts.language }) }; }
	async release() {}
}
module.exports = { WhisperContext };
`
		mod := writeFakeWhisperPackages(t, vkCrash, cpuOK)
		t.Setenv("ALMA_WHISPER_NODE", node)
		t.Setenv("ALMA_WHISPER_MODULE", mod)
		t.Setenv("ALMA_WHISPER_PLATFORM", "win32")
		t.Setenv("ALMA_WHISPER_ARCH", "x64")
		t.Setenv("ALMA_WHISPER_CPU", "")

		w := &spNodeWhisper{ctx: context.Background()}
		defer w.Close()
		if err := w.Init("/models/ggml-small.bin"); err != nil {
			t.Fatalf("Init should have recovered on CPU: %v", err)
		}
		if !w.disableGPU {
			t.Fatal("expected disableGPU=true after GPU crash recovery")
		}
		got, err := w.Transcribe(wav, "zh")
		if err != nil {
			t.Fatal(err)
		}
		if got != "cpu-after-init-crash:zh" {
			t.Fatalf("got %q", got)
		}
	})

	t.Run("recovers when GPU helper crashes during transcribe", func(t *testing.T) {
		vkCrashOnTranscribe := `
class WhisperContext {
	constructor() {}
	transcribeData() { process.exit(139); }
	async release() {}
}
module.exports = { WhisperContext };
`
		cpuOK := `
class WhisperContext {
	constructor() {}
	transcribeData(_ab, opts) { return { promise: Promise.resolve({ isAborted: false, result: 'cpu-after-transcribe-crash:' + opts.language }) }; }
	async release() {}
}
module.exports = { WhisperContext };
`
		mod := writeFakeWhisperPackages(t, vkCrashOnTranscribe, cpuOK)
		t.Setenv("ALMA_WHISPER_NODE", node)
		t.Setenv("ALMA_WHISPER_MODULE", mod)
		t.Setenv("ALMA_WHISPER_PLATFORM", "win32")
		t.Setenv("ALMA_WHISPER_ARCH", "x64")
		t.Setenv("ALMA_WHISPER_CPU", "")

		w := &spNodeWhisper{ctx: context.Background()}
		defer w.Close()
		if err := w.Init("/models/ggml-small.bin"); err != nil {
			t.Fatal(err)
		}
		got, err := w.Transcribe(wav, "zh")
		if err != nil {
			t.Fatalf("Transcribe should have recovered on CPU: %v", err)
		}
		if !w.disableGPU {
			t.Fatal("expected disableGPU=true after GPU transcribe crash recovery")
		}
		if got != "cpu-after-transcribe-crash:zh" {
			t.Fatalf("got %q", got)
		}
	})
}

// spTestLink makes link point at target as a directory link: a junction on
// Windows, a symlink elsewhere. It skips the test when the link cannot be made.
func spTestLink(t *testing.T, target, link string) {
	t.Helper()
	var err error
	if runtime.GOOS == "windows" {
		err = exec.Command("cmd", "/c", "mklink", "/J", link, target).Run()
	} else {
		err = os.Symlink(target, link)
	}
	if err != nil {
		t.Skipf("cannot make a directory link: %v", err)
	}
}

// A model reached through a linked folder is opened by its real path, so the
// native backend never sees an unresolved junction or a non-ASCII path
// (GitHub: 534376585-cong).
func TestWhisperModelPathExpandsLinks(t *testing.T) {
	dir := t.TempDir()
	models := filepath.Join(dir, "models")
	if err := os.MkdirAll(models, 0o755); err != nil {
		t.Fatal(err)
	}
	model := filepath.Join(models, "ggml-small.bin")
	if err := os.WriteFile(model, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "linked")
	spTestLink(t, models, link)
	real, err := filepath.EvalSymlinks(model)
	if err != nil {
		t.Fatal(err)
	}
	if got := spRealModelPath(filepath.Join(link, "ggml-small.bin")); got != real {
		t.Fatalf("spRealModelPath = %q, want %q", got, real)
	}
	if missing := filepath.Join(dir, "absent.bin"); spRealModelPath(missing) != missing {
		t.Fatalf("spRealModelPath(%q) = %q, want it unchanged", missing, spRealModelPath(missing))
	}
}

func TestWhisperHelperResolvesLinkedModelPath(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("no node")
	}
	dir := t.TempDir()
	models := filepath.Join(dir, "models")
	if err := os.MkdirAll(models, 0o755); err != nil {
		t.Fatal(err)
	}
	model := filepath.Join(models, "ggml-small.bin")
	if err := os.WriteFile(model, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "linked")
	spTestLink(t, models, link)
	real, err := filepath.EvalSymlinks(model)
	if err != nil {
		t.Fatal(err)
	}
	binding := `
class WhisperContext {
	constructor(opts) { this.opts = opts; }
	transcribeData() { return { promise: Promise.resolve({ isAborted: false, result: this.opts.filePath }) }; }
	async release() {}
}
module.exports = { WhisperContext };
`
	mod := writeFakeWhisperPackages(t, binding, binding)
	t.Setenv("ALMA_WHISPER_NODE", node)
	t.Setenv("ALMA_WHISPER_MODULE", mod)
	t.Setenv("ALMA_WHISPER_PLATFORM", "win32")
	t.Setenv("ALMA_WHISPER_ARCH", "x64")
	t.Setenv("ALMA_WHISPER_CPU", "")

	w := &spNodeWhisper{ctx: context.Background()}
	defer w.Close()
	if err := w.Init(filepath.Join(link, "ggml-small.bin")); err != nil {
		t.Fatal(err)
	}
	got, err := w.Transcribe(spWAV(make([]float32, spWhisperRate/10), spWhisperRate), "en")
	if err != nil {
		t.Fatal(err)
	}
	if got != real {
		t.Fatalf("helper opened %q, want the real path %q", got, real)
	}
}
