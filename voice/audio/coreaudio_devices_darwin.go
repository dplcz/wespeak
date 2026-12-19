//go:build darwin && !ios

package audio

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"strings"
	"sync"
	"unsafe"
)

const (
	halSystemObject = 1
	cfUTF8          = 0x08000100
)

// AudioObjectPropertyAddress from CoreAudio/AudioHardwareBase.h. The main
// element is zero. FourCC values are integers, independent of host byte order.
type halAddress struct {
	selector, scope, element uint32
}

func halProperty(selector, scope string) halAddress {
	return halAddress{
		selector: binary.BigEndian.Uint32([]byte(selector)),
		scope:    binary.BigEndian.Uint32([]byte(scope)),
	}
}

var hal struct {
	size       func(uint32, *halAddress, uint32, unsafe.Pointer, *uint32) int32
	get        func(uint32, *halAddress, uint32, unsafe.Pointer, *uint32, unsafe.Pointer) int32
	create     func(uintptr, string, uint32) uintptr
	length     func(uintptr) int
	getCString func(uintptr, *byte, int, uint32) bool
	release    func(uintptr)
}

var loadHAL = sync.OnceValue(func() error {
	if err := bindFramework("CoreFoundation", map[string]any{
		"CFStringCreateWithCString": &hal.create,
		"CFStringGetLength":         &hal.length,
		"CFStringGetCString":        &hal.getCString,
		"CFRelease":                 &hal.release,
	}); err != nil {
		return err
	}
	return bindFramework("CoreAudio", map[string]any{
		"AudioObjectGetPropertyDataSize": &hal.size,
		"AudioObjectGetPropertyData":     &hal.get,
	})
})

type coreAudioDeviceManager struct{}

func newPlatformDeviceManager() (DeviceManager, error) {
	if err := loadHAL(); err != nil {
		return nil, err
	}
	return &coreAudioDeviceManager{}, nil
}

func (*coreAudioDeviceManager) Close() error { return nil }

func (*coreAudioDeviceManager) ListCaptureDevices() ([]DeviceInfo, error) {
	return listCoreAudioDevices(DeviceKindCapture)
}

func (*coreAudioDeviceManager) ListPlaybackDevices() ([]DeviceInfo, error) {
	return listCoreAudioDevices(DeviceKindPlayback)
}

func (*coreAudioDeviceManager) DefaultCaptureDevice() (DeviceInfo, error) {
	return resolveCoreAudioDevice(DeviceKindCapture, "")
}

func (*coreAudioDeviceManager) DefaultPlaybackDevice() (DeviceInfo, error) {
	return resolveCoreAudioDevice(DeviceKindPlayback, "")
}

func halValue[T uint32 | uintptr](id uint32, selector string) (T, error) {
	addr := halProperty(selector, "glob")
	var value T
	size := uint32(unsafe.Sizeof(value))
	status := hal.get(id, &addr, 0, nil, &size, unsafe.Pointer(&value))
	return value, osStatus("AudioObjectGetPropertyData("+selector+")", status)
}

// Both the UID and the display name are caller-owned CFStringRefs.
func halString(id uint32, selector string) (string, error) {
	ref, err := halValue[uintptr](id, selector)
	if err != nil {
		return "", err
	}
	if ref == 0 {
		return "", ErrDeviceNotFound
	}
	defer hal.release(ref)
	// At most three UTF-8 bytes per UTF-16 code unit, plus the terminator.
	buf := make([]byte, 3*hal.length(ref)+1)
	if !hal.getCString(ref, &buf[0], len(buf), cfUTF8) {
		return "", fmt.Errorf("voice/audio: cannot convert Core Audio %q to UTF-8", selector)
	}
	value, _, _ := bytes.Cut(buf, []byte{0})
	return string(value), nil
}

func withDeviceUID(uid string, fn func(ref uintptr) error) error {
	if uid == "" || strings.IndexByte(uid, 0) >= 0 {
		return ErrDeviceNotFound
	}
	ref := hal.create(0, uid, cfUTF8)
	if ref == 0 {
		return ErrDeviceNotFound
	}
	defer hal.release(ref)
	return fn(ref)
}

