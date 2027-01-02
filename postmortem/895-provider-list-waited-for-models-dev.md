# 895: Reading the providers waited 10 seconds wherever models.dev is out of reach

2027-01-02 · found while looking into a report by @AXmake110 on X · server (Go and Node)

## What happened

A program that reads Alma's provider list over its local API, with a limit of
1.5 seconds, said Alma was not running while it was. The list can take 10
seconds: on a computer that cannot reach models.dev and has never stored its
catalog, `GET /api/providers` answered after 10.0 seconds, twice in a row, and
again after every restart. With the catalog in reach it takes 1 ms.

## Cause

The list fills in what each model can do from the models.dev catalog. With no
catalog stored, a caller waits for the first download, up to 10 seconds, so
that a turn does not go out with guessed limits. Two things were wrong with
that wait:

- It counted from the call, not from the start of the download. A stalled
  download lasts 30 seconds, and each call in that time waited its own 10.
- It applied to a list as it does to a turn, and to every later attempt as to
  the first. After a failure the next attempt comes 5 minutes later, and the
  waiting started over.

## Fix

- The wait ends 10 seconds after the download began, for everyone who waits.
- The provider list gives the download 0.8 seconds, then answers with what is
  known. The catalog is used from the next read on, once it is there.
- After a failed download nobody waits longer than 0.8 seconds for the next.

The same in `server-go/internal/modelcaps` and `electron/model-capabilities.ts`.

## Checks

- `TestStalledRefreshHoldsNobody`, `TestListWithModelsDevOutOfReach` (fails
  with 10.0 seconds on the old call) and "lists without waiting for a
  models.dev that never answers" for the Node side.
- A real server with no way out to the network: the first list 0.58 seconds
  instead of 10.0, the ones after it 1 ms, the same after a restart; the
  model list and saving a provider 1 ms.

## Not covered

- It is not known that the reporter's network is of this kind.
- The first turn on such a computer can still wait up to 10 seconds, once.

## Lesson

A limit on waiting for shared work counts from when the work began. Counted
from each call, it bounds one caller and nobody else. And a route that only
lists what is stored should not wait for the network at all, or barely.
