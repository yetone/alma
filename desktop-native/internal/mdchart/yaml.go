package mdchart

import (
	"encoding/json"
	"strconv"
	"strings"
)

// decode parses JSON, falling back to a small YAML subset supporting block
// maps and lists, flow collections, comments, quoted strings and scalars.
func decode(src string) (any, bool) {
	var v any
	if json.Unmarshal([]byte(src), &v) == nil {
		return v, true
	}
	lines, ok := yamlLines(src)
	if !ok || len(lines) == 0 {
		return nil, false
	}
	i := 0
	v, ok = yamlBlock(lines, &i, lines[0].indent)
	if !ok || i != len(lines) {
		return nil, false
	}
	return v, true
}

type yamlLine struct {
	indent int
	text   string
}

func yamlLines(src string) ([]yamlLine, bool) {
	var out []yamlLine
	for _, raw := range strings.Split(strings.ReplaceAll(src, "\r\n", "\n"), "\n") {
		line := strings.TrimRight(stripComment(raw), " \t")
		if strings.TrimSpace(line) == "" {
			continue
		}
		indent, i := 0, 0
		for ; i < len(line) && (line[i] == ' ' || line[i] == '\t'); i++ {
			if line[i] == ' ' {
				indent++
			} else {
				indent += 2
			}
		}
		text := line[i:]
		if text == "---" || text == "..." {
			continue
		}
		if strings.Contains(text, "\t") {
			return nil, false
		}
		out = append(out, yamlLine{indent: indent, text: text})
	}
	return out, true
}

func stripComment(s string) string {
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quote != 0:
			if c == '\\' && quote == '"' {
				i++
			} else if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '#' && (i == 0 || s[i-1] == ' ' || s[i-1] == '\t'):
			return s[:i]
		}
	}
	return s
}

func isItem(text string) bool {
	return text == "-" || strings.HasPrefix(text, "- ")
}

func yamlBlock(lines []yamlLine, idx *int, indent int) (any, bool) {
	if *idx >= len(lines) || lines[*idx].indent < indent {
		return nil, false
	}
	if isItem(lines[*idx].text) {
		return yamlList(lines, idx, indent)
	}
	return yamlMap(lines, idx, indent)
}

// yamlEntry parses a scalar/flow value, or a nested block when val is empty.
func yamlEntry(lines []yamlLine, idx *int, indent int, val string) (any, bool) {
	if val != "" {
		return yamlValue(val)
	}
	if *idx < len(lines) && lines[*idx].indent > indent {
		return yamlBlock(lines, idx, lines[*idx].indent)
	}
	return nil, true
}

func yamlMap(lines []yamlLine, idx *int, indent int) (any, bool) {
	m := map[string]any{}
	for *idx < len(lines) && lines[*idx].indent == indent && !isItem(lines[*idx].text) {
		key, val, ok := splitKey(lines[*idx].text, true)
		if !ok {
			return nil, false
		}
		*idx++
		v, ok := yamlEntry(lines, idx, indent, val)
		if !ok {
			return nil, false
		}
		m[key] = v
	}
	return m, true
}

func yamlList(lines []yamlLine, idx *int, indent int) (any, bool) {
	var out []any
	for *idx < len(lines) && lines[*idx].indent == indent && isItem(lines[*idx].text) {
		rest := strings.TrimSpace(lines[*idx].text[1:])
		*idx++
		if rest == "" {
			v, ok := yamlEntry(lines, idx, indent, "")
			if !ok {
				return nil, false
			}
			out = append(out, v)
			continue
		}
		if key, val, ok := splitKey(rest, true); ok {
			m := map[string]any{}
			v, ok := yamlEntry(lines, idx, indent, val)
			if !ok {
				return nil, false
			}
			m[key] = v
			if *idx < len(lines) && lines[*idx].indent > indent {
				v, ok := yamlBlock(lines, idx, lines[*idx].indent)
				if !ok {
					return nil, false
				}
				if mm, ok := v.(map[string]any); ok {
					for k, x := range mm {
						m[k] = x
					}
				}
			}
			out = append(out, m)
			continue
		}
		v, ok := yamlValue(rest)
		if !ok {
			return nil, false
		}
		out = append(out, v)
	}
	return out, true
}

func yamlValue(s string) (any, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, true
	}
	if s[0] == '[' || s[0] == '{' {
		return yamlFlow(s)
	}
	return yamlScalar(s), true
}

func yamlScalar(s string) any {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && (s[0] == '"' || s[0] == '\'') && s[len(s)-1] == s[0] {
		return unquote(s)
	}
	switch strings.ToLower(s) {
	case "true":
		return true
	case "false":
		return false
	case "null", "~":
		return nil
	}
	if n, err := strconv.ParseFloat(s, 64); err == nil {
		return n
	}
	return s
}

var unescaper = strings.NewReplacer(`\"`, `"`, `\\`, `\`, `\n`, "\n")

func unquote(s string) string {
	if len(s) >= 2 && (s[0] == '"' || s[0] == '\'') && s[len(s)-1] == s[0] {
		s = s[1 : len(s)-1]
		if strings.Contains(s, `\"`) || strings.Contains(s, `\\`) || strings.Contains(s, `\n`) {
			s = unescaper.Replace(s)
		}
	}
	return s
}

func yamlFlow(s string) (any, bool) {
	s = strings.TrimSpace(s)
	if len(s) < 2 {
		return nil, false
	}
	switch s[0] {
	case '[':
		if s[len(s)-1] != ']' {
			return nil, false
		}
		out := []any{}
		for _, part := range flowSplit(strings.TrimSpace(s[1 : len(s)-1])) {
			v, ok := yamlValue(part)
			if !ok {
				return nil, false
			}
			out = append(out, v)
		}
		return out, true
	case '{':
		if s[len(s)-1] != '}' {
			return nil, false
		}
		out := map[string]any{}
		for _, part := range flowSplit(strings.TrimSpace(s[1 : len(s)-1])) {
			key, val, ok := splitKey(part, false)
			if !ok {
				return nil, false
			}
			v, ok := yamlValue(val)
			if !ok {
				return nil, false
			}
			out[key] = v
		}
		return out, true
	}
	return nil, false
}

// splitKey splits "key: value"; spaced requires a blank or end after the
// colon (block context), while flow context accepts any colon.
func splitKey(s string, spaced bool) (string, string, bool) {
	i := findTop(s, ':', spaced)
	if i < 0 {
		return "", "", false
	}
	key := unquote(strings.TrimSpace(s[:i]))
	if key == "" {
		return "", "", false
	}
	return key, strings.TrimSpace(s[i+1:]), true
}

func flowSplit(s string) []string {
	if s == "" {
		return nil
	}
	var out []string
	for {
		i := findTop(s, ',', false)
		if i < 0 {
			return append(out, strings.TrimSpace(s))
		}
		out = append(out, strings.TrimSpace(s[:i]))
		s = s[i+1:]
	}
}

// findTop returns the first sep outside quotes and brackets. When spaced is
// true, sep must be followed by a blank or the end of the string.
func findTop(s string, sep byte, spaced bool) int {
	var quote byte
	depth := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			if c == '\\' && quote == '"' {
				i++
			} else if c == quote {
				quote = 0
			}
			continue
		}
		switch c {
		case '"', '\'':
			quote = c
		case '[', '{':
			depth++
		case ']', '}':
			depth--
		default:
			if depth == 0 && c == sep && (!spaced || i+1 == len(s) || s[i+1] == ' ' || s[i+1] == '\t') {
				return i
			}
		}
	}
	return -1
}
