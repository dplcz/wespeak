//go:build windows

package audio

import (
	"context"
	"errors"
	"fmt"
	"math"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"

	"github.com/go-ole/go-ole"
	"github.com/moutend/go-wca/pkg/wca"
)

const (
	waveFormatPCM        uint16 = 0x0001
	waveFormatIEEEFloat  uint16 = 0x0003
	waveFormatExtensible uint16 = 0xFFFE

	// Full Windows HRESULT values (go-wca v0.3.0 only defines lower 12-bit codes for AUDCLNT_E_*).
	hrSFalse                   uint32 = 0x00000001
	hrRPCChangedMode           uint32 = 0x80010106
	hrNotFound                 uint32 = 0x80070490
	hrAudclntDeviceInvalidated uint32 = 0x88890004
	hrAudclntUnsupportedFormat uint32 = 0x88890008
	hrAudclntDeviceInUse       uint32 = 0x8889000A
	hrAudclntEndpointCreate    uint32 = 0x8889000F
	hrAudclntServiceNotRunning uint32 = 0x88890010

	waitObject0 uint32 = 0x00000000
	waitTimeout uint32 = 0x00000102
	waitFailed  uint32 = 0xFFFFFFFF

	wasapiRingMinSamples = 16384 // ~170ms stereo or ~340ms mono @ 48kHz (power of 2)
)

var (
	ksSubtypePCM       = ole.NewGUID("{00000001-0000-0010-8000-00AA00389B71}")
	ksSubtypeIEEEFloat = ole.NewGUID("{00000003-0000-0010-8000-00AA00389B71}")

	kernel32DLL                = syscall.NewLazyDLL("kernel32.dll")
	procSetEvent               = kernel32DLL.NewProc("SetEvent")
	procWaitForMultipleObjects = kernel32DLL.NewProc("WaitForMultipleObjects")

	avrtDLL                         = syscall.NewLazyDLL("avrt.dll")
	procAvSetMmThreadCharsW         = avrtDLL.NewProc("AvSetMmThreadCharacteristicsW")
	procAvRevertMmThreadChars       = avrtDLL.NewProc("AvRevertMmThreadCharacteristics")
)

type wasapiDeviceManager struct{}

func newPlatformDeviceManager() (DeviceManager, error) {
	return &wasapiDeviceManager{}, nil
}

func (m *wasapiDeviceManager) Close() error { return nil }

func (m *wasapiDeviceManager) ListCaptureDevices() ([]DeviceInfo, error) {
	return listEndpointsOnCOMThread(wca.ECapture, DeviceKindCapture)
}

func (m *wasapiDeviceManager) ListPlaybackDevices() ([]DeviceInfo, error) {
	return listEndpointsOnCOMThread(wca.ERender, DeviceKindPlayback)
}

func (m *wasapiDeviceManager) DefaultCaptureDevice() (DeviceInfo, error) {
	return defaultEndpointOnCOMThread(wca.ECapture, DeviceKindCapture)
}

func (m *wasapiDeviceManager) DefaultPlaybackDevice() (DeviceInfo, error) {
	return defaultEndpointOnCOMThread(wca.ERender, DeviceKindPlayback)
}

func (m *wasapiDeviceManager) OpenCapture(cfg StreamConfig) (CaptureStream, error) {
	if err := cfg.Normalize(1); err != nil {
		return nil, err
	}
	return openWASAPICapture(cfg)
}

func (m *wasapiDeviceManager) OpenPlayback(cfg StreamConfig) (PlaybackStream, error) {
	if err := cfg.Normalize(2); err != nil {
		return nil, err
	}
	return openWASAPIPlayback(cfg)
}

// --- Win32 / COM safety helpers ---

func initCOMThread() (func(), error) {
	err := ole.CoInitializeEx(0, ole.COINIT_MULTITHREADED)
	if err == nil {
		return ole.CoUninitialize, nil
	}
	code, ok := hresultOf(err)
	if ok {
		if code == hrSFalse {
			return ole.CoUninitialize, nil
		}
		if code == hrRPCChangedMode {
			// Already initialized in STA on this thread; COM calls work, do not CoUninitialize.
			return func() {}, nil
		}
	}
	return nil, fmt.Errorf("voice/audio: CoInitializeEx: %w", err)
}

func hresultOf(err error) (uint32, bool) {
	if err == nil {
		return 0, false
	}
	var oe *ole.OleError
	if errors.As(err, &oe) {
		return uint32(oe.Code()), true
	}
	return 0, false
}

func isDeviceLostError(err error) bool {
	code, ok := hresultOf(err)
	if !ok {
		return false
	}
	switch code {
	case hrAudclntDeviceInvalidated, hrAudclntEndpointCreate, hrAudclntServiceNotRunning:
		return true
	default:
		return false
	}
}

func setWin32Event(handle uintptr) {
	if handle != 0 {
		_, _, _ = procSetEvent.Call(handle)
	}
}

func waitForMultipleEvents(handles []uintptr, timeoutMs uint32) uint32 {
	if len(handles) == 0 {
		return waitFailed
	}
	ret, _, _ := procWaitForMultipleObjects.Call(
		uintptr(len(handles)),
		uintptr(unsafe.Pointer(&handles[0])),
		0, // bWaitAll = FALSE
		uintptr(timeoutMs),
	)
	return uint32(ret)
}

