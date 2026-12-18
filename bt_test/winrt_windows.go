//go:build windows

package main

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"
)

const (
	roInitMultiThreaded = 1

	hresultOK              int32 = 0
	hresultFalse           int32 = 1
	hresultRPCChangedMode  int32 = -2147417850 // 0x80010106
	hresultClassNotReg     int32 = -2147221164 // 0x80040154
	hresultElementNotFound int32 = -2147023728 // 0x80070490

	asyncStatusStarted   int32 = 0
	asyncStatusCompleted int32 = 1
	asyncStatusCanceled  int32 = 2
	asyncStatusError     int32 = 3

	classAudioPlaybackConnection = "Windows.Media.Audio.AudioPlaybackConnection"
	classDeviceInformation       = "Windows.Devices.Enumeration.DeviceInformation"
)

type guid struct {
	Data1 uint32
	Data2 uint16
	Data3 uint16
	Data4 [8]byte
}

var (
	// Windows.Media.Audio.IAudioPlaybackConnectionStatics
	iidIAudioPlaybackConnectionStatics = guid{
		0xE60963A2, 0x69E6, 0x5FFC,
		[8]byte{0x9E, 0x13, 0x82, 0x4A, 0x85, 0x21, 0x3D, 0xAF},
	}
	// Windows.Media.Audio.IAudioPlaybackConnection
	iidIAudioPlaybackConnection = guid{
		0x1A4C1DEA, 0xCAFC, 0x50E7,
		[8]byte{0x87, 0x18, 0xEA, 0x3F, 0x81, 0xCB, 0xFA, 0x51},
	}
	// Windows.Media.Audio.IAudioPlaybackConnectionOpenResult
	iidIAudioPlaybackConnectionOpenResult = guid{
		0x4E656AEF, 0x39F9, 0x5FC9,
		[8]byte{0xA5, 0x19, 0xA5, 0xBB, 0xFD, 0x9F, 0xE9, 0x21},
	}
	// Windows.Devices.Enumeration.IDeviceInformationStatics
	iidIDeviceInformationStatics = guid{
		0xC17F100E, 0x3A46, 0x4A78,
		[8]byte{0x80, 0x13, 0x76, 0x9D, 0xC9, 0xB9, 0x73, 0x90},
	}
	// Windows.Foundation.IAsyncInfo
	iidIAsyncInfo = guid{
		0x00000036, 0x0000, 0x0000,
		[8]byte{0xC0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46},
	}
	// Windows.Foundation.IClosable
	iidIClosable = guid{
		0x30D5A829, 0x7FA4, 0x4026,
		[8]byte{0x83, 0xBB, 0xD7, 0x5B, 0xAE, 0x4E, 0xA9, 0x9E},
	}
)

var (
	modCombase                 = syscall.NewLazyDLL("combase.dll")
	procRoInitialize           = modCombase.NewProc("RoInitialize")
	procRoUninitialize         = modCombase.NewProc("RoUninitialize")
	procRoGetActivationFactory = modCombase.NewProc("RoGetActivationFactory")
	procWindowsCreateString    = modCombase.NewProc("WindowsCreateString")
	procWindowsDeleteString    = modCombase.NewProc("WindowsDeleteString")
	procWindowsGetStringRawBuf = modCombase.NewProc("WindowsGetStringRawBuffer")

	modKernel32       = syscall.NewLazyDLL("kernel32.dll")
	procRtlMoveMemory = modKernel32.NewProc("RtlMoveMemory")
)

type comObject struct {
	vtbl *[32]uintptr
}

func (o *comObject) queryInterface(iid *guid) (*comObject, error) {
	if o == nil {
		return nil, errors.New("winrt: nil COM object")
	}
	var out *comObject
	r1, _, _ := syscall.SyscallN(
		o.vtbl[0],
		uintptr(unsafe.Pointer(o)),
		uintptr(unsafe.Pointer(iid)),
		uintptr(unsafe.Pointer(&out)),
	)
	if hr := int32(uint32(r1)); hr < 0 {
		return nil, fmt.Errorf("QueryInterface failed: %s", formatHRESULT(hr))
	}
	return out, nil
}

func (o *comObject) release() {
	if o == nil {
		return
	}
	_, _, _ = syscall.SyscallN(o.vtbl[2], uintptr(unsafe.Pointer(o)))
}

type hstring uintptr

