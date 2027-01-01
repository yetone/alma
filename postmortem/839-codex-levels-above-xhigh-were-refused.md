# 839: Codex's levels above xhigh were refused

2027-01-01 · reported on X by @Gordo_Cheung · lead chats, Herdr agents, effort menus

## What happened

GPT-6.3 Astra has a Persistent level in Codex. Alma did not offer it for a
model that Codex's own catalog doesn't list, and a lead chat that asked for it
got `effort for codex is low, medium, high, xhigh`. Max and Ultra were refused
the same way.

## Cause

Alma has two sources for the levels an agent takes:

- Codex's catalog (`models_cache.json`), read per model. It was right: Astra
  had all seven levels.
- A fixed list per agent, used when the catalog doesn't know the model. For
  Codex it still ended at xhigh.

`alma lead spawn` and `alma lead handoff` only ever read a fixed list, a second
copy of the same one. When Persistent was added to Alma's own chats in
December, neither copy was changed, nor were the desktop's and the phones'
fallback lists or three menus with levels written into them (a unit's model,
a project's default, a quick action).

A test held the wrong answer in place: it used `max` as its example of a level
Codex must refuse.

## Fix

- Codex's fixed list is now low, medium, high, xhigh, max, ultra, persistent in
  the Go server, the Node twins, the desktop app and both phones. The three
  menus have Ultra and Persistent too.
- With the longer list, a lead could start a child on a level its model lacks.
  Codex starts on any level it is given and leaves refusing it to the API, so
  the lead would hear of it late, if at all. Lead now asks the catalog first
  and names the levels: `effort for codex gpt-6.2-astra is low, medium, high,
  xhigh, max, ultra`. A model the catalog doesn't list, or an agent on another
  computer, isn't checked.

## Checks

- The real Codex 0.180 against a stand-in API: max, ultra and persistent each
  start and send a request, on listed and unlisted models.
- Tests: `TestLeadCodexTopEfforts` (spawn and handoff, listed, unlisted and
  lacking models), `TestCodexTopEfforts` (launch arguments), and the Node
  twins' tests.

## Not covered

No request went to OpenAI, so what the API answers to each level is not
checked. The level check in lead is in the Go server only, which is the one
that serves these routes.

## Lesson

A new level has to be searched for by the old list's text, not by the place it
was reported in. And a test for "refuses an unknown level" should use a level
nobody will ever add.
