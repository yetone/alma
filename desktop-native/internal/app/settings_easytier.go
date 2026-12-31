package app

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/easytier"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

type EasyTierController struct {
	Tunnel     func() *easytier.Tunnel
	ConfigPath string
	Config     func() *easytier.Config
	Reconnect  func(cfg *easytier.Config) error
}

type etPageState struct {
	initialized bool
	refreshing  bool
	restarting  bool
	saving      bool
	statusErr   string
	serverErr   string
	actionMsg   string
	actionIsErr bool

	localPeers   []easytier.PeerInfo
	serverStatus *api.EasyTierStatus

	hostname      string
	networkName   string
	networkSecret string
	peersText     string
	targetAddr    string
	authUsername  string
	authPassword  string
	showSecret    bool
	showPassword  bool
}

func init() {
	settingsPages["easytier"] = (*App).settingsEasyTier
}

func (a *App) SetEasyTierController(ctrl *EasyTierController) {
	a.etCtrl = ctrl
	if ctrl != nil && ctrl.Config != nil {
		if cfg := ctrl.Config(); cfg != nil {
			pixUpdaterSetConfigURL(cfg.UpdateURL)
		}
	}
}

func (a *App) etCurrentTunnel() *easytier.Tunnel {
	if a.etCtrl == nil || a.etCtrl.Tunnel == nil {
		return nil
	}
	return a.etCtrl.Tunnel()
}

func (a *App) etLoadForm(st *etPageState) {
	var cfg *easytier.Config
	if a.etCtrl != nil && a.etCtrl.Config != nil {
		cfg = a.etCtrl.Config()
	}
	if cfg == nil {
		if t := a.etCurrentTunnel(); t != nil {
			cfg = t.Config()
		}
	}
	if cfg == nil {
		return
	}
	st.hostname = cfg.Hostname
	st.networkName = cfg.NetworkName
	st.networkSecret = cfg.NetworkSecret
	st.peersText = strings.Join(cfg.Peers, ", ")
	st.targetAddr = cfg.TargetAddr
	st.authUsername = cfg.AuthUsername
	st.authPassword = cfg.AuthPassword
}

func (a *App) etRefreshAsync(st *etPageState) {
	if st.refreshing {
		return
	}
	st.refreshing = true
	tunnel := a.etCurrentTunnel()
	client := a.client
	go func() {
		var localPeers []easytier.PeerInfo
		var localErr string
		if tunnel != nil {
			peers, err := tunnel.Peers(context.Background())
			if err != nil {
				localErr = err.Error()
			} else {
				localPeers = peers
			}
		}
		var srvStatus *api.EasyTierStatus
		var srvErr string
		if client != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
			s, err := client.EasyTierStatus(ctx)
			cancel()
			if err != nil {
				srvErr = err.Error()
			} else {
				srvStatus = s
			}
		}
		a.update(func() {
			st.refreshing = false
			st.localPeers = localPeers
			st.statusErr = localErr
			st.serverStatus = srvStatus
			st.serverErr = srvErr
		})
	}()
}