func boostProAudioThread() func() {
	if err := procAvSetMmThreadCharsW.Find(); err != nil {
		return func() {}
	}
	taskName, err := syscall.UTF16PtrFromString("Pro Audio")
	if err != nil {
		return func() {}
	}
	var taskIndex uint32
	handle, _, _ := procAvSetMmThreadCharsW.Call(
		uintptr(unsafe.Pointer(taskName)),
		uintptr(unsafe.Pointer(&taskIndex)),
	)
	if handle == 0 {
		return func() {}
	}
	return func() {
		_, _, _ = procAvRevertMmThreadChars.Call(handle)
	}
}

// safeGetDeviceID fixes go-wca v0.3.0's IMMDevice.GetId, which dereferences the pointer even on COM failure.
func safeGetDeviceID(dev *wca.IMMDevice) (string, error) {
	var ptr *uint16
	hr, _, _ := syscall.SyscallN(
		dev.VTable().GetId,
		uintptr(unsafe.Pointer(dev)),
		uintptr(unsafe.Pointer(&ptr)),
	)
	if hr != 0 {
		return "", ole.NewError(hr)
	}
	if ptr == nil {
		return "", nil
	}
	defer ole.CoTaskMemFree(uintptr(unsafe.Pointer(ptr)))
	return utf16PtrToString(ptr, 1024), nil
}

// safeActivateAudioClient fixes go-wca v0.3.0's IMMDevice.Activate, which passes &ctx instead of ctx by value.
func safeActivateAudioClient(dev *wca.IMMDevice) (*wca.IAudioClient, error) {
	var ac *wca.IAudioClient
	hr, _, _ := syscall.SyscallN(
		dev.VTable().Activate,
		uintptr(unsafe.Pointer(dev)),
		uintptr(unsafe.Pointer(wca.IID_IAudioClient)),
		uintptr(wca.CLSCTX_ALL),
		0,
		uintptr(unsafe.Pointer(&ac)),
	)
	if hr != 0 {
		return nil, ole.NewError(hr)
	}
	if ac == nil {
		return nil, errors.New("voice/audio: Activate returned nil IAudioClient")
	}
	return ac, nil
}

// safeGetFriendlyName safely reads PKEY_Device_FriendlyName without dereferencing null PROPVARIANT values.
func safeGetFriendlyName(dev *wca.IMMDevice) string {
	var ps *wca.IPropertyStore
	if err := dev.OpenPropertyStore(wca.STGM_READ, &ps); err != nil || ps == nil {
		return "(unknown audio device)"
	}
	defer ps.Release()

	var pv wca.PROPVARIANT
	if err := ps.GetValue(&wca.PKEY_Device_FriendlyName, &pv); err != nil {
		return "(unknown audio device)"
	}
	if pv.Val == 0 {
		return "(unnamed audio device)"
	}
	// go-wca PROPVARIANT.String() converts UTF-16 LPWSTR and calls CoTaskMemFree once.
	return pv.String()
}

func utf16PtrToString(ptr *uint16, maxChars int) string {
	if ptr == nil || maxChars <= 0 {
		return ""
	}
	raw := unsafe.Slice(ptr, maxChars)
	n := 0
	for n < len(raw) && raw[n] != 0 {
		n++
	}
	return syscall.UTF16ToString(raw[:n])
}

func createDeviceEnumerator() (*wca.IMMDeviceEnumerator, error) {
	var mmde *wca.IMMDeviceEnumerator
	if err := wca.CoCreateInstance(
		wca.CLSID_MMDeviceEnumerator,
		0,
		wca.CLSCTX_ALL,
		wca.IID_IMMDeviceEnumerator,
		&mmde,
	); err != nil {
		return nil, fmt.Errorf("voice/audio: create IMMDeviceEnumerator: %w", err)
	}
	return mmde, nil
}

func runOnCOMThread[T any](fn func(mmde *wca.IMMDeviceEnumerator) (T, error)) (T, error) {
	type result struct {
		val T
		err error
	}
	ch := make(chan result, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		uninit, err := initCOMThread()
		if err != nil {
			var zero T
			ch <- result{zero, err}
			return
		}
		defer uninit()

		mmde, err := createDeviceEnumerator()
		if err != nil {
			var zero T
			ch <- result{zero, err}
			return
		}
		defer mmde.Release()

		v, err := fn(mmde)
		ch <- result{v, err}
	}()
	r := <-ch
	return r.val, r.err
}

func listEndpointsOnCOMThread(dataFlow uint32, kind DeviceKind) ([]DeviceInfo, error) {
	return runOnCOMThread(func(mmde *wca.IMMDeviceEnumerator) ([]DeviceInfo, error) {
		var defaultID string
		var defDev *wca.IMMDevice
		if err := mmde.GetDefaultAudioEndpoint(dataFlow, wca.EConsole, &defDev); err == nil && defDev != nil {
			defaultID, _ = safeGetDeviceID(defDev)
			defDev.Release()
		}

		var dc *wca.IMMDeviceCollection
		if err := mmde.EnumAudioEndpoints(dataFlow, wca.DEVICE_STATE_ACTIVE, &dc); err != nil {
			return nil, fmt.Errorf("voice/audio: EnumAudioEndpoints: %w", err)
		}
		defer dc.Release()

		var count uint32
		if err := dc.GetCount(&count); err != nil {
			return nil, fmt.Errorf("voice/audio: IMMDeviceCollection.GetCount: %w", err)
		}

		out := make([]DeviceInfo, 0, count)
		for i := uint32(0); i < count; i++ {
			var dev *wca.IMMDevice
			if err := dc.Item(i, &dev); err != nil || dev == nil {
				continue
			}
			id, idErr := safeGetDeviceID(dev)
			name := safeGetFriendlyName(dev)
			dev.Release()
			if idErr != nil {
				continue
			}
			out = append(out, DeviceInfo{
				ID:        id,
				Name:      name,
				Kind:      kind,
				IsDefault: defaultID != "" && id == defaultID,
			})
		}
		return out, nil
	})
}

