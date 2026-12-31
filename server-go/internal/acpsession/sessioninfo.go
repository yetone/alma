package acpsession

import (
	"strings"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/titlequotes"
)

const maxACPSessionTitleU16 = 100

func normalizeTitleWS(raw string) string {
	var b strings.Builder
	inBreak := false
	for _, r := range raw {
		if r == '\r' || r == '\n' || r == '\t' {
			if !inBreak {
				b.WriteByte(' ')
				inBreak = true
			}
			continue
		}
		inBreak = false
		b.WriteRune(r)
	}
	return jsonx.TrimJS(b.String())
}

func titleU16Len(s string) int {
	n := 0
	for _, r := range s {
		if r >= 0x10000 {
			n += 2
		} else {
			n++
		}
	}
	return n
}

// CleanSessionTitle normalizes a raw ACP session title (collapsing control
// whitespace, stripping outer wrapper quotes, and enforcing the 100 UTF-16
// code-unit ceiling shared with tool-model titles).
func CleanSessionTitle(raw string) (string, bool) {
	cleaned := normalizeTitleWS(titlequotes.UnquoteTitle(normalizeTitleWS(raw)))
	if cleaned == "" || titleU16Len(cleaned) > maxACPSessionTitleU16 {
		return "", false
	}
	return cleaned, true
}

// SessionTitleOf extracts and normalizes the title from an ACP
// session_info_update notification payload (acp-session-title.ts).
func SessionTitleOf(update map[string]any) (string, bool) {
	if str(update["sessionUpdate"]) != "session_info_update" {
		return "", false
	}
	raw, ok := update["title"].(string)
	if !ok {
		return "", false
	}
	return CleanSessionTitle(raw)
}
