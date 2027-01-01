# 837: A font nobody has froze Alma in Traditional Chinese

2027-01-01 · found by a new test that draws the empty inbox in all eight languages · desktop, macOS

## What happened

The test stopped at Traditional Chinese and never came back, on every Mac it
ran on. It used no CPU while it hung. A small program with the same Core Text
call hung as well, and each try left a system dialog on the screen that
offered to download a font.

The app draws its text through the same call, so on a Mac without that font
it would stand still, behind the dialog, until the dialog is answered. Nobody
has reported it.

## Cause

The font stack for Traditional Chinese names Hiragino Sans CNS. macOS doesn't
install that font, but can download it. MyGo looked each name of a stack up
with `CTFontDescriptorCreateMatchingFontDescriptor`. For a font that can be
downloaded, that call asks the user first and returns only after the answer
(`TDownloadableFontManager::Download` in the stack). It was made on the thread
that lays out the page.

For a name macOS knows nothing about, the call returns at once. That is why
the other names in our stacks that Macs lack never showed the problem.

## Fix

`namedDescAt` first asks a `CTFontCollection` whether the family is installed.
That only looks at the fonts that are here. It found every family the system
lists on two Macs (251 and 180), and leaves out only the hidden ones, whose
names start with a dot, so those skip the question.

`CTFontManagerSetAutoActivationSetting(…, disabled)` and the plural
`CTFontDescriptorCreateMatchingFontDescriptors` don't help: both hang too.

## Checks

- `TestDownloadableFamilyIsNotWaitedFor`: fails after 10 s without the fix.
- `TestInstalledFamiliesAreFound`: every listed family is still found.
- `TestInboxEmptyCongratulates` draws in all eight languages.

## Lesson

A system call that looks like a lookup can ask the user something. Text on
the page's thread may only use calls that answer from what is installed.
