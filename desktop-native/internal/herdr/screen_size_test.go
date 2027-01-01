package herdr

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// The screen socket carries the view's grid to the host: the size asked
// for before the socket opened, each change once it settles (a drag's
// sizes as one), nothing for the same size, and the same size again when
// the view claims it back.
func TestScreenFeedSendsTheViewsSize(t *testing.T) {
	old := ScreenSizeSettle
	ScreenSizeSettle = 30 * time.Millisecond
	defer func() { ScreenSizeSettle = old }()

	var mu sync.Mutex
	var got [][2]int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/ws/herdr/screen" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"result":{"read":{"text":"$ "}}}`))
			return
		}
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		_ = c.Write(r.Context(), websocket.MessageText, []byte(`{"type":"screen","seq":1,"read":{"text":"$ "},"cols":200,"rows":120}`))
		for {
			_, b, err := c.Read(r.Context())
			if err != nil {
				return
			}
			var m struct {
				Type       string
				Cols, Rows int
			}
			if json.Unmarshal(b, &m) == nil && m.Type == "size" {
				mu.Lock()
				got = append(got, [2]int{m.Cols, m.Rows})
				mu.Unlock()
			}
		}
	}))
	defer srv.Close()

	f := NewScreenFeed(&Backend{Base: srv.URL, HTTP: srv.Client()}, "hc:t1", nil, nil)
	defer f.Close()
	f.SetSize(111, 42)
	wait := func(want ...[2]int) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for {
			mu.Lock()
			g := append([][2]int(nil), got...)
			mu.Unlock()
			if len(g) == len(want) {
				for i := range want {
					if g[i] != want[i] {
						t.Fatalf("sent %v, want %v", g, want)
					}
				}
				return
			}
			if len(g) > len(want) || time.Now().After(deadline) {
				t.Fatalf("sent %v, want %v", g, want)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	wait([2]int{111, 42})
	// A drag: only where it stopped goes.
	f.SetSize(112, 42)
	f.SetSize(113, 43)
	f.SetSize(120, 44)
	time.Sleep(100 * time.Millisecond)
	wait([2]int{111, 42}, [2]int{120, 44})
	f.SetSize(120, 44)
	f.SetSize(0, 0) // not laid out: no size
	time.Sleep(100 * time.Millisecond)
	wait([2]int{111, 42}, [2]int{120, 44})
	f.ClaimSize()
	time.Sleep(100 * time.Millisecond)
	wait([2]int{111, 42}, [2]int{120, 44}, [2]int{120, 44})
}

func TestScreenFeedDisplay(t *testing.T) {
	type message struct {
		Type       string
		Cols, Rows int
		Display    TerminalDisplay
	}
	got := make(chan message, 8)
	reconnect := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/ws/herdr/screen" {
			http.NotFound(w, r)
			return
		}
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		_ = c.Write(r.Context(), websocket.MessageText, []byte(`{"type":"screen","seq":1,"read":{"text":"$ "},"cols":100,"rows":30}`))
		for {
			_, b, err := c.Read(r.Context())
			if err != nil {
				return
			}
			var msg message
			if json.Unmarshal(b, &msg) != nil {
				return
			}
			got <- msg
			if msg.Type == "display" {
				<-reconnect
				return
			}
		}
	}))
	defer srv.Close()
	f := NewScreenFeed(&Backend{Base: srv.URL, HTTP: srv.Client()}, "hc:t1", nil, nil)
	defer f.Close()
	expect := func(want message) {
		t.Helper()
		select {
		case m := <-got:
			if m != want {
				t.Fatalf("got %+v, want %+v", m, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("missing %+v", want)
		}
	}
	light := TerminalDisplay{"#1c1c21", "#ffffff"}
	dark := TerminalDisplay{"#ededf1", "#1a1a1e"}
	f.SetGrid(100, 30, light)
	expect(message{"size", 100, 30, light})
	f.SetGrid(100, 30, dark)
	close(reconnect)
	expect(message{"display", 0, 0, dark})
	expect(message{"size", 100, 30, dark})
}

func TestShellCreationGetsCurrentDisplay(t *testing.T) {
	got := make(chan TerminalDisplay, 3)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Params struct{ Display TerminalDisplay }
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
		}
		got <- req.Params.Display
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"result":{}}`))
	}))
	defer srv.Close()
	reg := &Registry{}
	s := NewStore(&Backend{Base: srv.URL, HTTP: srv.Client()})
	s.display = reg.terminalDisplay
	params := map[string]any{"cwd": "/tmp"}
	for _, tc := range []struct {
		method string
		want   TerminalDisplay
	}{
		{"workspace.create", TerminalDisplay{"#1c1c21", "#ffffff"}},
		{"tab.create", TerminalDisplay{"#ededf1", "#1a1a1e"}},
		{"pane.read", TerminalDisplay{}},
	} {
		if tc.method != "pane.read" {
			reg.SetTerminalDisplay(tc.want)
		}
		if _, err := s.RPC(context.Background(), tc.method, params); err != nil {
			t.Fatal(err)
		}
		if d := <-got; d != tc.want || params["display"] != nil {
			t.Fatalf("%s: display %+v, input %v", tc.method, d, params)
		}
	}
}
