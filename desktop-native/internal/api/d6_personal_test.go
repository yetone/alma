package api

import (
	"encoding/json"
	"testing"
)

// The personal overview's followFromAnyThread: a server that has the
// setting decodes it, and one that predates it (the field absent) reads as
// off, never on.
func TestD6PersonalSettingsFollowFromAnyThread(t *testing.T) {
	var ov D6PersonalOverview
	body := `{"settings":{"threadId":null,"reportResults":true,"followFromAnyThread":true,
		"permissions":{"web":"allow"},"dailyBudgetUsd":5,"routing":{"email":true}}}`
	if err := json.Unmarshal([]byte(body), &ov); err != nil {
		t.Fatal(err)
	}
	if !ov.Settings.FollowFromAnyThread {
		t.Fatal("followFromAnyThread:true did not decode")
	}
	var old D6PersonalOverview
	if err := json.Unmarshal([]byte(`{"settings":{"reportResults":true}}`), &old); err != nil {
		t.Fatal(err)
	}
	if old.Settings.FollowFromAnyThread {
		t.Fatal("an absent followFromAnyThread must default to false")
	}
}
