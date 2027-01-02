# 882: A cut reply left only silence

2027-01-02 · the personal chat's main thread · server; desktop, iOS and
Android for the part people see

## What happened

- 04:28: asked to put an agent on a bug, Alma ran `alma herdr new`. It failed
  (postmortem/883).
- 04:35: the step after it was cut: the model's stream closed halfway with
  `unexpected EOF`. A cut like that is normally tried again within seconds.
  This one was not.
- The phone showed the 👀 reaction and nothing else for about an hour. Nothing
  said that the reply had failed.

## Cause

Two faults, one under the other.

1. **The cut lost its type.**
   - `cutError` gives a cut stream the class the retry shell knows
     (`TypeError: terminated`).
   - The error also goes down the reply's UI stream, where it is only text. The
     reader at the end of that stream makes a plain error of the text and
     keeps it "if nothing came first".
   - `StreamTextResult.process` pushed the error to its readers *before* it
     told `OnError`. The two ran on different goroutines, so now and then the
     reader came first, and the real error was dropped for its text.
   - The retry shell did not know the words `unexpected EOF`. It took the cut
     for an error that no retry helps, and the turn was over.
2. **Nobody was told.**
   - The error is broadcast once, over the live socket. A phone that is asleep
     then, or opens the chat later, never hears it.
   - In the personal chat and in a bot's, a reply of steps alone draws no
     bubble. That is right while it works and wrong when it is the last thing
     in the chat: the person's message has nothing under it.

## Fix

- **Order.** An error goes to `OnError` before the stream's readers see it
  (`server-go/ai/stream_text.go`).
- **Rank.** A text read from the UI stream is marked as only text, and the
  cut's own error takes its place whichever comes first (`captureUIText`,
  `captureCut` in `turns/runner.go`). Any other error that came first still
  stands, as the contract test wants.
- **Words.** `unexpected EOF` counts as a cut in both servers
  (`turns/retryshell.go`, `electron/stream-termination.ts`), unless a parser
  says it: "unexpected EOF in JSON" is a broken document, not a broken
  connection. The retry goes on from the steps that finished, so no tool runs
  twice.
- **Said out loud.** When the last reply of a personal or bot chat was cut, the
  chat shows "Reply interrupted" with a way on: Continue where a step was
  done, Retry where none was. It reads `turnEndReason`, which is stored, so it
  is there after a restart too. It goes when the chat goes on, and never shows
  while a reply runs.

## Checks

- `cuterror_test.go`, `stream_error_order_test.go`, `retryshell_test.go`,
  `stream-termination.test.ts`. The order and the rank were each undone by
  hand: the tests fail without either.
- `TestCtTurnCutError` (the contract with Node) passes unchanged.
- `msg_interrupted_test.go`; `CutReplyTests.swift`; `CutReplyTest.kt` and
  `CutReplyPageTest.kt`, which reads the row off the real page.

## Lessons

- "Keep whichever came first" is only a rule when the two are worth the same.
  Here one was the error and the other a copy of its text.
- A view that hides a row must also answer for the case where that row is all
  there is. Silence reads as "still working".
- A failure that is only broadcast is a failure half the clients never hear
  of. What was stored has to be enough to tell it.
