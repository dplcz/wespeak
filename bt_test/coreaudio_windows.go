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
	clsctxAll = 0x17 // CLSCTX_INPROC_SERVER | CLSCTX_INPROC_HANDLER | CLSCTX_LOCAL_SERVER | CLSCTX_REMOTE_SERVER

	eRender = 0

	deviceStateActive = 0x00000001

	eConsole    = 0
	eMultimedia = 1
)

var (
	// CLSID_MMDeviceEnumerator: {BCDE0395-E52F-467C-8E3D-C4579291692E}
	clsidMMDeviceEnumerator = guid{
		0xBCDE0395, 0xE52F, 0x467C,
		[8]byte{0x8E, 0x3D, 0xC4, 0x57, 0x92, 0x91, 0x69, 0x2E},
	}
	// IID_IMMDeviceEnumerator: {A95664D2-9614-4F35-A746-DE8DB63617E6}
	iidIMMDeviceEnumerator = guid{
		0xA95664D2, 0x9614, 0x4F35,
		[8]byte{0xA7, 0x46, 0xDE, 0x8D, 0xB6, 0x36, 0x17, 0xE6},
	}
	// CLSID_PolicyConfigClient: {870AF99C-171D-4F9E-AF0D-E63DF40C2BC9}
	clsidPolicyConfigClient = guid{
		0x870AF99C, 0x171D, 0x4F9E,
		[8]byte{0xAF, 0x0D, 0xE6, 0x3D, 0xF4, 0x0C, 0x2B, 0xC9},
	}
	// IID_IPolicyConfig (Win7/10/11): {F8679F50-850A-41CF-9C72-430F290290C8}
	iidIPolicyConfig = guid{
		0xF8679F50, 0x850A, 0x41CF,
		[8]byte{0x9C, 0x72, 0x43, 0x0F, 0x29, 0x02, 0x90, 0xC8},
	}
)

var (
	modOle32             = syscall.NewLazyDLL("ole32.dll")
	procCoCreateInstance = modOle32.NewProc("CoCreateInstance")
	procCoTaskMemFree    = modOle32.NewProc("CoTaskMemFree")

	procLstrlenW = modKernel32.NewProc("lstrlenW")
)

func coCreateInstance(clsid, iid *guid) (*comObject, error) {
	var out *comObject
	r1, _, _ := procCoCreateInstance.Call(
		uintptr(unsafe.Pointer(clsid)),
		0,
		uintptr(clsctxAll),
		uintptr(unsafe.Pointer(iid)),
		uintptr(unsafe.Pointer(&out)),
	)
	if hr := int32(uint32(r1)); hr < 0 {
		return nil, fmt.Errorf("CoCreateInstance failed: %s", formatHRESULT(hr))
	}
	if out == nil {
		return nil, errors.New("CoCreateInstance returned nil object")
	}
	return out, nil
}

func readAndFreeCoTaskPWSTR(ptr uintptr) string {
	if ptr == 0 {
		return ""
	}
	defer func() {
		_, _, _ = procCoTaskMemFree.Call(ptr)
	}()

	n, _, _ := procLstrlenW.Call(ptr)
	if n == 0 {
		return ""
	}
	buf := make([]uint16, n)
	_, _, _ = procRtlMoveMemory.Call(
		uintptr(unsafe.Pointer(&buf[0])),
		ptr,
		n*2,
	)
	return string(utf16.Decode(buf))
}

func getMMDeviceID(dev *comObject) (string, error) {
	var pwszID uintptr
	// IMMDevice::GetId (vtable slot 5)
	r1, _, _ := syscall.SyscallN(
		dev.vtbl[5],
		uintptr(unsafe.Pointer(dev)),
		uintptr(unsafe.Pointer(&pwszID)),
	)
	if hr := int32(uint32(r1)); hr < 0 {
		return "", fmt.Errorf("IMMDevice.GetId failed: %s", formatHRESULT(hr))
	}
	return readAndFreeCoTaskPWSTR(pwszID), nil
}

