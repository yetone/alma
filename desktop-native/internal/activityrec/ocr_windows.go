//go:build windows

package activityrec

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Pure-Go WinRT COM bindings for Windows.Media.Ocr (CGO_ENABLED=0, works on
// windows/amd64 and windows/arm64 with zero external binaries or PowerShell).

var (
	combaseDLL                    = windows.NewLazySystemDLL("combase.dll")
	procRoInitialize              = combaseDLL.NewProc("RoInitialize")
	procRoUninitialize            = combaseDLL.NewProc("RoUninitialize")
	procRoGetActivationFactory    = combaseDLL.NewProc("RoGetActivationFactory")
	procWindowsCreateString       = combaseDLL.NewProc("WindowsCreateString")
	procWindowsDeleteString       = combaseDLL.NewProc("WindowsDeleteString")
	procWindowsGetStringRawBuffer = combaseDLL.NewProc("WindowsGetStringRawBuffer")

	// Verified WinRT interface IIDs (Windows 10/11 SDK metadata).
	iidIOcrEngineStatics      = windows.GUID{Data1: 0x5bffa85a, Data2: 0x3384, Data3: 0x3540, Data4: [8]byte{0x99, 0x40, 0x69, 0x91, 0x20, 0xd4, 0x28, 0xa8}}
	iidILanguageFactory       = windows.GUID{Data1: 0x9b0252ac, Data2: 0x0c27, Data3: 0x44f8, Data4: [8]byte{0xb7, 0x92, 0x97, 0x93, 0xfb, 0x66, 0xc6, 0x3e}}
	iidIBufferFactory         = windows.GUID{Data1: 0x71af914d, Data2: 0xc10f, Data3: 0x484b, Data4: [8]byte{0xbc, 0x50, 0x14, 0xbc, 0x62, 0x3b, 0x3a, 0x27}}
	iidIBufferByteAccess      = windows.GUID{Data1: 0x905a0fef, Data2: 0xbc53, Data3: 0x11df, Data4: [8]byte{0x8c, 0x49, 0x00, 0x1e, 0x4f, 0xc6, 0x86, 0xda}}
	iidISoftwareBitmapStatics = windows.GUID{Data1: 0xdf0385db, Data2: 0x672f, Data3: 0x4a9d, Data4: [8]byte{0x80, 0x6e, 0xc2, 0x44, 0x2f, 0x34, 0x3e, 0x86}}
	iidIAsyncInfo             = windows.GUID{Data1: 0x00000036, Data2: 0x0000, Data3: 0x0000, Data4: [8]byte{0xc0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46}}
	iidIClosable              = windows.GUID{Data1: 0x30d5a829, Data2: 0x7fa4, Data3: 0x4026, Data4: [8]byte{0x83, 0xbb, 0xd7, 0x5b, 0xae, 0x4e, 0xa9, 0x9e}}
)

const (
	roInitMultithreaded = 1
	rpcEChangedMode     = 0x80010106

	bitmapPixelFormatBgra8 = 87
	bitmapAlphaModeIgnore  = 2
	asyncStatusStarted     = 0
	asyncStatusCompleted   = 1
	asyncStatusCanceled    = 2
	asyncStatusError       = 3

	// Vtable slots: IUnknown (0..2), IInspectable (3..5), interface methods (6+).
	slotQueryInterface = 0
	slotRelease        = 2

	slotOcrStaticsGetMaxImageDimension            = 6
	slotOcrStaticsGetAvailableRecognizerLanguages = 7
	slotOcrStaticsTryCreateFromLanguage           = 9
	slotOcrStaticsTryCreateFromUserProfileLangs   = 10

	slotOcrEngineRecognizeAsync        = 6
	slotOcrEngineGetRecognizerLanguage = 7

	slotOcrResultGetLines = 6
	slotOcrResultGetText  = 8

	slotOcrLineGetWords = 6
	slotOcrLineGetText  = 7

	slotOcrWordGetText = 7

	slotVectorViewGetAt   = 6
	slotVectorViewGetSize = 7

	slotLanguageFactoryCreate = 6
	slotLanguageGetTag        = 6

	slotBufferFactoryCreate = 6
	slotBufferPutLength     = 8
	slotBufferByteAccessBuf = 3 // inherits IUnknown only

	slotSoftwareBitmapCreateCopyWithAlphaFromBuffer = 10

	slotAsyncInfoGetStatus    = 7
	slotAsyncInfoGetErrorCode = 8
	slotAsyncInfoCancel       = 9
	slotAsyncInfoClose        = 10

	slotAsyncOpGetResults = 8
	slotClosableClose     = 6
)

func winOcrSupported() bool { return true }

// ptrFromAddr converts a native COM address (outside Go's heap) to
// unsafe.Pointer without tripping go vet's unsafeptr check.
func ptrFromAddr(p uintptr) unsafe.Pointer {
	return *(*unsafe.Pointer)(unsafe.Pointer(&p))
}

// comCall invokes method slot on COM interface pointer obj.
//
//go:uintptrescapes
func comCall(obj uintptr, slot int, args ...uintptr) uintptr {
	vtbl := *(*uintptr)(ptrFromAddr(obj))
	fn := *(*uintptr)(unsafe.Add(ptrFromAddr(vtbl), uintptr(slot)*unsafe.Sizeof(uintptr(0))))
	var a [10]uintptr
	a[0] = obj
	n := copy(a[1:], args)
	r, _, _ := syscall.SyscallN(fn, a[:n+1]...)
	return r
}

func hrFailed(hr uintptr) bool { return int32(uint32(hr)) < 0 }

func hrErr(op string, hr uintptr) error {
	return fmt.Errorf("%s failed (HRESULT 0x%08x)", op, uint32(hr))
}

func comRelease(obj uintptr) {
	if obj != 0 {
		comCall(obj, slotRelease)
	}
}

func comQueryInterface(obj uintptr, iid *windows.GUID) (uintptr, error) {
	if obj == 0 {
		return 0, errors.New("QueryInterface on nil COM object")
	}
	var out uintptr
	hr := comCall(obj, slotQueryInterface, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&out)))
	if hrFailed(hr) {
		return 0, hrErr("QueryInterface", hr)
	}
	return out, nil
}

