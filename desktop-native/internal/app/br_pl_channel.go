package app

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/yetone/alma/desktop-native/internal/api"
)

// The plugin UI host channel: what the Electron renderer gets over
// webContents IPC (PluginStatusBar, PluginNotificationListener and the
// three plugin modals), the native app gets from alma-server's /ws/plugins
// (server-patches/plugins-channel.patch, electron/plugins/uiHost.ts).
//
// brPlStart probes GET /api/plugins/ui-host. An alma-server without the
// patch answers 404, and the channel stays off (re-probed slowly, so a
// server upgraded underneath picks it up). With it, an api.Socket keeps
// /ws/plugins open with the usual 1s→8s backoff; every (re)connect starts
// with plugin_ui_hello followed by the current status bar and every
// request still waiting, so a modal that was open survives a reconnect.

// brPlFrame payloads, as uiHost.ts documents them.
type brPlInputBoxShow struct {
	RequestID   string `json:"requestId"`
	Title       string `json:"title"`
	Prompt      string `json:"prompt"`
	Placeholder string `json:"placeholder"`
	Value       string `json:"value"`
	Password    bool   `json:"password"`
}

type brPlQuickPickShow struct {
	RequestID string `json:"requestId"`
	Items     []struct {
		Label       string `json:"label"`
		Description string `json:"description"`
		Detail      string `json:"detail"`
		Value       any    `json:"value"`
	} `json:"items"`
	Title         string `json:"title"`
	Placeholder   string `json:"placeholder"`
	CanSelectMany bool   `json:"canSelectMany"`
}

type brPlConfirmShow struct {
	RequestID    string `json:"requestId"`
	Message      string `json:"message"`
	Title        string `json:"title"`
	ConfirmLabel string `json:"confirmLabel"`
	CancelLabel  string `json:"cancelLabel"`
	Type         string `json:"type"`
}

type brPlNotificationShow struct {
	Message  string   `json:"message"`
	Type     string   `json:"type"`
	Duration *float64 `json:"duration"` // ms; 0 stays, unset is 5s
}

// brPlChannel is one App's channel; Connect to another backend replaces it.
type brPlChannel struct {
	cancel context.CancelFunc
	client *api.Client
	shown  map[string]bool // request ids this channel put on screen (UI thread)
	hellos int             // host hellos or browser connections (UI thread)
	sock   *api.Socket     // set once it runs (brPlMu)

	statusOnly bool // a browser tab, never a plugin UI host
}

var (
	brPlMu       sync.Mutex
	brPlChannels = map[*App]*brPlChannel{}
)

// brPlStart is called from Connect with the new client.
func (a *App) brPlStart(client *api.Client) {
	if a.ctx == nil {
		return
	}
	ctx, cancel := context.WithCancel(a.ctx)
	ch := &brPlChannel{cancel: cancel, client: client, shown: map[string]bool{}, statusOnly: webBuild}
	brPlMu.Lock()
	if old := brPlChannels[a]; old != nil {
		old.cancel()
	}
	brPlChannels[a] = ch
	brPlMu.Unlock()
	a.update(a.f2PlReset) // f2_pl.go: the old backend's status bar goes
	go a.brPlRun(ctx, ch)
}

// brPlClient is the client of the live channel (for status bar clicks).
func (a *App) brPlClient() *api.Client {
	brPlMu.Lock()
	defer brPlMu.Unlock()
	if ch := brPlChannels[a]; ch != nil {
		return ch.client
	}
	return nil
}

