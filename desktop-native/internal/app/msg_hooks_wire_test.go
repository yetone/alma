package app

import (
	"testing"

	"github.com/egoist/mygo"
	"github.com/yetone/alma/desktop-native/internal/api"
)

// TestMsgLightboxHookKeepsNormalImagesInline ensures a native window does not
// consume a regular image click while its asynchronous viewer may be absent.
// The inline lightbox is the reliable preview path for chat and composer
// images. Annotation still uses the dedicated window.
func TestMsgLightboxHookKeepsNormalImagesInline(t *testing.T) {
	a := New()
	a.win = &mygo.Window{}
	if msgOpenLightboxWindow == nil {
		t.Fatal("image viewer hook is not wired")
	}
	if msgOpenLightboxWindow(a, []api.GwImage{{URL: "data:image/png;base64,YQ=="}}, 0, false) {
		t.Fatal("regular image click was claimed by the secondary viewer")
	}
}
