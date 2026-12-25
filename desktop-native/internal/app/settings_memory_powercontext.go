package app

import (
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

type powerContextState struct {
	project string
	loaded  *powerContextList
}

type powerContextList struct {
	url             string
	loading, failed bool
	scopes          []api.PowerContextScope
}

const pcScopePath = "memory.powerContext.scopes"

func (s *settingsWindow) pcScope(project string) string {
	scopes, _ := s.raw(pcScopePath).(map[string]any)
	id, _ := scopes[project].(string)
	return id
}

func (s *settingsWindow) setPCScope(project, id string) {
	scopes, _ := s.raw(pcScopePath).(map[string]any)
	if scopes == nil {
		scopes = map[string]any{}
	}
	// Workspace IDs are opaque keys. Keep an explicit empty value on unbind
	// because the settings API deep-merges the patch.
	scopes[project] = strings.TrimSpace(id)
	s.set(pcScopePath, scopes)
}

func (a *App) powerContextCard(c *ui.Context, p *theme.Palette, s *settingsWindow, st *powerContextState) {
	T := i18n.T
	sCard(c, p, func() {
		sH3(c, p, "PowerContext", 0)
		sStack(c, sgCardGap, func() {
			ui.Column(c).Gap(sgStackY).Children(func() {
				sFieldLabel(c, p, T("settings.memory.pcServer", "Server URL"))
				s.netSInput(c, p, "memory.powerContext.serverUrl", "http://127.0.0.1:8000", false, false)
				url := strings.TrimSpace(s.str("memory.powerContext.serverUrl"))
				if st.loaded != nil && st.loaded.url != url {
					st.loaded = nil
				}
				busy := st.loaded != nil && st.loaded.loading
				if memButton(c.Key("pc-load"), p, memBtnOutline, memBtnSm, siMemRefreshCw, sgIconX, busy, T("settings.memory.pcLoad", "Load scopes"), busy || a.client == nil).Clicked() {
					list := &powerContextList{url: url, loading: true}
					st.loaded = list
					client := a.client
					go func() {
						scopes, err := client.PowerContextScopes(a.ctx, url)
						a.update(func() {
							list.loading = false
							list.failed = err != nil
							list.scopes = scopes
						})
					}()
				}
				if st.loaded != nil && st.loaded.failed {
					ui.Text(c, T("settings.memory.pcFailed", "")).FontSize(textXs).TextColor(p.Destructive)
				} else if st.loaded != nil && !busy && len(st.loaded.scopes) == 0 {
					sHint(c, p, T("settings.memory.pcEmpty", ""), 0)
				}
			})
			ui.Column(c).Gap(sgStackY).Children(func() {
				projects := []selOpt{{"default", T("settings.memory.pcPersonal", "Chats without a project")}}
				if st.project == "" {
					st.project = "default"
				}
				for _, ws := range a.ux42Projects("") {
					if ws.ID != "" && ws.ID != "default" {
						projects = append(projects, selOpt{ws.ID, sbWsName(ws)})
					}
				}
				sFieldLabel(c, p, T("settings.memory.pcProject", "Project"))
				if v, ok := s.sSelect(c, p, "pc-project", st.project, projects); ok {
					st.project = v
				}
				sFieldLabel(c, p, "Scope ID")
				scope := s.pcScope(st.project)
				if st.loaded != nil && len(st.loaded.scopes) > 0 {
					options := []selOpt{{"", T("settings.memory.pcUnbound", "Unbound")}}
					for _, item := range st.loaded.scopes {
						options = append(options, selOpt{item.ID, item.Title + " · " + item.ID})
					}
					if v, ok := s.sSelect(c, p, "pc-scope-"+st.project, scope, options); ok {
						s.setPCScope(st.project, v)
						scope = v
					}
				}
				if mcMonoInput(c.Key("pc-id-"+st.project), p, &scope, "scp_…").Changed() {
					s.setPCScope(st.project, scope)
				}
				sHint(c, p, T("settings.memory.pcBinding", ""), 0)
			})
			memCheckRow(c, p, s, "memory.autoRetrieve", T("settings.memory.autoRetrieve", "Auto Retrieve Memories"), T("settings.memory.pcRecall", ""))
			memCheckRow(c, p, s, "memory.powerContext.autoCapture", T("settings.memory.pcCapture", "Capture user messages"), T("settings.memory.pcCaptureHint", ""))
		})
	})
}