func (a *App) brPlRun(ctx context.Context, ch *brPlChannel) {
	backoff := 2 * time.Second
	for ctx.Err() == nil {
		pctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		host, err := ch.client.BrPlUIHost(pctx)
		cancel()
		if err == nil {
			path := host.SocketPath(ch.statusOnly)
			if path == "" {
				return
			}
			sock := &api.Socket{URL: ch.client.WSURL(path)}
			sock.OnEvent = func(ev api.Event) { a.update(func() { a.brPlHandle(ctx, ch, ev) }) }
			brPlMu.Lock()
			ch.sock = sock
			brPlMu.Unlock()
			if !ch.statusOnly {
				// The server re-sends what is still pending after hello; close
				// what this side shows so a request that ended while the socket
				// was down does not linger.
				sock.OnClose = func(error) { a.update(func() { brPlDismissAll(ch); a.f2PlClosed(ch) }) }
				sock.Run(ctx)
				return
			}
			// Re-probe before reconnecting: an older server would treat
			// a status-only subscription as a desktop host.
			session, end := context.WithCancel(ctx)
			sock.OnConnect = func() {
				backoff = time.Second
				a.update(func() {
					if ctx.Err() == nil {
						a.brPlConnected(ch)
					}
				})
			}
			sock.OnClose = func(error) {
				end()
				a.update(func() { a.f2PlClosed(ch) })
			}
			sock.Run(session)
			end()
		}
		if errors.Is(err, api.ErrBrPlNoHost) {
			backoff = time.Minute // unpatched server: stay off, look again rarely
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		if backoff < 8*time.Second {
			backoff *= 2
		}
	}
}

func brPlDismissAll(ch *brPlChannel) {
	for id := range ch.shown {
		qwPlDismiss(id)
	}
	clear(ch.shown)
}

// brPlRespond posts a modal's answer; value nil is a cancel.
func (a *App) brPlRespond(ctx context.Context, ch *brPlChannel, requestID string, value any) {
	delete(ch.shown, requestID)
	go func() {
		rctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		_, _ = ch.client.BrPlRespond(rctx, requestID, value)
	}()
}

// After a server restart the plugins no longer know the open threads.
// Reactivate them so e.g. the Token Counter leaves "Tokens: 0" (Discord: 菜汤Andy).
func (a *App) brPlConnected(ch *brPlChannel) {
	if ch.hellos++; ch.hellos > 1 {
		st := a.w8()
		st.actCur, st.actIDs = "", nil
	}
}

// brPlHandle runs on the UI thread.
func (a *App) brPlHandle(ctx context.Context, ch *brPlChannel, ev api.Event) {
	if ctx.Err() != nil {
		return // a replaced channel's late frame
	}
	if ch.statusOnly && ev.Type != "plugin_statusbar_update" {
		return
	}
	a.w7PlRoute(ev) // w7_plugin_ui.go: the focused Settings window takes plugin UI
	switch ev.Type {
	case "plugin_ui_hello":
		brPlDismissAll(ch)
		a.brPlConnected(ch)
	case "plugin_statusbar_update":
		var d struct {
			Items []api.BrPlStatusItem `json:"items"`
		}
		if json.Unmarshal(ev.Data, &d) != nil {
			return
		}
		items := make([]qwPlStatusItem, 0, len(d.Items))
		for _, it := range d.Items {
			if ch.statusOnly {
				if it.Kind == "button" || it.Text == "" {
					continue
				}
				it.Command = ""
			}
			color, _ := tcColor(it.Color)
			items = append(items, qwPlStatusItem{
				ID: it.ID, PluginID: it.PluginID, Text: it.Text, Color: color, Tooltip: it.Tooltip,
				Command: it.Command, Alignment: it.Alignment, Priority: it.Priority, Visible: it.Visible, ThreadID: it.ThreadID,
				Icon: it.Icon, Button: it.Kind == "button",
			})
		}
		qwPlSetStatusBar(p1PlBarFilter(items)) // p1: fixture plugins off non-plugin shots (p1_plbar.go)
		a.plpRedraw()                          // the composers of the other windows
	case "plugin_notification_show":
		var d brPlNotificationShow
		if json.Unmarshal(ev.Data, &d) != nil || d.Message == "" {
			return
		}
		var dur *time.Duration
		if d.Duration != nil {
			v := time.Duration(*d.Duration * float64(time.Millisecond))
			dur = &v
		}
		a.qwPlNotify(d.Message, d.Type, dur)
	case "plugin_input_box_show":
		var d brPlInputBoxShow
		if json.Unmarshal(ev.Data, &d) != nil || d.RequestID == "" {
			return
		}
		ch.shown[d.RequestID] = true
		qwPlShowInputBox(qwPlInputBoxRequest{
			RequestID: d.RequestID, Title: d.Title, Prompt: d.Prompt,
			Placeholder: d.Placeholder, Value: d.Value, Password: d.Password,
		}, func(v *string) {
			if v == nil {
				a.brPlRespond(ctx, ch, d.RequestID, nil)
			} else {
				a.brPlRespond(ctx, ch, d.RequestID, *v)
			}
		})
	case "plugin_quick_pick_show":
		var d brPlQuickPickShow
		if json.Unmarshal(ev.Data, &d) != nil || d.RequestID == "" {
			return
		}
		if d.CanSelectMany {
			a.f2PlShowPickMany(ctx, ch, d) // f2_pl.go
			return
		}
		req := qwPlQuickPickRequest{RequestID: d.RequestID, Title: d.Title, Placeholder: d.Placeholder}
		for _, it := range d.Items {
			req.Items = append(req.Items, qwPlQuickPickItem{Label: it.Label, Description: it.Description, Detail: it.Detail, Value: it.Value})
		}
		ch.shown[d.RequestID] = true
		qwPlShowQuickPick(req, func(v any, ok bool) {
			if !ok {
				v = nil
			}
			a.brPlRespond(ctx, ch, d.RequestID, v)
		})
	case "plugin_confirm_dialog_show":
		var d brPlConfirmShow
		if json.Unmarshal(ev.Data, &d) != nil || d.RequestID == "" {
			return
		}
		ch.shown[d.RequestID] = true
		qwPlShowConfirm(qwPlConfirmRequest{
			RequestID: d.RequestID, Title: d.Title, Message: d.Message,
			ConfirmLabel: d.ConfirmLabel, CancelLabel: d.CancelLabel, Type: d.Type,
		}, func(ok bool) { a.brPlRespond(ctx, ch, d.RequestID, ok) })
	case "plugin_ui_dismiss":
		var d struct {
			RequestID string `json:"requestId"`
		}
		if json.Unmarshal(ev.Data, &d) != nil {
			return
		}
		delete(ch.shown, d.RequestID)
		qwPlDismiss(d.RequestID)
	default:
		a.f2PlHandle(ctx, ch, ev) // f2_pl.go: withProgress, panels
	}
}

// brPlExecute is the status bar item's click: POST /api/plugins/statusbar/
// execute, which answers at once (the command may open a modal and wait).
// thread is the conversation it was clicked in.
func (a *App) brPlExecute(pluginID, command, thread string) {
	c := a.brPlClient()
	if c == nil || command == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, 10*time.Second)
		defer cancel()
		_ = c.BrPlStatusBarExecute(ctx, pluginID, command, thread)
	}()
}
