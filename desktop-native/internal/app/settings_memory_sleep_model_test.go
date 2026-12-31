package app

import (
	"maps"
	"net/http"
	"sync/atomic"
	"testing"
)

// countPath counts the requests to one path on their way out.
type countPath struct {
	path string
	n    atomic.Int32
}

func (c *countPath) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Path == c.path {
		c.n.Add(1)
	}
	return http.DefaultTransport.RoundTrip(r)
}

func savedSleep(sh *settingsHarness) map[string]any {
	m, _ := lastPut(sh, "memory")["sleep"].(map[string]any)
	return m
}

const (
	sleepModelRow     = "Memory sleep model"
	sleepModelDefault = "Same as memory tool model"
)

// Memory Sleep takes a model of its own and gives it back with ↺. The memory
// tool model stays, and the model is not put through the tool picker's test,
// which turns slow ones down.
func TestMemorySleepModel(t *testing.T) {
	fxWithSys(t, "en-US") // the settings read again after a save name no language
	sh := modelResetHarness(t, "memory", map[string]any{"memory": map[string]any{
		"enabled": true, "toolModel": "p1:gpt-5-mini",
		"sleep": map[string]any{"enabled": true, "llmEnabled": true, "dailyTime": "04:30"},
	}})
	tests := &countPath{path: "/api/tool-model/test"}
	sh.a.client.HTTP.Transport = tests
	if _, ok := resetNear(sh, sleepModelRow); ok {
		t.Error("a reset with no model picked")
	}
	sh.click(t, sleepModelDefault)
	sh.frames(20)
	sh.click(t, "gpt-5-nano")
	sh.waitPut(t, 1)
	sh.frames(20)
	want := map[string]any{"enabled": true, "llmEnabled": true, "dailyTime": "04:30", "model": "p1:gpt-5-nano"}
	if got := savedSleep(sh); !maps.Equal(got, want) {
		t.Fatalf("saved sleep = %v, want %v", got, want)
	}
	if got := lastPut(sh, "memory")["toolModel"]; got != "p1:gpt-5-mini" {
		t.Errorf("the memory tool model is now %v", got)
	}
	if !sh.tt.HasText("gpt-5-nano") || sh.tt.HasText(sleepModelDefault) {
		t.Errorf("the row does not show the model picked: %q", sh.tt.Texts())
	}
	r, ok := resetNear(sh, sleepModelRow)
	if !ok {
		t.Fatalf("no reset on a model picked by hand: %q", sh.tt.Texts())
	}
	clickRect(sh, r)
	sh.waitPut(t, 2)
	sh.frames(5)
	want["model"] = ""
	if got := savedSleep(sh); !maps.Equal(got, want) {
		t.Fatalf("saved sleep = %v, want %v", got, want)
	}
	if !sh.tt.HasText(sleepModelDefault) {
		t.Errorf("the row does not go back to the memory tool model: %q", sh.tt.Texts())
	}
	if n := tests.n.Load(); n != 0 {
		t.Errorf("the tool picker's test ran %d times", n)
	}
}

// With nothing saved for Memory Sleep, picking a model saves its defaults
// too: a sleep of only a model would read as switched off.
func TestMemorySleepModelKeepsTheDefaults(t *testing.T) {
	sh := modelResetHarness(t, "memory", map[string]any{"memory": map[string]any{"enabled": true}})
	sh.click(t, sleepModelDefault)
	sh.frames(20)
	sh.click(t, "gpt-5-nano")
	sh.waitPut(t, 1)
	want := memSleepDefaults()
	want["model"] = "p1:gpt-5-nano"
	if got := savedSleep(sh); !maps.Equal(got, want) {
		t.Fatalf("saved sleep = %v, want %v", got, want)
	}
}

// No model merges: there is none to pick.
func TestMemorySleepModelNeedsTheMerge(t *testing.T) {
	sh := modelResetHarness(t, "memory", map[string]any{"memory": map[string]any{
		"enabled": true, "sleep": map[string]any{"enabled": true, "llmEnabled": false},
	}})
	if !sh.tt.HasText("Merge borderline duplicates with a model") || sh.tt.HasText(sleepModelRow) {
		t.Errorf("the model is offered with the merge off: %q", sh.tt.Texts())
	}
}

// The list's first row gives the model back too, saying what it falls back to.
func TestMemorySleepModelListClears(t *testing.T) {
	fxWithSys(t, "en-US")
	sh := modelResetHarness(t, "memory", map[string]any{"memory": map[string]any{
		"enabled": true, "toolModel": "p1:gpt-5-mini",
		"sleep": map[string]any{"enabled": true, "llmEnabled": true, "dailyTime": "04:30", "model": "p1:gpt-5-nano"},
	}})
	if sh.tt.HasText(sleepModelDefault) {
		t.Fatalf("default label shown while a sleep model is picked: %q", sh.tt.Texts())
	}
	sh.click(t, "gpt-5-nano")
	sh.frames(20)
	if !sh.tt.HasText(sleepModelDefault) {
		t.Fatalf("the list does not offer %q: %q", sleepModelDefault, sh.tt.Texts())
	}
	if sh.tt.HasText("Use default tool model") || sh.tt.HasText("None") {
		t.Errorf("the list shows another picker's reset wording: %q", sh.tt.Texts())
	}
	sh.click(t, sleepModelDefault)
	sh.waitPut(t, 1)
	sh.frames(40)
	want := map[string]any{"enabled": true, "llmEnabled": true, "dailyTime": "04:30", "model": ""}
	if got := savedSleep(sh); !maps.Equal(got, want) {
		t.Fatalf("saved sleep = %v, want %v", got, want)
	}
	if got := lastPut(sh, "memory")["toolModel"]; got != "p1:gpt-5-mini" {
		t.Errorf("the memory tool model is now %v", got)
	}
	if _, ok := resetNear(sh, sleepModelRow); ok {
		t.Error("the reset stayed after clearing from the list")
	}
	if !sh.tt.HasText(sleepModelDefault) {
		t.Errorf("the row does not go back to the memory tool model: %q", sh.tt.Texts())
	}
}
