package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"ts3client/storage"
	"ts3client/voice/audio"
	"ts3client/voice/btaudio"
)

const (
	defaultBTPollInterval = 1 * time.Second

	btStateDisconnected = "disconnected"
	btStateConnecting   = "connecting"
	btStateConnected    = "connected"
)

// --- BluetoothAudioService JSON DTOs ---

type ListBluetoothAudioDevicesReq struct{}

type BluetoothAudioDeviceDTO struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	IsEnabled bool   `json:"isEnabled"`
}

type ListBluetoothAudioDevicesResp struct {
	Supported bool                      `json:"supported"`
	Devices   []BluetoothAudioDeviceDTO `json:"devices"`
}

type BluetoothAudioConfigDTO struct {
	LastDeviceID   string `json:"lastDeviceId,omitempty"`
	LastDeviceName string `json:"lastDeviceName,omitempty"`
	AutoConnect    bool   `json:"autoConnect"`
	AutoWakeRoute  bool   `json:"autoWakeRoute"`
	WakeRouteMode  string `json:"wakeRouteMode"`
	WakeDelayMs    int    `json:"wakeDelayMs"`
}

type GetBluetoothAudioConfigReq struct{}

type UpdateBluetoothAudioConfigReq struct {
	LastDeviceID   *string `json:"lastDeviceId,omitempty"`
	LastDeviceName *string `json:"lastDeviceName,omitempty"`
	AutoConnect    *bool   `json:"autoConnect,omitempty"`
	AutoWakeRoute  *bool   `json:"autoWakeRoute,omitempty"`
	WakeRouteMode  *string `json:"wakeRouteMode,omitempty"`
	WakeDelayMs    *int    `json:"wakeDelayMs,omitempty"`
}

type BluetoothAudioStatusReq struct{}

type BluetoothAudioStatusDTO struct {
	Supported                bool                    `json:"supported"`
	State                    string                  `json:"state"`
	DeviceID                 string                  `json:"deviceId,omitempty"`
	DeviceName               string                  `json:"deviceName,omitempty"`
	WakeRouteRunning         bool                    `json:"wakeRouteRunning,omitempty"`
	Notice                   string                  `json:"notice,omitempty"`
	LastError                string                  `json:"lastError,omitempty"`
	BluetoothHeadsetConflict bool                    `json:"bluetoothHeadsetConflict"`
	Config                   BluetoothAudioConfigDTO `json:"config"`
}

type ConnectBluetoothAudioReq struct {
	DeviceID    string `json:"deviceId,omitempty"`
	DeviceName  string `json:"deviceName,omitempty"`
	Passive     bool   `json:"passive,omitempty"`
	OpTimeoutMs int    `json:"opTimeoutMs,omitempty"`
}

type DisconnectBluetoothAudioReq struct{}

type WakeBluetoothAudioRouteReq struct {
	Mode    string `json:"mode,omitempty"`
	DelayMs int    `json:"delayMs,omitempty"`
}

type WakeBluetoothAudioRouteResp struct {
	Woken              bool   `json:"woken"`
	Skipped            bool   `json:"skipped,omitempty"`
	Mode               string `json:"mode"`
	MatchedPID         uint32 `json:"matchedPid,omitempty"`
	MatchedSessionName string `json:"matchedSessionName,omitempty"`
	Notice             string `json:"notice,omitempty"`
}

// BluetoothAudioService manages local Bluetooth A2DP Sink playback connections,
// state polling, non-fatal Windows 11 audio route wake-up, and persisted preferences.
type BluetoothAudioService struct {
	app          *App
	backend      btaudio.Backend
	ownsBackend  bool
	pollInterval time.Duration

	mu               sync.Mutex
	closed           bool
	state            string
	deviceID         string
	deviceName       string
	wakeRouteRunning bool
	notice           string
	lastError        string

	session    btaudio.Session
	cancelOp   context.CancelFunc
	pollCancel context.CancelFunc
	pollDone   chan struct{}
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
		pollInterval: defaultBTPollInterval,
		state:        btStateDisconnected,
	}
}

