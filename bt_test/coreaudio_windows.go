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
	clsctxAll         = 0x17
	eRender           = 0
	eConsole          = 0
	eMultimedia       = 1
	deviceStateActive = 0x00000001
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
	// CLSID_CPolicyConfigClient: {870AF99C-171D-4F9E-AF0D-E63DF40C2BC9}
	clsidCPolicyConfigClient = guid{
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
	procLstrlenW         = modKernel32.NewProc("lstrlenW")
)

func coCreateInstance(clsid, iid *guid) (*comObject, error) {
	var obj *comObject
	r1, _, _ := procCoCreateInstance.Call(
		uintptr(unsafe.Pointer(clsid)),
		0,
		uintptr(clsctxAll),
		uintptr(unsafe.Pointer(iid)),
		uintptr(unsafe.Pointer(&obj)),
	)
	if hr := int32(uint32(r1)); hr < 0 {
		return nil, fmt.Errorf("CoCreateInstance failed: %s", formatHRESULT(hr))
	}
	if obj == nil {
		return nil, errors.New("CoCreateInstance returned nil object")
	}
	return obj, nil
}

func readAndFreeCoTaskMemWStr(ptr uintptr) string {
	if ptr == 0 {
		return ""
	}
	defer procCoTaskMemFree.Call(ptr)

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
	var idPtr uintptr
	// IMMDevice::GetId (vtable slot 5)
	r1, _, _ := syscall.SyscallN(
		dev.vtbl[5],
		uintptr(unsafe.Pointer(dev)),
		uintptr(unsafe.Pointer(&idPtr)),
	)
	if hr := int32(uint32(r1)); hr < 0 {
		return "", fmt.Errorf("IMMDevice.GetId failed: %s", formatHRESULT(hr))
	}
	return readAndFreeCoTaskMemWStr(idPtr), nil
}

// ListActiveRenderEndpoints returns the current default render endpoint ID (eConsole)
// and the list of all active render endpoint IDs on the system.
func ListActiveRenderEndpoints() (defaultID string, allIDs []string, err error) {
	enumObj, err := coCreateInstance(&clsidMMDeviceEnumerator, &iidIMMDeviceEnumerator)
	if err != nil {
		return "", nil, fmt.Errorf("create MMDeviceEnumerator: %w", err)
	}
	defer enumObj.release()

	var defDev *comObject
	// IMMDeviceEnumerator::GetDefaultAudioEndpoint (vtable slot 4)
	r1, _, _ := syscall.SyscallN(
		enumObj.vtbl[4],
		uintptr(unsafe.Pointer(enumObj)),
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

	var coll *comObject
	// IMMDeviceEnumerator::EnumAudioEndpoints (vtable slot 3)
	r1, _, _ = syscall.SyscallN(
		enumObj.vtbl[3],
		uintptr(unsafe.Pointer(enumObj)),
		uintptr(eRender),
		uintptr(deviceStateActive),
		uintptr(unsafe.Pointer(&coll)),
	)
	if hr := int32(uint32(r1)); hr < 0 {
		return "", nil, fmt.Errorf("EnumAudioEndpoints failed: %s", formatHRESULT(hr))
	}
	if coll == nil {
		return defaultID, nil, nil
	}
	defer coll.release()

	var count uint32
	// IMMDeviceCollection::GetCount (vtable slot 3)
	r1, _, _ = syscall.SyscallN(
		coll.vtbl[3],
		uintptr(unsafe.Pointer(coll)),
		uintptr(unsafe.Pointer(&count)),
	)
	if hr := int32(uint32(r1)); hr < 0 {
		return "", nil, fmt.Errorf("IMMDeviceCollection.GetCount failed: %s", formatHRESULT(hr))
	}

	allIDs = make([]string, 0, count)
	for i := uint32(0); i < count; i++ {
		var dev *comObject
		// IMMDeviceCollection::Item (vtable slot 4)
		r1, _, _ = syscall.SyscallN(
			coll.vtbl[4],
			uintptr(unsafe.Pointer(coll)),
			uintptr(i),
			uintptr(unsafe.Pointer(&dev)),
		)
		if hr := int32(uint32(r1)); hr < 0 {
			return "", nil, fmt.Errorf("IMMDeviceCollection.Item(%d) failed: %s", i, formatHRESULT(hr))
		}
		if dev == nil {
			continue
		}
		id, err := getMMDeviceID(dev)
		dev.release()
		if err != nil {
			return "", nil, err
		}
		if id != "" {
			allIDs = append(allIDs, id)
		}
	}
	return defaultID, allIDs, nil
}

// SetDefaultRenderEndpoint switches the Windows default audio render endpoint
// for both eConsole and eMultimedia roles using IPolicyConfig::SetDefaultEndpoint.
func SetDefaultRenderEndpoint(deviceID string) error {
	if deviceID == "" {
		return errors.New("empty audio endpoint ID")
	}
	u16, err := syscall.UTF16PtrFromString(deviceID)
	if err != nil {
		return fmt.Errorf("encode endpoint ID: %w", err)
	}

	policy, err := coCreateInstance(&clsidCPolicyConfigClient, &iidIPolicyConfig)
	if err != nil {
		return fmt.Errorf("create CPolicyConfigClient: %w", err)
	}
	defer policy.release()

	for _, role := range []uint32{eConsole, eMultimedia} {
		// IPolicyConfig::SetDefaultEndpoint (vtable slot 13)
		r1, _, _ := syscall.SyscallN(
			policy.vtbl[13],
			uintptr(unsafe.Pointer(policy)),
			uintptr(unsafe.Pointer(u16)),
			uintptr(role),
		)
		runtime.KeepAlive(u16)
		if hr := int32(uint32(r1)); hr < 0 {
			return fmt.Errorf("IPolicyConfig.SetDefaultEndpoint(role=%d) failed: %s", role, formatHRESULT(hr))
		}
	}
	return nil
}

// BounceDefaultAudioOutput temporarily switches the default Windows audio output
// to another active render endpoint and immediately switches it back. This forces
// Windows Core Audio (Audiosrv) to rebuild the A2DP Sink render pipeline.
func BounceDefaultAudioOutput(ctx context.Context, bounceDelay time.Duration) (origID, tempID string, err error) {
	origID, allIDs, err := ListActiveRenderEndpoints()
	if err != nil {
		return "", "", err
	}
	if origID == "" {
		return "", "", errors.New("no default audio render endpoint found")
	}
	for _, id := range allIDs {
		if id != origID {
			tempID = id
			break
		}
	}
	if tempID == "" {
		return origID, "", fmt.Errorf("only 1 active render endpoint found (%s); cannot bounce default output", origID)
	}

	if err := SetDefaultRenderEndpoint(tempID); err != nil {
		return origID, tempID, fmt.Errorf("switch to temporary endpoint: %w", err)
	}

	// Always restore the original default endpoint even if canceled during the delay.
	var restoreErr error
	defer func() {
		if rErr := SetDefaultRenderEndpoint(origID); rErr != nil {
			restoreErr = fmt.Errorf("restore original endpoint: %w", rErr)
			if err == nil {
				err = restoreErr
			}
		}
	}()

	if bounceDelay > 0 {
		timer := time.NewTimer(bounceDelay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return origID, tempID, ctx.Err()
		case <-timer.C:
		}
	}

	return origID, tempID, nil
}
