# 825: Allow and Deny that let the click through

2026-12-31 · reported on X by @hydracide, on GitHub in #271 · desktop, Windows

## What happened

An agent asked for permission while Alma was in the background. The card came
up in the corner of the screen with Allow and Deny on it, and neither could be
pressed: the click went to whatever was behind the card. One had to go back to
the window and answer there.

## Cause

The card's window is larger than the card, so its clear part has to let clicks
through. The window therefore ignores the mouse until the pointer is on the
card, and a poll compares the pointer with the card's hit box.

The hit box came from `Bounds()`, which gives the rectangle of the frame
before, and nothing on the first frame. While the card springs in, there are
plenty of frames, and the second one fills the box in. With the system's
animations switched off (Windows: "Animation effects") springs come to rest at
once and nothing asks for a second frame. The box stayed empty, the window
went on ignoring the mouse, and for a card that waits for an answer nothing
ever drew again.

The same lag held with animations on: when a card moved because another one
came or went, its box was the one from before the move until something else
drew.

## Fix

- A card that is drawn somewhere else, or at another size, than in the frame
  before asks for one more frame. The box is then the one that is on the
  screen, with or without motion.
- The poll runs on its own goroutine; it now only decides, and the window's
  state is changed on the main thread, after checking that the window still
  shows this card.

Br1efx found the empty first box on their own and wrote it up in PR #934.

## Checks

- `TestQwNtButtonsAnswerWithoutMotion` draws an approval card with reduced
  motion and asks whether the pointer on Allow, on Deny and beside the card is
  "in". It fails without the fix, for a card at the top and one at the bottom.
- The popup and system notification tests pass on Windows and on macOS.

## Not covered

No one pressed the buttons of a real card on a Windows desktop with a mouse
for this fix; the test drives the drawn card and the poll's decision.

## Lesson

`Bounds()` is the past. Whoever turns it into something outside the drawing (a
window's hit test, a native frame) has to ask for the frame that makes it
true, and has to be tested with motion switched off: springs hide a missing
frame.
