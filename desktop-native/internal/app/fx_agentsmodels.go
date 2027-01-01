package app

// Agents' AgentModelSelector derives its list from useProviders(), kept
// current by the providers socket, like Team's (fx_team.go).
// fxAgentsModelsRefetch fetches the list again on /ws/providers' change
// events once the page has asked for it, keeping the list shown until
// the new one arrives, as SWR does.
func (a *App) fxAgentsModelsRefetch() {
	st, _ := a.sw.pages["agents"].(*agState)
	if st == nil {
		return
	}
	// A role needs a current provider digest before it can be confirmed.
	// Invalidate at once and let the next frame make one request.
	st.roleList = nil
	if !st.modelsAsked || st.loading || a.client == nil {
		return
	}
	a.chFetchAgentModels(func(opts []chModelOpt) { st.models = opts })
}