func comCloseAndRelease(obj uintptr) {
	if obj == 0 {
		return
	}
	if closable, err := comQueryInterface(obj, &iidIClosable); err == nil && closable != 0 {
		comCall(closable, slotClosableClose)
		comRelease(closable)
	}
	comRelease(obj)
}

func createHString(s string) (uintptr, error) {
	if s == "" {
		return 0, nil
	}
	u16 := utf16.Encode([]rune(s))
	var h uintptr
	hr, _, _ := procWindowsCreateString.Call(
		uintptr(unsafe.Pointer(&u16[0])),
		uintptr(len(u16)),
		uintptr(unsafe.Pointer(&h)),
	)
	if hrFailed(hr) {
		return 0, hrErr("WindowsCreateString", hr)
	}
	return h, nil
}

func deleteHString(h uintptr) {
	if h != 0 {
		procWindowsDeleteString.Call(h)
	}
}

func hstringToGo(h uintptr) string {
	if h == 0 {
		return ""
	}
	var length uint32
	raw, _, _ := procWindowsGetStringRawBuffer.Call(h, uintptr(unsafe.Pointer(&length)))
	if raw == 0 || length == 0 {
		return ""
	}
	u16 := unsafe.Slice((*uint16)(ptrFromAddr(raw)), int(length))
	return windows.UTF16ToString(u16)
}

func roGetActivationFactory(className string, iid *windows.GUID) (uintptr, error) {
	hClass, err := createHString(className)
	if err != nil {
		return 0, err
	}
	defer deleteHString(hClass)
	var factory uintptr
	hr, _, _ := procRoGetActivationFactory.Call(
		hClass,
		uintptr(unsafe.Pointer(iid)),
		uintptr(unsafe.Pointer(&factory)),
	)
	if hrFailed(hr) {
		return 0, hrErr("RoGetActivationFactory("+className+")", hr)
	}
	if factory == 0 {
		return 0, fmt.Errorf("RoGetActivationFactory(%s) returned nil", className)
	}
	return factory, nil
}

func combaseReady() error {
	for _, p := range []*windows.LazyProc{
		procRoInitialize,
		procRoUninitialize,
		procRoGetActivationFactory,
		procWindowsCreateString,
		procWindowsDeleteString,
		procWindowsGetStringRawBuffer,
	} {
		if err := p.Find(); err != nil {
			return fmt.Errorf("combase.dll unavailable: %w", err)
		}
	}
	return nil
}

