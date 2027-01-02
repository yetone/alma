package herdr

// Pacing and bandwidth probing for the phone's live-browser video, the parts
// of libwebrtc's send side that pion's GCC lacks. The bridge (a hidden
// Chromium page) starts at Chromium's default 300 kbit/s and gets to the
// link's rate within seconds by probing: it sends a cluster of packets well
// above the estimate, and what arrives sets the estimate (libwebrtc
// ProbeController / ProbeBitrateEstimator), then probes again at twice
// that while probes keep succeeding. pion's delay-based GCC only grows 8%
// a second, so from 300 kbit/s it would take most of a minute.
//
// z4Pacer paces packets at 2.5x the estimate (libwebrtc's pacing factor),
// drains a backlog within z4PaceQueueLimit, and sends a probe
// cluster at the probe rate: the packets of the next key frame, which is
// what a page has to send anyway (libwebrtc fills clusters with media
// first, and pads only past that; padding would need RTX, which the
// phone's answer may not have). z4BWE wraps GCC: the estimate is the larger
// of GCC's and the last probe result, until the link is full or loses a lot
// (z4Link, z4_rtclink.go).
//
// A remote screen mostly sends far less than the link carries (a still
// picture costs next to nothing), and GCC then cannot climb: it backs off
// to 0.85x what it last saw arrive and grows no further than 1.5x that.
// One jittery moment on a long link would so leave the video at its
// minimum for good. So, as libwebrtc's ProbeController does for a screen
// share, a probe goes again while the link is under-used: at 0.85x the
// estimate before a large drop, and every z4ProbeAlrEvery at twice the
// estimate. A still screen sends no key frame for a long while, so these
// (and the probes that follow on from them) ride on the next new picture
// big enough to be a cluster. A refinement pass of a still picture never
// carries one: its passes come one after the other, and a cluster's
// backlog would hold the next one back.

import (
	"encoding/binary"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pion/interceptor"
	"github.com/pion/interceptor/pkg/cc"
	"github.com/pion/interceptor/pkg/gcc"
	"github.com/pion/rtcp"
	"github.com/pion/rtp"
	"github.com/pion/sdp/v3"
)

const (
	z4PaceFactor = 2.5 // libwebrtc kDefaultPaceMultiplier
	// z4PaceQueueLimit is how long a backlog may wait. libwebrtc allows 2 s
	// (kMaxExpectedQueueLength), but that is for a call; a remote screen
	// whose estimate sat low (it starts at 300 kbit/s, and a Wi-Fi blip
	// drops it) had a big change's frame queued for a second or more on a
	// LAN that could carry it at once. A burst on a link that can't take
	// it is lost and GCC backs off; a second of lag is felt at every step.
	z4PaceQueueLimit  = 300 * time.Millisecond
	z4ProbeFirst      = 6           // the initial clusters go at 3x and 6x the start rate
	z4ProbeGrow       = 2.0         // further probes at twice the last result
	z4ProbeFurther    = 0.7         // while a result is this much of what was probed
	z4ProbeMinPackets = 5           // kMinProbePacketsSent
	z4ProbeMinRecv    = 0.8         // kMinReceivedProbesRatio
	z4ProbeMaxSpan    = time.Second // kMaxProbeInterval
	z4ProbeWait       = time.Second // results not in by then are given up
	// Probing again (libwebrtc ProbeController, AlrDetector).
	z4ProbeAlrEvery   = 5 * time.Second // kAlrPeriodicProbingInterval, kMinTimeBetweenAlrProbes
	z4ProbeAlrUsage   = 0.65            // sending under this share of the estimate is app-limited
	z4ProbeDropShare  = 0.66            // kBitrateDropThreshold
	z4ProbeAfterDrop  = 0.85            // kProbeFractionAfterDrop
	z4ProbeDropWithin = 5 * time.Second // kBitrateDropTimeout
	// z4ProbeMinBytes is a picture big enough to make a cluster (about
	// z4ProbeMinPackets packets); a key frame always may.
	z4ProbeMinBytes = z4ProbeMinPackets * 1100
	z4LossHeavy     = 0.1  // libwebrtc's high loss threshold
	z4LossSome      = 0.02 // and its low one, under which a link is clean
)

