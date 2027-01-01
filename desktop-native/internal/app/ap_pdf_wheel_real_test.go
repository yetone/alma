//go:build z3real

package app

// The PDF preview's wheel on a real engine: go test -tags z3real -run
// Z3RealPdfWheel ./internal/app (the window and web view are
// e2e_z3_real_test.go's). The window has to be on screen: a hidden page
// (a locked Mac, a Windows service session) never renders the PDF.

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

// apTallPDF is n pages of 300x1200 points, each saying "Page i".
func apTallPDF(n int) []byte {
	var b strings.Builder
	var offs []int
	obj := func(s string) {
		offs = append(offs, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", len(offs), s)
	}
	b.WriteString("%PDF-1.4\n")
	kids := make([]string, n)
	for i := range n {
		kids[i] = strconv.Itoa(4+2*i) + " 0 R"
	}
	obj("<< /Type /Catalog /Pages 2 0 R >>")
	obj("<< /Type /Pages /Kids [" + strings.Join(kids, " ") + "] /Count " + strconv.Itoa(n) + " >>")
	obj("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>")
	// A non-embedded Chinese font, as in invoices that lost their text
	// without PDF.js's predefined CMaps (GitHub #511).
	const song = `<< /Type /Font /Subtype /Type0 /BaseFont /STSong-Light /Encoding /UniGB-UCS2-H
		/DescendantFonts [<< /Type /Font /Subtype /CIDFontType0 /BaseFont /STSong-Light
		/CIDSystemInfo << /Registry (Adobe) /Ordering (GB1) /Supplement 0 >>
		/FontDescriptor << /Type /FontDescriptor /FontName /STSong-Light /Flags 6
		/FontBBox [-25 -254 1000 880] /Ascent 752 /Descent -271 /CapHeight 737 /ItalicAngle 0 /StemV 58 >> >>] >>`
	for i := range n {
		obj("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 300 1200] /Resources << /Font << /F1 3 0 R /F2 " + song + " >> >> /Contents " + strconv.Itoa(5+2*i) + " 0 R >>")
		s := "BT /F1 24 Tf 20 1150 Td (Page " + strconv.Itoa(i+1) + ") Tj ET"
		if i == 0 {
			s += "\nBT /F2 22 Tf 20 1090 Td <4E2D658751855BB9> Tj ET" // 中文内容
		}
		obj("<< /Length " + strconv.Itoa(len(s)) + " >>\nstream\n" + s + "\nendstream")
	}
	x := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(offs)+1)
	for _, o := range offs {
		fmt.Fprintf(&b, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offs)+1, x)
	return []byte(b.String())
}

