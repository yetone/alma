# 876: a board card with Autopilot never started

2027-01-01 · GitHub #1744 (sunheyi6) · board: Autopilot, `alma board`, OpenCode in Herdr

## What happened

Three ways to start a card with Autopilot ended in nothing, and none of them
said why:

- a board whose agent is `alma` (or `acp:<name>`): the card's pane closed at
  once, or showed the command line's help;
- an OpenCode card with a model that OpenCode doesn't list: "OpenCode has no
  model …", with no hint at what to do;
- `alma board run <card> --autopilot`: the card ran once, as a plain run, with
  no verify command, no attempts and no keep-or-revert.

## Cause

- A card runs in Herdr, and Herdr starts the program named like the agent. The
  board accepted `alma` and `acp:<name>` since 12-30, but there the program
  `alma` is the command line, and `acp:x` isn't a program at all. The apps never
  offered them; only the CLI, the API and the board skill did. A test even
  listed them as accepted, and no test started such a card.
- The CLI read `--autopilot` with the helper for `--name value`. That helper
  takes the flag and the word after it out of the arguments; with no word after
  it, it answers "not given". So the bare switch, the way the help shows it, was
  dropped without a word. `--follow`, `--worktrees`, `--project` and
  `--keep-or-revert` were read by the same helper.
- The OpenCode check itself is right: OpenCode takes any model name and fails
  only at the next message. Only its words were too short.

While reading: choosing a verify command asks a model and tries the command,
inside the request, before the card is marked as running. That can take minutes,
and a second start in that time began a second run.

## Fix

- `isValidAgent` accepts Herdr's agents only. Creating or changing a board or a
  track with another one answers what is wrong and which names there are. A
  board saved earlier with such an agent says the same on its card, before a
  model is asked for anything.
- The CLI reads on/off switches with `onOff`: bare means on, and the next word
  is taken only when it is `on`, `off`, `yes`, `no`, `true`, `false` or `none`.
- The OpenCode message says where the list comes from (`opencode models`) and
  what to do.
- A card that is starting can't be started again until that start has ended.
- The board skill no longer names `alma` and `acp:<name>` as agents.

## Checks

- New tests, each failing on the old code: bare `--autopilot` in five places and
  the switches of `board set`; refused agents on create; a saved `alma` board,
  started both ways, asks no model and starts nothing in Herdr; two starts make
  one run.
- `internal/board` (three times over), `internal/autopilot`, the OpenCode tests
  in `internal/herdr`, the board tests in `internal/server`; the board CLI tests;
  builds for Windows, Linux and macOS.

## Not covered

- The report also had an empty answer after about 90 seconds. It didn't show up
  here. The model that picks the verify command has 90 seconds to answer, so the
  slow start is explained, the empty answer isn't.
- OpenCode's list is read without the environment a worktree's own settings add
  (`.alma/worktree.json`), so a provider that exists only there is still refused.
- No whole Autopilot run with a real agent.

## Lesson

A value a form accepts is a promise that it runs. When a list of allowed values
grows, one test has to start something with each new kind, not only save it. And
a switch needs its own reader: a helper for `--name value` turns a bare switch
into silence.
