# 827: The "full output" file was the clipped one

2026-12-31 · issue #1629, by 码妞 (`IceCodeNew`), who read both turn runtimes
against Hugging Face's Oppi analysis and sent a draft (#1636) · every chat
that runs tools, in Node and in Go

## What happened

What a tool told the model was less than it seemed, or not what it said:

- A command that printed more than 30,000 characters was clipped in its
  middle by the tool. The cleaner after it saved what it cut to a file, told
  the model "Full output saved to …", and saved the clipped text. The middle
  of the log was nowhere.
- Command output was cut to its tail. The first error, which is mostly the
  cause of the others, was the part left out. A progress bar's redraws became
  lines of their own, and one download could fill the whole line limit.
- An Edit whose `old_string` was not in the file came back as a normal
  result with `replacements: 0`. One that worked showed 400 characters of the
  file, not what had changed.
- Images returned by parallel calls reached the model as a row of pictures
  with nothing to say which file each was.
- A command stopped at its time limit did not say so, or what the limit was.
- `ChromeRelayScreenshot` sent its picture to models that cannot see.
- `timeoutSeconds`, as other harnesses call it, was dropped without a word.
- "Authoritative local date" in the prompt could be read as overruling a date
  written in the task.

Following the archive further showed that it had never been masked. The model
got `[redacted …]` for a token while the file beside it held the token, with
the ordinary permissions of any file (0644 in a 0755 directory). And `Authorization:
Bearer <token>` was masked only when another pattern had already made the text
suspect: the check that decides whether to look had no bearer rule.

## Cause

Two limits written at different times. The clip in the tool bounds what a
command can do to memory and to a turn; the cleaner bounds what the model
reads and keeps the rest. The cleaner believed it saw the original. Both were
tested, each with its own input, and no test sent one command through both.

The mask had the same shape: "is there a secret" and "mask the secrets" were
two lists, and one had grown a rule the other did not have.

## Fix

- The tool keeps what a stream was clipped from beside the result (at most
  4,000,000 characters), never in it: `keepFullOutput`/`fullOutputOf` in Node,
  `fullOutputs` in Go. The cleaner cuts and saves that. If even that copy lacks
  a part, the marker says how much instead of "Full output". A Go turn that
  hands a result to Node to be cleaned sends it along (`Full`).
- Command output is cut in its middle, a third from the start and two thirds
  from the end, with one marker. More than three redraws of one line show the
  last one and a count; the file keeps them all.
- An Edit that finds nothing, or changes nothing, is an error that quotes the
  closest lines. One that works returns a line-numbered diff (`editDiff.ts`,
  `edit_diff.go`).
- Each picture is preceded by `Image 2 of 3, from Read (path/b.png):`.
- The time limit is named, the screenshot is behind the vision check, the
  aliases are read (and held to the same ten minutes), and the prompt says
  dates in the task stand.
- Archives are masked as the result is, in a file only this user can read,
  in a directory that is closed on the next write. Only the first 50 masks of a
  file name a reference: the store of references is shared by every chat.
- `containsSecret` knows the bearer rule, also in JSON (`"Authorization":
  "Bearer …"`), and leaves `Bearer $API_KEY` in docs alone.
- A known token in a bearer header was masked twice, and the reference the
  model was given stood for the first mask, not for the token. What is masked
  is now left as it is (found in review of #1636).
- Colours are taken out before an archive is masked. `jq -C` puts one between
  a key and its value, and the patterns did not see the pair. The cleaner's own
  files had none; a `run_script` stream over 256,000 characters and a result cut
  for storage came with theirs (#1636).

Documents, pages and lists keep their 65/35 cut: their start says what they
are. That is not what #1636 does, and was chosen.

## Checks

- `stream_compact_fixture.json` and `edit_diff_fixture.json` are written by
  Node and replayed by Go, files on disk included, so the two cannot drift.
- `overflowStore.test.ts`, `TestArchiveIsClosedAndMasked`: what is on disk,
  and who may read it.
- `TestNativeBashSendsAllOfTheOutputToNode`, `go-turn-bridge.test.ts`: the
  whole output survives the way from Go to Node.
- `TestCredentialLiteralsMatchPatterns`: the quick check that skips a pattern
  cannot skip a credential.
- Not done: files written before this version stay as they were until they are
  pruned.

## Lesson

A message that promises "full" has to be tested against the thing it promises,
from the first byte, through every stage that touches it. And when one list
decides whether another list is used, they are one list.
