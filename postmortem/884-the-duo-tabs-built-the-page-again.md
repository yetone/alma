# 884: A folded Duo built the whole page again at every tab

2027-01-02 · reported with a screen recording · iOS, iPhone Duo

## What happened

- On a folded Duo, a tap from the chats to herdr and back made the page jump.
  herdr's list came up in the layout it has as a sidebar, title on the left and
  the rows low, for four frames, and then the whole page moved up.
- The search field came in 18pt too high and slid down, both ways.
- Back on the chats, Alma's face was an empty circle for a few frames.

## Cause

- **One home for three tabs.** `ThreadsView` had a single `DuoHome` and put it
  under whichever tab was picked. SwiftUI can't move a view between parents, so
  every switch threw the split view and its two hosts away and built new ones.
  Phones have kept each tab's page since 393 and 473; the Duo had not.
- **A new page learns where it is too late.** Whether it stands beside the rail
  is measured one turn after it is in a window (`RailProbe`), and so is the
  bottom inset under the search field. The first frames were drawn without
  either, and the correction was animated.
- **A web view comes back empty.** WebKit gives its layers up when the view
  leaves the window. Alma's page said "drawn" from long ago, so her stand-in
  picture stayed hidden while the page had not painted again yet.

## Fix

- Each tab has a home of its own, built on its first visit and kept until the
  Duo is folded, opened or turned (`DuoHomes`). The one that is away is drawn
  once more, out of sight, with its page closed, and then left alone.
- herdr's list is told that it will stand beside the rail before it is measured
  (`railAhead`). The search field starts from the inset as last seen, and
  moves with the keyboard only.
- Alma leaves a snapshot of herself when she goes off screen. It stands in
  until her page has painted two frames in the window again. This helps phones
  too: a tab, or the page under a chat, comes back with her face.

## Checks

- `DuoTabSwitchTests`: every frame of the page a switch brings in has its rows
  and its search field where they stay; each tab gets the same home back; a
  chat left open is closed while its tab is away. On the old code all four
  fail: 10 to 14 frames of every switch out of place, herdr's rows 68pt too low
  and the search field 18pt too high.
- `MascotFirstFrameTests.testComingBackShowsHerAsSheLeft`.
- `scripts/duo-switch-film.sh` films the outer screen (`SCREEN=1`), before and
  after, on an iPhone Duo simulator. Before: four frames in the wrong layout
  and a sliding field. After: one cut, each way, face included.

## Lessons

- Out of a window `UISplitViewController.show(_:)` does nothing until it is back
  in one. The first version closed the left chat that way, and the tab would
  have come back on the chat. Pop the stack itself.
- Anything measured after the first frame needs a good first guess, and the
  correction must not be animated.
- A web view's "I have drawn" is true for one stay in a window only.
