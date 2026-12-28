package app

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// provCustomDlg is the "Add Custom Provider" dialog's form.
type provCustomDlg struct {
	open                     bool
	pres                     presence
	name, baseURL, apiKey    string
	apiFormat, headers, icon string
	maxTokens, async         bool
	busy                     bool
}

// provACPDlg is the "Add Custom ACP Provider" dialog's form.
type provACPDlg struct {
	open            bool
	pres            presence
	name, cmd, args string
	busy            bool
}

type provDlgKey struct{}

// provDialog is ui/dialog.tsx's Dialog: a fixed layer with a bg-black/30
// backdrop-blur-[3px] backdrop and a centered max-w-md rounded-xl
// shadow-2xl panel (max-h-[90vh], scrolling) that fades and scales from
// .95 over 200ms; Escape and a backdrop click close it.
func (a *App) provDialog(c *ui.Context, p *theme.Palette, key string, pres *presence, open *bool, maxW float32, title func(), body func(), footer func()) {
	shown := pres.shown(*open)
	if !shown {
		return
	}
	ww, wh := c.Size()
	pw := min(maxW, ww-26)
	ui.Overlay(c, func() {
		root := ui.Box(c.Key(key)).Absolute().Left(0).Top(0).Right(0).Bottom(0).Modal()
		v := pres.progress(root, *open, dialogDuration, cssEaseOut)
		if root.OverlayShortcut(0, ui.KeyEscape) {
			*open = false
		}
		root.Children(func() {
			back := ui.Box(c.Key("backdrop")).Absolute().Left(0).Top(0).Right(0).Bottom(0)
			dnFrostFade(back, v, 3, ui.RGBA(0, 0, 0, 0.3)) // dn_modal.go: the panel fades, not the root
			// The centering layer is positioned too, so it paints above the
			// positioned backdrop; a click on it outside the panel is the
			// backdrop click.
			layer := ui.Column(c.Key("layer")).Absolute().Left(0).Top(0).Right(0).Bottom(0).Justify(ui.Center).AlignItems(ui.Center)
			bg, border := ui.RGBA(255, 255, 255, 1), ui.Hex("#e5e7eb").Alpha(0.6)
			if p.Dark {
				bg, border = ui.Hex("#262626"), ui.Hex("#404040").Alpha(0.5)
			}
			var panel ui.Element
			layer.Children(func() {
				panel = ui.Column(c.Key("panel")).Width(pw).MaxHeight(wh*0.9).Radius(radiusXl).Background(bg).Border(1, border).
					Shadow(n1DlgShadow(p.Dark)).TransformOrigin(0.5, 0.5).Clip().
					// Radix focuses the content, not its first input: the panel
					// takes the focus the modal moves in, without a ring.
					Focusable().FocusRing(false)
				pres.dialogPanel(panel, *open)
				panel.Children(func() {
					ui.Scroll(c.Key("panel-scroll")).Grow(1).Shrink(1).MinHeight(0).Children(func() {
						ui.Column(c).Children(func() {
							// DialogHeader: px-5 pt-5 pb-3 space-y-1.5.
							ui.Column(c.Key("hdr")).Padding(sgDialogPad, sgDialogPad, sgListItemPad, sgDialogPad).Gap(sgTight).Children(title)
							body()
							// DialogFooter: px-5 pb-5 pt-3, justify-end space-x-2.
							ui.Row(c.Key("ftr")).Padding(sgListItemPad, sgDialogPad, sgDialogPad, sgDialogPad).Gap(sgIconX).Justify(ui.End).AlignItems(ui.Center).Children(footer)
						})
					})
				})
			})
			if layer.Clicked() && *open {
				if _, _, over := panel.PointerPosition(); !over {
					*open = false
				}
			}
		})
	})
}

// provDialogTitle is DialogTitle: text-base font-medium leading-none
// tracking-tight text-gray-700.
func provDialogTitle(c *ui.Context, p *theme.Palette, icon *ui.SVG, s string) {
	col := ui.Hex("#364153")
	if p.Dark {
		col = ui.Hex("#e5e7eb")
	}
	ui.Row(c).Gap(sgIconX).AlignItems(ui.Center).Children(func() {
		if icon != nil {
			ui.Icon(c, icon).Size(16.25, 16.25).Shrink(0).TextColor(col)
		}
		ui.Text(c, s).FontSize(textBody).FontWeight(500).LineHeight(1).LetterSpacing(-0.325).TextColor(col)
	})
}