func defaultEndpointOnCOMThread(dataFlow uint32, kind DeviceKind) (DeviceInfo, error) {
	return runOnCOMThread(func(mmde *wca.IMMDeviceEnumerator) (DeviceInfo, error) {
		var dev *wca.IMMDevice
		if err := mmde.GetDefaultAudioEndpoint(dataFlow, wca.EConsole, &dev); err != nil {
			if code, ok := hresultOf(err); ok && code == hrNotFound {
				return DeviceInfo{}, ErrNoDefaultDevice
			}
			return DeviceInfo{}, fmt.Errorf("voice/audio: GetDefaultAudioEndpoint: %w", err)
		}
		defer dev.Release()

		id, err := safeGetDeviceID(dev)
		if err != nil {
			return DeviceInfo{}, fmt.Errorf("voice/audio: GetId: %w", err)
		}
		return DeviceInfo{
			ID:        id,
			Name:      safeGetFriendlyName(dev),
			Kind:      kind,
			IsDefault: true,
		}, nil
	})
}

// resolveEndpoint selects an active IMMDevice by default ("", "default"), exact ID, exact name, or substring name.
// Caller owns the returned *wca.IMMDevice and must call Release().
func resolveEndpoint(mmde *wca.IMMDeviceEnumerator, dataFlow uint32, kind DeviceKind, requested string) (*wca.IMMDevice, DeviceInfo, error) {
	req := strings.TrimSpace(requested)

	var defaultID string
	var defDev *wca.IMMDevice
	if err := mmde.GetDefaultAudioEndpoint(dataFlow, wca.EConsole, &defDev); err == nil && defDev != nil {
		defaultID, _ = safeGetDeviceID(defDev)
		if req == "" || strings.EqualFold(req, "default") {
			info := DeviceInfo{
				ID:        defaultID,
				Name:      safeGetFriendlyName(defDev),
				Kind:      kind,
				IsDefault: true,
			}
			return defDev, info, nil
		}
		defDev.Release()
	} else if req == "" || strings.EqualFold(req, "default") {
		if code, ok := hresultOf(err); ok && code == hrNotFound {
			return nil, DeviceInfo{}, ErrNoDefaultDevice
		}
		return nil, DeviceInfo{}, fmt.Errorf("voice/audio: GetDefaultAudioEndpoint: %w", err)
	}

	var dc *wca.IMMDeviceCollection
	if err := mmde.EnumAudioEndpoints(dataFlow, wca.DEVICE_STATE_ACTIVE, &dc); err != nil {
		return nil, DeviceInfo{}, fmt.Errorf("voice/audio: EnumAudioEndpoints: %w", err)
	}
	defer dc.Release()

	var count uint32
	if err := dc.GetCount(&count); err != nil {
		return nil, DeviceInfo{}, fmt.Errorf("voice/audio: GetCount: %w", err)
	}

	reqLower := strings.ToLower(req)
	var (
		exactNameDev  *wca.IMMDevice
		exactNameInfo DeviceInfo
		subDev        *wca.IMMDevice
		subInfo       DeviceInfo
	)

	releaseCandidates := func() {
		if exactNameDev != nil {
			exactNameDev.Release()
			exactNameDev = nil
		}
		if subDev != nil {
			subDev.Release()
			subDev = nil
		}
	}

	for i := uint32(0); i < count; i++ {
		var dev *wca.IMMDevice
		if err := dc.Item(i, &dev); err != nil || dev == nil {
			continue
		}
		id, err := safeGetDeviceID(dev)
		if err != nil {
			dev.Release()
			continue
		}
		name := safeGetFriendlyName(dev)
		info := DeviceInfo{
			ID:        id,
			Name:      name,
			Kind:      kind,
			IsDefault: defaultID != "" && id == defaultID,
		}

		if id == req {
			releaseCandidates()
			return dev, info, nil
		}
		if exactNameDev == nil && strings.EqualFold(name, req) {
			exactNameDev = dev
			exactNameInfo = info
			continue
		}
		if subDev == nil && strings.Contains(strings.ToLower(name), reqLower) {
			subDev = dev
			subInfo = info
			continue
		}
		dev.Release()
	}

	if exactNameDev != nil {
		if subDev != nil {
			subDev.Release()
		}
		return exactNameDev, exactNameInfo, nil
	}
	if subDev != nil {
		return subDev, subInfo, nil
	}
	return nil, DeviceInfo{}, fmt.Errorf("%w: %q", ErrDeviceNotFound, req)
}

// --- Format negotiation (AUTOCONVERTPCM primary + native MixFormat fallback) ---

type nativeFormatSpec struct {
	sampleRate int
	channels   int
	format     SampleFormat
	blockAlign int
}

const (
	// Packed byte layout of Windows WAVEFORMATEXTENSIBLE (mmreg.h):
	//   [0..17]  WAVEFORMATEX (18 bytes; note Go's wca.WAVEFORMATEX pads to 20 bytes)
	//   [18..19] Samples.wValidBitsPerSample (uint16)
	//   [20..23] dwChannelMask (uint32)
	//   [24..39] SubFormat (GUID, 16 bytes)
	waveFormatExtensibleSize         = 40
	waveFormatExtensibleSubFormatOff = 24
)

