//go:build contract

package contract

import (
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/mockllm"
)

// Exercise the bridges with the real Bot Ask, Room Goal and Legion stores.
// Only the provider is a test double. No running coding agent is required.
func TestBoardNativeExecutions(t *testing.T) {
	if ctServer() != "go" {
		t.Skip("native board dispatch belongs to Go")
	}
	// route: POST /api/boards/:boardId/cards/dispatch
	// route: PATCH /api/boards/cards/:cardId/dispatch
	// route: POST /api/boards/cards/:cardId/link
	// route: GET /api/boards/by-thread/:threadId
	// route: POST /api/boards/cards/:cardId/run
	// route: POST /api/boards/cards/:cardId/send
	// route: GET /api/boards/cards/:cardId
	c := newClient(t)
	llm := ctLLM(t)
	const delivery = "login comparison attached"
	llm.SetDefault(mockllm.Reply{Text: delivery})
	model := b6Provider(t, c, "moonshot", llm.URL+"/v1", "mock-board", nil)
	ws := ctWorkspace(t, c, t.TempDir())
	board := c.post("/api/boards", map[string]any{
		"name": uniq("dispatch"), "parallel": 0, "cwd": ws["path"],
	}).Want(200).Obj()
	path := "/api/boards/" + esc(str(dig(board, "board", "id")))
	t.Cleanup(func() { c.del(path) })
	const cards = "/api/boards/cards/"
	add := func(t *testing.T, title, kind string, id any) string {
		c := newClient(t)
		t.Helper()
		r := c.post(path+"/cards/dispatch", map[string]any{
			"title": title, "column": "doing", "executor": map[string]any{"kind": kind, "id": id},
		}).Want(200).Obj()
		if dig(r, "card", "executor", "kind") != kind || dig(r, "card", "chat") != nil || r["error"] != nil {
			t.Fatalf("wrong execution path: %v", r)
		}
		return cards + esc(str(dig(r, "card", "id")))
	}
	wait := func(t *testing.T, card, column string) map[string]any {
		c := newClient(t)
		t.Helper()
		var snapshot map[string]any
		eventually(t, 25*time.Second, card+" in "+column, func() bool {
			snapshot, _ = c.get(card).Want(200).Obj()["card"].(map[string]any)
			return snapshot["column"] == column
		})
		return snapshot
	}
	bot := c.post("/api/bots", map[string]any{
		"name": uniq("analyst"), "slug": uniq("analyst"), "model": model, "createDm": false,
	}).Want(200).Obj()
	botID := str(bot["id"])
	t.Cleanup(func() { c.del("/api/bots/" + esc(botID)) })

	t.Run("ask and accept", func(t *testing.T) {
		c := newClient(t)
		p := add(t, "Compare sign-in flows", "bot", bot["slug"])
		snap := wait(t, p, "review")
		tid := str(dig(snap, "execution", "threadId"))
		if tid == "" || str(dig(snap, "execution", "runId")) == "" || !strings.Contains(str(dig(snap, "execution", "result")), delivery) {
			t.Fatalf("missing Bot Ask result: %v", snap)
		}
		if byThread := c.get("/api/boards/by-thread/" + esc(tid)).Want(200).Obj(); dig(byThread, "card", "id") != snap["id"] {
			t.Fatalf("native conversation lost its card: %v", byThread)
		}
		c.post(p+"/run/start", map[string]any{}).Want(400, 409)
		c.post(p+"/send", map[string]any{"text": "Include passwordless sign-in"}).Want(200)
		if revised := wait(t, p, "review"); dig(revised, "execution", "runId") != dig(snap, "execution", "runId") ||
			dig(revised, "execution", "threadId") != tid || revised["chat"] != nil {
			t.Fatalf("feedback created a different execution: %v", revised)
		}
		c.patch(p, map[string]any{"column": "done"}).Want(200)
		wait(t, p, "done")
	})

	t.Run("link an existing ask", func(t *testing.T) {
		c := newClient(t)
		ask := c.post("/api/bots/"+esc(botID)+"/ask", map[string]any{"task": "Reuse this research"}).Want(200, 201).Obj()
		runID := str(dig(ask, "run", "id"))
		draft := c.post(path+"/cards", map[string]any{"title": "Prior work"}).Want(200).Obj()
		p := cards + esc(str(dig(draft, "card", "id")))
		c.patch(p+"/dispatch", map[string]any{"hold": true}).Want(200)
		c.post(p+"/link", map[string]any{"runId": runID}).Want(200)
		snap := wait(t, p, "review")
		if runID == "" || dig(snap, "execution", "runId") != runID || dig(snap, "execution", "threadId") != dig(ask, "run", "threadId") || snap["chat"] != nil {
			t.Fatalf("link changed origin: %v", snap)
		}
		// A linked result can be accepted in the Inbox without a Herdr pane.
		id := str(snap["id"])
		eventually(t, 10*time.Second, "linked card in the Inbox", func() bool {
			items, _ := c.get("/api/inbox").Want(200).Obj()["items"].([]any)
			for _, row := range items {
				if dig(row, "key") == "card:"+id && dig(row, "card", "id") == id {
					return true
				}
			}
			return false
		})
		detail := c.get("/api/inbox/item?key=" + esc("card:"+id)).Want(200).Obj()
		if !strings.Contains(str(detail["says"]), delivery) {
			t.Fatalf("missing linked reply: %v", detail)
		}
		c.post("/api/inbox/card", map[string]any{"id": id, "do": "done"}).Want(200)
		wait(t, p, "done")
	})

	t.Run("follow a room goal", func(t *testing.T) {
		c := newClient(t)
		room := c.post("/api/rooms", map[string]any{
			"title": uniq("design"), "memberBotIds": []string{botID, "alma"},
		}).Want(200).Obj()
		tid := str(room["threadId"])
		rp := "/api/rooms/" + esc(tid)
		t.Cleanup(func() { c.del(rp) })
		p := add(t, "Review sign-in accessibility", "room", tid)
		goal := c.get(rp).Want(200).Obj()["goal"]
		if str(dig(goal, "id")) == "" || str(dig(goal, "tasks", 0, "id")) == "" {
			t.Fatalf("no native room task: %v", goal)
		}
		snap := wait(t, p, "review")
		if dig(snap, "execution", "goalId") != dig(goal, "id") || dig(snap, "execution", "threadId") != tid ||
			!strings.Contains(str(dig(snap, "execution", "result")), delivery) {
			t.Fatalf("lost room identity or delivery: %v", snap)
		}
		c.patch(p, map[string]any{"column": "done"}).Want(200)
		wait(t, p, "done")
		if got := c.get(rp).Want(200).Obj()["goal"]; dig(got, "status") != "done" || dig(got, "id") != dig(goal, "id") {
			t.Fatalf("card acceptance did not close its goal: %v", got)
		}
	})

	t.Run("deploy and debrief", func(t *testing.T) {
		c := newClient(t)
		squad := c.post("/api/legion/squad/create", map[string]any{"projectId": ws["id"], "name": uniq("design")}).Want(201).Obj()
		sid := squad["id"]
		commander := c.post("/api/legion/unit/recruit", map[string]any{
			"squad": sid, "callsign": uniq("leader"), "agent": "alma", "role": "cmd", "model": model,
		}).Want(201).Obj()
		t.Cleanup(func() {
			c.post("/api/legion/squad/delete", map[string]any{"squad": sid})
			c.post("/api/legion/unit/dismiss", map[string]any{"unit": commander["id"]})
		})
		p := add(t, "Rework the login flow", "squad", sid)
		snap := wait(t, p, "doing")
		op := str(dig(snap, "execution", "operationId"))
		current := c.get("/api/legion/op?op=" + esc(op)).Want(200).Obj()
		if op == "" || dig(current, "op", "squadId") != sid || !strings.HasPrefix(str(dig(current, "op", "lead")), "alma:") {
			t.Fatalf("no independent legion commander: %v", current)
		}
		c.post("/api/legion/debrief", map[string]any{"op": op, "signoff": true}).Want(200)
		if review := wait(t, p, "review"); dig(review, "execution", "operationId") != op || review["chat"] != nil {
			t.Fatalf("debrief followed the wrong run: %v", review)
		}
	})
}
