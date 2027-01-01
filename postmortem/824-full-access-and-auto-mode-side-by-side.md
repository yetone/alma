# 824: "Full access" and "Auto mode" side by side in one composer

2026-12-31 · reported on X by @LockUrLep · desktop, herdr

## What happened

Under a Herdr chat with Antigravity the composer row carried two permission
words at once: Alma's own "Full access", and right beside it "Auto mode". The
reader had one question, "what may this agent do?", and got two answers that
contradict each other. The row also had another order than the composer of
Alma's own chats, and a shield with a word where Alma's has the shield alone.

## Cause

There are two sources. The pane knows what the agent was started with (ask or
full access). The agent's own session says which mode it is on now: Claude
Code writes it in its transcript, Antigravity in its log. The row drew a chip
for each. When Claude Code's auto mode got its chip, a rule was added that
leaves the second one out, and the rule asked "is this Claude?". Antigravity's
mode came to the same row later, through the same field, and the rule didn't
know it.

## Fix

- One shield says the permission mode, for every agent. A session's own auto
  takes the place of "ask"; with full access the shield stays full access and
  its tooltip adds the session's mode.
- Modes that are not about permission (plan, accept edits) keep their chip.
- The row reads as Alma's own does: attach, goal and schedule, the shield
  without a word, model and effort, what is left of the context, then send.
  The row of a Herdr chat that has not begun has the shield in the same place.

The phones draw one mark from the pane only and didn't have this.

## Checks

- `TestHdsClaudeAutoModeAndDeduplication`: the cases for another agent.
- `TestHdcAgyComposerRow`: the reported row, with full access and a session on
  auto; one shield, no "Auto mode", and the order from left to right.

## Lesson

A rule about what the reader sees must not be tied to the one agent that
first made it necessary. The field is shared, so the next agent that fills it
walks into the same row.
