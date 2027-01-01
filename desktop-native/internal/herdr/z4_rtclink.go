package herdr

import (
	"sync"
	"time"

	"github.com/pion/rtcp"
)

// z4Link tells a link that is full from one that only jitters.
//
// pion's GCC takes a few late packets for congestion and goes to 0.85x what
// it last saw arrive. For a call that is the link's rate; a remote screen
// sends little most of the time, so there it is next to nothing: a jittery
// long link brought the video from 8 Mbit/s to 0.2, one or two pictures a
// second, on a link that was carrying all of it (X: @heyiwei5). A link that
// is full shows it another way: every packet waits in a queue. So the
// one-way delay of each packet (its arrival on the viewer's clock less its
// send time here; the clocks' offset is in all of them) is held against the
// lowest of the last z4LinkBase. Late packets among prompt ones are jitter;
// when even the promptest of the last z4LinkRecent waited z4LinkQueue, a
// queue stands, and what arrives out of it is the link's rate.
type z4Link struct {
	mu   sync.Mutex
	sent []z4LinkSent // by transport sequence number
	got  []z4LinkGot  // the arrivals of the last z4LinkRecent
	low  []z4LinkLow  // the lowest delay of each second of the last z4LinkBase
	at   int64        // the newest arrival
}

type z4LinkSent struct {
	at   int64 // microseconds, on this computer's clock
	size int32
	seq  uint16
	ok   bool
}

type z4LinkGot struct {
	at, delay int64 // microseconds
	size      int
}

type z4LinkLow struct{ sec, delay int64 }

const (
	z4LinkRing   = 1 << 13
	z4LinkBase   = 30                     // seconds; the clocks drift apart 1-3 ms in that
	z4LinkRecent = 200 * time.Millisecond // Wi-Fi holds packets back for up to 100 ms and then sends them together
	z4LinkQueue  = 40 * time.Millisecond
	z4LinkBeta   = 0.85                   // of the link's rate, so that the queue drains (GCC's beta)
	z4LinkLong   = 200 * time.Millisecond // a queue this long is felt at every key press:
	z4LinkDrain  = 0.6                    // of the link's rate until it is gone
	z4LinkEvery  = 200 * time.Millisecond
)

// note records a packet that goes out now.
func (l *z4Link) note(seq uint16, size int, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.sent == nil {
		l.sent = make([]z4LinkSent, z4LinkRing)
	}
	l.sent[seq%z4LinkRing] = z4LinkSent{at: now.UnixMicro(), size: int32(size), seq: seq, ok: true} //nolint:gosec
}

// feedback takes in what a transport-cc report says arrived.
func (l *z4Link) feedback(fb *rtcp.TransportLayerCC) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.sent == nil {
		return
	}
	for seq, at := range z4TWCCArrivals(fb) {
		s := &l.sent[seq%z4LinkRing]
		if !s.ok || s.seq != seq {
			continue
		}
		s.ok = false
		g := z4LinkGot{at: at, delay: at - s.at, size: int(s.size)}
		l.got = append(l.got, g)
		l.at = max(l.at, at)
		sec := at / 1e6
		if n := len(l.low); n > 0 && l.low[n-1].sec >= sec {
			l.low[n-1].delay = min(l.low[n-1].delay, g.delay)
		} else {
			l.low = append(l.low, z4LinkLow{sec, g.delay})
		}
	}
	keep := l.got[:0]
	for _, g := range l.got {
		if l.at-g.at <= z4LinkRecent.Microseconds() {
			keep = append(keep, g)
		}
	}
	l.got = keep
	for len(l.low) > 1 && l.low[0].sec < l.at/1e6-z4LinkBase {
		l.low = l.low[1:]
	}
}

func (l *z4Link) base() int64 {
	b := l.low[0].delay
	for _, v := range l.low[1:] {
		b = min(b, v.delay)
	}
	return b
}

// queue is how long the promptest packet of the last z4LinkRecent waited.
func (l *z4Link) queue() time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.got) == 0 {
		return 0
	}
	low := l.got[0].delay
	for _, g := range l.got[1:] {
		low = min(low, g.delay)
	}
	return time.Duration(low-l.base()) * time.Microsecond
}

func (l *z4Link) full() bool { return l.queue() >= z4LinkQueue }

// carries is what to send over a full link so that its queue drains, 0 when
// it is not full or too little went through it to say.
func (l *z4Link) carries() int {
	q := l.queue()
	if q < z4LinkQueue {
		return 0
	}
	share := z4LinkBeta
	if q >= z4LinkLong {
		share = z4LinkDrain
	}
	return int(share * float64(l.rate()))
}

// rate is what arrived in the last z4LinkRecent in bit/s: the link's own
// rate when it is full. 0 when too little did to say.
func (l *z4Link) rate() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.got) < z4ProbeMinPackets {
		return 0
	}
	first, bytes := l.got[0], 0
	for _, g := range l.got {
		if g.at < first.at {
			first = g
		}
		bytes += g.size
	}
	span := l.at - first.at
	if span < z4LinkRecent.Microseconds()/2 {
		return 0
	}
	return int(float64((bytes-first.size)*8) / (float64(span) / 1e6))
}
