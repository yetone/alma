package recorder

import (
	"context"
	"errors"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

func TestSelectWinOCRLanguage(t *testing.T) {
	defaultReq := []string{"en-US", "zh-Hans", "zh-Hant", "ja"}

	tests := []struct {
		name         string
		req          []string
		avail        []string
		profile      string
		wantSelected string
		wantMatched  []string
		wantSkipped  []string
		wantFallback bool
	}{
		{
			name:         "Chinese Windows 11 default config skips uninstalled zh-Hant and ja",
			req:          defaultReq,
			avail:        []string{"en-US", "zh-Hans-CN"},
			profile:      "zh-Hans-CN",
			wantSelected: "zh-Hans-CN",
			wantMatched:  []string{"en-US", "zh-Hans-CN"},
			wantSkipped:  []string{"zh-Hant", "ja"},
		},
		{
			name:         "English Windows with Chinese pack prefers zh-Hans-CN when both configured",
			req:          defaultReq,
			avail:        []string{"en-US", "zh-Hans-CN"},
			profile:      "en-US",
			wantSelected: "zh-Hans-CN",
			wantMatched:  []string{"en-US", "zh-Hans-CN"},
			wantSkipped:  []string{"zh-Hant", "ja"},
		},
		{
			name:         "Explicit en-US only config respects user choice",
			req:          []string{"en-US"},
			avail:        []string{"en-US", "zh-Hans-CN"},
			profile:      "zh-Hans-CN",
			wantSelected: "en-US",
			wantMatched:  []string{"en-US"},
		},
		{
			name:         "English-only Windows filters out CJK tags cleanly",
			req:          defaultReq,
			avail:        []string{"en-US"},
			profile:      "en-US",
			wantSelected: "en-US",
			wantMatched:  []string{"en-US"},
			wantSkipped:  []string{"zh-Hans", "zh-Hant", "ja"},
		},
		{
			name:         "Japanese Windows with zh-Hans installed prefers profile ja",
			req:          defaultReq,
			avail:        []string{"en-US", "zh-Hans-CN", "ja"},
			profile:      "ja",
			wantSelected: "ja",
			wantMatched:  []string{"en-US", "zh-Hans-CN", "ja"},
			wantSkipped:  []string{"zh-Hant"},
		},
		{
			name:         "zh-Hans never cross-matches zh-Hant-TW",
			req:          defaultReq,
			avail:        []string{"en-US", "zh-Hant-TW"},
			profile:      "zh-Hant-TW",
			wantSelected: "zh-Hant-TW",
			wantMatched:  []string{"en-US", "zh-Hant-TW"},
			wantSkipped:  []string{"zh-Hans", "ja"},
		},
		{
			name:         "Legacy zh-CN and zh_TW tags map to Hans and Hant",
			req:          []string{"zh-CN", "zh_TW"},
			avail:        []string{"zh-Hans-CN"},
			profile:      "en-US",
			wantSelected: "zh-Hans-CN",
			wantMatched:  []string{"zh-Hans-CN"},
			wantSkipped:  []string{"zh_TW"},
		},
		{
			name:         "Base language fallback en-US -> en-GB and ja-JP -> ja",
			req:          []string{"en-US", "ja-JP"},
			avail:        []string{"en-GB", "ja"},
			profile:      "en-GB",
			wantSelected: "ja",
			wantMatched:  []string{"en-GB", "ja"},
		},
		{
			name:         "German Windows prefers profile de-DE among Latin matches",
			req:          []string{"en-US", "de-DE"},
			avail:        []string{"en-US", "de-DE"},
			profile:      "de-DE",
			wantSelected: "de-DE",
			wantMatched:  []string{"en-US", "de-DE"},
		},
		{
			name:         "None matched falls back to user profile language",
			req:          []string{"fr-FR", "zh-Hant"},
			avail:        []string{"en-US", "zh-Hans-CN"},
			profile:      "zh-Hans-CN",
			wantSelected: "zh-Hans-CN",
			wantSkipped:  []string{"fr-FR", "zh-Hant"},
			wantFallback: true,
		},
		{
			name:         "None matched and no profile falls back to first installed",
			req:          []string{"fr-FR"},
			avail:        []string{"en-US"},
			profile:      "",
			wantSelected: "en-US",
			wantSkipped:  []string{"fr-FR"},
			wantFallback: true,
		},
		{
			name:         "Empty requested uses profile without marking fallback",
			req:          nil,
			avail:        []string{"en-US", "zh-Hans-CN"},
			profile:      "zh-Hans-CN",
			wantSelected: "zh-Hans-CN",
			wantFallback: false,
		},
		{
			name:         "No OCR packs installed returns empty selection",
			req:          defaultReq,
			avail:        nil,
			profile:      "",
			wantSelected: "",
			wantSkipped:  defaultReq,
			wantFallback: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := selectWinOCRLanguage(tc.req, tc.avail, tc.profile)
			if got.Selected != tc.wantSelected {
				t.Fatalf("Selected = %q, want %q (full: %+v)", got.Selected, tc.wantSelected, got)
			}
			if !slices.Equal(got.Matched, tc.wantMatched) {
				t.Fatalf("Matched = %v, want %v", got.Matched, tc.wantMatched)
			}
			if !slices.Equal(got.Skipped, tc.wantSkipped) {
				t.Fatalf("Skipped = %v, want %v", got.Skipped, tc.wantSkipped)
			}
			if got.UsedFallback != tc.wantFallback {
				t.Fatalf("UsedFallback = %v, want %v", got.UsedFallback, tc.wantFallback)
			}
		})
	}
}