func newHString(s string) (hstring, error) {
	if s == "" {
		return 0, nil
	}
	u16 := utf16.Encode([]rune(s))
	var hs hstring
	r1, _, _ := procWindowsCreateString.Call(
		uintptr(unsafe.Pointer(&u16[0])),
		uintptr(uint32(len(u16))),
		uintptr(unsafe.Pointer(&hs)),
	)
	runtime.KeepAlive(u16)
	if hr := int32(uint32(r1)); hr < 0 {
		return 0, fmt.Errorf("WindowsCreateString failed: %s", formatHRESULT(hr))
	}
	return hs, nil
}

func (h hstring) delete() {
	if h == 0 {
		return
	}
	_, _, _ = procWindowsDeleteString.Call(uintptr(h))
}

func (h hstring) toGoString() string {
	if h == 0 {
		return ""
	}
	var length uint32
	rawPtr, _, _ := procWindowsGetStringRawBuf.Call(
		uintptr(h),
		uintptr(unsafe.Pointer(&length)),
	)
	if rawPtr == 0 || length == 0 {
		return ""
	}
	// Copy via RtlMoveMemory into a Go-owned slice to keep go vet / checkptr 100% clean.
	buf := make([]uint16, length)
	_, _, _ = procRtlMoveMemory.Call(
		uintptr(unsafe.Pointer(&buf[0])),
		rawPtr,
		uintptr(length)*2,
	)
	return string(utf16.Decode(buf))
}

// initWinRT initializes the Windows Runtime on the calling OS thread (MTA).
// Caller must keep the goroutine locked to the OS thread (runtime.LockOSThread)
// and call the returned cleanup function before unlocking.
func initWinRT() (cleanup func(), err error) {
	for _, p := range []*syscall.LazyProc{
		procRoInitialize,
		procRoUninitialize,
		procRoGetActivationFactory,
		procWindowsCreateString,
		procWindowsDeleteString,
		procWindowsGetStringRawBuf,
		procRtlMoveMemory,
	} {
		if err := p.Find(); err != nil {
			return nil, fmt.Errorf("WinRT runtime unavailable (%s): %w", p.Name, err)
		}
	}

	r1, _, _ := procRoInitialize.Call(uintptr(roInitMultiThreaded))
	hr := int32(uint32(r1))
	switch hr {
	case hresultOK, hresultFalse:
		return func() {
			_, _, _ = procRoUninitialize.Call()
		}, nil
	case hresultRPCChangedMode:
		// Thread already initialized in STA; valid to proceed without uninitializing.
		return func() {}, nil
	default:
		return nil, fmt.Errorf("RoInitialize failed: %s", formatHRESULT(hr))
	}
}

func getActivationFactory(className string, iid *guid) (*comObject, error) {
	hs, err := newHString(className)
	if err != nil {
		return nil, err
	}
	defer hs.delete()

	var factory *comObject
	r1, _, _ := procRoGetActivationFactory.Call(
		uintptr(hs),
		uintptr(unsafe.Pointer(iid)),
		uintptr(unsafe.Pointer(&factory)),
	)
	if hr := int32(uint32(r1)); hr < 0 {
		if hr == hresultClassNotReg && className == classAudioPlaybackConnection {
			return nil, fmt.Errorf("AudioPlaybackConnection is not registered (%s); Windows 10 2004 (Build 19041) or newer is required", formatHRESULT(hr))
		}
		return nil, fmt.Errorf("RoGetActivationFactory(%s) failed: %s", className, formatHRESULT(hr))
	}
	return factory, nil
}

// GetAudioPlaybackSelector returns the AQS filter string for paired A2DP Sink devices.
func GetAudioPlaybackSelector() (string, error) {
	statics, err := getActivationFactory(classAudioPlaybackConnection, &iidIAudioPlaybackConnectionStatics)
	if err != nil {
		return "", err
	}
	defer statics.release()

	var hs hstring
	// IAudioPlaybackConnectionStatics::GetDeviceSelector (vtable slot 6)
	r1, _, _ := syscall.SyscallN(
		statics.vtbl[6],
		uintptr(unsafe.Pointer(statics)),
		uintptr(unsafe.Pointer(&hs)),
	)
	if hr := int32(uint32(r1)); hr < 0 {
		return "", fmt.Errorf("GetDeviceSelector failed: %s", formatHRESULT(hr))
	}
	defer hs.delete()
	return hs.toGoString(), nil
}