// winOcrRunner owns a single dedicated MTA WinRT worker thread that caches
// the Windows.Media.Ocr.OcrEngine instance across snapshots and releases all
// COM state deterministically on Close.
type winOcrRunner struct {
	logf      func(string, ...any)
	reqs      chan winOcrReq
	closedCh  chan struct{}
	done      chan struct{}
	closeOnce sync.Once
}

type winOcrReqKind int

const (
	winOcrReqInit winOcrReqKind = iota
	winOcrReqRecognize
)

type winOcrReq struct {
	kind  winOcrReqKind
	ctx   context.Context
	langs string
	img   *bitmap
	resp  chan winOcrResp
}

type winOcrResp struct {
	sel  winOCRLangSelection
	text string
	err  error
}

func newWinOcrRunner(logf func(string, ...any)) *winOcrRunner {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	w := &winOcrRunner{
		logf:     logf,
		reqs:     make(chan winOcrReq, 4),
		closedCh: make(chan struct{}),
		done:     make(chan struct{}),
	}
	go w.loop()
	return w
}

// Init probes AvailableRecognizerLanguages, selects and creates the OcrEngine
// for langs, and logs the status once.
func (w *winOcrRunner) Init(ctx context.Context, langs string) (winOCRLangSelection, error) {
	if w == nil {
		return winOCRLangSelection{}, errWinOCRUnavailable
	}
	resp, err := w.send(ctx, winOcrReq{kind: winOcrReqInit, ctx: ctx, langs: langs})
	if err != nil {
		return winOCRLangSelection{}, err
	}
	return resp.sel, resp.err
}

// Recognize runs Windows.Media.Ocr on img (or decodes imagePath when img is nil).
func (w *winOcrRunner) Recognize(ctx context.Context, img *bitmap, imagePath, langs string) (string, error) {
	if w == nil {
		return "", errWinOCRUnavailable
	}
	if img == nil || img.empty() {
		if imagePath == "" {
			return "", nil
		}
		data, err := os.ReadFile(imagePath)
		if err != nil {
			return "", err
		}
		img = decodeImage(data)
		if img.empty() {
			return "", fmt.Errorf("could not decode image %s", imagePath)
		}
	}
	resp, err := w.send(ctx, winOcrReq{kind: winOcrReqRecognize, ctx: ctx, langs: langs, img: img})
	if err != nil {
		return "", err
	}
	return resp.text, resp.err
}

func (w *winOcrRunner) send(ctx context.Context, req winOcrReq) (winOcrResp, error) {
	req.resp = make(chan winOcrResp, 1)
	select {
	case <-w.closedCh:
		return winOcrResp{}, errWinOCRClosed
	default:
	}
	select {
	case w.reqs <- req:
	case <-ctx.Done():
		return winOcrResp{}, ctx.Err()
	case <-w.closedCh:
		return winOcrResp{}, errWinOCRClosed
	}
	select {
	case resp := <-req.resp:
		return resp, nil
	case <-ctx.Done():
		return winOcrResp{}, ctx.Err()
	case <-w.done:
		return winOcrResp{}, errWinOCRClosed
	}
}

// closeAsync signals the worker to shut down without blocking the caller.
func (w *winOcrRunner) closeAsync() {
	if w == nil {
		return
	}
	w.closeOnce.Do(func() {
		close(w.closedCh)
	})
}

// wait blocks until the worker has released COM objects and called RoUninitialize.
func (w *winOcrRunner) wait() {
	if w == nil {
		return
	}
	w.closeAsync()
	<-w.done
}

func (w *winOcrRunner) isDone() bool {
	if w == nil {
		return true
	}
	select {
	case <-w.done:
		return true
	default:
		return false
	}
}

type winOcrState struct {
	ocrStatics    uintptr
	bufFactory    uintptr
	sbStatics     uintptr
	engine        uintptr
	maxDim        uint32
	langsKey      string
	sel           winOCRLangSelection
	initialized   bool
	unavailable   error
	lastLoggedKey string
	loggedUnavail bool
}

func (st *winOcrState) releaseEngine() {
	comRelease(st.engine)
	st.engine = 0
}

func (st *winOcrState) releaseAll() {
	st.releaseEngine()
	comRelease(st.sbStatics)
	comRelease(st.bufFactory)
	comRelease(st.ocrStatics)
	st.sbStatics, st.bufFactory, st.ocrStatics = 0, 0, 0
}

