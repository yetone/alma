package turnprompt

// go-bridge(turnguide): what prepareTurnRequest appends after the base
// prompt (electron/turn-guide.ts): today's time-clue references, the
// ToolSearch guidance and the ACP or Artifacts guidance. Node POSTs
// GuideRequest to GuidePath and gets {"result": {"prompt": string}}, or
// {"fallback": reason} where the clue index is Node's to read (a zone Go
// cannot stand in for, the first read before the chip repair, no database).

import (
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"os"
	"strings"
	"time"
)

const (
	GuidePath = "/__alma_go/turn/guide"
	GuideEnv  = "ALMA_GO_TURN_GUIDE_URL"
)

// GuideChildEnv points the Node child at GuidePath; ALMA_NODE_TURN_GUIDE=1
// keeps it in Node.
func GuideChildEnv(env []string, url string) []string {
	out := env[:0:0]
	for _, kv := range env {
		if !strings.HasPrefix(kv, GuideEnv+"=") {
			out = append(out, kv)
		}
	}
	if os.Getenv("ALMA_NODE_TURN_GUIDE") != "1" {
		out = append(out, GuideEnv+"="+url)
	}
	return out
}

// GuideRequest is the bridge body.
type GuideRequest struct {
	NowMs         float64 `json:"nowMs"`
	TimeZone      string  `json:"timeZone"`
	ToolSearch    bool    `json:"toolSearch"`
	ACP           bool    `json:"acp"`
	Artifacts     bool    `json:"artifacts"`
	WorkspacePath string  `json:"workspacePath"`
	Isolated      bool    `json:"isolated,omitempty"`
}

const toolSearchText = "\n\nTOOL DISCOVERY - You have access to a ToolSearch tool that can discover available tools (built-in, MCP, and plugin-registered tools) using semantic search. Use ToolSearch when the user asks about tools, available actions, plugin tools, tool IDs, or when you need to discover what tools exist. Use Skill when the user asks to search/install/use a skill or when a skill directly covers the task."

func acpPreviewPrompt() string {
	if os.Getenv("ALMA_GROK_BOT_MODE") == "1" {
		p := strings.ReplaceAll(acpPreviewText, "## Alma Workspace & Live Preview", "## Pix Workspace & Live Preview")
		p = strings.ReplaceAll(p, "an Alma workspace", "a Pix workspace")
		p = strings.ReplaceAll(p, "Alma's Artifact Sidebar", "Pix's Artifact Sidebar")
		return p
	}
	return acpPreviewText
}

// Guidance is turnGuidance.
func Guidance(toolSearch, acp, artifacts bool, workspacePath string) string {
	out := ""
	if toolSearch {
		out += toolSearchText
	}
	switch {
	case acp:
		out += "\n\n" + acpPreviewPrompt()
	case artifacts:
		out += "\n\n" + artifactsText
		if workspacePath != "" {
			out += "\n\n**Workspace Path:** `" + workspacePath + "`\n(Use relative paths like `index.html`, `src/App.jsx` when using Write/Edit tools)"
		}
	}
	return out
}

var errGuideNode = errors.New("turnguide: node")

// Guide serves GuidePath.
type Guide struct {
	// Clues is refs.Service.TodayCluePrompt; nil defers to Node.
	Clues func(r *http.Request, zone string, now time.Time) (string, bool)
}

// prompt is the guide for the system prompt and, apart, today's time clues.
// The clues change whenever any thread gets a date expression, so they ride
// in the dynamic context (in front of the user message, saved with it), never
// in the system prompt, where they broke every thread's prompt cache.
func (g *Guide) prompt(r *http.Request, req GuideRequest) (string, string, error) {
	if req.NowMs != math.Trunc(req.NowMs) || math.Abs(req.NowMs) > 8.64e15 {
		return "", "", errGuideNode
	}
	if req.Isolated {
		return Guidance(req.ToolSearch, req.ACP, req.Artifacts, req.WorkspacePath), "", nil
	}
	if g.Clues == nil {
		return "", "", errGuideNode
	}
	clues, ok := g.Clues(r, req.TimeZone, time.UnixMilli(int64(req.NowMs)))
	if !ok {
		return "", "", errGuideNode
	}
	return Guidance(req.ToolSearch, req.ACP, req.Artifacts, req.WorkspacePath), clues, nil
}

// ServeHTTP is the bridge.
func (g *Guide) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var req GuideRequest
	raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err == nil {
		err = json.Unmarshal(raw, &req)
	}
	if err != nil {
		http.Error(w, `{"error":"bad turn guide request"}`, http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	p, clues, err := g.prompt(r, req)
	if err != nil {
		_ = json.NewEncoder(w).Encode(map[string]string{"fallback": err.Error()})
		return
	}
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(map[string]any{"result": map[string]string{"prompt": p, "clues": clues}})
}
