package app

// What of a Settings section outlives its window (swKeepers, settings.go).
// Closing Settings to fetch a key or finish a sign-in in the browser used
// to drop a half-filled dialog and the provider that was open (X:
// @gpt666666): the next window now opens on the same page, the dialog up
// with what was typed. Cancel or a save closes the dialog first, so then
// nothing is kept.

func init() {
	// Providers: a dialog being filled in, or a sign-in still running,
	// keeps the whole page (the sign-in's poll and an add in flight write
	// to it); otherwise only the provider that was open.
	swKeepers["providers"] = func(_ *App, v any) any {
		st, ok := v.(*provState)
		if !ok {
			return nil
		}
		if st.custom.open || st.custom.busy || st.acpDlg.open || st.acpDlg.busy || st.opts.open || st.connecting != "" ||
			st.agyDlg.open || st.agyDlg.saving {
			st.confirmOpen, st.confirmDelete = false, ""
			st.pops = nil
			return st
		}
		if st.active != "" {
			return &provState{active: st.active}
		}
		return nil
	}
	swRevivers["providers"] = func(a *App, v any) {
		if st, ok := v.(*provState); ok && st.asked {
			a.provLoad(st)
		}
	}

	// MCP: the Add, Edit and Install dialogs (a URL, headers, an env key).
	swKeepers["mcp"] = func(_ *App, v any) any {
		st, ok := v.(*mcState)
		if !ok {
			return nil
		}
		if !st.add.open && !st.edit.open && !st.inst.open && !st.form.saving && !st.instBusy {
			return nil
		}
		st.del.open, st.res.open = false, false
		return st
	}
	swRevivers["mcp"] = func(a *App, v any) {
		if st, ok := v.(*mcState); ok && st.asked && a.client != nil {
			a.mcLoadServers(st)
			a.mcLoadResources(st)
		}
	}

	// Secrets: the add / edit dialog.
	swKeepers["secrets"] = func(_ *App, v any) any {
		st, ok := v.(*secSState)
		if !ok || (!st.dlgOpen && !st.saving) {
			return nil
		}
		st.delOpen, st.del = false, ""
		return st
	}
	swRevivers["secrets"] = func(a *App, v any) {
		if st, ok := v.(*secSState); ok && st.loaded {
			a.secSLoad(st)
		}
	}

	// Channels: the email account form (an app password from the
	// provider's site). Only the form: the rest of the page loads afresh.
	swKeepers["channels"] = func(_ *App, v any) any {
		st, ok := v.(*chState)
		if !ok || !st.em.showAdd || st.em.formBusy != "" {
			return nil
		}
		return &chState{tab: st.tab, em: chEmailState{
			showAdd: true, editingID: st.em.editingID, form: st.em.form,
			formInit: true, filter: st.em.filter,
		}}
	}
}
