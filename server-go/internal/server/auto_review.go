package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/yetone/alma/server-go/internal/devices"
)

type pixAutoReviewRule struct {
	ID     string `json:"id"`
	Text   string `json:"text"`
	Action string `json:"action"` // "ask" | "allow"
}

func defaultAutoReviewRules() []pixAutoReviewRule {
	return []pixAutoReviewRule{
		{ID: "ar-ext-msg", Text: "发送外部邮件或 IM 消息", Action: "ask"},
		{ID: "ar-billing", Text: "购物、付款或变更账单信息", Action: "ask"},
		{ID: "ar-delete", Text: "删除文件或对外分享文件", Action: "ask"},
	}
}

func parseAutoReviewFromSettingsJSON(raw string) (enabled bool, rules []pixAutoReviewRule) {
	if strings.TrimSpace(raw) == "" {
		return true, defaultAutoReviewRules()
	}
	var root struct {
		UI struct {
			AutoReview *struct {
				Enabled *bool               `json:"enabled"`
				Rules   []pixAutoReviewRule `json:"rules"`
			} `json:"autoReview"`
		} `json:"ui"`
	}
	if err := json.Unmarshal([]byte(raw), &root); err != nil || root.UI.AutoReview == nil {
		return true, defaultAutoReviewRules()
	}
	ar := root.UI.AutoReview
	enabled = true
	if ar.Enabled != nil {
		enabled = *ar.Enabled
	}
	if ar.Rules == nil {
		return enabled, defaultAutoReviewRules()
	}
	out := make([]pixAutoReviewRule, 0, len(ar.Rules))
	for _, r := range ar.Rules {
		txt := strings.TrimSpace(r.Text)
		if txt == "" {
			continue
		}
		act := "ask"
		if r.Action == "allow" {
			act = "allow"
		}
		out = append(out, pixAutoReviewRule{ID: r.ID, Text: txt, Action: act})
	}
	return enabled, out
}

func (s *Server) autoReviewPromptBlock(ctx context.Context) string {
	db := s.DB()
	if db == nil {
		return ""
	}
	var raw string
	_ = db.QueryRowContext(ctx, `SELECT settings_data FROM app_settings WHERE id = 'default'`).Scan(&raw)
	enabled, rules := parseAutoReviewFromSettingsJSON(raw)
	if !enabled || len(rules) == 0 {
		return ""
	}
	var askLines, allowLines []string
	for _, r := range rules {
		if r.Action == "allow" {
			allowLines = append(allowLines, "- "+r.Text)
		} else {
			askLines = append(askLines, "- "+r.Text)
		}
	}
	var b strings.Builder
	b.WriteString("AUTO-REVIEW PERSONAL RULES (enforced across devices; when rules conflict, ASK FIRST always wins):")
	if len(askLines) > 0 {
		b.WriteString("\nASK FIRST — stop before acting, present the exact reviewable draft/target/parameters, and wait for explicit user approval:\n")
		b.WriteString(strings.Join(askLines, "\n"))
	}
	if len(allowLines) > 0 {
		b.WriteString("\nALWAYS ALLOW — may proceed directly unless an ASK FIRST rule applies:\n")
		b.WriteString(strings.Join(allowLines, "\n"))
	}
	return b.String()
}

func (s *Server) vaultMetadataPromptBlock(ctx context.Context) string {
	return s.vaultMetadataPromptBlockForAccount(ctx, "")
}

