package app

import "testing"

// TestScreenRelockSetting: the computer is locked again by default; the
// switch writes an explicit false, the only value the server reads as off
// (electron/screen-relock.ts), and back.
func TestScreenRelockSetting(t *testing.T) {
	s := &settingsWindow{local: map[string]any{}, saved: map[string]any{}}
	if !s.on(screenRelockPath) {
		t.Fatal("default: want on (locked again)")
	}
	s.flip(screenRelockPath)
	scr, _ := s.local["screen"].(map[string]any)
	if v, ok := scr["relockWhenPhoneLeaves"].(bool); !ok || v {
		t.Fatalf("after one flip: screen = %#v, want relockWhenPhoneLeaves: false", s.local["screen"])
	}
	if !s.dirty() {
		t.Fatal("the flip is an edit to save")
	}
	s.flip(screenRelockPath)
	if !s.on(screenRelockPath) {
		t.Fatal("after two flips: want on")
	}
}

// TestScreenLockWhenPhoneLeavesSetting: off by default; the switch writes an
// explicit true, the only value the server reads as on
// (electron/screen-relock.ts), and back.
func TestScreenLockWhenPhoneLeavesSetting(t *testing.T) {
	s := &settingsWindow{local: map[string]any{}, saved: map[string]any{}}
	if s.on(screenLockWhenPhoneLeavesPath) {
		t.Fatal("default: want off")
	}
	s.flip(screenLockWhenPhoneLeavesPath)
	scr, _ := s.local["screen"].(map[string]any)
	if v, ok := scr["lockWhenPhoneLeaves"].(bool); !ok || !v {
		t.Fatalf("after one flip: screen = %#v, want lockWhenPhoneLeaves: true", s.local["screen"])
	}
	if !s.dirty() {
		t.Fatal("the flip is an edit to save")
	}
	s.flip(screenLockWhenPhoneLeavesPath)
	if s.on(screenLockWhenPhoneLeavesPath) {
		t.Fatal("after two flips: want off")
	}
}
