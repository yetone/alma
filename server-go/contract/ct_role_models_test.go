//go:build contract

package contract

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/mockllm"
)

// Role models (Settings → Agents, electron/tools/roleModels.ts): a Task to a
// role's agent reaches the model the person confirmed for the role, on its
// own mock server here, or is refused with no model called. The
// conversation's server must never see a role's prompt.
//
//	CT_RUN='^TestCtRoleModels$' sh server-go/scripts/contract.sh go
func TestCtRoleModels(t *testing.T) {
	c := newClient(t)
	mainLLM, roleLLM := ctLLM(t), ctLLM(t)
	_, model := ctProvider(t, c, mainLLM, "custom")
	prov, roleModel := ctProvider(t, c, roleLLM, "custom")
	provID := str(prov["id"])
	roleBase := roleLLM.URL + "/v1"
	c.put("/api/providers/"+esc(provID), map[string]any{"models": []string{"mock-custom", "mock-second"}}).Want(200)
	digest := func(base string) string {
		s := sha256.Sum256([]byte("custom\n" + base + "\nopenai-chat"))
		return hex.EncodeToString(s[:])
	}
	ws := ctWorkspace(t, c, t.TempDir())
	sock := wsDial(t, "/ws/threads")
	sock.waitFor(0, 10*time.Second, "generating_snapshot", isType("generating_snapshot"))

	setRole := func(role, model string, on bool) {
		t.Helper()
		c.put("/api/settings", map[string]any{"agents": map[string]any{"roleModels": map[string]any{
			role: map[string]any{"model": model, "enabled": on, "provider": digest(roleBase)}}}}).Want(200)
	}
	clearRoles := func() {
		c.put("/api/settings", map[string]any{"agents": map[string]any{"roleModels": map[string]any{
			"advise": nil, "research": nil, "implement": nil, "analyze": nil, "review": nil}}}).Want(200)
	}
	t.Cleanup(clearRoles)

	seen := func(llm *mockllm.Server, prompt string) []mockllm.Request {
		var out []mockllm.Request
		for _, r := range llm.Requests() {
			if r.IsGeneration() && strings.Contains(r.LastUserText(), prompt) {
				out = append(out, r)
			}
		}
		return out
	}
	n := 0
	// task runs one turn of a new thread whose model calls Task with args, and returns the
	// sub-agent prompt and the tool part the thread kept.
	task := func(t *testing.T, args string) (string, map[string]any) {
		t.Helper()
		n++
		tid := str(ctThread(t, c, map[string]any{"model": model, "workspaceId": ws["id"]})["id"])
		prompt, start, call := fmt.Sprintf("ct-role SUB%03d", n), fmt.Sprintf("ct-role START%03d", n), fmt.Sprintf("call_ct_role_%03d", n)
		sub := func(r *mockllm.Request) bool { return strings.Contains(r.LastUserText(), prompt) }
		mainLLM.On(sub, mockllm.Reply{Text: "answer from MAIN"})
		roleLLM.On(sub, mockllm.Reply{Text: "answer from ROLE"})
		mainLLM.On(func(r *mockllm.Request) bool { return r.Stream && r.HasToolResult(call) }, mockllm.Reply{Text: "turn done"})
		mainLLM.Once(tfStream(start), mockllm.Reply{ToolCalls: []mockllm.ToolCall{{ID: call, Name: "Task",
			Args: `{"description":"role","prompt":"` + prompt + `",` + args + `}`}}})
		evs := turnEvents(t, sock, tfSend(sock, "generate_response", map[string]any{
			"threadId": tid, "model": model, "enabledMCPServerIds": []any{}, "tools": []any{"Task", "Bash", "Read"}, "userMessage": tfUser(start),
		}), tid)
		if indexOf(evs, 0, isType("generation_completed")) < 0 {
			t.Fatalf("turn: types %v", evTypes(evs))
		}
		tfIdle(t, c, tid)
		for _, m := range c.get("/api/threads/" + esc(tid) + "/messages").Want(200).Arr() {
			parts, _ := dig(m, "message", "parts").([]any)
			for _, p := range parts {
				if dig(p, "toolCallId") == call {
					return prompt, p.(map[string]any)
				}
			}
		}
		t.Fatalf("no Task part for %s", call)
		return "", nil
	}
	ran := func(t *testing.T, args, where string) (mockllm.Request, string) {
		t.Helper()
		prompt, part := task(t, args)
		if !strings.Contains(fmt.Sprint(part["output"]), "answer from "+where) {
			t.Fatalf("Task part %v", part)
		}
		on, off := roleLLM, mainLLM
		if where == "MAIN" {
			on, off = mainLLM, roleLLM
		}
		if got := seen(off, prompt); len(got) > 0 {
			t.Fatalf("the other server saw the prompt %d times", len(got))
		}
		got := seen(on, prompt)
		if len(got) == 0 {
			t.Fatal("no request")
		}
		return got[0], str(dig(part, "output", "taskId"))
	}
	refused := func(t *testing.T, args, why string) {
		t.Helper()
		prompt, part := task(t, args)
		if s := fmt.Sprint(part["output"], part["errorText"]); !strings.Contains(s, why) {
			t.Fatalf("want a refusal with %q, got %v", why, part)
		}
		if a, b := len(seen(mainLLM, prompt)), len(seen(roleLLM, prompt)); a+b > 0 {
			t.Fatalf("a refused task reached a model (main %d, role %d)", a, b)
		}
	}

	t.Run("default", func(t *testing.T) {
		if v := dig(c.get("/api/settings").Want(200).Obj(), "agents", "roleModels"); v != nil {
			t.Errorf("fresh settings carry roleModels: %v", v)
		}
		ran(t, `"agent_id":"developer"`, "MAIN")
		refused(t, `"agent_id":"independent-advisor"`, "unavailable or disabled")
	})
	for _, r := range []struct{ role, agent string }{{"research", "researcher"}, {"implement", "developer"}, {"analyze", "planner"}, {"review", "evaluator"}} {
		t.Run(r.role, func(t *testing.T) {
			setRole(r.role, roleModel, false)
			ran(t, `"agent_id":"`+r.agent+`"`, "MAIN") // chosen, switched off
			setRole(r.role, roleModel, true)
			req, _ := ran(t, `"agent_id":"`+r.agent+`","model":"`+model+`"`, "ROLE") // the call's own model does not win
			if len(req.ToolNames()) == 0 {
				t.Error("the agent lost its tools")
			}
			ran(t, `"subagent_type":"general-purpose"`, "MAIN") // no role named
			ran(t, `"agent_id":"designer"`, "MAIN")
			setRole(r.role, roleModel, false)
			ran(t, `"agent_id":"`+r.agent+`"`, "MAIN")
		})
	}
	t.Run("advise", func(t *testing.T) {
		setRole("advise", roleModel, true)
		req, id := ran(t, `"agent_id":"independent-advisor","handoff":{"context":["ct-role HANDED"]}`, "ROLE")
		asked := fmt.Sprintf("SUB%03d", n)
		if req.JSON["tools"] != nil || len(req.ToolNames()) > 0 {
			t.Errorf("advisor got tools: %v", req.JSON["tools"])
		}
		body := string(req.Body)
		for _, leak := range []string{"START", "Working directory", "managed_agent", "available_skills", str(ws["path"])} {
			if strings.Contains(body, leak) {
				t.Errorf("the advisor's request holds %q", leak)
			}
		}
		if !strings.Contains(body, "ct-role HANDED") {
			t.Error("the handoff is missing")
		}
		// A model that asks for a tool anyway is called once and fails, whatever it wrote first.
		next := fmt.Sprintf("SUB%03d", n+1)
		roleLLM.Once(func(r *mockllm.Request) bool { return strings.Contains(r.LastUserText(), next) },
			mockllm.Reply{Text: "ct-role PARTIAL", ToolCalls: []mockllm.ToolCall{{ID: "call_ct_sneak", Name: "Bash", Args: `{"command":"echo ct-role-RAN"}`}}})
		prompt, part := task(t, `"agent_id":"independent-advisor"`)
		if a, b := len(seen(roleLLM, prompt)), len(seen(mainLLM, prompt)); a != 1 || b != 0 {
			t.Errorf("an advisor asking for a tool was called %d times, the main model %d times", a, b)
		}
		if s := fmt.Sprint(part["output"], part["errorText"]); str(dig(part, "output", "status")) != "failed" || strings.Contains(s, "PARTIAL") {
			t.Errorf("an advisor asking for a tool counted as an answer: %v", part)
		}
		for _, r := range roleLLM.Requests() {
			if out := ctToolOutput(&r, "call_ct_sneak"); strings.Contains(out, "ct-role-RAN") {
				t.Errorf("Bash ran for the advisor: %q", out)
			}
		}
		// Resumed, it sees the new question and handoff, never the earlier ones or its answer.
		req, _ = ran(t, `"agent_id":"independent-advisor","resume":"`+id+`","handoff":{"context":["ct-role AGAIN"]}`, "ROLE")
		body = string(req.Body)
		for _, old := range []string{asked, "ct-role HANDED", "answer from ROLE"} {
			if strings.Contains(body, old) {
				t.Errorf("the resumed advisor's request holds %q", old)
			}
		}
		if !strings.Contains(body, "ct-role AGAIN") {
			t.Error("the resumed advisor lost the new handoff")
		}
		refused(t, `"agent_id":"designer","resume":"`+id+`"`, "not started under this role")
		// A resume over HTTP carries no question, so nothing is sent.
		before := len(roleLLM.Requests())
		if r := c.post("/api/agents/tasks/"+esc(id)+"/resume", nil); r.Status != 409 || !strings.Contains(string(r.Body), "needs a new question") {
			t.Errorf("HTTP resume of the advisor: %d %s", r.Status, r.Body)
		}
		if got := len(roleLLM.Requests()); got != before {
			t.Errorf("HTTP resume of the advisor sent %d requests", got-before)
		}
		// The project stopped allowing the advisor since; leaving agent_id out does not get around it.
		config := "/api/workspaces/" + esc(str(ws["id"])) + "/project-config"
		t.Cleanup(func() { c.put(config, map[string]any{"restricted": map[string]any{}}) })
		c.put(config, map[string]any{"restricted": map[string]any{"agents": []string{"designer"}}}).Want(200)
		refused(t, `"subagent_type":"general-purpose","resume":"`+id+`"`, "only allows delegation to")
		c.put(config, map[string]any{"restricted": map[string]any{}}).Want(200)
		setRole("advise", roleModel, false)
		refused(t, `"subagent_type":"general-purpose","resume":"`+id+`"`, "switched off")
		if r := c.post("/api/agents/tasks/"+esc(id)+"/resume", nil); r.Status != 409 || !strings.Contains(string(r.Body), "switched off") {
			t.Errorf("HTTP resume with the role off: %d %s", r.Status, r.Body)
		}
	})
	t.Run("extraBody", func(t *testing.T) {
		setRole("advise", roleModel, true)
		extra := func(body string) {
			c.put("/api/providers/"+esc(provID), map[string]any{"models": []string{"mock-custom", "mock-second"}, "availableModels": []any{
				map[string]any{"id": "mock-custom", "name": "Mock custom", "extraBody": body}, map[string]any{"id": "mock-second", "name": "Mock second"}}}).Want(200)
		}
		t.Cleanup(func() { extra(""); setRole("advise", roleModel, false) })
		for _, body := range []string{`{"model":"mock-second"}`, `{"tools":[]}`, `{"messages":[]}`} {
			extra(body)
			refused(t, `"agent_id":"independent-advisor"`, "could change its model, tools or context")
		}
		extra(`{"temperature":0.25}`)
		req, _ := ran(t, `"agent_id":"independent-advisor"`, "ROLE")
		if req.Model != "mock-custom" || req.JSON["temperature"] != 0.25 {
			t.Errorf("sampling fields: model %q, temperature %v", req.Model, req.JSON["temperature"])
		}
	})
	t.Run("refusals", func(t *testing.T) {
		dev := `"agent_id":"developer"`
		_, old := ran(t, dev, "MAIN")
		setRole("implement", roleModel, true)
		_, id := ran(t, dev, "ROLE")
		refused(t, `"subagent_type":"coder","resume":"`+old+`"`, "not started under this role")

		setRole("implement", provID+":mock-second", true)
		refused(t, dev+`,"resume":"`+id+`"`, "model changed since")
		setRole("implement", provID+":mock-gone", true)
		refused(t, dev, "is not enabled for its provider")
		// Switched off since, and still in the provider's catalogue.
		c.put("/api/providers/"+esc(provID), map[string]any{"models": []string{"mock-custom"}, "availableModels": []any{
			map[string]any{"id": "mock-custom", "name": "Mock custom"}, map[string]any{"id": "mock-second", "name": "Mock second"}}}).Want(200)
		setRole("implement", provID+":mock-second", true)
		refused(t, dev, "is not enabled for its provider")
		setRole("implement", "ct-no-such:m", true)
		refused(t, dev, "no longer exists")
		setRole("implement", "bare-model", true)
		refused(t, dev, "not a providerId:modelId")

		acp := uniq("ct-acp")
		c.post("/api/providers", map[string]any{"id": acp, "name": "CT ACP", "type": "acp", "enabled": true, "models": []string{"m"},
			"acpCommand": "/usr/bin/false"}).Want(201)
		t.Cleanup(func() { c.del("/api/providers/" + esc(acp)) })
		setRole("implement", acp+":m", true)
		refused(t, dev, "ACP agent")

		setRole("implement", roleModel, true)
		c.put("/api/providers/"+esc(provID), map[string]any{"enabled": false}).Want(200)
		refused(t, dev, "is disabled")
		c.put("/api/providers/"+esc(provID), map[string]any{"enabled": true, "baseURL": mainLLM.URL + "/v1"}).Want(200)
		refused(t, dev, "confirmed again")
		c.put("/api/providers/"+esc(provID), map[string]any{"baseURL": roleBase}).Want(200)
		ran(t, dev, "ROLE") // back as confirmed

		c.put("/api/workspaces/"+esc(str(ws["id"]))+"/project-config", map[string]any{"restricted": map[string]any{"agents": []string{"designer"}}}).Want(200)
		refused(t, dev, "only allows delegation to")
		c.put("/api/workspaces/"+esc(str(ws["id"]))+"/project-config", map[string]any{"restricted": map[string]any{}}).Want(200)

		clearRoles()
		if v := dig(c.get("/api/settings").Want(200).Obj(), "agents", "roleModels"); v != nil {
			t.Errorf("cleared roles are still stored: %v", v)
		}
		ran(t, dev, "MAIN")
	})
}
