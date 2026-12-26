package mdmesh

import "strings"

// sceneTok is one token from sceneLex.
type sceneTok struct {
	kind byte // 'w' word, 's' string, 'p' punct, 'e' eof
	text string
}

func sceneLex(src, punct string, allowAt bool) []sceneTok {
	delim := " \t\n\r#\"" + punct
	var out []sceneTok
	for i := 0; i < len(src); {
		c := src[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			i++
		case c == '#':
			for i < len(src) && src[i] != '\n' {
				i++
			}
		case c == '"':
			i++
			var sb strings.Builder
			for i < len(src) && src[i] != '"' {
				if src[i] == '\\' && i+1 < len(src) {
					i++
				}
				sb.WriteByte(src[i])
				i++
			}
			if i < len(src) {
				i++
			}
			out = append(out, sceneTok{'s', sb.String()})
		case allowAt && c == '@':
			i++
			j := i
			for i < len(src) && src[i] != '@' {
				i++
			}
			out = append(out, sceneTok{'s', src[j:i]})
			if i < len(src) {
				i++
			}
		case strings.IndexByte(punct, c) >= 0:
			out = append(out, sceneTok{'p', string(c)})
			i++
		default:
			j := i
			for j < len(src) && strings.IndexByte(delim, src[j]) < 0 && (!allowAt || src[j] != '@') {
				j++
			}
			out = append(out, sceneTok{'w', src[i:j]})
			i = j
		}
	}
	return append(out, sceneTok{'e', ""})
}

func skipBalanced(toks []sceneTok, at *int, open, close string) {
	depth := 0
	for {
		t := toks[*at]
		if t.kind == 'e' {
			return
		}
		(*at)++
		if t.kind == 'p' {
			if t.text == open {
				depth++
			} else if t.text == close {
				depth--
				if depth <= 0 {
					return
				}
			}
		}
	}
}

// cursor walks a token stream with one-token lookahead.
type cursor struct {
	toks []sceneTok
	at   int
}

func (c *cursor) peek() sceneTok { return c.toks[c.at] }

func (c *cursor) next() sceneTok {
	t := c.toks[c.at]
	if t.kind != 'e' {
		c.at++
	}
	return t
}

func (c *cursor) acceptPunct(s string) bool {
	if t := c.peek(); t.kind == 'p' && t.text == s {
		c.next()
		return true
	}
	return false
}

func (c *cursor) acceptWord(s string) bool {
	if t := c.peek(); t.kind == 'w' && t.text == s {
		c.next()
		return true
	}
	return false
}

func (c *cursor) skip(n int) {
	for range n {
		c.next()
	}
}

// floats flattens scalar and nested list values into float64s.
func floats(v any) []float64 {
	switch x := v.(type) {
	case float64:
		return []float64{x}
	case []float64:
		return x
	case []any:
		var out []float64
		for _, it := range x {
			out = append(out, floats(it)...)
		}
		return out
	}
	return nil
}
