//go:build android && cgo

package androidvoice

import (
	"context"
	"encoding/json"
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

// CallServiceState describes the persistent Android call notification and
// whether microphone foreground-service type should be active.
type CallServiceState struct {
	Title     string `json:"title"`
	Text      string `json:"text"`
	Muted     bool   `json:"muted"`
	MicActive bool   `json:"micActive"`
}

type callActionPayload struct {
	Action string `json:"action"`
}

type bridge struct{}

// Serialize concurrent runtime permission prompts: Android cancels overlapping dialogs.
var permMu sync.Mutex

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
	permMu.Lock()
	defer permMu.Unlock()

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
	permMu.Lock()
	defer permMu.Unlock()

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

// StartCallService starts or updates the Android ongoing voice-call foreground service.
func StartCallService(ctx context.Context, st CallServiceState) error {
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), queryTimeout)
		defer cancel()
	}
	return mygo.Native(pluginID).Call(ctx, "startCallService", st, nil)
}

// UpdateCallService updates the ongoing call notification and dynamic foregroundServiceType.
func UpdateCallService(ctx context.Context, st CallServiceState) error {
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), queryTimeout)
		defer cancel()
	}
	return mygo.Native(pluginID).Call(ctx, "updateCallService", st, nil)
}

// StopCallService stops the ongoing call foreground service and removes its notification.
func StopCallService(ctx context.Context) error {
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), queryTimeout)
		defer cancel()
	}
	return mygo.Native(pluginID).Call(ctx, "stopCallService", nil, nil)
}

// OnCallAction subscribes to notification and task-removal actions ("toggleMute",
// "disconnect", "taskRemoved"). Call the returned function to unsubscribe.
func OnCallAction(fn func(action string)) func() {
	if fn == nil {
		return func() {}
	}
	return mygo.Native(pluginID).On("callAction", func(data []byte) {
		var p callActionPayload
		if err := json.Unmarshal(data, &p); err != nil || p.Action == "" {
			return
		}
		fn(p.Action)
	})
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
