# 830: Autopilot's cost limit counted nothing

2026-12-31 · X: @Guyuan100z · Board Autopilot (`server-go/internal/autopilot`, `server-go/internal/legion/cost.go`)

## What happened

An Autopilot run has a cost limit, $20 unless changed. Runs went on past it.
The run's page showed a cost of zero the whole time.

## Cause

The limit was compared with the run's `CostUSD`, and nothing ever wrote that
field. The other limits (attempts, time, failures in a row) worked, so a run
still ended, and the missing one didn't show. The tests set `CostUSD` by
hand and checked that the run stopped.

## Fix

- The watchdog reads what each running agent has spent from the agent's own
  session file, with the sub-agents it started, and adds it to the run
  (`SessionMeter`). It goes on where it last stopped, so a long session is
  not read again from its start.
- At the limit the whole run stops, every track of it, and the user is told
  once. Going on grants the same amount again.
- "No limit" can be chosen on the desktop and on both phones.

Shipped with it (X: @ssunhoseun36923): when other work has landed since a
run began, what the repository holds after the run lands is verified again,
because each branch had only passed alone.

## Checks

- `cost_test.go`, `cost_meter_test.go`, `landcheck_test.go`, `TestBd*`, and
  the package with `-race`.

## Not covered

- An agent on another computer, or one whose session file holds no usage we
  can price, has no known cost. Such a run is held by the other limits only.
- The amounts are API list prices, also for agents on a subscription.

## Lesson

A limit needs a test that starts where the number comes from. A test that
sets the number itself proves only the comparison.
