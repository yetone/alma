# 885: The installer needed what the computer did not have

2027-01-02 · GitHub: alma-releases#1159, #1173, #1182, #1183, #1187, #1188 · desktop and `alma-server`

## What happened

"Setup failed" when adding Herdr Core, Claude Code or Codex, on computers
where nothing was wrong with the network. Six reports, four causes:

- **No `curl`.** Alma fetched the official script itself, then the script
  called `curl` and stopped. Ubuntu Desktop comes without it, and the one from
  the snap store can't write into the installer's folder.
- **A Windows `PATH` without `System32`.** Some program had rewritten it, so
  `powershell.exe`, `tar` and `icacls` were not found.
- **Herdr Core started from an administrator's terminal.** Its pipe is shut to
  Alma. We said "failed, try again", which can't help.
- **Claude Code where it is not offered.** The address answers 200 with a page
  about regions in place of the script, and we said the script was broken.

Behind a proxy, every one of them was called a network failure: the log opens
with Alma's own lines ("# proxy …"), and the kind of failure was read from the
whole log.

## Fix

- `installer_curl.go`: with no usable `curl`, Alma's own program stands in for
  it for that run (`<stage>/bin/curl`). It does what the official scripts ask
  of curl, and says no with curl's exit codes to what it doesn't know.
- `winpath`: `System32` and its tools are put back on the `PATH` of our own
  process and of the installers. The user's settings are not touched.
- A failed start that "cannot access its pipe" is its own kind, `admin`, and
  the page says what to run.
- The region page is known by its address or its words (`regionPageRe`).
- `runFailure` reads the last message first, then the installer's own lines,
  never the ones Alma wrote.

## Checks

- `installer_curl_test.go`, `winpath_test.go`, `now_windows_test.go`,
  `coresetup_test.go`, `hds_onboard_test.go`: on Windows, Linux and macOS.
- On Ubuntu with `curl`, `wget` and `python3` taken off the `PATH`, the real
  scripts of Herdr Core and Codex install, and both programs start.

## Still open

- A Linux computer reached over SSH where `systemd-run` fails with no words
  (alma-releases#1154): the fault is in Herdr Core.

## Lesson

"Runs the official installer" means the installer's needs are ours too. A test
machine for developers has all of them, so the check has to take them away.
And a failure's kind must be read from what the other program said, never from
a log with our own words in it.
