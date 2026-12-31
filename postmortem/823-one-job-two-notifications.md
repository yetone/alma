# 823: One job, two notifications

2026-12-31 · X: @T_t__biu, GitHub #1442 · personal agent, Go and Node servers, desktop

## What happened

The main conversation gave a job to a background run. When it ended, the
desktop showed two Alma notifications for the one result. One of them led to
the run's own thread, which the user had never opened.

## Cause

A background run ends twice: its turn ends in the hidden thread, then the
personal agent posts a report in the main conversation. The phone's push has
known this for long (`OwnsNotification`: the report owns the ping). The
desktop raises its notifications itself, from the `generation_completed`
event, and that event said nothing about it. So the hidden thread's end was
announced like any reply, and whatever the main conversation or Herdr said
about the same job came on top.

We read this in the code; the reporter's own two pop-ups were not reproduced
on their machine.

The report itself never notified on the desktop. It is a row posted without a
turn (`message_added`), so there is no completion event for it. Silencing the
run alone would have left the user with nothing.

## Fix

- The completion event carries `reportedInMain` when the turn's result comes
  back as a report (`Agent.ReportsTurn`). Only the run's own turns count. A
  message the user writes in that thread, or a resume after the run is over,
  is answered there and still notifies.
- The desktop leaves such an end alone and notifies from the report's row
  instead, once, and opens the main conversation. Progress lines, approvals
  (they have their own notification) and a report the chat hides as a repeat
  stay silent. If the main conversation starts working on the report at once,
  its own end notifies.

## Checks

- `TestBackgroundRunNotifiesOnceFromItsReport` (desktop): the run's end, the
  report, progress, approval, an ordinary row, the main conversation going on.
- `TestG38ReplyNotify`, `TestRunForThreadOpen`, `TestFinishAnswer*` (server).

## Lesson

Two clients that notify from different facts need the same rule in the facts
they get. When one notification is silenced because another one covers it,
check that the other one exists on that client.