// ListAudioPlaybackDevices enumerates all paired Bluetooth devices supporting A2DP Sink.
func ListAudioPlaybackDevices(ctx context.Context) ([]Device, error) {
	selector, err := GetAudioPlaybackSelector()
	if err != nil {
		return nil, err
	}
	if selector == "" {
		return nil, errors.New("AudioPlaybackConnection.GetDeviceSelector returned empty string")
	}

	statics, err := getActivationFactory(classDeviceInformation, &iidIDeviceInformationStatics)
	if err != nil {
		return nil, err
	}
	defer statics.release()

	aqsHS, err := newHString(selector)
	if err != nil {
		return nil, err
	}
	defer aqsHS.delete()

	var asyncOp *comObject
	// IDeviceInformationStatics::FindAllAsyncAqsFilter (vtable slot 10)
	r1, _, _ := syscall.SyscallN(
		statics.vtbl[10],
		uintptr(unsafe.Pointer(statics)),
		uintptr(aqsHS),
		uintptr(unsafe.Pointer(&asyncOp)),
	)
	if hr := int32(uint32(r1)); hr < 0 {
		return nil, fmt.Errorf("DeviceInformation.FindAllAsyncAqsFilter failed: %s", formatHRESULT(hr))
	}
	defer asyncOp.release()
	defer closeAsyncInfo(asyncOp)

	if err := waitAsyncInfo(ctx, asyncOp); err != nil {
		return nil, fmt.Errorf("DeviceInformation.FindAllAsyncAqsFilter wait: %w", err)
	}

	var collection *comObject
	// IAsyncOperation<DeviceInformationCollection>::GetResults (vtable slot 8)
	r1, _, _ = syscall.SyscallN(
		asyncOp.vtbl[8],
		uintptr(unsafe.Pointer(asyncOp)),
		uintptr(unsafe.Pointer(&collection)),
	)
	if hr := int32(uint32(r1)); hr < 0 {
		return nil, fmt.Errorf("IAsyncOperation.GetResults failed: %s", formatHRESULT(hr))
	}
	if collection == nil {
		return nil, nil
	}
	defer collection.release()

	var count uint32
	// IVectorView<DeviceInformation>::get_Size (vtable slot 7)
	r1, _, _ = syscall.SyscallN(
		collection.vtbl[7],
		uintptr(unsafe.Pointer(collection)),
		uintptr(unsafe.Pointer(&count)),
	)
	if hr := int32(uint32(r1)); hr < 0 {
		return nil, fmt.Errorf("DeviceInformationCollection.get_Size failed: %s", formatHRESULT(hr))
	}

	devices := make([]Device, 0, count)
	for i := uint32(0); i < count; i++ {
		var item *comObject
		// IVectorView<DeviceInformation>::GetAt (vtable slot 6)
		r1, _, _ = syscall.SyscallN(
			collection.vtbl[6],
			uintptr(unsafe.Pointer(collection)),
			uintptr(i),
			uintptr(unsafe.Pointer(&item)),
		)
		if hr := int32(uint32(r1)); hr < 0 {
			return nil, fmt.Errorf("DeviceInformationCollection.GetAt(%d) failed: %s", i, formatHRESULT(hr))
		}
		if item == nil {
			continue
		}

		dev, err := readDeviceInfo(item)
		item.release()
		if err != nil {
			return nil, err
		}
		devices = append(devices, dev)
	}
	return devices, nil
}

func readDeviceInfo(item *comObject) (Device, error) {
	var idHS, nameHS hstring
	var enabled byte

	// IDeviceInformation::get_Id (vtable slot 6)
	r1, _, _ := syscall.SyscallN(item.vtbl[6], uintptr(unsafe.Pointer(item)), uintptr(unsafe.Pointer(&idHS)))
	if hr := int32(uint32(r1)); hr < 0 {
		return Device{}, fmt.Errorf("IDeviceInformation.get_Id failed: %s", formatHRESULT(hr))
	}
	defer idHS.delete()

	// IDeviceInformation::get_Name (vtable slot 7)
	r1, _, _ = syscall.SyscallN(item.vtbl[7], uintptr(unsafe.Pointer(item)), uintptr(unsafe.Pointer(&nameHS)))
	if hr := int32(uint32(r1)); hr < 0 {
		return Device{}, fmt.Errorf("IDeviceInformation.get_Name failed: %s", formatHRESULT(hr))
	}
	defer nameHS.delete()

	// IDeviceInformation::get_IsEnabled (vtable slot 8)
	r1, _, _ = syscall.SyscallN(item.vtbl[8], uintptr(unsafe.Pointer(item)), uintptr(unsafe.Pointer(&enabled)))
	if hr := int32(uint32(r1)); hr < 0 {
		return Device{}, fmt.Errorf("IDeviceInformation.get_IsEnabled failed: %s", formatHRESULT(hr))
	}

	return Device{
		ID:        idHS.toGoString(),
		Name:      nameHS.toGoString(),
		IsEnabled: enabled != 0,
	}, nil
}

