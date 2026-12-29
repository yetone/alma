package herdr

import (
	"bytes"
	"context"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/workspaces"
)

const (
	remoteCommandsMarker   = "ALMA_CMDS_V1\x00"
	remoteCommandsEnd      = "ALMA_CMDS_END"
	remoteCommandsTimeoutS = 15
	remoteCommandsTTL      = 10 * time.Second
	remoteCommandsMaxCache = 64
)

type remoteCommandRun struct {
	at   time.Time
	done chan struct{}
	list []agentCommand
	ok   bool
}

type remoteCommandsCache struct {
	mu   sync.Mutex
	runs map[string]*remoteCommandRun
}

// validRemoteMachine accepts herdr-core machine names (letters, digits, '.',
// '-', '_', '@', ':') while rejecting empty strings, leading '-', path
// separators, whitespace, control characters and shell metacharacters.
func validRemoteMachine(m string) bool {
	if m == "" || len(m) > 128 || m[0] == '-' || m == "." || m == ".." {
		return false
	}
	for _, r := range m {
		switch {
		case r >= 'a' && r <= 'z',
			r >= 'A' && r <= 'Z',
			r >= '0' && r <= '9',
			r == '-', r == '_', r == '.', r == '@', r == ':':
		default:
			return false
		}
	}
	return true
}

// normalizeRemoteCwd validates and cleans a POSIX cwd for a remote machine,
// supporting both absolute POSIX paths and home-relative ~/... paths.
func normalizeRemoteCwd(raw string) (cleaned string, fromHome bool, ok bool) {
	if raw == "" || strings.ContainsRune(raw, 0) {
		return "", false, false
	}
	if raw == "~" {
		return "", true, true
	}
	if strings.HasPrefix(raw, "~/") {
		tail := path.Clean(raw[2:])
		if tail == "." {
			return "", true, true
		}
		if tail == ".." || strings.HasPrefix(tail, "../") {
			return "", false, false
		}
		return tail, true, true
	}
	if linuxAbs(raw) {
		return path.Clean(raw), false, true
	}
	return "", false, false
}

// commandMachine returns the remote herdr-core machine name for a /api/herdr/commands
// request and whether the request targets a remote machine. When remote is true
// and machine is "", the request named an invalid machine and must return an
// empty list without reading the local host disk.
func (s *Service) commandMachine(pane, asked string) (machine string, remote bool) {
	asked = strings.TrimSpace(asked)
	if asked != "" && !validRemoteMachine(asked) {
		return "", true
	}
	if pane != "" {
		if s.Runtime != nil {
			if s.Runtime.Router != nil {
				if addr := s.Runtime.Router.remoteAddress(pane); addr != "" {
					m := MachineOf(addr)
					if !validRemoteMachine(m) {
						return "", true
					}
					return m, true
				}
			}
			if s.Runtime.Sources != nil {
				if addr := s.Runtime.Sources.RemoteAddress(pane); addr != "" {
					m := MachineOf(addr)
					if !validRemoteMachine(m) {
						return "", true
					}
					return m, true
				}
			}
		}
		if isCoreID(pane) {
			if m := MachineOf(fromCoreID(pane)); m != "" {
				if !validRemoteMachine(m) {
					return "", true
				}
				return m, true
			}
			// An hc:<term> pane with no machine prefix definitively runs on this computer.
			return "", false
		}
	}
	if asked != "" {
		return asked, true
	}
	return "", false
}

func (s *Service) commandMachineExec() MachineExec {
	if s.Runtime != nil && s.Runtime.Router != nil {
		return s.Runtime.Router.machineExec()
	}
	return nil
}

