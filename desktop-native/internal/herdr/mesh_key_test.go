package herdr

import "testing"

func TestParseSnapshotTerminalAndMachineID(t *testing.T) {
	s := ParseSnapshotJSON([]byte(`{
		"workspaces": [{"workspace_id": "hc:w1", "label": "alma"}],
		"tabs": [
			{"tab_id": "hc:tb1", "workspace_id": "hc:w1", "number": 1},
			{"tab_id": "hc:tb2", "workspace_id": "hc:w1", "number": 2},
			{"tab_id": "legacy:tb3", "workspace_id": "hc:w1", "number": 3}
		],
		"panes": [
			{"pane_id": "hc:t1", "workspace_id": "hc:w1", "tab_id": "hc:tb1", "terminal_id": "t1", "machine_id": "core-mac", "agent": "claude", "agent_status": "idle"},
			{"pane_id": "hc:2.100/t1", "workspace_id": "hc:w1", "tab_id": "hc:tb2", "terminal_id": "2.100/t1", "machine_id": "core-2100", "agent": "codex", "agent_status": "done"},
			{"pane_id": "legacy:p3", "workspace_id": "hc:w1", "tab_id": "legacy:tb3", "agent": "claude", "agent_status": "idle"}
		]
	}`))
	if len(s.Panes) != 3 {
		t.Fatalf("len(Panes) = %d, want 3", len(s.Panes))
	}
	if s.Panes[0].TerminalID != "t1" || s.Panes[0].MachineID != "core-mac" {
		t.Fatalf("pane 0 = %+v", s.Panes[0])
	}
	if s.Panes[1].TerminalID != "2.100/t1" || s.Panes[1].MachineID != "core-2100" {
		t.Fatalf("pane 1 = %+v", s.Panes[1])
	}
	if s.Panes[2].TerminalID != "" || s.Panes[2].MachineID != "" {
		t.Fatalf("pane 2 = %+v", s.Panes[2])
	}
}

func TestPaneMeshKey(t *testing.T) {
	cases := []struct {
		name     string
		pane     Pane
		wantKey  string
		wantOwn  bool
		wantOK   bool
	}{
		{
			name:    "own terminal",
			pane:    Pane{MachineID: "core-b", TerminalID: "t1"},
			wantKey: "core-b|t1", wantOwn: true, wantOK: true,
		},
		{
			name:    "ssh mirrored terminal",
			pane:    Pane{MachineID: "core-b", TerminalID: "2.100/t1"},
			wantKey: "core-b|t1", wantOwn: false, wantOK: true,
		},
		{
			name:    "missing machine_id",
			pane:    Pane{TerminalID: "2.100/t1"},
			wantKey: "", wantOwn: false, wantOK: false,
		},
		{
			name:    "missing terminal_id",
			pane:    Pane{MachineID: "core-b"},
			wantKey: "", wantOwn: false, wantOK: false,
		},
		{
			name:    "empty machine prefix before slash",
			pane:    Pane{MachineID: "core-b", TerminalID: "/t1"},
			wantKey: "", wantOwn: false, wantOK: false,
		},
		{
			name:    "empty terminal suffix after slash",
			pane:    Pane{MachineID: "core-b", TerminalID: "2.100/"},
			wantKey: "", wantOwn: false, wantOK: false,
		},
		{
			name:    "both empty",
			pane:    Pane{},
			wantKey: "", wantOwn: false, wantOK: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			key, own, ok := tc.pane.MeshKey()
			if key != tc.wantKey || own != tc.wantOwn || ok != tc.wantOK {
				t.Fatalf("MeshKey() = (%q, %v, %v), want (%q, %v, %v)", key, own, ok, tc.wantKey, tc.wantOwn, tc.wantOK)
			}
		})
	}
}

func TestSnapshotDeltaPreservesMeshFields(t *testing.T) {
	prev := map[string]any{
		"workspaces": []any{map[string]any{"workspace_id": "hc:w1", "label": "alma"}},
		"tabs":       []any{map[string]any{"tab_id": "hc:tb1", "workspace_id": "hc:w1", "number": float64(1)}},
		"panes": []any{
			map[string]any{
				"pane_id": "hc:2.100/t1", "workspace_id": "hc:w1", "tab_id": "hc:tb1",
				"terminal_id": "2.100/t1", "machine_id": "core-2100", "agent": "claude", "agent_status": "working",
			},
		},
	}
	delta := map[string]any{
		"lists": map[string]any{
			"panes": map[string]any{
				"upsert": []any{
					map[string]any{
						"pane_id": "hc:2.100/t1", "workspace_id": "hc:w1", "tab_id": "hc:tb1",
						"terminal_id": "2.100/t1", "machine_id": "core-2100", "agent": "claude", "agent_status": "done",
					},
				},
			},
		},
	}
	next, ok := applySnapshotDelta(prev, delta)
	if !ok {
		t.Fatal("applySnapshotDelta returned false")
	}
	snap := ParseSnapshot(next)
	if len(snap.Panes) != 1 {
		t.Fatalf("len(Panes) = %d", len(snap.Panes))
	}
	key, own, ok := snap.Panes[0].MeshKey()
	if !ok || own || key != "core-2100|t1" {
		t.Fatalf("MeshKey() = (%q, %v, %v), want (core-2100|t1, false, true)", key, own, ok)
	}
}
