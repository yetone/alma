# 883: A slow agent start was given up on

2027-01-02 · `alma herdr new` and every new agent chat · server, desktop

## What happened

- On a busy computer, `alma herdr new` ended in `claude didn't start
  (timeout)` after 30 seconds. The screen had no error on it and was not back
  at the shell: Claude Code was still on its way up.
- Its tab was closed, so the start that was nearly done was thrown away, and
  the next try began from nothing on the same busy computer.

## Cause

1. **It was not recognised.**
   - `claude` may be a shell script of one's own on the PATH, which prepares
     things and only then runs the real one. Herdr Core then names a shell in
     front of the terminal, just as it does for an idle one, for as long as the
     script runs or stays the parent.
   - Only the process list can tell. The start loop asked for a new list on
     Windows, and for a shell with a command of its own (`sh -c …`), but not
     for this. So it looked at a list from before the start, and found nothing.
2. **30 seconds was too short** for a cold start at that load.
3. **The call around it was shorter than what it held.** `agent.start` may wait
   for a prompt, hand over to a fresh shell and wait again before it types
   anything. The caller gave all of it 40 seconds.
4. **One miss was final.** Nothing tried again, though the next start on a
   computer that has just read the same files is usually quicker.

## Fix

- A shell that runs a script named for an agent (`sh ~/bin/claude`) is a
  wrapper (`wrapperOf`). While one is in front, or anything else that nothing
  names yet, each look of the start loop has a fresh process list. An idle
  shell costs no more than before.
- The agent has 45 seconds, and 30 more if what was typed still runs. The call
  around it has 110, the sum of its parts. Desktop allows 130.
- A start that was only *not seen in time* is tried once more, in a tab of its
  own. The new tab opens before the old one closes, because a workspace without
  tabs closes too. If the agent turned up at the last moment, that one is used.
- Everything else still fails at once: not installed, refused arguments, a
  question for the person. A command that ended and left its error on the
  screen used to be called `timeout` as well; it is `agent_quit` now, so it is
  not tried twice. What people read has not changed.
- The Node server does the same, and the two share the golden cases.

## Checks

- `slowstart_test.go` (Go): a start that takes 60 seconds, a wrapper, the
  call's limit against the sum of its parts, and ten ways the retry can go,
  each with the tabs that are left afterwards.
- `core.test.ts`, `task.test.ts` (Node), `startwait_test.go` (desktop).

## Lessons

- A limit around a call must be counted from the limits inside it, in code,
  not picked beside them.
- "Not seen yet" and "failed" need different codes. With one word for both, a
  retry is either missing or wasted.
- Giving up on something that is still running makes a busy computer busier.
