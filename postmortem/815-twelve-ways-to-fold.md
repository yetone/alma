# 815: Things that fold, each with a motion of its own

2026-12-31 · reported by the user with a screenshot of the sidebar · desktop

## What happened

In one sidebar, Bots, Rooms, projects and Chats opened and shut in different
ways: some slid, some faded, some jumped, and the arrow turned on a time of
its own. The same held for the Agents list, the steps in a chat, the settings'
Advanced parts and the panels.

## Cause

There was no one thing to fold with. Each place had built its own from what
was at hand: a transition on the height, one on the opacity, rows entering and
leaving one by one, or nothing at all. On top of that:

- A height transition starts when the new height is known, which is a frame
  after the click. The arrow had started by then, and what is under the group
  moved on a third clock.
- Fixed curves start from zero speed. A second click on the way stopped the
  motion and began another.
- The time was the same for 40 and for 4000 px, so a long group flew.
- In the sidebar's lists, rows that left were gone from the list at once. What
  was under them jumped, or slid over the rows still fading.
- A group shut from the header pinned over a scrolled list could leave the
  list too short to stay scrolled. It stood still until its end came into
  sight and came back in two or three frames.

## Fix

- `fold.go` has the one motion: a spring without a bounce, 340 ms to open and
  280 ms to shut. Its speed is kept when it is turned around. The height, the
  opacity, the gap over the body and the arrow all read the same clock.
  `foldBody` is for a body under a header, `foldRows` for rows that come and
  go, `foldTurn` for the arrow.
- A long body moves through the window's height only, so 5 rows and 500 take
  the same time at the same pace.
- `sidebar_fold.go` does it for the sidebar's lists. Rows stay items of the
  list while they fold, each cut to what the edge has uncovered. A list that
  gets too short scrolls back on the same curve (`slide`).
- Reduced motion opens and shuts at once.
- A jump to something inside a fold opens it at once (`foldOpts.still`). With
  the motion, the page scrolled to where the setting was on the way.

## Checks

- `fold_test.go` and `sidebar_fold_test.go` look at every frame: no step back,
  no jump, the same curve in each sidebar view, a turn on the way, a pinned
  header, a list that gets too short.

## Lessons

- Something new that folds uses `foldBody` or `foldRows`, and its arrow
  `foldTurn`. Don't put a `Transition` on a height for it.
- Code that opens a fold and scrolls to what is in it passes `still`.
- Things that move together read one clock. Three animations of the same
  length that start a frame apart are seen as three.
- A row's height isn't known in the frame it first shows. An estimate that puts
  the next row over the edge cuts it for that frame, which is seen as a twitch.
