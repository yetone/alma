# 879: A chat on a machine without an Alma could not be archived, and was gone once its tab closed

2027-01-02 · reported on X by @flower55277 · Herdr, computers reached over SSH

## What happened

Someone ran Codex on a Linux server through Herdr. Alma wasn't installed there, only Herdr Core. Chats there had no Archive, and a chat whose tab had been closed was nowhere to be found afterwards, though its session file was still on the server.

## Cause

Since the archive of a chat belongs to the computer the chat runs on, `POST /api/herdr/archive` for a pane elsewhere was always passed on to the Alma over there, with no answer here when there was none (`need: true`). The desktop hid Archive for such a chat, since it could only fail.

Past chats had the same gap from the other side: each Alma reads the sessions on its own disk and the lists are merged, so a computer without an Alma added nothing, and nothing said so.

## Fix

- The archive rule is marked `alone`: when the other computer surely has no Alma, this one keeps the entry, with the computer's name in `machine`. Away or cut off still fails as before, since that computer may have an Alma with its own archive.
- `server-go/internal/herdr/farpast.go` reads the Claude Code and Codex sessions of the folders open on such a computer through its shell, and lists them as past chats.
- Reading, searching and opening again go by `machine`: the transcript is fetched from there, and the session is resumed there.
- The desktop offers Archive for these chats. The phones already did.

## Checks

- `farpast_test.go`: the script runs in a real `sh` on a made-up home folder; only computers without an Alma are read; a session is listed once, and not while a tab holds it.
- `TestFarFallsBack` covers the rule for a computer that is away, cut off, or without an Alma.
- Two real Herdr Cores joined as a mesh, one without an Alma, with a stand-in for the agent: archive, list, read, search, restart and open again, for an archived chat and for one whose tab was closed.

The first run of that last check found what the unit tests had not: reading such a chat failed, because the address built for the other computer (`box/`) is one the parser takes for no computer at all.

## Not covered

Agents other than Claude Code and Codex have no past chats from such a computer, and a subagent's own page of an archived chat there isn't read.

## Lesson

A rule that hands work to "the computer it belongs to" needs an answer for a computer that can't take it. Hiding the button only hides the question.