type z4Paced struct {
	hdr  rtp.Header
	pay  []byte
	attr interceptor.Attributes
	at   time.Time // queued
}

// z4Probe is one cluster: the packets sent at rate, and what came back.
type z4Probe struct {
	rate   int
	open   bool // still taking packets (until a marker)
	sent   map[uint16]z4ProbePkt
	order  []uint16
	got    map[uint16]int64 // arrival, microseconds
	closed time.Time
}

type z4ProbePkt struct {
	at   time.Time
	size int
}

// z4Pacer is a gcc.Pacer.
type z4Pacer struct {
	mu      sync.Mutex
	rate    int // GCC's estimate
	floor   int // the estimate z4BWE holds, whatever GCC's is
	queue   []z4Paced
	qbytes  int
	writers map[uint32]interceptor.RTPWriter
	twccID  uint8
	probe   *z4Probe
	link    z4Link
	next    time.Time
	wake    chan struct{}
	done    chan struct{}
	once    sync.Once
}

func newZ4Pacer(rate int) *z4Pacer {
	p := &z4Pacer{rate: rate, writers: map[uint32]interceptor.RTPWriter{}, wake: make(chan struct{}, 1), done: make(chan struct{})}
	go p.run()
	return p
}

func (p *z4Pacer) AddStream(ssrc uint32, w interceptor.RTPWriter) {
	p.mu.Lock()
	p.writers[ssrc] = w
	p.mu.Unlock()
}

func (p *z4Pacer) SetTargetBitrate(bps int) {
	p.mu.Lock()
	p.rate = bps
	p.mu.Unlock()
}

func (p *z4Pacer) Close() error {
	p.once.Do(func() { close(p.done) })
	return nil
}

func (p *z4Pacer) Write(h *rtp.Header, payload []byte, a interceptor.Attributes) (int, error) {
	q := z4Paced{hdr: h.Clone(), pay: append([]byte(nil), payload...), attr: a, at: time.Now()}
	p.mu.Lock()
	p.queue = append(p.queue, q)
	p.qbytes += len(payload)
	p.mu.Unlock()
	select {
	case p.wake <- struct{}{}:
	default:
	}
	return h.MarshalSize() + len(payload), nil
}

// backlog is how long the packets now queued take to go out.
func (p *z4Pacer) backlog() time.Duration {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.qbytes == 0 {
		return max(time.Until(p.next), 0)
	}
	now := time.Now()
	return max(p.next.Sub(now), 0) + time.Duration(float64(p.qbytes*8)/p.drainRate(now)*float64(time.Second))
}

// drainRate is the pacing rate, or faster when that would keep the newest
// queued packet past the queue limit (mu held; the packet being sent is
// already off the queue and in qbytes no more).
func (p *z4Pacer) drainRate(now time.Time) float64 {
	rate := z4PaceFactor * float64(max(p.rate, p.floor, 1))
	if n := len(p.queue); n > 0 && p.qbytes > 0 {
		left := max(p.queue[n-1].at.Add(z4PaceQueueLimit).Sub(now), 10*time.Millisecond)
		rate = max(rate, float64(p.qbytes*8)/left.Seconds())
	}
	return rate
}

// arm makes the packets up to the next marker a probe cluster at rate;
// false while one is still out.
func (p *z4Pacer) arm(rate int) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.probe != nil {
		return false
	}
	p.probe = &z4Probe{rate: rate, open: true, sent: map[uint16]z4ProbePkt{}, got: map[uint16]int64{}}
	return true
}

// busy: a probe cluster is still out.
func (p *z4Pacer) busy() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.probe != nil
}

// effective is the estimate the encoder and the pacer go by.
func (p *z4Pacer) effective() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return max(p.rate, p.floor)
}

// gcc is GCC's own estimate.
func (p *z4Pacer) gcc() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.rate
}

