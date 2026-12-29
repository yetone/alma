package lead

import "testing"

// Reported by marquitzvitolas999 on GitHub (#502): herdr's task errors wrap
// the command in Markdown inline code (`alma herdr read --pane hc:t3`), so
// the pane id ends at the closing backtick as well as at whitespace.
func TestPaneInMsgStopsAtBacktick(t *testing.T) {
	for _, tc := range []struct {
		name, msg, want string
	}{
		{
			name: "read hint",
			msg:  "Look at that chat (`alma herdr read --pane hc:t3`): the task may still be sitting in its input box",
			want: "hc:t3",
		},
		{
			name: "card hint",
			msg:  "hc:t3 is in the middle of a turn, so it can't take a task now. To only show the user where it is, run `alma herdr card --pane hc:t3` (its card, nothing sent)",
			want: "hc:t3",
		},
		{
			name: "plain id before whitespace",
			msg:  "`alma herdr answer --pane hc:t12 --option 1`",
			want: "hc:t12",
		},
		{
			name: "no pane mentioned",
			msg:  "herdr is not running",
			want: "",
		},
	} {
		got := ""
		if m := paneInMsg.FindStringSubmatch(tc.msg); len(m) > 1 {
			got = m[1]
		}
		if got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}