func TestParseOCRLanguagesAndReadyLog(t *testing.T) {
	got := parseOCRLanguages(" en-US , zh-Hans ,, zh-Hant , ja ")
	want := []string{"en-US", "zh-Hans", "zh-Hant", "ja"}
	if !slices.Equal(got, want) {
		t.Fatalf("parseOCRLanguages = %v, want %v", got, want)
	}
	if parseOCRLanguages(" , ") != nil {
		t.Fatal("empty list should be nil")
	}

	sel := selectWinOCRLanguage(want, []string{"en-US", "zh-Hans-CN"}, "zh-Hans-CN")
	line := formatWinOCRReadyLog(sel)
	for _, sub := range []string{"using zh-Hans-CN", "available: en-US, zh-Hans-CN", "skipped uninstalled: zh-Hant, ja"} {
		if !strings.Contains(line, sub) {
			t.Fatalf("ready log %q missing %q", line, sub)
		}
	}
}

func TestJoinWinOCRLineWords(t *testing.T) {
	tests := []struct {
		words []string
		want  string
	}{
		{
			words: []string{"Hello", "World", "2026"},
			want:  "Hello World 2026",
		},
		{
			words: []string{"活", "动", "记", "录", "器", "测", "试", "Alma", "OCR"},
			want:  "活动记录器测试 Alma OCR",
		},
		{
			words: []string{"中", "文", "，", "标", "点", "。", "Go", "1.26"},
			want:  "中文，标点。 Go 1.26",
		},
		{
			words: []string{"今", "日", "は", "ア", "ル", "マ", "です"},
			want:  "今日はアルマです",
		},
		{
			words: []string{"한국어", "테스트", "문장"},
			want:  "한국어 테스트 문장",
		},
		{
			words: []string{" ", "foo", "", "bar "},
			want:  "foo bar",
		},
	}
	for _, tc := range tests {
		if got := joinWinOCRLineWords(tc.words); got != tc.want {
			t.Fatalf("joinWinOCRLineWords(%v) = %q, want %q", tc.words, got, tc.want)
		}
	}

	joined := formatWinOCRLines([]string{"  first line ", "", "  ", "活动记录器"})
	if joined != "first line\n活动记录器" {
		t.Fatalf("formatWinOCRLines = %q", joined)
	}
}

