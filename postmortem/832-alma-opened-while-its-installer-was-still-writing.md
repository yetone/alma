# 832: Alma opened while its installer was still writing

2026-12-31 · from X (@hydracide) · Windows updates, starting the server

## What happened

An update from 0.4.3204 to 0.4.3221 on Windows restarted Alma several times
in a row. The backend was started three times in 78 seconds, and native.log
said alma-server.exe could not be started because another process was using
it.

## Cause

Read from the code; the reporter's own logs were not at hand.

After Alma quits, a PowerShell helper runs the installer silently. That takes
from ten seconds to a minute, and nothing on screen says so. Three things
went wrong for an Alma opened by hand in that time:

1. Nothing stopped it. It came up from a folder whose files were being
   replaced.
2. Starting alma-server.exe while the installer writes it fails with a
   sharing violation. The first start had no second try, so the window said
   the server didn't start. An antivirus reading the new file has the same
   effect right after an install.
3. When the installer meets a file in use it ends Alma and tries again, and
   the helper opens Alma at the end. Seen from outside: Alma goes away and
   comes back, more than once.

If the update was installed on quit, the helper also ended an Alma that was
opened again at once, and did not bring it back.

## Fix

- The helper leaves an "installing" marker with its process id and the
  install folder. An Alma that finds a live one asks the helper to open it
  afterwards and goes (`nupdate/in1_installing.go`).
- Before the helper opens Alma it waits, up to 15 seconds a file, until
  Alma's and the server's programs can be read.
- The first start of the server waits up to 30 seconds for a program that is
  in use, then reports the system's reason (`sidecar/bz1_busy.go`).

## Checks

`TestIn1JoinInstall`, `TestIn1HelperOpensAfterInstall` (the real helper on
Windows, with an Alma opened in the middle), `TestBz1StartWaitsForABusyProgram`
and `TestBz1StartGivesUp`.

## Not covered

- The version that is installed now still runs its old helper once: the
  marker is there from the update after this one.
- Installs that swap an unpacked folder (`swap.ps1`) are unchanged.

## Lesson

A silent installer needs an answer to "what if the app is opened now". And a
file in use is a reason to wait, not a reason to give up.
