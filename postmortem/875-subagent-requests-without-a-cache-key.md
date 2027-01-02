# 875: subagents paid full price for every step

2027-01-01 · X (@Yuelan_Zhong: Alma's own chat eats far more tokens than Codex), GitHub #1720 · server: subagents, memory

## What happened

Someone who runs both Codex and Alma through the same gateway found that
Alma used many more tokens for the same kind of work. Another report had the
numbers for Claude: one subagent, 44 steps, 3.9 million input tokens, none of
them read from the cache, about $33 in four minutes.

A mock upstream that writes down every request showed where it goes:

| Request | Before |
| --- | --- |
| the chat's own steps | cache key, encrypted reasoning, markers: fine, all but the new text is a repeat of the step before |
| a subagent's steps, Responses API | no `prompt_cache_key`; on a custom provider also no `store: false` and no encrypted reasoning, so the reasoning went back as an `item_reference` the gateway cannot resolve, and was thought again |
| a subagent's steps, Messages API | not one `cache_control`: every step is billed in full |
| after each turn, memory | the chat's own big model at its own default effort |

## Cause

The chat's turn and the subagent's run build their requests in two places.
Cache keys, markers and reasoning replay were each added to the turn. The run was ported from Node's `runSubagent`, which never had them,
and the tests compared the port with Node, so both agreed on the wrong thing.

The after-turn memory calls were left out when the other tool-model calls
learnt to follow "Tool model thinking" (`settings.toolModel.thinking`), though
the setting was meant for them too.

## Fix

- `internal/turns/subagent_cache.go`: a run sends `promptCacheKey` where a turn
  would. The key is the run's own id, so runs side by side don't share one.
- On a custom provider a run with the turn's model takes over the turn's
  `store`, `include` and reasoning replay options.
- Anthropic-style requests get the system markers and the markers on the
  last messages, refreshed on every step like a turn's, also on the final
  report and the budget note.
- Memory extraction, duplicate check and cleanup ask for the effort of
  "Tool model thinking" (Least unless changed), in Go and in Node.

## Checks

- The same mock, before and after: every subagent step now has the key and
  one more encrypted reasoning item than the step before, or 2 to 3 cache
  markers; the memory calls say `reasoning_effort: low`. The chat's own
  requests did not change.
- `subagent_cache_test.go` runs whole subagents and reads the bodies that
  leave; it fails on the old code. The first version of the key passed its
  test and sent nothing in the real server: it looked at the model's Go type,
  and the real model is wrapped. The mock upstream caught that, and the test
  now wraps its model the way the server does.

## Not covered

- Measured on request bodies, not on a real bill.
- A run whose setup Node has to do, on a custom provider with a model Alma
  doesn't know, gets the key but not the replay options.
- Alma's first request is still bigger than Codex's (82k against 47k
  characters): tool descriptions, memory and the turn's context. Later steps
  read it from the cache.

## Lesson

Anything that makes a request cheaper has to be checked on **every** request
the app sends, not only on the chat's. Read the bodies at the upstream: a
unit test on the options can pass while the request leaves without them.
