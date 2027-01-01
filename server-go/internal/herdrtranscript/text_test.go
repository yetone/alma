package herdrtranscript

import (
	"strings"
	"testing"
)

func TestTruncateResultValidation(t *testing.T) {
	const file = "File validated locally. Chat display unconfirmed — /tmp/report final.pdf"
	const widget = "Widget validated locally. Chat display unconfirmed — /tmp/chart.html"
	log := strings.Repeat("x", 6000)
	if got := truncateResult(log+"\n"+file+"\r\n"+widget+"\nother: "+file, 6000); got != log+"\n…\n"+file+"\n"+widget {
		t.Fatalf("validation lines: %q", got[len(log):])
	}
	if got := truncateResult(log+"\n"+file, 6001+utf16Len(strings.Split(file, " final")[0])); got != log+"\n…\n"+file {
		t.Fatalf("cut inside a path: %q", got[len(log):])
	}
	const caption = "Caption: Q3 sales"
	result := log + "\n" + file + "\n" + caption + "\n" + widget + "\n\nCaption: unrelated"
	for _, marker := range []string{" final", "\nCaption:", "sales"} {
		cut := utf16Len(result[:strings.Index(result, marker)])
		if got := truncateResult(result, cut); got != log+"\n…\n"+file+"\n"+caption+"\n"+widget {
			t.Errorf("cut at %q: %q", marker, got[len(log):])
		}
	}
}
