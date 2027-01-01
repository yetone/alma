package app

// w4_tts.go: the main window's on-device TTS hooks.
//   - TtsDownloadNotifications: model download progress / ready / error
//     toasts, subscribed for the whole session (not only on the Read Aloud
//     settings page).
//   - tts.autoReadReplies: read the reply aloud when the open thread's turn
//     finishes (ChatMessageCard speakOnce on streaming→done).

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// w4TtsDl is one language's download toast state.
type w4TtsDl struct {
	label   string
	percent int
	detail  string
	loading bool
}

type w4TtsHub struct {
	mu     sync.Mutex
	cancel context.CancelFunc
	seq    int // speakOnce's auto-speak:N
}

var w4TtsHubs sync.Map // *App → *w4TtsHub

func (a *App) w4Tts() *w4TtsHub {
	v, _ := w4TtsHubs.LoadOrStore(a, &w4TtsHub{})
	return v.(*w4TtsHub)
}

// w4TtsToastsStart (re)subscribes /api/tts/speech/events for client.
func (a *App) w4TtsToastsStart(client *api.Client) {
	h := a.w4Tts()
	ctx, cancel := context.WithCancel(a.ctx)
	h.mu.Lock()
	if h.cancel != nil {
		h.cancel()
	}
	h.cancel = cancel
	h.mu.Unlock()
	go a2Reconnect(ctx, func() { // EventSource reconnects on a drop
		_ = client.TTSEvents(ctx, func(ev api.TTSEvent) {
			a.update(func() { a.w4TtsHandle(ev) })
		})
	})
}

func w4TtsLabel(lang string) string {
	if lang == "zh" {
		return i18n.T("settings.readAloud.voiceChinese", "Chinese")
	}
	return i18n.T("settings.readAloud.voiceEnglish", "English")
}

func w4Tf(key, fallback string, kv ...string) string {
	s := i18n.T(key, fallback)
	for i := 0; i+1 < len(kv); i += 2 {
		s = strings.ReplaceAll(s, "{{"+kv[i]+"}}", kv[i+1])
	}
	return s
}

func w4TtsBytes(b float64) string {
	if b <= 0 {
		return "0 MB"
	}
	return ttsMB(b)
}

// w4TtsForever is sonner's duration: Infinity.
const w4TtsForever = time.Duration(math.MaxInt64 / 2)

// Keep the original toast until the download ends, even after a swipe
// unmounts it. Looking it up in the live stack on every progress event
// would create a new toast as soon as the user dismissed the first one.
func (a *App) w4TtsProgress(key string, d *w4TtsDl) {
	it := a.w4Downloads[key]
	if it == nil {
		if a.w4Downloads == nil {
			a.w4Downloads = make(map[string]*toastItem)
		}
		it = a.c2PushKeyedMainToast(key, toastPlain, "", "")
		it.left, it.z2W = w4TtsForever, z2TtsToastWidth
		a.w4Downloads[key] = it
	}
	if it.removed.IsZero() {
		it.w4Body = d
	}
}

// w4TtsHandle is TtsDownloadNotifications' handle(event).
func (a *App) w4TtsHandle(ev api.TTSEvent) {
	if ev.Engine != "" { // gc1_tts_engines.go: handleEngine
		a.gc1TtsEngineToast(ev)
		return
	}
	key := "tts-model-download-" + ev.Lang
	label := w4TtsLabel(ev.Lang)
	switch ev.Type {
	case "download-progress":
		total, done := ev.Total, ev.Downloaded
		d := &w4TtsDl{label: label, loading: total > 0 && done >= total}
		if total > 0 {
			d.percent = min(100, int(math.Floor(done/total*100)))
		}
		switch {
		case d.loading:
			d.detail = i18n.T("ttsDownload.preparing", "Preparing the voice for first use…")
		case total > 0:
			d.detail = w4Tf("ttsDownload.progress", "{{downloaded}} of {{total}}", "downloaded", w4TtsBytes(done), "total", w4TtsBytes(total))
			if sp := ttsSpeed(ev.BytesPerSec); sp != "" {
				d.detail += " · " + sp
			}
		default:
			d.detail = i18n.T("ttsDownload.starting", "Starting…")
		}
		a.w4TtsProgress(key, d)
	case "model-ready":
		delete(a.w4Downloads, key)
		it := a.c2PushKeyedMainToast(key, toastSuccess, w4Tf("ttsDownload.ready", "{{label}} voice is ready", "label", label), "")
		it.left, it.w4Body = 3000*time.Millisecond, nil
	case "model-error":
		delete(a.w4Downloads, key)
		it := a.c2PushKeyedMainToast(key, toastError, w4Tf("ttsDownload.failed", "{{label}} voice download failed", "label", label), ev.Message)
		it.left, it.w4Body = 6000*time.Millisecond, nil
	case "model-cancelled":
		delete(a.w4Downloads, key)
		for _, it := range a.toasts {
			if it.c2Key == key && it.removed.IsZero() {
				it.removed = time.Now()
			}
		}
	}
}

