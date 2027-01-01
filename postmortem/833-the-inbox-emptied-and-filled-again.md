# 833: The inbox emptied and filled again

**Date**: 2027-01-01
**Affected**: the inbox on every client, 0.4.3228 to 0.4.3239
**Severity**: high for whoever uses Alma with agents on another computer

## What the user saw

"What is here vanishes at times, comes back after a while, and vanishes
again." The Inbox tab in the sidebar was blank, then full, then blank. Chats
in muted workspaces never showed at all.

## Cause

The server made the list from what it could see at that moment.

1. A row needed its pane in Herdr's current snapshot. Herdr lists only the
   terminals of computers that are connected. When the connection to another
   computer dropped for a few seconds, all rows of its agents left together,
   and came back with it. The same when Herdr could not be read.
2. An unread reply was kept as the state `finished` of its pane, and the next
   state wrote over it. A background task that wakes its agent sets the pane to
   `working`, so the reply left the list before anybody read it. An agent that
   was connecting again (`blocked`, `disconnected`) did the same, and its
   reply came back with a new time, even one that was read.
3. `idle` was taken as "the user looked at the terminal". After a restart Herdr
   Core reports every finished chat as idle, so a restart emptied the list.
4. Muted chats were left out by design. Muting is how a user stops
   notifications, not how they say that a chat doesn't matter: with most
   workspaces muted, most of the inbox was missing.

The tests had one computer that never went away and agents that worked once.

## Fix

- `hold` keeps the panes that dropped out of sight as they last were: as long
  as their computer isn't connected or Herdr can't be read, and else for 20
  seconds. A closed tab's row still leaves at once.
- `attention_events` has `held_at` and `held_preview`: the reply that was
  unread as the next round began. It stays in the list until it is read or
  the next reply takes its place.
- Idle clears a reply only when the pane was seen working, blocked or done
  before, or Herdr.app says the terminal was looked at.
- Muted chats are in the inbox. Phones and the desktop still don't notify.

## Lessons

- "Not in the snapshot" is not "gone". A list the user works through needs a
  reason to take a row away: dealt with, or known to be closed.
- A state that says two things (what the agent does, whether its words were
  read) loses one when the other changes. Keep them apart.
- Try lists of agents with a second computer whose connection drops, and with
  agents that wake up by themselves.

## Tests

`TestInboxHerdrAway`, `TestInboxHerdrWokenKeepsItsReply`,
`TestInboxHerdrNotLookedAt`, `TestInboxHerdrMuted` in
`server-go/internal/server/inbox_test.go`; `TestInboxListThatGetsShort` in
`desktop-native/internal/app/ibx_test.go`.
