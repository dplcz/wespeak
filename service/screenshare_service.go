package service

import (
	"context"
	"strings"
	"sync"

	"ts3client/client"
	"ts3client/protocol"
	"ts3client/storage"
)

// ScreenShareService exposes JSON-serializable desktop-only FEAT-030 screen-share RPCs.
// High-frequency decoded frames travel exclusively over App.SubscribeScreenFrames.
type ScreenShareService struct {
	app *App

	mu         sync.RWMutex
	frameSubs  map[uint64]func(ScreenYUVFrame)
	nextSubID  uint64
	configured map[string]bool
}

func newScreenShareService(app *App) *ScreenShareService {
	return &ScreenShareService{
		app:        app,
		frameSubs:  make(map[uint64]func(ScreenYUVFrame)),
		configured: make(map[string]bool),
	}
}

// ScreenYUVFrame carries one decoded NV12 frame in BT.709 limited range without JSON marshaling.
type ScreenYUVFrame struct {
	SessionID     string
	OwnerClientID uint16
	StreamID      uint32
	Format        string
	Width         int
	Height        int
	Planes        [2][]byte
	Strides       [2]int
	Matrix        string
	FullRange     bool
	Release       func()
}

// SubscribeScreenFrames registers a low-overhead Go callback for decoded screen frames.
func (a *App) SubscribeScreenFrames(fn func(ScreenYUVFrame)) func() {
	if a == nil || a.ScreenShare == nil || fn == nil {
		return func() {}
	}
	return a.ScreenShare.subscribeFrames(fn)
}

func (s *ScreenShareService) subscribeFrames(fn func(ScreenYUVFrame)) func() {
	s.mu.Lock()
	s.nextSubID++
	id := s.nextSubID
	s.frameSubs[id] = fn
	s.mu.Unlock()
	return func() {
		s.mu.Lock()
		delete(s.frameSubs, id)
		s.mu.Unlock()
	}
}

func (s *ScreenShareService) publishFrame(f ScreenYUVFrame) {
	s.mu.RLock()
	if len(s.frameSubs) == 0 {
		s.mu.RUnlock()
		return
	}
	subs := make([]func(ScreenYUVFrame), 0, len(s.frameSubs))
	for _, fn := range s.frameSubs {
		subs = append(subs, fn)
	}
	s.mu.RUnlock()
	for _, fn := range subs {
		fn(f)
	}
}

// --- Bindable DTOs (pure JSON structs, camelCase tags, zero internal types) ---

type ScreenCaptureSourceDTO struct {
	ID       uint64 `json:"id"`
	IsWindow bool   `json:"isWindow"`
	Title    string `json:"title"`
	App      string `json:"app,omitempty"`
	Width    int    `json:"width,omitempty"`
	Height   int    `json:"height,omitempty"`
	Primary  bool   `json:"primary,omitempty"`
}

type ScreenRemoteShareDTO struct {
	ClientID uint16 `json:"clientId"`
	StreamID uint32 `json:"streamId"`
	Preset   string `json:"preset"`
	Width    int    `json:"width"`
	Height   int    `json:"height"`
	FPS      int    `json:"fps"`
	SrcKind  string `json:"srcKind"`
	Path     string `json:"path"`
	Clamped  bool   `json:"clamped"`
}

type ScreenListSourcesReq struct {
	SessionID string `json:"sessionId,omitempty"`
}

type ScreenListSourcesResp struct {
	Sources []ScreenCaptureSourceDTO `json:"sources,omitempty"`
}

type ScreenStartShareReq struct {
	SessionID  string `json:"sessionId,omitempty"`
	SourceID   uint64 `json:"sourceId"`
	IsWindow   bool   `json:"isWindow"`
	Preset     string `json:"preset,omitempty"`
	HideCursor bool   `json:"hideCursor"`
}

type ScreenStopShareReq struct {
	SessionID string `json:"sessionId,omitempty"`
}

type ScreenSetPresetReq struct {
	SessionID string `json:"sessionId,omitempty"`
	Preset    string `json:"preset"`
}

type ScreenStartWatchReq struct {
	SessionID string `json:"sessionId,omitempty"`
	ClientID  uint16 `json:"clientId"`
}

type ScreenStopWatchReq struct {
	SessionID string `json:"sessionId,omitempty"`
}

type ScreenSetDecodeModeReq struct {
	SessionID string `json:"sessionId,omitempty"`
	Mode      string `json:"mode"`
}