func TestWindowsFocusPollWindowTitleAndSnapshots(t *testing.T) {
	type pollItem struct{ app, title string }
	var mu sync.Mutex
	cur := pollItem{app: "Code", title: "recorder.go — alma — Visual Studio Code"}

	h := newHarness(t, func(c *jsonx.Object) {
		c.Set("sensitiveApps", []any{"1Password"})
	}, func(o *Options) {
		o.GOOS = "windows"
		o.OCRFunc = func(context.Context, string, string) (string, error) { return "", nil }
		o.HostShot = func(ctx context.Context, maxWidth int, quality float64) ([]byte, error) {
			p, err := o.Shot(ctx, filepath.Join(t.TempDir(), "win.jpg"), maxWidth, quality, 0)
			if err != nil {
				return nil, err
			}
			return os.ReadFile(p)
		}
		o.FocusWindowPoll = func(context.Context) (string, string, error) {
			mu.Lock()
			defer mu.Unlock()
			return cur.app, cur.title, nil
		}
	})
	h.r.Start()
	h.settle()

	// Initial poll at 500ms opens a session, records app_focus + window_title,
	// and attaches window_title to the app_focus snapshot.
	h.clock.advance(500 * time.Millisecond)
	h.settle()

	snaps := h.rows(`SELECT trigger, app_name, window_title FROM activity_snapshots ORDER BY timestamp, rowid`)
	if len(snaps) != 1 || snaps[0] != "app_focus|Code|recorder.go — alma — Visual Studio Code" {
		t.Fatalf("initial snapshots = %v", snaps)
	}

	// Same app + same title on next poll: no duplicate events.
	h.clock.advance(3 * time.Second)
	h.settle()

	// Same app, different tab/file title: emits window_title event (no new app_focus),
	// and the next heartbeat snapshot carries the updated title.
	mu.Lock()
	cur.title = "ocr_windows.go — alma — Visual Studio Code"
	mu.Unlock()
	h.clock.advance(3 * time.Second)
	h.settle()

	h.scr.set(color.RGBA{80, 120, 200, 255}, image.Rect(0, 0, 500, 300))
	h.clock.advance(120 * time.Second)
	h.settle()

	// Sensitive app suppresses window_title events.
	mu.Lock()
	cur = pollItem{app: "1Password", title: "Production Vault Secret"}
	mu.Unlock()
	h.clock.advance(3 * time.Second)
	h.settle()

	// Screen locked suppresses focus & window_title polling.
	h.r.PowerEvent("lock-screen")
	mu.Lock()
	cur = pollItem{app: "chrome", title: "Locked Screen Title"}
	mu.Unlock()
	h.clock.advance(3 * time.Second)
	h.settle()

	titles := h.rows(`SELECT app_name || '|' || json_extract(data, '$.title') || '|' || json_extract(data, '$.source') FROM activity_events WHERE kind='window_title' ORDER BY timestamp, rowid`)
	wantTitles := []string{
		"Code|recorder.go — alma — Visual Studio Code|window",
		"Code|ocr_windows.go — alma — Visual Studio Code|window",
	}
	if !slices.Equal(titles, wantTitles) {
		t.Fatalf("window_title events = %v, want %v", titles, wantTitles)
	}

	// Verify the updated title landed on the later snapshot too.
	latestTitle := h.rows(`SELECT window_title FROM activity_snapshots ORDER BY timestamp DESC, rowid DESC LIMIT 1`)
	if len(latestTitle) != 1 || latestTitle[0] != "ocr_windows.go — alma — Visual Studio Code" {
		t.Fatalf("latest snapshot window_title = %v", latestTitle)
	}
}

func TestWindowsFocusPollTitleUpdateWhileIdle(t *testing.T) {
	var mu sync.Mutex
	curApp, curTitle := "chrome", "Tab A — GitHub"

	h := newHarness(t, func(c *jsonx.Object) {
		c.Set("idleThresholdMs", 30_000.0)
		c.Set("heartbeatIntervalMs", 120_000.0)
	}, func(o *Options) {
		o.GOOS = "windows"
		o.OCRFunc = func(context.Context, string, string) (string, error) { return "", nil }
		o.HostShot = func(ctx context.Context, maxWidth int, quality float64) ([]byte, error) {
			p, err := o.Shot(ctx, filepath.Join(t.TempDir(), "idle.jpg"), maxWidth, quality, 0)
			if err != nil {
				return nil, err
			}
			return os.ReadFile(p)
		}
		o.FocusWindowPoll = func(context.Context) (string, string, error) {
			mu.Lock()
			defer mu.Unlock()
			return curApp, curTitle, nil
		}
	})
	h.r.Start()
	h.settle()

	// Open initial session with Tab A.
	h.clock.advance(500 * time.Millisecond)
	h.settle()

	// Advance past idle threshold (30s) so the session closes.
	h.clock.advance(35 * time.Second)
	h.settle()
	if n := h.count(`SELECT COUNT(*) FROM activity_sessions WHERE ended_at IS NULL`); n != 0 {
		t.Fatalf("expected session closed after idle, open=%d", n)
	}

	// While idle (no open session), title changes to Tab B.
	mu.Lock()
	curTitle = "Tab B — Discord"
	mu.Unlock()
	h.clock.advance(3 * time.Second)
	h.settle()

	// Next heartbeat opens a new session and MUST store the fresh Tab B title,
	// not the stale Tab A title.
	h.scr.set(color.RGBA{10, 180, 90, 255}, image.Rect(0, 0, 600, 400))
	h.clock.advance(90 * time.Second)
	h.settle()

	latest := h.rows(`SELECT window_title FROM activity_snapshots ORDER BY timestamp DESC, rowid DESC LIMIT 1`)
	if len(latest) != 1 || latest[0] != "Tab B — Discord" {
		t.Fatalf("snapshot after idle got stale window_title %v", latest)
	}
	// Next poll with the open session also records the Tab B window_title event.
	h.clock.advance(3 * time.Second)
	h.settle()
	events := h.rows(`SELECT json_extract(data, '$.title') FROM activity_events WHERE kind='window_title' ORDER BY timestamp, rowid`)
	if !slices.Equal(events, []string{"Tab A — GitHub", "Tab B — Discord"}) {
		t.Fatalf("window_title events = %v", events)
	}
}

