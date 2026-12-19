package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"ts3client/storage"
	"ts3client/voice/btaudio"
)

// Bluetooth A2DP Sink connection state string constants used in JSON DTOs.
const (
	BluetoothAudioStateDisconnected = "disconnected"
	BluetoothAudioStateConnecting   = "connecting"
	BluetoothAudioStateConnected    = "connected"
	BluetoothAudioStateError        = "error"
)

// --- BluetoothAudioService JSON DTOs ---

type BluetoothAudioDeviceDTO struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	IsEnabled bool   `json:"isEnabled"`
}

type BluetoothAudioConfigDTO struct {
	LastDeviceID   string `json:"lastDeviceId,omitempty"`
	LastDeviceName string `json:"lastDeviceName,omitempty"`
	AutoConnect    bool   `json:"autoConnect"`
	AutoWakeRoute  bool   `json:"autoWakeRoute"`
	WakeRouteMode  string `json:"wakeRouteMode"`
	WakeDelayMs    int    `json:"wakeDelayMs"`
}

type BluetoothAudioStatusDTO struct {
	Supported                bool                    `json:"supported"`
	SupportsRouteWake        bool                    `json:"supportsRouteWake"`
	State                    string                  `json:"state"`
	Connected                bool                    `json:"connected"`
	Passive                  bool                    `json:"passive"`
	DeviceID                 string                  `json:"deviceId,omitempty"`
	DeviceName               string                  `json:"deviceName,omitempty"`
	WakingRoute              bool                    `json:"wakingRoute"`
	RouteWarning             string                  `json:"routeWarning,omitempty"`
	Error                    string                  `json:"error,omitempty"`
	BluetoothHeadsetConflict bool                    `json:"bluetoothHeadsetConflict"`
	Config                   BluetoothAudioConfigDTO `json:"config"`
}

type ListBluetoothAudioDevicesReq struct{}

type ListBluetoothAudioDevicesResp struct {
	Supported bool                      `json:"supported"`
	Devices   []BluetoothAudioDeviceDTO `json:"devices"`
}

type GetBluetoothAudioStatusReq struct{}

type ConnectBluetoothAudioReq struct {
	// DeviceID selects the paired Bluetooth A2DP Sink source. Empty falls back to persisted LastDeviceID.
	DeviceID string `json:"deviceId,omitempty"`
	// DeviceName is an optional friendly name used for UI display and per-session audio route matching.
	DeviceName string `json:"deviceName,omitempty"`
	// Passive registers the A2DP Sink endpoint without actively calling OpenAsync.
	Passive bool `json:"passive,omitempty"`
	// OpTimeoutMs optionally bounds StartAsync/OpenAsync (0 uses btaudio.DefaultOpTimeout).
	OpTimeoutMs int `json:"opTimeoutMs,omitempty"`
	// Persist controls whether LastDeviceID/LastDeviceName are saved to settings.json (nil defaults to true).
	Persist *bool `json:"persist,omitempty"`
}

type DisconnectBluetoothAudioReq struct{}

type WakeBluetoothAudioRouteReq struct {
	// Mode optionally overrides persisted WakeRouteMode ("session" | "global" | "none").
	Mode string `json:"mode,omitempty"`
	// DelayMs optionally overrides persisted WakeDelayMs.
	DelayMs int `json:"delayMs,omitempty"`
}

type WakeBluetoothAudioRouteResp struct {
	Woken          bool   `json:"woken"`
	Skipped        bool   `json:"skipped"`
	Mode           string `json:"mode"`
	MatchedPID     uint32 `json:"matchedPid,omitempty"`
	MatchedSession string `json:"matchedSession,omitempty"`
	Warning        string `json:"warning,omitempty"`
}

type UpdateBluetoothAudioConfigReq struct {
	AutoConnect   *bool   `json:"autoConnect,omitempty"`
	AutoWakeRoute *bool   `json:"autoWakeRoute,omitempty"`
	WakeRouteMode *string `json:"wakeRouteMode,omitempty"`
	WakeDelayMs   *int    `json:"wakeDelayMs,omitempty"`
}

// BluetoothAudioService orchestrates hosting a local Bluetooth A2DP Sink receiver
// so paired phones can play media audio through the PC's default audio output.
// All exported methods follow Method(ctx, ReqDTO) (RespDTO, error) for egoist/mygo binding.
type BluetoothAudioService struct {
	app          *App
	backend      btaudio.Backend
	ownsBackend  bool
	pollInterval time.Duration

	// Serialize changes to the session, but never hold a service mutex across
	// platform I/O. Pending callers can cancel without waiting for a timeout.
	operation chan struct{}

	mu           sync.RWMutex
	closed       bool
	session      btaudio.Session
	state        string
	passive      bool
	deviceID     string
	deviceName   string
	wakingRoute  bool
	routeWarning string
	lastErr      string

	monitorCancel context.CancelFunc
	monitorDone   chan struct{}
}

