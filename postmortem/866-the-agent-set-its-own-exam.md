# 866: The agent set its own exam

2027-01-01 · from a question by @ecmoment on X · Board Autopilot (`server-go/internal/autopilot`)

## What happened

Autopilot ends a card when its command passes, and Alma runs the command
itself so that nobody has to believe the agent. @ecmoment asked what keeps an
AI that works out its own acceptance check from setting itself an easy one.

Nothing did. On a card without a target metric, a command that was green
before the agent came (the usual `go test ./...`) was green after any edit at
all. One changed line in a readme ended the run as "Verification passed" and
moved the card to Review. So did a red test that the agent had replaced with
one that always passes, or deleted.

No user reported a card that was finished this way; it was found by reading
the code after the question, and then reproduced with a test.

## Cause

- With a metric, the command runs on the untouched code first and every round
  is compared with that. Without one, that step was skipped and exit 0 was the
  whole answer. "Passes" was taken for "shows that the task is done".
- AI Auto does try its command once before the run and knows that it already
  passes. The result was returned and never read.
- The safety nets were all optional: frozen paths are empty by default,
  independent review is off by default. The reviewer also never saw the card's
  description, only its title, and a review that failed to answer counted as
  no objection.

## Fix

- `proof.go`: after a pass, Alma puts everything but the check back to what it
  was before the change (tests, test folders, runner files such as
  `package.json`, and files the command names stay as the agent left them),
  runs the command again, and puts the change back. It has to fail.
- If it passes either way, or can't be run, the command has no say: an
  independent review decides, switched on or not, with the card's description
  and the reason it is being asked. No answer stops the run for the user.
- The agent is told the rule in its first prompt.
- While the change is away the run's file names the commit, so that a restart
  in that moment puts it back.

## Checks

`proof_test.go`: unrelated edit, test that tests nothing new, test only,
weakened test, weakened script, deleted test, a real new test, a test that was
red, review that accepts, review that doesn't answer, a close in the middle.
With the new step switched off, the cases about easy checks fail.

## Not covered

- A flaky command that happens to fail in the second run looks like proof.
- Tests inside source files (Rust's `mod tests`) go away with the code, so
  such a change is reviewed rather than proved.
- On a card with a metric, a review that was switched on and doesn't answer still
  counts as no objection; the round has beaten the earlier result by then.
- A track that works in the user's own checkout is always reviewed: Alma does
  not take changes out of that folder.

## Lesson

A check is worth what it rejects. Before a green result is allowed to end
anything, it has to have been red without the work.
