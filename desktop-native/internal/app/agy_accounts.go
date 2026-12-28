package app

import (
	"context"
	"errors"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

const agyProviderID = "antigravity-acp"

// Only a local Windows desktop can open an interactive agy console on the
// same computer that will run the account. Never send a local path to a relay.
var agyLogin func(context.Context) (string, error)
var errAgyInstall = errors.New("an updated agy CLI is required")

func (a *App) agyAccountsLocal() bool {
	if agyLogin == nil || a.client == nil || a.client.Remote || a.rcRemote() {
		return false
	}
	base, err := url.Parse(a.client.Base)
	return err == nil && hoLoopback(strings.ToLower(base.Hostname()))
}

func agyManaged(p *api.ProvConfig) bool {
	return agyLogin != nil && p != nil && p.Type == "acp" && p.AcpCommand == "agy" &&
		strings.HasPrefix(p.ID, agyProviderID+"-profile-") && p.AcpEnv["GEMINI_HOME"] != ""
}

// Use agy's normal layout under a private home. The CLI can then read the
// same profile with 'usage', which doesn't take the ACP directory flags.
func agyProfile(home string) ([]string, map[string]string) {
	dir := filepath.Join(home, ".gemini")
	return []string{"acp", "--gemini-dir", dir, "--app-data-dir", "antigravity-cli"}, map[string]string{
		"GEMINI_HOME": dir, "AGY_CLI_FORCE_FILE_TOKEN_STORAGE": "1",
		"AGY_ACP_FORCE_FILE_STORAGE": "1", "AGY_CLI_DISABLE_AUTO_UPDATE": "true",
		"GEMINI_API_KEY": "", "GOOGLE_API_KEY": "", "GOOGLE_APPLICATION_CREDENTIALS": "", "GOOGLE_GENAI_USE_VERTEXAI": "",
	}
}

func agyAccountBody(home, name string) map[string]any {
	body := provPredefBody(provPredefByID(agyProviderID), "")
	body["id"], body["name"] = agyProviderID+"-"+filepath.Base(home), name
	body["acpArgs"], body["acpEnv"] = agyProfile(home)
	return body
}

type agyAccountDialog struct {
	open   bool
	pres   presence
	name   string
	err    string
	cancel context.CancelFunc
	home   string // login succeeded, keep it for a retry if saving fails
	saving bool
}

func (a *App) agyAccounts(c *ui.Context, p *theme.Palette, st *provState) {
	d := &st.agyDlg
	opts := []selOpt{{agyProviderID, provPredefByID(agyProviderID).name}}
	for _, x := range st.customACPList() {
		if isAgyACP(x.AcpCommand) {
			opts = append(opts, selOpt{x.ID, x.Name})
		}
	}
	ui.Column(c.Key("agy-accounts")).Gap(sgTextY).Children(func() {
		ui.Row(c).Wrap().Gap(sgIconX).AlignItems(ui.Center).Children(func() {
			sLabel(c, p, provT("settings.providersUi.agyAccounts"))
			if len(opts) > 1 {
				if id, ok := a.provFitSelect(c, p, "agy-account", st.active, opts); ok {
					st.active = id
				}
			}
			if sButton(c.Key("agy-add"), p, btnOutline, provT("settings.providersUi.addAccount"), d.cancel != nil || d.saving).Clicked() {
				d.open = true
				d.err = ""
			}
		})
		provHintText(c, p, provT("settings.providersUi.agySwitchHint")).Wrap()
	})
}

func (st *provState) agyNameError(id, name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return "providers.providerNameRequired"
	}
	if id != agyProviderID && strings.EqualFold(name, provPredefByID(agyProviderID).name) {
		return "settings.providersUi.agyNameTaken"
	}
	for _, v := range st.list {
		if v.ID != id && strings.EqualFold(strings.TrimSpace(v.Name), name) {
			return "settings.providersUi.agyNameTaken"
		}
	}
	return ""
}

