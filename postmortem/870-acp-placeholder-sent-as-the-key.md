# 870: An agent signed in by itself answered 401, because Alma gave it a made-up key

2027-01-01 · GitHub · ACP providers (CodeBuddy, Cursor, DeepSeek, Command Code)

## What happened

Someone added CodeBuddy as an ACP provider, typed no API key, and had signed in
with CodeBuddy's own `/login`. Every prompt failed with 401 and a note that
`CODEBUDDY_API_KEY` was set, though they had set it nowhere.

## Cause

The desktop app stores the word `acp-provider` as the key of an ACP provider
that has none, because a provider row needs something in that column. Most ACP
agents never read the column. When `AcpAgentKeyEnv` was added for the agents
that do take a pasted key, it only looked for an empty string, so the
placeholder went out as the key. These agents prefer a key from the
environment to their own sign-in.

The one way around it, the provider's own environment variables
(`CODEBUDDY_API_KEY_DISABLED=1`), did not reach subagents: their session was
built without them.

## Fix

- `AcpAgentKeyEnv` / `acpAgentKeyEnv`: the placeholder is no key. Rows already
  stored work again without being touched.
- A subagent's session gets the provider's own environment variables too.

## Checks

`TestNoAcpKeyIsNoKey` and the same check in `acp-launch-codebuddy.test.ts`, for
all five commands.

## Not covered

Not tried with a signed-in CodeBuddy account.

## Lesson

A placeholder stored where a real value goes will be read as a real value by
the next feature. Name it once, next to the code that reads the column, and
treat it as empty there.
