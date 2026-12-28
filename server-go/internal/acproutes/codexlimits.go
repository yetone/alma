package acproutes

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os/exec"
	"strings"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// ReadCodexLimits asks the Codex CLI what is left on the login of home, a
// CODEX_HOME: `codex app-server`'s account/rateLimits/read, which asks
// OpenAI with Codex's own login. The answer is its rateLimits.
func (s *Service) ReadCodexLimits(ctx context.Context, home string) (*jsonx.Object, error) {
	res, err := s.codexRequest(ctx, home, "account/rateLimits/read", nil)
	if err != nil {
		return nil, err
	}
	if l := codexOwnLimits(res); l != nil {
		return l, nil
	}
	return nil, errString("codex: no limits in the answer")
}

// ReadCodexSkills asks the same CLI that resolves plugins, nested skills and
// disabled entries for the TUI. An empty skills array is a valid answer.
func (s *Service) ReadCodexSkills(ctx context.Context, home, cwd string) ([]any, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	res, err := s.codexRequest(ctx, home, "skills/list", map[string][]string{"cwds": {cwd}})
	if err != nil {
		return nil, err
	}
	data, _ := res.Val("data").([]any)
	if len(data) == 1 {
		entry, _ := data[0].(*jsonx.Object)
		if entry == nil {
			return nil, errString("codex: invalid skills entry")
		}
		if skills, ok := entry.Val("skills").([]any); ok {
			return skills, nil
		}
	}
	return nil, errString("codex: no skill list in the answer")
}

// codexRequest starts one stdio app-server for a single read, on the given account.
func (s *Service) codexRequest(ctx context.Context, home, method string, params any) (*jsonx.Object, error) {
	bin := s.Host.FindCommand("codex")
	if bin == "" {
		return nil, errString("codex is not installed")
	}
	timeout := s.Timeout
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var environ []string
	if s.Host.Environ != nil {
		environ = s.Host.Environ()
	}
	win := s.Host.GOOS == "windows"
	key, value := s.Host.AugmentedAcpPath()
	run := s.Host.ResolveSpawnable(bin, []string{"app-server"})
	cmd := exec.CommandContext(ctx, run.Command, run.Args...)
	cmd.Env = withEnv(withEnv(environ, key, value, win), "CODEX_HOME", home, win)
	cmd.WaitDelay = 2 * time.Second
	hideWindow(cmd)
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	type answer struct {
		result *jsonx.Object
		err    error
	}
	got := make(chan answer, 1)
	go func() {
		res, err := askCodex(in, out, method, params)
		got <- answer{res, err}
	}()
	var a answer
	select {
	case a = <-got:
	case <-ctx.Done(): // killed, though a launcher's child may live on
		a.err = ctx.Err()
	}
	// Codex ends when its input does, behind an npm launcher too; one that
	// doesn't is killed.
	in.Close()
	stop := time.AfterFunc(3*time.Second, cancel)
	defer stop.Stop()
	_ = cmd.Wait()
	return a.result, a.err
}

func askCodex(in io.Writer, out io.Reader, method string, params any) (*jsonx.Object, error) {
	const hello = `{"id":1,"method":"initialize","params":{"clientInfo":{"name":"alma","title":"Alma","version":"1"}}}` + "\n"
	request := jsonx.NewObject()
	request.Set("id", 2)
	request.Set("method", method)
	if params != nil {
		request.Set("params", params)
	}
	ask := `{"method":"initialized"}` + "\n" + request.String() + "\n"
	if _, err := io.WriteString(in, hello); err != nil {
		return nil, err
	}
	r := bufio.NewReader(out)
	for {
		line, err := r.ReadBytes('\n')
		if v, perr := jsonx.Parse(line); perr == nil {
			if o, _ := v.(*jsonx.Object); o != nil {
				id, _ := o.Val("id").(float64) // 0 in a notice
				if e, _ := o.Val("error").(*jsonx.Object); e != nil && id > 0 {
					why, _ := e.Val("message").(string)
					return nil, errString("codex: " + why)
				}
				res, _ := o.Val("result").(*jsonx.Object)
				switch {
				case id == 1:
					if _, err := io.WriteString(in, ask); err != nil {
						return nil, err
					}
				case id == 2:
					if res == nil {
						return nil, errString("codex: missing result")
					}
					return res, nil
				}
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil, errString("codex ended without an answer")
			}
			return nil, err
		}
	}
}

// codexOwnLimits is the plan's own allowance, not one model's.
func codexOwnLimits(res *jsonx.Object) *jsonx.Object {
	l, _ := res.Val("rateLimits").(*jsonx.Object)
	if l != nil {
		if id, _ := l.Val("limitId").(string); id == "" || strings.EqualFold(id, "codex") {
			return l
		}
	}
	if by, _ := res.Val("rateLimitsByLimitId").(*jsonx.Object); by != nil {
		l, _ := by.Val("codex").(*jsonx.Object)
		return l
	}
	return nil
}
