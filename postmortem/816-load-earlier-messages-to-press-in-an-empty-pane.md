# 816 — "Load earlier messages", to press, in a pane that was mostly empty

**Date:** 2026-12-31 · **Area:** desktop Herdr chat, archived chat preview · **Severity:** P2

## What was seen

Earlier messages load by themselves on scrolling to the top. In one agent
chat "Load earlier messages" sat over three folded lines ("Ran 20 commands,
read 34 files", …), the rest of the pane empty, and each page had to be
asked for with a click.

## Why

- The server sends 60 items a page, and a turn's steps fold into one line.
  In a long turn a whole page is one line, so everything fits the pane.
- The page before was asked for on
  `!ps.following && sc.Y < 200 && sc.MaxY > 0`. With everything in view
  `MaxY` is 0 and the chat counts as following its end, so neither held.
  There was nothing to scroll, so no way to make them hold either.
- That guard came with 8640bf65a0, whose pages snapped back to the end one
  frame after they came. What cured that was `olderKeep` and
  `hdcWinSafeEvict`; the guard only left this case to the click, and a test
  (`NoAutoLoadWhileFollowingShortChat`) held it in place.
- The archived chat preview had the same guard. Both phones and Alma's own
  chat already looked at whether the list can scroll at all.

## Fix

- `hdcOlderNear` (hdc_layout.go): a page is wanted when the top is within
  200 px of what is on screen, following the end or not. A chat that fits is
  always that near its top, so pages come one after another until there are
  200 px to scroll up, or until the first message. It judges by a layout of
  the present top: never in the frame that changed it, nor while the end of a
  long chat fills in (`hdcWarm`).
- `hdcOlderRow`: the row turns while a page is on its way. The words, to
  press, are there only after a page didn't come.
- `hdcOlderFailed`: such a chat asks with nobody there, so a page that keeps
  not coming is asked for after 3 s, 6 s, … up to a minute. The preview's
  failure path had set no wait at all; loading by itself it would have asked
  again at once, for ever.
- The page stays 60 items: 240 in one frame froze the app before.

## Tests

`hdc_load_earlier_test.go`: a pane of folded steps fills itself and then
stops asking; it stays filled, at its end, while 600 more steps come in; a
tall chat asks for nothing at its end; the waits after failures.
`e2e_hdc_earlier_fill_test.go` is the reported window: on the code before it
stops at `MaxY=0` with no page asked for.

## Lessons

- "Load on reaching the top" needs an answer for a list that cannot scroll.
  Ask "is the top near?", not "did the reader scroll?".
- When a second fix cures a fault, take the first guard out again, or write
  down which case it leaves behind.
- What starts to happen by itself needs a wait after a failure on every path.
