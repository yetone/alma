package acpsession

// LaunchEnv is a one-off agent's env (testProvider's ACP probe):
// buildAcpEnv, then Claude Code's executable overrides, over the API env.
// No secrets and no thread env, as Node's probe has none.
func (m *Manager) LaunchEnv(command string, args []string, apiEnv map[string]*string) map[string]string {
	env := map[string]string{}
	for k, v := range m.d.Host.BuildAcpEnv(command, apiEnv, args) {
		env[k] = v
	}
	for k, v := range m.d.ClaudeExecutableEnv(command, args, apiEnv) {
		env[k] = v
	}
	return env
}

// DisposeLoose is disposeAcpProvider for an agent no session owns (the
// provider test's): its process tree is ended as a session's would be.
// immediate kills it with no grace, as on app quit.
func (m *Manager) DisposeLoose(a Agent, immediate bool) {
	m.d.Dispose(&Session{Key: "provider-test", Agent: a}, immediate)
}
