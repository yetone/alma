# 892: Messages lost behind a Codex panel

2027-01-02 · GitHub: #1756 · herdr chats with Codex, every client

## What happened

`/status`, sent from the chat to Codex, showed nothing. The next message went
nowhere either, and so did every one after it.

Codex opens a panel for `/status`, `/hooks`, `/model`, `/diff` and others. Its
input box is gone, or behind the panel, and the panel has the keyboard. Alma
pasted the next message into that, where it was lost, and its Enter picked
whatever row was highlighted. The chat reads Codex's rollout, which says
nothing about panels, so nobody was told.

## Fix

- The server reads the screen before it sends (`codex_panel.go`). A panel is
  known by the keys named at its foot. Esc closes it, three times at most, and
  then the message goes. An approval is no panel: Esc would turn it down.
- The list of earlier chats (`/resume`) is left open and the send is refused
  with a reason, as Esc there leaves Codex.
- The desktop chat shows what a command printed or opened, under the command.
- The `/` lists follow the commands these programs have today, and Alma's own
  (`/rewind`, `/side`) are marked as Alma's.

## Checks

The real Codex CLI 0.180 against a local stand-in for its model: one Esc closed
each panel and the next message arrived, 20 of 20 in a wide pane and 13 of 13
in a narrow one. With a turn at work, Esc on a panel did not stop the turn, 8
of 8. 37 of its screens are test fixtures. Not seen: Claude Code's own panels,
which need an account.

## Lesson

A terminal program has more states than "working" and "idle". Before typing
into one, look at what has the keyboard.
