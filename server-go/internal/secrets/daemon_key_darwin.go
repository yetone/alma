//go:build darwin

package secrets

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
)

// The daemon reads the safeStorage key that desktop-native wrote with
// mygo.Secrets. Reading it through /usr/bin/security made macOS show the
// prompt as "security" and record "Always Allow" for that CLI instead of
// Alma, so it asked again on every launch (GitHub: yetone/alma#126). Read
// the same generic password in-process with Security.framework, as
// desktop-native does, and keep the CLI only as a fallback.
//
// The server has no cgo, so the framework is called through purego.

const (
	errSecItemNotFound          = -25300
	errSecUserCanceled          = -128
	errSecAuthFailed            = -25293
	errSecInteractionNotAllowed = -25308
	kCFStringEncodingUTF8       = 0x08000100
)

// keychainAPI is the Security.framework / CoreFoundation surface the lookup
// needs. Tests replace the function fields.
type keychainAPI struct {
	err error

	secItemCopyMatching func(query uintptr, result *uintptr) int32
	secCopyErrorMessage func(status int32, reserved uintptr) uintptr

	cfDictionaryCreateMutable func(allocator uintptr, capacity int, keyCallBacks, valueCallBacks uintptr) uintptr
	cfDictionarySetValue      func(dict, key, value uintptr)
	cfStringCreateWithCString func(allocator uintptr, cStr *byte, encoding uint32) uintptr
	cfDataGetBytePtr          func(data uintptr) *byte
	cfDataGetLength           func(data uintptr) int
	cfStringGetCString        func(str uintptr, buf *byte, bufSize int, encoding uint32) uint8
	cfRelease                 func(cf uintptr)

	secClass, secClassGenericPassword uintptr
	secAttrService, secAttrAccount    uintptr
	secReturnData, secMatchLimit      uintptr
	secMatchLimitOne                  uintptr
	cfBooleanTrue                     uintptr
	cfDictKeyCallBacks                uintptr
	cfDictValueCallBacks              uintptr
}

// keychain loads the framework once. Tests replace it with a fake.
var keychain = sync.OnceValue(loadKeychainAPI)

// keychainLookup and securityCLILookup are variables so tests can exercise
// the fallback without touching the real Keychain or spawning security.
var (
	keychainLookup    = lookupDaemonKeyInProcess
	securityCLILookup = securityCLILookupDaemonKey
)