// provDialogDesc is DialogDescription: text-sm text-gray-500.
func provDialogDesc(c *ui.Context, p *theme.Palette, s string) {
	col := ui.Hex("#6a7282")
	if p.Dark {
		col = ui.Hex("#99a1af")
	}
	ui.Text(c, s).FontSize(textSm).LineHeight(lhSm).TextColor(col)
}

// provSwitchRow is a flex justify-between row of a text-sm font-medium
// title and its text-xs hint beside a Switch; boxed adds rounded-md
// border border-border/60 p-3. It reports a toggle.
func provSwitchRow(c *ui.Context, p *theme.Palette, title, hint string, on, boxed bool) bool {
	row := ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(sgStackY)
	if boxed {
		row.Radius(swCardRadius).Border(1, p.Border.Alpha(0.6)).Padding(sgListItemPad)
	}
	toggled := false
	row.Children(func() {
		ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Children(func() {
			ui.Text(c, title).FontSize(textSm).FontWeight(500).LineHeight(lhSm).TextColor(p.Foreground)
			if hint != "" {
				ui.Text(c, hint).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground)
			}
		})
		toggled = sSwitch(c.Key("sw"), p, title, on)
	})
	return toggled
}

// provAPIFormats is the API format Select's items.
var provAPIFormats = []selOpt{
	{"openai-chat", "Chat Completions (/chat/completions)"},
	{"openai-responses", "Responses (/responses)"},
	{"anthropic", "Anthropic Messages (/v1/messages)"},
}

// provOpenCustomDialog resets nothing: the TSX keeps the last draft
// until a provider is created.
func (a *App) provOpenCustomDialog(st *provState) {
	if st.custom.apiFormat == "" {
		st.custom.apiFormat = "openai-chat"
	}
	st.custom.open = true
}

// provCustomDialog is the Add Custom Provider dialog.
func (a *App) provCustomDialog(c *ui.Context, p *theme.Palette, st *provState) {
	d := &st.custom
	if d.apiFormat == "" {
		d.apiFormat = "openai-chat"
	}
	field := func(key, label string, fn func()) {
		ui.Column(c.Key(key)).Children(func() {
			provLabel(c, p, label)
			fn()
		})
	}
	hint := func(s string) {
		ui.Text(c, s).Margin(sgTight, 0, 0, 0).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground)
	}
	a.provDialog(c, p, "prov-custom-dialog", &d.pres, &d.open, 364, func() {
		provDialogTitle(c, p, nil, provT("settings.providersUi.addCustomProvider"))
	}, func() {
		ui.Column(c.Key("body")).Padding(0, sgDialogPad, sgDialogPad, sgDialogPad).Gap(sgStackY).Children(func() {
			field("name", provT("settings.providersUi.providerName"), func() {
				provInput(c.Key("cd-name"), p, &d.name, provT("settings.providersUi.myCustomProviderPlaceholder")).Radius(radiusMd)
			})
			provPickField(c, p, "icon", provT("settings.providersUi.icon"), func() {
				if v, ok := a.provIconPicker(c, p, st, "custom-dialog", d.icon, false); ok {
					d.icon = v
				}
				hint(provT("settings.providersUi.iconPickHint"))
			})
			field("base", provT("settings.providersUi.baseUrl"), func() {
				provInput(c.Key("cd-base"), p, &d.baseURL, "https://api.example.com/v1").Radius(radiusMd)
				provVersionHint(c, p, d.baseURL)
			})
			ui.Column(c.Key("key")).Children(func() {
				ui.RichText(c).Margin(0, 0, provFieldGap, 0).FontSize(textSm).LineHeight(lhSm).TextColor(p.Foreground).Children(func() {
					ui.Text(c, provT("settings.providersUi.apiKey")).FontWeight(500)
					ui.Text(c, " ("+i18n.T("common.optional", "optional")+")").TextColor(p.MutedForeground)
				})
				provInput(c.Key("cd-key"), p, &d.apiKey, "your-api-key").Radius(radiusMd).Password()
			})
			field("format", provT("settings.providersUi.apiFormat"), func() {
				if v, ok := a.provFitSelect(c, p, "prov-cd-format", d.apiFormat, provAPIFormats); ok {
					d.apiFormat = v
				}
				hint(provT("settings.providersUi.apiFormatHint"))
			})
			if d.apiFormat == "openai-chat" {
				if provSwitchRow(c.Key("maxtok"), p, provT("settings.providersUi.useMaxCompletionTokens"), provT("settings.providersUi.maxCompletionTokensHint"), d.maxTokens, false) {
					d.maxTokens = !d.maxTokens
				}
			}
			if provSwitchRow(c.Key("async"), p, provT("settings.providersUi.asyncImageGeneration"), provT("settings.providersUi.asyncImageGenerationHint"), d.async, true) {
				d.async = !d.async
			}
			ui.Column(c.Key("headers")).Margin(0, 0, sgIconX, 0).Children(func() {
				provLabel(c, p, provT("settings.providersUi.customHeadersJson"))
				provTextarea(c.Key("cd-headers"), p, &d.headers, "{\n  \"User-Agent\": \"claude-code/0.1.0\"\n}", 5, 12, true).Radius(radiusMd)
				hint(provT("settings.providersUi.customHeadersHint"))
			})
		})
	}, func() {
		if sButton(c.Key("cd-cancel"), p, btnOutline, provT("settings.providersUi.cancel"), false).Clicked() {
			d.open = false
		}
		ok := strings.TrimSpace(d.name) != "" && strings.TrimSpace(d.baseURL) != ""
		if sButton(c.Key("cd-add"), p, btnPrimary, provT("settings.providersUi.addProvider"), !ok || d.busy).Clicked() && ok {
			a.provCreateCustom(st)
		}
	})
}

