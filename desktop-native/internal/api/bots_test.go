package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestBotsAndRoomsWireContracts(t *testing.T) {
	var lastCreateRoom map[string]any
	var lastGoalStatusMethod string
	var lastGoalStatusBody map[string]any

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == "GET" && r.URL.Path == "/api/bots":
			_, _ = w.Write([]byte(`{
				"bots": [{
					"id": "alma",
					"slug": "alma",
					"name": "Alma",
					"color": "#6366f1",
					"description": "Default personal agent",
					"isDefault": true,
					"soulPath": "/tmp/SOUL.md",
					"enabled": true,
					"groups": [{
						"id": "bgm_1",
						"botId": "alma",
						"targetKind": "external_group",
						"platform": "telegram",
						"targetId": "-1001",
						"targetName": "Founders",
						"mode": "on_mention",
						"enabled": true
					}]
				}],
				"proposals": [{
					"id": "bprop_1",
					"proposedByBotId": "alma",
					"reason": "Need research specialist",
					"status": "pending",
					"input": {"name": "Research", "slug": "research", "avatar": "🔬", "description": "Deep research"}
				}]
			}`))
		case r.Method == "GET" && r.URL.Path == "/api/bots/templates":
			_, _ = w.Write([]byte(`{"templates":[{"id":"designer","name":"Designer","slug":"designer","avatar":"🎨","color":"#ec4899","description":"UI craft"}]}`))
		case r.Method == "POST" && r.URL.Path == "/api/rooms":
			_ = json.NewDecoder(r.Body).Decode(&lastCreateRoom)
			_, _ = w.Write([]byte(`{
				"threadId": "th_room_1",
				"title": "Launch Squad",
				"mode": "lead",
				"maxConsecutiveTurns": 8,
				"spentUsd": 0.12,
				"paused": false,
				"members": [{"botId": "alma", "slug": "alma", "name": "Alma", "color": "#6366f1", "role": "lead", "enabled": true}],
				"goal": {
					"id": "goal_1",
					"roomThreadId": "th_room_1",
					"title": "Ship v2",
					"objective": "Coordinate release",
					"acceptanceCriteria": ["Tests green"],
					"decisions": [{"id": "dec_1", "text": "Use native UI", "byBotId": "alma", "at": "2026-12-17T00:00:00Z"}],
					"status": "executing",
					"tasks": [{"id": "gtask_1", "goalId": "goal_1", "title": "Build", "description": "Compile", "ownerBotId": "alma", "dependsOn": [], "status": "running", "artifacts": []}]
				},
				"runtime": {"speakingBotId": "alma", "queuedBotIds": [], "consecutiveBotTurns": 3}
			}`))
		case r.Method == "POST" && r.URL.Path == "/api/rooms/th_room_1/goal/status":
			lastGoalStatusMethod = r.Method
			_ = json.NewDecoder(r.Body).Decode(&lastGoalStatusBody)
			_, _ = w.Write([]byte(`{"id":"goal_1","status":"done"}`))
		case r.Method == "GET" && r.URL.Path == "/api/groups/targets":
			_, _ = w.Write([]byte(`{"targets":[{"targetKind":"team_channel","platform":"team","targetId":"th_team","targetName":"#ship"}],"memberships":[]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := NewClient(srv.URL)
	ctx := context.Background()

	list, err := c.ListBots(ctx, true)
	if err != nil {
		t.Fatalf("ListBots: %v", err)
	}
	if len(list.Bots) != 1 || len(list.Bots[0].Groups) != 1 || list.Bots[0].Groups[0].Platform != "telegram" {
		t.Fatalf("unexpected bots payload: %+v", list.Bots)
	}
	if len(list.Proposals) != 1 || list.Proposals[0].Input.Name != "Research" || list.Proposals[0].Reason != "Need research specialist" {
		t.Fatalf("unexpected proposals payload: %+v", list.Proposals)
	}

	tpls, _, err := c.ListBotTemplates(ctx)
	if err != nil || len(tpls) != 1 || tpls[0].ID != "designer" {
		t.Fatalf("ListBotTemplates: %v %+v", err, tpls)
	}

	room, err := c.CreateRoom(ctx, map[string]any{
		"title":        "Launch Squad",
		"mode":         "lead",
		"memberBotIds": []string{"alma"},
	})
	if err != nil {
		t.Fatalf("CreateRoom: %v", err)
	}
	if _, ok := lastCreateRoom["memberBotIds"]; !ok {
		t.Fatalf("CreateRoom did not send memberBotIds: %+v", lastCreateRoom)
	}
	if room.Goal == nil || room.Goal.Title != "Ship v2" || len(room.Goal.Tasks) != 1 || room.Runtime.ConsecutiveBotTurns != 3 {
		t.Fatalf("unexpected room decode: %+v", room)
	}

	if err := c.SetRoomGoalStatus(ctx, "th_room_1", "done"); err != nil {
		t.Fatalf("SetRoomGoalStatus: %v", err)
	}
	if lastGoalStatusMethod != "POST" || lastGoalStatusBody["status"] != "done" {
		t.Fatalf("unexpected goal status call: %s %+v", lastGoalStatusMethod, lastGoalStatusBody)
	}

	gt, err := c.ListGroupTargets(ctx)
	if err != nil || len(gt.Targets) != 1 || gt.Targets[0].TargetName != "#ship" {
		t.Fatalf("ListGroupTargets: %v %+v", err, gt)
	}
}