func (a *App) etBuildConfigFromForm(st *etPageState) (*easytier.Config, error) {
	var peers []string
	for _, part := range strings.Split(st.peersText, ",") {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			peers = append(peers, trimmed)
		}
	}
	cfg := &easytier.Config{
		Enabled:       true,
		Hostname:      strings.TrimSpace(st.hostname),
		NetworkName:   strings.TrimSpace(st.networkName),
		NetworkSecret: st.networkSecret,
		Peers:         peers,
		TargetAddr:    strings.TrimSpace(st.targetAddr),
		AuthUsername:  strings.TrimSpace(st.authUsername),
		AuthPassword:  st.authPassword,
		Listeners:     []string{},
	}
	var cur *easytier.Config
	if a.etCtrl != nil && a.etCtrl.Config != nil {
		cur = a.etCtrl.Config()
	}
	if cur == nil {
		if t := a.etCurrentTunnel(); t != nil {
			cur = t.Config()
		}
	}
	if cur != nil {
		cfg.UpdateURL = strings.TrimSpace(cur.UpdateURL)
	}
	if cfg.Hostname == "" {
		cfg.Hostname = easytier.DefaultHostname()
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

func (a *App) etStatusBadge(c *ui.Context, p *theme.Palette, label string, dotColor ui.Color) {
	ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(5).Padding(2.5, 8).Radius(999).
		Background(dotColor.Alpha(0.14)).Border(1, dotColor.Alpha(0.32)).Children(func() {
		ui.Box(c).Size(6.5, 6.5).Radius(999).Background(dotColor).Shrink(0)
		ui.Text(c, label).FontSize(textXs).FontWeight(500).LineHeight(lhXs).TextColor(dotColor).NoWrap()
	})
}

func (a *App) etKVRow(c *ui.Context, p *theme.Palette, key, val string) {
	ui.Row(c).AlignItems(ui.Center).Gap(sgStep10).Padding(sgStep4, 0).Children(func() {
		ui.Text(c, key).FontSize(textSm).LineHeight(lhSm).TextColor(p.MutedForeground).Width(116).Shrink(0)
		ui.Text(c, val).FontSize(textSm).LineHeight(lhSm).TextColor(p.Foreground).Grow(1).MinWidth(0)
	})
}

func (a *App) etPeerRow(c *ui.Context, p *theme.Palette, host, addr, cost, lat, proto string) {
	if lat == "" || lat == "-" {
		lat = "-"
	} else if !strings.HasSuffix(lat, "ms") {
		lat = lat + " ms"
	}
	if proto == "" || proto == "-" {
		proto = cost
	}
	if addr == "" {
		addr = "引导节点"
	}
	ui.Row(c).AlignItems(ui.Center).Gap(sgStep6).Padding(5, sgStep10).Radius(radiusSm).
		Background(p.Foreground.Alpha(0.03)).Children(func() {
		ui.Text(c, host).FontSize(textXs).FontWeight(500).LineHeight(lhXs).TextColor(p.Foreground).Width(140).Shrink(0).MaxLines(1)
		ui.Text(c, addr).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).Width(130).Shrink(0).MaxLines(1)
		ui.Text(c, cost).FontSize(textXs).LineHeight(lhXs).TextColor(p.Foreground).Width(68).Shrink(0).MaxLines(1)
		ui.Text(c, lat).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).Width(78).Shrink(0).MaxLines(1)
		ui.Text(c, proto).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1)
	})
}

func (a *App) etFieldRow(c *ui.Context, p *theme.Palette, key, label string, value *string, placeholder string, secret bool, show *bool) {
	ui.Row(c.Key(key)).AlignItems(ui.Center).Gap(sgStep10).Padding(sgStep4, 0).Children(func() {
		ui.Text(c, label).FontSize(textSm).LineHeight(lhSm).TextColor(p.MutedForeground).Width(148).Shrink(0)
		in := g2Input(c.Key(key+"-in"), p, value, placeholder, 0).Grow(1).MinWidth(0)
		if secret && show != nil {
			ux23Mask(in, *show)
		}
	})
}

