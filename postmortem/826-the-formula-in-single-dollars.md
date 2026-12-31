# 826: The formula in single dollars

2026-12-31 · reported on X by @LockUrLep · desktop, chat

## What happened

A reply full of physics showed its inline formulas as source: `$^{14}C$`,
`$\pi/2$`, `$|1\rangle$`. The same reply on the phone showed them as formulas.

## Cause

Reading `$…$` as math is a setting on the desktop, and it is off: with it on,
"$5 and $10" or `$HOME/$PATH_A` would become a formula. Models write single
dollars all the time, though, and the setting sits under Chat → Advanced,
where nobody who sees raw TeX goes looking. The phones have always read them.

## Fix

With the setting off, the parser now looks at what stands between two single
dollars and reads it as math only when it says so itself: a command
(`\pi`), a superscript, or a subscript on a single letter or a closed group
(`x_1`, `}_2`). Prices, shell variables and names with an underscore say
nothing of the kind and stay text. The setting still reads everything.

While a reply streams, the closing dollar may not be there yet. A plain
subscript doesn't count until it is, or "$x_1 and $y" would flicker into math
and back.

kayzenline's PR #884 goes another way about it: it turns the setting on for
the replies of the models that write single dollars.

## Checks

- `TestDollarTeX` and `TestDollarTeXStreamed` in the parser: formulas, prices,
  shell lines, tables, bold text, and every prefix of a streamed reply.
- `TestMsgSingleDollarTeXShows` draws a chat reply with all of them, in light
  and dark, on macOS and Windows.

## Not covered

A formula that has no command, superscript or subscript (`$x = y$`) still
shows as source unless the setting is on.

## Lesson

"Off, because it can go wrong" also goes wrong, for everyone who doesn't know
the switch. When most cases can be told apart by looking at them, look at them
and leave the switch for the rest.
