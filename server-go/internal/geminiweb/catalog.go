package geminiweb

import (
	"strings"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// ProviderType is the database providers.type for the Gemini Web browser provider.
const ProviderType = "gemini-web"

// ProviderID is the default database row id created by the native settings card.
const ProviderID = "gemini-web"

// ModelSpec describes one built-in Gemini Web catalog entry.
type ModelSpec struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Mode        string   `json:"mode"`          // "chat" | "task"
	Models      []string `json:"models"`       // candidate model names on gemini.google.com, in priority order
	Thinking    string   `json:"thinking"`      // default thinking level ("", or low/medium/high)
	SupportsLow bool     `json:"supportsLow"`   // model picker supports reasoning level selection
}

// BuiltinModels is the fixed catalog of 5 Gemini Web models (no API key needed).
var BuiltinModels = []ModelSpec{
	{ID: "gemini-web-carbon", Name: "Gemini Carbon (Web)", Mode: "chat", Models: []string{"Carbon", "Neon", "Helium"}, SupportsLow: true},
	{ID: "gemini-web-neon", Name: "Gemini Neon (Web)", Mode: "chat", Models: []string{"Neon", "Helium"}, SupportsLow: true},
	{ID: "gemini-web-helium", Name: "Gemini Helium (Web)", Mode: "chat", Models: []string{"Helium"}, SupportsLow: true},
	{ID: "gemini-web-task-carbon", Name: "Gemini Carbon · Task (Web)", Mode: "task", Models: []string{"Carbon", "Neon", "Helium"}},
	{ID: "gemini-web-task-neon", Name: "Gemini Neon · Task (Web)", Mode: "task", Models: []string{"Neon", "Helium"}},
}

// BuiltinModelIDs returns the 5 model IDs in catalog order.
func BuiltinModelIDs() []string {
	out := make([]string, len(BuiltinModels))
	for i, m := range BuiltinModels {
		out[i] = m.ID
	}
	return out
}

// LookupModel resolves a model ID (case-insensitive, ignoring optional
// capability suffixes like ":thinking=high"). A nil *ModelSpec plus false
// means unknown.
func LookupModel(modelID string) (ModelSpec, bool) {
	base := strings.ToLower(strings.TrimSpace(modelID))
	if i := strings.IndexByte(base, ':'); i >= 0 {
		base = strings.TrimSpace(base[:i])
	}
	for _, m := range BuiltinModels {
		if strings.ToLower(m.ID) == base {
			return m, true
		}
	}
	return ModelSpec{}, false
}

// TargetModelList renders Models as the comma-separated candidate list the
// DOM state machine understands ("Carbon,Neon,Helium").
func (m ModelSpec) TargetModelList() string {
	return strings.Join(m.Models, ",")
}

// ThinkingLevel maps CallOptions.Reasoning ("" | "provider-default" | "none" |
// "minimal" | "low" | "medium" | "high" | "xhigh") plus model defaults to a
// gemini.google.com thinking level ("low" | "medium" | "high" | "").
// Task mode prefers the model's native flow unless the caller explicitly
// requests a level (soft thinking in the DOM script).
func ThinkingLevel(reasoning string, spec ModelSpec) string {
	switch strings.ToLower(strings.TrimSpace(reasoning)) {
	case "low", "minimal":
		return "low"
	case "medium":
		return "medium"
	case "high", "xhigh":
		return "high"
	case "none":
		return "low"
	}
	if spec.Thinking != "" {
		return spec.Thinking
	}
	return ""
}

// ModelListObjects builds the [{"id":..., "name":...}] shape
// GET /api/providers/:id/models and available_models use.
func ModelListObjects() []*jsonx.Object {
	out := make([]*jsonx.Object, 0, len(BuiltinModels))
	for _, m := range BuiltinModels {
		o := jsonx.NewObject()
		o.Set("id", m.ID)
		o.Set("name", m.Name)
		out = append(out, o)
	}
	return out
}