func (p *z4Pacer) run() {
	t := time.NewTimer(time.Hour)
	defer t.Stop()
	for {
		p.mu.Lock()
		if len(p.queue) == 0 {
			p.mu.Unlock()
			select {
			case <-p.done:
				return
			case <-p.wake:
			}
			continue
		}
		now := time.Now()
		if wait := p.next.Sub(now); wait > 0 {
			p.mu.Unlock()
			t.Reset(wait)
			select {
			case <-p.done:
				return
			case <-t.C:
			}
			continue
		}
		q := p.queue[0]
		p.queue[0] = z4Paced{}
		p.queue = p.queue[1:]
		p.qbytes -= len(q.pay)
		// A backlog goes out within the queue time limit.
		rate := p.drainRate(now)
		var seq uint16
		var hasSeq bool
		if b := q.hdr.GetExtension(p.twccID); p.twccID != 0 && len(b) >= 2 {
			seq, hasSeq = binary.BigEndian.Uint16(b), true
		}
		inProbe := false
		if pr := p.probe; pr != nil && pr.open {
			rate, inProbe = max(rate, float64(pr.rate)), hasSeq
			if q.hdr.Marker {
				pr.open, pr.closed = false, now
			}
		}
		w := p.writers[q.hdr.SSRC]
		pr := p.probe
		p.mu.Unlock()
		size := q.hdr.MarshalSize() + len(q.pay)
		if hasSeq {
			p.link.note(seq, size, time.Now())
		}
		if w != nil {
			_, _ = w.Write(&q.hdr, q.pay, q.attr)
		}
		at := time.Now()
		p.mu.Lock()
		if inProbe && pr == p.probe {
			if _, dup := pr.sent[seq]; !dup {
				pr.sent[seq] = z4ProbePkt{at: at, size: size}
				pr.order = append(pr.order, seq)
			}
		}
		if p.next.Before(now) {
			p.next = now
		}
		p.next = p.next.Add(time.Duration(float64(size*8) / rate * float64(time.Second)))
		p.mu.Unlock()
	}
}

// feedback takes a transport-cc report; it returns a probe result (bit/s)
// once the cluster's packets are accounted for, else 0; -1 when the cluster
// was too small to say anything (a flat picture's key frame), so the probe
// is still to do.
func (p *z4Pacer) feedback(fb *rtcp.TransportLayerCC) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	pr := p.probe
	if pr == nil {
		return 0
	}
	for seq, at := range z4TWCCArrivals(fb) {
		if _, ok := pr.sent[seq]; ok {
			pr.got[seq] = at
		}
	}
	if pr.open {
		return 0
	}
	if len(pr.got) < len(pr.sent) && time.Since(pr.closed) < z4ProbeWait {
		return 0
	}
	p.probe = nil
	if len(pr.order) < z4ProbeMinPackets {
		return -1
	}
	return z4ProbeResult(pr)
}

// z4ProbeResult is libwebrtc's ProbeBitrateEstimator for one cluster: the
// lower of the send and receive rates (a receive rate well under the send
// rate is the link's), 0 if the cluster says nothing.
func z4ProbeResult(pr *z4Probe) int {
	n := len(pr.order)
	if n < z4ProbeMinPackets || float64(len(pr.got)) < z4ProbeMinRecv*float64(n) {
		return 0
	}
	first, last := pr.sent[pr.order[0]], pr.sent[pr.order[n-1]]
	sendSpan := last.at.Sub(first.at)
	sendBytes := 0
	for _, s := range pr.order[:n-1] {
		sendBytes += pr.sent[s].size
	}
	var lo, hi int64
	var loSize int
	recvBytes := 0
	k := 0
	for s, at := range pr.got {
		recvBytes += pr.sent[s].size
		if k == 0 || at < lo {
			lo, loSize = at, pr.sent[s].size
		}
		if k == 0 || at > hi {
			hi = at
		}
		k++
	}
	recvSpan := time.Duration(hi-lo) * time.Microsecond
	if sendSpan <= 0 || sendSpan > z4ProbeMaxSpan || recvSpan <= 0 || recvSpan > z4ProbeMaxSpan {
		return 0
	}
	sendRate := float64(sendBytes*8) / sendSpan.Seconds()
	recvRate := float64((recvBytes-loSize)*8) / recvSpan.Seconds()
	if recvRate > 2*sendRate { // kMaxValidRatio
		return 0
	}
	res := min(sendRate, recvRate)
	if recvRate < 0.9*sendRate { // kMinRatioForUnsaturatedLink
		res = 0.95 * recvRate // kTargetUtilizationFraction
	}
	return int(res)
}