func newBluetoothAudioService(app *App, backend btaudio.Backend) *BluetoothAudioService {
	owns := false
	if backend == nil {
		backend = btaudio.NewSystemBackend()
		owns = true
	}
	return &BluetoothAudioService{
		app:          app,
		backend:      backend,
		ownsBackend:  owns,
		operation:    make(chan struct{}, 1),
		pollInterval: 1 * time.Second,
		state:        BluetoothAudioStateDisconnected,
	}
}

func (s *BluetoothAudioService) beginOperation(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case s.operation <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *BluetoothAudioService) endOperation() { <-s.operation }

func (s *BluetoothAudioService) supportsRouteWake() bool {
	b, ok := s.backend.(interface{ SupportsRouteWake() bool })
	return ok && b.SupportsRouteWake()
}

// ListDevices enumerates paired Bluetooth devices capable of streaming A2DP audio to this PC.
func (s *BluetoothAudioService) ListDevices(ctx context.Context, _ ListBluetoothAudioDevicesReq) (ListBluetoothAudioDevicesResp, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	// Discovery refreshes the availability of runtime backends such as BlueZ.
	devs, err := s.backend.ListDevices(ctx)
	if err != nil {
		return ListBluetoothAudioDevicesResp{
			Supported: s.backend.Supported(),
			Devices:   []BluetoothAudioDeviceDTO{},
		}, mapError(err)
	}
	out := make([]BluetoothAudioDeviceDTO, len(devs))
	for i, d := range devs {
		out[i] = BluetoothAudioDeviceDTO{
			ID:        d.ID,
			Name:      d.Name,
			IsEnabled: d.IsEnabled,
		}
	}
	return ListBluetoothAudioDevicesResp{
		Supported: true,
		Devices:   out,
	}, nil
}

// GetStatus returns the current Bluetooth A2DP Sink status, persisted config, and headset conflict hint.
func (s *BluetoothAudioService) GetStatus(_ context.Context, _ GetBluetoothAudioStatusReq) (BluetoothAudioStatusDTO, error) {
	return s.snapshotStatus(), nil
}