func TestWindowsOCRPipeline(t *testing.T) {
	var mu sync.Mutex
	var calls []string
	ocrText := "活动记录器测试 Alma OCR\nsecret token sk-abcdefghijklmnopqrstuvwx"
	var ocrErr error

	h := newHarness(t, func(c *jsonx.Object) {
		c.Set("enableOcr", true)
		c.Set("ocrLanguages", []any{"en-US", "zh-Hans", "zh-Hant", "ja"})
		c.Set("ocrEveryN", 1.0)
	}, func(o *Options) {
		o.GOOS = "windows"
		o.HostShot = func(ctx context.Context, maxWidth int, quality float64) ([]byte, error) {
			p, err := o.Shot(ctx, filepath.Join(t.TempDir(), "ocr.jpg"), maxWidth, quality, 0)
			if err != nil {
				return nil, err
			}
			return os.ReadFile(p)
		}
		o.FocusWindowPoll = func(context.Context) (string, string, error) {
			return "Alma", "Alma — Settings", nil
		}
		o.OCRFunc = func(_ context.Context, imagePath, langs string) (string, error) {
			mu.Lock()
			defer mu.Unlock()
			calls = append(calls, langs+"|"+filepath.Ext(imagePath))
			return ocrText, ocrErr
		}
	})
	h.r.Start()
	h.settle()

	// Poll triggers app_focus + snapshot + OCR.
	h.clock.advance(500 * time.Millisecond)
	h.settle()

	frames := h.rows(`SELECT text FROM activity_ocr_frames ORDER BY created_at, rowid`)
	wantText := "活动记录器测试 Alma OCR\nsecret token [REDACTED:API_KEY]"
	if len(frames) != 1 || frames[0] != wantText {
		t.Fatalf("ocr frames = %v, want [%q]", frames, wantText)
	}
	mu.Lock()
	gotCalls := slices.Clone(calls)
	mu.Unlock()
	if len(gotCalls) != 1 || gotCalls[0] != "en-US,zh-Hans,zh-Hant,ja|.jpg" {
		t.Fatalf("ocr calls = %v", gotCalls)
	}

	// Unchanged heartbeat screen must not run OCR again.
	h.clock.advance(120 * time.Second)
	h.settle()
	if h.count(`SELECT COUNT(*) FROM activity_ocr_frames`) != 1 {
		t.Fatal("unchanged heartbeat ran OCR again")
	}

	// Transient OCR error logs clearly; permanent errWinOCRUnavailable does not spam.
	h.scr.set(color.RGBA{220, 40, 40, 255}, image.Rect(0, 0, 700, 400))
	mu.Lock()
	ocrErr = errors.New("boom transient")
	mu.Unlock()
	h.clock.advance(120 * time.Second)
	h.settle()
	if !h.logged("[ActivityRecorder] OCR error: boom transient") {
		t.Fatalf("transient OCR error not logged: %v", h.logs)
	}

	h.scr.set(color.RGBA{40, 220, 40, 255}, image.Rect(0, 0, 700, 400))
	mu.Lock()
	ocrErr = errWinOCRUnavailable
	mu.Unlock()
	h.clock.advance(120 * time.Second)
	h.settle()
	if h.logged("OCR error: windows OCR unavailable") {
		t.Fatalf("errWinOCRUnavailable should not spam per-frame OCR errors: %v", h.logs)
	}
}
