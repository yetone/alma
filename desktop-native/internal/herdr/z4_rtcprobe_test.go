package herdr

import (
	"sync"
	"testing"
	"time"

	"github.com/pion/interceptor"
	"github.com/pion/rtcp"
	"github.com/pion/rtp"
)

func TestZ4TWCCArrivals(t *testing.T) {
	fb := &rtcp.TransportLayerCC{
		MediaSSRC: 1, BaseSequenceNumber: 65534, PacketStatusCount: 4, ReferenceTime: 1,
		PacketChunks: []rtcp.PacketStatusChunk{
			&rtcp.RunLengthChunk{Type: rtcp.TypeTCCRunLengthChunk, PacketStatusSymbol: rtcp.TypeTCCPacketReceivedSmallDelta, RunLength: 2},
			&rtcp.StatusVectorChunk{Type: rtcp.TypeTCCStatusVectorChunk, SymbolSize: rtcp.TypeTCCSymbolSizeTwoBit, SymbolList: []uint16{
				rtcp.TypeTCCPacketNotReceived, rtcp.TypeTCCPacketReceivedLargeDelta, 0, 0, 0, 0, 0,
			}},
		},
		RecvDeltas: []*rtcp.RecvDelta{
			{Type: rtcp.TypeTCCPacketReceivedSmallDelta, Delta: 1000},
			{Type: rtcp.TypeTCCPacketReceivedSmallDelta, Delta: 2000},
			{Type: rtcp.TypeTCCPacketReceivedLargeDelta, Delta: 10000},
		},
	}
	got := z4TWCCArrivals(fb)
	want := map[uint16]int64{65534: 65000, 65535: 67000, 1: 77000}
	if len(got) != len(want) {
		t.Fatalf("arrivals %v", got)
	}
	for k, v := range want {
		if got[k] != v {
			t.Fatalf("seq %d: %d, want %d (%v)", k, got[k], v, got)
		}
	}
}

func TestZ4ProbeResult(t *testing.T) {
	pr := &z4Probe{sent: map[uint16]z4ProbePkt{}, got: map[uint16]int64{}}
	t0 := time.Now()
	for i := range 10 {
		s := uint16(100 + i)
		pr.sent[s] = z4ProbePkt{at: t0.Add(time.Duration(i) * time.Millisecond), size: 1200}
		pr.order = append(pr.order, s)
		pr.got[s] = int64(i) * 2000
	}
	// Sent at 9.6 Mbit/s, arrived at 4.8: the link's rate, with headroom.
	if r := z4ProbeResult(pr); r < 4_500_000 || r > 4_600_000 {
		t.Fatalf("saturated: %d", r)
	}
	for i := range 10 {
		pr.got[uint16(100+i)] = int64(i) * 1000
	}
	if r := z4ProbeResult(pr); r < 9_500_000 || r > 9_700_000 {
		t.Fatalf("unsaturated: %d", r)
	}
	for i := range 3 {
		delete(pr.got, uint16(100+i))
	}
	if r := z4ProbeResult(pr); r != 0 {
		t.Fatalf("too few received: %d", r)
	}
}