func loadKeychainAPI() *keychainAPI {
	api := &keychainAPI{}
	defer func() {
		if r := recover(); r != nil {
			api.err = fmt.Errorf("keychain: %v", r)
		}
	}()
	sec, err := purego.Dlopen("/System/Library/Frameworks/Security.framework/Security", purego.RTLD_GLOBAL|purego.RTLD_NOW)
	if err != nil {
		api.err = fmt.Errorf("keychain: load Security.framework: %w", err)
		return api
	}
	cf, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_GLOBAL|purego.RTLD_NOW)
	if err != nil {
		api.err = fmt.Errorf("keychain: load CoreFoundation.framework: %w", err)
		return api
	}
	sym := func(lib uintptr, name string) uintptr {
		p, err := purego.Dlsym(lib, name)
		if err != nil || p == 0 {
			panic(fmt.Sprintf("missing symbol %s: %v", name, err))
		}
		return p
	}
	secItemCopyMatching := sym(sec, "SecItemCopyMatching")
	api.secItemCopyMatching = func(query uintptr, result *uintptr) int32 {
		r, _, _ := purego.SyscallN(secItemCopyMatching, query, uintptr(unsafe.Pointer(result)))
		return int32(uint32(r))
	}
	secCopyErrorMessage := sym(sec, "SecCopyErrorMessageString")
	api.secCopyErrorMessage = func(status int32, reserved uintptr) uintptr {
		r, _, _ := purego.SyscallN(secCopyErrorMessage, uintptr(uint32(status)), reserved)
		return r
	}
	cfDictionaryCreateMutable := sym(cf, "CFDictionaryCreateMutable")
	api.cfDictionaryCreateMutable = func(allocator uintptr, capacity int, keyCallBacks, valueCallBacks uintptr) uintptr {
		r, _, _ := purego.SyscallN(cfDictionaryCreateMutable, allocator, uintptr(capacity), keyCallBacks, valueCallBacks)
		return r
	}
	cfDictionarySetValue := sym(cf, "CFDictionarySetValue")
	api.cfDictionarySetValue = func(dict, key, value uintptr) {
		purego.SyscallN(cfDictionarySetValue, dict, key, value)
	}
	cfStringCreateWithCString := sym(cf, "CFStringCreateWithCString")
	api.cfStringCreateWithCString = func(allocator uintptr, cStr *byte, encoding uint32) uintptr {
		r, _, _ := purego.SyscallN(cfStringCreateWithCString, allocator, uintptr(unsafe.Pointer(cStr)), uintptr(encoding))
		return r
	}
	cfDataGetBytePtr := sym(cf, "CFDataGetBytePtr")
	api.cfDataGetBytePtr = func(data uintptr) *byte {
		r, _, _ := purego.SyscallN(cfDataGetBytePtr, data)
		return (*byte)(ptrOf(r))
	}
	cfDataGetLength := sym(cf, "CFDataGetLength")
	api.cfDataGetLength = func(data uintptr) int {
		r, _, _ := purego.SyscallN(cfDataGetLength, data)
		return int(r)
	}
	cfStringGetCString := sym(cf, "CFStringGetCString")
	api.cfStringGetCString = func(str uintptr, buf *byte, bufSize int, encoding uint32) uint8 {
		r, _, _ := purego.SyscallN(cfStringGetCString, str, uintptr(unsafe.Pointer(buf)), uintptr(bufSize), uintptr(encoding))
		return uint8(r)
	}
	cfRelease := sym(cf, "CFRelease")
	api.cfRelease = func(ref uintptr) {
		if ref != 0 {
			purego.SyscallN(cfRelease, ref)
		}
	}

	api.secClass = constString(sec, "kSecClass")
	api.secClassGenericPassword = constString(sec, "kSecClassGenericPassword")
	api.secAttrService = constString(sec, "kSecAttrService")
	api.secAttrAccount = constString(sec, "kSecAttrAccount")
	api.secReturnData = constString(sec, "kSecReturnData")
	api.secMatchLimit = constString(sec, "kSecMatchLimit")
	api.secMatchLimitOne = constString(sec, "kSecMatchLimitOne")
	api.cfBooleanTrue = constString(cf, "kCFBooleanTrue")
	api.cfDictKeyCallBacks = sym(cf, "kCFTypeDictionaryKeyCallBacks")
	api.cfDictValueCallBacks = sym(cf, "kCFTypeDictionaryValueCallBacks")
	return api
}

// constString reads an exported CFStringRef/CFBooleanRef constant: the
// symbol is a global variable holding the object pointer.
func constString(lib uintptr, name string) uintptr {
	p, err := purego.Dlsym(lib, name)
	if err != nil || p == 0 {
		panic(fmt.Sprintf("missing constant %s: %v", name, err))
	}
	return **(**uintptr)(unsafe.Pointer(&p))
}

func ptrOf(p uintptr) unsafe.Pointer { return *(*unsafe.Pointer)(unsafe.Pointer(&p)) }

func cString(p unsafe.Pointer) string {
	n := 0
	for *(*byte)(unsafe.Add(p, n)) != 0 {
		n++
	}
	return string(unsafe.Slice((*byte)(p), n))
}

// lookup reads the generic password with SecItemCopyMatching.
func (k *keychainAPI) lookup(service, account string) (string, error) {
	if k.err != nil {
		return "", k.err
	}
	if k.cfDictionaryCreateMutable == nil || k.cfDictionarySetValue == nil || k.secItemCopyMatching == nil ||
		k.cfRelease == nil || k.cfDataGetLength == nil || k.cfDataGetBytePtr == nil {
		return "", errors.New("keychain: Security framework unavailable")
	}
	dict := k.cfDictionaryCreateMutable(0, 0, k.cfDictKeyCallBacks, k.cfDictValueCallBacks)
	if dict == 0 {
		return "", errors.New("keychain: cannot create query dictionary")
	}
	defer k.cfRelease(dict)

	svc := k.cfString(service)
	if svc == 0 {
		return "", fmt.Errorf("keychain: cannot encode service %q", service)
	}
	defer k.cfRelease(svc)
	acct := k.cfString(account)
	if acct == 0 {
		return "", fmt.Errorf("keychain: cannot encode account %q", account)
	}
	defer k.cfRelease(acct)

	k.cfDictionarySetValue(dict, k.secClass, k.secClassGenericPassword)
	k.cfDictionarySetValue(dict, k.secAttrService, svc)
	k.cfDictionarySetValue(dict, k.secAttrAccount, acct)
	k.cfDictionarySetValue(dict, k.secReturnData, k.cfBooleanTrue)
	k.cfDictionarySetValue(dict, k.secMatchLimit, k.secMatchLimitOne)

	var result uintptr
	status := k.secItemCopyMatching(dict, &result)
	if status != 0 {
		return "", k.statusError("read", status)
	}
	if result == 0 {
		return "", ErrDaemonKeyNotFound
	}
	defer k.cfRelease(result)
	n := k.cfDataGetLength(result)
	if n <= 0 {
		return "", ErrDaemonKeyNotFound
	}
	p := k.cfDataGetBytePtr(result)
	if p == nil {
		return "", ErrDaemonKeyNotFound
	}
	val := strings.TrimSpace(string(unsafe.Slice(p, n)))
	if val == "" {
		return "", ErrDaemonKeyNotFound
	}
	return val, nil
}