// machineCommands discovers slash commands, skills or mentions on another
// herdr-core machine via a single POSIX sh machine.exec call, with short TTL
// caching and single-flight deduplication. The shared exec runs detached from
// any single caller's context (bounded by remoteCommandsTimeoutS) so one
// cancelled request never aborts another waiter; each caller still returns
// promptly if its own ctx is cancelled. Errors and truncated output are never
// cached and degrade gracefully to an empty list.
func (s *Service) machineCommands(ctx context.Context, machine, agent, kind, cwd string) []agentCommand {
	exec := s.commandMachineExec()
	if exec == nil {
		return nil
	}
	script := machineCommandsScript(agent, kind, cwd)
	if script == "" {
		return nil
	}
	cwdKey := ""
	if cleaned, fromHome, ok := normalizeRemoteCwd(cwd); ok {
		if fromHome {
			if cleaned == "" {
				cwdKey = "~"
			} else {
				cwdKey = "~/" + cleaned
			}
		} else {
			cwdKey = cleaned
		}
	}
	key := machine + "\x00" + agent + "\x00" + kind + "\x00" + cwdKey
	now := s.clock()

	c := &s.remoteCommands
	c.mu.Lock()
	if c.runs == nil {
		c.runs = map[string]*remoteCommandRun{}
	}
	if seen := c.runs[key]; seen != nil {
		select {
		case <-seen.done:
			if seen.ok && now.Sub(seen.at) < remoteCommandsTTL {
				c.mu.Unlock()
				return seen.list
			}
		default:
			c.mu.Unlock()
			select {
			case <-seen.done:
				if seen.ok {
					return seen.list
				}
				return nil
			case <-ctx.Done():
				return nil
			}
		}
	}
	// Evict expired or oldest completed entries before inserting when full.
	if len(c.runs) >= remoteCommandsMaxCache {
		for k, r := range c.runs {
			select {
			case <-r.done:
				if now.Sub(r.at) >= remoteCommandsTTL {
					delete(c.runs, k)
				}
			default:
			}
		}
		if len(c.runs) >= remoteCommandsMaxCache {
			var oldestKey string
			var oldestAt time.Time
			for k, r := range c.runs {
				select {
				case <-r.done:
					if oldestKey == "" || r.at.Before(oldestAt) {
						oldestKey, oldestAt = k, r.at
					}
				default:
				}
			}
			if oldestKey != "" {
				delete(c.runs, oldestKey)
			}
		}
	}
	run := &remoteCommandRun{done: make(chan struct{})}
	c.runs[key] = run
	c.mu.Unlock()

	go func() {
		defer func() {
			if !run.ok {
				c.mu.Lock()
				if c.runs[key] == run {
					delete(c.runs, key)
				}
				c.mu.Unlock()
			}
			close(run.done)
		}()
		res, err := exec(machine, script, remoteCommandsTimeoutS)
		if err == nil && res.Code == 0 {
			if list, ok := parseMachineCommands(agent, kind, res.Stdout); ok {
				run.at = s.clock()
				run.list = list
				run.ok = true
			}
		}
	}()

	select {
	case <-run.done:
		if run.ok {
			return run.list
		}
		return nil
	case <-ctx.Done():
		return nil
	}
}