// Connect establishes a Bluetooth A2DP Sink session to the requested paired device,
// persists LastDeviceID/LastDeviceName, optionally runs the non-fatal Win11 route wake-up,
// and begins monitoring remote connection state changes.
func (s *BluetoothAudioService) Connect(ctx context.Context, req ConnectBluetoothAudioReq) (BluetoothAudioStatusDTO, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := s.beginOperation(ctx); err != nil {
		return s.snapshotStatus(), mapError(err)
	}
	defer s.endOperation()

	s.mu.RLock()
	closed := s.closed
	s.mu.RUnlock()
	if closed {
		return s.snapshotStatus(), mapError(btaudio.ErrClosed)
	}
	if !s.backend.Supported() {
		if _, err := s.backend.ListDevices(ctx); err != nil {
			return s.snapshotStatus(), mapError(err)
		}
	}

	cfg := s.loadConfig()
	deviceID := strings.TrimSpace(req.DeviceID)
	deviceName := strings.TrimSpace(req.DeviceName)
	if deviceID == "" {
		deviceID = cfg.LastDeviceID
		if deviceName == "" {
			deviceName = cfg.LastDeviceName
		}
	}
	if deviceID == "" {
		return s.snapshotStatus(), invalidArg("deviceId is required (no saved lastDeviceId available)")
	}
	if deviceName == "" {
		deviceName = deviceID
	}

	// Tear down any existing session cleanly before starting a new one.
	if err := s.disconnect(false); err != nil {
		return s.snapshotStatus(), mapError(err)
	}

	s.mu.Lock()
	s.state = BluetoothAudioStateConnecting
	s.passive = req.Passive
	s.deviceID = deviceID
	s.deviceName = deviceName
	s.wakingRoute = false
	s.routeWarning = ""
	s.lastErr = ""
	s.mu.Unlock()
	s.emitStateChanged()

	var opTimeout time.Duration
	if req.OpTimeoutMs > 0 {
		opTimeout = time.Duration(req.OpTimeoutMs) * time.Millisecond
	}
	sess, err := s.backend.Connect(ctx, deviceID, btaudio.ConnectOptions{
		DeviceName: deviceName,
		Passive:    req.Passive,
		OpTimeout:  opTimeout,
	})
	if err != nil {
		s.mu.Lock()
		s.state = BluetoothAudioStateError
		s.lastErr = err.Error()
		s.mu.Unlock()
		s.emitStateChanged()
		return s.snapshotStatus(), mapError(err)
	}

	// Determine effective initial state (Passive starts Closed until phone taps PC).
	connState := BluetoothAudioStateConnected
	if req.Passive {
		if st, stErr := sess.State(ctx); stErr == nil && st != btaudio.StateOpened {
			connState = BluetoothAudioStateConnecting
		}
	}

	s.mu.Lock()
	s.session = sess
	s.state = connState
	s.deviceID = sess.DeviceID()
	if sess.DeviceName() != "" {
		s.deviceName = sess.DeviceName()
	}
	s.lastErr = ""
	s.mu.Unlock()

	if shouldPersist(req.Persist) {
		_, _ = s.app.store.Settings.Update(func(st *storage.Settings) error {
			st.BluetoothAudio.LastDeviceID = deviceID
			st.BluetoothAudio.LastDeviceName = deviceName
			return nil
		})
	}

	// Non-fatal Win11 audio route wake-up after active OpenAsync succeeds.
	if cfg.AutoWakeRoute && !req.Passive && s.supportsRouteWake() {
		mode, parseErr := btaudio.ParseRouteBounceMode(cfg.WakeRouteMode)
		if parseErr == nil && mode != btaudio.RouteBounceNone {
			s.mu.Lock()
			s.wakingRoute = true
			s.mu.Unlock()
			s.emitStateChanged()

			delay := time.Duration(cfg.WakeDelayMs) * time.Millisecond
			_, wakeErr := sess.WakeAudioRoute(ctx, mode, delay)

			s.mu.Lock()
			s.wakingRoute = false
			if wakeErr != nil {
				s.routeWarning = formatRouteWarning(wakeErr)
			} else {
				s.routeWarning = ""
			}
			s.mu.Unlock()
		}
	}

	s.startMonitor(sess)
	s.emitStateChanged()
	return s.snapshotStatus(), nil
}

// Disconnect closes the active Bluetooth A2DP Sink session (idempotent).
func (s *BluetoothAudioService) Disconnect(ctx context.Context, _ DisconnectBluetoothAudioReq) (BluetoothAudioStatusDTO, error) {
	if err := s.beginOperation(ctx); err != nil {
		return s.snapshotStatus(), mapError(err)
	}
	defer s.endOperation()
	err := s.disconnect(true)
	return s.snapshotStatus(), mapError(err)
}

// WakeAudioRoute manually triggers the Core Audio route wake-up for the active session
// (exposed to UI as a "Fix No Audio" action). Non-fatal skip conditions return Skipped=true with nil error.
func (s *BluetoothAudioService) WakeAudioRoute(ctx context.Context, req WakeBluetoothAudioRouteReq) (WakeBluetoothAudioRouteResp, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := s.beginOperation(ctx); err != nil {
		return WakeBluetoothAudioRouteResp{}, mapError(err)
	}
	defer s.endOperation()

	s.mu.RLock()
	sess := s.session
	s.mu.RUnlock()
	if sess == nil {
		return WakeBluetoothAudioRouteResp{}, newError(ErrCodeNotConnected, "no active Bluetooth audio session", nil)
	}
	if !s.supportsRouteWake() {
		return WakeBluetoothAudioRouteResp{Skipped: true, Mode: string(btaudio.RouteBounceNone)}, nil
	}

	cfg := s.loadConfig()
	modeStr := strings.TrimSpace(req.Mode)
	if modeStr == "" {
		modeStr = cfg.WakeRouteMode
	}
	mode, err := btaudio.ParseRouteBounceMode(modeStr)
	if err != nil {
		return WakeBluetoothAudioRouteResp{}, invalidArg("%v", err)
	}
	if mode == btaudio.RouteBounceNone {
		return WakeBluetoothAudioRouteResp{
			Woken:   false,
			Skipped: true,
			Mode:    string(mode),
			Warning: "audio route wake-up is disabled",
		}, nil
	}

	delayMs := req.DelayMs
	if delayMs <= 0 {
		delayMs = cfg.WakeDelayMs
	}
	if delayMs < 0 || delayMs > 5000 {
		return WakeBluetoothAudioRouteResp{}, invalidArg("delayMs %d out of range [0, 5000]", delayMs)
	}

	s.mu.Lock()
	s.wakingRoute = true
	s.mu.Unlock()
	s.emitStateChanged()

	res, wakeErr := sess.WakeAudioRoute(ctx, mode, time.Duration(delayMs)*time.Millisecond)

	s.mu.Lock()
	s.wakingRoute = false
	if wakeErr != nil {
		s.routeWarning = formatRouteWarning(wakeErr)
	} else {
		s.routeWarning = ""
	}
	s.mu.Unlock()
	s.emitStateChanged()

	if wakeErr != nil {
		if errors.Is(wakeErr, btaudio.ErrRouteBounceSkipped) || errors.Is(wakeErr, btaudio.ErrSessionNotFound) {
			return WakeBluetoothAudioRouteResp{
				Woken:   false,
				Skipped: true,
				Mode:    string(mode),
				Warning: formatRouteWarning(wakeErr),
			}, nil
		}
		return WakeBluetoothAudioRouteResp{
			Woken:   false,
			Skipped: false,
			Mode:    string(mode),
			Warning: formatRouteWarning(wakeErr),
		}, mapError(wakeErr)
	}

	return WakeBluetoothAudioRouteResp{
		Woken:          true,
		Skipped:        false,
		Mode:           string(res.Mode),
		MatchedPID:     res.MatchedSession.PID,
		MatchedSession: res.MatchedSession.DisplayName,
	}, nil
}