type ScreenGetStatusReq struct {
	SessionID string `json:"sessionId,omitempty"`
}

type ScreenStatusResp struct {
	SessionID       string                 `json:"sessionId,omitempty"`
	Available       bool                   `json:"available"`
	Sharing         bool                   `json:"sharing"`
	ShareStreamID   uint32                 `json:"shareStreamId,omitempty"`
	SharePreset     string                 `json:"sharePreset,omitempty"`
	ShareSrcKind    string                 `json:"shareSrcKind,omitempty"`
	ShareWidth      int                    `json:"shareWidth,omitempty"`
	ShareHeight     int                    `json:"shareHeight,omitempty"`
	ShareFPS        int                    `json:"shareFps,omitempty"`
	ShareClamped    bool                   `json:"shareClamped,omitempty"`
	SharePath       string                 `json:"sharePath,omitempty"`
	ShareMinimized  bool                   `json:"shareMinimized,omitempty"`
	ShareEncoderHW  bool                   `json:"shareEncoderHw,omitempty"`
	ViewerCount     int                    `json:"viewerCount,omitempty"`
	SharePausedIdle bool                   `json:"sharePausedIdle,omitempty"`
	ShareError      string                 `json:"shareError,omitempty"`
	Watching        bool                   `json:"watching"`
	WatchOwnerID    uint16                 `json:"watchOwnerId,omitempty"`
	WatchStreamID   uint32                 `json:"watchStreamId,omitempty"`
	WatchWidth      int                    `json:"watchWidth,omitempty"`
	WatchHeight     int                    `json:"watchHeight,omitempty"`
	WatchFPS        int                    `json:"watchFps,omitempty"`
	WatchPath       string                 `json:"watchPath,omitempty"`
	WatchClamped    bool                   `json:"watchClamped,omitempty"`
	WatchAwaiting   bool                   `json:"watchAwaiting,omitempty"`
	DecodeMode      string                 `json:"decodeMode"`
	DecodeActive    string                 `json:"decodeActive,omitempty"`
	DecodeFallback  bool                   `json:"decodeFallback,omitempty"`
	DecodeError     string                 `json:"decodeError,omitempty"`
	RemoteShares    []ScreenRemoteShareDTO `json:"remoteShares,omitempty"`
}

func toScreenStatusResp(sessionID string, st client.ScreenShareStatus) ScreenStatusResp {
	var rem []ScreenRemoteShareDTO
	if len(st.RemoteShares) > 0 {
		rem = make([]ScreenRemoteShareDTO, len(st.RemoteShares))
		for i, r := range st.RemoteShares {
			rem[i] = ScreenRemoteShareDTO{
				ClientID: uint16(r.ClientID),
				StreamID: r.StreamID,
				Preset:   r.Preset,
				Width:    r.Width,
				Height:   r.Height,
				FPS:      r.FPS,
				SrcKind:  r.SrcKind,
				Path:     r.Path,
				Clamped:  r.Clamped,
			}
		}
	}
	return ScreenStatusResp{
		SessionID:       sessionID,
		Available:       st.Available,
		Sharing:         st.Sharing,
		ShareStreamID:   st.ShareStreamID,
		SharePreset:     st.SharePreset,
		ShareSrcKind:    st.ShareSrcKind,
		ShareWidth:      st.ShareWidth,
		ShareHeight:     st.ShareHeight,
		ShareFPS:        st.ShareFPS,
		ShareClamped:    st.ShareClamped,
		SharePath:       st.SharePath,
		ShareMinimized:  st.ShareMinimized,
		ShareEncoderHW:  st.ShareEncoderHW,
		ViewerCount:     st.ViewerCount,
		SharePausedIdle: st.SharePausedIdle,
		ShareError:      st.ShareError,
		Watching:        st.Watching,
		WatchOwnerID:    uint16(st.WatchOwnerID),
		WatchStreamID:   st.WatchStreamID,
		WatchWidth:      st.WatchWidth,
		WatchHeight:     st.WatchHeight,
		WatchFPS:        st.WatchFPS,
		WatchPath:       st.WatchPath,
		WatchClamped:    st.WatchClamped,
		WatchAwaiting:   st.WatchAwaiting,
		DecodeMode:      st.DecodeMode,
		DecodeActive:    st.DecodeActive,
		DecodeFallback:  st.DecodeFallback,
		DecodeError:     st.DecodeError,
		RemoteShares:    rem,
	}
}