func TestZ4PacerPacesAndProbes(t *testing.T) {
	p := newZ4Pacer(1_000_000) // paced at 2.5 Mbit/s
	defer p.Close()
	p.mu.Lock()
	p.twccID = 3
	p.mu.Unlock()
	var mu sync.Mutex
	var times []time.Time
	p.AddStream(1, interceptor.RTPWriterFunc(func(*rtp.Header, []byte, interceptor.Attributes) (int, error) {
		mu.Lock()
		times = append(times, time.Now())
		mu.Unlock()
		return 0, nil
	}))
	send := func(n int, seq0 uint16) time.Duration {
		mu.Lock()
		times = nil
		mu.Unlock()
		for i := range n {
			h := &rtp.Header{Version: 2, SSRC: 1, SequenceNumber: seq0 + uint16(i), Marker: i == n-1}
			_ = h.SetExtension(3, []byte{byte((seq0 + uint16(i)) >> 8), byte(seq0 + uint16(i))})
			_, _ = p.Write(h, make([]byte, 1000), nil)
		}
		deadline := time.Now().Add(3 * time.Second)
		for {
			mu.Lock()
			k := len(times)
			var span time.Duration
			if k == n {
				span = times[k-1].Sub(times[0])
			}
			mu.Unlock()
			if k == n {
				return span
			}
			if time.Now().After(deadline) {
				t.Fatalf("sent %d of %d", k, n)
			}
			time.Sleep(time.Millisecond)
		}
	}
	// 20 kB at 2.5 Mbit/s: about 60 ms.
	if d := send(20, 0); d < 45*time.Millisecond {
		t.Fatalf("not paced: %v", d)
	}
	time.Sleep(100 * time.Millisecond)
	p.arm(50_000_000)
	if d := send(20, 100); d > 30*time.Millisecond {
		t.Fatalf("probe cluster paced at the estimate: %v", d)
	}
	p.mu.Lock()
	pr := p.probe
	p.mu.Unlock()
	if pr == nil || pr.open || len(pr.order) != 20 {
		t.Fatal("cluster not recorded up to its marker")
	}
}

// A big frame under a low estimate (the 300 kbit/s start, or after a Wi-Fi
// blip) goes out within the queue limit, not at the pacing rate: 150 kB at
// 750 kbit/s would take 1.6 s.
func TestZ4PacerDrainsBigFrameFast(t *testing.T) {
	p := newZ4Pacer(300_000)
	defer p.Close()
	var mu sync.Mutex
	n := 0
	p.AddStream(1, interceptor.RTPWriterFunc(func(*rtp.Header, []byte, interceptor.Attributes) (int, error) {
		mu.Lock()
		n++
		mu.Unlock()
		return 0, nil
	}))
	const pkts = 150
	start := time.Now()
	for i := range pkts {
		_, _ = p.Write(&rtp.Header{Version: 2, SSRC: 1, SequenceNumber: uint16(i), Marker: i == pkts-1}, make([]byte, 1000), nil)
	}
	if d := p.backlog(); d > z4PaceQueueLimit+50*time.Millisecond || d < 100*time.Millisecond {
		t.Fatalf("backlog %v", d)
	}
	for {
		mu.Lock()
		k := n
		mu.Unlock()
		if k == pkts {
			break
		}
		if time.Since(start) > 2*z4PaceQueueLimit {
			t.Fatalf("sent %d of %d in %v", k, pkts, time.Since(start))
		}
		time.Sleep(time.Millisecond)
	}
	if d := p.backlog(); d > 20*time.Millisecond {
		t.Fatalf("drained, backlog %v", d)
	}
}

// z4TestBWE is a z4BWE on a hand-moved clock whose GCC says congested
// when told to; GCC's own estimate is what the pacer is given.
func z4TestBWE(t *testing.T, start, minRate, maxRate int) (*z4BWE, *time.Time, *bool) {
	t.Helper()
	b, err := newZ4BWE(start, minRate, maxRate)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = b.Close() })
	now := time.Unix(1_000_000, 0)
	congested := false
	b.now = func() time.Time { return now }
	b.congested = func() bool { return congested }
	b.linkRate = func() int {
		if !congested {
			return 0
		}
		return minRate
	}
	return b, &now, &congested
}

// armed is the rate of the probe cluster now out (0 for none), which then
// counts as done.
func z4Armed(b *z4BWE) int {
	b.pacer.mu.Lock()
	defer b.pacer.mu.Unlock()
	if b.pacer.probe == nil {
		return 0
	}
	r := b.pacer.probe.rate
	b.pacer.probe = nil
	return r
}