// ListDevices enumerates paired Bluetooth devices capable of streaming A2DP audio to this PC.
func (s *BluetoothAudioService) ListDevices(ctx context.Context, _ ListBluetoothAudioDevicesReq) (ListBluetoothAudioDevicesResp, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if s.backend == nil || !s.backend.Supported() {
		return ListBluetoothAudioDevicesResp{
			Supported: false,
			Devices:   []BluetoothAudioDeviceDTO{},
		}, nil
	}
	devs, err := s.backend.ListDevices(ctx)
	if err != nil {
		return ListBluetoothAudioDevicesResp{Supported: true}, mapError(err)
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

// Status returns the current Bluetooth A2DP Sink connection state, conflict hint, and saved config.
func (s *BluetoothAudioService) Status(_ context.Context, _ BluetoothAudioStatusReq) (BluetoothAudioStatusDTO, error) {
	return s.statusSnapshot(), nil
}

// GetConfig returns the persisted Bluetooth A2DP Sink configuration.
func (s *BluetoothAudioService) GetConfig(_ context.Context, _ GetBluetoothAudioConfigReq) (BluetoothAudioConfigDTO, error) {
	return s.loadConfigDTO(), nil
}

// UpdateConfig updates and persists Bluetooth A2DP Sink preferences.
func (s *BluetoothAudioService) UpdateConfig(_ context.Context, req UpdateBluetoothAudioConfigReq) (BluetoothAudioConfigDTO, error) {
	if s.app == nil || s.app.store == nil {
		return BluetoothAudioConfigDTO{}, newError(ErrCodeInternal, "storage not initialized", nil)
	}
	if req.WakeRouteMode != nil {
		if _, err := btaudio.ParseRouteBounceMode(*req.WakeRouteMode); err != nil {
			return BluetoothAudioConfigDTO{}, invalidArg("%v", err)
		}
	}
	if req.WakeDelayMs != nil && (*req.WakeDelayMs < 0 || *req.WakeDelayMs > 5000) {
		return BluetoothAudioConfigDTO{}, invalidArg("wakeDelayMs %d out of range [0, 5000]", *req.WakeDelayMs)
	}

	updated, err := s.app.store.Settings.Update(func(cfg *storage.Settings) error {
		if req.LastDeviceID != nil {
			cfg.BluetoothAudio.LastDeviceID = strings.TrimSpace(*req.LastDeviceID)
		}
		if req.LastDeviceName != nil {
			cfg.BluetoothAudio.LastDeviceName = strings.TrimSpace(*req.LastDeviceName)
		}
		if req.AutoConnect != nil {
			cfg.BluetoothAudio.AutoConnect = *req.AutoConnect
		}
		if req.AutoWakeRoute != nil {
			cfg.BluetoothAudio.AutoWakeRoute = *req.AutoWakeRoute
		}
		if req.WakeRouteMode != nil {
			mode, _ := btaudio.ParseRouteBounceMode(*req.WakeRouteMode)
			cfg.BluetoothAudio.WakeRouteMode = string(mode)
		}
		if req.WakeDelayMs != nil {
			cfg.BluetoothAudio.WakeDelayMs = *req.WakeDelayMs
		}
		return nil
	})
	if err != nil {
		return BluetoothAudioConfigDTO{}, mapError(err)
	}
	return toBluetoothAudioConfigDTO(updated.BluetoothAudio), nil
}

// Connect establishes a Bluetooth A2DP Sink session with the requested (or last used) paired device,
// optionally runs the non-fatal Windows 11 audio route wake-up, and starts background state polling.
func (s *BluetoothAudioService) Connect(ctx context.Context, req ConnectBluetoothAudioReq) (BluetoothAudioStatusDTO, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if s.backend == nil || !s.backend.Supported() {
		return s.statusSnapshot(), mapError(btaudio.ErrUnsupported)
	}

	cfg := s.loadConfigDTO()
	deviceID := strings.TrimSpace(req.DeviceID)
	deviceName := strings.TrimSpace(req.DeviceName)
	if deviceID == "" {
		deviceID = cfg.LastDeviceID
		if deviceName == "" {
			deviceName = cfg.LastDeviceName
		}
	}
	if deviceID == "" {
		return s.statusSnapshot(), invalidArg("deviceId is required (no lastDeviceId saved)")
	}

	// Resolve friendly device name from paired devices if caller passed only DeviceID.
	if deviceName == "" {
		if devs, err := s.backend.ListDevices(ctx); err == nil {
			for _, d := range devs {
				if d.ID == deviceID && strings.TrimSpace(d.Name) != "" {
					deviceName = d.Name
					break
				}
			}
		}
	}

	// Tear down any existing session or in-flight connect attempt first.
	_ = s.disconnectInternal(false)

	opCtx, opCancel := context.WithCancel(ctx)
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		opCancel()
		return s.statusSnapshot(), mapError(btaudio.ErrClosed)
	}
	s.cancelOp = opCancel
	s.state = btStateConnecting
	s.deviceID = deviceID
	s.deviceName = deviceName
	s.wakeRouteRunning = false
	s.notice = ""
	s.lastError = ""
	s.mu.Unlock()
	s.emitStateLocked(false)

	var opTimeout time.Duration
	if req.OpTimeoutMs > 0 {
		opTimeout = time.Duration(req.OpTimeoutMs) * time.Millisecond
	}

	sess, err := s.backend.Connect(opCtx, deviceID, btaudio.ConnectOptions{
		DeviceName: deviceName,
		Passive:    req.Passive,
		OpTimeout:  opTimeout,
	})
	if err != nil {
		opCancel()
		s.mu.Lock()
		s.cancelOp = nil
		s.state = btStateDisconnected
		s.lastError = err.Error()
		s.mu.Unlock()
		s.emitStateLocked(false)
		return s.statusSnapshot(), mapError(err)
	}

	// Persist last connected device metadata (best-effort).
	resolvedName := sess.DeviceName()
	if resolvedName == "" {
		resolvedName = deviceName
	}
	if s.app != nil && s.app.store != nil {
		_, _ = s.app.store.Settings.Update(func(st *storage.Settings) error {
			st.BluetoothAudio.LastDeviceID = deviceID
			if resolvedName != "" {
				st.BluetoothAudio.LastDeviceName = resolvedName
			}
			return nil
		})
	}

	// Run optional non-fatal audio route wake-up before marking fully ready.
	var wakeNotice string
	if !req.Passive && cfg.AutoWakeRoute {
		mode, parseErr := btaudio.ParseRouteBounceMode(cfg.WakeRouteMode)
		if parseErr == nil && mode != btaudio.RouteBounceNone {
			s.mu.Lock()
			s.wakeRouteRunning = true
			s.mu.Unlock()
			s.emitStateLocked(false)

			delay := time.Duration(cfg.WakeDelayMs) * time.Millisecond
			_, wakeErr := sess.WakeAudioRoute(opCtx, mode, delay)
			if wakeErr != nil {
				if errors.Is(wakeErr, btaudio.ErrRouteBounceSkipped) || errors.Is(wakeErr, btaudio.ErrSessionNotFound) {
					wakeNotice = wakeErr.Error()
				} else if !errors.Is(wakeErr, context.Canceled) {
					wakeNotice = fmt.Sprintf("audio route wake-up skipped: %v", wakeErr)
				}
			}
		}
	}

	opCancel()

	// Determine initial state (active OpenAsync => connected; passive => query session state).
	finalState := btStateConnected
	if req.Passive {
		if st, stErr := sess.State(ctx); stErr == nil && st == btaudio.StateClosed {
			finalState = btStateConnecting
		}
	}

	pollCtx, pollCancel := context.WithCancel(context.Background())
	pollDone := make(chan struct{})

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		pollCancel()
		_ = sess.Close()
		return s.statusSnapshot(), mapError(btaudio.ErrClosed)
	}
	s.cancelOp = nil
	s.session = sess
	s.state = finalState
	s.deviceID = deviceID
	s.deviceName = resolvedName
	s.wakeRouteRunning = false
	s.notice = wakeNotice
	s.lastError = ""
	s.pollCancel = pollCancel
	s.pollDone = pollDone
	s.mu.Unlock()

	s.emitStateLocked(false)
	go s.pollLoop(pollCtx, sess, finalState, pollDone)

	return s.statusSnapshot(), nil
}

