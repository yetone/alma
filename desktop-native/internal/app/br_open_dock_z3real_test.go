//go:build z3real

package app

// A link opened in the dock's browser on a real engine: the page is asked
// for once and is there, also when the dock was never open. Run with
//
//	go test -tags z3real -run Z3RealLink ./internal/app

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo"
)

func TestZ3RealLinkOpensInDock(t *testing.T) {
	var hits atomic.Int32
	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/doc" {
			hits.Add(1)
		}
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<!doctype html><title>Linked page</title><p>hello`)
	}))
	defer page.Close()

	d := newLinkDock(t)
	a := d.a
	onMain := func(fn func()) {
		done := make(chan struct{})
		z3RealWin.Update(func() { fn(); close(done) })
		<-done
	}
	onMain(func() {
		a.win = z3RealWin
		a.bpS().sessions[""] = mygo.NewEphemeralSession()
		d.chat("p1", "/repo/alma")
		a.brOpenInDock(page.URL + "/doc")
	})
	defer onMain(func() { a.win = nil })
	var tab *bpTab
	for end := time.Now().Add(30 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		ok := false
		onMain(func() {
			d.tt.Advance(16 * time.Millisecond)
			d.tt.Frame()
			if w := a.bpS().ws["ws-alma"]; w != nil {
				tab = w.activeTab()
				ok = tab.view != nil && !tab.loading && tab.title == "Linked page"
			}
		})
		if ok {
			break
		}
		if time.Now().After(end) {
			t.Fatalf("the page is not there: strips %v", d.strips())
		}
	}
	time.Sleep(500 * time.Millisecond)
	if v, err := tab.view.Page().Eval(`document.body.innerText.trim()`); err != nil || v != "hello" {
		t.Fatalf("page %v %v", v, err)
	}
	if n := hits.Load(); n != 1 {
		t.Fatalf("asked for %d times", n)
	}
	onMain(func() { d.only(map[string][]string{"ws-alma": {page.URL + "/doc"}}) })
}