// z4TWCCArrivals maps each received transport sequence number in fb to its
// arrival time (microseconds, on the receiver's clock).
func z4TWCCArrivals(fb *rtcp.TransportLayerCC) map[uint16]int64 {
	out := map[uint16]int64{}
	at := int64(fb.ReferenceTime) * 64000
	seq := fb.BaseSequenceNumber
	left := int(fb.PacketStatusCount)
	d := 0
	take := func(sym uint16) {
		if left <= 0 {
			return
		}
		left--
		if sym == rtcp.TypeTCCPacketReceivedSmallDelta || sym == rtcp.TypeTCCPacketReceivedLargeDelta {
			if d < len(fb.RecvDeltas) {
				at += fb.RecvDeltas[d].Delta
				d++
			}
			out[seq] = at
		}
		seq++
	}
	for _, c := range fb.PacketChunks {
		switch c := c.(type) {
		case *rtcp.RunLengthChunk:
			for i := 0; i < int(c.RunLength); i++ {
				take(c.PacketStatusSymbol)
			}
		case *rtcp.StatusVectorChunk:
			for _, s := range c.SymbolList {
				if c.SymbolSize == rtcp.TypeTCCSymbolSizeOneBit && s == 1 {
					s = rtcp.TypeTCCPacketReceivedSmallDelta
				}
				take(s)
			}
		}
	}
	return out
}

// z4BWE is GCC with the probe results on top (a cc.BandwidthEstimator).
type z4BWE struct {
	*gcc.SendSideBWE
	pacer *z4Pacer
	max   atomic.Int64 // the cap the viewer set (setMax); GCC's own is z4RTCCeiling
	log   func(string) // set before the first packet

	mu        sync.Mutex
	now       func() time.Time
	onChange  func(int)
	last      int  // the effective estimate last reported
	nextProbe int  // the rate of the next probe, 0 for none
	lastProbe int  // the rate of the probe in flight
	probed    bool // a probe result has come in
	// nextAny: the next probe may ride on any new picture big enough, not
	// only a key frame (a probe again, or one that follows on from it);
	// lastAny is the same for the probe in flight.
	nextAny, lastAny bool
	// congested tells whether the link is full (z4Link) or loses a lot
	// (read afresh: at its floor, GCC's target stops changing).
	congested func() bool
	loss      func() float64 // GCC's average loss, 0-1
	linkRate  func() int     // what a full link can take (z4Link.carries), 0 for one that is not
	backAt    time.Time      // the last step down for a full link or loss
	probeAt   time.Time      // the last probe armed
	// The estimate before the last large drop, and when it dropped.
	dropFrom int
	dropAt   time.Time
	dropDone bool // its probe went
	// sent is the pictures of the last second, to tell an under-used link.
	sent []z4ProbePkt
}

func newZ4BWE(start, minRate, maxRate int) (*z4BWE, error) {
	pacer := newZ4Pacer(start)
	inner, err := gcc.NewSendSideBWE(
		gcc.SendSideBWEInitialBitrate(start),
		gcc.SendSideBWEMinBitrate(minRate),
		gcc.SendSideBWEMaxBitrate(max(maxRate, z4RTCCeiling)),
		gcc.SendSideBWEPacer(pacer),
	)
	if err != nil {
		pacer.Close()
		return nil, err
	}
	b := &z4BWE{SendSideBWE: inner, pacer: pacer, now: time.Now, last: start, nextProbe: start * z4ProbeFirst}
	b.max.Store(int64(maxRate))
	pacer.floor = start
	b.congested = func() bool { return z4Loss(inner.GetStats()) > z4LossHeavy || pacer.link.full() }
	b.loss = func() float64 { return z4Loss(inner.GetStats()) }
	b.linkRate = pacer.link.carries
	inner.OnTargetBitrateChange(b.gccChanged)
	return b, nil
}

