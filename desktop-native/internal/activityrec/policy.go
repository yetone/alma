package activityrec

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
)

// RouteKind identifies how the GUI client currently reaches the target alma-server.
type RouteKind string

const (
	RouteLocal   RouteKind = "local"
	RouteLan     RouteKind = "lan"
	RouteTailnet RouteKind = "tailnet"
	RouteRelay   RouteKind = "relay"
	RouteOffline RouteKind = "offline"
)

// UploadMode controls what data is sent to the host on a given route.
type UploadMode string

const (
	// ModeTextAndImages uploads local OCR text + window metadata + compressed JPEG screenshot.
	ModeTextAndImages UploadMode = "text_and_images"
	// ModeTextOnly uploads local OCR text + window metadata without screenshot images.
	ModeTextOnly UploadMode = "text_only"
	// ModePause keeps captured items in the local spool queue until a permitted route is active.
	ModePause UploadMode = "pause"
)

// NormalizeUploadMode returns m if valid, else fallback.
func NormalizeUploadMode(m string, fallback UploadMode) UploadMode {
	switch UploadMode(strings.TrimSpace(m)) {
	case ModeTextAndImages:
		return ModeTextAndImages
	case ModeTextOnly:
		return ModeTextOnly
	case ModePause:
		return ModePause
	default:
		return fallback
	}
}

// UploadPolicy configures what to upload over each remote transport route.
type UploadPolicy struct {
	Lan     UploadMode `json:"lan"`
	Tailnet UploadMode `json:"tailnet"`
	Relay   UploadMode `json:"relay"`
}

// DefaultUploadPolicy returns the default per-route policy:
// LAN direct -> OCR text + images; Tailscale -> OCR text only; Relay -> OCR text only.
func DefaultUploadPolicy() UploadPolicy {
	return UploadPolicy{
		Lan:     ModeTextAndImages,
		Tailnet: ModeTextOnly,
		Relay:   ModeTextOnly,
	}
}

// ModeForRoute returns the effective UploadMode for route.
// Local mode always uploads text + images; offline always pauses (spools locally).
func (p UploadPolicy) ModeForRoute(route RouteKind) UploadMode {
	switch route {
	case RouteLocal:
		return ModeTextAndImages
	case RouteLan:
		return NormalizeUploadMode(string(p.Lan), ModeTextAndImages)
	case RouteTailnet:
		return NormalizeUploadMode(string(p.Tailnet), ModeTextOnly)
	case RouteRelay:
		return NormalizeUploadMode(string(p.Relay), ModeTextOnly)
	default:
		return ModePause
	}
}

// Config is the normalized activity recorder configuration read from settings.activityRecorder.
type Config struct {
	Enabled                  bool
	SnapshotDebounceMs       int
	HeartbeatIntervalMs      int
	IdleThresholdMs          int
	TypingPauseMs            int
	VisualCheckIntervalMs    int
	HistogramChangeThreshold float64
	PixelDiffThreshold       float64
	PixelTolerance           int
	EnableOCR                bool
	OCRLanguages             []string
	OCREveryN                int
	OCRRedactRules           []string
	EnableInputMonitor       bool
	SensitiveApps            []string
	JPEGQuality              int
	MaxSpoolBytes            int64
	UploadPolicy             UploadPolicy
}

// DefaultConfig returns sensible defaults aligned with Alma's Activity Recorder.
func DefaultConfig() Config {
	return Config{
		Enabled:                  false,
		SnapshotDebounceMs:       8000,
		HeartbeatIntervalMs:      120_000,
		IdleThresholdMs:          30_000,
		TypingPauseMs:            1200,
		VisualCheckIntervalMs:    12_000,
		HistogramChangeThreshold: 0.05,
		PixelDiffThreshold:       0.02,
		PixelTolerance:           30,
		EnableOCR:                true,
		OCRLanguages:             []string{"en-US", "zh-Hans", "zh-Hant", "ja"},
		OCREveryN:                3,
		EnableInputMonitor:       true,
		SensitiveApps: []string{
			"com.apple.keychainaccess",
			"com.apple.Passwords",
			"com.1password.1password",
			"com.agilebits.onepassword7",
			"com.bitwarden.desktop",
			"com.lastpass.LastPass",
			"com.dashlane.dashlanephonefinal",
		},
		JPEGQuality:   55,
		MaxSpoolBytes: 200 << 20, // 200 MiB local offline spool cap
		UploadPolicy:  DefaultUploadPolicy(),
	}
}

