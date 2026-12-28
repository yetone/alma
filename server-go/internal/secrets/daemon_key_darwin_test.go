//go:build darwin

package secrets

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
	"unsafe"
)

const (
	fakeSecClass             = 0x10
	fakeSecClassGenericPass  = 0x11
	fakeSecAttrService       = 0x12
	fakeSecAttrAccount       = 0x13
	fakeSecReturnData        = 0x14
	fakeSecMatchLimit        = 0x15
	fakeSecMatchLimitOne     = 0x16
	fakeCFBooleanTrue        = 0x17
	fakeCFDictKeyCallBacks   = 0x18
	fakeCFDictValueCallBacks = 0x19
	fakeDictHandle           = 0x100
	fakeServiceHandle        = 0x200
	fakeAccountHandle        = 0x201
	fakeResultHandle         = 0x300
	fakeErrorMessageHandle   = 0x400
)

type fakeKeychain struct {
	api *keychainAPI

	dictCallbacks [2]uintptr
	strings       []string
	setCalls      []fakeSetCall
	released      []uintptr
	query         uintptr
	status        int32
	data          []byte
	errorMessage  string
	block         chan struct{}
	blocked       chan struct{}
}

type fakeSetCall struct{ key, value uintptr }

func newFakeKeychain(status int32, data []byte) *fakeKeychain {
	f := &fakeKeychain{status: status, data: data}
	f.api = &keychainAPI{
		secClass:                fakeSecClass,
		secClassGenericPassword: fakeSecClassGenericPass,
		secAttrService:          fakeSecAttrService,
		secAttrAccount:          fakeSecAttrAccount,
		secReturnData:           fakeSecReturnData,
		secMatchLimit:           fakeSecMatchLimit,
		secMatchLimitOne:        fakeSecMatchLimitOne,
		cfBooleanTrue:           fakeCFBooleanTrue,
		cfDictKeyCallBacks:      fakeCFDictKeyCallBacks,
		cfDictValueCallBacks:    fakeCFDictValueCallBacks,
	}
	f.api.cfDictionaryCreateMutable = func(_ uintptr, _ int, keyCallBacks, valueCallBacks uintptr) uintptr {
		f.dictCallbacks = [2]uintptr{keyCallBacks, valueCallBacks}
		return fakeDictHandle
	}
	f.api.cfDictionarySetValue = func(dict, key, value uintptr) {
		f.query = dict
		f.setCalls = append(f.setCalls, fakeSetCall{key, value})
	}
	f.api.cfStringCreateWithCString = func(_ uintptr, cStr *byte, _ uint32) uintptr {
		s := cString(unsafe.Pointer(cStr))
		f.strings = append(f.strings, s)
		if len(f.strings) == 1 {
			return fakeServiceHandle
		}
		return fakeAccountHandle
	}
	f.api.secItemCopyMatching = func(query uintptr, result *uintptr) int32 {
		f.query = query
		if f.block != nil {
			close(f.blocked)
			<-f.block
		}
		if f.status == 0 && f.data != nil {
			*result = fakeResultHandle
		}
		return f.status
	}
	f.api.cfDataGetLength = func(uintptr) int { return len(f.data) }
	f.api.cfDataGetBytePtr = func(uintptr) *byte {
		if len(f.data) == 0 {
			return nil
		}
		return &f.data[0]
	}
	f.api.cfRelease = func(ref uintptr) { f.released = append(f.released, ref) }
	f.api.secCopyErrorMessage = func(int32, uintptr) uintptr {
		if f.errorMessage == "" {
			return 0
		}
		return fakeErrorMessageHandle
	}
	f.api.cfStringGetCString = func(_ uintptr, buf *byte, bufSize int, _ uint32) uint8 {
		if len(f.errorMessage)+1 > bufSize {
			return 0
		}
		copy(unsafe.Slice(buf, bufSize), append([]byte(f.errorMessage), 0))
		return 1
	}
	return f
}

func TestKeychainLookupBuildsQueryAndParsesData(t *testing.T) {
	f := newFakeKeychain(0, []byte("  test-key\n"))
	got, err := f.api.lookup("com.yetone.alma", DaemonKeyAccount)
	if err != nil {
		t.Fatalf("lookup: %v", err)
	}
	if got != "test-key" {
		t.Fatalf("lookup = %q, want test-key", got)
	}
	if f.dictCallbacks != [2]uintptr{fakeCFDictKeyCallBacks, fakeCFDictValueCallBacks} {
		t.Fatalf("dictionary callbacks = %v", f.dictCallbacks)
	}
	if len(f.strings) != 2 || f.strings[0] != "com.yetone.alma" || f.strings[1] != DaemonKeyAccount {
		t.Fatalf("encoded strings = %v", f.strings)
	}
	wantSets := []fakeSetCall{
		{fakeSecClass, fakeSecClassGenericPass},
		{fakeSecAttrService, fakeServiceHandle},
		{fakeSecAttrAccount, fakeAccountHandle},
		{fakeSecReturnData, fakeCFBooleanTrue},
		{fakeSecMatchLimit, fakeSecMatchLimitOne},
	}
	if len(f.setCalls) != len(wantSets) {
		t.Fatalf("set calls = %v, want %v", f.setCalls, wantSets)
	}
	for i := range wantSets {
		if f.setCalls[i] != wantSets[i] {
			t.Fatalf("set call %d = %v, want %v", i, f.setCalls[i], wantSets[i])
		}
	}
	if f.query != fakeDictHandle {
		t.Fatalf("query = %#x, want %#x", f.query, fakeDictHandle)
	}
	wantReleased := []uintptr{fakeResultHandle, fakeAccountHandle, fakeServiceHandle, fakeDictHandle}
	if len(f.released) != len(wantReleased) {
		t.Fatalf("released = %v, want %v", f.released, wantReleased)
	}
	for i := range wantReleased {
		if f.released[i] != wantReleased[i] {
			t.Fatalf("released[%d] = %#x, want %#x", i, f.released[i], wantReleased[i])
		}
	}
}

