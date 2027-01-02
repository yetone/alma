# 891: A message Codex kept to itself

2027-01-02 · GitHub: alma-releases#1168 · herdr chats with Codex, every client

## What happened

A message sent while Codex worked sometimes vanished from the chat after a
while. In the terminal it was still there: in Codex's input box, or in a list
of waiting messages over it. Three faults looked like one.

- **Enter was lost, and nobody looked.** Herdr Core answers a send with
  `started: true` when the agent works. For an agent that worked already,
  that is true before the message is sent, so Alma's check of the input box
  was over at once and the text stayed in the box.
- **The box was read wrongly.** With a title or a hint in Codex's footer, the
  rows under the box were taken for the message, or the message for a hint.
- **Codex's own queue was not read.** While a command runs, Codex keeps a new
  message on its screen only ("Messages to be submitted after next tool
  call") and writes it to the rollout when the command is over. The chat
  reads the rollout, and each client drops a sent message that the rollout
  hasn't got after 20 seconds.

## Fix

- `codexBox` reads the input box between its two rules, and nothing else.
- `EnsureSubmitted` is told when the agent was at work (`SubmitIO.Busy`). Then
  only the box counts: it has to be seen without the message for 600 ms, and
  Enter is pressed again while the text is still in it.
- `CodexQueuedOn` (`codex_queue.go`) reads the waiting messages from the
  screen, and the chat shows them as queued.
- The 20-second rule waits while the agent works, on desktop, iOS and
  Android. A slash command is left out: no transcript need ever have it.

## Checks

The real Codex CLI 0.180 against a local stand-in for its model, which makes
it run a long command: five of its screens (the command running, one message
waiting, two waiting, the command over, the answer there) are read right. A
lost Enter is covered by tests with a made-up screen only. Not seen by us:
the reporter's own case on Windows, which came and went.

## Lesson

"It started" proves a send only when it had not started before. Ask what the
answer would have been without the send; if it is the same, it is no proof.
