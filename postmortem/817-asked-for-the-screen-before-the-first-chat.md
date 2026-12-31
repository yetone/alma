# 817: Asked for the screen before the first chat

2026-12-31 · found while walking the first launch as a new user (see 810)
· desktop on macOS, the first launch; the Activity Recorder; Remote Screen

## What happened

- On a Mac, Start Now did not lead to the home. A page came first and asked
  for Accessibility and Screen Recording, before anything had been done that
  needs them.
- The page said "Everything stays on your machine". Two lines below it
  offered the Activity Recorder, which "analyzes it with your chat model".
  With a cloud model, what was read off the screen leaves the machine.
- Settings → Permissions said Screen Recording was for "tools that need to
  see the page or app". Remote Screen and the Activity Recorder use it too,
  and neither was named.

## Cause

The page came over from Electron as it was. "Stays on your machine" was
written about reading the front window for a question; the recorder's switch
was put under it later and nobody read the page as a whole again.

It also hid two gaps. Because the page asked for everything up front, two
features never asked for themselves:

- The Activity Recorder could be switched on without Screen Recording. Its
  page showed "denied" with a button that opened System Settings, where
  macOS lists an app only once it has asked, so the list could be without
  Alma.
- Remote Screen from a phone fell back to slow pictures, and nothing on the
  phone or the Mac said why.

## Fix

- The page is gone. After the intro, and for a returning user, the home
  opens (`cvOnbComplete`, `cvOnboardingGate`).
- Turning the recorder on, in Settings or in the menu bar, asks for Screen
  Recording if it is missing (`activityAskScreen`), and its rows ask from the
  app, not through the server (`activityOpenPerm`). In a browser, and in
  another computer's Settings opened here, that computer's server still
  opens the page: the permission is not this Mac's.
- A phone that opens this Mac's screen without the permission has macOS ask
  for it: the server marks the video session `askScreen`, the app asks once
  a run (`slAskScreenOnce`) and opens no System Settings over the screen.
  The app cannot tell by itself: the in-app browser and the simulators use
  the same bridge without a screen source.
- Settings → Permissions names what Screen Recording is used for.
- Quick Chat, Computer Use, Appshots and Fit to phone screen already asked
  when they were used, and are unchanged.

## Checks

- `c3_onboarding_test.go`: the intro ends at the home with nothing over it,
  and no permission is asked for.
- `settings_activity_perm_test.go`: off by default, asked for on turning on,
  not when granted and not on turning off, the rows, the menu bar, the
  browser, another computer's Settings.
- `TestSlBridgeAsksForTheScreenOnce`, `TestCreateAskScreen`, `TestAskScreen`.
- Not checked: macOS's own request on a Mac that has never seen Alma. No
  such Mac was at hand.

## Lesson

Ask for a permission at the moment it is used, by the feature that uses it. A
page that asks for everything first hides which features cannot ask. And a
sentence about privacy is a claim about all of the page it stands on: when
something is added below it, read it again.
