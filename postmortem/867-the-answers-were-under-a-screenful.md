# 867: The answers were under a screenful of chat

2027-01-01 · reported by yetone with a shot of the desktop inbox · desktop `ibx_page.go`, iOS `LeadAskCard`, Android `LeadAskCard`, and every reader of an agent's screen (`parsePrompt`)

## What happened

An agent had reached its weekly limit and asked what to do. In the inbox its
card opened on a wall of text, the chat that was on the screen above the
question, and the three answers and Send were only there after scrolling the
card to its end.

## Cause

Two things, and either alone would have been harmless.

- Claude Code now opens that panel with a row of `▔`. The readers know a panel
  by the rule over it (`─`, `━`, `═`, `╭`), found none, and took everything up to
  the top of the screen for what the question is about. Five copies of that
  rule exist (TypeScript, server Go, desktop Go, Swift, Kotlin), all the same.
- The card had one scroll for all of it: title, detail, code, question,
  answers, Send. Anything long at the top pushed what the user came for out of
  sight. It also stood right under a short answer, so it was at another height
  on every row.

## Fix

- `▔` and `▁` are rules in all five readers.
- Desktop: the card stands at the foot of the page. What the ask is about
  scrolls by itself and gives way first; the answers scroll only when they
  alone are too many for the card; "Don't answer" and Send never scroll. An
  answer picked with its digit comes into sight.
- Phones: what the ask is about takes a third of the page at most and scrolls
  by itself.

## Checks

- `b88-cases.json` has both panels, so the Go and TypeScript readers are held
  to the same answer; `TestPromptUnderATopEdge`, `testPanelsTopEdge` and
  `screenPanelsTopEdge` hold the other three.
- `TestInboxAnswersStandAtTheFoot`: 0, 1 and 120 lines over the question at
  three window heights, the last answer and Send on show in each.
  `TestInboxManyAnswersLeaveSendInSight`: nine long answers.
- `InboxUITests.testALongAskHasItsAnswersInSight` on a phone, with the
  fixture's `/fx/limit`.

## Lesson

Text read off somebody else's screen has no upper bound, whatever the reader
promises today. Where it stands over something the user has to press, the text
gets the scroll and the buttons don't.