func TestKeychainLookupErrors(t *testing.T) {
	t.Run("not found", func(t *testing.T) {
		f := newFakeKeychain(errSecItemNotFound, nil)
		if _, err := f.api.lookup("svc", "acct"); !errors.Is(err, ErrDaemonKeyNotFound) {
			t.Fatalf("err = %v, want ErrDaemonKeyNotFound", err)
		}
	})
	for _, status := range []int32{errSecUserCanceled, errSecAuthFailed, errSecInteractionNotAllowed} {
		t.Run(fmt.Sprintf("denied %d", status), func(t *testing.T) {
			f := newFakeKeychain(status, nil)
			_, err := f.api.lookup("svc", "acct")
			if !errors.Is(err, errDaemonKeyDenied) {
				t.Fatalf("err = %v, want errDaemonKeyDenied", err)
			}
		})
	}
	t.Run("other status carries system message", func(t *testing.T) {
		f := newFakeKeychain(-34018, nil)
		f.errorMessage = "missing entitlement"
		_, err := f.api.lookup("svc", "acct")
		if err == nil || errors.Is(err, errDaemonKeyDenied) || errors.Is(err, ErrDaemonKeyNotFound) {
			t.Fatalf("err = %v", err)
		}
		if !strings.Contains(err.Error(), "missing entitlement") || !strings.Contains(err.Error(), "-34018") {
			t.Fatalf("err = %v, want system message and status", err)
		}
	})
	for name, data := range map[string][]byte{
		"nil result": nil,
		"empty data": {},
		"whitespace": []byte(" \n\t"),
	} {
		t.Run(name, func(t *testing.T) {
			f := newFakeKeychain(0, data)
			if _, err := f.api.lookup("svc", "acct"); !errors.Is(err, ErrDaemonKeyNotFound) {
				t.Fatalf("err = %v, want ErrDaemonKeyNotFound", err)
			}
		})
	}
}