// Disconnect closes the active Bluetooth A2DP Sink session (if any) cleanly and idempotently.
func (s *BluetoothAudioService) Disconnect(_ context.Context, _ DisconnectBluetoothAudioReq) (BluetoothAudioStatusDTO, error) {
	err := s.disconnectInternal(true)
	return s.statusSnapshot(), mapError(err)
}

// WakeAudioRoute manually triggers the Windows 11 audio route wake-up for the active session.
func (s *BluetoothAudioService) WakeAudioRoute(ctx context.Context, req WakeBluetoothAudioRouteReq) (WakeBluetoothAudioRouteResp, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if s.backend == nil || !s.backend.Supported() {
		return WakeBluetoothAudioRouteResp{}, mapError(btaudio.ErrUnsupported)
	}

	s.mu.Lock()
	sess := s.session
	s.mu.Unlock()
	if sess == nil {
		return WakeBluetoothAudioRouteResp{}, newError(ErrCodeNotConnected, "no active Bluetooth audio session", btaudio.ErrClosed)
	}

	cfg := s.loadConfigDTO()
	rawMode := strings.TrimSpace(req.Mode)
	if rawMode == "" {
		rawMode = cfg.WakeRouteMode
	}
	mode, err := btaudio.ParseRouteBounceMode(rawMode)
	if err != nil {
		return WakeBluetoothAudioRouteResp{}, invalidArg("%v", err)
	}
	if mode == btaudio.RouteBounceNone {
		mode = btaudio.RouteBounceSession
	}

	delayMs := req.DelayMs
	if delayMs < 0 || delayMs > 5000 {
		return WakeBluetoothAudioRouteResp{}, invalidArg("delayMs %d out of range [0, 5000]", delayMs)
	}
	if delayMs == 0 {
		delayMs = cfg.WakeDelayMs
	}
	delay := time.Duration(delayMs) * time.Millisecond

	s.mu.Lock()
	s.wakeRouteRunning = true
	s.mu.Unlock()
	s.emitStateLocked(false)

	res, wakeErr := sess.WakeAudioRoute(ctx, mode, delay)

	s.mu.Lock()
	s.wakeRouteRunning = false
	if wakeErr == nil {
		s.notice = ""
	} else if errors.Is(wakeErr, btaudio.ErrRouteBounceSkipped) || errors.Is(wakeErr, btaudio.ErrSessionNotFound) {
		s.notice = wakeErr.Error()
	}
	s.mu.Unlock()
	s.emitStateLocked(false)

	if wakeErr != nil {
		if errors.Is(wakeErr, btaudio.ErrRouteBounceSkipped) || errors.Is(wakeErr, btaudio.ErrSessionNotFound) {
			return WakeBluetoothAudioRouteResp{
				Woken:   false,
				Skipped: true,
				Mode:    string(mode),
				Notice:  wakeErr.Error(),
			}, nil
		}
		return WakeBluetoothAudioRouteResp{Mode: string(mode)}, mapError(wakeErr)
	}

	return WakeBluetoothAudioRouteResp{
		Woken:              true,
		Mode:               string(res.Mode),
		MatchedPID:         res.MatchedSession.PID,
		MatchedSessionName: res.MatchedSession.DisplayName,
	}, nil
}