func (w *winOcrRunner) loop() {
	defer close(w.done)

	// Dedicated OS thread for WinRT MTA. Leaving LockOSThread active on
	// return after RoUninitialize causes the Go runtime to destroy this
	// thread rather than returning it to the general pool.
	runtime.LockOSThread()

	var st winOcrState
	var roInited bool
	if err := combaseReady(); err != nil {
		st.unavailable = fmt.Errorf("%w: %v", errWinOCRUnavailable, err)
	} else {
		hr, _, _ := procRoInitialize.Call(roInitMultithreaded)
		switch {
		case hr == 0 || hr == 1: // S_OK or S_FALSE
			roInited = true
		case uint32(hr) == rpcEChangedMode:
			// Thread was already initialized in another apartment mode; proceed.
		default:
			st.unavailable = fmt.Errorf("%w: %v", errWinOCRUnavailable, hrErr("RoInitialize", hr))
		}
	}
	defer func() {
		st.releaseAll()
		if roInited {
			procRoUninitialize.Call()
		}
	}()

	for {
		select {
		case <-w.closedCh:
			return
		default:
		}
		select {
		case <-w.closedCh:
			return
		case req := <-w.reqs:
			switch req.kind {
			case winOcrReqInit:
				sel, err := w.ensureEngine(&st, req.langs)
				req.resp <- winOcrResp{sel: sel, err: err}
			case winOcrReqRecognize:
				if _, err := w.ensureEngine(&st, req.langs); err != nil {
					req.resp <- winOcrResp{err: err}
					continue
				}
				text, err := st.recognize(req.ctx, req.img)
				req.resp <- winOcrResp{text: text, err: err}
			}
		}
	}
}

func (w *winOcrRunner) logUnavailableOnce(st *winOcrState, msg string) {
	if !st.loggedUnavail {
		st.loggedUnavail = true
		w.logf("[ActivityRecorder] Windows OCR unavailable: %s", msg)
	}
}

func (w *winOcrRunner) ensureEngine(st *winOcrState, langs string) (winOCRLangSelection, error) {
	if st.unavailable != nil {
		w.logUnavailableOnce(st, st.unavailable.Error())
		return winOCRLangSelection{}, st.unavailable
	}
	if st.initialized && st.langsKey == langs && st.engine != 0 {
		return st.sel, nil
	}

	if st.ocrStatics == 0 {
		f, err := roGetActivationFactory("Windows.Media.Ocr.OcrEngine", &iidIOcrEngineStatics)
		if err != nil {
			st.unavailable = fmt.Errorf("%w: %v", errWinOCRUnavailable, err)
			w.logUnavailableOnce(st, err.Error())
			return winOCRLangSelection{}, st.unavailable
		}
		st.ocrStatics = f
		var maxDim uint32
		if !hrFailed(comCall(st.ocrStatics, slotOcrStaticsGetMaxImageDimension, uintptr(unsafe.Pointer(&maxDim)))) {
			st.maxDim = maxDim
		}
	}
	if st.bufFactory == 0 {
		f, err := roGetActivationFactory("Windows.Storage.Streams.Buffer", &iidIBufferFactory)
		if err != nil {
			st.unavailable = fmt.Errorf("%w: %v", errWinOCRUnavailable, err)
			w.logUnavailableOnce(st, err.Error())
			return winOCRLangSelection{}, st.unavailable
		}
		st.bufFactory = f
	}
	if st.sbStatics == 0 {
		f, err := roGetActivationFactory("Windows.Graphics.Imaging.SoftwareBitmap", &iidISoftwareBitmapStatics)
		if err != nil {
			st.unavailable = fmt.Errorf("%w: %v", errWinOCRUnavailable, err)
			w.logUnavailableOnce(st, err.Error())
			return winOCRLangSelection{}, st.unavailable
		}
		st.sbStatics = f
	}

	available, err := listAvailableRecognizerLanguages(st.ocrStatics)
	if err != nil {
		return winOCRLangSelection{}, err
	}

	// Probe TryCreateFromUserProfileLanguages once so we know the user's
	// preferred OS OCR language and can reuse that engine if selected.
	var profileEngine uintptr
	var profileTag string
	if !hrFailed(comCall(st.ocrStatics, slotOcrStaticsTryCreateFromUserProfileLangs, uintptr(unsafe.Pointer(&profileEngine)))) && profileEngine != 0 {
		profileTag = engineLanguageTag(profileEngine)
	}
	defer func() {
		// Released unless ownership was transferred to st.engine.
		comRelease(profileEngine)
	}()

	requested := parseOCRLanguages(langs)
	sel := selectWinOCRLanguage(requested, available, profileTag)
	if sel.Selected == "" {
		const msg = "no Windows OCR language packs installed (Settings > Time & language > Language & region)"
		st.unavailable = fmt.Errorf("%w: %s", errWinOCRUnavailable, msg)
		w.logUnavailableOnce(st, msg)
		return sel, st.unavailable
	}

	var engine uintptr
	if profileEngine != 0 && strings.EqualFold(sel.Selected, profileTag) {
		engine = profileEngine
		profileEngine = 0 // transfer ownership
	} else {
		engine, err = createEngineForLanguage(st.ocrStatics, sel.Selected)
		if err != nil || engine == 0 {
			// Fall back to the user profile engine if TryCreateFromLanguage failed.
			if profileEngine != 0 {
				engine = profileEngine
				profileEngine = 0
				sel.Selected = profileTag
				sel.UsedFallback = true
			} else {
				if err == nil {
					err = fmt.Errorf("OcrEngine.TryCreateFromLanguage(%q) returned nil", sel.Selected)
				}
				st.unavailable = fmt.Errorf("%w: %v", errWinOCRUnavailable, err)
				w.logUnavailableOnce(st, err.Error())
				return sel, st.unavailable
			}
		}
	}

	st.releaseEngine()
	st.engine = engine
	st.sel = sel
	st.langsKey = langs
	st.initialized = true
	logKey := sel.Selected + "|" + langs
	if st.lastLoggedKey != logKey {
		st.lastLoggedKey = logKey
		w.logf("%s", formatWinOCRReadyLog(sel))
	}
	return sel, nil
}

