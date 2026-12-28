package threadshttp

import (
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

func TestACPAccountOf(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want string
	}{
		{`{}`, ""},
		{`{"acpAccountId":""}`, ""},
		{`{"acpAccountId":"  "}`, ""},
		{`{"acpAccountId":"a1b2c3d4"}`, "a1b2c3d4"},
		{`{"acpAccountId":"  work1  "}`, "work1"},
		{`{"acpAccountId":123}`, ""},
	} {
		v, err := jsonx.Parse([]byte(tc.raw))
		if err != nil {
			t.Fatal(err)
		}
		if got := acpAccountOf(v); got != tc.want {
			t.Errorf("acpAccountOf(%s) = %q, want %q", tc.raw, got, tc.want)
		}
	}
}
