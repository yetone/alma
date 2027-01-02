# 871: The remote screen was silent on the desktop

2027-01-01 · reported by the maintainer · native desktop, Remote Screen
(`desktop-native/internal/herdr`, `internal/app/hdt_*`)

## What happened

"The native desktop seems to have lost the sound of the remote computer."
The phones play what a remote Mac plays. The desktop's Remote Screen showed
the picture and stayed silent, with no mute button to hint at it.

## Cause

Nothing was lost: the native viewer never had sound. The host sends an Opus
track only to a viewer that says `audio: true` in `rtc_start`. The native one
didn't say it, offered no audio codec in its answer and dropped every track
that wasn't video. The Electron viewer before it played its video element
muted, so there was no sound in the list of things to port either, and the gap
went unseen.

## Fix

- `rtc_sound.go` decodes the Opus track (pion/opus, pure Go) and makes up for
  lost packets; `live_sound.go` plays it through the app's mixer.
- The output opens with the first sound and closes after ten silent seconds:
  a Mac that plays nothing still sends silence, and an open output keeps
  speakers awake and takes headphones away from a phone.
- A mute button shows once sound has come, and remembers its state.
- This computer's own windows, which can be watched too, come without sound:
  played here, it would be recorded with them again, an echo of itself.

## Found on the way

- The remote picture was sized from the last frame's layout. New pictures only
  repaint, so after the window had changed size the picture kept the old size
  until something else built the view again. It went unseen while the picture
  lived in a page that is rebuilt all the time; in a window of its own it stood
  wrong for good. `hdtRoom` builds the view again when the room has changed.
- xfwm4 counts the title bar as part of the shape a window asks to keep, which
  left black beside the picture. On Linux only the picture-in-picture, which
  has no title bar, asks for one.

## Checks

- `live_sound_test.go`: packets from a real Mac host through offer and answer to
  the player, loss, mute, silence, own computer; `hdt_remote_out_test.go`:
  `TestHdtRoomFollowsTheWindow` fails without `hdtRoom`.
- A faint tone played on a real host arrived at its level, left and right, with
  no gap.
- The window and the picture-in-picture were walked on macOS, Windows and Linux
  with real windows: reshape, full screen, minimise, back, close.

## Lesson

When a client is rewritten, list what the other clients do, not only what the
old one did. The phones had had the sound all along.

## Not covered

- Windows and Linux hosts send no sound yet.
- The browser Web UI has no video track, so neither sound nor a window.