// TestZ3RealPdfWheel: the PDF preview scrolls through its pages in one
// column, two pages showing together across a page break, and its text can
// be selected (Discord: doubl4door); the toolbar follows the page in view
// and moves the view; a pinch (ctrl+wheel) still zooms (Discord: sukkk).
func TestZ3RealPdfWheel(t *testing.T) {
	if z3RealView == nil {
		t.Fatal("no web view")
	}
	pdf := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Content-Type", "application/pdf")
		_, _ = w.Write(apTallPDF(3))
	}))
	t.Cleanup(pdf.Close)
	srv := (&App{}).apServe()
	if srv == nil {
		t.Fatal("no preview server")
	}
	pg := z3RealView.Page()
	if err := pg.LoadURL(srv.pageURL(apPdfDoc(srv.base, pdf.URL+"/doc.pdf", 1))); err != nil {
		t.Fatal(err)
	}
	js := func(s string) any {
		t.Helper()
		v, err := pg.Eval(s)
		if err != nil {
			t.Fatalf("%s: %v", s, err)
		}
		return v
	}
	num := func(s string) float64 {
		t.Helper()
		switch v := js(s).(type) {
		case float64:
			return v
		case int:
			return float64(v)
		case int64:
			return float64(v)
		}
		t.Fatalf("%s: not a number", s)
		return 0
	}
	str := func(s string) string { v, _ := js(s).(string); return v }
	wait := func(what, cond string) {
		t.Helper()
		for i := 0; i < 100; i++ {
			if v, _ := pg.Eval(cond); v == true {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatalf("%s: %s is not true (title %q; %v)", what, cond, str(`document.title`), js(`JSON.stringify({c:document.querySelectorAll('.pg canvas').length,t:document.querySelectorAll('.textLayer').length,tx:document.querySelectorAll('.pg')[0].textContent.slice(0,40),h:innerHeight,w:innerWidth,vis:document.visibilityState,sh:document.scrollingElement.scrollHeight,y:scrollY})`))
	}
	title := func(n int) string { return "ap:pdf:n:" + strconv.Itoa(n) + ":3" }
	top := func(i int) float64 { return num(fmt.Sprintf(`document.querySelectorAll('.pg')[%d].offsetTop`, i)) }

	wait("three pages", `document.querySelectorAll('.pg').length===3&&document.title==='`+title(1)+`'`)
	wait("page 1's text", `document.querySelectorAll('.pg')[0].textContent.includes('Page 1')`)
	wait("Chinese text", `document.querySelectorAll('.pg')[0].textContent.includes('中文内容')`)
	// pdf.js draws on animation frames, which a page not on screen (a
	// locked Mac) never gets: its pixels are checked only when it shows.
	shown := js(`document.visibilityState`) == "visible"
	if shown {
		wait("page 1 drawn", `!!document.querySelectorAll('.pg')[0].querySelector('canvas')`)
		// Only the Chinese line occupies y=80..120 from the top.
		wait("Chinese glyphs drawn", `(() => {
			const cv = document.querySelector('.pg canvas'), scale = cv.height / 1200;
			const pixels = cv.getContext('2d').getImageData(0, 80 * scale, cv.width, 40 * scale).data;
			return pixels.some((v, i) => i % 4 === 0 && v < 128 && pixels[i+3] > 0);
		})()`)
	} else {
		t.Log("the page is hidden: not checking the canvases")
	}
	h := num(`window.innerHeight`)
	if h >= 1200 {
		t.Fatalf("the view is %vpx tall; the test needs pages taller than it", h)
	}

	// Across a page break the end of one page and the start of the next
	// show together, and the view keeps going: no turn, no jump.
	js(fmt.Sprintf(`window.scrollTo(0,%v)`, top(1)-h/2))
	wait("page 1's end and page 2's start in view", `(()=>{const p=document.querySelectorAll('.pg'),a=p[0].getBoundingClientRect(),b=p[1].getBoundingClientRect();return a.bottom>0&&a.bottom<innerHeight&&b.top>0&&b.top<innerHeight})()`)
	if shown {
		wait("page 2 drawn as it comes near", `!!document.querySelectorAll('.pg')[1].querySelector('canvas')`)
	}

	// The toolbar follows the page at the view's top third.
	js(fmt.Sprintf(`window.scrollTo(0,%v)`, top(1)))
	wait("on page 2", `document.title==='`+title(2)+`'`)
	js(`window.scrollTo(0,document.scrollingElement.scrollHeight)`)
	wait("on page 3 at the end", `document.title==='`+title(3)+`'`)
	// An echo of page 2 that lands after the view moved on doesn't pull it back.
	js(`apGo(2, 1)`)
	time.Sleep(300 * time.Millisecond)
	if s := str(`document.title`); s != title(3) || num(`window.scrollY`) < top(2)-h {
		t.Fatalf("a late echo moved the view: %s", s)
	}

	// The text selects: a press on it isn't swallowed, and it can be selected.
	wait("page 3's text", `document.querySelectorAll('.pg')[2].textContent.includes('Page 3')`)
	if v := js(`(()=>{const s=document.querySelectorAll('.pg')[2].querySelector('.textLayer span');const e=new MouseEvent('mousedown',{bubbles:true,cancelable:true,button:0});s.dispatchEvent(e);return !e.defaultPrevented&&getComputedStyle(s).webkitUserSelect!=='none'})()`); v != true {
		t.Fatal("a press on the page's text is swallowed, or the text can't be selected")
	}
	if s := str(`(()=>{const s=document.querySelectorAll('.pg')[2].querySelector('.textLayer span');const r=document.createRange();r.selectNodeContents(s);const g=getSelection();g.removeAllRanges();g.addRange(r);return g.toString()})()`); !strings.Contains(s, "Page 3") {
		t.Fatalf("selected %q", s)
	}

	// Go hands each page back through apGo; a page Go picks moves the view.
	js(`apGo(1, 1)`) // the toolbar's Previous, twice
	wait("apGo(1) goes to page 1", `window.scrollY<2`)
	time.Sleep(200 * time.Millisecond)
	js(`apGo(2, 1)`) // Next
	if y, want := num(`window.scrollY`), top(1)-12; y < want-1 || y > want+1 {
		t.Fatalf("apGo(2): scrollY = %v, want %v", y, want)
	}

	// A pinch (ctrl+wheel) zooms, and the pages grow with it.
	js(`window.dispatchEvent(new WheelEvent('wheel',{deltaY:-10,deltaMode:0,bubbles:true,cancelable:true,clientX:200,clientY:200,ctrlKey:true}))`)
	wait("pinch", `document.title==='ap:pdf:z:1.1'`)
	if w := num(`document.querySelectorAll('.pg')[0].offsetWidth`); w < 329 || w > 331 {
		t.Fatalf("pinch: page width %v, want 330", w)
	}
}
