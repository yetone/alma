# 842: The inbox quoted a compaction as the reply

**Date**: 2027-01-01
**Affected**: the opened card of an Alma chat in the inbox, on every client; `alma thread wait` and leads, which read chats the same way
**Severity**: medium: the reply was there in the chat, and the inbox showed something else in its place

## What the user saw

An inbox card of a personal bot. Under the user's last words, where the bot's
answer belongs, it said "🗜️ Context Compacted, … earlier messages were
summarized". The card's line in the list had the right answer.

## Cause

`GET /api/inbox/item` takes the user's last words and the reply after them from
`leadHost.AlmaMessages`. Two faults there met:

1. It read only `message`, not `metadata`. A compaction's notice is stored as an
   assistant row with a text part, and only `metadata.isCompactionIndicator`
   tells it apart. The same for silent replies ("(no output)"), marked repeats
   and what Alma tells the model in the user's name.
2. It took only the text parts. The model had ended its turn through
   `AttemptCompletion`, so the reply had none: it counted as empty and was
   skipped.

With the real reply skipped and the notice after it kept, the notice was "the
last thing the assistant said". The list was right because its preview is made
by `replyText` (push.go), which knows AttemptCompletion.

`lastReplyOnPath` (run status) knew AttemptCompletion but not the compaction
rows, and the inbox's `adopt` query took the newest assistant row, whatever it
was.

## Fix

- `AlmaMessages` leaves out what the chat itself hides (`hiddenInChat`) and
  reads the AttemptCompletion result. Node's counterpart is
  `lastSaidOnPath` in `electron/threadFanout.ts`.
- `lastReplyOnPath` (Go and Node), `adopt` and `silentReply` (inbox and push)
  skip compaction rows.

The clients draw `says` as it comes, so none of them changed.

## Lessons

- `role = 'assistant'` does not mean "the assistant said this". Whoever looks
  for the last reply has to read `metadata` too.
- A reply is not its text parts. A Gemini-type model writes its answer in
  `AttemptCompletion`; use `FinalReplyText` / `partsText`, not a loop of one's
  own.
- Two places that show the same reply need the same rule: the list was right
  while the card was wrong.

## Tests

`TestInboxDetailHiddenRows`, `TestInboxCompactionIsNoReply`,
`TestG159LeadHostReads`, `TestRunStatusIdle` in `server-go/internal/server`;
"rows that nobody said" in `electron/threadFanout.test.ts`.
