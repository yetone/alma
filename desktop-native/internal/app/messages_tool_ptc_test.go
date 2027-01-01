package app

import "testing"

func TestMsgToolImagesMixedMCPContent(t *testing.T) {
	const cached = "http://localhost:23001/api/gallery/cache/inline-0123456789abcdef.png"
	got := msgToolImagesOf([]byte(`{"content":[
		{"type":"text","text":"Before"},
		{"type":"image","image_url":"` + cached + `","mimeType":"image/png"},
		{"type":"image","data":"YWJjZGVmZ2hpamts","mimeType":"image/webp"},
		{"type":"image","image_url":"https://example.com/remote.png"},
		{"type":"text","text":"After"}
	]}`))
	if got == nil || len(got.images) != 2 || got.caption != "Before\n\nAfter" ||
		got.images[0] != (msgToolImage{url: cached, mime: "image/png"}) ||
		got.images[1] != (msgToolImage{url: "data:image/webp;base64,YWJjZGVmZ2hpamts", mime: "image/webp"}) {
		t.Fatalf("mixed gallery and inline images: %+v", got)
	}
	both := msgToolImagesOf([]byte(`{"image_url":"flat.jpg","content":[{"type":"image","image_url":"` + cached + `"}]}`))
	if both == nil || len(both.images) != 2 || both.images[0].url != "flat.jpg" || both.images[1].url != cached {
		t.Fatalf("flat and nested images: %+v", both)
	}
}