func listAvailableRecognizerLanguages(ocrStatics uintptr) ([]string, error) {
	var vec uintptr
	hr := comCall(ocrStatics, slotOcrStaticsGetAvailableRecognizerLanguages, uintptr(unsafe.Pointer(&vec)))
	if hrFailed(hr) {
		return nil, hrErr("OcrEngine.AvailableRecognizerLanguages", hr)
	}
	if vec == 0 {
		return nil, nil
	}
	defer comRelease(vec)

	var count uint32
	hr = comCall(vec, slotVectorViewGetSize, uintptr(unsafe.Pointer(&count)))
	if hrFailed(hr) {
		return nil, hrErr("IVectorView<Language>.Size", hr)
	}
	out := make([]string, 0, count)
	for i := uint32(0); i < count; i++ {
		var lang uintptr
		if hrFailed(comCall(vec, slotVectorViewGetAt, uintptr(i), uintptr(unsafe.Pointer(&lang)))) || lang == 0 {
			continue
		}
		tag := languageTag(lang)
		comRelease(lang)
		if tag != "" {
			out = append(out, tag)
		}
	}
	return out, nil
}

func languageTag(lang uintptr) string {
	if lang == 0 {
		return ""
	}
	var h uintptr
	if hrFailed(comCall(lang, slotLanguageGetTag, uintptr(unsafe.Pointer(&h)))) || h == 0 {
		return ""
	}
	defer deleteHString(h)
	return hstringToGo(h)
}

func engineLanguageTag(engine uintptr) string {
	if engine == 0 {
		return ""
	}
	var lang uintptr
	if hrFailed(comCall(engine, slotOcrEngineGetRecognizerLanguage, uintptr(unsafe.Pointer(&lang)))) || lang == 0 {
		return ""
	}
	defer comRelease(lang)
	return languageTag(lang)
}

func createEngineForLanguage(ocrStatics uintptr, tag string) (uintptr, error) {
	langFactory, err := roGetActivationFactory("Windows.Globalization.Language", &iidILanguageFactory)
	if err != nil {
		return 0, err
	}
	defer comRelease(langFactory)

	hTag, err := createHString(tag)
	if err != nil {
		return 0, err
	}
	defer deleteHString(hTag)

	var lang uintptr
	hr := comCall(langFactory, slotLanguageFactoryCreate, hTag, uintptr(unsafe.Pointer(&lang)))
	if hrFailed(hr) {
		return 0, hrErr("Language.CreateLanguage("+tag+")", hr)
	}
	if lang == 0 {
		return 0, fmt.Errorf("Language.CreateLanguage(%q) returned nil", tag)
	}
	defer comRelease(lang)

	var engine uintptr
	hr = comCall(ocrStatics, slotOcrStaticsTryCreateFromLanguage, lang, uintptr(unsafe.Pointer(&engine)))
	if hrFailed(hr) {
		return 0, hrErr("OcrEngine.TryCreateFromLanguage("+tag+")", hr)
	}
	return engine, nil
}