// getDefaultAndActiveRenderEndpointIDs returns the current default render endpoint ID
// (eConsole) along with all active render endpoint IDs.
func getDefaultAndActiveRenderEndpointIDs() (defaultID string, activeIDs []string, err error) {
	enumerator, err := coCreateInstance(&clsidMMDeviceEnumerator, &iidIMMDeviceEnumerator)
	if err != nil {
		return "", nil, fmt.Errorf("create MMDeviceEnumerator: %w", err)
	}
	defer enumerator.release()

	var defDev *comObject
	// IMMDeviceEnumerator::GetDefaultAudioEndpoint (vtable slot 4)
	r1, _, _ := syscall.SyscallN(
		enumerator.vtbl[4],
		uintptr(unsafe.Pointer(enumerator)),
		uintptr(eRender),
		uintptr(eConsole),
		uintptr(unsafe.Pointer(&defDev)),
	)
	if hr := int32(uint32(r1)); hr < 0 {
		return "", nil, fmt.Errorf("GetDefaultAudioEndpoint failed: %s", formatHRESULT(hr))
	}
	if defDev != nil {
		defaultID, err = getMMDeviceID(defDev)
		defDev.release()
		if err != nil {
			return "", nil, err
		}
	}

	var collection *comObject
	// IMMDeviceEnumerator::EnumAudioEndpoints (vtable slot 3)
	r1, _, _ = syscall.SyscallN(
		enumerator.vtbl[3],
		uintptr(unsafe.Pointer(enumerator)),
		uintptr(eRender),
		uintptr(deviceStateActive),
		uintptr(unsafe.Pointer(&collection)),
	)
	if hr := int32(uint32(r1)); hr < 0 {
		return "", nil, fmt.Errorf("EnumAudioEndpoints failed: %s", formatHRESULT(hr))
	}
	if collection == nil {
		return defaultID, nil, nil
	}
	defer collection.release()

	var count uint32
	// IMMDeviceCollection::GetCount (vtable slot 3)
	r1, _, _ = syscall.SyscallN(
		collection.vtbl[3],
		uintptr(unsafe.Pointer(collection)),
		uintptr(unsafe.Pointer(&count)),
	)
	if hr := int32(uint32(r1)); hr < 0 {
		return "", nil, fmt.Errorf("IMMDeviceCollection.GetCount failed: %s", formatHRESULT(hr))
	}

	activeIDs = make([]string, 0, count)
	for i := uint32(0); i < count; i++ {
		var dev *comObject
		// IMMDeviceCollection::Item (vtable slot 4)
		r1, _, _ = syscall.SyscallN(
			collection.vtbl[4],
			uintptr(unsafe.Pointer(collection)),
			uintptr(i),
			uintptr(unsafe.Pointer(&dev)),
		)
		if hr := int32(uint32(r1)); hr < 0 {
			return "", nil, fmt.Errorf("IMMDeviceCollection.Item(%d) failed: %s", i, formatHRESULT(hr))
		}
		if dev == nil {
			continue
		}
		id, idErr := getMMDeviceID(dev)
		dev.release()
		if idErr != nil {
			return "", nil, idErr
		}
		if id != "" {
			activeIDs = append(activeIDs, id)
		}
	}
	return defaultID, activeIDs, nil
}

func setDefaultEndpoint(policy *comObject, deviceID string, role uint32) error {
	idPtr, err := syscall.UTF16PtrFromString(deviceID)
	if err != nil {
		return err
	}
	// IPolicyConfig::SetDefaultEndpoint (vtable slot 13)
	r1, _, _ := syscall.SyscallN(
		policy.vtbl[13],
		uintptr(unsafe.Pointer(policy)),
		uintptr(unsafe.Pointer(idPtr)),
		uintptr(role),
	)
	runtime.KeepAlive(idPtr)
	if hr := int32(uint32(r1)); hr < 0 {
		return fmt.Errorf("IPolicyConfig.SetDefaultEndpoint(role=%d) failed: %s", role, formatHRESULT(hr))
	}
	return nil
}

// BounceDefaultAudioEndpoint briefly switches the Windows default render endpoint
// (eConsole + eMultimedia) to another active output device and immediately restores
// the original default endpoint. This forces Core Audio / Audiosrv to rebind the
// Windows 11 A2DP Sink audio rendering pipeline without manual Volume Mixer clicks.
func BounceDefaultAudioEndpoint(ctx context.Context, settleDelay time.Duration) (origID, altID string, err error) {
	origID, activeIDs, err := getDefaultAndActiveRenderEndpointIDs()
	if err != nil {
		return "", "", err
	}
	if origID == "" {
		return "", "", errors.New("no default audio render endpoint found")
	}
	for _, id := range activeIDs {
		if id != origID {
			altID = id
			break
		}
	}
	if altID == "" {
		return origID, "", fmt.Errorf("only 1 active audio render endpoint found (%s); at least 2 enabled playback devices are required to bounce the route", origID)
	}

	policy, err := coCreateInstance(&clsidPolicyConfigClient, &iidIPolicyConfig)
	if err != nil {
		return origID, altID, fmt.Errorf("create PolicyConfigClient: %w", err)
	}
	defer policy.release()

	switched := false
	defer func() {
		if !switched {
			return
		}
		// Always restore the user's original default endpoint even if ctx was canceled.
		restoreErr1 := setDefaultEndpoint(policy, origID, eConsole)
		restoreErr2 := setDefaultEndpoint(policy, origID, eMultimedia)
		if err == nil {
			if restoreErr1 != nil {
				err = fmt.Errorf("restore original default endpoint (eConsole): %w", restoreErr1)
			} else if restoreErr2 != nil {
				err = fmt.Errorf("restore original default endpoint (eMultimedia): %w", restoreErr2)
			}
		}
	}()

	if err = setDefaultEndpoint(policy, altID, eConsole); err != nil {
		return origID, altID, fmt.Errorf("switch to alternate endpoint (eConsole): %w", err)
	}
	switched = true
	if err = setDefaultEndpoint(policy, altID, eMultimedia); err != nil {
		return origID, altID, fmt.Errorf("switch to alternate endpoint (eMultimedia): %w", err)
	}

	if settleDelay > 0 {
		timer := time.NewTimer(settleDelay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return origID, altID, ctx.Err()
		case <-timer.C:
		}
	}

	return origID, altID, nil
}
