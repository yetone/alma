package toolapproval

import (
	"database/sql"
	"encoding/json"
	"strings"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

type autoReviewRule struct {
	ID     string `json:"id"`
	Text   string `json:"text"`
	Action string `json:"action"` // "ask" | "allow"
}

func defaultAutoReviewRules() []autoReviewRule {
	return []autoReviewRule{
		{ID: "ar-ext-msg", Text: "发送外部邮件或 IM 消息", Action: "ask"},
		{ID: "ar-billing", Text: "购物、付款或变更账单信息", Action: "ask"},
		{ID: "ar-delete", Text: "删除文件或对外分享文件", Action: "ask"},
	}
}

func autoReviewConfig(settings *jsonx.Object) (bool, []autoReviewRule) {
	if settings == nil {
		return true, defaultAutoReviewRules()
	}
	uiObj, ok := jsonx.AsObject(settings.Val("ui"))
	if !ok {
		return true, defaultAutoReviewRules()
	}
	arObj, ok := jsonx.AsObject(uiObj.Val("autoReview"))
	if !ok {
		return true, defaultAutoReviewRules()
	}
	var parsed struct {
		Enabled *bool            `json:"enabled"`
		Rules   []autoReviewRule `json:"rules"`
	}
	if err := json.Unmarshal([]byte(jsonx.MarshalString(arObj)), &parsed); err != nil {
		return true, defaultAutoReviewRules()
	}
	enabled := true
	if parsed.Enabled != nil {
		enabled = *parsed.Enabled
	}
	if parsed.Rules == nil {
		return enabled, defaultAutoReviewRules()
	}
	return enabled, parsed.Rules
}

func autoReviewOn(db *sql.DB) bool {
	on, _ := autoReviewConfig(storedSettings(db))
	return on
}

func inputSummaryText(in Input) string {
	var parts []string
	for _, k := range []string{"title", "description", "source"} {
		if s, ok := in.val(k).(string); ok && strings.TrimSpace(s) != "" {
			parts = append(parts, s)
		}
	}
	if meta := in.metadata(); meta != nil {
		for _, k := range []string{"command", "toolName", "kind", "description"} {
			if s, ok := meta.Val(k).(string); ok && strings.TrimSpace(s) != "" {
				parts = append(parts, s)
			}
		}
	}
	return strings.ToLower(strings.Join(parts, " "))
}

var autoReviewCategoryKeywords = []struct {
	ruleHints []string
	cmdHints  []string
}{
	{
		ruleHints: []string{"删除", "分享", "delete", "remove", "share"},
		cmdHints:  []string{"rm ", "rm\t", "unlink", "rmdir", "shred", "chmod ", "chown ", "scp ", "rsync ", "curl -f", "curl -x post"},
	},
	{
		ruleHints: []string{"邮件", "im", "slack", "飞书", "微信", "mail", "email", "send", "message"},
		cmdHints:  []string{"sendmail", "mail ", "smtp", "alimail", "m365mail", "slack", "feishu", "lark", "weixin", "telegram", "discord"},
	},
	{
		ruleHints: []string{"购物", "付款", "账单", "pay", "billing", "purchase", "checkout"},
		cmdHints:  []string{"stripe", "checkout", "billing", "invoice", "purchase", "payment"},
	},
	{
		ruleHints: []string{"生产", "部署", "deploy", "prod"},
		cmdHints:  []string{"deploy", "kubectl", "terraform", "docker push", "git push --force", "git push -f", "npm publish"},
	},
}

func autoReviewMatchesAsk(in Input, rules []autoReviewRule, keys []string) bool {
	if !modeRuns(ModeAuto, keys) && len(keys) > 0 {
		return true
	}
	summary := inputSummaryText(in)
	if summary == "" {
		return false
	}
	for _, r := range rules {
		if r.Action != "ask" {
			continue
		}
		rLower := strings.ToLower(strings.TrimSpace(r.Text))
		if rLower == "" {
			continue
		}
		for _, cat := range autoReviewCategoryKeywords {
			matchedRule := false
			for _, h := range cat.ruleHints {
				if strings.Contains(rLower, h) {
					matchedRule = true
					break
				}
			}
			if !matchedRule {
				continue
			}
			for _, ch := range cat.cmdHints {
				if strings.Contains(summary, ch) {
					return true
				}
			}
		}
		for _, tok := range strings.Fields(rLower) {
			if len(tok) >= 4 && strings.Contains(summary, tok) {
				return true
			}
		}
	}
	return false
}
