package app

import (
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

type mcGwState struct {
	mu           sync.Mutex
	loadedAt     time.Time
	loading      bool
	st           *api.MCPGatewayStatus
	domainInput  string
	nameInput    string
	inputsSynced bool
	latestPlain  string
	copiedLabel  string
	copiedAt     time.Time

	testOverride bool
	onPatch      func(map[string]any)
}

func (a *App) mcGw() *mcGwState {
	return pageState[mcGwState](&a.sw, "mcp-gateway")
}

func (a *App) mcGwLoad(force bool) {
	st := a.mcGw()
	st.mu.Lock()
	if st.testOverride || st.loading || (!force && time.Since(st.loadedAt) < 5*time.Second) {
		st.mu.Unlock()
		return
	}
	st.loading = true
	st.mu.Unlock()
	client := a.client
	if client == nil {
		st.mu.Lock()
		st.loading = false
		st.mu.Unlock()
		return
	}
	go func() {
		res, err := client.MCPGatewayStatusGet(a.ctx)
		a.update(func() {
			st.mu.Lock()
			st.loading = false
			st.loadedAt = time.Now()
			if err == nil && res != nil {
				st.st = res
				if !st.inputsSynced {
					st.domainInput = res.PublicBaseURL
					st.nameInput = res.ConnectorName
					st.inputsSynced = true
				}
			}
			st.mu.Unlock()
		})
	}()
}

func (a *App) mcGwPatch(st *mcGwState, patch map[string]any) {
	st.mu.Lock()
	cb := st.onPatch
	if st.st != nil {
		if v, ok := patch["enabled"].(bool); ok {
			st.st.Enabled = v
		}
		if v, ok := patch["publicBaseUrl"].(string); ok {
			st.st.PublicBaseURL = normalizeGatewayBaseURL(v)
			st.domainInput = st.st.PublicBaseURL
			if st.st.PublicBaseURL != "" {
				st.st.ConnectorURL = st.st.PublicBaseURL + "/mcp"
			}
		}
		if v, ok := patch["connectorName"].(string); ok {
			clean := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(v), "@"))
			if clean == "" {
				clean = "Alma"
			}
			st.st.ConnectorName = clean
			st.nameInput = clean
		}
	}
	st.mu.Unlock()
	if cb != nil {
		cb(patch)
		return
	}
	client := a.client
	if client == nil {
		return
	}
	go func() {
		res, err := client.MCPGatewayConfigPost(a.ctx, patch)
		if err == nil && res != nil {
			a.update(func() {
				st.mu.Lock()
				st.st = res
				st.domainInput = res.PublicBaseURL
				st.nameInput = res.ConnectorName
				if res.GeneratedAccessKey != "" {
					st.latestPlain = res.GeneratedAccessKey
				}
				st.mu.Unlock()
			})
		}
	}()
}

func (a *App) mcGwRotate(st *mcGwState) {
	client := a.client
	if client == nil {
		return
	}
	go func() {
		res, err := client.MCPGatewayRotateKeyPost(a.ctx)
		if err == nil && res != nil {
			a.update(func() {
				st.mu.Lock()
				st.st = res
				if res.AccessKey != "" {
					st.latestPlain = res.AccessKey
				}
				st.mu.Unlock()
			})
		}
	}()
}

func (a *App) mcGwRevoke(st *mcGwState) {
	client := a.client
	if client == nil {
		return
	}
	go func() {
		res, err := client.MCPGatewayRevokeTokensPost(a.ctx)
		if err == nil && res != nil {
			a.update(func() {
				st.mu.Lock()
				st.st = res
				st.mu.Unlock()
			})
		}
	}()
}

func normalizeGatewayBaseURL(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	lower := strings.ToLower(s)
	if !strings.HasPrefix(lower, "http://") && !strings.HasPrefix(lower, "https://") {
		if strings.HasPrefix(lower, "localhost") || strings.HasPrefix(lower, "127.0.0.1") || strings.HasPrefix(lower, "[::1]") {
			s = "http://" + s
		} else {
			s = "https://" + s
		}
	}
	s = strings.TrimRight(s, "/")
	if strings.HasSuffix(strings.ToLower(s), "/mcp") {
		s = strings.TrimRight(s[:len(s)-len("/mcp")], "/")
	}
	return s
}