// A UID persists across reboots. HAL object IDs may change after a reconnect.
func coreAudioDeviceAlive(uid string, kind DeviceKind) (bool, error) {
	var id uint32
	err := withDeviceUID(uid, func(ref uintptr) error {
		addr := halProperty("uidd", "glob")
		size := uint32(unsafe.Sizeof(id))
		status := hal.get(halSystemObject, &addr, uint32(unsafe.Sizeof(ref)), unsafe.Pointer(&ref), &size, unsafe.Pointer(&id))
		return osStatus("AudioObjectGetPropertyData(uidd)", status)
	})
	if err != nil || id == 0 {
		return false, err
	}
	return halHasStreams(id, kind)
}

func halHasStreams(id uint32, kind DeviceKind) (bool, error) {
	alive, err := halValue[uint32](id, "livn")
	if err != nil || alive == 0 {
		return false, err
	}
	scope := "inpt"
	if kind == DeviceKindPlayback {
		scope = "outp"
	}
	// The size of the direction-specific AudioStreamID array is sufficient.
	addr := halProperty("stm#", scope)
	var size uint32
	status := hal.size(id, &addr, 0, nil, &size)
	return size >= 4, osStatus("AudioObjectGetPropertyDataSize(stm#)", status)
}

func listCoreAudioDevices(kind DeviceKind) ([]DeviceInfo, error) {
	selector := "dIn "
	if kind == DeviceKindPlayback {
		selector = "dOut"
	}
	// Explicit devices may still be usable when the system has no default.
	defaultID, _ := halValue[uint32](halSystemObject, selector)
	addr := halProperty("dev#", "glob")
	var size uint32
	if err := osStatus("AudioObjectGetPropertyDataSize(dev#)", hal.size(halSystemObject, &addr, 0, nil, &size)); err != nil {
		return nil, err
	}
	if size == 0 {
		return nil, nil
	}
	if size%4 != 0 {
		return nil, fmt.Errorf("voice/audio: invalid Core Audio device list size %d", size)
	}
	ids := make([]uint32, size/4)
	status := hal.get(halSystemObject, &addr, 0, nil, &size, unsafe.Pointer(&ids[0]))
	if err := osStatus("AudioObjectGetPropertyData(dev#)", status); err != nil {
		return nil, err
	}
	if size%4 != 0 || int(size/4) > len(ids) {
		return nil, fmt.Errorf("voice/audio: invalid Core Audio device list size %d", size)
	}
	var devices []DeviceInfo
	for _, id := range ids[:size/4] {
		// An endpoint can be unplugged between listing and querying it.
		if ok, err := halHasStreams(id, kind); err != nil || !ok {
			continue
		}
		uid, err := halString(id, "uid ")
		if err != nil || uid == "" {
			continue
		}
		name, err := halString(id, "lnam")
		if err != nil || name == "" {
			name = uid
		}
		devices = append(devices, DeviceInfo{ID: uid, Name: name, Kind: kind, IsDefault: id == defaultID})
	}
	return devices, nil
}

func resolveCoreAudioDevice(kind DeviceKind, requested string) (DeviceInfo, error) {
	devices, err := listCoreAudioDevices(kind)
	if err != nil {
		return DeviceInfo{}, err
	}
	return matchCoreAudioDevice(devices, strings.TrimSpace(requested))
}

// Match WASAPI's precedence: exact UID, exact name, then partial name.
func matchCoreAudioDevice(devices []DeviceInfo, requested string) (DeviceInfo, error) {
	if requested == "" || strings.EqualFold(requested, "default") {
		for _, d := range devices {
			if d.IsDefault {
				return d, nil
			}
		}
		return DeviceInfo{}, ErrNoDefaultDevice
	}
	for _, d := range devices {
		if d.ID == requested {
			return d, nil
		}
	}
	for _, d := range devices {
		if strings.EqualFold(d.Name, requested) {
			return d, nil
		}
	}
	lower := strings.ToLower(requested)
	for _, d := range devices {
		if strings.Contains(strings.ToLower(d.Name), lower) {
			return d, nil
		}
	}
	return DeviceInfo{}, fmt.Errorf("%w: %q", ErrDeviceNotFound, requested)
}
