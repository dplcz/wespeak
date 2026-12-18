//go:build windows

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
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

	classAudioPolicyConfig  = "Windows.Media.Internal.AudioPolicyConfig"
	mmdevapiPrefix          = `\\?\SWD#MMDEVAPI#`
	devInterfaceAudioRender = "#{e6327cad-dcec-4949-ae8a-991e976a79d2}"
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
	// IID_IAudioSessionManager2: {77AA99A0-1BD6-484F-8BC7-2C654C9A9B6F}
	iidIAudioSessionManager2 = guid{
		0x77AA99A0, 0x1BD6, 0x484F,
		[8]byte{0x8B, 0xC7, 0x2C, 0x65, 0x4C, 0x9A, 0x9B, 0x6F},
	}
	// IID_IAudioSessionControl2: {BFB7FF88-7239-4FC9-8FA2-07C950BE9C6D}
	iidIAudioSessionControl2 = guid{
		0xBFB7FF88, 0x7239, 0x4FC9,
		[8]byte{0x8F, 0xA2, 0x07, 0xC9, 0x50, 0xBE, 0x9C, 0x6D},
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
	// IAudioPolicyConfigFactory (Win11 21H2+): {AB3D4648-E242-459F-B02F-541C70306324}
	iidIAudioPolicyConfigFactory21H2 = guid{
		0xAB3D4648, 0xE242, 0x459F,
		[8]byte{0xB0, 0x2F, 0x54, 0x1C, 0x70, 0x30, 0x63, 0x24},
	}
	// IAudioPolicyConfigFactory (Win10): {2A59116D-6C4F-45E0-A74F-707E3FEF9258}
	iidIAudioPolicyConfigFactoryDownlevel = guid{
		0x2A59116D, 0x6C4F, 0x45E0,
		[8]byte{0xA7, 0x4F, 0x70, 0x7E, 0x3F, 0xEF, 0x92, 0x58},
	}
)

var (
	modOle32             = syscall.NewLazyDLL("ole32.dll")
	procCoCreateInstance = modOle32.NewProc("CoCreateInstance")
	procCoTaskMemFree    = modOle32.NewProc("CoTaskMemFree")

	procLstrlenW = modKernel32.NewProc("lstrlenW")
)

// AudioSessionInfo describes an active WASAPI render session on the default playback device.
type AudioSessionInfo struct {
	PID         uint32
	DisplayName string
	Identifier  string
	IsSystem    bool
}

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

// ListDefaultRenderSessions enumerates all audio sessions currently registered
// on the default playback endpoint (eConsole).
func ListDefaultRenderSessions() ([]AudioSessionInfo, error) {
	enumerator, err := coCreateInstance(&clsidMMDeviceEnumerator, &iidIMMDeviceEnumerator)
	if err != nil {
		return nil, fmt.Errorf("create MMDeviceEnumerator: %w", err)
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
		return nil, fmt.Errorf("GetDefaultAudioEndpoint failed: %s", formatHRESULT(hr))
	}
	if defDev == nil {
		return nil, nil
	}
	defer defDev.release()

	var mgr *comObject
	// IMMDevice::Activate (vtable slot 3)
	r1, _, _ = syscall.SyscallN(
		defDev.vtbl[3],
		uintptr(unsafe.Pointer(defDev)),
		uintptr(unsafe.Pointer(&iidIAudioSessionManager2)),
		uintptr(clsctxAll),
		0,
		uintptr(unsafe.Pointer(&mgr)),
	)
	if hr := int32(uint32(r1)); hr < 0 {
		return nil, fmt.Errorf("IMMDevice.Activate(IAudioSessionManager2) failed: %s", formatHRESULT(hr))
	}
	if mgr == nil {
		return nil, nil
	}
	defer mgr.release()

	var sessEnum *comObject
	// IAudioSessionManager2::GetSessionEnumerator (vtable slot 5)
	r1, _, _ = syscall.SyscallN(
		mgr.vtbl[5],
		uintptr(unsafe.Pointer(mgr)),
		uintptr(unsafe.Pointer(&sessEnum)),
	)
	if hr := int32(uint32(r1)); hr < 0 {
		return nil, fmt.Errorf("IAudioSessionManager2.GetSessionEnumerator failed: %s", formatHRESULT(hr))
	}
	if sessEnum == nil {
		return nil, nil
	}
	defer sessEnum.release()

	var count int32
	// IAudioSessionEnumerator::GetCount (vtable slot 3)
	r1, _, _ = syscall.SyscallN(
		sessEnum.vtbl[3],
		uintptr(unsafe.Pointer(sessEnum)),
		uintptr(unsafe.Pointer(&count)),
	)
	if hr := int32(uint32(r1)); hr < 0 {
		return nil, fmt.Errorf("IAudioSessionEnumerator.GetCount failed: %s", formatHRESULT(hr))
	}

	sessions := make([]AudioSessionInfo, 0, count)
	for i := int32(0); i < count; i++ {
		var ctrl *comObject
		// IAudioSessionEnumerator::GetSession (vtable slot 4)
		r1, _, _ = syscall.SyscallN(
			sessEnum.vtbl[4],
			uintptr(unsafe.Pointer(sessEnum)),
			uintptr(i),
			uintptr(unsafe.Pointer(&ctrl)),
		)
		if hr := int32(uint32(r1)); hr < 0 || ctrl == nil {
			continue
		}

		info := readAudioSessionInfo(ctrl)
		ctrl.release()
		sessions = append(sessions, info)
	}
	return sessions, nil
}

