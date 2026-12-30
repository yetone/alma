package app

import (
	"bytes"
	"image"
	"image/jpeg"
	"image/png"
	"testing"
)

func TestClipboardPNG(t *testing.T) {
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 7, 3)), nil); err != nil {
		t.Fatal(err)
	}
	data := clipboardPNG(buf.Bytes())
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil || img.Bounds() != image.Rect(0, 0, 7, 3) {
		t.Fatalf("expected a 7x3 PNG, got %v, %v", img, err)
	}
	if !bytes.Equal(clipboardPNG(data), data) {
		t.Fatal("copy changed the original PNG")
	}
	if clipboardPNG([]byte("invalid")) != nil {
		t.Fatal("invalid data accepted as an image")
	}
}