// mcGatewayCard renders the built-in Alma MCP Gateway card at the top of Settings -> MCP.
func (a *App) mcGatewayCard(c *ui.Context, p *theme.Palette) {
	st := a.mcGw()
	a.mcGwLoad(false)

	st.mu.Lock()
	var snap api.MCPGatewayStatus
	if st.st != nil {
		snap = *st.st
	}
	if !st.inputsSynced && st.st != nil {
		st.domainInput = snap.PublicBaseURL
		st.nameInput = snap.ConnectorName
		st.inputsSynced = true
	}
	domainVal := st.domainInput
	nameVal := st.nameInput
	plainKey := st.latestPlain
	copiedAt := st.copiedAt
	copiedLabel := st.copiedLabel
	st.mu.Unlock()

	T := i18n.T
	gwT := func(key, fallback string, args ...any) string {
		return T("settings.mcpGateway."+key, fallback, args...)
	}
	urlCopied := !copiedAt.IsZero() && time.Since(copiedAt) < 1500*time.Millisecond && copiedLabel == "url"
	keyCopied := !copiedAt.IsZero() && time.Since(copiedAt) < 1500*time.Millisecond && copiedLabel == "key"
	markCopied := func(which string) {
		st.mu.Lock()
		st.copiedLabel = which
		st.copiedAt = time.Now()
		st.mu.Unlock()
	}

	if snap.ConnectorName == "" {
		snap.ConnectorName = "Alma"
	}
	if nameVal == "" {
		nameVal = snap.ConnectorName
	}
	if snap.ToolCount == 0 {
		snap.ToolCount = 12
	}
	connURL := snap.ConnectorURL
	if trimmed := normalizeGatewayBaseURL(domainVal); trimmed != "" {
		connURL = trimmed + "/mcp"
	} else if connURL == "" {
		if a.client != nil && strings.TrimSpace(a.client.Base) != "" {
			connURL = strings.TrimRight(strings.TrimSpace(a.client.Base), "/") + "/mcp"
		} else {
			connURL = "http://127.0.0.1:23001/mcp"
		}
	}

	sgBlock(c, func() {
		ui.Column(c.Key("mcp-gw-card")).Padding(sgStep16, sgStep16).Radius(swCardRadius).Border(1, p.Border).Background(p.Card).Gap(sgStep12).Children(func() {
			// Header row: icon + title + status badge + enable switch.
			ui.Row(c.Key("gw-head")).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(sgStep10).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(sgStep10).Shrink(1).MinWidth(0).Children(func() {
					ui.Box(c).Size(32, 32).Radius(radiusMd).Background(p.Primary.Alpha(0.1)).Center().Shrink(0).Children(func() {
						ui.Icon(c, cmpServer).Size(16, 16).TextColor(p.Primary)
					})
					ui.Column(c).Gap(2).Shrink(1).MinWidth(0).Children(func() {
						ui.Row(c).AlignItems(ui.Center).Gap(sgStep6).Wrap().Children(func() {
							g4Text(c, gwT("title", "Alma MCP Gateway"), textSm, 16.25, 600, p.Foreground)
							if snap.Enabled {
								mcBadge(c, p, mcGreen(p, gwT("enabledTools", "Enabled · {{count}} tools", "count", strconv.Itoa(snap.ToolCount)), siMCCircleCheckBig))
							} else {
								mcBadge(c, p, mcSecondary(gwT("disabled", "Disabled"), nil))
							}
						})
						g4Text(c, gwT("subtitle", "Expose Herdr CLI workspaces, threads, and boards over Streamable HTTP /mcp (OAuth 2.1 PKCE + Bearer)"), textXs, 15, 400, p.MutedForeground)
					})
				})
				if sSwitch(c.Key("mc-gw-enable"), p, gwT("enableAria", "Enable Alma MCP Gateway"), snap.Enabled) {
					a.mcGwPatch(st, map[string]any{"enabled": !snap.Enabled})
				}
			})

			if !snap.Enabled {
				return
			}

			// Fields when enabled: Public HTTPS Domain, Connector @Name, Connector URL + Access Key actions.
			ui.Column(c.Key("gw-body")).Padding(sgStep10, 0, 0, 0).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).Gap(sgStep10).Children(func() {
				ui.Row(c.Key("gw-inputs")).Gap(sgStep12).Wrap().Children(func() {
					ui.Column(c.Key("gw-dom-col")).Grow(2).Basis(240).Gap(sgStep4).Children(func() {
						sLabel(c, p, gwT("publicDomain", "Public HTTPS Domain"))
						prevDom := domainVal
						plDlgInput(c.Key("gw-dom-in"), p, &domainVal, "https://alma-mcp.example.com", swControlH).Font(theme.FontMono)
						if domainVal != prevDom {
							st.mu.Lock()
							st.domainInput = domainVal
							st.mu.Unlock()
						}
					})
					ui.Column(c.Key("gw-name-col")).Grow(1).Basis(140).Gap(sgStep4).Children(func() {
						sLabel(c, p, gwT("connectorName", "Connector @Name"))
						prevName := nameVal
						plDlgInput(c.Key("gw-name-in"), p, &nameVal, "Alma", swControlH)
						if nameVal != prevName {
							st.mu.Lock()
							st.nameInput = nameVal
							st.mu.Unlock()
						}
					})
					ui.Column(c.Key("gw-save-col")).Justify(ui.End).Children(func() {
						if sButton(c.Key("gw-save-btn"), p, btnPrimary, gwT("save", "Save"), false).Clicked() {
							a.mcGwPatch(st, map[string]any{
								"publicBaseUrl": domainVal,
								"connectorName": nameVal,
							})
						}
					})
				})

				// Connector URL pill + Copy URL + Access Key status + Rotate Key.
				ui.Row(c.Key("gw-url-row")).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(sgStep10).Wrap().Children(func() {
					ui.Row(c).AlignItems(ui.Center).Gap(sgStep6).Shrink(1).MinWidth(0).Children(func() {
						sLabel(c, p, gwT("connectorUrl", "Connector URL:"))
						g4Text(c, connURL, textXs, 15, 500, p.Foreground).Font(theme.FontMono).MaxLines(1)
					})
					ui.Row(c).AlignItems(ui.Center).Gap(sgStep6).Wrap().Children(func() {
						copyURLLabel := gwT("copyUrl", "Copy URL")
						if urlCopied {
							copyURLLabel = gwT("copied", "Copied")
						}
						if sButton(c.Key("gw-copy-url"), p, btnOutlineSm, copyURLLabel, false).Clicked() {
							c.WriteClipboard(connURL)
							markCopied("url")
						}
						keyInfo := gwT("keyNone", "Key: not generated")
						if plainKey != "" {
							keyInfo = gwT("keyNew", "New Key: {{key}}", "key", plainKey)
						} else if snap.AccessKeyPrefix != "" {
							keyInfo = gwT("keyPrefix", "Key: {{prefix}}…", "prefix", snap.AccessKeyPrefix)
						}
						g4Text(c, keyInfo, textXs, 15, 400, p.MutedForeground).Font(theme.FontMono).MaxLines(1)
						if plainKey != "" {
							copyKeyLabel := gwT("copyKey", "Copy Key")
							if keyCopied {
								copyKeyLabel = gwT("copied", "Copied")
							}
							if sButton(c.Key("gw-copy-key"), p, btnOutlineSm, copyKeyLabel, false).Clicked() {
								c.WriteClipboard(plainKey)
								markCopied("key")
							}
						}
						if sButton(c.Key("gw-rotate-key"), p, btnOutlineSm, gwT("rotateKey", "Rotate Key"), false).Clicked() {
							a.mcGwRotate(st)
						}
						if snap.OAuthTokenCount > 0 {
							if sButton(c.Key("gw-revoke-sessions"), p, btnOutlineSm, gwT("revokeSessions", "Revoke Sessions ({{count}})", "count", strconv.Itoa(snap.OAuthTokenCount)), false).Clicked() {
								a.mcGwRevoke(st)
							}
						}
					})
				})

				cleanHintName := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(nameVal), "@"))
			if cleanHintName == "" {
				cleanHintName = "Alma"
			}
			sHint(c, p, gwT("hint", "Add Connector URL in gemini.google.com/customize/connectors (or Muse) to drive Herdr CLI directly via @{{name}}.", "name", cleanHintName), sgStep4)
			})
		})
	})
}