// --- Internal lifecycle & helpers (unexported to preserve mygo binding contract) ---

func (s *BluetoothAudioService) close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	s.mu.Unlock()

	firstErr := s.disconnectInternal(false)
	if s.ownsBackend && s.backend != nil {
		if err := s.backend.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func (s *BluetoothAudioService) disconnectInternal(emitEvent bool) error {
	s.mu.Lock()
	cancelOp := s.cancelOp
	s.cancelOp = nil
	pollCancel := s.pollCancel
	s.pollCancel = nil
	pollDone := s.pollDone
	s.pollDone = nil
	sess := s.session
	s.session = nil
	wasActive := s.state != btStateDisconnected
	s.state = btStateDisconnected
	s.wakeRouteRunning = false
	s.notice = ""
	s.mu.Unlock()

	if cancelOp != nil {
		cancelOp()
	}
	if pollCancel != nil {
		pollCancel()
	}
	if pollDone != nil {
		<-pollDone
	}

	var closeErr error
	if sess != nil {
		closeErr = sess.Close()
	}
	if emitEvent && wasActive {
		s.emitStateLocked(false)
	}
	return closeErr
}

func (s *BluetoothAudioService) pollLoop(ctx context.Context, sess btaudio.Session, initialState string, done chan struct{}) {
	defer close(done)
	interval := s.pollInterval
	if interval <= 0 {
		interval = defaultBTPollInterval
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	lastState := initialState
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			st, err := sess.State(ctx)
			if err != nil {
				if ctx.Err() != nil || errors.Is(err, btaudio.ErrClosed) {
					return
				}
				continue
			}
			nextState := btStateDisconnected
			if st == btaudio.StateOpened {
				nextState = btStateConnected
			}
			if nextState != lastState {
				lastState = nextState
				s.mu.Lock()
				if s.session != sess {
					s.mu.Unlock()
					return
				}
				s.state = nextState
				s.mu.Unlock()
				s.emitStateLocked(false)
			}
		}
	}
}