func (s *ScreenShareService) attachClient(sess *activeSession) {
	if s == nil || sess == nil || sess.cli == nil {
		return
	}
	s.mu.Lock()
	if s.configured[sess.id] {
		s.mu.Unlock()
		return
	}
	s.configured[sess.id] = true
	s.mu.Unlock()

	var prefs storage.ScreenShareSettings
	if loaded, err := s.app.store.Settings.Load(); err == nil {
		prefs = loaded.ScreenShare
	}
	sessID := sess.id
	sess.cli.ConfigureScreenShare(client.ScreenShareConfig{
		DefaultPreset: prefs.DefaultPreset,
		DecodeMode:    prefs.DecodeMode,
		HideCursor:    prefs.HideCursor,
		OnState: func(st client.ScreenShareStatus) {
			s.emitState(sessID, st)
		},
		OnFrame: func(f client.ScreenYUVFrame) {
			s.publishFrame(ScreenYUVFrame{
				SessionID:     sessID,
				OwnerClientID: uint16(f.OwnerClientID),
				StreamID:      f.StreamID,
				Format:        "nv12",
				Width:         f.Width,
				Height:        f.Height,
				Planes:        [2][]byte{f.Y, f.UV},
				Strides:       [2]int{f.YStride, f.UVStride},
				Matrix:        "bt709",
				FullRange:     false,
			})
		},
	})
}

func (s *ScreenShareService) onDisconnected(sessionID string) {
	s.mu.Lock()
	delete(s.configured, sessionID)
	s.mu.Unlock()
	s.emitState(sessionID, client.ScreenShareStatus{DecodeMode: "auto"})
}

func (s *ScreenShareService) emitState(sessionID string, st client.ScreenShareStatus) {
	resp := toScreenStatusResp(sessionID, st)
	s.app.bus.publish(Event{
		Name:      EventScreenShareStateChanged,
		SessionID: sessionID,
		Payload:   ScreenShareStateChangedEvent{Status: resp},
	})
}

func (s *ScreenShareService) close() {
	s.mu.Lock()
	clear(s.configured)
	clear(s.frameSubs)
	s.mu.Unlock()
}

func normalizeScreenPreset(p string) string {
	switch strings.ToLower(strings.TrimSpace(p)) {
	case "low":
		return "low"
	case "high":
		return "high"
	default:
		return "medium"
	}
}

func normalizeScreenDecodeMode(m string) string {
	switch strings.ToLower(strings.TrimSpace(m)) {
	case "hw", "hardware":
		return "hw"
	case "sw", "software":
		return "sw"
	default:
		return "auto"
	}
}

func (s *ScreenShareService) ListSources(ctx context.Context, req ScreenListSourcesReq) (ScreenListSourcesResp, error) {
	sess, err := s.app.requireSession(req.SessionID)
	if err != nil {
		return ScreenListSourcesResp{}, mapError(err)
	}
	s.attachClient(sess)
	raw, err := sess.cli.ListScreenSources(ctx)
	if err != nil {
		return ScreenListSourcesResp{}, mapError(err)
	}
	out := make([]ScreenCaptureSourceDTO, len(raw))
	for i, src := range raw {
		out[i] = ScreenCaptureSourceDTO{
			ID:       src.ID,
			IsWindow: src.IsWindow,
			Title:    src.Title,
			App:      src.App,
			Width:    src.Width,
			Height:   src.Height,
			Primary:  src.Primary,
		}
	}
	return ScreenListSourcesResp{Sources: out}, nil
}

func (s *ScreenShareService) StartShare(ctx context.Context, req ScreenStartShareReq) (ScreenStatusResp, error) {
	sess, err := s.app.requireSession(req.SessionID)
	if err != nil {
		return ScreenStatusResp{}, mapError(err)
	}
	s.attachClient(sess)
	preset := normalizeScreenPreset(req.Preset)
	_, _ = s.app.store.Settings.Update(func(cfg *storage.Settings) error {
		cfg.ScreenShare.DefaultPreset = preset
		cfg.ScreenShare.HideCursor = req.HideCursor
		return nil
	})
	if err := sess.cli.StartScreenShare(ctx, req.SourceID, req.IsWindow, preset, req.HideCursor); err != nil {
		return toScreenStatusResp(sess.id, sess.cli.ScreenShareStatus()), mapError(err)
	}
	st := sess.cli.ScreenShareStatus()
	s.emitState(sess.id, st)
	return toScreenStatusResp(sess.id, st), nil
}

