# 828: Fast stopped at the main chat

2026-12-31 · X: @zyh6036 · sub-agents, service tier (`electron/tools/agentExecutor.ts`, `server-go/internal/turns`)

## What happened

A model reached through a gateway or a provider the user set up offered the
Fast tier, and the chat was on Fast. The composer says that sub-agents
follow it. They did not: every sub-agent of that chat ran at the normal
rate. Settings → Agents → "Fast for sub-agents" set to On changed nothing
either.

## Cause

A sub-agent's calls get their `x-alma-service-tier` header in three places,
and each missed it in its own way.

1. Node works out the tier in `resolveSubagentServiceTierHeader`. It looked
   the model's tiers up in the list of a **plugin** provider only. For any
   other provider it returned no header, although the tiers are stored in
   the provider's row (`capabilityOverrides`, else `capabilities`), where the
   main chat reads them.
2. A turn that runs without Node makes the sub-agents' template in Go
   (`goTaskTemplate`). Its `headers` was an empty object written by hand.
3. A profile can pin Fast on or off for itself. The template belongs to the
   turn and doesn't know which profile a run will use, so that pin was
   ignored wherever the template was used.

## Fix

- Node reads the tiers of a provider row too.
- The Go template carries the tier. `TaskTemplateEnv` now brings the pins
  from Settings (`subagentFastMode` and each profile's `fastMode`).
- A run sets its own tier when it starts (`subagentFastHeaders`): the
  profile's pin, else the one in Settings, else the chat's current choice.
  So a switch made during the turn counts for the runs that start after it.
- A model that has no priority tier gets no header, as in the main chat.

## Checks

- `electron/tools/subagentFast.test.ts`: provider rows, overrides, plugin
  providers, both pins, a model without the tier.
- `turns/task_fast_test.go`: the template, and real runs of a turn without
  Node that record the headers their model was asked for.
- `server/g32_taskfast_test.go`: the pins read from the settings row.

## Not covered

No call was made to a real provider's Fast tier. What was checked is the
header that Alma sends, the same one the main chat sends.

## Lesson

"The sub-agent follows the chat" is a promise about every way a sub-agent
can start. When a value travels in a header, test what each way sends, not
only the function that computes it.
