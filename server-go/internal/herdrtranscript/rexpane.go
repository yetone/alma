package herdrtranscript

// paneInEnv is the pane a command line followed by its environment runs in:
// herdr's id, else Herdr Core's, else the Rex block it is in as Alma names
// it (herdr.RexPrefix). Herdr's come first: its panes may be in a herdr
// started from Rex.
func paneInEnv(command string) (string, bool) {
	if pane, ok := envValue(command, "HERDR_PANE_ID=", "HC_TERMINAL_ID="); ok {
		return pane, true
	}
	return rexPaneInEnv(command)
}

func rexPaneInEnv(command string) (string, bool) {
	if block, ok := envValue(command, "REX_BLOCK="); ok {
		return "rx:" + block, true
	}
	return "", false
}
