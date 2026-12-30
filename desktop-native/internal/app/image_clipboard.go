package app

import (
	"bytes"
	"image/png"
	"time"

	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
)

// Both image viewers and the chat's Copy Image menu share this path.
type lightboxCopy struct {
	copied  bool
	copyGen int
}

func (s *lightboxCopy) resetCopy() {
	s.copyGen++
	s.copied = false
}

func (a *App) copyLightboxImage(s *lightboxCopy, svc ui.Services, data []byte, failed func()) {
	s.resetCopy()
	gen := s.copyGen
	done := func(ok bool) {
		if s.copyGen != gen {
			return
		}
		if !ok {
			failed()
			return
		}
		s.copied = true
		time.AfterFunc(1500*time.Millisecond, func() {
			a.update(func() {
				if s.copyGen == gen {
					s.copied = false
				}
			})
		})
	}
	if webBuild {
		webWritePNG(func() []byte { return clipboardPNG(data) }, func(ok bool) {
			a.update(func() { done(ok) })
		})
		return
	}
	go func() {
		b := clipboardPNG(data)
		a.update(func() {
			if b != nil {
				svc.WriteClipboardData(transfer.New(transfer.NewItem(transfer.Bytes(transfer.PNG, b))))
			}
			done(b != nil)
		})
	}()
}

func clipboardPNG(data []byte) []byte {
	if bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")) {
		return data
	}
	img, _, err := ui.DecodeUpright(data)
	if err != nil {
		return nil
	}
	var out bytes.Buffer
	if png.Encode(&out, img) != nil {
		return nil
	}
	return out.Bytes()
}
