# 831: A skill named once became the chat's only skill

2026-12-31 · X: @zyh6036 · composer, skills (`desktop-native/internal/app/composer_slash.go`, `ios-native/Alma/Chat`, `android-native/.../chat`, `server-go/internal/turnprep`)

## What happened

A chat was on automatic skills. The user picked one skill from the "/" menu
for one message. From then on the chat had that skill and no other: the
next messages could not reach any of the rest, and nothing on screen said
so.

A second complaint in the same report: typing "/" in the middle of a
Chinese sentence did nothing unless a space came first.

## Cause

"/" and the skill picker wrote to the same place, the chat's `skillIds`.
In the picker that list means "this chat has these skills only", and that is
right. For "/" it is wrong: a chat on automatic skills stores no list, so the
first name added made a list of one.

The menu opened only when "/" started the text or followed a space. A path
(`src/app`) is why. Chinese and Japanese are written without spaces, so the
rule kept the menu shut there for no reason.

## Fix

- A skill named with "/" belongs to the message. The clients send it in the
  message's metadata (`slashSelectedSkills`), and the server adds it to that
  turn (`NamedSkillIDs`), whatever the chat's own selection is. The
  selection isn't touched. Node's turn does the same.
- The system prompt still lists only what the chat has by itself, so naming
  a skill does not break the prompt cache.
- A chat that does have a list now says so in the picker and in the "/"
  menu, with a way back to all skills.
- "/" right after a Chinese, Japanese or Korean character opens the menu,
  and the menu closes as soon as what follows matches no skill.

## Checks

- `TestNamedSkillIDs`, `TestCmpSlash*`, `manualSkills.named.test.ts`,
  `ComposerSlashDismissTests` (iOS), `ComposerSlashDismissTest` (Android).

## Not covered

A chat that was narrowed to one skill by the old "/" keeps its list, since
the list looks the same as one the user ticked. The menu shows it and clears
it in one press.

## Lesson

Two controls that write the same field must mean the same thing by it.
"For this message" and "for this chat" are different answers, and each needs
its own place.