// ParseConfig parses a settings.activityRecorder map into Config.
func ParseConfig(m map[string]any) Config {
	c := DefaultConfig()
	if m == nil {
		return c
	}
	if v, ok := m["enabled"].(bool); ok {
		c.Enabled = v
	}
	if n, ok := asInt(m["snapshotDebounceMs"]); ok && n >= 3000 {
		c.SnapshotDebounceMs = n
	}
	if n, ok := asInt(m["heartbeatIntervalMs"]); ok && n >= 10_000 {
		c.HeartbeatIntervalMs = n
	}
	if n, ok := asInt(m["idleThresholdMs"]); ok && n >= 10_000 {
		c.IdleThresholdMs = n
	}
	if n, ok := asInt(m["typingPauseMs"]); ok && n >= 500 {
		c.TypingPauseMs = n
	}
	if n, ok := asInt(m["visualCheckIntervalMs"]); ok && n >= 0 {
		if n > 0 && n < 5000 {
			n = 5000
		}
		c.VisualCheckIntervalMs = n
	}
	if f, ok := asFloat(m["histogramChangeThreshold"]); ok && f > 0 {
		c.HistogramChangeThreshold = f
	}
	if f, ok := asFloat(m["pixelDiffThreshold"]); ok && f > 0 {
		c.PixelDiffThreshold = f
	}
	if n, ok := asInt(m["pixelTolerance"]); ok && n > 0 {
		c.PixelTolerance = n
	}
	if v, ok := m["enableOcr"].(bool); ok {
		c.EnableOCR = v
	}
	if v, ok := m["enableInputMonitor"].(bool); ok {
		c.EnableInputMonitor = v
	}
	if list := asStringSlice(m["ocrLanguages"]); len(list) > 0 {
		c.OCRLanguages = list
	}
	if n, ok := asInt(m["ocrEveryN"]); ok && n >= 1 {
		c.OCREveryN = n
	}
	if list := asStringSlice(m["ocrRedactRules"]); len(list) > 0 {
		c.OCRRedactRules = list
	}
	if list := asStringSlice(m["sensitiveApps"]); list != nil {
		c.SensitiveApps = list
	}
	if n, ok := asInt(m["jpegQuality"]); ok {
		if n < 30 {
			n = 30
		}
		if n > 95 {
			n = 95
		}
		c.JPEGQuality = n
	}
	if up, ok := m["remoteUpload"].(map[string]any); ok {
		if s, ok := up["lan"].(string); ok {
			c.UploadPolicy.Lan = NormalizeUploadMode(s, c.UploadPolicy.Lan)
		}
		if s, ok := up["tailnet"].(string); ok {
			c.UploadPolicy.Tailnet = NormalizeUploadMode(s, c.UploadPolicy.Tailnet)
		}
		if s, ok := up["relay"].(string); ok {
			c.UploadPolicy.Relay = NormalizeUploadMode(s, c.UploadPolicy.Relay)
		}
	}
	return c
}

// IsSensitive reports whether bundleID or appName matches any configured sensitiveApps entry.
func (c Config) IsSensitive(bundleID, appName string) bool {
	b := strings.ToLower(strings.TrimSpace(bundleID))
	a := strings.ToLower(strings.TrimSpace(appName))
	if b == "" && a == "" {
		return false
	}
	for _, s := range c.SensitiveApps {
		s = strings.ToLower(strings.TrimSpace(s))
		if s == "" {
			continue
		}
		if b != "" && (b == s || strings.Contains(b, s)) {
			return true
		}
		if a != "" && (a == s || strings.Contains(a, s)) {
			return true
		}
	}
	return false
}

// RedactText applies built-in PII redaction plus any user regex rules.
func (c Config) RedactText(text string) string {
	if text == "" {
		return ""
	}
	out, ok := redact(text, c.OCRRedactRules)
	if !ok {
		return ""
	}
	return out
}

func asFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	}
	return 0, false
}

func asInt(v any) (int, bool) {
	f, ok := asFloat(v)
	if !ok {
		return 0, false
	}
	return int(f), true
}

func asStringSlice(v any) []string {
	switch l := v.(type) {
	case []string:
		out := make([]string, 0, len(l))
		for _, s := range l {
			if s = strings.TrimSpace(s); s != "" {
				out = append(out, s)
			}
		}
		return out
	case []any:
		out := make([]string, 0, len(l))
		for _, item := range l {
			if s, ok := item.(string); ok {
				if s = strings.TrimSpace(s); s != "" {
					out = append(out, s)
				}
			}
		}
		return out
	}
	return nil
}

// randomUUID returns a v4 UUID string.
func randomUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	h := hex.EncodeToString(b[:])
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

// LoadOrCreateDeviceID persists a stable per-machine device ID under dir.
func LoadOrCreateDeviceID(dir string) string {
	host, _ := os.Hostname()
	host = sanitizeHost(host)
	if dir == "" {
		return host + "-" + randomUUID()[:8]
	}
	path := filepath.Join(dir, "activity-device-id")
	if b, err := os.ReadFile(path); err == nil {
		if id := strings.TrimSpace(string(b)); id != "" {
			return id
		}
	}
	id := host + "-" + randomUUID()[:8]
	_ = os.MkdirAll(dir, 0o755)
	_ = os.WriteFile(path, []byte(id+"\n"), 0o600)
	return id
}

func sanitizeHost(h string) string {
	h = strings.TrimSuffix(strings.TrimSpace(h), ".local")
	var b strings.Builder
	for i := 0; i < len(h) && b.Len() < 32; i++ {
		c := h[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' {
			b.WriteByte(c)
		} else {
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return "client"
	}
	return strings.ToLower(out)
}