func (st *winOcrState) recognize(ctx context.Context, img *bitmap) (string, error) {
	if img == nil || img.empty() {
		return "", nil
	}
	if st.maxDim > 0 && (img.w > int(st.maxDim) || img.h > int(st.maxDim)) {
		scale := float64(st.maxDim) / float64(max(img.w, img.h))
		nw := max(1, int(math.Floor(float64(img.w)*scale)))
		nh := max(1, int(math.Floor(float64(img.h)*scale)))
		img = resizeTo(img, nw, nh)
	}

	sb, err := st.softwareBitmapFromBGRA(img)
	if err != nil {
		return "", err
	}
	defer comCloseAndRelease(sb)

	var asyncOp uintptr
	hr := comCall(st.engine, slotOcrEngineRecognizeAsync, sb, uintptr(unsafe.Pointer(&asyncOp)))
	if hrFailed(hr) {
		return "", hrErr("OcrEngine.RecognizeAsync", hr)
	}
	if asyncOp == 0 {
		return "", errors.New("OcrEngine.RecognizeAsync returned nil")
	}
	defer comRelease(asyncOp)

	info, err := comQueryInterface(asyncOp, &iidIAsyncInfo)
	if err != nil {
		return "", err
	}
	defer func() {
		comCall(info, slotAsyncInfoClose)
		comRelease(info)
	}()

	if err := waitAsyncInfo(ctx, info); err != nil {
		return "", err
	}

	var result uintptr
	hr = comCall(asyncOp, slotAsyncOpGetResults, uintptr(unsafe.Pointer(&result)))
	if hrFailed(hr) {
		return "", hrErr("IAsyncOperation<OcrResult>.GetResults", hr)
	}
	if result == 0 {
		return "", nil
	}
	defer comRelease(result)

	return extractOcrResultText(result), nil
}

func (st *winOcrState) softwareBitmapFromBGRA(img *bitmap) (uintptr, error) {
	expectedLen64 := int64(img.w) * int64(img.h) * 4
	if expectedLen64 <= 0 || expectedLen64 > math.MaxInt32 || int64(len(img.pix)) < expectedLen64 {
		return 0, fmt.Errorf("invalid BGRA bitmap (%dx%d, %d bytes)", img.w, img.h, len(img.pix))
	}
	expectedLen := int(expectedLen64)

	var buf uintptr
	hr := comCall(st.bufFactory, slotBufferFactoryCreate, uintptr(uint32(expectedLen)), uintptr(unsafe.Pointer(&buf)))
	if hrFailed(hr) {
		return 0, hrErr("Buffer.Create", hr)
	}
	if buf == 0 {
		return 0, errors.New("Buffer.Create returned nil")
	}
	defer comRelease(buf)

	byteAccess, err := comQueryInterface(buf, &iidIBufferByteAccess)
	if err != nil {
		return 0, err
	}
	defer comRelease(byteAccess)

	var rawPtr uintptr
	hr = comCall(byteAccess, slotBufferByteAccessBuf, uintptr(unsafe.Pointer(&rawPtr)))
	if hrFailed(hr) {
		return 0, hrErr("IBufferByteAccess.Buffer", hr)
	}
	if rawPtr == 0 {
		return 0, errors.New("IBufferByteAccess.Buffer returned nil")
	}

	dst := unsafe.Slice((*byte)(ptrFromAddr(rawPtr)), expectedLen)
	copy(dst, img.pix[:expectedLen])

	hr = comCall(buf, slotBufferPutLength, uintptr(uint32(expectedLen)))
	if hrFailed(hr) {
		return 0, hrErr("IBuffer.put_Length", hr)
	}

	var sb uintptr
	hr = comCall(
		st.sbStatics,
		slotSoftwareBitmapCreateCopyWithAlphaFromBuffer,
		buf,
		uintptr(bitmapPixelFormatBgra8),
		uintptr(int32(img.w)),
		uintptr(int32(img.h)),
		uintptr(bitmapAlphaModeIgnore),
		uintptr(unsafe.Pointer(&sb)),
	)
	if hrFailed(hr) {
		return 0, hrErr("SoftwareBitmap.CreateCopyWithAlphaFromBuffer", hr)
	}
	if sb == 0 {
		return 0, errors.New("SoftwareBitmap.CreateCopyWithAlphaFromBuffer returned nil")
	}
	return sb, nil
}