type streamInitResult struct {
	dev DeviceInfo
	err error
}

func makeFloat32WaveFormat(sampleRate, channels int) *wca.WAVEFORMATEX {
	blockAlign := uint16(channels * 4)
	return &wca.WAVEFORMATEX{
		WFormatTag:      waveFormatIEEEFloat,
		NChannels:       uint16(channels),
		NSamplesPerSec:  uint32(sampleRate),
		NAvgBytesPerSec: uint32(sampleRate) * uint32(blockAlign),
		NBlockAlign:     blockAlign,
		WBitsPerSample:  32,
		CbSize:          0,
	}
}

func parseNativeMixFormat(wfx *wca.WAVEFORMATEX) (nativeFormatSpec, error) {
	if wfx == nil || wfx.NSamplesPerSec == 0 || wfx.NChannels == 0 {
		return nativeFormatSpec{}, errors.New("voice/audio: invalid WASAPI MixFormat")
	}
	spec := nativeFormatSpec{
		sampleRate: int(wfx.NSamplesPerSec),
		channels:   int(wfx.NChannels),
		blockAlign: int(wfx.NBlockAlign),
	}

	switch wfx.WFormatTag {
	case waveFormatIEEEFloat:
		if wfx.WBitsPerSample != 32 {
			return nativeFormatSpec{}, fmt.Errorf("voice/audio: unsupported IEEE float bit depth %d", wfx.WBitsPerSample)
		}
		spec.format = SampleFormatFloat32
	case waveFormatPCM:
		sf, err := pcmFormatForBits(wfx.WBitsPerSample)
		if err != nil {
			return nativeFormatSpec{}, err
		}
		spec.format = sf
	case waveFormatExtensible:
		if wfx.CbSize < 22 {
			return nativeFormatSpec{}, fmt.Errorf("voice/audio: WAVEFORMATEXTENSIBLE cbSize=%d < 22", wfx.CbSize)
		}
		raw := unsafe.Slice((*byte)(unsafe.Pointer(wfx)), waveFormatExtensibleSize)
		subFormat := *(*ole.GUID)(unsafe.Pointer(&raw[waveFormatExtensibleSubFormatOff]))
		switch {
		case ole.IsEqualGUID(&subFormat, ksSubtypeIEEEFloat):
			if wfx.WBitsPerSample != 32 {
				return nativeFormatSpec{}, fmt.Errorf("voice/audio: unsupported extensible float bit depth %d", wfx.WBitsPerSample)
			}
			spec.format = SampleFormatFloat32
		case ole.IsEqualGUID(&subFormat, ksSubtypePCM):
			sf, err := pcmFormatForBits(wfx.WBitsPerSample)
			if err != nil {
				return nativeFormatSpec{}, err
			}
			spec.format = sf
		default:
			return nativeFormatSpec{}, fmt.Errorf("voice/audio: unsupported WAVEFORMATEXTENSIBLE SubFormat %s", subFormat.String())
		}
	default:
		return nativeFormatSpec{}, fmt.Errorf("voice/audio: unsupported WAVEFORMATEX tag 0x%04x", wfx.WFormatTag)
	}
	return spec, nil
}

func pcmFormatForBits(bits uint16) (SampleFormat, error) {
	switch bits {
	case 16:
		return SampleFormatInt16, nil
	case 24:
		return SampleFormatInt24, nil
	case 32:
		return SampleFormatInt32, nil
	default:
		return 0, fmt.Errorf("voice/audio: unsupported PCM bit depth %d", bits)
	}
}

func initAudioClient(mmd *wca.IMMDevice, cfg StreamConfig) (ac *wca.IAudioClient, usedAutoConvert bool, native nativeFormatSpec, err error) {
	ac, err = safeActivateAudioClient(mmd)
	if err != nil {
		return nil, false, nativeFormatSpec{}, fmt.Errorf("voice/audio: Activate(IAudioClient): %w", err)
	}

	var defaultPeriod, minPeriod wca.REFERENCE_TIME
	if err := ac.GetDevicePeriod(&defaultPeriod, &minPeriod); err != nil {
		ac.Release()
		return nil, false, nativeFormatSpec{}, fmt.Errorf("voice/audio: GetDevicePeriod: %w", err)
	}

	reqDuration := wca.REFERENCE_TIME(cfg.BufferDuration.Nanoseconds() / 100)
	if reqDuration < defaultPeriod {
		reqDuration = defaultPeriod
	}

	// Primary path: WASAPI shared-mode EVENTCALLBACK + OS AUTOCONVERTPCM directly to 48kHz float32.
	wfx := makeFloat32WaveFormat(cfg.SampleRate, cfg.Channels)
	flags := uint32(
		wca.AUDCLNT_STREAMFLAGS_EVENTCALLBACK |
			wca.AUDCLNT_STREAMFLAGS_AUTOCONVERTPCM |
			wca.AUDCLNT_STREAMFLAGS_SRC_DEFAULT_QUALITY,
	)
	if initErr := ac.Initialize(wca.AUDCLNT_SHAREMODE_SHARED, flags, reqDuration, 0, wfx, nil); initErr == nil {
		return ac, true, nativeFormatSpec{
			sampleRate: cfg.SampleRate,
			channels:   cfg.Channels,
			format:     SampleFormatFloat32,
			blockAlign: cfg.Channels * 4,
		}, nil
	}

	// Automatic fallback: re-activate clean IAudioClient and initialize with hardware native MixFormat + Go resampler.
	ac.Release()
	ac, err = safeActivateAudioClient(mmd)
	if err != nil {
		return nil, false, nativeFormatSpec{}, fmt.Errorf("voice/audio: fallback Activate(IAudioClient): %w", err)
	}

	var mixWfx *wca.WAVEFORMATEX
	if err := ac.GetMixFormat(&mixWfx); err != nil || mixWfx == nil {
		ac.Release()
		return nil, false, nativeFormatSpec{}, fmt.Errorf("voice/audio: fallback GetMixFormat: %w", err)
	}
	defer ole.CoTaskMemFree(uintptr(unsafe.Pointer(mixWfx)))

	spec, err := parseNativeMixFormat(mixWfx)
	if err != nil {
		ac.Release()
		return nil, false, nativeFormatSpec{}, err
	}
	if err := ac.Initialize(wca.AUDCLNT_SHAREMODE_SHARED, wca.AUDCLNT_STREAMFLAGS_EVENTCALLBACK, reqDuration, 0, mixWfx, nil); err != nil {
		ac.Release()
		return nil, false, nativeFormatSpec{}, fmt.Errorf("voice/audio: fallback IAudioClient.Initialize: %w", err)
	}
	return ac, false, spec, nil
}

