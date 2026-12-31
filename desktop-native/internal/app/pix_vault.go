package app

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

type pixVaultUI struct {
	filter string // "all" | "login" | "apikey" | "contact"
	kind   string // "login" | "apikey" | "contact"
	site   string
	user   string
	label  string
}

var pixVaultKeyRE = regexp.MustCompile(`[^A-Z0-9]+`)

func pixVaultKindOf(s api.SecretMeta) string {
	note := ""
	if s.Note != nil {
		note = *s.Note
	}
	switch {
	case strings.HasPrefix(note, "vault:login|") || strings.HasPrefix(s.Name, "VAULT_LOGIN_"):
		return "login"
	case strings.HasPrefix(note, "vault:contact|") || strings.HasPrefix(s.Name, "VAULT_CONTACT_"):
		return "contact"
	default:
		return "apikey"
	}
}

func pixVaultDisplay(s api.SecretMeta) (title, sub, kind string) {
	kind = pixVaultKindOf(s)
	note := ""
	if s.Note != nil {
		note = *s.Note
	}
	switch kind {
	case "login":
		raw := strings.TrimPrefix(note, "vault:login|")
		parts := strings.SplitN(raw, "|", 2)
		site := strings.TrimSpace(parts[0])
		user := ""
		if len(parts) > 1 {
			user = strings.TrimSpace(parts[1])
		}
		if site == "" {
			site = strings.TrimPrefix(s.Name, "VAULT_LOGIN_")
		}
		sub = "网站登录 · 已加密"
		if user != "" {
			sub = user + " · ••••••••"
		}
		return site, sub, kind
	case "contact":
		label := strings.TrimSpace(strings.TrimPrefix(note, "vault:contact|"))
		if label == "" {
			label = strings.TrimPrefix(s.Name, "VAULT_CONTACT_")
		}
		return label, "联系信息 · 已加密", kind
	default:
		return s.Name, note, kind
	}
}

func pixVaultBuildKey(prefix, raw string) string {
	key := strings.Trim(pixVaultKeyRE.ReplaceAllString(strings.ToUpper(strings.TrimSpace(raw)), "_"), "_")
	if key == "" {
		key = "ITEM"
	}
	if len(key) > 32 {
		key = key[:32]
	}
	return prefix + key
}

func (a *App) settingsVaultPix(c *ui.Context, p *theme.Palette) {
	st := pageState[secSState](&a.sw, "secrets")
	vs := pageState[pixVaultUI](&a.sw, "pix-vault")
	if vs.filter == "" {
		vs.filter = "all"
	}
	if vs.kind == "" {
		vs.kind = "login"
	}
	if !st.loaded && !st.loading {
		a.secSLoad(st)
	}
	var filtered []api.SecretMeta
	for _, item := range st.list {
		if vs.filter == "all" || pixVaultKindOf(item) == vs.filter {
			filtered = append(filtered, item)
		}
	}
	count := ""
	if len(filtered) > 0 {
		count = strconv.Itoa(len(filtered))
	}
	sgStack(c, func() {
		sgToolbar(c, func() {
			opts := []selOpt{
				{"all", "全部"},
				{"login", "网站登录"},
				{"apikey", "API 密钥"},
				{"contact", "联系信息"},
			}
			if v, ok := sSegmented(c, p, "pix-vault-filter", vs.filter, opts); ok {
				vs.filter = v
			}
			ui.Spacer(c)
			if g4Btn(c.Key("pix-vault-add"), p, g4B{v: g4Primary, label: "+ 添加凭据"}).Clicked() {
				st.editing, st.name, st.value, st.note, st.env, st.show = "", "", "", "", vs.filter == "apikey", false
				if vs.filter != "all" {
					vs.kind = vs.filter
				} else {
					vs.kind = "login"
				}
				vs.site, vs.user, vs.label = "", "", ""
				st.dlgOpen = true
			}
		})
		sGroup(c.Key("pix-vault-list"), p, func() string {
			if count == "" {
				return "加密凭据库（只写不回显）"
			}
			return "加密凭据库（" + count + "）"
		}(), func() {
			switch {
			case !st.loaded && len(st.list) == 0 && a.client != nil:
				sLoadingRow(c, p)
			case len(filtered) == 0:
				sEmptyRow(c, p, "暂无凭据", "可保存网站登录密码、API 密钥（$NAME 自动注入 Agent Shell）或联系信息。保存后不再明文回显。")
			}
			for _, item := range filtered {
				s := item
				title, sub, kind := pixVaultDisplay(s)
				sItemRow(c, p, "vrow-"+s.Name, sItem{
					icon:     siSec16KeyRound,
					name:     title,
					nameMono: kind == "apikey",
					sub:      sub,
					acts: func(op float32) {
						if sItemAct(c.Key("upd"), p, siSecPencil, "更新", op) {
							st.editing, st.name, st.value, st.env, st.show = s.Name, s.Name, "", s.Env, false
							if s.Note != nil {
								st.note = *s.Note
							} else {
								st.note = ""
							}
							vs.kind = kind
							if kind == "login" {
								parts := strings.SplitN(strings.TrimPrefix(st.note, "vault:login|"), "|", 2)
								vs.site = parts[0]
								vs.user = ""
								if len(parts) > 1 {
									vs.user = parts[1]
								}
							} else if kind == "contact" {
								vs.label = strings.TrimPrefix(st.note, "vault:contact|")
							}
							st.dlgOpen = true
						}
						if sItemDel(c.Key("del"), p, siSecTrash2, "删除", op) {
							st.del, st.delOpen = s.Name, true
						}
						if kind == "apikey" {
							ui.Box(c).Padding(0, sgStep6).Tooltip("注入 Agent Shell 环境变量").Children(func() {
								if sSwitch(c, p, "注入环境变量", s.Env) {
									a.secSToggleEnv(st, s.Name, !s.Env)
								}
							})
						}
					},
				})
			}
		})
	})
	a.pixVaultDialog(c, p, st, vs)
	a.secSDelete(c, p, st)
	a.dataSToaster(c, p)
}

