# 889: A thinking level that eight providers never heard

2027-01-02 · GitHub: #1477 · `alma-server` (Node and Go)

## What happened

The composer offers a thinking level for every model that can think. With
Moonshot, Z.ai, Volcengine, Ollama, Azure, AiHubMix, a Claude subscription or
Cloudflare's gateway the level was shown, kept with the chat, and never sent.
The model thought as much as it liked, also at "Off".

## Why

The options of a request are built by a row of branches, one a provider type.
A type without a branch falls through to "no options", which is also the right
answer for a model that can't think, so nothing logged it and no test knew the
difference. The golden test even held "volcengine, high → `{}`" as correct.

## Fix

- `typedProviderReasoning` (`reasoning-provider-options.ts`,
  `turns/typedreasoning.go`) is the one place that says what these types send,
  for a chat turn, the tool model and the other callers.
- The level is fitted to what the vendor documents. Kimi K3 takes low, high
  and max, GLM-5.2 takes high and max, and both refuse the others, so the
  composer now offers those models only the levels they take.
- Off is said in the vendor's own words (`thinking: disabled`,
  `reasoning_effort: none`, …), and to Kimi K2.6 too.
- Ollama refuses a level for a model that can't think, and some models refuse
  one value. `wrapFetchWithRefusedParams` now wraps these types and sends the
  request again without the field.

## Checks

The golden cases now hold every one of these types with eleven models and
every level, replayed by Go. Against the vendors' documents, not their live
services: we have no keys for all eight.

## Lesson

A control that is shown must reach the wire, or say that it can't. When a
switch over provider types has a default, the default has to be a decision
written down for each type, not what is left.