func (a *App) agyAccountDialog(c *ui.Context, p *theme.Palette, st *provState) {
	d := &st.agyDlg
	if !a.agyAccountsLocal() {
		d.open = false
	}
	busy := d.cancel != nil || d.saving
	a.provDialog(c, p, "agy-add-dialog", &d.pres, &d.open, 410, func() {
		provDialogTitle(c, p, siProvPlus, provT("settings.providersUi.agyAdd"))
	}, func() {
		ui.Column(c.Key("body")).Padding(0, sgDialogPad, sgDialogPad, sgDialogPad).Gap(sgIconX).Children(func() {
			provLabel(c, p, provT("settings.providersUi.providerName"))
			if busy {
				ui.Text(c, d.name).TextColor(p.Foreground).Wrap()
			} else {
				provInput(c.Key("agy-name"), p, &d.name, provT("settings.providersUi.agyExample")).Radius(radiusMd)
			}
			provHintText(c, p, provT("settings.providersUi.agyLoginHint")).Wrap()
			switch why := st.agyNameError("", d.name); {
			case d.cancel != nil:
				sLabel(c, p, provT("settings.providersUi.agyWaiting")).Wrap()
			case d.name != "" && why != "":
				provNote(c, p, provT(why)).Wrap()
			case d.err != "":
				provNote(c, p, provT(d.err)).Wrap()
			}
		})
	}, func() {
		if sButton(c.Key("cancel"), p, btnOutline, provT("settings.providersUi.cancel"), d.saving).Clicked() {
			d.open = false
		}
		name := strings.TrimSpace(d.name)
		ok := !busy && st.agyNameError("", name) == ""
		label := provT("settings.providersUi.agySignIn")
		if d.home != "" {
			label = provT("common.retry")
		}
		if sButton(c.Key("sign-in"), p, btnPrimary, label, !ok).Clicked() && ok && d.open {
			a.agySignIn(st, name)
		}
	})
	if d.saving {
		d.open = true // a POST in flight cannot be dismissed by clicking outside
	} else if !d.open {
		if d.cancel != nil {
			d.cancel()
		}
		d.name, d.home = "", ""
	}
}

func (a *App) agySignIn(st *provState, name string) {
	d, client := &st.agyDlg, a.client
	if !a.agyAccountsLocal() || d.cancel != nil || d.saving {
		return
	}
	d.err = ""
	if d.home != "" {
		a.agySaveAccount(st, name)
		return
	}
	ctx, cancel := context.WithCancel(a.ctx)
	d.cancel = cancel
	go func() {
		home, err := agyLogin(ctx)
		a.update(func() {
			defer cancel()
			d.cancel = nil
			if !d.open || ctx.Err() != nil || a.client != client {
				return
			}
			if err != nil {
				d.err = "settings.providersUi.agyLoginFailed"
				if errors.Is(err, errAgyInstall) {
					d.err = "settings.providersUi.agyUpdate"
				}
				return
			}
			d.home = home
			a.agySaveAccount(st, name)
		})
	}()
}

func (a *App) agySaveAccount(st *provState, name string) {
	d, client := &st.agyDlg, a.client
	body := agyAccountBody(d.home, name)
	d.saving = true
	go func() {
		pr, err := client.ProvCreate(a.ctx, body)
		a.update(func() {
			d.saving = false
			if a.client != client || !a.agyAccountsLocal() {
				d.open, d.name, d.home = false, "", ""
				return
			}
			if err != nil || pr == nil || pr.ID != body["id"] {
				d.err = "settings.providersUi.agySaveFailed"
				return
			}
			d.open, d.name, d.home = false, "", ""
			st.active, st.search = pr.ID, ""
			if st.byID(pr.ID) == nil {
				st.list = append(st.list, *pr)
			}
			a.provLoad(st)
			a.provModelsChanged()
		})
	}()
}
