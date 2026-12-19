package audio

import (
	"fmt"
	"strings"
)

// Match WASAPI's precedence: exact device ID, exact name, then partial name.
func matchAudioDevice(devices []DeviceInfo, requested string) (DeviceInfo, error) {
	requested = strings.TrimSpace(requested)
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