func (a *App) settingsEasyTier(c *ui.Context, p *theme.Palette) {
	s := &a.sw
	st := pageState[etPageState](s, "easytier")
	if !st.initialized {
		st.initialized = true
		a.etLoadForm(st)
		if a.easytierMode || a.etCurrentTunnel() != nil || a.client != nil {
			a.etRefreshAsync(st)
		}
	}

	tunnel := a.etCurrentTunnel()
	cfgPath := ""
	if a.etCtrl != nil {
		cfgPath = a.etCtrl.ConfigPath
	}
	if cfgPath == "" {
		if def, err := easytier.DefaultConfigPath(); err == nil {
			cfgPath = def
		}
	}

	green := ui.Hex("#16a34a")
	amber := ui.Hex("#d97706")
	red := ui.Hex("#dc2626")
	if p.Dark {
		green = ui.Hex("#4ade80")
		amber = ui.Hex("#fbbf24")
		red = ui.Hex("#f87171")
	}

	clientLabel, clientColor := "未连接", red
	switch {
	case a.connected && (tunnel == nil || tunnel.IsRunning()):
		clientLabel, clientColor = "已连接", green
	case tunnel != nil && tunnel.IsRunning():
		clientLabel, clientColor = "连接中", amber
	case a.backendErr != "":
		clientLabel, clientColor = "异常", red
	}

	sgStack(c, func() {
		sGroup(c.Key("et-client"), p, "客户端隧道", func() {
			sBlock(c, p, func() {
				ui.Row(c).AlignItems(ui.Center).Gap(sgStep6).Padding(0, 0, sgStep6, 0).Children(func() {
					a.etStatusBadge(c, p, clientLabel, clientColor)
					ui.Text(c, "纯用户态模式 · 免 root / 免 TUN").FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).MaxLines(1)
					ui.Spacer(c)
					if sButton(c.Key("et-refresh"), p, btnOutline, "刷新状态", st.refreshing).Clicked() {
						a.etRefreshAsync(st)
					}
					if sButton(c.Key("et-reconnect"), p, btnOutline, "重连客户端", st.saving || a.etCtrl == nil || a.etCtrl.Reconnect == nil).Clicked() {
						cfg, err := a.etBuildConfigFromForm(st)
						if err != nil {
							st.actionMsg, st.actionIsErr = err.Error(), true
						} else {
							st.saving, st.actionMsg, st.actionIsErr = true, "正在重连 EasyTier 隧道…", false
							go func() {
								rerr := a.etCtrl.Reconnect(cfg)
								a.update(func() {
									st.saving = false
									if rerr != nil {
										st.actionMsg, st.actionIsErr = "重连失败："+rerr.Error(), true
									} else {
										st.actionMsg, st.actionIsErr = "客户端隧道已重连", false
										a.etRefreshAsync(st)
									}
								})
							}()
						}
					}
				})

				target := st.targetAddr
				localProxy := "-"
				pidText := "-"
				if tunnel != nil {
					if cfg := tunnel.Config(); cfg != nil && cfg.TargetAddr != "" {
						target = cfg.TargetAddr
					}
					localProxy = tunnel.LocalBaseURL()
					if pid := tunnel.PID(); pid > 0 {
						pidText = fmt.Sprintf("%d", pid)
					}
				}
				if target == "" {
					target = "-"
				}
				a.etKVRow(c, p, "目标服务", target)
				a.etKVRow(c, p, "本地代理", localProxy+"（自动认证，支持流式输出与实时同步）")
				a.etKVRow(c, p, "代理进程 PID", pidText)
				a.etKVRow(c, p, "配置文件", cfgPath)

				if st.statusErr != "" {
					ui.Text(c, "节点查询提示："+st.statusErr).FontSize(textXs).TextColor(amber).Padding(sgStep4, 0, 0, 0)
				}
				if len(st.localPeers) > 0 {
					ui.Column(c).Gap(3).Padding(sgStep6, 0, 0, 0).Children(func() {
						ui.Text(c, "客户端可见节点").FontSize(textXs).FontWeight(500).LineHeight(lhXs).TextColor(p.MutedForeground).Padding(0, 0, 2, 0)
						for i, peer := range st.localPeers {
							addr := peer.CIDR
							if addr == "" {
								addr = peer.IPv4
							}
							a.etPeerRow(c.Key(fmt.Sprintf("lp-%d", i)), p, peer.Hostname, addr, peer.Cost, peer.LatMS, peer.TunnelProto)
						}
					})
				}
			})
		})

		sGroup(c.Key("et-server"), p, "服务端 EasyTier", func() {
			sBlock(c, p, func() {
				srv := st.serverStatus
				srvLabel, srvColor := "未获取", amber
				if srv != nil && srv.Running {
					srvLabel, srvColor = fmt.Sprintf("运行中 · PID %d", srv.PID), green
				} else if srv != nil && !srv.Enabled {
					srvLabel, srvColor = "未启用", red
				} else if st.serverErr != "" {
					srvLabel, srvColor = "读取失败", red
				}
				ui.Row(c).AlignItems(ui.Center).Gap(sgStep6).Padding(0, 0, sgStep6, 0).Children(func() {
					a.etStatusBadge(c, p, srvLabel, srvColor)
					if srv != nil {
						ui.Text(c, fmt.Sprintf("重启次数 %d", srv.RestartCount)).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).NoWrap()
					}
					ui.Spacer(c)
					if !a.easytierMode && sButton(c.Key("et-srv-restart"), p, btnOutline, "重启服务端 EasyTier", st.restarting || a.client == nil).Clicked() {
						client := a.client
						st.restarting, st.actionMsg, st.actionIsErr = true, "正在重启服务端 EasyTier…", false
						go func() {
							ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
							err := client.EasyTierRestart(ctx)
							cancel()
							if err == nil {
								time.Sleep(1500 * time.Millisecond)
							}
							a.update(func() {
								st.restarting = false
								if err != nil {
									st.actionMsg, st.actionIsErr = "重启失败："+err.Error(), true
								} else {
									st.actionMsg, st.actionIsErr = "服务端 EasyTier 已重启", false
									a.etRefreshAsync(st)
								}
							})
						}()
					}
				})

				if srv != nil {
					vip := "-"
					if srv.Node != nil && srv.Node.IPv4Addr != "" {
						vip = srv.Node.IPv4Addr
					}
					proxyCIDR := "127.0.0.2/32 → 10.126.0.10/32（仅放行 23020）"
					for _, r := range srv.Routes {
						if r.ProxyCIDRs != "" {
							proxyCIDR = r.ProxyCIDRs + "（仅放行 23020）"
							break
						}
					}
					a.etKVRow(c, p, "服务端虚拟 IP", vip)
					a.etKVRow(c, p, "安全代理映射", proxyCIDR)
					a.etKVRow(c, p, "管理端口", srv.RPCPortal)
					if srv.CLIError != "" {
						ui.Text(c, "服务端状态提示："+srv.CLIError).FontSize(textXs).TextColor(amber).Padding(sgStep4, 0, 0, 0)
					}
					if len(srv.Peers) > 0 {
						ui.Column(c).Gap(3).Padding(sgStep6, 0, 0, 0).Children(func() {
							ui.Text(c, "服务端可见节点").FontSize(textXs).FontWeight(500).LineHeight(lhXs).TextColor(p.MutedForeground).Padding(0, 0, 2, 0)
							for i, peer := range srv.Peers {
								addr := peer.CIDR
								if addr == "" {
									addr = peer.IPv4
								}
								a.etPeerRow(c.Key(fmt.Sprintf("sp-%d", i)), p, peer.Hostname, addr, peer.Cost, peer.LatMS, peer.TunnelProto)
							}
						})
					}
				} else if st.serverErr != "" {
					ui.Text(c, "无法读取服务端状态："+st.serverErr).FontSize(textXs).TextColor(red)
				} else {
					ui.Text(c, "正在读取服务端 EasyTier 状态…").FontSize(textXs).TextColor(p.MutedForeground)
				}
			})
		})

		sGroup(c.Key("et-config"), p, "客户端连接配置", func() {
			sBlock(c, p, func() {
				a.etFieldRow(c, p, "et-host", "节点名称", &st.hostname, "mac-pix", false, nil)
				a.etFieldRow(c, p, "et-net", "网络名称", &st.networkName, "pix-...", false, nil)
				a.etFieldRow(c, p, "et-sec", "网络密钥", &st.networkSecret, "••••••••••••", true, &st.showSecret)
				a.etFieldRow(c, p, "et-peers", "引导节点（逗号分隔）", &st.peersText, "tcp://host:11010, udp://host:11010", false, nil)
				a.etFieldRow(c, p, "et-target", "目标服务地址", &st.targetAddr, "10.126.0.10:23020", false, nil)
				a.etFieldRow(c, p, "et-user", "认证用户名", &st.authUsername, "pix", false, nil)
				a.etFieldRow(c, p, "et-pass", "认证密码", &st.authPassword, "••••••••••••", true, &st.showPassword)

				ui.Row(c).AlignItems(ui.Center).Gap(sgStep6).Padding(sgStep6, 0, 0, 0).Children(func() {
					ui.Text(c, "配置保存至本机 0600 文件，不写入 .app 包内").FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).MaxLines(1)
					ui.Spacer(c)
					if sButton(c.Key("et-save"), p, btnPrimary, "保存并重连", st.saving).Clicked() {
						cfg, err := a.etBuildConfigFromForm(st)
						if err != nil {
							st.actionMsg, st.actionIsErr = err.Error(), true
						} else if err := easytier.SaveConfig(cfgPath, cfg); err != nil {
							st.actionMsg, st.actionIsErr = "保存失败："+err.Error(), true
						} else if a.etCtrl == nil || a.etCtrl.Reconnect == nil {
							st.actionMsg, st.actionIsErr = "已保存至 "+cfgPath, false
						} else {
							st.saving, st.actionMsg, st.actionIsErr = true, "配置已保存，正在重连…", false
							go func() {
								rerr := a.etCtrl.Reconnect(cfg)
								a.update(func() {
									st.saving = false
									if rerr != nil {
										st.actionMsg, st.actionIsErr = "已保存，但重连失败："+rerr.Error(), true
									} else {
										st.actionMsg, st.actionIsErr = "已保存并重连成功", false
										a.etRefreshAsync(st)
									}
								})
							}()
						}
					}
				})
				if st.actionMsg != "" {
					msgColor := green
					if st.actionIsErr {
						msgColor = red
					}
					ui.Text(c, st.actionMsg).FontSize(textXs).TextColor(msgColor).Padding(sgStep4, 0, 0, 0)
				}
			})
		})
	})
}