var _ cc.BandwidthEstimator = (*z4BWE)(nil)

func (b *z4BWE) AddStream(info *interceptor.StreamInfo, w interceptor.RTPWriter) interceptor.RTPWriter {
	for _, e := range info.RTPHeaderExtensions {
		if e.URI == sdp.TransportCCURI {
			b.pacer.mu.Lock()
			b.pacer.twccID = uint8(e.ID) //nolint:gosec
			b.pacer.mu.Unlock()
		}
	}
	return b.SendSideBWE.AddStream(info, w)
}

func (b *z4BWE) WriteRTCP(pkts []rtcp.Packet, a interceptor.Attributes) error {
	for _, pk := range pkts {
		if fb, ok := pk.(*rtcp.TransportLayerCC); ok {
			b.pacer.link.feedback(fb)
			b.checkLink()
			switch r := b.pacer.feedback(fb); {
			case r > 0:
				b.probeResult(r)
			case r < 0:
				b.mu.Lock()
				if b.nextProbe == 0 {
					b.nextProbe, b.nextAny = b.lastProbe, b.lastAny // the next key frame then
				}
				b.mu.Unlock()
			}
		}
	}
	return b.SendSideBWE.WriteRTCP(pkts, a)
}

func (b *z4BWE) GetTargetBitrate() int { return min(b.pacer.effective(), b.cap()) }

func (b *z4BWE) cap() int { return int(b.max.Load()) }

// setMax changes the cap (a viewer's new quality preset).
func (b *z4BWE) setMax(bps int) {
	b.max.Store(int64(bps))
	b.report()
}

func (b *z4BWE) OnTargetBitrateChange(f func(int)) {
	b.mu.Lock()
	b.onChange = f
	b.mu.Unlock()
}

// gccChanged takes GCC's new estimate. GCC may raise the estimate; a lower
// one counts only from a link that is full or loses packets, and is jitter
// from any other (z4Link).
func (b *z4BWE) gccChanged(int) { b.gccSays(b.congested()) }

// checkLink steps down while a queue stands, whatever GCC makes of it: its
// overuse can be over before the queue is long enough to tell.
func (b *z4BWE) checkLink() {
	if b.linkRate() > 0 {
		b.gccSays(true)
	}
}

// z4Loss is GCC's average loss.
func z4Loss(st map[string]any) float64 {
	loss, _ := st["averageLoss"].(float64)
	return loss
}

func (b *z4BWE) gccSays(congested bool) {
	b.mu.Lock()
	// The start's probe still goes (libwebrtc's initial probes are not
	// called off by loss); later ones wait for a clean estimate.
	if congested && b.probed {
		b.nextProbe = 0
	}
	hold := b.held(congested)
	b.mu.Unlock()
	b.pacer.mu.Lock()
	b.pacer.floor = hold
	b.pacer.mu.Unlock()
	b.report()
}

// held is the estimate that stands whatever GCC's own is (mu held): the
// last one, or a step under it, at most every z4LinkEvery: to what a full
// link delivers, or by half the share that is lost.
func (b *z4BWE) held(congested bool) int {
	now := b.now()
	if now.Sub(b.backAt) < z4LinkEvery {
		return b.last
	}
	to, loss := b.last, b.loss()
	if rate := b.linkRate(); rate > 0 {
		to = min(to, rate)
	} else if congested && loss > z4LossHeavy || loss > z4LossSome && b.pacer.gcc() < b.last {
		to = int(float64(to) * (1 - 0.5*loss))
	}
	if to < b.last {
		b.backAt = now
	}
	return to
}

