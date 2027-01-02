# 878: A key had nowhere to go

2027-01-02 · found while walking the first launch as a new user (see 810,
865) · desktop and browser Web UI, all platforms

## What happened

- Settings → Providers → OpenAI showed a description and one button, Enable
  provider. Someone who came with a key in the clipboard saw no place for it.
- Cloudflare AI Gateway: Account ID and Gateway ID, typed one after the
  other on a provider with no address yet, were never saved. Only pasting the
  whole Gateway URL worked.
- The guide told of a third way, with steps that don't exist ("Add Provider",
  choose a type, Save, models fetched by themselves).

## Cause

- The page was drawn from the provider's record, and a built-in provider has
  none until it is enabled. So making the record became a step for the user.
- Each of the two Cloudflare fields looked for the other id in the saved
  address. With no address there is no other id, so neither field ever had
  both.

## Fix

- A provider that needs a key shows its whole page at once, from a record
  that isn't saved yet (`provUnsaved`). The first edit makes the record and
  switches it on (`provMake`); looking at the page writes nothing.
- The server refuses a second record of the same id, so edits made while the
  first is on its way wait in `provState.making` and follow as one PUT. A
  refused record takes itself off the list, says so, and the typed key stays
  in the field.
- The Cloudflare fields read each other's text.
- Those with nothing to paste keep the button: ACP agents, GitHub Copilot,
  Claude Subscription, Ollama, Magpie.
- The guide's steps are the app's, in both languages.

## Checks

- `settings_providers_key_test.go`: the field is there for six providers, one
  write per paste and the field keeps the keyboard; typing while the record
  is made; a refused record; the switch; who keeps the button; the two
  Cloudflare ids. They fail on the code before this change.

## Lesson

A record missing from the database is the program's matter. Show the page a
person came for and make the record when they first write to it. And two
fields that build one value read each other, not the value they have yet to
build.
