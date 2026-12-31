# 835: No swarm strip for a chat on another Mac

2026-12-31 · from yetone · desktop, Herdr, a chat on a connected computer

## What happened

A chat running on another Mac was coordinating a swarm of 16. The sidebar
showed the workers under it, but the strip over the composer was missing, and
with it the panel: no board, no members, no way to post or end the swarm. On
the Mac the chat runs on, the strip was there.

## Cause

A swarm is kept in the files of the Alma its chats run on. The desktop asks
its own server for the swarm of a pane. For a pane reached through hc
(`hc:<machine>/t1`) that server looked in its own files, found nothing and
answered `{swarm:null}`, "in no swarm", as a fact.

The sidebar was right because the parent of each pane travels with herdr's
snapshot. A computer paired as a remote was right too, because its chats talk
to that computer's own server.

## Fix

- The panel's four routes (snapshot, post, kill, end) pass a chat or swarm on
  another computer to that computer's Alma, through hc
  (`server-go/internal/herdr/farswarm.go`). Ids are translated on the way
  back, so the desktop and the phones need nothing new.
- A computer that can't be asked is an error, not "in no swarm".
- The desktop asks every 5 seconds, not every minute, while such a chat has no
  swarm: the other Alma's `swarm_changed` doesn't come here.

## Checks

Two Almas in sandbox homes joined by hc, the far one on the released build:
the released viewer answered `{swarm:null}` for all three chats; the new one
gave the swarm, and post, kill and end arrived. The desktop's real UI was
opened on the same chat against both: no strip, then the strip and its panel.
`TestFarSwarm*`, `TestFarRoutes`, `TestG158SwarmElsewhere` and
`TestHdcSwarmNonePoll` hold it.

## Not covered

- A far computer on Windows: hc runs cmd there, and the question is asked in
  sh. The strip stays away, as before.
- Swarms left to Node (`ALMA_NODE_SWARMS=1`).

## Lesson

"I don't have it" is not "there is none". A server asked about something
another computer keeps has to ask there, or say it doesn't know.