func waitAsyncInfo(ctx context.Context, info uintptr) error {
	sleep := time.Millisecond
	for {
		var status int32
		hr := comCall(info, slotAsyncInfoGetStatus, uintptr(unsafe.Pointer(&status)))
		if hrFailed(hr) {
			return hrErr("IAsyncInfo.get_Status", hr)
		}
		switch status {
		case asyncStatusCompleted:
			return nil
		case asyncStatusCanceled:
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return errors.New("Windows OCR operation canceled")
		case asyncStatusError:
			var code int32
			comCall(info, slotAsyncInfoGetErrorCode, uintptr(unsafe.Pointer(&code)))
			return hrErr("OcrEngine.RecognizeAsync", uintptr(uint32(code)))
		case asyncStatusStarted:
			select {
			case <-ctx.Done():
				comCall(info, slotAsyncInfoCancel)
				return ctx.Err()
			case <-time.After(sleep):
				if sleep < 5*time.Millisecond {
					sleep *= 2
					if sleep > 5*time.Millisecond {
						sleep = 5 * time.Millisecond
					}
				}
			}
		default:
			return fmt.Errorf("unexpected WinRT AsyncStatus %d", status)
		}
	}
}

func extractOcrResultText(result uintptr) string {
	var linesVec uintptr
	if !hrFailed(comCall(result, slotOcrResultGetLines, uintptr(unsafe.Pointer(&linesVec)))) && linesVec != 0 {
		defer comRelease(linesVec)
		var lineCount uint32
		if !hrFailed(comCall(linesVec, slotVectorViewGetSize, uintptr(unsafe.Pointer(&lineCount)))) && lineCount > 0 {
			lines := make([]string, 0, lineCount)
			for i := uint32(0); i < lineCount; i++ {
				var line uintptr
				if hrFailed(comCall(linesVec, slotVectorViewGetAt, uintptr(i), uintptr(unsafe.Pointer(&line)))) || line == 0 {
					continue
				}
				text := extractOcrLineText(line)
				comRelease(line)
				if text != "" {
					lines = append(lines, text)
				}
			}
			if formatted := formatWinOCRLines(lines); formatted != "" {
				return formatted
			}
		}
	}
	var h uintptr
	if hrFailed(comCall(result, slotOcrResultGetText, uintptr(unsafe.Pointer(&h)))) || h == 0 {
		return ""
	}
	defer deleteHString(h)
	return strings.TrimSpace(hstringToGo(h))
}

func extractOcrLineText(line uintptr) string {
	var wordsVec uintptr
	if !hrFailed(comCall(line, slotOcrLineGetWords, uintptr(unsafe.Pointer(&wordsVec)))) && wordsVec != 0 {
		defer comRelease(wordsVec)
		var wordCount uint32
		if !hrFailed(comCall(wordsVec, slotVectorViewGetSize, uintptr(unsafe.Pointer(&wordCount)))) && wordCount > 0 {
			words := make([]string, 0, wordCount)
			for j := uint32(0); j < wordCount; j++ {
				var word uintptr
				if hrFailed(comCall(wordsVec, slotVectorViewGetAt, uintptr(j), uintptr(unsafe.Pointer(&word)))) || word == 0 {
					continue
				}
				var h uintptr
				if !hrFailed(comCall(word, slotOcrWordGetText, uintptr(unsafe.Pointer(&h)))) && h != 0 {
					if s := hstringToGo(h); s != "" {
						words = append(words, s)
					}
					deleteHString(h)
				}
				comRelease(word)
			}
			if joined := joinWinOCRLineWords(words); joined != "" {
				return joined
			}
		}
	}
	var h uintptr
	if hrFailed(comCall(line, slotOcrLineGetText, uintptr(unsafe.Pointer(&h)))) || h == 0 {
		return ""
	}
	defer deleteHString(h)
	return strings.TrimSpace(hstringToGo(h))
}
