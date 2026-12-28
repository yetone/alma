package acproutes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/yetone/alma/server-go/internal/acpsession"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/router"
	"github.com/yetone/alma/server-go/internal/routetest"
)

func TestAgyUsageByProvider(t *testing.T) {
	home := t.TempDir()
	bin := filepath.Join(home, "agy.exe")
	if err := os.WriteFile(bin, nil, 0600); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(home, "work account")
	dir := filepath.Join(other, ".gemini")
	if err := os.MkdirAll(filepath.Join(dir, "antigravity-cli"), 0700); err != nil {
		t.Fatal(err)
	}
	var calls int
	svc := Service{
		Host: acpsession.Host{GOOS: "windows", Home: home, Getenv: func(k string) string {
			if k == "AGY_BIN" {
				return bin
			}
			return ""
		}, Environ: func() []string {
			return []string{"UserProfile=default", "GEMINI_API_KEY=ignored", "AGY_CLI_FORCE_FILE_TOKEN_STORAGE=0", "PATH=" + home}
		}},
		AgyProfiles: func(context.Context) []AgyProfile {
			return []AgyProfile{{ID: "work", Dir: dir, Data: "antigravity-cli"}}
		},
		Run: func(_ context.Context, exe string, args, env []string) (string, string, error) {
			calls++
			if exe != bin || !slices.Equal(args, []string{"usage"}) || !slices.Contains(env, "USERPROFILE="+other) || !slices.Contains(env, "GEMINI_HOME="+dir) || !slices.Contains(env, "AGY_CLI_FORCE_FILE_TOKEN_STORAGE=1") || slices.Contains(env, "UserProfile=default") || slices.Contains(env, "GEMINI_API_KEY=ignored") {
				t.Error("wrong CLI or environment")
			}
			if calls == 2 {
				return "", "private CLI output", errors.New("failed")
			}
			return usageOut, "", nil
		},
	}
	r := router.New("")
	svc.Register(r)
	get := func(id string, status int) string {
		return jsonx.MarshalString(routetest.Obj(t, r, http.MethodGet, "/api/acp/agy-usage?providerId="+id, "", status))
	}
	get("unregistered", 404)
	if calls != 0 {
		t.Fatal("unknown account ran agy")
	}
	if body := get("work", 200); !strings.Contains(body, `"providerId":"work"`) || !strings.Contains(body, usageJSON) {
		t.Fatal(body)
	}
	if body := get("work", 502); strings.Contains(body, "private") || calls != 2 {
		t.Fatal("failure leaked or fell back to default")
	}
}

func TestAgyACPWindows(t *testing.T) {
	rows, err := parseAgyACP("### Credits\n- **Other**\n- Weekly Limit Remaining: 40%\n### Quota\r\n- **Gemini Models**\n  - Weekly Limit Remaining: 20% (resets 2026-12-28 16:23 +09:00)\n  - Five Hour Limit Remaining: 0%\n- **Claude and GPT models**\n  - Five Hour Limit Remaining: 100%\n")
	if err != nil || len(rows) != 3 || rows[0].Group != "Gemini Models" || rows[0].ResetsAt != "2026-12-28T07:23:00Z" || rows[1].Remaining != 0 || rows[1].Window != "fiveHour" || rows[2].Remaining != 100 {
		t.Fatalf("%+v %v", rows, err)
	}
	if _, err := parseAgyACP("no quota here"); err == nil {
		t.Fatal("unrecognized output accepted")
	}
}

func TestAgyReadsShareOneInvocationPerLogin(t *testing.T) {
	home := t.TempDir()
	bin := filepath.Join(home, "agy.exe")
	if err := os.WriteFile(bin, nil, 0600); err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		gate := make(chan struct{})
		calls := make(chan struct{}, 6)
		s := Service{
			Host: acpsession.Host{GOOS: "windows", Home: home, Getenv: func(k string) string {
				if k == "AGY_BIN" {
					return bin
				}
				return ""
			}},
			Run: func(_ context.Context, _ string, _, _ []string) (string, string, error) {
				calls <- struct{}{}
				<-gate
				return usageOut, "", nil
			},
		}
		for _, id := range []string{"", "", "work", "work", "school", "other"} {
			go func() {
				p := AgyProfile{ID: id, Dir: filepath.Join(home, ".gemini"), Data: "antigravity-cli"}
				if rows, err := s.sharedAgyUsage(t.Context(), p); err != nil || len(rows) != 4 {
					t.Error("missing shared result")
				}
			}()
		}
		synctest.Wait()
		if len(calls) != 3 {
			t.Errorf("expected a default and two isolated invocations at once, got %d", len(calls))
		}
		close(gate)
		synctest.Wait()
		if len(calls) != 4 {
			t.Fatalf("got %d invocations for four logins", len(calls))
		}
	})
}

// A CLI without the local command must never receive a chat prompt.
func TestAgyNativeUsageOnly(t *testing.T) {
	var s Service
	for _, tc := range []struct{ key, method, command string }{
		{"work", "session/new", "usage"},
		{"work", "session/resume", "usage"},
		{"home", "session/new", "other"},
	} {
		t.Run(tc.key+"/"+tc.method, func(t *testing.T) {
			client, cli := net.Pipe()
			defer client.Close()
			defer cli.Close()
			cli.SetDeadline(time.Now().Add(3 * time.Second))
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			done := make(chan []Window, 1)
			go func() {
				windows, _ := s.readACPUsage(ctx, tc.key, "C:/Temp", client, client)
				done <- windows
			}()
			decoder := json.NewDecoder(cli)
			request := func(method string) any {
				t.Helper()
				var m struct {
					ID     any
					Method string
					Params struct {
						SessionID string
						Prompt    []struct{ Text string }
					}
				}
				if err := decoder.Decode(&m); err != nil || m.Method != method {
					t.Fatalf("expected %s, got %s: %v", method, m.Method, err)
				}
				if method == "session/prompt" && (len(m.Params.Prompt) != 1 || m.Params.Prompt[0].Text != "/usage") {
					t.Fatal("unexpected prompt")
				}
				if method == "session/resume" && m.Params.SessionID != "test" {
					t.Fatal("resumed the wrong session")
				}
				return m.ID
			}
			reply := func(id any, result string) {
				fmt.Fprintf(cli, `{"jsonrpc":"2.0","id":%v,"result":%s}`+"\n", id, result)
			}
			reply(request("initialize"), `{"protocolVersion":1,"agentCapabilities":{"sessionCapabilities":{"resume":{}}}}`)
			reply(request(tc.method), `{"sessionId":"test"}`)
			name := tc.command
			fmt.Fprintf(cli, `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"test","update":{"sessionUpdate":"available_commands_update","availableCommands":[{"name":%q}]}}}`+"\n", name)
			if name != "usage" {
				cli.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
				if _, err := decoder.Token(); err == nil {
					t.Fatal("sent a request without an advertised /usage")
				}
				cli.Close()
				if len(<-done) != 0 {
					t.Fatal("unexpected result")
				}
				return
			}
			id := request("session/prompt")
			for _, sid := range []string{"other", "test"} {
				fmt.Fprintf(cli, `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":%q,"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"### Quota\n- **Gemini**\n- Weekly Limit Remaining: 0%%\n"}}}}`+"\n", sid)
			}
			reply(id, `{"stopReason":"end_turn"}`)
			reply(request("session/close"), "{}")
			if rows := <-done; len(rows) != 1 || rows[0].Remaining != 0 {
				t.Fatalf("unexpected rows: %+v", rows)
			}
		})
	}
}
