# 873: With the activity recorder on, every message brought unrelated activity along

2027-01-01 · reported by @sun76790508 on X · personal agent, activity recorder (server, Go and Node)

## What happened

With the activity recorder on, a turn may carry up to three past activities
"matched to your message". The reporter was writing about one thing and the
turn carried a variety show watched hours earlier, at a score of about 0.88.
It costs tokens on every turn and can mislead the model.

## Cause

An activity was related when its embedding score was 0.75 or more.
multilingual-e5-small does not work on that scale: it puts any two texts
between about 0.72 and 0.90. Measured with the real model on simulated
screens, 95% of the unrelated pairs passed, and 46 of 46 unrelated messages
("继续", "what is the capital of Australia") brought something along. The
related and the unrelated scores overlap (0.81–0.92 and 0.71–0.90), so a
higher bar alone only trades one mistake for the other (table below). "query:" and
"passage:" prefixes changed nothing (94%).

## Fix

`relevantwords.go` and its twin `activityRelevance.ts`. An activity counts when

- its score is 0.90 or more, or
- its score is at least 0.02 above the middle of this message's own scores,
  and its screen shows a third of the words the message is about (a sixth
  when the score is 0.05 above). Rare words weigh more; grammar words and
  the verbs of every request ("提交", "fix", "test") are left out.

When nothing counts, nothing is added. The agent can still look by itself
with `alma activity`, so a missed match costs a lookup and a wrong one costs
every turn.

| | related messages that found theirs, of 32 | wrong ones beside it | unrelated messages that brought something, of 46 |
| --- | --- | --- | --- |
| before (0.75) | 28 | 68 | 46 |
| a bar of 0.88 | 24 | 12 | 14 |
| a bar of 0.90 | 7 | 0 | 1 |
| now | 26 | 2 | 7 |

15 of the related and 15 of the unrelated messages were written after the
rule's numbers were first chosen; adding the "a sixth" step used them.
5,000 screens take about 55 ms, inside the turn's 350 ms.

## Checks

- `testdata/relevance.json`, read by the Go test (through the database) and
  by the Node test; the Node test also compares the stop words.
- `TestRelevantContext`, `TestG264RelevantInGo` unchanged and green.

## Not covered

The screens were simulated; no real recording was read. Korean words with a
particle do not match the bare word, so Korean mostly relies on the 0.90 bar.

## Lesson

A similarity threshold belongs to a model. Before choosing one, measure what
unrelated pairs score with that model.