func (b *z4BWE) probeResult(r int) {
	if b.log != nil {
		b.log("probe: " + strconv.Itoa(b.lastProbe/1000) + " kbit/s -> " + strconv.Itoa(r/1000))
	}
	b.mu.Lock()
	b.probed = true
	if r >= int(z4ProbeFurther*float64(b.lastProbe)) && r < b.cap() {
		b.nextProbe, b.nextAny = min(int(z4ProbeGrow*float64(r)), b.cap()), b.lastAny
	} else {
		b.nextProbe = 0
	}
	b.mu.Unlock()
	b.pacer.mu.Lock()
	if r > max(b.pacer.rate, b.pacer.floor) {
		b.pacer.floor = min(r, b.cap())
	}
	b.pacer.mu.Unlock()
	b.report()
}

func (b *z4BWE) report() {
	eff := b.GetTargetBitrate()
	b.mu.Lock()
	f := b.onChange
	changed := eff != b.last
	if float64(eff) < z4ProbeDropShare*float64(b.last) {
		// A large drop: probed again once the link is clean and under-used.
		b.dropFrom, b.dropAt, b.dropDone = b.last, b.now(), false
	}
	b.last = eff
	b.mu.Unlock()
	// Held from here on: GCC hands the pacer its next estimate before
	// gccChanged hears of it.
	b.pacer.mu.Lock()
	b.pacer.floor = eff
	b.pacer.mu.Unlock()
	if changed && f != nil {
		f(eff)
	}
}

// frame is told a picture of size bytes is about to go: it becomes a probe
// cluster when a probe is due and it is a key frame, or, for a probe
// again, a new picture big enough to be one (refine: a refinement pass of
// the picture before).
func (b *z4BWE) frame(size int, key, refine bool) {
	eff := b.GetTargetBitrate()
	congested := b.congested()
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.now()
	// What went before this picture: the first big one after a still
	// spell is what a due probe rides on.
	used := b.use(now, size)
	if b.nextProbe == 0 && !refine {
		if b.nextProbe = b.probeAgain(now, eff, used, congested); b.nextProbe > 0 {
			b.nextAny = true
		}
	}
	carries := key || b.nextAny && !refine && size >= z4ProbeMinBytes
	if b.nextProbe > 0 && carries && b.pacer.arm(b.nextProbe) {
		b.lastProbe, b.lastAny, b.nextProbe = b.nextProbe, b.nextAny, 0
		b.probeAt = now
	}
}

// use returns the bits of the pictures sent in the second before now, then
// adds one of size bytes (mu held).
func (b *z4BWE) use(now time.Time, size int) int {
	drop := 0
	for drop < len(b.sent) && now.Sub(b.sent[drop].at) > time.Second {
		drop++
	}
	b.sent = b.sent[drop:]
	bits := 0
	for _, p := range b.sent {
		bits += p.size * 8
	}
	b.sent = append(b.sent, z4ProbePkt{at: now, size: size})
	return bits
}

// probeAgain is the rate of a probe due now, 0 for none (mu held; asked
// once the start's probe went). Only while GCC sees no congestion and the
// link carries well under the estimate eff (a full one has GCC's own
// growth): back to 0.85x the estimate before a recent large drop, once,
// else twice the estimate at most every z4ProbeAlrEvery.
func (b *z4BWE) probeAgain(now time.Time, eff, used int, congested bool) int {
	limit := b.cap()
	if congested || eff >= limit || float64(used) >= z4ProbeAlrUsage*float64(eff) || b.pacer.busy() {
		return 0
	}
	if !b.dropDone && now.Sub(b.dropAt) < z4ProbeDropWithin {
		b.dropDone = true
		if r := min(int(z4ProbeAfterDrop*float64(b.dropFrom)), limit); r > eff {
			return r
		}
	}
	if now.Sub(b.probeAt) < z4ProbeAlrEvery {
		return 0
	}
	return min(int(z4ProbeGrow*float64(eff)), limit)
}
