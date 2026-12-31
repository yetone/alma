//go:build darwin

package app

import (
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/yetone/alma/desktop-native/internal/herdr"
)

// Fit to phone screen moves the Mac's front window onto the phone's
// display by Accessibility: without it, macOS's request comes up.
func init() {
	herdr.SlVDAskAccessibility = func() {
		permLoad()
		permAXPrompt()
	}
	// The request alone, no System Settings over the Mac's screen: whoever
	// asked is at the phone.
	slAskScreen = func() {
		permLoad()
		if permCGRequest != nil && !permScreenGranted() {
			permCGRequest()
		}
	}
}

// The macOS TCC calls platformPermissions.ts makes through Electron:
// isTrustedAccessibilityClient is AXIsProcessTrusted(WithOptions), and
// getMediaAccessStatus('screen') / askForMediaAccess('screen') are
// CoreGraphics' screen-capture preflight and request.

var permOnce sync.Once
var (
	permAXTrusted            func() bool
	permAXTrustedWithOptions func(dict uintptr) bool
	permCGPreflight          func() bool
	permCGRequest            func() bool
	permCFDictionaryCreate   func(alloc uintptr, keys, values unsafe.Pointer, n int, kcb, vcb uintptr) uintptr
	permCFRelease            func(uintptr)
	permPromptKey            uintptr // kAXTrustedCheckOptionPrompt
	permTrue                 uintptr // kCFBooleanTrue
	permKeyCB, permValueCB   uintptr // kCFTypeDictionary{Key,Value}CallBacks
)

func permLoad() {
	permOnce.Do(func() {
		const rt = purego.RTLD_GLOBAL | purego.RTLD_NOW
		if as, err := purego.Dlopen("/System/Library/Frameworks/ApplicationServices.framework/ApplicationServices", rt); err == nil {
			purego.RegisterLibFunc(&permAXTrusted, as, "AXIsProcessTrusted")
			purego.RegisterLibFunc(&permAXTrustedWithOptions, as, "AXIsProcessTrustedWithOptions")
			if p, err := purego.Dlsym(as, "kAXTrustedCheckOptionPrompt"); err == nil {
				permPromptKey = **(**uintptr)(unsafe.Pointer(&p))
			}
		}
		if cg, err := purego.Dlopen("/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics", rt); err == nil {
			if _, err := purego.Dlsym(cg, "CGPreflightScreenCaptureAccess"); err == nil {
				purego.RegisterLibFunc(&permCGPreflight, cg, "CGPreflightScreenCaptureAccess")
				purego.RegisterLibFunc(&permCGRequest, cg, "CGRequestScreenCaptureAccess")
			}
		}
		if cf, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", rt); err == nil {
			purego.RegisterLibFunc(&permCFDictionaryCreate, cf, "CFDictionaryCreate")
			purego.RegisterLibFunc(&permCFRelease, cf, "CFRelease")
			if p, err := purego.Dlsym(cf, "kCFBooleanTrue"); err == nil {
				permTrue = **(**uintptr)(unsafe.Pointer(&p))
			}
			permKeyCB, _ = purego.Dlsym(cf, "kCFTypeDictionaryKeyCallBacks")
			permValueCB, _ = purego.Dlsym(cf, "kCFTypeDictionaryValueCallBacks")
		}
	})
}

func permAccessibilityGranted() bool {
	permLoad()
	return permAXTrusted != nil && permAXTrusted()
}

func permScreenGranted() bool {
	permLoad()
	return permCGPreflight != nil && permCGPreflight()
}

// permProbeOS is getPlatformPermissions() on macOS.
func permProbeOS() permPlatform {
	return permPlatform{platform: "darwin", supported: true, items: []permItem{
		{key: "accessibility", granted: permAccessibilityGranted(), required: true},
		{key: "screen_recording", granted: permScreenGranted(), required: true},
	}}
}

// permRequestOS is the permissions:request handler: register Alma in TCC
// (the system prompt), then deeplink the Privacy pane. The Permiso-style
// drag overlay over System Settings is gwmPermAfterRequest
// (gwmine_permission.go), chained onto permRequest.
func permRequestOS(key string) {
	permLoad()
	switch key {
	case "accessibility":
		if permAccessibilityGranted() {
			return
		}
		permAXPrompt()
		openExternal(permPrivacyPaneURL("Privacy_Accessibility"))
	case "screen_recording":
		if permScreenGranted() {
			return
		}
		if permCGRequest != nil {
			permCGRequest()
		}
		openExternal(permPrivacyPaneURL("Privacy_ScreenCapture"))
	}
}

// permAXPrompt is isTrustedAccessibilityClient(true):
// AXIsProcessTrustedWithOptions({kAXTrustedCheckOptionPrompt: true}).
func permAXPrompt() {
	if permAXTrustedWithOptions == nil || permCFDictionaryCreate == nil || permPromptKey == 0 || permTrue == 0 {
		return
	}
	keys := [1]uintptr{permPromptKey}
	vals := [1]uintptr{permTrue}
	d := permCFDictionaryCreate(0, unsafe.Pointer(&keys[0]), unsafe.Pointer(&vals[0]), 1, permKeyCB, permValueCB)
	if d == 0 {
		return
	}
	permAXTrustedWithOptions(d)
	permCFRelease(d)
}
