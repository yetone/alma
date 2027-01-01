# 840: The "new" menu wore the title band's colours

2027-01-01 · desktop, retro themes (QQ 2006 worst)

## What happened

Under the QQ 2006 theme the pencil's menu showed white words and icons on a
near-white menu: nobody could read it. In the sidebar the selected row, a
solid blue, kept the refresh icon and the time in dim dark blue.

## Cause

Both are one mistake: a palette made for one ground went on to things that
stand on another.

1. `sbChrome` turns its palette into the title band's (white on blue) for
   the buttons on the band, and handed that same palette to the menu those
   buttons open. The menu has its own paper.
2. `w3SideRow` gave a selected row a new colour for its title only. The
   time, the icons and the second line went on with the palette for a row
   that isn't selected.

Every retro theme with a dark band had the first one.

## Fix

- `sbChrome` keeps the palette it was given (`menuP`) and gives the menus
  that one.
- `w3SelPalette(p, fg)`: a selected row's whole content draws with the
  palette of its ground. Used in the chat, project, inbox, snoozed and squad
  rows. What the row opens (the card beside it, Snooze's menu, the permission
  card) gets the page's palette, `pageP`. The first version of this fix handed
  those the row's as well, and made Snooze's menu white on white.

## Checks

`TestRetroNewTabMenuReadable` opens the menu under all five retro themes and
measures the contrast of every word in the picture; `TestQQ2006Agents` does
it for the rows; `TestRetroSelectedRowOpensReadable` does it for what a
selected chat's row opens.

## Lesson

A palette changed for a coloured ground ends with that ground. Anything that
opens over the page (menu, tooltip, card) takes the page's palette. And look
at a theme with its menus open: every shot of this one had them closed.
