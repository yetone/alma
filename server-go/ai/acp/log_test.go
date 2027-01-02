package acp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/ai/jsjson"
)

// Whatever goes wrong with an agent's message, the log has its kind and none
// of what it says.
func TestLogKeepsNoMessageText(t *testing.T) {
	var mu sync.Mutex
	var lines []string
	SetLogf(func(format string, args ...any) {
		mu.Lock()
		defer mu.Unlock()
		lines = append(lines, fmt.Sprintf(format, args...))
	})
	defer SetLogf(nil)

	peerR, ourW := io.Pipe()
	ourR, peerW := io.Pipe()
	go io.Copy(io.Discard, peerR)
	conn := NewConnection(ourR, ourW, func(ctx context.Context, method string, params any) (any, error) {
		return nil, errors.New("no: " + jsjson.MarshalString(params))
	}, func(ctx context.Context, method string, params any) error {
		if method == "boom" {
			panic("no: " + jsjson.MarshalString(params))
		}
		return MethodNotFound(method)
	})
	for _, l := range []string{
		`{"jsonrpc":"2.0","method":"_claude/taskLifecycle","params":{"message":{"prompt":"SECRET"}}}`,
		`{"jsonrpc":"2.0","method":"boom","params":{"x":"SECRET"}}`,
		`{"jsonrpc":"2.0","id":7,"method":"fs/write_text_file","params":{"content":"SECRET"}}`,
		`{"jsonrpc":"2.0","params":{"x":"SECRET"}}`,
		`"SECRET"`,
		`TOKEN=SECRET not json`,
	} {
		if _, err := io.WriteString(peerW, l+"\n"); err != nil {
			t.Fatal(err)
		}
	}
	peerW.Close()
	<-conn.done

	// The request is answered on its own goroutine.
	var all string
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		mu.Lock()
		n := len(lines)
		all = strings.Join(lines, "\n")
		mu.Unlock()
		if n >= 6 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d of 6 lines:\n%s", n, all)
		}
	}
	if strings.Contains(all, "SECRET") {
		t.Errorf("the log has the message's text:\n%s", all)
	}
	for _, want := range []string{`notification "_claude/taskLifecycle"`, `notification "boom"`, `request "fs/write_text_file"`, "-32601", "-32603"} {
		if !strings.Contains(all, want) {
			t.Errorf("the log lacks %s:\n%s", want, all)
		}
	}
}

func TestAuthMethodIDs(t *testing.T) {
	v, err := jsjson.DecodeString(`[{"id":"api-key","name":"n","description":"SECRET"},{"id":"chat-gpt"},null]`)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(authMethodIDs(v.([]any)), ","); got != "api-key,chat-gpt" {
		t.Errorf("got %s", got)
	}
}

// Agents push status notifications Alma has no use for, several a turn: each
// method is logged once, not once per message (GitHub: yetone/alma#1648).
// A handled notification that fails is still logged every time.
func TestUnknownNotificationIsLoggedOnce(t *testing.T) {
	var mu sync.Mutex
	var lines []string
	SetLogf(func(format string, args ...any) {
		mu.Lock()
		defer mu.Unlock()
		lines = append(lines, fmt.Sprintf(format, args...))
	})
	defer SetLogf(nil)

	// Every agent process is a connection of its own.
	for range 2 {
		conn := NewConnection(strings.NewReader(strings.Repeat(
			`{"jsonrpc":"2.0","method":"quota/status_update","params":{}}`+"\n"+
				`{"jsonrpc":"2.0","method":"_auth/status_update","params":{}}`+"\n"+
				`{"jsonrpc":"2.0","method":"session/update","params":{}}`+"\n", 3)),
			io.Discard, nil, func(ctx context.Context, method string, params any) error {
				if method == MethodSessionUpdate {
					return errors.New("bad update")
				}
				return MethodNotFound(method)
			})
		<-conn.Done()
	}

	mu.Lock()
	defer mu.Unlock()
	all := strings.Join(lines, "\n")
	for method, want := range map[string]int{"quota/status_update": 1, "_auth/status_update": 1, "session/update": 6} {
		if got := strings.Count(all, `"`+method+`"`); got != want {
			t.Errorf("%s is in the log %d times, want %d:\n%s", method, got, want, all)
		}
	}
}
