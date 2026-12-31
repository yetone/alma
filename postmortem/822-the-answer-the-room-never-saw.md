# 822: The answer the room never saw

2026-12-31 · GitHub #1483 · Bot rooms, Go server

## What happened

A bot in a room did its work and wrote its answer, but nothing showed up in
the room. Its own chat had the whole answer.

## Cause

Some models end a task by calling `AttemptCompletion` and put the answer into
that call's `result`. A chat draws that result as the reply. The room takes
its message from `extractTextParts`, which read the text parts only. With no
text part the bot counted as having nothing to say; with a short opening
sentence, only that sentence was posted.

## Fix

The room reads the last completion's result as well. If the text already
holds it, the text stands alone; if there is no text, or only a "nothing to
say" marker, the result is the message; otherwise it follows the text.

## Checks

`TestExtractTextPartsCountsACompletion`: ten shapes of a reply, among them a
completion alone, one repeated in the text, one after a sentence, and a quiet
one that must stay quiet.

## Lesson

What a reply says is decided in one place (`personal.FinalReplyText`,
`personal.CompletionResult`). Code that passes a reply on should ask there
and not read the text parts itself.
