# 877: Autopilot on Windows turned finished work down

2027-01-01 · @ClanceyPang on X, five runs of a board card on Windows with 0.4.3254 · `server-go/internal/autopilot`

## What happened

A card asked an agent to write a file. The agent wrote it, and Autopilot
rejected the attempt, in several ways one after another:

1. The AI that sets up the check had frozen the file that the task was about.
2. A check command with `"` in it always failed.
3. Without a command, the fallback `true` failed as well.
4. With a command that read the file, Alma wrote that it "passes without the
   change too". It had not run it without the change.

## Cause

1. The prompt asked for frozen paths and never said that the task's own files
   are not among them. Nothing looked at the answer.
2. `exec.Command("cmd", "/C", line)` puts the line in quotes and writes every
   `"` inside as `\"`. That is how C programs read arguments; `cmd` doesn't.
3. `true` is a word of `sh`. `cmd` has none.
4. When only files that belong to the check had changed (a file the command
   names counts as one), `proveChange` answered at once that taking nothing
   away changes nothing.

Looking for more of the same kind showed four others: a check that ran out of
time was waited for until its children ended by themselves (39 s for a limit
of 2 s), `gradlew` was started the Unix way, the judge of a Legion goal read
the diff through `| head`, and a message of `cmd` in another language was
neither readable in the log nor taken for a missing command.

## Fix

- What the model freezes goes through `freezable`: its own list of the task's
  files stays open, and so does a document or data file that a pass/fail
  command reads. Tests and scripts stay frozen, and so does everything that
  the user typed.
- On Windows the line goes to `cmd /S /C "…"` through `SysProcAttr.CmdLine`,
  as it was written.
- `true` is answered without a shell, on every system.
- A change of the check's own files only is taken away too, and the command is
  run. Passing then really is "passes without the change". Failing is a fourth
  answer, `own_files`: no proof (a weakened check would look the same), so the
  reviewer decides, and is told why.
- `taskkill /T` ends the whole tree, `gradlew.bat` is used, git is asked
  without a shell, output is read in the console's code page, and the model is
  told which shell runs its command.

## Checks

The package ran on a Chinese Windows (code page 936) with the old and the new
code side by side: 27 red tests before (the new ones among them), 8 after, all 8 red
before too. Those
are written for `sh` or for file names that Windows doesn't have.
Not covered: a whole run with a real agent on Windows.

## Lesson

- The package's tests were red on Windows, and nobody had looked. A feature that
  starts commands needs its tests run on every system that it ships for.
- A sentence given as a reason ("passes without the change too") has to come
  from something that was done, never from an assumption about it.