func (s *Server) vaultMetadataPromptBlockForAccount(ctx context.Context, accountID string) string {
	db := s.DB()
	if db == nil {
		return ""
	}
	var rows *sql.Rows
	var err error
	if accountID != "" {
		rows, err = db.QueryContext(ctx, `SELECT "name", COALESCE("note", ''), COALESCE("env", 0) FROM "secrets" WHERE "account_id" = ? ORDER BY "name" LIMIT 50`, accountID)
	} else {
		rows, err = db.QueryContext(ctx, `SELECT "name", COALESCE("note", ''), COALESCE("env", 0) FROM "secrets" ORDER BY "name" LIMIT 50`)
	}
	if err != nil {
		return ""
	}
	defer rows.Close()
	var lines []string
	for rows.Next() {
		var name, note string
		var env int
		if err := rows.Scan(&name, &note, &env); err != nil || strings.TrimSpace(name) == "" {
			continue
		}
		desc := formatVaultMetaLine(name, note, env != 0)
		lines = append(lines, "- "+desc)
	}
	if len(lines) == 0 {
		return ""
	}
	return "VAULT CREDENTIALS AVAILABLE (write-only encrypted; secret values are never shown in chat — reference API keys via $NAME when env-injected, and never ask the user to paste passwords here):\n" + strings.Join(lines, "\n")
}

func formatVaultMetaLine(name, note string, env bool) string {
	switch {
	case strings.HasPrefix(note, "vault:login|"):
		parts := strings.SplitN(strings.TrimPrefix(note, "vault:login|"), "|", 3)
		site := parts[0]
		user := ""
		if len(parts) > 1 {
			user = parts[1]
		}
		if user != "" {
			return fmt.Sprintf("[Login] %s (%s) — key %s", site, user, name)
		}
		return fmt.Sprintf("[Login] %s — key %s", site, name)
	case strings.HasPrefix(note, "vault:contact|"):
		label := strings.TrimPrefix(note, "vault:contact|")
		return fmt.Sprintf("[Contact] %s — key %s", label, name)
	default:
		tag := "secret"
		if env {
			tag = "env $" + name
		}
		if strings.TrimSpace(note) != "" {
			return fmt.Sprintf("%s (%s): %s", name, tag, strings.TrimSpace(note))
		}
		return fmt.Sprintf("%s (%s)", name, tag)
	}
}

func pixPagesPromptBlock(memDir string) string {
	if strings.TrimSpace(memDir) == "" {
		return ""
	}
	pagesDir := filepath.Join(memDir, "pages")
	return "PERSISTENT PAGES — When the user asks for a reusable report, tracker, or dashboard, save it as a Markdown file under " + pagesDir + "/<slug>.md (lowercase slug, up to 64 chars). Optionally include `<!-- routine: <jobId> -->` to link a scheduled Routine. Files there appear automatically in the user's 成果与页面 (Pages) tab."
}

func pixVNCBrowserPromptBlock() string {
	return "LIVE SHARED BROWSER (VNC TAKEOVER) — Your account's persistent Chromium browser can be opened via `POST http://127.0.0.1:23010/api/vnc/navigate` with header `-H \"X-Alma-Turn-Token: $ALMA_TURN_TOKEN\"` and JSON `{\"url\":\"https://...\"}` (the response includes your account's `cdpAddr` for automation). Whenever a website requires login, 2FA, or a CAPTCHA/anti-bot check, stop and ask the user to click 「浏览器 → 接管控制」 in Pix to complete it manually (never attempt to bypass CAPTCHAs)."
}

func pixDevicesPromptBlock(devs []devices.Device) string {
	var b strings.Builder
	b.WriteString("USER COMPUTERS (CROSS-DEVICE EXECUTION) — You can inspect this account's connected desktop devices via `GET http://127.0.0.1:23010/api/devices` with header `-H \"X-Alma-Turn-Token: $ALMA_TURN_TOKEN\"` and run commands on an online computer via `POST http://127.0.0.1:23010/api/devices/exec` with `-H \"X-Alma-Turn-Token: $ALMA_TURN_TOKEN\"` and JSON `{\"device\":\"<name or id>\",\"command\":\"...\",\"cwd\":\"...\",\"requestedBy\":\"bot:<your name>\"}`. Devices with policy `ask` wait for the user's approval across any connected device; `always` runs immediately; `never` returns 403. When a user desktop has traffic routing enabled, your browser automatically routes egress through the egress proxy (CLI tools can pass `--proxy http://127.0.0.1:23015`).")
	if summary := devices.PromptSummary(devs); summary != "" {
		b.WriteString("\nKnown devices:\n")
		b.WriteString(summary)
	}
	return b.String()
}
