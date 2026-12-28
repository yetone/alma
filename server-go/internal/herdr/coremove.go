package herdr

import (
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// moveTabTo is tab.move with a workspace_id: the tab goes to the end of that
// workspace, with its terminals and what runs in them untouched. The folder
// they are in stays theirs. A workspace whose last tab leaves is kept, as
// one whose last tab is closed is (corekept.go).
//
// The window goes first and the terminals' labels after it: CoreSnapshot
// takes the window's word, so nothing shows in both places in between.
func (s *CoreSource) moveTabTo(tabID, workspaceID string) (any, error) {
	from, tab, err := s.findTab(tabID)
	if err != nil {
		return nil, err
	}
	to, err := s.findSpace(workspaceID)
	if err != nil {
		return nil, err
	}
	fromID, _ := strAt(from, "id")
	toID, _ := strAt(to, "id")
	if fromID == toID {
		return okResult(), nil
	}
	moved := terminalsIn(val(tab, "root"), nil)
	far, _, isFar, _, _ := s.tabCreateTarget(to)
	if !isFar {
		far = ""
	}
	if len(moved) > 0 && s.farMachine(moved[0]) != far {
		return nil, &RPCError{Code: "other_machine", Message: "that workspace is on another computer"}
	}

	live, err := s.liveTerminals()
	if err != nil {
		return nil, err
	}
	doc, err := s.Layout()
	if err != nil {
		return nil, err
	}
	laidOut := append([]string{}, moved...)
	for _, v := range spacesOf(doc) {
		tabs, _ := val(objOf(v), "tabs").([]any)
		for _, tv := range tabs {
			laidOut = terminalsIn(val(objOf(tv), "root"), laidOut)
		}
	}
	// left: terminals only their label puts in the old workspace.
	left := false
	for _, t := range live {
		sp, _ := labelOf(t, SpaceLabel)
		left = left || fromID != "" && sp == fromID && firstIndex(laidOut, addressOf(t)) < 0
	}
	stay := s.keptSpace(from, moved)

	want := val(tab, "id")
	placed := false // the window has it in the new one
	if _, err := s.editLayout(func(spaces []any) ([]any, any) {
		var goes any
		placed = false
		listed, target := false, -1
		for i, v := range spaces {
			sp := objOf(v)
			if sp == nil {
				continue
			}
			if val(sp, "id") == toID {
				target = i
			}
			if val(sp, "id") != fromID {
				continue
			}
			listed = true
			tabs, _ := val(sp, "tabs").([]any)
			rest := []any{}
			for _, tv := range tabs {
				if val(objOf(tv), "id") == want {
					goes = tv
				} else {
					rest = append(rest, tv)
				}
			}
			sp.Set("tabs", rest)
			if len(rest) == 0 && !left && stay != nil {
				markKept(sp, stay)
			}
		}
		if !listed && !left && stay != nil {
			spaces = append(spaces, stay)
		}
		if goes == nil {
			return spaces, nil // only its terminals' labels say where it is
		}
		placed = true
		if target < 0 {
			// One only its terminals name. Herdr.app reads both as strings.
			name, _ := strAt(to, "name")
			folder, _ := strAt(to, "folder")
			target = len(spaces)
			spaces = append(spaces, obj("id", toID, "folder", folder, "name", name, "tabs", []any{}))
		}
		sp := objOf(spaces[target])
		tabs, _ := val(sp, "tabs").([]any)
		sp.Set("tabs", append(append([]any{}, tabs...), goes))
		sp.Delete(KeptSpaceMark)
		return spaces, nil
	}); err != nil {
		return nil, err
	}
	for _, a := range moved {
		_, err := s.client.Call("terminal.label", obj("terminal", a, "labels", obj(SpaceLabel, toID)), 3*time.Second)
		if err != nil && !placed {
			return nil, err
		}
	}
	return okResult(), nil
}

// farMachine is the other computer a terminal runs on, "" for this one; a
// WSL distro is this one's, as in tabCreateTarget.
func (s *CoreSource) farMachine(address string) string {
	name := MachineOf(address)
	if name == "" {
		return ""
	}
	if wslDistroOf(s.machineTarget(func(m *jsonx.Object) bool { return val(m, "name") == name })) != "" {
		return ""
	}
	return name
}
