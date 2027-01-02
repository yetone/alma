package api

import "encoding/base64"

// MachineGitWorkspace is the id the git routes take for the folder dir on
// machine, one of Herdr Core's: there is no workspace for it (server-go
// internal/workspaces/machinegit.go reads it).
func MachineGitWorkspace(machine, dir string) string {
	return "machine~" + base64.RawURLEncoding.EncodeToString([]byte(machine+"\x00"+dir))
}
