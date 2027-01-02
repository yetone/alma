package quotas

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

type codexProviderCfg struct {
	requiresOpenAIAuth bool
	baseURL            string
	envKey             string
}

// codexOwnProviders returns custom model_provider names declared in
// <home>/config.toml that still authenticate against the user's OpenAI/ChatGPT
// login (requires_openai_auth = true, no env_key override, and either no
// base_url or an official OpenAI/ChatGPT HTTPS endpoint).
func codexOwnProviders(home string) map[string]bool {
	if home == "" {
		return nil
	}
	data, err := os.ReadFile(filepath.Join(home, "config.toml"))
	if err != nil {
		return nil
	}
	return parseCodexOwnProviders(string(data))
}

func parseCodexOwnProviders(tomlText string) map[string]bool {
	providers := map[string]*codexProviderCfg{}
	entry := func(name string) *codexProviderCfg {
		cfg := providers[name]
		if cfg == nil {
			cfg = &codexProviderCfg{}
			providers[name] = cfg
		}
		return cfg
	}
	applyField := func(name, field, val string) {
		if name == "" {
			return
		}
		cfg := entry(name)
		switch field {
		case "requires_openai_auth":
			if b, ok := parseTomlBool(val); ok {
				cfg.requiresOpenAIAuth = b
			}
		case "base_url":
			if s, ok := parseTomlString(val); ok {
				cfg.baseURL = s
			}
		case "env_key":
			if s, ok := parseTomlString(val); ok {
				cfg.envKey = s
			}
		}
	}

	var section []string
	for _, rawLine := range strings.Split(tomlText, "\n") {
		line := strings.TrimSpace(stripTomlComment(rawLine))
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "[[") {
			section = []string{"\x00"}
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			section = splitTomlKeyPath(line[1 : len(line)-1])
			continue
		}
		keyPart, valPart, ok := splitTomlAssign(line)
		if !ok {
			continue
		}
		keySegs := splitTomlKeyPath(keyPart)
		if len(keySegs) == 0 {
			continue
		}
		full := make([]string, 0, len(section)+len(keySegs))
		full = append(full, section...)
		full = append(full, keySegs...)
		if len(full) < 2 || full[0] != "model_providers" {
			continue
		}
		if len(full) == 2 && strings.HasPrefix(valPart, "{") && strings.HasSuffix(valPart, "}") {
			for _, item := range splitTomlInlineItems(valPart[1 : len(valPart)-1]) {
				ik, iv, ok := splitTomlAssign(item)
				if !ok {
					continue
				}
				isegs := splitTomlKeyPath(ik)
				if len(isegs) == 1 {
					applyField(full[1], isegs[0], iv)
				}
			}
			continue
		}
		if len(full) == 3 {
			applyField(full[1], full[2], valPart)
		}
	}

	var own map[string]bool
	for name, cfg := range providers {
		if cfg.requiresOpenAIAuth && strings.TrimSpace(cfg.envKey) == "" && codexIsOpenAIBaseURL(cfg.baseURL) {
			if own == nil {
				own = map[string]bool{}
			}
			own[name] = true
		}
	}
	return own
}

func codexIsOpenAIBaseURL(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return true
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || !strings.EqualFold(parsed.Scheme, "https") || parsed.User != nil || parsed.Opaque != "" {
		return false
	}
	switch strings.ToLower(parsed.Hostname()) {
	case "api.openai.com", "chatgpt.com", "chat.openai.com":
		return true
	}
	return false
}

func stripTomlComment(line string) string {
	var quote byte
	escaped := false
	for idx := 0; idx < len(line); idx++ {
		ch := line[idx]
		if escaped {
			escaped = false
			continue
		}
		if quote == '"' && ch == '\\' {
			escaped = true
			continue
		}
		if quote != 0 {
			if ch == quote {
				quote = 0
			}
			continue
		}
		if ch == '"' || ch == '\'' {
			quote = ch
			continue
		}
		if ch == '#' {
			return line[:idx]
		}
	}
	return line
}

func splitTomlAssign(line string) (key, val string, ok bool) {
	var quote byte
	escaped := false
	for idx := 0; idx < len(line); idx++ {
		ch := line[idx]
		if escaped {
			escaped = false
			continue
		}
		if quote == '"' && ch == '\\' {
			escaped = true
			continue
		}
		if quote != 0 {
			if ch == quote {
				quote = 0
			}
			continue
		}
		if ch == '"' || ch == '\'' {
			quote = ch
			continue
		}
		if ch == '=' {
			return strings.TrimSpace(line[:idx]), strings.TrimSpace(line[idx+1:]), true
		}
	}
	return "", "", false
}

func splitTomlKeyPath(path string) []string {
	var parts []string
	var cur strings.Builder
	var quote byte
	escaped := false
	hasQuoted := false
	flush := func() {
		seg := cur.String()
		if !hasQuoted {
			seg = strings.TrimSpace(seg)
		}
		parts = append(parts, seg)
		cur.Reset()
		hasQuoted = false
	}
	for idx := 0; idx < len(path); idx++ {
		ch := path[idx]
		if escaped {
			cur.WriteByte(ch)
			escaped = false
			continue
		}
		if quote == '"' && ch == '\\' {
			escaped = true
			continue
		}
		if quote != 0 {
			if ch == quote {
				quote = 0
			} else {
				cur.WriteByte(ch)
			}
			continue
		}
		if ch == '"' || ch == '\'' {
			quote = ch
			hasQuoted = true
			continue
		}
		if ch == '.' {
			flush()
			continue
		}
		if !hasQuoted {
			cur.WriteByte(ch)
		}
	}
	flush()
	return parts
}

func splitTomlInlineItems(body string) []string {
	var items []string
	var quote byte
	escaped := false
	depth := 0
	start := 0
	for idx := 0; idx < len(body); idx++ {
		ch := body[idx]
		if escaped {
			escaped = false
			continue
		}
		if quote == '"' && ch == '\\' {
			escaped = true
			continue
		}
		if quote != 0 {
			if ch == quote {
				quote = 0
			}
			continue
		}
		switch ch {
		case '"', '\'':
			quote = ch
		case '{', '[':
			depth++
		case '}', ']':
			if depth > 0 {
				depth--
			}
		case ',':
			if depth == 0 {
				items = append(items, strings.TrimSpace(body[start:idx]))
				start = idx + 1
			}
		}
	}
	if tail := strings.TrimSpace(body[start:]); tail != "" {
		items = append(items, tail)
	}
	return items
}

func parseTomlBool(raw string) (bool, bool) {
	switch strings.TrimSpace(raw) {
	case "true":
		return true, true
	case "false":
		return false, true
	}
	return false, false
}

func parseTomlString(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if len(trimmed) < 2 {
		return "", false
	}
	quote := trimmed[0]
	if (quote != '"' && quote != '\'') || trimmed[len(trimmed)-1] != quote {
		return "", false
	}
	inner := trimmed[1 : len(trimmed)-1]
	if quote == '\'' {
		return inner, true
	}
	var out strings.Builder
	for idx := 0; idx < len(inner); idx++ {
		if inner[idx] == '\\' && idx+1 < len(inner) {
			idx++
			switch inner[idx] {
			case 'n':
				out.WriteByte('\n')
			case 'r':
				out.WriteByte('\r')
			case 't':
				out.WriteByte('\t')
			default:
				out.WriteByte(inner[idx])
			}
			continue
		}
		out.WriteByte(inner[idx])
	}
	return out.String(), true
}
