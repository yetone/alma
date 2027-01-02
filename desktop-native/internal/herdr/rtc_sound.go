//go:build !js

package herdr

// The host's Opus track, decoded for live_sound.go to play.

import (
	"log"

	"github.com/pion/opus"
	"github.com/pion/webrtc/v4"
)

// soundConceal is how many lost packets in a row are made up for; a longer
// gap is heard as one.
const soundConceal = 5

// hear reads the track until it ends, playing each packet.
func (p *rtcPeer) hear(tr *webrtc.TrackRemote, sound *liveSound) {
	var (
		play soundPlay
		dec  soundDecoder
	)
	defer play.end()
	for {
		pkt, _, err := tr.ReadRTP()
		if err != nil || p.isClosed() {
			return
		}
		if len(pkt.Payload) == 0 {
			continue
		}
		sound.arrived()
		if sound.isMuted() {
			play.end()
			dec.reset()
			continue
		}
		if s := dec.decode(pkt.SequenceNumber, pkt.Payload); len(s) > 0 {
			play.push(s)
		}
	}
}

// soundDecoder turns the track's packets into interleaved stereo samples.
type soundDecoder struct {
	dec    *opus.Decoder
	next   uint16 // the sequence number due
	frames int    // the last packet's length
	out    []float32
	lost   []int16
	broken bool
}

func (d *soundDecoder) reset() { d.dec = nil }

// decode is the samples of packet seq, after what stands in for the ones
// lost before it; nil for one that is late or can't be read.
func (d *soundDecoder) decode(seq uint16, payload []byte) (s []float32) {
	if d.broken {
		return nil
	}
	defer func() {
		// A packet the decoder can't stand must not take the app with it.
		if r := recover(); r != nil {
			log.Printf("remote screen: sound decoder failed: %v", r)
			d.broken, s = true, nil
		}
	}()
	if d.dec == nil {
		dec, err := opus.NewDecoderWithOutput(SlOpusRate, SlOpusChannels)
		if err != nil {
			d.broken = true
			return nil
		}
		d.dec, d.next, d.frames = &dec, seq, 0
	}
	gap := int16(seq - d.next)
	if gap < 0 {
		return nil // late, or a repeat: its place was filled
	}
	d.next = seq + 1
	if d.out == nil {
		d.out = make([]float32, 5760*SlOpusChannels) // the longest packet, 120 ms
	}
	if d.frames > 0 && gap <= soundConceal {
		n := d.frames * SlOpusChannels
		if cap(d.lost) < n {
			d.lost = make([]int16, n)
		}
		for range gap {
			if d.dec.DecodePLC(d.lost[:n]) != nil {
				break
			}
			for _, v := range d.lost[:n] {
				s = append(s, float32(v)/32768)
			}
		}
	}
	n, err := d.dec.DecodeToFloat32(payload, d.out)
	if err != nil {
		return s
	}
	d.frames = n
	return append(s, d.out[:n*SlOpusChannels]...)
}