func (s *ScreenShareService) StopShare(ctx context.Context, req ScreenStopShareReq) (ScreenStatusResp, error) {
	sess, err := s.app.requireSession(req.SessionID)
	if err != nil {
		return ScreenStatusResp{}, mapError(err)
	}
	if err := sess.cli.StopScreenShare(ctx); err != nil {
		return ScreenStatusResp{}, mapError(err)
	}
	st := sess.cli.ScreenShareStatus()
	s.emitState(sess.id, st)
	return toScreenStatusResp(sess.id, st), nil
}

func (s *ScreenShareService) SetPreset(ctx context.Context, req ScreenSetPresetReq) (ScreenStatusResp, error) {
	sess, err := s.app.requireSession(req.SessionID)
	if err != nil {
		return ScreenStatusResp{}, mapError(err)
	}
	s.attachClient(sess)
	preset := normalizeScreenPreset(req.Preset)
	_, _ = s.app.store.Settings.Update(func(cfg *storage.Settings) error {
		cfg.ScreenShare.DefaultPreset = preset
		return nil
	})
	if err := sess.cli.SetScreenPreset(ctx, preset); err != nil {
		return ScreenStatusResp{}, mapError(err)
	}
	st := sess.cli.ScreenShareStatus()
	s.emitState(sess.id, st)
	return toScreenStatusResp(sess.id, st), nil
}

func (s *ScreenShareService) StartWatch(ctx context.Context, req ScreenStartWatchReq) (ScreenStatusResp, error) {
	sess, err := s.app.requireSession(req.SessionID)
	if err != nil {
		return ScreenStatusResp{}, mapError(err)
	}
	s.attachClient(sess)
	if err := sess.cli.StartScreenWatch(ctx, protocol.ClientId(req.ClientID)); err != nil {
		return toScreenStatusResp(sess.id, sess.cli.ScreenShareStatus()), mapError(err)
	}
	st := sess.cli.ScreenShareStatus()
	s.emitState(sess.id, st)
	return toScreenStatusResp(sess.id, st), nil
}

func (s *ScreenShareService) StopWatch(ctx context.Context, req ScreenStopWatchReq) (ScreenStatusResp, error) {
	sess, err := s.app.requireSession(req.SessionID)
	if err != nil {
		return ScreenStatusResp{}, mapError(err)
	}
	if err := sess.cli.StopScreenWatch(ctx); err != nil {
		return ScreenStatusResp{}, mapError(err)
	}
	st := sess.cli.ScreenShareStatus()
	s.emitState(sess.id, st)
	return toScreenStatusResp(sess.id, st), nil
}

func (s *ScreenShareService) SetDecodeMode(ctx context.Context, req ScreenSetDecodeModeReq) (ScreenStatusResp, error) {
	_ = ctx
	mode := normalizeScreenDecodeMode(req.Mode)
	_, _ = s.app.store.Settings.Update(func(cfg *storage.Settings) error {
		cfg.ScreenShare.DecodeMode = mode
		return nil
	})
	sess, err := s.app.requireSession(req.SessionID)
	if err != nil {
		return ScreenStatusResp{DecodeMode: mode}, nil
	}
	s.attachClient(sess)
	if err := sess.cli.SetScreenDecodeMode(mode); err != nil {
		return ScreenStatusResp{}, mapError(err)
	}
	st := sess.cli.ScreenShareStatus()
	s.emitState(sess.id, st)
	return toScreenStatusResp(sess.id, st), nil
}

func (s *ScreenShareService) GetStatus(ctx context.Context, req ScreenGetStatusReq) (ScreenStatusResp, error) {
	_ = ctx
	sess, err := s.app.requireSession(req.SessionID)
	if err != nil {
		var prefs storage.ScreenShareSettings
	if loaded, err := s.app.store.Settings.Load(); err == nil {
		prefs = loaded.ScreenShare
	}
		return ScreenStatusResp{
			SharePreset: normalizeScreenPreset(prefs.DefaultPreset),
			DecodeMode:  normalizeScreenDecodeMode(prefs.DecodeMode),
		}, nil
	}
	s.attachClient(sess)
	return toScreenStatusResp(sess.id, sess.cli.ScreenShareStatus()), nil
}
