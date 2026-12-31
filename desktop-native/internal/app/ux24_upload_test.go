package app

import (
	"testing"
)

// Send while an image uploads holds the text and the box clears; the
// image lands in its placeholder's place and the held send goes (here it
// can't: no server, so the text comes back); a failed upload puts the
// text back too.
func TestUx24SendWhileUploading(t *testing.T) {
	a, _ := liveApp()
	a.cmpInit()
	ph := a.ux24Placeholder("t1", "shot.png", "image/png", 10)
	other := &cmpAtt{name: "notes.txt", dataURL: "data:text/plain,hi"}
	a.cmpAppend("t1", other)
	if !a.cmpSubmit("t1", "look at this") {
		t.Fatal("a send during an upload was refused")
	}
	if got, ok := a.cmp.held["t1"]; !ok || got.text != "look at this" {
		t.Fatalf("held %+v %v", got, ok)
	}
	img := &cmpAtt{name: "shot.png", mediaType: "image/jpeg", dataURL: "http://x/shot.jpg"}
	a.ux24Replace("t1", ph, []*cmpAtt{img})
	if l := a.cmp.atts["t1"]; len(l) != 2 || l[0] != img || l[1] != other {
		t.Fatalf("attachments after landing %+v", l)
	}
	if _, ok := a.cmp.held["t1"]; ok {
		t.Fatal("the held send didn't go when the upload landed")
	}
	if a.draft["t1"] != "look at this" {
		t.Fatalf("a send that couldn't go lost its text: %q", a.draft["t1"])
	}

	a.draft["t1"] = ""
	ph2 := a.ux24Placeholder("t1", "b.png", "image/png", 10)
	a.cmpSubmit("t1", "second")
	a.ux24Failed("t1")
	a.cmpRemoveAtt("t1", ph2.id)
	if a.draft["t1"] != "second" {
		t.Fatalf("a failed upload didn't give the text back: %q", a.draft["t1"])
	}

	// A placeholder removed while uploading drops the upload.
	ph3 := a.ux24Placeholder("t1", "c.png", "image/png", 10)
	a.cmpRemoveAtt("t1", ph3.id)
	a.ux24Replace("t1", ph3, []*cmpAtt{{name: "c.png"}})
	for _, at := range a.cmp.atts["t1"] {
		if at.name == "c.png" {
			t.Fatal("a removed upload came back")
		}
	}
}
