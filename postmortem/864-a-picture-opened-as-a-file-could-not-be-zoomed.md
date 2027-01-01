# 864: A picture opened as a file could not be zoomed

2027-01-01 · reported by yetone with a shot from an iPhone Duo · iOS `Artifacts/PicturePage.swift`, Android `artifacts/PicturePage.kt`

## What happened

A picture an agent sent, or one behind a file link in a chat, opens on its own
page with "Done" at the top. A wide screenshot is a small strip in the middle of
that page, and two fingers on it did nothing. A tap did nothing either.

## Cause

- The page never had a zoom of its own. It fitted the picture and left the rest
  to a tap, which opens the full-screen viewer, and that one zooms.
- Nothing on the page says so: whoever pinches first sees a picture that can't
  be zoomed.
- On iOS the two pages that open in a sheet of their own (`SentFileCard`,
  `FileLinkSheet`) had no viewer that could come up over them. The one they
  found belongs to the page under the sheet, and a page with a sheet up can't
  present another cover. So there the tap was lost too.

## Fix

- Both phones zoom the picture on its page: two fingers, or a double tap. One
  finger moves a zoomed picture; at rest that finger still belongs to the page,
  so a pull down closes the sheet and a swipe goes back.
- A zoomed picture gets sharper pixels, read from the packed file, and lets go
  of them once it is back at rest (459, 496).
- A tap still opens the full-screen viewer. On iOS the two sheets carry their
  own (`.opensPictures()`).

## Checks

- `PreviewZoomUITests` (iOS, phone and Duo opened out): pinch, move, double tap
  there and back, tap to full screen and back, pull down to close; a GIF too.
- `PictureFileTest.aPictureZoomsOnItsPage` and `.aZoomedPictureKeepsItsSheet`
  (Android), the second in a real sheet.

## Lesson

A gesture everybody tries first has to work where the picture is, not one tap
further on. And a view that hands a tap to an environment object needs a test
from every place it is shown: inside a sheet the object was there and could do
nothing.
