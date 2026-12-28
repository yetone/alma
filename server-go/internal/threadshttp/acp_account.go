package threadshttp

import (
	"strings"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// ACPAccountKey is the thread metadata key storing the selected AgentAccount id
// for ACP sessions ("" or absent means the default account).
const ACPAccountKey = "acpAccountId"

// acpAccountOf returns the trimmed acpAccountId from a thread's metadata, or "".
func acpAccountOf(metadata any) string {
	m, ok := jsonx.AsObject(metadata)
	if !ok || m == nil {
		return ""
	}
	s, _ := m.Val(ACPAccountKey).(string)
	return strings.TrimSpace(s)
}