// waitAsyncInfo polls IAsyncInfo.Status until completion or context cancellation.
// Polling avoids Go syscall.NewCallback cross-thread WinRT delegate traps.
func waitAsyncInfo(ctx context.Context, asyncObj *comObject) error {
	info, err := asyncObj.queryInterface(&iidIAsyncInfo)
	if err != nil {
		return err
	}
	defer info.release()

	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()

	for {
		var status int32
		// IAsyncInfo::get_Status (vtable slot 7)
		r1, _, _ := syscall.SyscallN(
			info.vtbl[7],
			uintptr(unsafe.Pointer(info)),
			uintptr(unsafe.Pointer(&status)),
		)
		if hr := int32(uint32(r1)); hr < 0 {
			return fmt.Errorf("IAsyncInfo.get_Status failed: %s", formatHRESULT(hr))
		}

		switch status {
		case asyncStatusCompleted:
			return nil
		case asyncStatusCanceled:
			return context.Canceled
		case asyncStatusError:
			var errCode int32
			// IAsyncInfo::get_ErrorCode (vtable slot 8)
			_, _, _ = syscall.SyscallN(
				info.vtbl[8],
				uintptr(unsafe.Pointer(info)),
				uintptr(unsafe.Pointer(&errCode)),
			)
			return fmt.Errorf("async operation failed with HRESULT %s", formatHRESULT(errCode))
		}

		select {
		case <-ctx.Done():
			// IAsyncInfo::Cancel (vtable slot 9)
			_, _, _ = syscall.SyscallN(info.vtbl[9], uintptr(unsafe.Pointer(info)))
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

// closeAsyncInfo invokes IAsyncInfo::Close() to release WinRT async state
// machine resources before releasing the COM reference. Must be called after
// GetResults() (LIFO defer right after defer asyncObj.release()).
func closeAsyncInfo(asyncObj *comObject) {
	if asyncObj == nil {
		return
	}
	info, err := asyncObj.queryInterface(&iidIAsyncInfo)
	if err != nil {
		return
	}
	defer info.release()

	// IAsyncInfo::Close (vtable slot 10)
	_, _, _ = syscall.SyscallN(info.vtbl[10], uintptr(unsafe.Pointer(info)))
}

// PlaybackConnection wraps Windows.Media.Audio.AudioPlaybackConnection.
type PlaybackConnection struct {
	obj *comObject
}

// TryCreateConnection wraps AudioPlaybackConnection.TryCreateFromId(deviceID).
func TryCreateConnection(deviceID string) (*PlaybackConnection, error) {
	statics, err := getActivationFactory(classAudioPlaybackConnection, &iidIAudioPlaybackConnectionStatics)
	if err != nil {
		return nil, err
	}
	defer statics.release()

	idHS, err := newHString(deviceID)
	if err != nil {
		return nil, err
	}
	defer idHS.delete()

	var conn *comObject
	// IAudioPlaybackConnectionStatics::TryCreateFromId (vtable slot 7)
	r1, _, _ := syscall.SyscallN(
		statics.vtbl[7],
		uintptr(unsafe.Pointer(statics)),
		uintptr(idHS),
		uintptr(unsafe.Pointer(&conn)),
	)
	if hr := int32(uint32(r1)); hr < 0 {
		if hr == hresultElementNotFound {
			return nil, fmt.Errorf("device ID not found (%s)", formatHRESULT(hr))
		}
		return nil, fmt.Errorf("TryCreateFromId failed: %s", formatHRESULT(hr))
	}
	if conn == nil {
		return nil, errors.New("TryCreateFromId returned nil (device does not support AudioPlaybackConnection or ID is invalid)")
	}
	return &PlaybackConnection{obj: conn}, nil
}

// Start synchronously enables the Bluetooth A2DP Sink endpoint for this paired device.
func (c *PlaybackConnection) Start() error {
	if c == nil || c.obj == nil {
		return errors.New("connection is closed")
	}
	// IAudioPlaybackConnection::Start (vtable slot 6)
	r1, _, _ := syscall.SyscallN(c.obj.vtbl[6], uintptr(unsafe.Pointer(c.obj)))
	if hr := int32(uint32(r1)); hr < 0 {
		return fmt.Errorf("AudioPlaybackConnection.Start failed: %s", formatHRESULT(hr))
	}
	return nil
}

// StartAsync asynchronously enables the Bluetooth A2DP Sink endpoint and supports context cancellation.
func (c *PlaybackConnection) StartAsync(ctx context.Context) error {
	if c == nil || c.obj == nil {
		return errors.New("connection is closed")
	}
	var asyncAct *comObject
	// IAudioPlaybackConnection::StartAsync (vtable slot 7)
	r1, _, _ := syscall.SyscallN(
		c.obj.vtbl[7],
		uintptr(unsafe.Pointer(c.obj)),
		uintptr(unsafe.Pointer(&asyncAct)),
	)
	if hr := int32(uint32(r1)); hr < 0 {
		return fmt.Errorf("AudioPlaybackConnection.StartAsync failed: %s", formatHRESULT(hr))
	}
	if asyncAct == nil {
		return errors.New("AudioPlaybackConnection.StartAsync returned nil IAsyncAction")
	}
	defer asyncAct.release()
	defer closeAsyncInfo(asyncAct)

	if err := waitAsyncInfo(ctx, asyncAct); err != nil {
		return fmt.Errorf("AudioPlaybackConnection.StartAsync wait: %w", err)
	}

	// IAsyncAction::GetResults (vtable slot 8)
	r1, _, _ = syscall.SyscallN(asyncAct.vtbl[8], uintptr(unsafe.Pointer(asyncAct)))
	if hr := int32(uint32(r1)); hr < 0 {
		return fmt.Errorf("AudioPlaybackConnection.StartAsync GetResults failed: %s", formatHRESULT(hr))
	}
	return nil
}

// Open synchronously initiates the Bluetooth audio connection with the remote device.
func (c *PlaybackConnection) Open() (OpenResult, error) {
	if c == nil || c.obj == nil {
		return OpenResult{}, errors.New("connection is closed")
	}
	var resObj *comObject
	// IAudioPlaybackConnection::Open (vtable slot 10)
	r1, _, _ := syscall.SyscallN(
		c.obj.vtbl[10],
		uintptr(unsafe.Pointer(c.obj)),
		uintptr(unsafe.Pointer(&resObj)),
	)
	if hr := int32(uint32(r1)); hr < 0 {
		return OpenResult{}, fmt.Errorf("AudioPlaybackConnection.Open failed: %s", formatHRESULT(hr))
	}
	if resObj == nil {
		return OpenResult{}, errors.New("AudioPlaybackConnection.Open returned nil result")
	}
	defer resObj.release()
	return readOpenResult(resObj)
}

// OpenAsync asynchronously initiates the Bluetooth audio connection and supports context cancellation.
func (c *PlaybackConnection) OpenAsync(ctx context.Context) (OpenResult, error) {
	if c == nil || c.obj == nil {
		return OpenResult{}, errors.New("connection is closed")
	}
	var asyncOp *comObject
	// IAudioPlaybackConnection::OpenAsync (vtable slot 11)
	r1, _, _ := syscall.SyscallN(
		c.obj.vtbl[11],
		uintptr(unsafe.Pointer(c.obj)),
		uintptr(unsafe.Pointer(&asyncOp)),
	)
	if hr := int32(uint32(r1)); hr < 0 {
		return OpenResult{}, fmt.Errorf("AudioPlaybackConnection.OpenAsync failed: %s", formatHRESULT(hr))
	}
	if asyncOp == nil {
		return OpenResult{}, errors.New("AudioPlaybackConnection.OpenAsync returned nil IAsyncOperation")
	}
	defer asyncOp.release()
	defer closeAsyncInfo(asyncOp)

	if err := waitAsyncInfo(ctx, asyncOp); err != nil {
		return OpenResult{}, fmt.Errorf("AudioPlaybackConnection.OpenAsync wait: %w", err)
	}

	var resObj *comObject
	// IAsyncOperation<AudioPlaybackConnectionOpenResult>::GetResults (vtable slot 8)
	r1, _, _ = syscall.SyscallN(
		asyncOp.vtbl[8],
		uintptr(unsafe.Pointer(asyncOp)),
		uintptr(unsafe.Pointer(&resObj)),
	)
	if hr := int32(uint32(r1)); hr < 0 {
		return OpenResult{}, fmt.Errorf("AudioPlaybackConnection.OpenAsync GetResults failed: %s", formatHRESULT(hr))
	}
	if resObj == nil {
		return OpenResult{}, errors.New("AudioPlaybackConnection.OpenAsync returned nil result")
	}
	defer resObj.release()
	return readOpenResult(resObj)
}

func readOpenResult(resObj *comObject) (OpenResult, error) {
	var status int32
	// IAudioPlaybackConnectionOpenResult::get_Status (vtable slot 6)
	r1, _, _ := syscall.SyscallN(
		resObj.vtbl[6],
		uintptr(unsafe.Pointer(resObj)),
		uintptr(unsafe.Pointer(&status)),
	)
	if hr := int32(uint32(r1)); hr < 0 {
		return OpenResult{}, fmt.Errorf("OpenResult.get_Status failed: %s", formatHRESULT(hr))
	}

	var extErr int32
	// IAudioPlaybackConnectionOpenResult::get_ExtendedError (vtable slot 7)
	r1, _, _ = syscall.SyscallN(
		resObj.vtbl[7],
		uintptr(unsafe.Pointer(resObj)),
		uintptr(unsafe.Pointer(&extErr)),
	)
	if hr := int32(uint32(r1)); hr < 0 {
		return OpenResult{}, fmt.Errorf("OpenResult.get_ExtendedError failed: %s", formatHRESULT(hr))
	}

	return OpenResult{
		Status:        OpenResultStatus(status),
		ExtendedError: extErr,
	}, nil
}

// State returns the current AudioPlaybackConnectionState (Closed / Opened).
func (c *PlaybackConnection) State() (ConnectionState, error) {
	if c == nil || c.obj == nil {
		return ConnectionStateClosed, errors.New("connection is closed")
	}
	var state int32
	// IAudioPlaybackConnection::get_State (vtable slot 9)
	r1, _, _ := syscall.SyscallN(
		c.obj.vtbl[9],
		uintptr(unsafe.Pointer(c.obj)),
		uintptr(unsafe.Pointer(&state)),
	)
	if hr := int32(uint32(r1)); hr < 0 {
		return ConnectionStateClosed, fmt.Errorf("AudioPlaybackConnection.get_State failed: %s", formatHRESULT(hr))
	}
	return ConnectionState(state), nil
}

// DeviceID returns the WinRT DeviceId bound to this connection.
func (c *PlaybackConnection) DeviceID() (string, error) {
	if c == nil || c.obj == nil {
		return "", errors.New("connection is closed")
	}
	var hs hstring
	// IAudioPlaybackConnection::get_DeviceId (vtable slot 8)
	r1, _, _ := syscall.SyscallN(
		c.obj.vtbl[8],
		uintptr(unsafe.Pointer(c.obj)),
		uintptr(unsafe.Pointer(&hs)),
	)
	if hr := int32(uint32(r1)); hr < 0 {
		return "", fmt.Errorf("AudioPlaybackConnection.get_DeviceId failed: %s", formatHRESULT(hr))
	}
	defer hs.delete()
	return hs.toGoString(), nil
}

// Close invokes IClosable::Close() and releases the underlying COM object.
func (c *PlaybackConnection) Close() error {
	if c == nil || c.obj == nil {
		return nil
	}
	obj := c.obj
	c.obj = nil
	defer obj.release()

	closable, err := obj.queryInterface(&iidIClosable)
	if err != nil {
		return err
	}
	defer closable.release()

	// IClosable::Close (vtable slot 6)
	r1, _, _ := syscall.SyscallN(closable.vtbl[6], uintptr(unsafe.Pointer(closable)))
	if hr := int32(uint32(r1)); hr < 0 {
		return fmt.Errorf("IClosable.Close failed: %s", formatHRESULT(hr))
	}
	return nil
}
