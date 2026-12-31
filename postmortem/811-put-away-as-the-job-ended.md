# 811: Put away as the job ended

2026-12-31 · GitHub #1586 · ACP agents, Go and Node servers

## What happened

An ACP agent started a long command in the background and ended its turn. The
moment the command finished, Alma closed the agent, before it could look at
the result.

## Cause

Alma closes an agent that has been idle for a while (ten minutes unless set
otherwise). An agent with a command still running is spared. But the idle
time was counted from its last prompt, so a command that ran longer than the
limit had used it all up: the first check after the command ended found an
agent idle for far too long.

The tests said so too. They expected the agent to be closed as soon as the
command was gone.

## Fix

- Idle time runs from the last sign of work: a prompt, or a background
  command seen running. After a command ends the agent has the full limit.
- Running commands are looked for from half the limit on, so a command that
  ends shortly before the limit counts as well.
- On the Go server an agent that speaks or uses a tool by itself, between
  prompts, counts as working too.

## Checks

The two old tests now ask for the new rule. New ones cover a command that was
seen before the limit and ended before it, and an agent that speaks by itself.

## Not covered

What an agent writes by itself between two prompts is still not shown in the
chat. The agent now lives long enough to write it.

## Lesson

A test can hold a bug in place. When a report contradicts a test, ask what
the test's expectation means for the person using it.