// --- WASAPI CaptureStream ---

type wasapiCaptureStream struct {
	cfg          StreamConfig
	device       DeviceInfo
	ring         *Float32Ring
	frameSamples int

	stopEvent uintptr
	dataCh    chan struct{}
	doneCh    chan struct{}

	errMu     sync.Mutex
	termErr   error
	closed    atomic.Bool
	closeOnce sync.Once
}

func openWASAPICapture(cfg StreamConfig) (*wasapiCaptureStream, error) {
	frameSamples := cfg.FrameSize * cfg.Channels
	ringCap := wasapiRingMinSamples
	if ringCap < frameSamples*8 {
		ringCap = frameSamples * 8
	}

	stopEvent := wca.CreateEventExA(0, 0, wca.CREATE_EVENT_MANUAL_RESET, wca.EVENT_MODIFY_STATE|wca.SYNCHRONIZE)
	if stopEvent == 0 {
		return nil, errors.New("voice/audio: CreateEventExA(stopEvent) failed")
	}

	s := &wasapiCaptureStream{
		cfg:          cfg,
		ring:         NewFloat32Ring(ringCap),
		frameSamples: frameSamples,
		stopEvent:    stopEvent,
		dataCh:       make(chan struct{}, 1),
		doneCh:       make(chan struct{}),
	}

	initCh := make(chan streamInitResult, 1)

	go s.runLoop(initCh)

	res := <-initCh
	if res.err != nil {
		_ = wca.CloseHandle(stopEvent)
		<-s.doneCh
		return nil, res.err
	}
	s.device = res.dev
	return s, nil
}

