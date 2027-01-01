package app

import "testing"

func TestCustomAgentShellSettings(t *testing.T) {
	sAdvOpen = map[string]bool{"general": true}
	t.Cleanup(func() { sAdvOpen = map[string]bool{} })
	sh := newSettingsHarness(t, "general", 4200)
	sh.frames(20)
	sh.click(t, "Auto (Git Bash if installed)")
	sh.frames(5)
	sh.click(t, "Custom")
	sh.frames(10)
	if !sh.tt.HasText("Executable") || !sh.tt.HasText("Arguments") {
		t.Fatalf("custom fields missing: %q", sh.tt.Texts())
	}
	sh.click(t, "Bash")
	sh.frames(5)
	sh.click(t, "PowerShell")
	sh.frames(10)
	sh.click(t, "pwsh.exe")
	sh.tt.Type("powershell.exe")
	sh.frames(10)
	sh.waitPut(t, 1)
	sh.frames(80)
	sh.mu.Lock()
	defer sh.mu.Unlock()
	g, _ := sh.puts[len(sh.puts)-1]["general"].(map[string]any)
	custom, _ := g["customAgentShell"].(map[string]any)
	args, _ := custom["args"].([]any)
	if custom["enabled"] != true || custom["type"] != "powershell" || custom["path"] != "powershell.exe" ||
		len(args) != 2 || args[0] != "-NoProfile" || args[1] != "-Command" {
		t.Fatalf("saved %v", sh.puts)
	}
}
