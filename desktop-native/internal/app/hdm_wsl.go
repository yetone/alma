package app

import (
	"bufio"
	"bytes"
	"context"
	_ "embed"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os/exec"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

//go:embed wsl_host.py
var wslBootstrap string

// Only running hosts enter the registry: its notifier opens a store for
// every host. Listing the choices must never start a stopped distribution.
func (a *App) hdmListWSL() {
	m := &a.hds.hdm
	if runtime.GOOS != "windows" || m.wslListing {
		return
	}
	m.wslListing = true
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, 5*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, "wsl.exe", "--list", "--quiet")
		gd1HideConsole(cmd)
		out, err := cmd.Output()
		names := wslNames(out)
		a.update(func() {
			m.wslListing = false
			if err == nil {
				m.wslDistros = names
			}
		})
	}()
}

func wslNames(raw []byte) []string {
	s := string(raw)
	if bytes.IndexByte(raw, 0) >= 0 {
		u := make([]uint16, len(raw)/2)
		for i := range u {
			u[i] = binary.LittleEndian.Uint16(raw[i*2:])
		}
		s = string(utf16.Decode(u))
	}
	var names []string
	for _, line := range strings.Split(strings.TrimPrefix(s, "\ufeff"), "\n") {
		d := strings.TrimSpace(line)
		if d != "" && !strings.HasPrefix(strings.ToLower(d), "docker-desktop") && !slices.Contains(names, d) {
			names = append(names, d)
		}
	}
	return names
}

func (a *App) hdmWSLRows(c *ui.Context, p *theme.Palette, open *bool, pick func(string)) {
	m := &a.hds.hdm
	for _, d := range m.wslDistros {
		id := hoHostID("wsl:" + strings.ToLower(d))
		if a.rcHost(id) != nil {
			continue
		}
		label := d + " (WSL)"
		if m.wslStarting == id {
			label = i18n.T("herdr.add.connecting", "Connecting to {{name}}…", "name", d)
		}
		if hdsPopItem(c, p, "wsl-"+id, hdsIMonitor, label, p.Foreground, m.wslStarting != "").Clicked() && *open {
			m.wslStarting = id
			go a.hdmStartWSL(a.hds.reg, d, herdr.RemoteHost{ID: id, Label: label}, open, pick)
		}
	}
}

func (a *App) hdmStartWSL(reg *herdr.Registry, d string, host herdr.RemoteHost, open *bool, pick func(string)) {
	err := runWSLHost(a.ctx, d, func(port int) func() {
		remove := hdmRemote().RegisterLocalEndpoint(host, port)
		reg.Refresh()
		a.update(func() {
			a.hds.hdm.wslStarting = ""
			if *open {
				*open = false
				pick(host.ID)
			}
		})
		return func() {
			remove()
			if a.ctx.Err() == nil {
				reg.Refresh()
			}
		}
	})
	if a.ctx.Err() != nil {
		return
	}
	a.update(func() {
		delete(a.hds.watched, host.ID)
		if a.hds.hdm.wslStarting == host.ID {
			a.hds.hdm.wslStarting = ""
		}
		if err != nil {
			a.showError(d + ": " + err.Error())
		}
	})
}

// The Linux launcher binds loopback only. WSL forwards it to Windows.
// Check its device ID before handing the endpoint to the remote proxy.
func runWSLHost(ctx context.Context, distro string, ready func(int) func()) error {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	cmd := exec.Command("wsl.exe", "-d", distro, "--cd", "~", "--exec", "python3", "-c", strings.ReplaceAll(wslBootstrap, "\r\n", "\n"), strconv.Itoa(port))
	gd1HideConsole(cmd)
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err = cmd.Start(); err != nil {
		return err
	}
	stop := context.AfterFunc(ctx, func() { in.Close() })
	defer stop()
	// Bound startup (including the initial download), not the host lifetime.
	timer := time.AfterFunc(5*time.Minute, func() { cmd.Process.Kill() })
	line, _ := bufio.NewReader(out).ReadString('\n')
	timer.Stop()
	device := strings.TrimSpace(line)
	if device == "" {
		err = cmd.Wait()
		return fmt.Errorf("WSL: %v %s", err, strings.TrimSpace(stderr.String()))
	}
	client := http.Client{Timeout: time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	base := "http://127.0.0.1:" + strconv.Itoa(port)
	for range 30 {
		if ctx.Err() != nil {
			break
		}
		resp, err := client.Get(base + "/api/health")
		if err == nil {
			var h struct {
				DeviceID string
				Status   string
			}
			err = json.NewDecoder(resp.Body).Decode(&h)
			resp.Body.Close()
			if err == nil && h.DeviceID == device && h.Status == "ok" {
				unregister := ready(port)
				defer unregister()
				return cmd.Wait()
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	in.Close()
	cmd.Wait()
	return fmt.Errorf("cannot reach the Linux Alma server via WSL localhost forwarding")
}
