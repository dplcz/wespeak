//go:build android && cgo

package androidvoice

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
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

type routeDTO struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	IsDefault bool   `json:"isDefault"`
}

type routesPayload struct {
	Routes []routeDTO `json:"routes"`
}

type setRouteReq struct {
	RouteID string `json:"routeId"`
}

type setRouteResp struct {
	OK bool `json:"ok"`
}

type audioFocusPayload struct {
	State string `json:"state"`
}

type networkChangedPayload struct {
	Transport string `json:"transport"`
	Available bool   `json:"available"`
}

// DiagnosticsReport mirrors native Android crash, exit-reason, and service logs.
type DiagnosticsReport struct {
	Device      string `json:"device"`
	ExitReasons string `json:"exitReasons"`
	KotlinCrash string `json:"kotlinCrash"`
	AndroidLog  string `json:"androidLog"`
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

// ScanIdentity runs the embedded scanner. Back returns an empty result. Never
// propagate plugin diagnostics or the scanned payload as an error.
func ScanIdentity(ctx context.Context) (string, error) {
	var res struct {
		Code    string `json:"code"`
		Denied  bool   `json:"denied"`
		Timeout bool   `json:"timeout"`
	}
	if err := mygo.Native(pluginID).Call(ctx, "scanIdentity", nil, &res); err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", errors.New("identity scanner unavailable")
	}
	if res.Denied {
		return "", os.ErrPermission
	}
	if res.Timeout {
		return "", context.DeadlineExceeded
	}
	return res.Code, nil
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

// ListRoutes queries available Android communication output routes.
func ListRoutes(ctx context.Context) ([]audio.DeviceInfo, error) {
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), queryTimeout)
		defer cancel()
	}
	var out routesPayload
	if err := mygo.Native(pluginID).Call(ctx, "listRoutes", nil, &out); err != nil {
		return nil, err
	}
	return mapRouteDTOs(out.Routes), nil
}

// SetRoute switches Android communication output routing ("default", "earpiece",
// "speaker", "wired", "usb", "bluetooth", or exact route ID). Switching to
// Bluetooth on API 31+ prompts BLUETOOTH_CONNECT on demand if missing.
func SetRoute(ctx context.Context, routeID string) error {
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), permissionTimeout)
		defer cancel()
	}
	var out setRouteResp
	if err := mygo.Native(pluginID).Call(ctx, "setRoute", setRouteReq{RouteID: routeID}, &out); err != nil {
		return err
	}
	if !out.OK {
		return fmt.Errorf("android route switch to %q rejected", routeID)
	}
	return nil
}

// OnAudioFocus subscribes to Android AudioFocus changes ("paused" | "gained").
func OnAudioFocus(fn func(state string)) func() {
	if fn == nil {
		return func() {}
	}
	return mygo.Native(pluginID).On("audioFocus", func(data []byte) {
		var p audioFocusPayload
		if err := json.Unmarshal(data, &p); err != nil || p.State == "" {
			return
		}
		fn(p.State)
	})
}

// OnRoutesChanged subscribes to audio route hotplug and SCO state updates.
func OnRoutesChanged(fn func()) func() {
	if fn == nil {
		return func() {}
	}
	return mygo.Native(pluginID).On("routesChanged", func([]byte) {
		fn()
	})
}

// OnNetworkChanged subscribes to Android default-network transitions.
func OnNetworkChanged(fn func(transport string, available bool)) func() {
	if fn == nil {
		return func() {}
	}
	return mygo.Native(pluginID).On("networkChanged", func(data []byte) {
		var p networkChangedPayload
		if err := json.Unmarshal(data, &p); err != nil {
			return
		}
		fn(p.Transport, p.Available)
	})
}

func mapRouteDTOs(in []routeDTO) []audio.DeviceInfo {
	if len(in) == 0 {
		return nil
	}
	out := make([]audio.DeviceInfo, 0, len(in))
	for _, r := range in {
		if r.ID == "" {
			continue
		}
		out = append(out, audio.DeviceInfo{
			ID:        r.ID,
			Name:      r.Name,
			Kind:      audio.DeviceKindPlayback,
			IsDefault: r.IsDefault,
		})
	}
	return out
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

// GetDiagnostics fetches Android device metadata, historical process exit reasons
// (API 30+), Kotlin uncaught exception logs, and native service warnings/errors.
func GetDiagnostics(ctx context.Context) (DiagnosticsReport, error) {
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), queryTimeout)
		defer cancel()
	}
	var out DiagnosticsReport
	if err := mygo.Native(pluginID).Call(ctx, "getDiagnostics", nil, &out); err != nil {
		return DiagnosticsReport{}, err
	}
	return out, nil
}

// ClearDiagnostics deletes native Android crash and service log files.
func ClearDiagnostics(ctx context.Context) error {
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), queryTimeout)
		defer cancel()
	}
	return mygo.Native(pluginID).Call(ctx, "clearDiagnostics", nil, nil)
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
	return ListRoutes(nil)
}

func (b *bridge) SetRoute(_ audio.DeviceKind, routeID string) error {
	return SetRoute(nil, routeID)
}
