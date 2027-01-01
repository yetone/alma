package threadshttp

import (
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

func TestPresendRowsOfOutsideNotice(t *testing.T) {
	v, err := jsonx.Parse([]byte(`{
		"messages": [
			{
				"id": "r-u1",
				"message": {"id": "u1", "role": "user", "parts": [{"type": "text", "text": "hi"}]},
				"metadata": {"source": "app"}
			},
			{
				"id": "r-a1",
				"message": {"id": "a1", "role": "assistant", "parts": [{"type": "text", "text": "ok"}]},
				"metadata": {"isCompacted": false, "usage": {"inputTokens": 12000, "outputTokens": 100}}
			},
			{
				"id": "r-pn",
				"message": {"id": "pn-1", "role": "assistant", "parts": [{"type": "text", "text": "done"}]},
				"metadata": {"personal": {"type": "message", "kind": "dispatch"}}
			},
			{
				"id": "r-tn-msg",
				"message": {"id": "tn-1", "role": "assistant", "parts": [{"type": "text", "text": "alert"}], "metadata": {"threadNotice": true}},
				"metadata": {}
			},
			{
				"id": "r-tn-row",
				"message": {"id": "tn-2", "role": "assistant", "parts": [{"type": "text", "text": "alert2"}]},
				"metadata": {"threadNotice": true}
			}
		]
	}`))
	if err != nil {
		t.Fatal(err)
	}
	rows, err := PresendRowsOf(v.(*jsonx.Object))
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 5 {
		t.Fatalf("len = %d, want 5", len(rows))
	}
	wants := []string{
		`{"id":"r-u1","uiId":"u1","role":"user","metadata":{}}`,
		`{"id":"r-a1","uiId":"a1","role":"assistant","metadata":{"isCompacted":false,"usage":{"inputTokens":12000,"outputTokens":100}}}`,
		`{"id":"r-pn","uiId":"pn-1","role":"assistant","metadata":{"isOutsideNotice":true}}`,
		`{"id":"r-tn-msg","uiId":"tn-1","role":"assistant","metadata":{"isOutsideNotice":true}}`,
		`{"id":"r-tn-row","uiId":"tn-2","role":"assistant","metadata":{"isOutsideNotice":true}}`,
	}
	for i, want := range wants {
		if got := string(jsonx.Marshal(rows[i])); got != want {
			t.Errorf("row %d:\n got %s\nwant %s", i, got, want)
		}
	}
}