func (s *wasapiCaptureStream) runLoop(initCh chan<- streamInitResult) {
	defer close(s.doneCh)

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	uninit, err := initCOMThread()
	if err != nil {
		initCh <- streamInitResult{err: err}
		return
	}
	defer uninit()

	revertMMCSS := boostProAudioThread()
	defer revertMMCSS()

	mmde, err := createDeviceEnumerator()
	if err != nil {
		initCh <- streamInitResult{err: err}
		return
	}
	defer mmde.Release()

	mmd, devInfo, err := resolveEndpoint(mmde, wca.ECapture, DeviceKindCapture, s.cfg.DeviceID)
	if err != nil {
		initCh <- streamInitResult{err: err}
		return
	}
	defer mmd.Release()

	ac, autoConv, native, err := initAudioClient(mmd, s.cfg)
	if err != nil {
		initCh <- streamInitResult{err: err}
		return
	}
	defer ac.Release()

	readyEvent := wca.CreateEventExA(0, 0, 0, wca.EVENT_MODIFY_STATE|wca.SYNCHRONIZE)
	if readyEvent == 0 {
		initCh <- streamInitResult{err: errors.New("voice/audio: CreateEventExA(captureReady) failed")}
		return
	}
	defer wca.CloseHandle(readyEvent)

	if err := ac.SetEventHandle(readyEvent); err != nil {
		initCh <- streamInitResult{err: fmt.Errorf("voice/audio: SetEventHandle(capture): %w", err)}
		return
	}

	var acc *wca.IAudioCaptureClient
	if err := ac.GetService(wca.IID_IAudioCaptureClient, &acc); err != nil {
		initCh <- streamInitResult{err: fmt.Errorf("voice/audio: GetService(IAudioCaptureClient): %w", err)}
		return
	}
	defer acc.Release()

	var (
		resampler *LinearResampler
		decBuf    []float32
		chBuf     []float32
		resBuf    []float32
	)
	if !autoConv {
		resampler, err = NewLinearResampler(native.sampleRate, s.cfg.SampleRate, s.cfg.Channels)
		if err != nil {
			initCh <- streamInitResult{err: err}
			return
		}
		var hwFrames uint32
		_ = ac.GetBufferSize(&hwFrames)
		if hwFrames < 4096 {
			hwFrames = 4096
		}
		decBuf = make([]float32, int(hwFrames)*native.channels)
		chBuf = make([]float32, int(hwFrames)*s.cfg.Channels)
		resBuf = make([]float32, resampler.MaxOutputSamples(len(chBuf))+s.cfg.Channels*4)
	}

	if err := ac.Start(); err != nil {
		initCh <- streamInitResult{err: fmt.Errorf("voice/audio: IAudioClient.Start(capture): %w", err)}
		return
	}
	defer ac.Stop()

	// Ready! Unblock OpenCapture.
	initCh <- streamInitResult{dev: devInfo}

	waitHandles := []uintptr{s.stopEvent, readyEvent}
	for {
		dw := waitForMultipleEvents(waitHandles, 500)
		if dw == waitObject0 || s.closed.Load() {
			s.setTermErr(ErrStreamClosed)
			return
		}
		if dw == waitTimeout {
			continue
		}
		if dw != waitObject0+1 {
			s.failStream(fmt.Errorf("%w: WaitForMultipleObjects code=0x%x", ErrDeviceInvalidated, dw))
			return
		}

		for {
			var packetFrames uint32
			if err := acc.GetNextPacketSize(&packetFrames); err != nil {
				s.failStream(wrapDeviceErr("GetNextPacketSize", err))
				return
			}
			if packetFrames == 0 {
				break
			}

			var (
				data       *byte
				avail      uint32
				flags      uint32
				devPos     uint64
				qpcPos     uint64
			)
			if err := acc.GetBuffer(&data, &avail, &flags, &devPos, &qpcPos); err != nil {
				s.failStream(wrapDeviceErr("Capture.GetBuffer", err))
				return
			}

			if avail > 0 {
				isSilent := (flags&wca.AUDCLNT_BUFFERFLAGS_SILENT) != 0 || data == nil
				if autoConv {
					totalSamples := int(avail) * s.cfg.Channels
					if isSilent {
						s.ring.WriteZeros(totalSamples)
					} else {
						samples := unsafe.Slice((*float32)(unsafe.Pointer(data)), totalSamples)
						s.ring.Write(samples)
					}
				} else {
					rawBytes := int(avail) * native.blockAlign
					needDec := int(avail) * native.channels
					if len(decBuf) < needDec {
						decBuf = make([]float32, needDec)
					}
					if isSilent {
						clear(decBuf[:needDec])
					} else {
						raw := unsafe.Slice(data, rawBytes)
						DecodePCMToFloat32(raw, native.format, decBuf[:needDec])
					}
					needCh := int(avail) * s.cfg.Channels
					if len(chBuf) < needCh {
						chBuf = make([]float32, needCh)
					}
					nCh := ConvertChannels(decBuf[:needDec], native.channels, s.cfg.Channels, chBuf[:needCh])
					needRes := resampler.MaxOutputSamples(nCh)
					if len(resBuf) < needRes {
						resBuf = make([]float32, needRes)
					}
					nOut := resampler.Process(chBuf[:nCh], resBuf[:needRes])
					if nOut > 0 {
						s.ring.Write(resBuf[:nOut])
					}
				}
			}

			if err := acc.ReleaseBuffer(avail); err != nil {
				s.failStream(wrapDeviceErr("Capture.ReleaseBuffer", err))
				return
			}

			if s.ring.Available() >= s.frameSamples && len(s.dataCh) == 0 {
				select {
				case s.dataCh <- struct{}{}:
				default:
				}
			}
		}
	}
}

func (s *wasapiCaptureStream) setTermErr(err error) {
	s.errMu.Lock()
	if s.termErr == nil {
		s.termErr = err
	}
	s.errMu.Unlock()
}

func (s *wasapiCaptureStream) getTermErr() error {
	s.errMu.Lock()
	defer s.errMu.Unlock()
	if s.termErr != nil {
		return s.termErr
	}
	return ErrStreamClosed
}

func (s *wasapiCaptureStream) failStream(err error) {
	s.setTermErr(err)
	if s.cfg.OnDeviceLost != nil && !s.closed.Load() {
		go s.cfg.OnDeviceLost(err)
	}
}

func (s *wasapiCaptureStream) Device() DeviceInfo { return s.device }
func (s *wasapiCaptureStream) SampleRate() int    { return s.cfg.SampleRate }
func (s *wasapiCaptureStream) Channels() int      { return s.cfg.Channels }
func (s *wasapiCaptureStream) FrameSize() int     { return s.cfg.FrameSize }
func (s *wasapiCaptureStream) Overruns() uint64   { return s.ring.Overruns() }

func (s *wasapiCaptureStream) ReadFrame(ctx context.Context, dst []float32) error {
	if len(dst) < s.frameSamples {
		return fmt.Errorf("voice/audio: capture dst len=%d < %d", len(dst), s.frameSamples)
	}
	for {
		if s.ring.Available() >= s.frameSamples {
			s.ring.Read(dst[:s.frameSamples])
			return nil
		}
		select {
		case <-s.doneCh:
			if s.ring.Available() >= s.frameSamples {
				s.ring.Read(dst[:s.frameSamples])
				return nil
			}
			return s.getTermErr()
		case <-ctx.Done():
			return ctx.Err()
		case <-s.dataCh:
		}
	}
}

func (s *wasapiCaptureStream) Close() error {
	s.closeOnce.Do(func() {
		s.closed.Store(true)
		s.setTermErr(ErrStreamClosed)
		setWin32Event(s.stopEvent)
		<-s.doneCh
		_ = wca.CloseHandle(s.stopEvent)
	})
	return nil
}

// --- WASAPI PlaybackStream ---

