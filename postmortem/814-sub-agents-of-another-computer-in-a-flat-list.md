# 814: Sub-agents of another computer stood in the list as chats of their own

2026-12-31 · reported by the user with a screenshot · herdr, server

## What happened

The desktop sidebar lists a swarm's workers under the chat that started them.
With **This computer** or **All computers** picked, workers on another computer
were rows of their own beside their coordinator. With that computer itself
picked, the same agents sat under it. One list, two sets of rules.

## Cause

There are two ways to another computer's agents:

- A remote host has its own Alma. A client that picks it asks that Alma, which
  knows its swarms and leads.
- An SSH machine joined through Herdr Core (`hc machine add`) has its terminals
  among this computer's own, as `hc:<machine>/t2`. No Alma is asked.

Which chat started which is in the owner's Alma files (`swarms/`, `leads.json`).
Herdr Core only knows it for a terminal started with a parent, as a lead's
threads are. A swarm's workers had none, so the snapshot had no
`parent_pane_id` for them and every client drew them flat.

## Fix

- The relation goes on the terminal. The owner's Alma writes the label
  `alma.lead=<address of the lead's terminal>`: from the terminal's first moment
  for a new worker (`lead_pane` on the way to `terminal.run`), and within
  seconds for one that already runs (`internal/herdr/mainchat.go`).
- Every Alma that takes a snapshot reads the label and turns it into
  `parent_pane_id`, with the machine's prefix. Desktop, iOS and Android nest by
  that field already, so they need no change of their own.
- `hdsLeadPane` on the desktop takes a lead named `hc:<machine>/t1` for a pane
  of this computer's list, not of a remote host.

A worker is not made a child in Herdr Core. That was the first version. The code
that follows an agent into its new session (`coresessions.go`, `coreclaude.go`)
stops doing so when a live child sits in the same folder, and workers share
their coordinator's folder.

## Checks

- Two sandboxed computers in WSL, joined with a real Herdr Core, with a real
  swarm and a stand-in for Claude. Before: every worker flat in the viewer.
  After: every worker under its coordinator, the ones from before the update
  too, and a new one from the first snapshot it is in.
- 800 connections to each version while workers were being added: the same time
  to the first snapshot (median 2 ms), none empty.
- Tests: `mainchat_test.go`, `TestCoreShellUnderLeadPane`, `swarm_test.go`,
  `hds_mesh_nest_test.go`.

## Lessons

- What a list needs to know about an agent belongs on the agent's terminal. A
  file on the owner's computer is unknown to everyone who sees that terminal
  another way.
- Before using a field for a new purpose, look for who else reads it. `parent`
  looked like the natural place and also decides which session a chat shows.
- Check a list once for each way its rows can get there, not once for each
  filter.

## Not covered

- Both computers need the update. The owner writes the label and the viewer
  reads it.
- Agents started by an Alma chat (not a herdr one) that leads them, seen
  through the mesh: there is no pane to list them under.
- The desktop sidebar was checked by its unit tests and by the snapshot it is
  given, not by a screenshot of two real computers.
