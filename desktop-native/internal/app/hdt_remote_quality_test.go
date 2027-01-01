package app

import "testing"

// HD and Native (and their 30 fps variants) stay sharp on a slow link, as the
// phone's do; the others are left to it (X: @ClanceyPang, blurry over the relay).
func TestHdtRemoteQualityHeld(t *testing.T) {
	held := map[string]bool{"hd30": true, "hd": true, "native30": true, "native": true}
	for _, q := range hdtRemoteQualities {
		if got := hdtRemoteQuality(q.id).Hold; got != held[q.id] {
			t.Errorf("%s: held %v", q.id, got)
		}
	}
}
