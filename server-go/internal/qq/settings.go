package qq

import (
	"strings"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

const (
	defaultStreamThrottleMS = 500
	minStreamThrottleMS     = 300
)

// Settings is settings.qq in Alma's app_settings JSON.
type Settings struct {
	Enabled          bool
	AppID            string
	AppSecret        string
	StreamingEnabled bool
	StreamThrottleMS int
	DefaultModel     string
	AllowlistOnly    bool
	AllowedUserIDs   []string
	AllowedChatIDs   []string
}

// ReadSettings parses settings.qq with safe defaults:
//   - StreamingEnabled defaults to true (C2C only)
//   - StreamThrottleMS defaults to 500 and is clamped to >= 300
func ReadSettings(st *jsonx.Object) Settings {
	q := sub(st, "qq")
	s := Settings{
		Enabled:          q.Val("enabled") == true,
		AppID:            strings.TrimSpace(str(q.Val("appId"))),
		AppSecret:        strings.TrimSpace(str(q.Val("appSecret"))),
		StreamingEnabled: true,
		StreamThrottleMS: defaultStreamThrottleMS,
		DefaultModel:     strings.TrimSpace(str(q.Val("defaultModel"))),
		AllowlistOnly:    q.Val("allowlistOnly") == true,
		AllowedUserIDs:   strSlice(q.Val("allowedUserIds")),
		AllowedChatIDs:   strSlice(q.Val("allowedChatIds")),
	}
	if v := q.Val("streamingEnabled"); v != nil {
		s.StreamingEnabled = v == true
	}
	if n, ok := asInt(q.Val("streamThrottleMs")); ok && n > 0 {
		s.StreamThrottleMS = max(n, minStreamThrottleMS)
	}
	return s
}

func sub(o *jsonx.Object, key string) *jsonx.Object {
	if o == nil {
		return nil
	}
	c, _ := jsonx.AsObject(o.Val(key))
	return c
}

func str(v any) string {
	s, _ := v.(string)
	return s
}

func asInt(v any) (int, bool) {
	switch n := v.(type) {
	case float64:
		return int(n), true
	case int:
		return n, true
	case int64:
		return int(n), true
	default:
		return 0, false
	}
}

func strSlice(v any) []string {
	arr, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(arr))
	for _, item := range arr {
		if s := strings.TrimSpace(str(item)); s != "" {
			out = append(out, s)
		}
	}
	return out
}
