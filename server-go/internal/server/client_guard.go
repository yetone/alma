package server

import (
	"net/http"
	"os"
	"strings"

	"github.com/yetone/alma/server-go/internal/httpx"
	"github.com/yetone/alma/server-go/internal/jsonx"
)

const clientRoleHeader = "X-Alma-Client-Role"

var clientBlockedAdminPrefixes = []string{
	"/api/providers",
	"/api/agents",
	"/api/mcp",
	"/api/mcp-servers",
	"/api/skills",
	"/api/hooks",
	"/api/channels",
	"/api/easytier/restart",
	"/api/pix-updates",
	"/api/settings/reset",
}

var clientBlockedSettingsKeys = map[string]bool{
	"agents":          true,
	"providers":       true,
	"mcp":             true,
	"skills":          true,
	"hooks":           true,
	"channels":        true,
	"cron":            true,
	"secrets":         true,
	"memory":          true,
	"websearch":       true,
	"imageGen":        true,
	"toolModel":       true,
	"visionModel":     true,
	"security":        true,
	"permissions":     true,
	"personal":        true,
	"telegram":        true,
	"discord":         true,
	"feishu":          true,
	"lark":            true,
	"weixin":          true,
	"dingtalk":        true,
	"network":         true,
	"defaultModel":    true,
	"chat":            true,
	"advanced":        true,
	"liveTranslation": true,
	"whisper":         true,
	"tts":             true,
	"speech":          true,
	"mobileRelay":     true,
	"chromeRelay":     true,
	"remoteLaunch":    true,
}

func clientReadOnlyAdminEnabled() bool {
	return os.Getenv("ALMA_CLIENT_READONLY_ADMIN") == "1"
}

func isClientReadOnlyBlocked(r *http.Request) bool {
	if !clientReadOnlyAdminEnabled() {
		return false
	}
	if !strings.EqualFold(strings.TrimSpace(r.Header.Get(clientRoleHeader)), "client") {
		return false
	}
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return false
	}
	path := strings.ToLower(strings.TrimSuffix(r.URL.Path, "/"))
	for _, prefix := range clientBlockedAdminPrefixes {
		if path == prefix || strings.HasPrefix(path, prefix+"/") {
			return true
		}
	}
	return false
}

func isClientSettingsWriteBlocked(r *http.Request, incoming *jsonx.Object) bool {
	if !clientReadOnlyAdminEnabled() || incoming == nil {
		return false
	}
	if !strings.EqualFold(strings.TrimSpace(r.Header.Get(clientRoleHeader)), "client") {
		return false
	}
	for _, key := range incoming.Keys() {
		if clientBlockedSettingsKeys[key] {
			return true
		}
	}
	return false
}

func writeClientReadOnlyError(w http.ResponseWriter, r *http.Request) {
	httpx.JSON(w, r, http.StatusForbidden, map[string]any{
		"error": "该配置由服务端统一管理，请在服务端配置模型与智能体",
	})
}