func readAudioSessionInfo(ctrl *comObject) AudioSessionInfo {
	var info AudioSessionInfo

	var namePtr uintptr
	// IAudioSessionControl::GetDisplayName (vtable slot 4)
	r1, _, _ := syscall.SyscallN(
		ctrl.vtbl[4],
		uintptr(unsafe.Pointer(ctrl)),
		uintptr(unsafe.Pointer(&namePtr)),
	)
	if int32(uint32(r1)) >= 0 {
		info.DisplayName = readAndFreeCoTaskPWSTR(namePtr)
	}

	ctrl2, err := ctrl.queryInterface(&iidIAudioSessionControl2)
	if err != nil || ctrl2 == nil {
		return info
	}
	defer ctrl2.release()

	var idPtr uintptr
	// IAudioSessionControl2::GetSessionIdentifier (vtable slot 12)
	r1, _, _ = syscall.SyscallN(
		ctrl2.vtbl[12],
		uintptr(unsafe.Pointer(ctrl2)),
		uintptr(unsafe.Pointer(&idPtr)),
	)
	if int32(uint32(r1)) >= 0 {
		info.Identifier = readAndFreeCoTaskPWSTR(idPtr)
	}

	var pid uint32
	// IAudioSessionControl2::GetProcessId (vtable slot 14)
	r1, _, _ = syscall.SyscallN(
		ctrl2.vtbl[14],
		uintptr(unsafe.Pointer(ctrl2)),
		uintptr(unsafe.Pointer(&pid)),
	)
	if int32(uint32(r1)) >= 0 {
		info.PID = pid
	}

	// IAudioSessionControl2::IsSystemSoundsSession (vtable slot 15): S_OK (0) means true
	r1, _, _ = syscall.SyscallN(ctrl2.vtbl[15], uintptr(unsafe.Pointer(ctrl2)))
	info.IsSystem = int32(uint32(r1)) == hresultOK

	return info
}

