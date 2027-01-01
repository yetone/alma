package herdr

import (
	"encoding/base64"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

func TestOSC52Stream(t *testing.T) {
	const write = "\x1b]52;c;SGVsbG8=\a"
	const redraw = "\x1b[?9001l"
	var got []string
	o := osc52{write: func(s string) { got = append(got, s) }}
	input := write + redraw + "shell" + write + "\x1b]52;;5L2g5aW9\x1b\\"
	for i := range input {
		o.feed([]byte{input[i]})
	}
	if strings.Join(got, ",") != "Hello,你好" {
		t.Fatal(got)
	}
	got = nil
	for _, bad := range []string{"c;?", "p;SGVsbG8=", "c;", "c;AQ==!", "c;/w==", "c;AA==", "c;SGVs\nbG8=", "c;" + strings.Repeat("YQ", 100000), "c;" + base64.StdEncoding.EncodeToString([]byte(strings.Repeat("x", maxClipboard+1)))} {
		o.feed([]byte("\x1b]52;" + bad + "\a"))
	}
	o.feed([]byte("\x1b]52;c;YmFk" + write))
	if len(got) != 1 || got[0] != "Hello" {
		t.Fatalf("got %d writes", len(got))
	}
}

func TestOSC52FocusAndParking(t *testing.T) {
	h := &CoreHold{}
	conn := &scrConn{}
	v := &ScreenView{stream: &ScreenStream{send: func(o *jsonx.Object) bool { return conn.Send(jsonx.Marshal(o)) }},
		hold: NewViewHold(func(int, int) *TakenHold { return &TakenHold{Hold: h} }, func(ScreenHold) {})}
	const write = "\x1b]52;c;SGVsbG8=\a"
	v.hold.Ask(80, 25, false)
	h.clipboard.feed([]byte("\x1b[?9001h" + write)) // old viewer
	v.Message(`{"type":"clipboard","focus":1}`)
	h.clipboard.feed([]byte(write[:8]))
	v.Message(`{"type":"clipboard","focus":0}`)
	h.clipboard.feed([]byte(write))
	v.Message(`{"type":"clipboard","focus":2}`)
	h.clipboard.feed([]byte(write[8:] + write))
	v.hold.Leave()
	h.clipboard.feed([]byte(write))
	v.hold.Ask(80, 25, false)
	h.clipboard.feed([]byte(write))
	if n, last := conn.got(); n != 1 || last != `{"type":"clipboard","focus":2,"text":"Hello"}` {
		t.Fatal(n, last)
	}
}
