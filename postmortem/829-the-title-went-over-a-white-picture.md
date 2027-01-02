# 829: The title went over a white picture

2026-12-31 · user report · iOS, Android, agent chat and chat headers (`ios-native/Alma/Design/TitleCapsule.swift`, `android-native/.../design/TitleCapsule.kt`)

## What happened

In dark mode, a white picture scrolled under the title of an agent chat.
The capsule turned mid grey, its white title went pale, and the small line
under it (state, project, model) could hardly be seen. On the user's
iPhone Duo the glass measured 150 grey, the title 2.5:1 and the small line
1.1:1.

## Cause

The capsule wore untinted Liquid Glass. That glass takes the brightness of
what is behind it, while the words on it have one colour per appearance.
Every earlier check of the header had the page or text behind it, never a
large bright area, and there the glass stays dark.

## Fix, as first shipped (2026-12-31)

- iOS 26.1 and later: a tint on the capsule's glass, `0x35353b` at 0.85 in
  dark and white at 0.2 in light.
- Both phones: the small line and its marks one step stronger than
  secondary text. Android's glass was already tinted.

It read well and was the wrong fix. At 85% hardly anything showed through,
so the capsule was a painted pill beside two circles of real glass. The
user saw it at once: "then this capsule is no longer the standard Liquid
Glass effect".

## Fix (2027-01-02, iOS)

- The tint is gone: the capsule is the system's regular glass, as the
  circles beside it.
- What the glass stands on is dimmed instead (`topVeil`, `Motion.swift`):
  between the rows and the header, the page's own colour at 0.7, from the
  top of the window to just past the header's edge, where it eases out.
  Over the bare page it is the page on the page, so nothing shows at rest.
  The capsule and the circles darken together over a white picture.
- The title wears the system's label colour and the small line the same at
  0.8. The system's `.secondary` is not enough there: 2.7:1 on glass that
  gives the title 5.9:1.
- Not enough by themselves: a pure white title on bare glass over white
  (3.6:1), the system's hard scroll edge (4.1:1). Glass does not turn its
  words dark over a bright picture in dark mode either; it keeps the
  appearance it is in.

| over a white picture, dark | before | tint | now |
| --- | --- | --- | --- |
| iOS title | 2.5:1 | 7.8:1 | 5.5:1 |
| iOS small line | 1.1:1 | 3.6:1 | 4.3:1 |
| Android title | 7.2:1 | 7.2:1 | 7.2:1 |
| Android small line | 2.5:1 | 3.3:1 | 3.3:1 |

## The other systems (2027-01-02, second round)

The fix above was measured on iOS 27 only. On the older ones (seen on
26.3 and 17.5; there was no simulator for 18 or 26.0):

- **iOS 26.1 to 26.x**: the glass there does turn over, dark over a dark
  picture and light over a light one, and the clock with it. The veil came
  in between and took the picture's side away: in light mode over black
  pictures the clock was white on pale grey. Shipped for a few hours in
  TestFlight 202701020511. The veil is now for iOS 27 only.
- **Before iOS 26** the bar is a material that is drawn once the rows it
  follows go under it. It does not find a chat's collection view, so it was
  never drawn: Back and More stood on the bare picture. `topVeil` now asks
  for it always.
- **Before iOS 26, Back in the wrong ink**: with the app's look set apart
  from the phone's, Back was 1.3:1. A navigation stack without a tint of its
  own writes the app's accent into its bar as one fixed colour, resolved in
  the OS's look rather than the window's. `window.tintColor` and the bar's
  appearance proxy change nothing; `.tint(Theme.accent)` at the root does
  (`AccentInBars`).
- **Before iOS 26.1, a header drawn in the page** (chats, agents and the
  inbox over Alma's home) has no bar and no edge effect: rows ran through
  the clock and between the buttons. It stands on the page's own colour now,
  fading out at its foot (`headerFade`), as the composer already did.

## Checks

- `HeaderCapsuleShotsUITests.testCapsuleReadsOverWhitePicturesInDark` and
  `testCapsuleReadsOverBlackPicturesInLight` measure the glass from the
  screen with a run of blank pictures under it: at least 4.5:1 for the
  title, 3:1 for the small line, both inks read from the pixels. They also
  hold the capsule's glass to the back button's, which a tint fails.
- The same two tests measure Back and More (3:1) and run with the phone in
  the other look than the app's. Run them on iOS 17, 26 and 27: each fails
  in its own way.
- `OldSystemUITests.testNoWordsRunThroughTheClock`: the strip between the
  clock and an in-page header stays the page's while rows pass (4.6:1 before,
  under 1.6:1 now).
- `testChatHeaderLongTitleClearsSubagents` had failed for a long time by its
  own doing: it found the Subagents circle twice and compared it with itself.
- `ALMA_DEV_HERDR_PAPER=white|black` gives both phones' dev herdr page those
  pictures.

## Lesson

- Words on glass need their contrast measured over the brightest and the
  darkest thing that can scroll under them, not over the page.
- To keep words on glass readable, dim what the glass stands on. Leave the
  glass alone: a tint strong enough to hold its brightness stops it being
  glass, and next to untinted buttons it shows.
- Glass is a different thing on each system. What mends iOS 27 can break
  iOS 26: measure the clock too, on every major version there is a
  simulator for, before shipping.
- A contrast number can pass while the look is lost. Compare the control
  with the system ones beside it, over the same picture.