type wasapiPlaybackStream struct {
	cfg          StreamConfig
	device       DeviceInfo
	ring         *Float32Ring
	frameSamples int

	stopEvent  uintptr
	doneCh     chan struct{}
	hasWritten atomic.Bool
	underflows atomic.Uint64

	errMu     sync.Mutex
	termErr   error
	closed    atomic.Bool
	closeOnce sync.Once
}

func openWASAPIPlayback(cfg StreamConfig) (*wasapiPlaybackStream, error) {
	frameSamples := cfg.FrameSize * cfg.Channels
	ringCap := wasapiRingMinSamples
	if ringCap < frameSamples*8 {
		ringCap = frameSamples * 8
	}

	stopEvent := wca.CreateEventExA(0, 0, wca.CREATE_EVENT_MANUAL_RESET, wca.EVENT_MODIFY_STATE|wca.SYNCHRONIZE)
	if stopEvent == 0 {
		return nil, errors.New("voice/audio: CreateEventExA(playbackStop) failed")
	}

	s := &wasapiPlaybackStream{
		cfg:          cfg,
		ring:         NewFloat32Ring(ringCap),
		frameSamples: frameSamples,
		stopEvent:    stopEvent,
		doneCh:       make(chan struct{}),
	}

	initCh := make(chan streamInitResult, 1)

	go s.runLoop(initCh)

	res := <-initCh
	if res.err != nil {
		_ = wca.CloseHandle(stopEvent)
		<-s.doneCh
		return nil, res.err
	}
	s.device = res.dev
	return s, nil
}

func (s *wasapiPlaybackStream) runLoop(initCh chan<- streamInitResult) {
	defer close(s.doneCh)

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	uninit, err := initCOMThread()
	if err != nil {
		initCh <- streamInitResult{err: err}
		return
	}
	defer uninit()

	revertMMCSS := boostProAudioThread()
	defer revertMMCSS()

	mmde, err := createDeviceEnumerator()
	if err != nil {
		initCh <- streamInitResult{err: err}
		return
	}
	defer mmde.Release()

	mmd, devInfo, err := resolveEndpoint(mmde, wca.ERender, DeviceKindPlayback, s.cfg.DeviceID)
	if err != nil {
		initCh <- streamInitResult{err: err}
		return
	}
	defer mmd.Release()

	ac, autoConv, native, err := initAudioClient(mmd, s.cfg)
	if err != nil {
		initCh <- streamInitResult{err: err}
		return
	}
	defer ac.Release()

	readyEvent := wca.CreateEventExA(0, 0, 0, wca.EVENT_MODIFY_STATE|wca.SYNCHRONIZE)
	if readyEvent == 0 {
		initCh <- streamInitResult{err: errors.New("voice/audio: CreateEventExA(renderReady) failed")}
		return
	}
	defer wca.CloseHandle(readyEvent)

	if err := ac.SetEventHandle(readyEvent); err != nil {
		initCh <- streamInitResult{err: fmt.Errorf("voice/audio: SetEventHandle(render): %w", err)}
		return
	}

	var bufferFrames uint32
	if err := ac.GetBufferSize(&bufferFrames); err != nil {
		initCh <- streamInitResult{err: fmt.Errorf("voice/audio: GetBufferSize(render): %w", err)}
		return
	}

	var arc *wca.IAudioRenderClient
	if err := ac.GetService(wca.IID_IAudioRenderClient, &arc); err != nil {
		initCh <- streamInitResult{err: fmt.Errorf("voice/audio: GetService(IAudioRenderClient): %w", err)}
		return
	}
	defer arc.Release()

	var (
		resampler   *LinearResampler
		srcScratch  []float32
		resScratch  []float32
		chanScratch []float32
		resQueue    []float32
	)
	if !autoConv {
		resampler, err = NewLinearResampler(s.cfg.SampleRate, native.sampleRate, s.cfg.Channels)
		if err != nil {
			initCh <- streamInitResult{err: err}
			return
		}
		maxSrcFrames := int(math.Ceil(float64(bufferFrames)*float64(s.cfg.SampleRate)/float64(native.sampleRate))) + 64
		srcScratch = make([]float32, maxSrcFrames*s.cfg.Channels)
		resScratch = make([]float32, resampler.MaxOutputSamples(len(srcScratch))+s.cfg.Channels*8)
		chanScratch = make([]float32, int(bufferFrames)*native.channels)
		resQueue = make([]float32, 0, int(bufferFrames)*s.cfg.Channels*2)
	}

	// Pre-fill initial render buffer with silence per WASAPI event-driven guidelines.
	{
		var data *byte
		if err := arc.GetBuffer(bufferFrames, &data); err != nil {
			initCh <- streamInitResult{err: fmt.Errorf("voice/audio: prefill GetBuffer: %w", err)}
			return
		}
		if err := arc.ReleaseBuffer(bufferFrames, wca.AUDCLNT_BUFFERFLAGS_SILENT); err != nil {
			initCh <- streamInitResult{err: fmt.Errorf("voice/audio: prefill ReleaseBuffer: %w", err)}
			return
		}
	}

	if err := ac.Start(); err != nil {
		initCh <- streamInitResult{err: fmt.Errorf("voice/audio: IAudioClient.Start(render): %w", err)}
		return
	}
	defer ac.Stop()

	initCh <- streamInitResult{dev: devInfo}

	waitHandles := []uintptr{s.stopEvent, readyEvent}
	for {
		dw := waitForMultipleEvents(waitHandles, 500)
		if dw == waitObject0 || s.closed.Load() {
			s.setTermErr(ErrStreamClosed)
			return
		}
		if dw == waitTimeout {
			continue
		}
		if dw != waitObject0+1 {
			s.failStream(fmt.Errorf("%w: WaitForMultipleObjects code=0x%x", ErrDeviceInvalidated, dw))
			return
		}

		var padding uint32
		if err := ac.GetCurrentPadding(&padding); err != nil {
			s.failStream(wrapDeviceErr("GetCurrentPadding", err))
			return
		}
		if padding >= bufferFrames {
			continue
		}
		avail := bufferFrames - padding

		var data *byte
		if err := arc.GetBuffer(avail, &data); err != nil {
			s.failStream(wrapDeviceErr("Render.GetBuffer", err))
			return
		}

		var releaseFlags uint32
		if autoConv {
			wantSamples := int(avail) * s.cfg.Channels
			dst := unsafe.Slice((*float32)(unsafe.Pointer(data)), wantSamples)
			got := s.ring.Read(dst)
			if got == 0 {
				if s.hasWritten.Load() {
					s.underflows.Add(1)
				}
				releaseFlags = wca.AUDCLNT_BUFFERFLAGS_SILENT
			} else if got < wantSamples {
				clear(dst[got:])
				s.underflows.Add(1)
			}
		} else {
			needResSamples := int(avail) * s.cfg.Channels
			for len(resQueue) < needResSamples {
				// Pull small chunks from ring into resampler until we have enough native-rate samples.
				chunk := srcScratch[:s.frameSamples]
				got := s.ring.Read(chunk)
				if got == 0 {
					break
				}
				// Ensure complete frames.
				got = (got / s.cfg.Channels) * s.cfg.Channels
				if got == 0 {
					break
				}
				nRes := resampler.Process(chunk[:got], resScratch)
				resQueue = append(resQueue, resScratch[:nRes]...)
			}
			if len(resQueue) == 0 {
				if s.hasWritten.Load() {
					s.underflows.Add(1)
				}
				releaseFlags = wca.AUDCLNT_BUFFERFLAGS_SILENT
			} else {
				if len(resQueue) < needResSamples {
					// Zero-pad underrun tail
					pad := needResSamples - len(resQueue)
					for i := 0; i < pad; i++ {
						resQueue = append(resQueue, 0)
					}
					s.underflows.Add(1)
				}
				needNativeSamples := int(avail) * native.channels
				if len(chanScratch) < needNativeSamples {
					chanScratch = make([]float32, needNativeSamples)
				}
				nCh := ConvertChannels(resQueue[:needResSamples], s.cfg.Channels, native.channels, chanScratch[:needNativeSamples])
				// Shift remaining queued samples to front without allocating.
				rem := copy(resQueue, resQueue[needResSamples:])
				resQueue = resQueue[:rem]

				outBytes := unsafe.Slice(data, int(avail)*native.blockAlign)
				EncodeFloat32ToPCM(chanScratch[:nCh], native.format, outBytes)
			}
		}

		if err := arc.ReleaseBuffer(avail, releaseFlags); err != nil {
			s.failStream(wrapDeviceErr("Render.ReleaseBuffer", err))
			return
		}
	}
}

