package threadshttp

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/ai/jsjson"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/routetest"
	"github.com/yetone/alma/server-go/internal/turns"
)

// openAIStringMax is the longest string an OpenAI request may carry in one
// field (HTTP 400 string_above_max_length on input[n].arguments).
const openAIStringMax = 1_048_576

func jsonObj(kv ...any) *jsonx.Object {
	o := jsonx.NewObject()
	for i := 0; i < len(kv); i += 2 {
		o.Set(kv[i].(string), kv[i+1])
	}
	return o
}

func widgetPart(id, cardID string, version int, html string) string {
	return string(jsonx.Marshal(jsonObj(
		"type", "tool-widgetRenderer",
		"toolCallId", id,
		"state", "output-available",
		"input", jsonObj("title", "Sales", "description", "By region", "html", html, "cardId", cardID, "version", float64(version)),
		"output", jsonObj("rendered", true, "cardId", cardID, "version", float64(version)),
	)))
}

// TestTurnMessagesLeaveOutLargeWidgetHTML: a card of over 1 MB of arguments
// in the history does not go back to the model with every later message. The
// path is the real one: the stored rows, TurnMessages, the history conversion.
func TestTurnMessagesLeaveOutLargeWidgetHTML(t *testing.T) {
	db, reg, _ := setupB26(t)
	thread(t, db, "t-w", "T", `{"activePath":["u1","a1","u2"],"_activePathRebuilt":true,"chronology":{"firstUserMessageAt":"2026-01-01T00:00:00.000Z","lastUserMessageAt":"2026-01-01T00:00:02.000Z","coverage":"active-path"}}`)
	small := `<p class="a">v1</p>`
	// Under the limit as text, over it once its quotes and newlines are escaped.
	big := strings.Repeat("<i a=\"\">\n</i>", 78_000)
	if len(big) >= openAIStringMax || len(jsonx.MarshalString(big)) <= openAIStringMax {
		t.Fatalf("the fixture is %d characters, %d escaped", len(big), len(jsonx.MarshalString(big)))
	}
	reply := `{"id":"a1","role":"assistant","parts":[` + widgetPart("card_1_v1", "card_1", 1, small) + `,` + widgetPart("card_1_v2", "card_1", 2, big) + `,{"type":"text","text":"done"}]}`
	for i, r := range [][2]string{
		{"u1", `{"id":"u1","role":"user","parts":[{"type":"text","text":"draw it"}]}`},
		{"a1", reply},
		{"u2", `{"id":"u2","role":"user","parts":[{"type":"text","text":"something else"}]}`},
	} {
		at := "2026-01-01T00:00:0" + string(rune('0'+i)) + ".000Z"
		message(t, db, r[0], "t-w", "", at, at)
		exec(t, db, `UPDATE chat_messages SET message = ? WHERE id = ?`, r[1], r[0])
	}

	got, err := TurnMessages(context.Background(), db, "t-w", TurnHistoryInput{HostZone: "UTC"})
	if err != nil {
		t.Fatal(err)
	}
	req := &turns.TurnHistoryRequest{}
	for _, m := range got.Messages {
		req.Messages = append(req.Messages, json.RawMessage(jsonx.Marshal(m)))
	}
	msgs, err := turns.ConvertHistory(req)
	if err != nil {
		t.Fatal(err)
	}
	args, results := map[string]string{}, map[string]bool{}
	for _, m := range msgs {
		for _, p := range m.Parts {
			switch p.Type {
			case "tool-call":
				b, err := jsjson.Marshal(p.Input)
				if err != nil {
					t.Fatal(err)
				}
				args[p.ToolCallID] = string(b)
			case "tool-result":
				results[p.ToolCallID] = true
			}
		}
	}
	for _, id := range []string{"card_1_v1", "card_1_v2"} {
		if args[id] == "" || !results[id] {
			t.Errorf("%s: call sent %v, result sent %v", id, args[id] != "", results[id])
		}
	}
	if n := len(args["card_1_v2"]); n > 2000 {
		t.Errorf("the large card's arguments are %d characters (a provider takes %d)", n, openAIStringMax)
	}
	for _, want := range []string{`"title":"Sales"`, `"description":"By region"`, `"cardId":"card_1"`, `"version":2`, "alma thread messages"} {
		if !strings.Contains(args["card_1_v2"], want) {
			t.Errorf("the large card's arguments lack %s", want)
		}
	}
	if want := jsonx.MarshalString(jsonObj("title", "Sales", "description", "By region", "html", small, "cardId", "card_1", "version", 1.0)); args["card_1_v1"] != want {
		t.Errorf("the small card changed: %s", args["card_1_v1"])
	}

	// What the user sees is the stored reply, whole.
	var stored string
	if err := db.QueryRow(`SELECT message FROM chat_messages WHERE id = 'a1'`).Scan(&stored); err != nil || stored != reply {
		t.Errorf("the stored reply changed (%v)", err)
	}
	rec, err := routetest.Do(t, reg, http.MethodGet, "/api/threads/t-w", "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(rec.Body.String(), jsonx.MarshalString(big)) {
		t.Error("the thread the clients read lost the card's HTML")
	}
}