// machineCommandsScript builds a POSIX sh script (dash/bash/zsh/ash compatible,
// no external tools beyond head/tr/printf) that scans the same command, prompt,
// skill and agent folders as local listAgentCommands/codexSkills/claudeAgents.
// Each discovered file is emitted as: <tag>\0<name>\0<first 8 KiB with NUL->space>\0
// followed by ALMA_CMDS_END\0 so truncated output is never accepted.
func machineCommandsScript(agent, kind, cwd string) string {
	needSkill := false
	needFlat := false
	needNested := false

	switch {
	case kind == "mentions" && agent == "codex":
		needSkill = true
	case kind == "mentions" && agent == "claude":
		needNested = true
	case kind == "mentions":
		return ""
	case agent == "omp":
		needSkill, needFlat, needNested = true, true, true
	case agent == "pi":
		needSkill, needFlat = true, true
	case agent == "claude":
		needSkill, needNested = true, true
	case agent == "codex":
		needFlat = true
	case agent == "agy":
		needSkill, needFlat = true, true
	default:
		return ""
	}

	var b strings.Builder
	b.WriteString("export LC_ALL=C\n")
	b.WriteString(`printf 'ALMA_CMDS_V1\000'` + "\n")
	b.WriteString("cnt=0\n")
	b.WriteString(`home=${HOME:-}
if [ -z "$home" ]; then home=$(cd ~ 2>/dev/null && pwd); fi
case "$home" in
  /) ;;
  */) while [ "$home" != "/" ] && [ "${home%/}" != "$home" ]; do home=${home%/}; done ;;
esac
case "$home" in
  /) hbase= ;;
  *) hbase=$home ;;
esac
emit() {
  [ -f "$3" ] && [ -r "$3" ] || return 0
  [ "$cnt" -lt 400 ] || return 0
  printf '%s\000%s\000' "$1" "$2"
  head -c 8192 < "$3" 2>/dev/null | tr '\000' ' '
  printf '\000'
  cnt=$((cnt + 1))
}
`)

	if needSkill {
		b.WriteString(`sk() {
  [ "$cnt" -lt 400 ] && [ -d "$1" ] || return 0
  for e in "$1"/*; do
    [ "$cnt" -lt 400 ] || break
    [ -d "$e" ] || continue
    [ -f "$e/SKILL.md" ] || continue
    emit "$2" "${e##*/}" "$e/SKILL.md"
  done
}
`)
	}
	if needFlat {
		b.WriteString(`md_flat() {
  [ "$cnt" -lt 400 ] && [ -d "$1" ] || return 0
  for e in "$1"/*; do
    [ "$cnt" -lt 400 ] || break
    [ -e "$e" ] || continue
    [ -d "$e" ] && continue
    n=${e##*/}
    case "$n" in *.[mM][dD]) emit "$2" "${n%???}" "$e" ;; esac
  done
}
`)
	}
	if needNested {
		// Unrolled depth 0..3 traversal avoids non-POSIX `local` in dash/ksh.
		b.WriteString(`md3() {
  [ "$cnt" -lt 400 ] && [ -d "$1" ] || return 0
  for e3 in "$1"/*; do
    [ "$cnt" -lt 400 ] || break
    [ -e "$e3" ] || continue
    [ -d "$e3" ] && continue
    n3=${e3##*/}
    case "$n3" in *.[mM][dD]) emit "$2" "$3${n3%???}" "$e3" ;; esac
  done
}
md2() {
  [ "$cnt" -lt 400 ] && [ -d "$1" ] || return 0
  for e2 in "$1"/*; do
    [ "$cnt" -lt 400 ] || break
    [ -e "$e2" ] || continue
    n2=${e2##*/}
    if [ -d "$e2" ]; then
      md3 "$e2" "$2" "$3$n2:"
    else
      case "$n2" in *.[mM][dD]) emit "$2" "$3${n2%???}" "$e2" ;; esac
    fi
  done
}
md1() {
  [ "$cnt" -lt 400 ] && [ -d "$1" ] || return 0
  for e1 in "$1"/*; do
    [ "$cnt" -lt 400 ] || break
    [ -e "$e1" ] || continue
    n1=${e1##*/}
    if [ -d "$e1" ]; then
      md2 "$e1" "$2" "$3$n1:"
    else
      case "$n1" in *.[mM][dD]) emit "$2" "$3${n1%???}" "$e1" ;; esac
    fi
  done
}
md0() {
  [ "$cnt" -lt 400 ] && [ -d "$1" ] || return 0
  for e0 in "$1"/*; do
    [ "$cnt" -lt 400 ] || break
    [ -e "$e0" ] || continue
    n0=${e0##*/}
    if [ -d "$e0" ]; then
      md1 "$e0" "$2" "$n0:"
    else
      case "$n0" in *.[mM][dD]) emit "$2" "${n0%???}" "$e0" ;; esac
    fi
  done
}
`)
	}

	hasProj := false
	if cleaned, fromHome, ok := normalizeRemoteCwd(cwd); ok {
		hasProj = true
		if fromHome {
			if cleaned == "" {
				b.WriteString("cwd=$home\n")
			} else {
				b.WriteString(`cwd=
if [ -n "$home" ]; then cwd="$hbase/"` + machineShq(cleaned) + "; fi\n")
			}
		} else {
			b.WriteString("cwd=" + machineShq(cleaned) + "\n")
		}
		b.WriteString(`case "$cwd" in
  /) cbase= ;;
  *) cbase=$cwd ;;
esac
`)
	}

	switch {
	case kind == "mentions" && agent == "codex":
		if hasProj {
			b.WriteString(`if [ -n "$cwd" ]; then
  d=$cwd
  i=0
  while [ -n "$d" ] && [ "$i" -lt 64 ] && [ "$cnt" -lt 400 ]; do
    i=$((i + 1))
    case "$d" in /) b= ;; *) b=$d ;; esac
    sk "$b/.codex/skills" s
    sk "$b/.agents/skills" s
    [ -e "$b/.git" ] && break
    [ "$d" = "/" ] && break
    p=${d%/*}; [ -n "$p" ] || p=/
    [ "$p" = "$d" ] && break
    d=$p
  done
fi
`)
		}
		b.WriteString(`h=${CODEX_HOME:-}
case "$h" in
  /*) while [ "$h" != "/" ] && [ "${h%/}" != "$h" ]; do h=${h%/}; done ;;
  *) h= ;;
esac
if [ -z "$h" ] && [ -n "$home" ]; then h="$hbase/.codex"; fi
case "$h" in /) hdbase= ;; *) hdbase=$h ;; esac
if [ -n "$h" ]; then sk "$hdbase/skills" s; fi
if [ -n "$home" ]; then sk "$hbase/.agents/skills" s; fi
if [ -n "$h" ]; then sk "$hdbase/skills/.system" s; fi
sk "/etc/codex/skills" s
`)
	case kind == "mentions" && agent == "claude":
		if hasProj {
			b.WriteString(`if [ -n "$cwd" ]; then
  d=$cwd
  i=0
  while [ -n "$d" ] && [ "$i" -lt 64 ] && [ "$cnt" -lt 400 ]; do
    i=$((i + 1))
    if [ -n "$home" ] && [ "$d" = "$home" ]; then break; fi
    case "$d" in /) b= ;; *) b=$d ;; esac
    md0 "$b/.claude/agents" a
    [ -e "$b/.git" ] && break
    [ "$d" = "/" ] && break
    p=${d%/*}; [ -n "$p" ] || p=/
    [ "$p" = "$d" ] && break
    d=$p
  done
fi
`)
		}
		b.WriteString(`cc=${CLAUDE_CONFIG_DIR:-}
case "$cc" in
  /*)
    while [ "$cc" != "/" ] && [ "${cc%/}" != "$cc" ]; do cc=${cc%/}; done
    case "$cc" in /) ccbase= ;; *) ccbase=$cc ;; esac
    if [ -z "$home" ] || [ "$cc" != "$hbase/.claude" ]; then
      md0 "$ccbase/agents" a
    fi
    ;;
esac
if [ -n "$home" ]; then
  md0 "$hbase/.claude/agents" a
fi
`)
	case agent == "omp":
		b.WriteString(`own() {
  md_flat "$1/commands" c
  md_flat "$1/prompts" p
  sk "$1/skills" s
}
`)
		if hasProj {
			b.WriteString(`if [ -n "$cwd" ]; then own "$cbase/.omp"; fi` + "\n")
		}
		b.WriteString(`if [ -n "$home" ]; then own "$hbase/.omp/agent"; fi
for dir in .agents .agent; do
`)
		if hasProj {
			b.WriteString(`  if [ -n "$cwd" ]; then own "$cbase/$dir"; fi` + "\n")
		}
		b.WriteString(`  if [ -n "$home" ]; then own "$hbase/$dir"; fi
done
`)
		if hasProj {
			b.WriteString(`if [ -n "$cwd" ]; then
  md0 "$cbase/.claude/commands" c
  sk "$cbase/.claude/skills" s
fi
`)
		}
		b.WriteString(`if [ -n "$home" ]; then
  md0 "$hbase/.claude/commands" c
  sk "$hbase/.claude/skills" s
fi
`)
	case agent == "pi":
		if hasProj {
			b.WriteString(`if [ -n "$cwd" ]; then
  md_flat "$cbase/.pi/prompts" p
  sk "$cbase/.pi/skills" s
fi
`)
		}
		b.WriteString(`if [ -n "$home" ]; then
  md_flat "$hbase/.pi/agent/prompts" p
  sk "$hbase/.pi/agent/skills" s
fi
`)
		if hasProj {
			b.WriteString(`if [ -n "$cwd" ]; then
  d=$cwd
  i=0
  while [ -n "$d" ] && [ "$i" -lt 64 ] && [ "$cnt" -lt 400 ]; do
    i=$((i + 1))
    case "$d" in /) b= ;; *) b=$d ;; esac
    if [ -z "$home" ] || [ "$b/.agents/skills" != "$hbase/.agents/skills" ]; then
      sk "$b/.agents/skills" s
    fi
    [ -e "$b/.git" ] && break
    [ "$d" = "/" ] && break
    p=${d%/*}; [ -n "$p" ] || p=/
    [ "$p" = "$d" ] && break
    d=$p
  done
fi
`)
		}
		b.WriteString(`if [ -n "$home" ]; then
  sk "$hbase/.agents/skills" s
fi
`)
	case agent == "claude":
		if hasProj {
			b.WriteString(`if [ -n "$cwd" ]; then
  md0 "$cbase/.claude/commands" c
  sk "$cbase/.claude/skills" s
fi
`)
		}
		b.WriteString(`cc=${CLAUDE_CONFIG_DIR:-}
case "$cc" in
  /*)
    while [ "$cc" != "/" ] && [ "${cc%/}" != "$cc" ]; do cc=${cc%/}; done
    case "$cc" in /) ccbase= ;; *) ccbase=$cc ;; esac
    if [ -z "$home" ] || [ "$cc" != "$hbase/.claude" ]; then
      md0 "$ccbase/commands" c
      sk "$ccbase/skills" s
    fi
    ;;
esac
if [ -n "$home" ]; then
  md0 "$hbase/.claude/commands" c
  sk "$hbase/.claude/skills" s
fi
`)
	case agent == "codex":
		b.WriteString(`h=${CODEX_HOME:-}
case "$h" in
  /*) while [ "$h" != "/" ] && [ "${h%/}" != "$h" ]; do h=${h%/}; done ;;
  *) h= ;;
esac
if [ -z "$h" ] && [ -n "$home" ]; then h="$hbase/.codex"; fi
case "$h" in /) hdbase= ;; *) hdbase=$h ;; esac
if [ -n "$h" ]; then md_flat "$hdbase/prompts" p; fi
`)
	case agent == "agy":
		if hasProj {
			b.WriteString(`if [ -n "$cwd" ]; then
  d=$cwd
  i=0
  while [ -n "$d" ] && [ "$i" -lt 64 ] && [ "$cnt" -lt 400 ]; do
    i=$((i + 1))
    case "$d" in /) b= ;; *) b=$d ;; esac
    for root in .agents _agents .agent _agent; do
      sk "$b/$root/skills" s
      md_flat "$b/$root/workflows" c
    done
    [ -e "$b/.git" ] && break
    [ "$d" = "/" ] && break
    p=${d%/*}; [ -n "$p" ] || p=/
    [ "$p" = "$d" ] && break
    d=$p
  done
fi
`)
		}
		b.WriteString(`if [ -n "$home" ]; then
  g="$hbase/.gemini/config"
  sk "$g/skills" s
  md_flat "$g/global_workflows" c
  md_flat "$g/workflows" c
  sk "$hbase/.agents/skills" s
fi
`)
	}
	b.WriteString(`printf 'ALMA_CMDS_END\000'` + "\n")
	return b.String()
}