func (s *BluetoothAudioService) statusSnapshot() BluetoothAudioStatusDTO {
	s.mu.Lock()
	st := s.state
	devID := s.deviceID
	devName := s.deviceName
	waking := s.wakeRouteRunning
	notice := s.notice
	lastErr := s.lastError
	s.mu.Unlock()

	return BluetoothAudioStatusDTO{
		Supported:                s.backend != nil && s.backend.Supported(),
		State:                    st,
		DeviceID:                 devID,
		DeviceName:               devName,
		WakeRouteRunning:         waking,
		Notice:                   notice,
		LastError:                lastErr,
		BluetoothHeadsetConflict: s.detectBluetoothHeadsetConflict(),
		Config:                   s.loadConfigDTO(),
	}
}

func (s *BluetoothAudioService) emitStateLocked(holdingLock bool) {
	if s.app == nil || s.app.bus == nil {
		return
	}
	var ev BluetoothAudioStateChangedEvent
	if !holdingLock {
		s.mu.Lock()
	}
	ev = BluetoothAudioStateChangedEvent{
		State:                    s.state,
		DeviceID:                 s.deviceID,
		DeviceName:               s.deviceName,
		WakeRouteRunning:         s.wakeRouteRunning,
		Notice:                   s.notice,
		Error:                    s.lastError,
		BluetoothHeadsetConflict: s.detectBluetoothHeadsetConflict(),
	}
	if !holdingLock {
		s.mu.Unlock()
	}
	s.app.bus.publish(Event{
		Name:    EventBluetoothAudioStateChanged,
		At:      time.Now().UTC(),
		Payload: ev,
	})
}

func (s *BluetoothAudioService) loadConfigDTO() BluetoothAudioConfigDTO {
	if s.app == nil || s.app.store == nil {
		return toBluetoothAudioConfigDTO(storage.DefaultSettings().BluetoothAudio)
	}
	cfg, err := s.app.store.Settings.Load()
	if err != nil {
		return toBluetoothAudioConfigDTO(storage.DefaultSettings().BluetoothAudio)
	}
	return toBluetoothAudioConfigDTO(cfg.BluetoothAudio)
}

func toBluetoothAudioConfigDTO(c storage.BluetoothAudioSettings) BluetoothAudioConfigDTO {
	mode := c.WakeRouteMode
	if mode == "" {
		mode = string(btaudio.RouteBounceSession)
	}
	delayMs := c.WakeDelayMs
	if delayMs <= 0 {
		delayMs = int(btaudio.DefaultRouteBounceDelay / time.Millisecond)
	}
	return BluetoothAudioConfigDTO{
		LastDeviceID:   c.LastDeviceID,
		LastDeviceName: c.LastDeviceName,
		AutoConnect:    c.AutoConnect,
		AutoWakeRoute:  c.AutoWakeRoute,
		WakeRouteMode:  mode,
		WakeDelayMs:    delayMs,
	}
}

// detectBluetoothHeadsetConflict checks whether the active or saved playback device
// appears to be a Bluetooth headset, where simultaneous A2DP Sink + A2DP Source/HFP
// on the same PC Bluetooth adapter can degrade audio quality.
func (s *BluetoothAudioService) detectBluetoothHeadsetConflict() bool {
	if s.app == nil {
		return false
	}
	if sess, _ := s.app.currentSession(""); sess != nil {
		vs := sess.cli.VoiceStatus()
		if looksLikeBluetoothHeadsetName(vs.OutputDevice.Name) {
			return true
		}
	}
	if mgr := s.app.activeOrSharedDeviceManager(); mgr != nil {
		if dev, err := mgr.DefaultDevice(audio.DeviceKindPlayback); err == nil {
			if looksLikeBluetoothHeadsetName(dev.Name) {
				return true
			}
		}
	}
	return false
}

func looksLikeBluetoothHeadsetName(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	if lower == "" {
		return false
	}
	for _, kw := range []string{
		"bluetooth",
		"hands-free",
		"ag audio",
		"bthhf",
		"airpods",
		"freebuds",
		"galaxy buds",
		"wh-1000",
		"wf-1000",
	} {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return false
}