// UpdateConfig validates and persists Bluetooth A2DP Sink settings.
func (s *BluetoothAudioService) UpdateConfig(_ context.Context, req UpdateBluetoothAudioConfigReq) (BluetoothAudioConfigDTO, error) {
	updated, err := s.app.store.Settings.Update(func(cfg *storage.Settings) error {
		if req.AutoConnect != nil {
			cfg.BluetoothAudio.AutoConnect = *req.AutoConnect
		}
		if req.AutoWakeRoute != nil {
			cfg.BluetoothAudio.AutoWakeRoute = *req.AutoWakeRoute
		}
		if req.WakeRouteMode != nil {
			cfg.BluetoothAudio.WakeRouteMode = *req.WakeRouteMode
		}
		if req.WakeDelayMs != nil {
			cfg.BluetoothAudio.WakeDelayMs = *req.WakeDelayMs
		}
		return nil
	})
	if err != nil {
		return BluetoothAudioConfigDTO{}, mapError(err)
	}
	s.emitStateChanged()
	return toBluetoothAudioConfigDTO(updated.BluetoothAudio), nil
}

// close tears down any active session, stops the state monitor goroutine, and closes the
// owned btaudio.Backend. Called exclusively from App.Close().
func (s *BluetoothAudioService) close() error {
	_ = s.beginOperation(context.Background())
	defer s.endOperation()

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	s.mu.Unlock()

	err := s.disconnect(false)

	if s.ownsBackend && s.backend != nil {
		return errors.Join(err, s.backend.Close())
	}
	return err
}

func (s *BluetoothAudioService) disconnect(emit bool) error {
	s.mu.Lock()
	cancel := s.monitorCancel
	done := s.monitorDone
	sess := s.session
	hadSession := sess != nil || s.state != BluetoothAudioStateDisconnected
	s.monitorCancel = nil
	s.monitorDone = nil
	s.session = nil
	s.state = BluetoothAudioStateDisconnected
	s.passive = false
	s.deviceID = ""
	s.deviceName = ""
	s.wakingRoute = false
	s.routeWarning = ""
	s.lastErr = ""
	s.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if done != nil {
		<-done
	}
	var err error
	if sess != nil {
		err = sess.Close()
	}
	if (emit || err != nil) && hadSession {
		s.emitStateChanged()
	}
	return err
}

func (s *BluetoothAudioService) startMonitor(sess btaudio.Session) {
	interval := s.pollInterval
	if interval <= 0 {
		interval = 1 * time.Second
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})

	s.mu.Lock()
	s.monitorCancel = cancel
	s.monitorDone = done
	s.mu.Unlock()

	go func() {
		defer close(done)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				pollCtx, pollCancel := context.WithTimeout(ctx, 2*time.Second)
				st, err := sess.State(pollCtx)
				pollCancel()
				if ctx.Err() != nil {
					return
				}
				if err != nil {
					if errors.Is(err, btaudio.ErrClosed) {
						return
					}
					continue
				}

				nextState := BluetoothAudioStateDisconnected
				if st == btaudio.StateOpened {
					nextState = BluetoothAudioStateConnected
				}

				changed := false
				s.mu.Lock()
				if s.session == sess {
					if s.passive && st == btaudio.StateClosed && s.state == BluetoothAudioStateConnecting {
						// Still waiting for remote phone to initiate in passive mode.
					} else if s.state != nextState {
						s.state = nextState
						changed = true
					}
				}
				s.mu.Unlock()

				if changed {
					s.emitStateChanged()
				}
			}
		}
	}()
}

