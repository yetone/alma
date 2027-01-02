package turntools

import (
	"fmt"
	"testing"
)

func TestMacVersionUnsupported(t *testing.T) {
	for _, tc := range []struct {
		version string
		want    bool
	}{{"12.7.6", true}, {"11.0", true}, {"13.0", false}, {"15.4.1", false}, {"", false}} {
		b := []byte(fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict><key>ProductBuildVersion</key><string>21G115</string><key>ProductVersion</key><string>%s</string></dict></plist>`, tc.version))
		if got := macVersionUnsupported(b); got != tc.want {
			t.Errorf("%q: got %v, want %v", tc.version, got, tc.want)
		}
	}
}