// etGeneralConnectionSection renders a minimal connection status card and a
// collapsed-by-default network configuration fold inside Settings -> 通用.
func (a *App) etGeneralConnectionSection(c *ui.Context, p *theme.Palette) {
	st := pageState[etPageState](&a.sw, "easytier")
	if !st.initialized {
		st.initialized = true
		a.etLoadForm(st)
	}
	tunnel := a.etCurrentTunnel()
	cfgPath := ""
	if a.etCtrl != nil {
		cfgPath = a.etCtrl.ConfigPath
	}
	if cfgPath == "" {
		if def, err := easytier.DefaultConfigPath(); err == nil {
			cfgPath = def
		}
	}
	green := ui.Hex("#16a34a")
	amber := ui.Hex("#d97706")
	red := ui.Hex("#dc2626")
	if p.Dark {
		green = ui.Hex("#4ade80")
		amber = ui.Hex("#fbbf24")
		red = ui.Hex("#f87171")
	}
	statusLabel, statusColor := "未连接", red
	switch {
	case a.connected && (tunnel == nil || tunnel.IsRunning()):
		statusLabel, statusColor = "已连接", green
	case tunnel != nil && tunnel.IsRunning():
		statusLabel, statusColor = "连接中", amber
	case a.backendErr != "":
		statusLabel, statusColor = "异常", red
	}
	sGroup(c.Key("et-gen-conn"), p, "服务端连接", func() {
		sBlock(c, p, func() {
			ui.Row(c).AlignItems(ui.Center).Gap(sgStep6).Children(func() {
				a.etStatusBadge(c, p, statusLabel, statusColor)
				ui.Text(c, "自动连接").FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).MaxLines(1)
				ui.Spacer(c)
				if sButton(c.Key("et-gen-reconnect"), p, btnOutline, "重连", st.saving || a.etCtrl == nil || a.etCtrl.Reconnect == nil).Clicked() {
					cfg, err := a.etBuildConfigFromForm(st)
					if err != nil {
						st.actionMsg, st.actionIsErr = err.Error(), true
					} else {
						st.saving, st.actionMsg, st.actionIsErr = true, "正在重连…", false
						go func() {
							rerr := a.etCtrl.Reconnect(cfg)
							a.update(func() {
								st.saving = false
								if rerr != nil {
									st.actionMsg, st.actionIsErr = "重连失败："+rerr.Error(), true
								} else {
									st.actionMsg, st.actionIsErr = "已重新连接服务端", false
									a.etRefreshAsync(st)
								}
							})
						}()
					}
				}
			})
			if st.actionMsg != "" {
				msgColor := green
				if st.actionIsErr {
					msgColor = red
				}
				ui.Text(c, st.actionMsg).FontSize(textXs).TextColor(msgColor).Padding(sgStep4, 0, 0, 0)
			}
		})
	})
	defaultOpen := !a.connected || a.backendErr != ""
	sFold(c, p, "et-conn-adv", "网络与节点配置", nil, defaultOpen, func() {
		if !st.refreshing && len(st.localPeers) == 0 && st.statusErr == "" && st.serverStatus == nil {
			a.etRefreshAsync(st)
		}
		sBlock(c, p, func() {
			a.etFieldRow(c, p, "et-host", "节点名称", &st.hostname, "mac-pix", false, nil)
			a.etFieldRow(c, p, "et-net", "网络名称", &st.networkName, "pix-...", false, nil)
			a.etFieldRow(c, p, "et-sec", "网络密钥", &st.networkSecret, "••••••••••••", true, &st.showSecret)
			a.etFieldRow(c, p, "et-peers", "引导节点（逗号分隔）", &st.peersText, "tcp://host:11010, udp://host:11010", false, nil)
			a.etFieldRow(c, p, "et-target", "目标服务地址", &st.targetAddr, "10.126.0.10:23020", false, nil)
			a.etFieldRow(c, p, "et-user", "认证用户名", &st.authUsername, "pix", false, nil)
			a.etFieldRow(c, p, "et-pass", "认证密码", &st.authPassword, "••••••••••••", true, &st.showPassword)
			ui.Row(c).AlignItems(ui.Center).Gap(sgStep6).Padding(sgStep6, 0, 0, 0).Children(func() {
				ui.Text(c, "配置保存至本机 0600 文件，不写入 .app 包内").FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).MaxLines(1)
				ui.Spacer(c)
				if sButton(c.Key("et-save"), p, btnPrimary, "保存并重连", st.saving).Clicked() {
					cfg, err := a.etBuildConfigFromForm(st)
					if err != nil {
						st.actionMsg, st.actionIsErr = err.Error(), true
					} else if err := easytier.SaveConfig(cfgPath, cfg); err != nil {
						st.actionMsg, st.actionIsErr = "保存失败："+err.Error(), true
					} else if a.etCtrl == nil || a.etCtrl.Reconnect == nil {
						st.actionMsg, st.actionIsErr = "已保存至 "+cfgPath, false
					} else {
						st.saving, st.actionMsg, st.actionIsErr = true, "配置已保存，正在重连…", false
						go func() {
							rerr := a.etCtrl.Reconnect(cfg)
							a.update(func() {
								st.saving = false
								if rerr != nil {
									st.actionMsg, st.actionIsErr = "已保存，但重连失败："+rerr.Error(), true
								} else {
									st.actionMsg, st.actionIsErr = "已保存并重连成功", false
									a.etRefreshAsync(st)
								}
							})
						}()
					}
				}
			})
			if len(st.localPeers) > 0 {
				ui.Column(c).Gap(3).Padding(sgStep6, 0, 0, 0).Children(func() {
					ui.Text(c, "当前节点").FontSize(textXs).FontWeight(500).LineHeight(lhXs).TextColor(p.MutedForeground).Padding(0, 0, 2, 0)
					for i, peer := range st.localPeers {
						addr := peer.CIDR
						if addr == "" {
							addr = peer.IPv4
						}
						a.etPeerRow(c.Key(fmt.Sprintf("glp-%d", i)), p, peer.Hostname, addr, peer.Cost, peer.LatMS, peer.TunnelProto)
					}
				})
			}
		})
	})
}