func (s *BluetoothAudioService) loadConfig() BluetoothAudioConfigDTO {
	if s.app != nil && s.app.store != nil {
		if cfg, err := s.app.store.Settings.Load(); err == nil {
			return toBluetoothAudioConfigDTO(cfg.BluetoothAudio)
		}
	}
	return toBluetoothAudioConfigDTO(storage.DefaultSettings().BluetoothAudio)
}

func (s *BluetoothAudioService) snapshotStatus() BluetoothAudioStatusDTO {
	cfg := s.loadConfig()
	supported := s.backend != nil && s.backend.Supported()
	routeWake := s.supportsRouteWake()
	s.mu.RLock()
	dto := BluetoothAudioStatusDTO{
		Supported:         supported,
		SupportsRouteWake: supported && routeWake,
		State:             s.state,
		Connected:         s.state == BluetoothAudioStateConnected,
		Passive:           s.passive,
		DeviceID:          s.deviceID,
		DeviceName:        s.deviceName,
		WakingRoute:       s.wakingRoute,
		RouteWarning:      s.routeWarning,
		Error:             s.lastErr,
		Config:            cfg,
	}
	s.mu.RUnlock()
	dto.BluetoothHeadsetConflict = s.detectBluetoothHeadsetConflict(routeWake)
	return dto
}

func (s *BluetoothAudioService) emitStateChanged() {
	if s.app == nil || s.app.bus == nil {
		return
	}
	s.app.bus.publish(Event{
		Name: EventBluetoothAudioStateChanged,
		At:   time.Now().UTC(),
		Payload: BluetoothAudioStateChangedEvent{
			Status: s.snapshotStatus(),
		},
	})
}

func (s *BluetoothAudioService) detectBluetoothHeadsetConflict(probeDefault bool) bool {
	if s.app == nil {
		return false
	}
	if sess, _ := s.app.currentSession(""); sess != nil {
		vs := sess.cli.VoiceStatus()
		if isLikelyBluetoothOutputName(vs.OutputDevice.Name) {
			return true
		}
	}
	// Query the actual route only for Windows session routing. BlueZ and
	// unsupported systems must not start or probe a sound server on GUI init.
	if !probeDefault {
		return false
	}
	if mgr := s.app.activeOrSharedDeviceManager(); mgr != nil {
		if dev, err := mgr.DefaultPlaybackDevice(); err == nil && isLikelyBluetoothOutputName(dev.Name) {
			return true
		}
	}
	return false
}

func isLikelyBluetoothOutputName(name string) bool {
	n := strings.ToLower(strings.TrimSpace(name))
	if n == "" {
		return false
	}
	markers := []string{
		"bluetooth",
		"hands-free",
		"handsfree",
		"bthhfenum",
		"a2dp",
		"airpods",
		"freebuds",
		"galaxy buds",
		"pixel buds",
		"wh-1000",
		"wf-1000",
	}
	for _, m := range markers {
		if strings.Contains(n, m) {
			return true
		}
	}
	return false
}

func formatRouteWarning(err error) string {
	if err == nil {
		return ""
	}
	switch {
	case errors.Is(err, btaudio.ErrRouteBounceSkipped):
		return fmt.Sprintf("audio route wake-up skipped (%v)", err)
	case errors.Is(err, btaudio.ErrSessionNotFound):
		return "A2DP audio session not found yet; click Fix No Audio after playing media on your phone"
	default:
		return fmt.Sprintf("audio route wake-up failed: %v", err)
	}
}

func toBluetoothAudioConfigDTO(cfg storage.BluetoothAudioSettings) BluetoothAudioConfigDTO {
	mode := cfg.WakeRouteMode
	if mode == "" {
		mode = "session"
	}
	delay := cfg.WakeDelayMs
	if delay <= 0 {
		delay = 250
	}
	return BluetoothAudioConfigDTO{
		LastDeviceID:   cfg.LastDeviceID,
		LastDeviceName: cfg.LastDeviceName,
		AutoConnect:    cfg.AutoConnect,
		AutoWakeRoute:  cfg.AutoWakeRoute,
		WakeRouteMode:  mode,
		WakeDelayMs:    delay,
	}
}
