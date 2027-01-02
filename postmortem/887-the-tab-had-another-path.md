# 887: "opencode: not found" for an OpenCode that Alma itself had listed

2027-01-02 · X: @reatlat · Linux, headless `alma-server`, Herdr agent start

## What happened

On a fresh Linux install the first OpenCode chat ended with
`opencode: not found`. OpenCode was installed, and Alma offered it in the
list of agents. The reporter fixed the PATH by hand and went on.

Reproduced with the released server package on Ubuntu:

| Started with | Account's shell | Before |
| --- | --- | --- |
| no `SHELL` in the environment (systemd, `docker exec`, a cron line) | bash | `/bin/sh: 1: opencode: not found` |
| `SHELL=/bin/sh`, PATH line written after Herdr Core was running | sh | `/bin/sh: 1: opencode: not found` |
| `SHELL=/bin/bash` | bash | works |

## Cause

Two parts of Alma looked for the program in two places.

- The list of agents asks a login shell and also looks in the usual
  folders (`~/.local/bin`, `~/.opencode/bin`, npm, bun …), so it found
  OpenCode.
- The agent's tab is opened by Herdr Core with `$SHELL`, or `/bin/sh` when
  there is none. `sh` reads neither `.bashrc` nor `.bash_profile`, where
  OpenCode's installer writes its PATH line. Alma then typed the bare word
  `opencode` into that tab.

Each place that needed "the user's shell" also had its own answer for a
missing `SHELL`: `/bin/sh`, `/bin/bash`, `/bin/zsh`, or the account's.

## Fix

- One decision for the user's shell, used everywhere: `SHELL` if it can be
  run, else the account's shell, else the system's usual one (bash; zsh on a
  Mac; `/bin/sh` last)
  (`server-go/internal/usershell`, `electron/user-shell.ts`). The server
  puts it into its own environment when it starts, so Herdr Core and every
  tab get it too.
- When a tab answers that the program is not found, Alma looks for it the
  way the agent list does and types the start once more with the folder in
  front: `env PATH=<folder>:"$PATH" opencode …`. If the program is a script
  (`#!/usr/bin/env node`), the interpreter's folder goes along
  (`server-go/internal/herdr/offpath.go`, `electron/herdr/off-path.ts`).
  Only once, only on this computer, not on Windows.
- `~/.opencode/bin` is among the usual folders in every list.

## Checks

- The released package with the new server on Ubuntu, all three rows
  above: OpenCode starts. In the second row the tab shows the failed line
  and then the one that works.
- The typed line runs in sh, bash, zsh, dash, ksh and fish
  (`TestOffPathLineRuns`, where the shell is installed).
- `TestStartFindsAnAgentItsTabCannot`: found, found but still not
  starting, and not on the computer at all.

## Not covered

An agent on an SSH computer without an Alma: its tab's PATH is still the
only one that counts. Windows keeps its own lookup (see 587).

## Lesson

If one part of the app says a program is there, the part that starts it
has to use the same answer. A bare word typed into somebody's shell asks
the question again, and may get another answer.
