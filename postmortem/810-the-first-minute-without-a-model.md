# 810: The first minute without a model

2026-12-31 · found by installing 0.4.3220 on a clean Windows 11 as a new user
· desktop, first launch and the home screen

## What happened

- The window came up white, then half-drawn, then was cut to the black intro.
- The intro asked for headphones, and then played neither film nor music:
  Windows and Linux have no player for them.
- On the home screen the composer invited "Type something. Anything." and
  took no click, no letter and no Enter until a model was connected. Nothing
  said so.
- A mistyped API key made the setup card vanish for "No models are enabled",
  then showed the provider's raw 401.
- A provider switched on in Settings and left without a key counted as set
  up, so the card that asks for the key did not come back.
- The model picker said "No model found."
- Ollama started while Alma was open was found only after a restart.

## Cause

Each piece was tested with a model already there, or on a Mac. "No model" was
one flag (`noModel`) that switched the composer off, and "set up" meant "a
provider row exists", which is true from the moment a try begins, whether or
not it works. The reveal waits a fixed time for the server, and a first start
on a slow disk takes longer.

## Fix

- The first launch stays covered until the gate knows whether the intro
  plays, or the server fails, or 20 seconds pass (`cvOnbCover`).
- The sound question and the mute toggle show only where there is sound
  (`cvOnbAsksSound`).
- The home composer takes words without a model and keeps them as the draft.
  Send moves the caret to the setup card's key field.
- The setup card stays through its own try, says in words that a key was
  refused, links to where the key is made, and looks for local providers
  again when the window comes back to the front.
- `frQsUsable` decides whether a provider counts: one of the card's own
  without a key does not. Connecting puts the key into that provider, and a
  failed try puts it back as it was.

## Checks

- `onboarding_first_run_test.go`, one test for each point above.
- The same walk on the same Windows with the new build: intro, typing with no
  model, a wrong key, the picker, Ollama started late, the first message.

## Lesson

A control that is off has to say why, or stay on and lead to what is missing.
And the first run needs walking on each system with nothing set up: every one
of these showed within a minute of looking, and none in a test.
