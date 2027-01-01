# 834: A jittery link starved the remote screen of bitrate

2027-01-01 · from X (@heyiwei5) · Remote Screen, picture over WebRTC

## What happened

Remote Screen felt slow from a phone and from another computer: the picture
moved in jerks, or stood still for seconds, on links with far more room than
the picture needed.

## Cause

The sender's bitrate followed pion's GCC estimate. GCC takes packets that
arrive a little late for a queue that fills up, and answers by going to
0.85 times the rate that was *received*. A remote screen sends little while
little moves, so that rate is next to nothing: one bout of jitter on a quiet
screen took the estimate from megabits to 100–900 kbit/s. From there it could
only climb slowly, and every further late packet took it down again.

Loss did the same: 2 % of lost packets, which NACK repairs, was enough to
keep the estimate at the bottom.

The lower limit that was meant to stop this (351, 370 and 617 are earlier
rounds on the same picture) counted a link as congested on the same evidence
GCC used, so it gave way at the moment it was needed.

## Fix

`desktop-native/internal/herdr/z4_rtclink.go` measures the link itself: the
one-way delay of every packet against the lowest of the last 30 seconds. A
queue delays every packet, jitter only some, so the link counts as full only
when even the promptest packet of the last 200 ms was 40 ms late.

A lower estimate from GCC is now taken only

- from a full link: to 0.85 of what it really delivers, 0.6 while the queue
  is 200 ms or longer;
- or with real loss (over 10 %, or over 2 % while GCC lowers its estimate
  too): down by half the lost share, at most every 200 ms.

Otherwise the last estimate holds. The start rate is a floor in the same way.

## Checks

Two peers with a simulated link between them, a page scrolling at up to 60
pictures a second, old and new in turns on the same busy Mac. Steady part:

| Link | Old | New |
| --- | --- | --- |
| 20 ms each way, 5 ms jitter, 0.2 % loss | 24–58 fps, down to 100 kbit/s | 51–56 fps, 3.6 Mbit/s or more |
| the same with 2 % loss | 1.1–1.3 fps | 29–41 fps |
| 180 ms round trip | 0.2–0.4 fps | 31–51 fps |
| Wi-Fi | 40–51 fps | 48 fps |
| 6 Mbit/s bottleneck | 57–58 fps | 57–58 fps |

The last row is the one that matters for safety: a link that is really full
is still found, and the picture stays inside it.

`TestZ4LinkJitterIsNotCongestion`, `TestZ4LinkFull`, `TestZ4LinkLoss` and the
older `TestZ4*` tests hold the rules.

## Not covered

- The links were simulated. The reporter's own network was not at hand.
- The first picture takes 2 to 4.5 seconds on every link, before and after.

## Lesson

An estimator made for a stream that always fills its rate says nothing useful
about one that is mostly idle. Before lowering a rate, ask for proof that the
link is full, and measure on links with jitter and loss, not only on a LAN.