func findA2DPSession(sessions []AudioSessionInfo, targetName string) (AudioSessionInfo, bool) {
	lowerName := strings.ToLower(strings.TrimSpace(targetName))
	// Avoid matching raw WinRT device IDs as display names.
	if strings.HasPrefix(lowerName, `\\?\`) {
		lowerName = ""
	}

	// Priority 1: DisplayName contains the paired phone name (e.g. "Mate 90 Pro Max").
	if lowerName != "" {
		for _, s := range sessions {
			if s.PID != 0 && strings.Contains(strings.ToLower(s.DisplayName), lowerName) {
				return s, true
			}
		}
	}

	// Priority 2: DisplayName or SessionIdentifier mentions A2DP / SNK / BTHENUM.
	for _, s := range sessions {
		if s.PID == 0 {
			continue
		}
		dn := strings.ToLower(s.DisplayName)
		id := strings.ToLower(s.Identifier)
		if strings.Contains(dn, "a2dp") || strings.Contains(dn, "snk") ||
			strings.Contains(id, "a2dp") || strings.Contains(id, "bthenum") {
			return s, true
		}
	}

	// Priority 3: Fallback to our own process PID if it registered a render session.
	selfPID := uint32(os.Getpid())
	for _, s := range sessions {
		if s.PID == selfPID {
			return s, true
		}
	}

	return AudioSessionInfo{}, false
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

func getAudioPolicyConfigFactory() (*comObject, error) {
	factory, err21 := getActivationFactory(classAudioPolicyConfig, &iidIAudioPolicyConfigFactory21H2)
	if err21 == nil {
		return factory, nil
	}
	factory, err10 := getActivationFactory(classAudioPolicyConfig, &iidIAudioPolicyConfigFactoryDownlevel)
	if err10 == nil {
		return factory, nil
	}
	return nil, fmt.Errorf("AudioPolicyConfig unavailable (win11=%v; win10=%v)", err21, err10)
}

func setPersistedDefaultAudioEndpoint(factory *comObject, pid uint32, flow, role uint32, mmDeviceID string) error {
	var hs hstring
	if mmDeviceID != "" {
		fullID := mmdevapiPrefix + mmDeviceID + devInterfaceAudioRender
		var err error
		hs, err = newHString(fullID)
		if err != nil {
			return err
		}
		defer hs.delete()
	}

	// IAudioPolicyConfigFactory::SetPersistedDefaultAudioEndpoint (vtable slot 25)
	r1, _, _ := syscall.SyscallN(
		factory.vtbl[25],
		uintptr(unsafe.Pointer(factory)),
		uintptr(pid),
		uintptr(flow),
		uintptr(role),
		uintptr(hs),
	)
	if hr := int32(uint32(r1)); hr < 0 {
		return fmt.Errorf("SetPersistedDefaultAudioEndpoint(pid=%d, role=%d) failed: %s", pid, role, formatHRESULT(hr))
	}
	return nil
}

// BounceSessionAudioEndpoint switches ONLY the A2DP Sink audio session's output device
// (via Windows.Media.Internal.AudioPolicyConfig) to an alternate render endpoint and
// immediately resets it back to "Default" (empty HSTRING). Other apps (WeSpeak, games, etc.)
// are completely unaffected.
func BounceSessionAudioEndpoint(ctx context.Context, targetName string, settleDelay time.Duration) (matched AudioSessionInfo, altID string, err error) {
	origID, activeIDs, err := getDefaultAndActiveRenderEndpointIDs()
	if err != nil {
		return AudioSessionInfo{}, "", err
	}
	if origID == "" {
		return AudioSessionInfo{}, "", errors.New("no default audio render endpoint found")
	}
	for _, id := range activeIDs {
		if id != origID {
			altID = id
			break
		}
	}
	if altID == "" {
		return AudioSessionInfo{}, "", fmt.Errorf("only 1 active audio render endpoint found (%s); at least 2 enabled playback devices are required", origID)
	}

	// Poll briefly for the A2DP Sink audio session to appear on the default render device.
	deadline := time.Now().Add(2 * time.Second)
	var lastSessions []AudioSessionInfo
	var found bool
	for {
		lastSessions, err = ListDefaultRenderSessions()
		if err != nil {
			return AudioSessionInfo{}, altID, err
		}
		matched, found = findA2DPSession(lastSessions, targetName)
		if found {
			break
		}
		if time.Now().After(deadline) {
			break
		}
		timer := time.NewTimer(150 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return AudioSessionInfo{}, altID, ctx.Err()
		case <-timer.C:
		}
	}

	if !found {
		return AudioSessionInfo{}, altID, fmt.Errorf("could not locate A2DP Sink audio session for %q among %d active session(s); run with -list-sessions to inspect", targetName, len(lastSessions))
	}

	factory, err := getAudioPolicyConfigFactory()
	if err != nil {
		return matched, altID, err
	}
	defer factory.release()

	switched := false
	defer func() {
		if !switched {
			return
		}
		// Always reset back to "Default" (empty HSTRING) even if ctx was canceled.
		restoreErr1 := setPersistedDefaultAudioEndpoint(factory, matched.PID, eRender, eConsole, "")
		restoreErr2 := setPersistedDefaultAudioEndpoint(factory, matched.PID, eRender, eMultimedia, "")
		if err == nil {
			if restoreErr1 != nil {
				err = fmt.Errorf("reset session endpoint to Default (eConsole): %w", restoreErr1)
			} else if restoreErr2 != nil {
				err = fmt.Errorf("reset session endpoint to Default (eMultimedia): %w", restoreErr2)
			}
		}
	}()

	if err = setPersistedDefaultAudioEndpoint(factory, matched.PID, eRender, eConsole, altID); err != nil {
		return matched, altID, fmt.Errorf("switch session to alternate endpoint (eConsole): %w", err)
	}
	switched = true
	if err = setPersistedDefaultAudioEndpoint(factory, matched.PID, eRender, eMultimedia, altID); err != nil {
		return matched, altID, fmt.Errorf("switch session to alternate endpoint (eMultimedia): %w", err)
	}

	if settleDelay > 0 {
		timer := time.NewTimer(settleDelay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return matched, altID, ctx.Err()
		case <-timer.C:
		}
	}

	return matched, altID, nil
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

// BounceDefaultAudioEndpoint briefly switches the global Windows default render endpoint
// (eConsole + eMultimedia) to another active output device and immediately restores it.
// Retained as an optional fallback (-bounce-mode=global).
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
