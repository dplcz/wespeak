//go:build android && cgo

package androidvoice

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/egoist/mygo"

	"ts3client/voice/audio"
)

const (
	pluginID          = "wespeak_android"
	permissionTimeout = time.Minute
	queryTimeout      = 5 * time.Second
)

// PermissionStatus mirrors the JSON payload returned by WeSpeakAndroidPlugin.
type PermissionStatus struct {
	MicGranted           bool   `json:"micGranted"`
	MicStatus            string `json:"micStatus"`
	NotificationsGranted bool   `json:"notificationsGranted"`
	NotificationsStatus  string `json:"notificationsStatus"`
}

type permissionResult struct {
	Granted bool   `json:"granted"`
	Status  string `json:"status"`
}

type bridge struct {
	permMu sync.Mutex
}

// Install registers the Android Kotlin plugin bridge with voice/audio so
// OpenCapture checks/requests RECORD_AUDIO before opening AAudio input streams.
func Install() {
	audio.SetAndroidBridge(&bridge{})
}

// Uninstall detaches the Android plugin bridge from voice/audio.
func Uninstall() {
	audio.SetAndroidBridge(nil)
}

// CheckPermissions queries current microphone and notification permission states
// without showing any system prompt.
func CheckPermissions(ctx context.Context) (PermissionStatus, error) {
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), queryTimeout)
		defer cancel()
	}
	var out PermissionStatus
	if err := mygo.Native(pluginID).Call(ctx, "checkPermissions", nil, &out); err != nil {
		return PermissionStatus{}, err
	}
	return out, nil
}

// EnsureMicPermission checks RECORD_AUDIO and prompts the user when missing.
func EnsureMicPermission(ctx context.Context) (bool, string, error) {
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), permissionTimeout)
		defer cancel()
	}
	var res permissionResult
	if err := mygo.Native(pluginID).Call(ctx, "ensureMicPermission", nil, &res); err != nil {
		return false, "", err
	}
	return res.Granted, res.Status, nil
}

// EnsureNotificationPermission checks POST_NOTIFICATIONS (API 33+) and prompts when missing.
func EnsureNotificationPermission(ctx context.Context) (bool, string, error) {
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), permissionTimeout)
		defer cancel()
	}
	var res permissionResult
	if err := mygo.Native(pluginID).Call(ctx, "ensureNotificationPermission", nil, &res); err != nil {
		return false, "", err
	}
	return res.Granted, res.Status, nil
}

// OpenAppSettings opens Android's application details page so the user can
// re-enable permanently denied permissions manually.
func OpenAppSettings(ctx context.Context) error {
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), queryTimeout)
		defer cancel()
	}
	return mygo.Native(pluginID).Call(ctx, "openAppSettings", nil, nil)
}

func (b *bridge) HasMicPermission() bool {
	st, err := CheckPermissions(nil)
	return err == nil && st.MicGranted
}

func (b *bridge) RequestMicPermission() (bool, error) {
	// Serialize concurrent prompts: Android cancels overlapping requestPermissions dialogs.
	b.permMu.Lock()
	defer b.permMu.Unlock()

	granted, status, err := EnsureMicPermission(nil)
	if err != nil {
		return false, err
	}
	if !granted {
		if status == "permanentlyDenied" {
			return false, fmt.Errorf("RECORD_AUDIO permanently denied")
		}
		return false, nil
	}
	return true, nil
}

func (b *bridge) ListRoutes() ([]audio.DeviceInfo, error) {
	// AudioManager communication routes land in Phase A2 batch 4.
	return nil, nil
}

func (b *bridge) SetRoute(audio.DeviceKind, string) error {
	// AudioManager communication routing lands in Phase A2 batch 4.
	return nil
}
