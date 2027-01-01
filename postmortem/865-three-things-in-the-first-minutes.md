# 865: Installed before asking, an empty page, and an error card

2027-01-01 · found while walking the first launch as a new user (see 810)
· desktop, all platforms

## What happened

- Clicking the agents tab for the first time, just to see what it is,
  installed Herdr Core at once, and Claude Code too when the computer had no
  coding agent. No question came first, and the card named them only once
  they were being downloaded.
- After Start Now the sidebar appeared and the page beside it stayed empty
  for about 4 seconds.
- The first message brought up a card, "Memory has no embedding model", over
  the first reply. Nothing had failed: memory works by words until such a
  model exists. A new user cannot tell that from the card.

## Cause

- The one-click setup was built to spare people a wall of steps. It took the
  click on the tab for a yes. Another computer's agents already waited for a
  button, because "installing software on a machine the user isn't sitting
  at waits for their click"; the same is true of the one they are sitting at.
- The page's reveal was RevealProvider's slow timing (200 ms steps, 1000 ms
  fades, one after another), written to follow the intro film. The four fades
  add up, and the page is third in the row.
- The notice was written for someone whose embedding model should have been
  there (a custom gateway) and got the same toast as a real failure.

## Fix

- `hdsOnboardCard` lists what is missing, with one button, Install. Nothing
  is requested before it is pressed, here or on another computer.
- The app sends the list it showed (`hdsOnboardAgents`), never nil: with no
  list the server chooses by itself, and "Start herdr" on a computer without
  a coding agent used to bring Claude Code along unannounced. Try again
  installs the same list.
- Start Now uses the timing of every normal launch, 1.4 s in all. The slow
  one is gone.
- Having no embedding model no longer raises a card. Settings → Memory still
  says it under the model picker. A model that fails, and memory extraction
  that fails (549), still raise one.

## Checks

- `hds_onboard_test.go`: no request before the click, for this computer and
  for each state of the setup; the click asks for exactly what the card
  lists; starting herdr brings no agent; Try again keeps the list.
- `TestC3OnboardingHomeShowsSoon`: everything is opaque 1.5 s after the
  intro ends.
- `TestMemoryNoticeNoEmbeddingModel`: no toast, and the line in Settings
  stays.
- All of these fail on the code before this change.
- `TestE2EHdsSetup`: the whole setup in a window against a real server, now
  with the click.

## Lesson

Opening a page is not consent. Anything that downloads or installs names
what it will install and waits for a button, on every computer. And a notice
is for something the user has to know now; a missing extra belongs in the
settings page it is about.