// sbEasyTierChip draws a compact EasyTier status pill in the sidebar footer
// when running in embedded EasyTier mode.
func (a *App) sbEasyTierChip(c *ui.Context, p *theme.Palette) {
	if !a.easytierMode {
		return
	}
	t := a.etCurrentTunnel()
	if a.connected && (t == nil || t.IsRunning()) {
		return
	}
	dot := ui.Hex("#ef4444")
	label := "未连接"
	tip := "服务端未连接 — 点击查看连接状态"
	if t != nil && t.IsRunning() {
		dot = ui.Hex("#f59e0b")
		label = "连接中…"
		tip = "正在连接服务端…"
	}
	ui.Box(c).Width(3.25).Shrink(0)
	b := ui.ButtonBase(c.Key("sbEasyTierChip")).Shrink(0).Padding(3.25, 7.5).Radius(999).
		Gap(4.5).AlignItems(ui.Center).Label(label).Tooltip(tip)
	bg, fg := p.Foreground.Alpha(0.05), p.MutedForeground.Alpha(0.9)
	if b.Hovered() {
		bg, fg = p.Foreground.Alpha(0.09), p.Foreground
	}
	b.Background(bg).Children(func() {
		ui.Box(c).Size(6.5, 6.5).Radius(999).Background(dot).Shrink(0)
		ui.Text(c, label).FontSize(11).FontWeight(500).LineHeight(lhXs).TextColor(fg).NoWrap()
	})
	if b.Clicked() {
		a.showSettings("general", "")
	}
}