// parseMachineCommands decodes machineCommandsScript's stdout into agentCommand
// entries using the same frontmatter, naming and deduplication rules as local
// command discovery. ok=false when either the start or end marker is missing
// (e.g. truncated output or shell failure).
func parseMachineCommands(agent, kind string, out []byte) ([]agentCommand, bool) {
	marker := []byte(remoteCommandsMarker)
	idx := bytes.Index(out, marker)
	if idx < 0 {
		return nil, false
	}
	rest := out[idx+len(marker):]
	parts := bytes.Split(rest, []byte{0})

	var found []agentCommand
	seen := map[string]bool{}
	ended := false

	for i := 0; i < len(parts); i += 3 {
		if string(parts[i]) == remoteCommandsEnd && i+1 < len(parts) {
			ended = true
			break
		}
		if i+2 >= len(parts) {
			break
		}
		if len(found) >= maxCommandEntries {
			continue
		}
		tag := string(parts[i])
		itemName := workspaces.DecodeUTF8(parts[i+1])
		text := workspaces.DecodeUTF8(parts[i+2])

		switch {
		case kind == "mentions" && agent == "claude":
			if tag != "a" || !frontmatterHas(text, "description") {
				continue
			}
			name, desc, _, _ := describeCommand(text)
			if name == "" || !agentName.MatchString(name) || seen[name] {
				continue
			}
			seen[name] = true
			desc, _, _ = strings.Cut(desc, `\n`)
			found = append(found, agentCommand{name: name, description: jsonx.TrimJS(desc), source: "agent"})

		case kind == "mentions" && agent == "codex":
			if tag != "s" {
				continue
			}
			name, desc, _, _ := describeCommand(text)
			if name == "" || !skillOwnName.MatchString(name) {
				name = itemName
			}
			if name == "" || seen[name] {
				continue
			}
			seen[name] = true
			found = append(found, agentCommand{name: name, description: desc, source: "skill"})

		case kind != "mentions":
			var source string
			switch tag {
			case "c":
				source = "command"
			case "p":
				source = "prompt"
			case "s":
				source = "skill"
			default:
				continue
			}
			name, desc, hint, _ := describeCommand(text)
			own := itemName
			if source == "skill" && name != "" && skillOwnName.MatchString(name) {
				own = name
			}
			if own == "" {
				continue
			}
			switch {
			case source == "skill" && (agent == "omp" || agent == "pi"):
				own = "skill:" + own
			case source == "prompt" && agent == "codex":
				own = "prompts:" + own
			}
			if seen[own] {
				continue
			}
			seen[own] = true
			found = append(found, agentCommand{name: own, description: desc, hint: hint, source: source})
		}
	}
	if !ended {
		return nil, false
	}

	if kind == "mentions" && agent == "claude" {
		for _, a := range claudeBuiltinAgents {
			if !seen[a.name] {
				found = append(found, a)
			}
		}
	}
	return found, true
}