// A link that fills up once brings the estimate down, and GCC grows no
// further than 1.5x what then arrives, which for a screen that holds still
// is next to nothing. Probes ended at the first congestion, so the video
// stayed at its minimum whatever the preset (X: @rubbzha). Once the link
// is clean and under-used, a probe goes back to 0.85x where it was.
func TestZ4BWEProbesAgainAfterDrop(t *testing.T) {
	b, now, congested := z4TestBWE(t, 4_000_000, 1_000_000, 8_000_000)
	b.frame(60_000, true, false) // the first key frame: the start's probe
	if r := z4Armed(b); r != 24_000_000 {
		t.Fatalf("start probe %d", r)
	}
	b.probeResult(20_000_000)
	if e := b.GetTargetBitrate(); e != 8_000_000 {
		t.Fatalf("after the start probe: %d, want the preset's 8 Mbit/s", e)
	}

	*now = now.Add(2 * time.Second)
	*congested = true
	b.pacer.SetTargetBitrate(1_000_000) // GCC at its floor
	b.gccSays(true)
	if e := b.GetTargetBitrate(); e != 1_000_000 {
		t.Fatalf("after congestion: %d", e)
	}
	*now = now.Add(500 * time.Millisecond)
	b.frame(40_000, false, false)
	if r := z4Armed(b); r != 0 {
		t.Fatalf("probed into congestion at %d", r)
	}

	// GCC is clean again but stuck at its floor; the picture held still.
	*congested = false
	*now = now.Add(1500 * time.Millisecond)
	b.frame(300, false, false) // too small to be a cluster
	if r := z4Armed(b); r != 0 {
		t.Fatalf("a tiny picture carried a probe at %d", r)
	}
	b.frame(40_000, false, true) // a refinement pass of the picture before
	if r := z4Armed(b); r != 0 {
		t.Fatalf("a refinement pass carried a probe at %d", r)
	}
	*now = now.Add(100 * time.Millisecond)
	b.frame(40_000, false, false) // the next real change carries it
	if r := z4Armed(b); r != 6_800_000 {
		t.Fatalf("probe after the drop: %d, want 6.8 Mbit/s", r)
	}
	b.probeResult(6_500_000)
	if e := b.GetTargetBitrate(); e != 6_500_000 {
		t.Fatalf("after the probe: %d", e)
	}
	// And on up to the preset, as at the start.
	*now = now.Add(100 * time.Millisecond)
	b.frame(40_000, false, false)
	if r := z4Armed(b); r != 8_000_000 {
		t.Fatalf("next probe %d", r)
	}
}

// A link that never got its estimate up (a small start probe result) is
// probed again every z4ProbeAlrEvery at twice the estimate, while what is
// sent leaves it under-used; not while the link is full, nor past the
// preset.
func TestZ4BWEProbesWhileUnderUsed(t *testing.T) {
	b, now, _ := z4TestBWE(t, 4_000_000, 1_000_000, 16_000_000)
	b.frame(60_000, true, false)
	if r := z4Armed(b); r == 0 {
		t.Fatal("no start probe")
	}
	b.probeResult(3_000_000) // under 0.7x what was probed: probing stops
	*now = now.Add(time.Second)
	b.frame(40_000, false, false)
	if r := z4Armed(b); r != 0 {
		t.Fatalf("probed again after 1 s at %d", r)
	}
	*now = now.Add(5 * time.Second)
	b.frame(40_000, false, false)
	if r := z4Armed(b); r != 8_000_000 {
		t.Fatalf("periodic probe %d, want twice the 4 Mbit/s estimate", r)
	}

	// A full link: 30 pictures a second at the estimate, for longer than
	// the probes' interval (the first, after a still spell, may carry one).
	*now = now.Add(6 * time.Second)
	for i := range 30 * 7 {
		*now = now.Add(33 * time.Millisecond)
		b.frame(4_000_000/8/30, false, false)
		if r := z4Armed(b); r != 0 && i > 0 {
			t.Fatalf("probed a full link at %d (picture %d)", r, i)
		}
	}

	// At the preset's cap there is nothing to look for.
	b.setMax(4_000_000)
	*now = now.Add(6 * time.Second)
	b.frame(40_000, false, false)
	if r := z4Armed(b); r != 0 {
		t.Fatalf("probed past the preset at %d", r)
	}
}