func (a *App) pixVaultDialog(c *ui.Context, p *theme.Palette, st *secSState, vs *pixVaultUI) {
	title := "添加凭据"
	if st.editing != "" {
		title = "更新凭据"
	}
	_, _, fg, _, _ := dataSDlgColors(p)
	canSave := false
	switch vs.kind {
	case "login":
		canSave = strings.TrimSpace(vs.site) != "" && (st.editing != "" || st.value != "")
	case "contact":
		canSave = strings.TrimSpace(vs.label) != "" && (st.editing != "" || st.value != "")
	default:
		canSave = (st.editing != "" || strings.TrimSpace(st.name) != "") && (st.editing != "" || st.value != "")
	}
	closeDlg := func() { st.dlgOpen = false }
	a.dataSDialog(c, p, secSDlgKey, &st.dlgPres, st.dlgOpen, 410, title, "", closeDlg, func() {
		ui.Column(c).Padding(0, sgDialogPad).Gap(sgStackY).Children(func() {
			if st.editing == "" {
				opts := []selOpt{{"login", "网站登录"}, {"apikey", "API 密钥"}, {"contact", "联系信息"}}
				if v, ok := sSegmented(c, p, "pv-kind", vs.kind, opts); ok {
					vs.kind = v
					st.env = v == "apikey"
				}
			}
			switch vs.kind {
			case "login":
				ui.Column(c).Gap(sgStep4).Children(func() {
					dataSDlgLabel(c, p, "网站 / 应用")
					dataSInput(c, p, "pv-site", &vs.site, "例如：example.com", fg)
				})
				ui.Column(c).Gap(sgStep4).Children(func() {
					dataSDlgLabel(c, p, "用户名 / 邮箱")
					dataSInput(c, p, "pv-user", &vs.user, "例如：you@example.com", fg)
				})
				ui.Column(c).Gap(sgStep4).Children(func() {
					dataSDlgLabel(c, p, "密码（加密只写，保存后不回显）")
					ui.Row(c).Gap(sgStep6).AlignItems(ui.Center).Children(func() {
						ux23Mask(dataSInput(c, p, "pv-pw", &st.value, "输入密码…", fg), st.show).Grow(1).MinWidth(0)
						ux23Reveal(c, p, &st.show, swControlH)
					})
				})
			case "contact":
				ui.Column(c).Gap(sgStep4).Children(func() {
					dataSDlgLabel(c, p, "标签")
					dataSInput(c, p, "pv-clabel", &vs.label, "例如：收货地址 / 公司开票信息", fg)
				})
				ui.Column(c).Gap(sgStep4).Children(func() {
					dataSDlgLabel(c, p, "内容（加密保存）")
					dataSInput(c, p, "pv-cval", &st.value, "姓名、电话、地址或开票详情…", fg)
				})
			default:
				if st.editing == "" {
					ui.Column(c).Gap(sgStep4).Children(func() {
						dataSDlgLabel(c, p, "变量名")
						in := dataSInput(c, p, "secS-name", &st.name, "GH_TOKEN", fg).Font(theme.FontMono)
						if in.Changed() {
							st.name = strings.ToUpper(st.name)
						}
					})
				}
				ui.Column(c).Gap(sgStep4).Children(func() {
					dataSDlgLabel(c, p, "密钥值")
					ui.Row(c).Gap(sgStep6).AlignItems(ui.Center).Children(func() {
						ux23Mask(dataSInput(c, p, "secS-value", &st.value, "粘贴 Token / API Key…", fg), st.show).Grow(1).MinWidth(0)
						ux23Reveal(c, p, &st.show, swControlH)
					})
				})
				ui.Column(c).Gap(sgStep4).Children(func() {
					dataSDlgLabel(c, p, "备注")
					dataSInput(c, p, "secS-note", &st.note, "可选说明", fg)
				})
				ui.Row(c).Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "注入 Agent Shell（$NAME）").FontSize(textSm).TextColor(fg)
					if sSwitch(c, p, "注入 Agent Shell", st.env) {
						st.env = !st.env
					}
				})
			}
		})
	}, func() {
		if sButton(c, p, btnOutline, "取消", false).Clicked() && st.dlgOpen {
			closeDlg()
		}
		if sButton(c, p, btnPrimary, "保存", !canSave || st.saving).Clicked() && st.dlgOpen && canSave && !st.saving {
			switch vs.kind {
			case "login":
				if st.editing == "" {
					st.name = pixVaultBuildKey("VAULT_LOGIN_", vs.site)
				}
				st.note = "vault:login|" + strings.TrimSpace(vs.site) + "|" + strings.TrimSpace(vs.user)
				st.env = false
			case "contact":
				if st.editing == "" {
					st.name = pixVaultBuildKey("VAULT_CONTACT_", vs.label)
				}
				st.note = "vault:contact|" + strings.TrimSpace(vs.label)
				st.env = false
			}
			a.secSSave(st)
		}
	})
}
