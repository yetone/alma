# 836: What an agent said between two turns was dropped

2027-01-01 · GitHub #1586 (Ayshinko), second half · chats with an ACP agent (Claude Code and others), server

## What happened

An agent started a job in the background and ended its turn. When the job was
done the agent reported the result by itself. The report never showed in the
chat: not live, not after a reload. Only asking "and?" brought it out, and then
the agent often answered "as I said…".

## Cause

`ai/acp` hands an update to the stream of the prompt that is running. With no
prompt running there is no stream, and `Model.dispatch` returned without a
word. The protocol allows an agent to speak at any time, and Claude Code's
adapter does: a finished background task starts a follow-up of its own, which
ends with a `usage_update` that carries a cost.

The first half of the issue, an idle agent being closed while its job ran, was
fixed before (0.4.3231); the words of an agent that was kept alive still went
nowhere.

## Fix

`internal/acpsession/aside.go` collects text that comes between prompts and
adds it to the chat as one message of the agent's (`threadshttp.AgentPost`,
wired through `acphost.Deps.Say`):

- Claude Code marks the end of a follow-up, so its message is posted at once.
  Other agents have no mark: 15 seconds without a word or a tool call.
- A prompt that starts first takes the words along at the head of its reply.
- A busy chat is asked again, a quiet time apart, up to 20 times.
- Left out on purpose: a subagent's text (its parent reports it), the late end
  of a reply that was just stopped (within 2 s), a greeting before the first
  prompt, "No response requested.", and chats nobody watches, whose turn ends
  at the reply by design.

Only the Go server has this. Go runs every ACP turn by default
(`ALMA_GO_ROUTES=all`); with the routes switched off, Node still drops them.

## Checks

- `aside_test.go`: end mark, next prompt, agent without a mark, late tail,
  greeting, subagent, refused then taken, unwatched chat, secret; three times
  under the race detector.
- `TestAgentPost`: busy and missing chats, the message row, the broadcast.
- A real server with a stand-in agent, before and after: the old one lost the
  report in all three cases, the new one shows it live and after a reload.
- Not checked against the real Claude Code with a real background task.

## Lesson

A notification without a receiver should be logged, not swallowed. "No stream
is open" is a normal state for an agent, not the end of what it has to say.