func (s *wasapiPlaybackStream) setTermErr(err error) {
	s.errMu.Lock()
	if s.termErr == nil {
		s.termErr = err
	}
	s.errMu.Unlock()
}

func (s *wasapiPlaybackStream) getTermErr() error {
	s.errMu.Lock()
	defer s.errMu.Unlock()
	if s.termErr != nil {
		return s.termErr
	}
	return ErrStreamClosed
}

func (s *wasapiPlaybackStream) failStream(err error) {
	s.setTermErr(err)
	if s.cfg.OnDeviceLost != nil && !s.closed.Load() {
		go s.cfg.OnDeviceLost(err)
	}
}

func (s *wasapiPlaybackStream) Device() DeviceInfo  { return s.device }
func (s *wasapiPlaybackStream) SampleRate() int     { return s.cfg.SampleRate }
func (s *wasapiPlaybackStream) Channels() int       { return s.cfg.Channels }
func (s *wasapiPlaybackStream) FrameSize() int      { return s.cfg.FrameSize }
func (s *wasapiPlaybackStream) Underflows() uint64  { return s.underflows.Load() }

func (s *wasapiPlaybackStream) WriteFrame(pcm []float32) error {
	if len(pcm) != s.frameSamples {
		return fmt.Errorf("voice/audio: playback frame len=%d != %d", len(pcm), s.frameSamples)
	}
	if s.closed.Load() {
		return s.getTermErr()
	}
	select {
	case <-s.doneCh:
		return s.getTermErr()
	default:
	}
	if s.ring.WriteAll(pcm) {
		s.hasWritten.Store(true)
	}
	return nil
}

func (s *wasapiPlaybackStream) Close() error {
	s.closeOnce.Do(func() {
		s.closed.Store(true)
		s.setTermErr(ErrStreamClosed)
		setWin32Event(s.stopEvent)
		<-s.doneCh
		_ = wca.CloseHandle(s.stopEvent)
	})
	return nil
}

func wrapDeviceErr(op string, err error) error {
	if isDeviceLostError(err) {
		return fmt.Errorf("%w (%s: %v)", ErrDeviceInvalidated, op, err)
	}
	return fmt.Errorf("voice/audio: %s: %w", op, err)
}
