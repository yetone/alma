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

## Fix

- iOS 26.1 and later: the glass has a tint, `0x35353b` at 0.85 in dark and
  white at 0.2 in light. Dark is close to how the bare glass reads on the
  page, so at rest the capsule still matches the buttons beside it. More
  white in light would wash the rim out on a white page.
- Before 26.1 there is no tint: the material there is denser, and
  `floatingChrome` swaps it for the tint when it is given one.
- Both phones: the small line and its marks are drawn in the control grey,
  a step stronger than secondary text, and the chevron in secondary.
  Android's glass was already tinted.

| over a white picture, dark | before | after |
| --- | --- | --- |
| iOS title | 2.5:1 | 7.8:1 |
| iOS small line | 1.1:1 | 3.6:1 |
| Android title | 7.2:1 | 7.2:1 |
| Android small line | 2.5:1 | 3.3:1 |

## Checks

- `HeaderCapsuleShotsUITests.testCapsuleReadsOverWhitePicturesInDark` and
  `testCapsuleReadsOverBlackPicturesInLight` measure the glass from the
  screen with a run of blank pictures under it: at least 4.5:1 for the
  title, 3:1 for the small line.
- `ALMA_DEV_HERDR_PAPER=white|black` gives both phones' dev herdr page those
  pictures.

## Lesson

- Words on glass need their contrast measured over the brightest and the
  darkest thing that can scroll under them, not over the page.
- To hold glass at a brightness, tint the glass. A colour filled in on top
  of it is lifted along with the rest: 85% of a dark grey over white still
  came out at 155.
