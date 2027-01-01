# 813: Every chat on the other Mac called by the shell's prompt

2026-12-31 · reported by the user with a screenshot · herdr, server

## What happened

With "All computers" or "This Mac" chosen, the chats of another Mac in the hc
mesh were all called `me@mac: ~/project`: three rows in one project, three
times the same words. With that Mac chosen itself, the same chats had their
right titles.

## Cause

agy, grok, pi and omp write a chat's title in their own files and leave the
terminal's title alone. What the terminal says is what the shell set before the
agent ran: its prompt.

- `PaneReaders.SessionTitle` reads those files and puts the title over the
  terminal's, but gave up on a pane of another computer (`if r.remote(id)
  { return "" }`).
- An empty answer means "no title known", so the terminal's stayed up. The
  clients can't tell a prompt from a title.
- Choosing the other Mac asks that Mac's own Alma, for which the files are
  local. That is why only the lists that mix computers were wrong.

## Fix

- `FarTitles` reads the titles on the other computer through hc, by the parsers
  the local reader uses. A list never waits for it: a title that arrives later
  redraws the rows. The file is sent (packed) only when its checksum changed.
  An untitled chat is looked at after 5 s, slowing to 30 s; a computer that
  can't be read after 5 s, slowing to 5 min, and its titles stay meanwhile.
- A prompt is no title: for a pane with an agent, a terminal title of the form
  `user@host: path` counts as none, so the client falls back to the chat's
  first words. A plain shell keeps its own.

## Checks

- `fartitles_test.go`: the scripts run in a real `sh` on real files. It covers
  the list from hc to the pane, an unchanged file, a rename, half a file, a
  computer away, a login shell that talks first and a computer without gzip.
  With the reader not wired in, the first test fails.
- Not checked: two real computers in one mesh, before and after. The rig needs
  WSL, which did not start that day.

## Lessons

- A `return ""` for "remote" is a feature missing, not an answer. When a reader
  gives up on another computer, look at what the row shows instead.
- Test a list with chats of another computer in it, not only that computer's
  own list.
