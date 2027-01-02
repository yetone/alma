//go:build !windows

package winpath

// Now is Windows' only: elsewhere a login shell is asked instead.
func Now() string { return "" }

// WithTools, PowerShell and Repair are Windows' only too.
func WithTools(env []string) []string { return env }

func PowerShell() string { return "powershell.exe" }

func Repair() {}
