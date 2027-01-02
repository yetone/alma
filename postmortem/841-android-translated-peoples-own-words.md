# 841: Android ran people's own words through the UI translation

2027-01-01 · found while looking at a Chinese shot of the role file picker · android-native, `design/Ios.kt` `T`, `support/L10n.kt`

## What happened

With the phone in Chinese or Korean, some text that people wrote came out half
translated. A role described as "Asks for proof before anything is called done"
read "Asks for proof before anything is called 个完成"; a chat titled "Remove
duplicates" read "移除 duplicates" in the chat list and in its own header. The
same could happen to bot names, room titles, file names and task summaries.

## Cause

`T(text)` is the app's `Text`: it hands every string to `L10n.tr`. That is what
lets the views be written with plain English words, as on iOS. The table does
more than look up whole strings: each key with a slot (`"Remove %@"`,
`"%lld done"`) becomes a pattern, so that an already filled-in "Remove me/team"
is still found. Text that somebody typed matches those patterns just as well,
and a number's slot (`%lld`) took any words, not only a number.

iOS isn't affected. There `Text("literal")` is a key and `Text(aString)` is
drawn as it is; `T` has one kind of argument and lost that difference.

It stayed unseen because it needs an English title in a non-English UI that
happens to begin or end like one of our keys. Every new key with a slot makes a
match likelier: the picker's "Import %@" and "Update %@" would have hit chats
called "Import data from CSV".

## Fix

- `T` and `NavTitle` take `verbatim = true`: drawn as given, never translated.
- It is set where the words are somebody's own: chat titles (list, search,
  header, share sheet, recently deleted), agent names, bots, rooms, routines,
  goals, tasks, channels, role files, skills, swarm text, file names.
- A number's slot in the table matches a number only.
- Where such a value has a word of ours to fall back to ("New chat",
  "Bot Room", "File", "New Routine"), the fallback is translated where it is
  chosen, not where it is drawn.

## Checks

- `L10nTest.peoplesOwnWordsAreNotTranslated` reads the sources: a chat title,
  bot, room, file or channel name drawn through `T` without `verbatim` fails it.
- `BotRoomCreateTest.roleFilesComeFromAGitHubLinkInTheDark` runs the picker in
  Chinese and looks for the role's own sentence.

## Not covered

The source check knows the usual names (`bot.name`, `t.displayTitle` …). A new
view that puts somebody's text in a variable called something else still has to
say `verbatim` itself.

## Lesson

A helper that translates whatever it is given needs a way to say "these are not
our words", and that has to be there from the first view that draws user data.
Look at screens in the other language with real content in them, not only with
our own labels.
