package app

// bp_genui_secret.go: the host half of the secret card (GitHub:
// alma-releases#637). A password field marked data-alma-secret="GH_TOKEN"
// asks the host, with a save-secret message, to put what the user typed into
// the secret store; the value never becomes a chat message, so neither the
// model, nor the transcript, nor an export ever holds it. The host saves it
// through the same endpoint the Settings page uses (/api/secrets, env
// injection on) and answers the page, which then sends the one-line
// placeholder "[saved: GH_TOKEN]" to the chat.
//
// The document's other half is SECRET_BRIDGE_JS in
// shared/components/generative-ui/assemble-document.ts, mirrored here by
// bpgSecretBridgeJS (bp_genui_doc_gen.go).

import (
	"encoding/json"
	"regexp"

	"github.com/yetone/alma/desktop-native/internal/i18n"
)

// bpgSecretNameRe is secretsService's SECRET_NAME_RE (electron/services/
// secretsService.ts): the Settings page, the CLI and this card agree on what a
// secret may be called.
var bpgSecretNameRe = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,63}$`)

// bpgSecretMaxValue keeps one card from posting a file through the bridge.
const bpgSecretMaxValue = 100_000

// bpgSecretTextJS sets the words a secret card shows. The document's own
// defaults are English, so a host that never runs this (the phone apps, which
// cannot save a secret) still reads right.
func bpgSecretTextJS() string {
	text := map[string]string{
		"saving":    i18n.T("genui.secret.saving", "Saving…"),
		"saved":     i18n.T("genui.secret.saved", "Saved as {{names}}"),
		"empty":     i18n.T("genui.secret.empty", "Type the value first."),
		"badName":   i18n.T("genui.secret.badName", "A secret name is env-var style: A-Z, digits and _, starting with a letter (e.g. GH_TOKEN). Not saved:"),
		"failed":    i18n.T("genui.secret.failed", "Could not save the secret. Nothing was sent to the chat."),
		"cancelled": i18n.T("genui.secret.cancelled", "Cancelled. Nothing was saved."),
		"unsupported": i18n.T("genui.secret.unsupported",
			"This view cannot save a secret. Add it in Settings, then Secrets, in Alma on your computer; nothing was sent to the chat."),
	}
	b, _ := json.Marshal(text)
	return "window._almaSecretText = " + string(b) + ";"
}

// bpgSecretAnswer is what the page's _almaSecretResult reads.
type bpgSecretAnswer struct {
	ID    string `json:"id"`
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

// bpgSecretItem is one field a secret card posted.
type bpgSecretItem struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// bpgSecretResultJS is the call that hands answer back to the page.
func bpgSecretResultJS(ans bpgSecretAnswer) string {
	b, _ := json.Marshal(ans)
	return "window._almaSecretResult && window._almaSecretResult(" + string(b) + ")"
}

// bpgSaveSecret saves what a secret card posted to the local secret store and
// answers the page. UI thread: the saving itself runs off it.
func (a *App) bpgSaveSecret(w *bpgWidget, m bpgMsg) {
	a.bpgSaveSecretReply(m, func(ans bpgSecretAnswer) { w.eval(bpgSecretResultJS(ans)) })
}

// bpgSaveSecretReply is bpgSaveSecret with the page's answer left to reply,
// which the test reads instead of evaluating it into a page.
func (a *App) bpgSaveSecretReply(m bpgMsg, reply func(bpgSecretAnswer)) {
	fail := func(msg string) { reply(bpgSecretAnswer{ID: m.ID, Error: msg}) }
	// A page cannot be trusted with a name the store would take: the card's
	// own check runs in a document the model wrote.
	if len(m.Secrets) == 0 || len(m.Secrets) > 8 {
		fail(i18n.T("genui.secret.empty", "Type the value first."))
		return
	}
	for _, s := range m.Secrets {
		if !bpgSecretNameRe.MatchString(s.Name) || s.Value == "" || len(s.Value) > bpgSecretMaxValue {
			fail(i18n.T("genui.secret.badName",
				"A secret name is env-var style: A-Z, digits and _, starting with a letter (e.g. GH_TOKEN). Not saved:"))
			return
		}
	}
	client := a.client
	if client == nil {
		fail(i18n.T("genui.secret.unsupported",
			"This view cannot save a secret. Add it in Settings, then Secrets, in Alma on your computer; nothing was sent to the chat."))
		return
	}
	secrets := m.Secrets
	go func() {
		for _, s := range secrets {
			// env on, as a new secret in Settings: the point of typing it
			// here is that the agent's commands find it as $NAME. A failure
			// half way leaves the ones before it saved, and Settings shows
			// them.
			if err := client.SetSecret(a.ctx, s.Name, s.Value, nil, true); err != nil {
				fail(i18n.T("genui.secret.hostFailed", "Could not save the secret: {{error}}", "error", err.Error()))
				return
			}
		}
		reply(bpgSecretAnswer{ID: m.ID, OK: true})
	}()
}