func TestPlatformLookupDaemonKeyFallback(t *testing.T) {
	origInProcess, origCLI := keychainLookup, securityCLILookup
	t.Cleanup(func() {
		keychainLookup, securityCLILookup = origInProcess, origCLI
	})

	cases := []struct {
		name      string
		inProcess func(context.Context, string, string) (string, error)
		cli       func(context.Context, string, string) (string, error)
		want      string
		wantErr   error
		wantCLI   bool
	}{
		{
			name:      "in-process success skips CLI",
			inProcess: func(context.Context, string, string) (string, error) { return "key", nil },
			cli:       func(context.Context, string, string) (string, error) { t.Fatal("CLI called"); return "", nil },
			want:      "key",
		},
		{
			name:      "not found falls back to CLI",
			inProcess: func(context.Context, string, string) (string, error) { return "", ErrDaemonKeyNotFound },
			cli:       func(context.Context, string, string) (string, error) { return "cli-key", nil },
			want:      "cli-key",
			wantCLI:   true,
		},
		{
			name:      "both not found",
			inProcess: func(context.Context, string, string) (string, error) { return "", ErrDaemonKeyNotFound },
			cli:       func(context.Context, string, string) (string, error) { return "", ErrDaemonKeyNotFound },
			wantErr:   ErrDaemonKeyNotFound,
			wantCLI:   true,
		},
		{
			name:      "framework failure falls back to CLI",
			inProcess: func(context.Context, string, string) (string, error) { return "", errors.New("framework unavailable") },
			cli:       func(context.Context, string, string) (string, error) { return "cli-key", nil },
			want:      "cli-key",
			wantCLI:   true,
		},
		{
			name:      "framework failure keeps its error when CLI finds nothing",
			inProcess: func(context.Context, string, string) (string, error) { return "", errors.New("framework unavailable") },
			cli:       func(context.Context, string, string) (string, error) { return "", ErrDaemonKeyNotFound },
			wantErr:   errors.New("framework unavailable"),
			wantCLI:   true,
		},
		{
			name: "denied does not fall back",
			inProcess: func(context.Context, string, string) (string, error) {
				return "", fmt.Errorf("denied: %w", errDaemonKeyDenied)
			},
			cli:     func(context.Context, string, string) (string, error) { t.Fatal("CLI called"); return "", nil },
			wantErr: errDaemonKeyDenied,
		},
		{
			name:      "deadline does not fall back",
			inProcess: func(context.Context, string, string) (string, error) { return "", context.DeadlineExceeded },
			cli:       func(context.Context, string, string) (string, error) { t.Fatal("CLI called"); return "", nil },
			wantErr:   context.DeadlineExceeded,
		},
		{
			name:      "cancel does not fall back",
			inProcess: func(context.Context, string, string) (string, error) { return "", context.Canceled },
			cli:       func(context.Context, string, string) (string, error) { t.Fatal("CLI called"); return "", nil },
			wantErr:   context.Canceled,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cliCalled := false
			keychainLookup = tc.inProcess
			securityCLILookup = func(ctx context.Context, service, account string) (string, error) {
				cliCalled = true
				return tc.cli(ctx, service, account)
			}
			got, err := platformLookupDaemonKey(context.Background(), "svc", "acct")
			if cliCalled != tc.wantCLI {
				t.Fatalf("CLI called = %v, want %v", cliCalled, tc.wantCLI)
			}
			if tc.wantErr != nil {
				if err == nil {
					t.Fatalf("err = nil, want %v", tc.wantErr)
				}
				if errors.Is(tc.wantErr, errDaemonKeyDenied) {
					if !errors.Is(err, errDaemonKeyDenied) {
						t.Fatalf("err = %v, want errDaemonKeyDenied", err)
					}
				} else if !errors.Is(err, tc.wantErr) && err.Error() != tc.wantErr.Error() {
					t.Fatalf("err = %v, want %v", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("err = %v", err)
			}
			if got != tc.want {
				t.Fatalf("got = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestLookupDaemonKeyInProcessContext(t *testing.T) {
	origKeychain := keychain
	t.Cleanup(func() { keychain = origKeychain })

	t.Run("deadline returns while the framework call is blocked", func(t *testing.T) {
		f := newFakeKeychain(0, []byte("key"))
		f.block = make(chan struct{})
		f.blocked = make(chan struct{})
		keychain = func() *keychainAPI { return f.api }

		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		defer cancel()
		_, err := lookupDaemonKeyInProcess(ctx, "svc", "acct")
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("err = %v, want DeadlineExceeded", err)
		}
		select {
		case <-f.blocked:
		case <-time.After(time.Second):
			t.Fatal("framework call never started")
		}
		close(f.block)
	})

	t.Run("canceled context does not call the framework", func(t *testing.T) {
		keychain = func() *keychainAPI { t.Fatal("keychain called"); return nil }
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := lookupDaemonKeyInProcess(ctx, "svc", "acct"); !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want Canceled", err)
		}
	})

	t.Run("load error is returned", func(t *testing.T) {
		keychain = func() *keychainAPI { return &keychainAPI{err: errors.New("no framework")} }
		if _, err := lookupDaemonKeyInProcess(context.Background(), "svc", "acct"); err == nil || !strings.Contains(err.Error(), "no framework") {
			t.Fatalf("err = %v", err)
		}
	})
}

func TestKeychainFrameworkLoadsOnDarwin(t *testing.T) {
	api := loadKeychainAPI()
	if api.err != nil {
		t.Fatalf("loadKeychainAPI: %v", api.err)
	}
	for name, v := range map[string]uintptr{
		"kSecClass":                       api.secClass,
		"kSecClassGenericPassword":        api.secClassGenericPassword,
		"kSecAttrService":                 api.secAttrService,
		"kSecAttrAccount":                 api.secAttrAccount,
		"kSecReturnData":                  api.secReturnData,
		"kSecMatchLimit":                  api.secMatchLimit,
		"kSecMatchLimitOne":               api.secMatchLimitOne,
		"kCFBooleanTrue":                  api.cfBooleanTrue,
		"kCFTypeDictionaryKeyCallBacks":   api.cfDictKeyCallBacks,
		"kCFTypeDictionaryValueCallBacks": api.cfDictValueCallBacks,
	} {
		if v == 0 {
			t.Fatalf("%s resolved to 0", name)
		}
	}
	svc := "com.yetone.alma.test-nonexistent-" + strconv.Itoa(os.Getpid())
	if _, err := api.lookup(svc, "test"); !errors.Is(err, ErrDaemonKeyNotFound) {
		t.Fatalf("lookup missing item: %v, want ErrDaemonKeyNotFound", err)
	}
}

func TestPlatformLookupMissingItemOnDarwin(t *testing.T) {
	svc := "com.yetone.alma.test-nonexistent-" + strconv.Itoa(os.Getpid())
	if _, err := platformLookupDaemonKey(context.Background(), svc, "test"); !errors.Is(err, ErrDaemonKeyNotFound) {
		t.Fatalf("platformLookupDaemonKey missing item: %v, want ErrDaemonKeyNotFound", err)
	}
}
