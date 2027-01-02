# 838: The first remote picture waited for timers

2027-01-01 · from X (@heyiwei5) · Remote Screen, picture over WebRTC

## What happened

Opening another computer's screen showed the live picture only after 2–4 s,
even on a good network. Until then the viewer had the slow JPEG pictures.

## Cause

Nothing was slow; several timers ran out one after the other.

1. **Which path to take.** The host picks the path. pion holds back a pair
   whose address it learned from the other side's own check
   (peer-reflexive) for 1 s, one from a STUN server for 500 ms. On a local
   network the viewer's check usually beats its candidate, which travels
   through the relay, so even there the host waited the whole second.
2. **The handshake.** DTLS sent a lost message again only after 1 s, and
   spent a round trip on a cookie that proves the sender's address, which
   ICE had just proved.
3. **TURN credentials.** The server asked the relay for them only when the
   video was asked for, waited up to 8 s for the answer, and did it again in
   full each time the relay couldn't be reached. Credentials past 80% of
   their life were thrown away though they still worked.

## Fix

- `rtcSettings` (desktop `internal/herdr/rtc_settings.go`), used by both
  ends: a direct path waits 150 ms, a lost handshake message goes again
  after 300 ms, no cookie. A TURN relay keeps its 2 s on purpose: the path
  picked stays for the whole session, so a direct one gets its chance first.
- The server asks for TURN credentials when the screen opens, starts with
  the ones it has while it renews them, and waits at most 1.5 s for the
  first ones; then the video starts with STUN only. A video that may only
  use the relay still waits for them.

## Checks

Old and new builds in turn on one busy Mac over simulated networks, three
runs each, first picture (middle one):

| network | before | after |
| --- | --- | --- |
| same network (first in each run, so warm-up is in it) | 1861 ms | 961 ms |
| Wi-Fi | 1394 ms | 568 ms |
| 40 ms away | 1493 ms | 648 ms |
| 40 ms away, 2% lost | 1571 ms | 652 ms |
| relay, 180 ms | 2070 ms | 1210 ms |

Tests: `rtc_settings_test.go`, `turn_renew_test.go`, `icewait_test.go`.

Not covered: the time macOS or Windows takes to start capturing the screen,
which comes before all this and isn't in the table, and two real computers
on two real networks.

## Lesson

A library's defaults suit a call that rings for a while. When something is
slow on a fast network, look for the timers before the work.
