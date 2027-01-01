package herdr

import (
	"math/rand/v2"
	"testing"
	"time"

	"github.com/pion/rtcp"
)

// z4LinkRig sends packets over a link of its own: a rate it carries, the
// time it takes, jitter, and a report of what arrived every 50 ms.
type z4LinkRig struct {
	t      *testing.T
	b      *z4BWE
	now    *time.Time
	rnd    *rand.Rand
	rate   int // bit/s, 0 for no limit
	jitter time.Duration
	seq    uint16
	free   time.Time // when the link has sent all it was given
	out    []z4LinkFlight
	low    int // the lowest estimate seen
}

type z4LinkFlight struct {
	seq uint16
	at  time.Time
}

// run sends pictures of size bytes 30 times a second for d, in packets of
// 1200 bytes at 2.5x the estimate, as the pacer does.
func (r *z4LinkRig) run(d time.Duration, size int) {
	const tick = 5 * time.Millisecond
	left := 0
	for i := 0; i < int(d/tick); i++ {
		if i%7 == 0 {
			left += size
		}
		if i%10 == 0 {
			r.report()
		}
		for n := int(2.5 * float64(r.b.GetTargetBitrate()) * tick.Seconds() / 8); left > 0 && n > 0; n -= 1200 {
			left -= 1200
			r.b.pacer.link.note(r.seq, 1200, *r.now)
			r.free = z4Later(r.free, *r.now)
			if r.rate > 0 {
				r.free = r.free.Add(time.Duration(1200 * 8 * float64(time.Second) / float64(r.rate)))
			}
			r.out = append(r.out, z4LinkFlight{r.seq, r.free.Add(20*time.Millisecond + time.Duration(r.rnd.Float64()*float64(r.jitter)))})
			r.seq++
		}
		*r.now = r.now.Add(tick)
	}
}

func z4Later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func (r *z4LinkRig) report() {
	n := 0
	for n < len(r.out) && !r.out[n].at.After(*r.now) {
		n++
	}
	if n == 0 {
		return
	}
	// A viewer's clock of its own: 7 s behind.
	const off = 7 * time.Second
	ref := r.out[0].at.Add(-off).UnixMicro() / 64000
	fb := &rtcp.TransportLayerCC{
		BaseSequenceNumber: r.out[0].seq, PacketStatusCount: uint16(n), ReferenceTime: uint32(ref), //nolint:gosec
		PacketChunks: []rtcp.PacketStatusChunk{&rtcp.RunLengthChunk{PacketStatusSymbol: rtcp.TypeTCCPacketReceivedLargeDelta, RunLength: uint16(n)}}, //nolint:gosec
	}
	at := ref * 64000
	for _, f := range r.out[:n] {
		v := f.at.Add(-off).UnixMicro()
		fb.RecvDeltas = append(fb.RecvDeltas, &rtcp.RecvDelta{Type: rtcp.TypeTCCPacketReceivedLargeDelta, Delta: v - at})
		at = v
	}
	r.out = r.out[n:]
	r.b.pacer.link.feedback(fb)
	r.b.checkLink()
	r.low = min(r.low, r.b.GetTargetBitrate())
}

func newZ4LinkRig(t *testing.T, start int) *z4LinkRig {
	b, now, _ := z4TestBWE(t, start, 100_000, 8_000_000)
	b.linkRate = b.pacer.link.carries
	b.congested = b.pacer.link.full
	return &z4LinkRig{t: t, b: b, now: now, rnd: rand.New(rand.NewPCG(1, 2)), low: start} //nolint:gosec
}

// On a long link with some jitter GCC took late packets for congestion and
// fell to 0.85x of the little a remote screen was sending: 8 Mbit/s became
// 0.2, a picture or two a second, on a link that carried it all.
func TestZ4LinkJitterIsNotCongestion(t *testing.T) {
	r := newZ4LinkRig(t, 8_000_000)
	r.jitter = 30 * time.Millisecond
	r.run(3*time.Second, 6000) // 1.4 Mbit/s
	if r.b.pacer.link.full() {
		t.Fatalf("a queue of %v on a link that only jitters", r.b.pacer.link.queue())
	}
	r.b.pacer.SetTargetBitrate(187_000) // GCC's word
	r.b.gccChanged(187_000)
	r.run(time.Second, 6000)
	if r.low != 8_000_000 {
		t.Fatalf("the estimate fell to %d", r.low)
	}
	// GCC may still raise it.
	r.b.setMax(12_000_000)
	r.b.pacer.SetTargetBitrate(9_000_000)
	r.b.gccChanged(9_000_000)
	if e := r.b.GetTargetBitrate(); e != 9_000_000 {
		t.Fatalf("GCC's 9 Mbit/s: %d", e)
	}
}

// A link that carries less than the estimate: the queue is seen, and the
// estimate goes just under what comes out of it, whatever GCC says.
func TestZ4LinkFull(t *testing.T) {
	r := newZ4LinkRig(t, 8_000_000)
	r.rate, r.jitter = 3_000_000, 5*time.Millisecond
	r.b.pacer.SetTargetBitrate(187_000)
	for i := range 60 { // the encoder follows the estimate
		r.run(50*time.Millisecond, r.b.GetTargetBitrate()/8/40) // two pictures
		if testing.Verbose() && i%6 == 0 {
			t.Logf("%4d ms: estimate %d, queue %v, delivers %d", i*50, r.b.GetTargetBitrate(), r.b.pacer.link.queue(), r.b.pacer.link.rate())
		}
		if i == 12 && r.b.GetTargetBitrate() > 3_000_000 {
			t.Fatalf("still %d after %d ms", r.b.GetTargetBitrate(), i*50)
		}
	}
	if e := r.b.GetTargetBitrate(); e < 1_500_000 || e > 2_900_000 {
		t.Fatalf("estimate %d on a 3 Mbit/s link", e)
	}
	if q := r.b.pacer.link.queue(); q > z4LinkQueue {
		t.Fatalf("a queue of %v still stands", q)
	}
}

// Loss brings it down by half the share that is lost, not at once to what
// little arrives.
func TestZ4LinkLoss(t *testing.T) {
	r := newZ4LinkRig(t, 8_000_000)
	r.b.pacer.SetTargetBitrate(187_000)
	r.b.loss = func() float64 { return 0.2 }
	r.b.congested = func() bool { return true }
	for range 10 { // GCC reports far more often than the estimate steps
		r.b.gccChanged(187_000)
		*r.now = r.now.Add(10 * time.Millisecond)
	}
	if e := r.b.GetTargetBitrate(); e != 7_200_000 {
		t.Fatalf("after 20%% loss: %d", e)
	}
	// A clean link again.
	r.b.loss = func() float64 { return 0.005 }
	r.b.congested = func() bool { return false }
	*r.now = r.now.Add(time.Second)
	r.b.gccChanged(187_000)
	if e := r.b.GetTargetBitrate(); e != 7_200_000 {
		t.Fatalf("clean again: %d", e)
	}
}
