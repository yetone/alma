package acpsession

// G340: Settings → Secrets marked "Inject into agent shells" reach an ACP
// agent too (7c8406b15, acp-session-manager.ts). Claude Code, Codex and
// Antigravity run commands in shells of their own, which inherit the
// agent's env, so the secrets go into the agent's launch env (Alma's own
// launch vars win over a same-named one). The stamp changes when a secret
// is added, removed or given a new value: a running agent started without
// it is replaced at its next turn. The agent's tool output is redacted as
// Alma's shells' is.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"

	"github.com/yetone/alma/server-go/ai/jsjson"
)

// AcpSecretsStamp is acpSecretsStamp: "" for no secrets.
func AcpSecretsStamp(env map[string]string) string {
	if len(env) == 0 {
		return ""
	}
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	entries := make([][2]string, len(keys))
	for i, k := range keys {
		entries[i] = [2]string{k, env[k]}
	}
	sum := sha256.Sum256([]byte(jsjson.MarshalString(entries)))
	return hex.EncodeToString(sum[:])
}

// RedactToolOutput is redactAcpToolOutput: a tool result with every secret
// value replaced (the same value when nothing was).
func RedactToolOutput(output any, redact func(string) string) any {
	switch x := output.(type) {
	case nil:
		return nil
	case string:
		return redact(x)
	}
	j, err := jsjson.Marshal(output)
	if err != nil {
		return output
	}
	out := redact(string(j))
	if out == string(j) {
		return output
	}
	var v any
	if json.Unmarshal([]byte(out), &v) != nil {
		return output
	}
	return v
}

// secretEnv is the injected secrets (none without a source).
func (m *Manager) secretEnv() map[string]string {
	if m.d.SecretEnv == nil {
		return nil
	}
	return m.d.SecretEnv()
}

func (m *Manager) secretEnvForThread(threadID string) map[string]string {
	if m.d.SecretEnvForThread != nil {
		return m.d.SecretEnvForThread(threadID)
	}
	return m.secretEnv()
}

// redactOutput is redactOutput.
func (m *Manager) redactOutput(output any) any {
	if m.d.Redact == nil {
		return output
	}
	return RedactToolOutput(output, m.d.Redact)
}