func (k *keychainAPI) cfString(s string) uintptr {
	if k.cfStringCreateWithCString == nil {
		return 0
	}
	b := append([]byte(s), 0)
	p := k.cfStringCreateWithCString(0, &b[0], kCFStringEncodingUTF8)
	runtime.KeepAlive(b)
	return p
}

func (k *keychainAPI) statusError(op string, status int32) error {
	switch status {
	case errSecItemNotFound:
		return ErrDaemonKeyNotFound
	case errSecUserCanceled, errSecAuthFailed, errSecInteractionNotAllowed:
		return fmt.Errorf("keychain: %s: access denied (OSStatus %d): %w", op, status, errDaemonKeyDenied)
	}
	msg := ""
	if k.secCopyErrorMessage != nil && k.cfStringGetCString != nil && k.cfRelease != nil {
		if str := k.secCopyErrorMessage(status, 0); str != 0 {
			defer k.cfRelease(str)
			var buf [256]byte
			if k.cfStringGetCString(str, &buf[0], len(buf), kCFStringEncodingUTF8) != 0 {
				msg = cString(unsafe.Pointer(&buf[0]))
			}
		}
	}
	if msg == "" {
		msg = "unknown error"
	}
	return fmt.Errorf("keychain: %s: %s (OSStatus %d)", op, msg, status)
}

// lookupDaemonKeyInProcess runs the framework lookup with the caller's
// deadline. SecItemCopyMatching can wait on a Keychain prompt and cannot be
// cancelled, so the call runs in a goroutine; a timed-out call finishes on
// its own when the prompt is answered.
func lookupDaemonKeyInProcess(ctx context.Context, service, account string) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	api := keychain()
	if api.err != nil {
		return "", api.err
	}
	type result struct {
		val string
		err error
	}
	ch := make(chan result, 1)
	go func() {
		defer func() {
			if r := recover(); r != nil {
				ch <- result{err: fmt.Errorf("keychain: %v", r)}
			}
		}()
		val, err := api.lookup(service, account)
		ch <- result{val, err}
	}()
	select {
	case r := <-ch:
		return r.val, r.err
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

// platformLookupDaemonKey reads the generic password in-process, falling
// back to /usr/bin/security when the framework cannot answer.
func platformLookupDaemonKey(ctx context.Context, service, account string) (string, error) {
	val, err := keychainLookup(ctx, service, account)
	if err == nil {
		return val, nil
	}
	if errors.Is(err, errDaemonKeyDenied) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return "", err
	}
	if !errors.Is(err, ErrDaemonKeyNotFound) {
		log.Printf("[secrets] keychain lookup %q/%q: Security.framework failed (%v); falling back to /usr/bin/security", service, account, err)
	}
	val, cliErr := securityCLILookup(ctx, service, account)
	if cliErr == nil {
		return val, nil
	}
	if errors.Is(cliErr, ErrDaemonKeyNotFound) && !errors.Is(err, ErrDaemonKeyNotFound) {
		return "", err
	}
	return "", cliErr
}

// securityCLILookupDaemonKey is the old /usr/bin/security path, kept as a
// fallback when Security.framework cannot answer.
func securityCLILookupDaemonKey(ctx context.Context, service, account string) (string, error) {
	cmd := exec.CommandContext(ctx, "/usr/bin/security", "find-generic-password", "-w", "-s", service, "-a", account)
	out, err := cmd.Output()
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) && ee.ExitCode() == 44 { // errSecItemNotFound
			return "", ErrDaemonKeyNotFound
		}
		return "", fmt.Errorf("keychain lookup %q/%q: %w", service, account, err)
	}
	val := strings.TrimSpace(string(out))
	if val == "" {
		return "", ErrDaemonKeyNotFound
	}
	return val, nil
}

func platformFallbackDaemonKey(string) (string, error) {
	return "", ErrDaemonKeyNotFound
}
