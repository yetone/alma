# 863: One number, three postmortems

2027-01-01 · from an article by @PIRLO_JIANG on X, who counted the files in `postmortem/` · docs, CI

## What happened

CLAUDE.md asks everyone, agents included, to read the postmortems of an area
before changing it, and code comments name them by number alone:
`postmortem/011`, `PM-504`. 18 of those numbers belonged to more than one
report. 011 belonged to three: the thread state that wiped messages, the tool
catalog that leaked into every request, and an old report on themes.

Whoever looks up `postmortem/011*` and stops at the first file reads about the
tool catalog, while CLAUDE.md means the thread ledger, the most repeated bug
this project has had.

## Cause

- A number was "the highest one here, plus one", and *here* was a checkout.
  Two sessions that wrote reports within minutes of each other took the same
  number: 411, 501, 504, 522, 543, 634, 650.
- The release job writes reports too. It picks its number from the checkout it
  starts with, then waits minutes for the model, and its pull request merges
  itself. Nine of the 18 have one of its reports on at least one side.
- Nothing looked. File names differ, so git sees no conflict.

## Fix

- Each number keeps one report, the one the code and the other reports mean by
  it. The other 19 are now 844–862, and every reference that meant one of them
  says the new number (the tool catalog guard is PM-844).
- `scripts/postmortem-generate.ts` reads the numbers on `origin/main` again
  after a report is written, and moves to a free one if its own has gone.
- `shared/postmortemNumbers.test.ts` runs in CI with the unit tests: a number
  used twice, a report that states a different number from its file's, or a link
  to a report that isn't there fails it. It found three more on its first run:
  272 called itself 271, and 269 and 557 linked to files that never existed.

## Not covered

- Commit messages from before today keep the old numbers.
- Two people can still push the same number seconds apart. The next CI run on
  `main` says so, and the later one is renamed.
- 94, 99 and 101 have no report. They stay empty; a gap misleads nobody.

## Lesson

A number that others cite is an identifier, and an identifier needs something
that checks it is unique. "Look before you push" was the rule here for months,
and it failed 18 times without anyone noticing.
