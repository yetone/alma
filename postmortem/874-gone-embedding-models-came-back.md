# 874: Embedding models a Magpie no longer has came back with every refresh

2027-01-01 · GitHub #1735 · Settings → Providers, Magpie providers (server, Go and Node)

## What happened

A Magpie had embedding models once, then no longer. "Refresh models" listed
them again each time, and nothing in the app could remove them.

## Cause

Magpie names its embedding models only when asked with `?kind=embedding`, so
a refresh asks twice. When the second answer named none, the stored ones were
kept. That was meant for a Magpie that does not say: one that failed, or one
from before `?kind=`, which answers with its chat models. A Magpie that
answers and has none was taken for the same, and the kept models were written
back, ready to be kept again. The tests had the empty list among the cases of
"does not say".

## Fix

`embedders.go` and `magpie-embedders.ts`: an answer without chat models, from
a Magpie that does list chat models when asked plainly, is an answer. If it
names no embedding model, the stored ones go. Models added by hand stay.

The three-hourly refresh in the background still keeps them: right after a start
Magpie's list can be short, and that refresh never adds a gone model back.

## Checks

- `TestFetchDropsEmbeddersMagpieNoLongerHas` fails on the old code;
  `TestFetchKeepsEmbeddersMagpieDoesNotName` keeps its failing and older
  Magpies. The same cases in `magpie-embedders.test.ts`.
- Not tried against a real Magpie without embedding models.

## Lesson

"Nothing" and "no answer" are two results. A fallback belongs to the second.