type w4PulseKey struct{}

// w4ToastBody draws a download toast's DownloadToast; false when it has
// no custom body. it.h is measured here, as toaster does for its row.
func w4ToastBody(c *ui.Context, p *theme.Palette, it *toastItem, fg, descFg ui.Color, content float32) bool {
	d := it.w4Body
	if d == nil {
		return false
	}
	w := z2ToastW(it) - 2*toastPadding - 2
	col := ui.Column(c).Width(w).Gap(6.5).Opacity(content)
	col.Children(func() {
		// flex justify-between gap-3 text-sm font-medium
		ui.Row(c).Width(w).Gap(9.75).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
			ui.Row(c).Gap(6.5).AlignItems(ui.Center).Shrink(1).Children(func() {
				ic := ui.Icon(c, luLoaderCircle).Size(11.375, 11.375).TextColor(p.Primary).Shrink(0)
				ic.Spinning(msgSpinKey{}, time.Second)
				title := w4Tf("ttsDownload.downloading", "Downloading {{label}} voice", "label", d.label)
				if d.loading {
					title = w4Tf("ttsDownload.loading", "Loading {{label}} voice…", "label", d.label)
				}
				ui.Text(c, title).FontSize(textSm).LineHeight(lhSm).FontWeight(500).TextColor(fg).MaxLines(1)
			})
			if !d.loading {
				ui.Text(c, fmt.Sprintf("%d%%", d.percent)).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).Shrink(0)
			}
		})
		// Progress h-1.5: bg-secondary, the bg-primary indicator; pulsing
		// (animate-pulse: opacity 1 → .5 → 1 over 2s) while loading.
		pct := float32(d.percent)
		if d.loading {
			pct = 100
		}
		bar := ui.Box(c).Width(w).Height(4.875).Radius(999).Background(p.Secondary).Clip()
		bar.Children(func() {
			ind := ui.Box(c).Width(w * pct / 100).Height(4.875).Background(p.Primary)
			if d.loading {
				t := ind.PaintLoop(w4PulseKey{}, 2*time.Second, ui.Linear)
				ind.PaintAlpha(func(pt *ui.Painter) float32 { return 1 - 0.5*float32(math.Sin(float64(t(pt))*math.Pi)) })
			}
		})
		ui.Text(c, d.detail).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground)
	})
	if b := col.Bounds(); b.H > 0 {
		it.h = b.H + toastPadding*2 + 2
	} else if it.h == 0 {
		it.h = toastPadding*2 + 2 + 16.25 + 6.5 + 4.875 + 6.5 + 13
	}
	return true
}

// w4OnEvent is the hook at the top of handleEvent (before the switch, so
// a.generating still holds the previous state).
func (a *App) w4OnEvent(ev api.Event) {
	switch ev.Type {
	case "thread_generating":
		var d struct {
			ID           string `json:"id"`
			IsGenerating bool   `json:"isGenerating"`
			Reason       string `json:"reason"`
		}
		_ = json.Unmarshal(ev.Data, &d)
		if !d.IsGenerating && a.generating[d.ID] && d.Reason != "reset" {
			a.w4AutoRead(d.ID)
		}
	case "remote_host_status":
		a.w4RemoteHostStatus(ev)
	}
}

// w4AutoRead is speakOnce for the last assistant message of the open
// thread, on its streaming→done transition (postmortem/012: never on a
// reset sync).
func (a *App) w4AutoRead(threadID string) {
	if threadID != a.current || !truthy(a.settingAt("tts.autoReadReplies")) || a.client == nil {
		return
	}
	ts := a.states[threadID]
	if ts == nil || ts.data == nil || len(ts.data.Messages) == 0 {
		return
	}
	m := &ts.data.Messages[len(ts.data.Messages)-1]
	if m.Role() != "assistant" {
		return
	}
	text := strings.TrimSpace(n3aPlainText(m))
	if text == "" {
		return
	}
	h := a.w4Tts()
	h.seq++
	a.ttsToggleSpeak(a.ttsPlayer(), fmt.Sprintf("auto-speak:%d", h.seq), text)
}