// provCreateCustom is createCustomProvider.
func (a *App) provCreateCustom(st *provState) {
	d := &st.custom
	if a.client == nil {
		return
	}
	mode := "sync"
	if d.async {
		mode = "async"
	}
	body := map[string]any{
		"name": strings.TrimSpace(d.name), "type": "custom", "apiKey": strings.TrimSpace(d.apiKey), "baseURL": strings.TrimSpace(d.baseURL), "apiFormat": d.apiFormat,
		"useMaxCompletionTokens": d.maxTokens, "imageGenerationMode": mode, "models": []string{}, "enabled": true,
	}
	if strings.TrimSpace(d.headers) != "" {
		body["customHeaders"] = strings.TrimSpace(d.headers)
	} else {
		body["customHeaders"] = nil
	}
	if d.icon != "" {
		body["icon"] = d.icon
	} else {
		body["icon"] = nil
	}
	d.busy = true
	client := a.client
	go func() {
		pr, err := client.ProvCreate(a.ctx, body)
		a.update(func() {
			d.busy = false
			if err != nil {
				a.showError(err.Error())
				return
			}
			a.gb1Track("provider_custom_added", map[string]any{"provider_name": body["name"]}) // gb1_analytics.go
			*d = provCustomDlg{apiFormat: "openai-chat", pres: d.pres}
			if pr != nil {
				st.active = pr.ID
			}
			a.provLoad(st)
			a.provModelsChanged()
		})
	}()
}

// provACPDialog is the Add Custom ACP Provider dialog.
func (a *App) provACPDialog(c *ui.Context, p *theme.Palette, st *provState) {
	d := &st.acpDlg
	hint := func(s string) {
		ui.Text(c, s).Margin(sgTight, 0, 0, 0).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground)
	}
	a.provDialog(c, p, "prov-acp-dialog", &d.pres, &d.open, 364, func() {
		provDialogTitle(c, p, siProvTerminal, provT("settings.providersUi.addCustomAcpProvider"))
	}, func() {
		ui.Column(c.Key("body")).Padding(0, sgDialogPad, sgDialogPad, sgDialogPad).Gap(sgStackY).Children(func() {
			ui.Column(c.Key("name")).Children(func() {
				provLabel(c, p, provT("settings.providersUi.providerName"))
				provInput(c.Key("ad-name"), p, &d.name, provT("settings.providersUi.myCustomAcpProviderPlaceholder")).Radius(radiusMd)
			})
			ui.Column(c.Key("cmd")).Children(func() {
				provLabel(c, p, provT("settings.providersUi.command"))
				provInput(c.Key("ad-cmd"), p, &d.cmd, provT("settings.providersUi.commandPlaceholder")).Radius(radiusMd)
				hint(provT("settings.providersUi.cliCommandHint"))
			})
			ui.Column(c.Key("args")).Children(func() {
				provLabel(c, p, provT("settings.providersUi.argumentsOptional"))
				provInput(c.Key("ad-args"), p, &d.args, provT("settings.providersUi.argsPlaceholder")).Radius(radiusMd)
				hint(provT("settings.providersUi.argsHint"))
			})
			ui.Column(c.Key("note")).Padding(sgListItemPad).Gap(sgTextY).Radius(radiusMd).Background(p.Muted.Alpha(0.5)).Children(func() {
				ui.Text(c, provT("settings.providersUi.note")).FontSize(textXs).FontWeight(500).LineHeight(lhXs).TextColor(p.MutedForeground)
				ui.Text(c, provT("settings.providersUi.acpNote")).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground)
			})
		})
	}, func() {
		if sButton(c.Key("ad-cancel"), p, btnOutline, provT("settings.providersUi.cancel"), false).Clicked() {
			d.open = false
		}
		ok := strings.TrimSpace(d.name) != "" && strings.TrimSpace(d.cmd) != ""
		if sButton(c.Key("ad-add"), p, btnPrimary, provT("settings.providersUi.addCustomAcpProvider"), !ok || d.busy).Clicked() && ok {
			a.provCreateACP(st)
		}
	})
}

// provSplitArgs is acpArgs.split(' ').filter(Boolean).
func provSplitArgs(s string) []string {
	out := []string{}
	for _, f := range strings.Split(s, " ") {
		if f != "" {
			out = append(out, f)
		}
	}
	return out
}

// provCreateACP is createCustomACPProvider.
func (a *App) provCreateACP(st *provState) {
	d := &st.acpDlg
	if a.client == nil {
		return
	}
	body := map[string]any{
		"name": strings.TrimSpace(d.name), "type": "acp", "apiKey": "acp-provider", "baseURL": "", "models": []string{}, "enabled": true,
		"acpCommand": strings.TrimSpace(d.cmd), "acpArgs": provSplitArgs(d.args),
	}
	d.busy = true
	client := a.client
	go func() {
		pr, err := client.ProvCreate(a.ctx, body)
		a.update(func() {
			d.busy = false
			if err != nil {
				a.showError(err.Error())
				return
			}
			d.open = false
			d.name, d.cmd, d.args = "", "", ""
			if pr != nil {
				st.active = pr.ID
			}
			a.provLoad(st)
			a.provModelsChanged()
		})
	}()
}

// provConfirmDelete is the confirm() before deleteProvider.
func (a *App) provConfirmDelete(c *ui.Context, p *theme.Palette, st *provState) {
	if !st.confirmOpen {
		return
	}
	id := st.confirmDelete
	msg := provT("settings.providers.deleteProviderConfirm")
	detail := ""
	if agyManaged(st.byID(id)) {
		detail = provT("settings.providersUi.agyRemoveHint")
	}
	if ui.AlertDialog(c, &st.confirmOpen, msg, detail, provT("settings.providersUi.cancel"), i18n.T("common.delete", "Delete")) == 1 {
		a.provDelete(st, id)
	}
}

// provDelete is deleteProvider.
func (a *App) provDelete(st *provState, id string) {
	if a.client == nil {
		return
	}
	client := a.client
	go func() {
		err := client.ProvDelete(a.ctx, id)
		a.update(func() {
			if err != nil {
				a.showError(err.Error())
				return
			}
			if st.active == id {
				st.active = "openai"
				if agyManaged(st.byID(id)) {
					st.active = agyProviderID
				}
			}
			a.provLoad(st)
			a.provModelsChanged()
		})
	}()
}
