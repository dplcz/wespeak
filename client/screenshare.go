//go:build !android && !ios

package client

import (
	"context"
	"sync"
	"time"

	"ts3client/internal/crypto"
	"ts3client/internal/screenshare"
	"ts3client/internal/vlan"
	"ts3client/protocol"
)

// ScreenShareUnsupported indicates screen sharing is unavailable on this platform.
var ErrScreenShareUnsupported = screenshare.ErrPlatformUnsupported

// ScreenCaptureSource describes one selectable monitor or application window.
type ScreenCaptureSource struct {
	ID       uint64 `json:"id"`
	IsWindow bool   `json:"isWindow"`
	Title    string `json:"title"`
	App      string `json:"app,omitempty"`
	Width    int    `json:"width,omitempty"`
	Height   int    `json:"height,omitempty"`
	Primary  bool   `json:"primary,omitempty"`
}

// ScreenRemoteShareInfo describes a remote peer currently announcing a screen share.
type ScreenRemoteShareInfo struct {
	ClientID protocol.ClientId `json:"clientId"`
	StreamID uint32            `json:"streamId"`
	Preset   string            `json:"preset"`
	Width    int               `json:"width"`
	Height   int               `json:"height"`
	FPS      int               `json:"fps"`
	SrcKind  string            `json:"srcKind"`
	Path     string            `json:"path"`
	Clamped  bool              `json:"clamped"`
}

// ScreenYUVFrame carries one decoded NV12 frame in BT.709 limited range.
type ScreenYUVFrame struct {
	OwnerClientID protocol.ClientId
	StreamID      uint32
	Width         int
	Height        int
	YStride       int
	UVStride      int
	Y             []byte
	UV            []byte
}

// ScreenShareStatus summarizes local and remote FEAT-030 screen-share state.
type ScreenShareStatus struct {
	Available       bool                    `json:"available"`
	Sharing         bool                    `json:"sharing"`
	ShareStreamID   uint32                  `json:"shareStreamId,omitempty"`
	SharePreset     string                  `json:"sharePreset,omitempty"`
	ShareSrcKind    string                  `json:"shareSrcKind,omitempty"`
	ShareWidth      int                     `json:"shareWidth,omitempty"`
	ShareHeight     int                     `json:"shareHeight,omitempty"`
	ShareFPS        int                     `json:"shareFps,omitempty"`
	ShareClamped    bool                    `json:"shareClamped,omitempty"`
	SharePath       string                  `json:"sharePath,omitempty"`
	ShareMinimized  bool                    `json:"shareMinimized,omitempty"`
	ShareEncoderHW  bool                    `json:"shareEncoderHw,omitempty"`
	ViewerCount     int                     `json:"viewerCount,omitempty"`
	SharePausedIdle bool                    `json:"sharePausedIdle,omitempty"`
	ShareError      string                  `json:"shareError,omitempty"`
	Watching        bool                    `json:"watching"`
	WatchOwnerID    protocol.ClientId       `json:"watchOwnerId,omitempty"`
	WatchStreamID   uint32                  `json:"watchStreamId,omitempty"`
	WatchWidth      int                     `json:"watchWidth,omitempty"`
	WatchHeight     int                     `json:"watchHeight,omitempty"`
	WatchFPS        int                     `json:"watchFps,omitempty"`
	WatchPath       string                  `json:"watchPath,omitempty"`
	WatchClamped    bool                    `json:"watchClamped,omitempty"`
	WatchAwaiting   bool                    `json:"watchAwaiting,omitempty"`
	DecodeMode      string                  `json:"decodeMode"`
	DecodeActive    string                  `json:"decodeActive,omitempty"`
	DecodeFallback  bool                    `json:"decodeFallback,omitempty"`
	DecodeError     string                  `json:"decodeError,omitempty"`
	RemoteShares    []ScreenRemoteShareInfo `json:"remoteShares,omitempty"`
	CtrlFlood524    uint64                  `json:"ctrlFlood524,omitempty"`
	DecryptErrors   uint64                  `json:"decryptErrors,omitempty"`
	ReplayDrops     uint64                  `json:"replayDrops,omitempty"`
	DroppedAuth     uint64                  `json:"droppedAuth,omitempty"`
	TXPackets       uint64                  `json:"txPackets,omitempty"`
	TXBytes         uint64                  `json:"txBytes,omitempty"`
	RXPackets       uint64                  `json:"rxPackets,omitempty"`
	RXBytes         uint64                  `json:"rxBytes,omitempty"`
}

// ScreenShareConfig configures defaults and callbacks for FEAT-030 screen sharing.
type ScreenShareConfig struct {
	DefaultPreset string
	DecodeMode    string
	HideCursor    bool
	OnState       func(ScreenShareStatus)
	OnFrame       func(ScreenYUVFrame)
}

type screenState struct {
	mgr        *screenshare.Manager
	vlanMgr    *vlan.Manager
	directDT   vlan.DirectTransport
	unsubVLAN  func()
	unsubMagic func()
	cfg        ScreenShareConfig
}

type vlanDirectAdapter struct {
	dt vlan.DirectTransport
}

func (a vlanDirectAdapter) PeerDirectReady(target protocol.ClientId) (int, bool) {
	maxP, _, ok := a.dt.PeerDirectReady(target)
	return maxP, ok
}

func (a vlanDirectAdapter) SendDirect(targets []protocol.ClientId, magic [4]byte, frame []byte) ([]protocol.ClientId, []protocol.ClientId, error) {
	return a.dt.SendDirect(targets, magic, frame)
}

func (a vlanDirectAdapter) RegisterMagicHandler(magic [4]byte, fn func(from protocol.ClientId, frame []byte, receivedAt time.Time)) func() {
	return a.dt.RegisterMagicHandler(magic, fn)
}

func (a vlanDirectAdapter) OnPeerPathChanged(fn func(peer protocol.ClientId, maxPayload int, isDirect bool)) func() {
	return a.dt.OnPeerPathChanged(func(info vlan.PeerPathInfo) {
		fn(info.ClientID, info.MaxPayload, info.Mode.IsP2P())
	})
}

type vlanScreenAdapter struct {
	mgr *vlan.Manager
}

func (a vlanScreenAdapter) SessionContext() (protocol.ChannelId, string, bool) {
	return a.mgr.SessionContext()
}

func (a vlanScreenAdapter) IsPeerEstablished(peerID protocol.ClientId) (protocol.Uid, bool) {
	return a.mgr.IsPeerEstablished(peerID)
}

func (a vlanScreenAdapter) EstablishedPeers() []protocol.ClientId {
	return a.mgr.EstablishedPeers()
}

func (a vlanScreenAdapter) DeriveOwnGroupSubkey(infoPrefix string) (screenshare.GroupKeyMaterial, bool) {
	h, ok := a.mgr.DeriveOwnGroupSubkey(infoPrefix)
	if !ok {
		return screenshare.GroupKeyMaterial{}, false
	}
	return screenshare.GroupKeyMaterial{
		ChannelID: h.ChannelID,
		SenderUID: h.SenderUID,
		Epoch:     h.Epoch,
		Key:       h.Key,
	}, true
}

func (a vlanScreenAdapter) DerivePeerGroupSubkey(from protocol.ClientId, keyID uint8, infoPrefix string) (screenshare.GroupKeyMaterial, bool) {
	h, ok := a.mgr.DerivePeerGroupSubkey(from, keyID, infoPrefix)
	if !ok {
		return screenshare.GroupKeyMaterial{}, false
	}
	return screenshare.GroupKeyMaterial{
		ChannelID: h.ChannelID,
		SenderUID: h.SenderUID,
		Epoch:     h.Epoch,
		Key:       h.Key,
	}, true
}

func (a vlanScreenAdapter) IsJumboEnabled() bool {
	return a.mgr.IsJumboEnabled()
}

func (a vlanScreenAdapter) MaxWhisperRawPayload(targets []protocol.ClientId) int {
	return a.mgr.MaxWhisperRawPayload(targets)
}

type directPeerToucher interface {
	TouchPeer(peerID protocol.ClientId, at time.Time)
}

func (a vlanScreenAdapter) TouchPeer(peerID protocol.ClientId, at time.Time) {
	if a.mgr != nil {
		a.mgr.TouchPeer(peerID, at)
	}
}

func (a vlanScreenAdapter) MaybeRehandshakePeer(ctx context.Context, peerID protocol.ClientId) {
	if a.mgr != nil {
		a.mgr.MaybeRehandshakePeer(ctx, peerID)
	}
}

func (a vlanScreenAdapter) SendRawToTargets(targets []protocol.ClientId, frame []byte) error {
	return a.mgr.SendRawToTargets(targets, frame)
}

type clientScreenHost struct {
	c        *Client
	vlanHost clientVLANHost
	rateMu   sync.Mutex
	lastAt   time.Time
	lastSum  uint64
	lastBPS  uint64
}

func (h *clientScreenHost) CurrentChannelID() protocol.ChannelId {
	return h.vlanHost.CurrentChannelID()
}

func (h *clientScreenHost) OwnClientID() protocol.ClientId {
	return h.vlanHost.OwnClientID()
}

func (h *clientScreenHost) OwnUID() protocol.Uid {
	return h.vlanHost.OwnUID()
}

func (h *clientScreenHost) Identity() *crypto.Identity {
	return h.vlanHost.Identity()
}

func (h *clientScreenHost) PeerInCurrentChannel(clientID protocol.ClientId) (protocol.Uid, bool) {
	return h.vlanHost.PeerInCurrentChannel(clientID)
}

func (h *clientScreenHost) SendPluginCmd(ctx context.Context, name, data string, target protocol.PluginTargetMode, targetClientID *protocol.ClientId) error {
	return h.vlanHost.SendPluginCmd(ctx, name, data, target, targetClientID)
}

func (h *clientScreenHost) VLANActiveBPS() uint64 {
	mgr := h.c.getVLANManager()
	if mgr == nil {
		return 0
	}
	st := mgr.Stats()
	total := st.TXBytes + st.RXBytes
	now := time.Now()
	h.rateMu.Lock()
	defer h.rateMu.Unlock()
	if h.lastAt.IsZero() {
		h.lastAt = now
		h.lastSum = total
		return 0
	}
	dt := now.Sub(h.lastAt).Seconds()
	if dt >= 0.5 {
		if total >= h.lastSum {
			h.lastBPS = uint64(float64(total-h.lastSum) / dt)
		} else {
			h.lastBPS = 0
		}
		h.lastAt = now
		h.lastSum = total
	}
	return h.lastBPS
}

func (h *clientScreenHost) PingRTTMs() int {
	return int(h.c.PingRTT().Milliseconds())
}

func toClientScreenStatus(s screenshare.StatusSnapshot) ScreenShareStatus {
	var rem []ScreenRemoteShareInfo
	if len(s.RemoteShares) > 0 {
		rem = make([]ScreenRemoteShareInfo, len(s.RemoteShares))
		for i, r := range s.RemoteShares {
			rem[i] = ScreenRemoteShareInfo(r)
		}
	}
	return ScreenShareStatus{
		Available:       s.Available,
		Sharing:         s.Sharing,
		ShareStreamID:   s.ShareStreamID,
		SharePreset:     s.SharePreset,
		ShareSrcKind:    s.ShareSrcKind,
		ShareWidth:      s.ShareWidth,
		ShareHeight:     s.ShareHeight,
		ShareFPS:        s.ShareFPS,
		ShareClamped:    s.ShareClamped,
		SharePath:       s.SharePath,
		ShareMinimized:  s.ShareMinimized,
		ShareEncoderHW:  s.ShareEncoderHW,
		ViewerCount:     s.ViewerCount,
		SharePausedIdle: s.SharePausedIdle,
		ShareError:      s.ShareError,
		Watching:        s.Watching,
		WatchOwnerID:    s.WatchOwnerID,
		WatchStreamID:   s.WatchStreamID,
		WatchWidth:      s.WatchWidth,
		WatchHeight:     s.WatchHeight,
		WatchFPS:        s.WatchFPS,
		WatchPath:       s.WatchPath,
		WatchClamped:    s.WatchClamped,
		WatchAwaiting:   s.WatchAwaiting,
		DecodeMode:      s.DecodeMode,
		DecodeActive:    s.DecodeActive,
		DecodeFallback:  s.DecodeFallback,
		DecodeError:     s.DecodeError,
		RemoteShares:    rem,
		CtrlFlood524:    s.CtrlFlood524,
		DecryptErrors:   s.DecryptErrors,
		ReplayDrops:     s.ReplayDrops,
		DroppedAuth:     s.DroppedAuth,
		TXPackets:       s.TXPackets,
		TXBytes:         s.TXBytes,
		RXPackets:       s.RXPackets,
		RXBytes:         s.RXBytes,
	}
}

// ConfigureScreenShare stores defaults/callbacks for FEAT-030 screen sharing.
func (c *Client) ConfigureScreenShare(cfg ScreenShareConfig) {
	c.mu.Lock()
	c.screen.cfg = cfg
	c.mu.Unlock()
}

func (c *Client) getScreenShareManager() *screenshare.Manager {
	c.mu.Lock()
	mgr := c.screen.mgr
	c.mu.Unlock()
	return mgr
}

func (c *Client) ensureScreenShareManager() (*screenshare.Manager, error) {
	vlanMgr := c.getVLANManager()
	if vlanMgr == nil || !vlanMgr.Enabled() {
		return nil, screenshare.ErrNotInVLAN
	}
	directDT := c.VLANDirectTransport()
	c.mu.Lock()
	if c.screen.mgr != nil && c.screen.vlanMgr == vlanMgr && c.screen.directDT == directDT {
		mgr := c.screen.mgr
		c.mu.Unlock()
		return mgr, nil
	}
	oldMgr := c.screen.mgr
	oldUnsub := c.screen.unsubVLAN
	oldMagic := c.screen.unsubMagic
	cfg := c.screen.cfg
	c.screen.mgr = nil
	c.screen.vlanMgr = nil
	c.screen.directDT = nil
	c.screen.unsubVLAN = nil
	c.screen.unsubMagic = nil
	c.mu.Unlock()

	if oldMagic != nil {
		oldMagic()
	}
	if oldUnsub != nil {
		oldUnsub()
	}
	if oldMgr != nil {
		oldMgr.Close()
	}

	adapter := vlanScreenAdapter{mgr: vlanMgr}
	whisperTr := screenshare.NewWhisperScreenTransport(adapter)
	var transport screenshare.ScreenTransport = whisperTr
	if directDT != nil {
		transport = screenshare.NewHybridScreenTransport(whisperTr, vlanDirectAdapter{dt: directDT})
	}
	host := &clientScreenHost{c: c, vlanHost: clientVLANHost{c: c}}
	sm := screenshare.NewManager(screenshare.Config{
		Host:           host,
		Crypto:         adapter,
		Transport:      transport,
		DefaultPreset:  cfg.DefaultPreset,
		DefaultDecMode: screenshare.ParseDecodeMode(cfg.DecodeMode),
		HideCursor:     cfg.HideCursor,
		OnStateChanged: func(snap screenshare.StatusSnapshot) {
			if cfg.OnState != nil {
				cfg.OnState(toClientScreenStatus(snap))
			}
		},
		OnFrame: func(ev screenshare.YUVFrameEvent) {
			if cfg.OnFrame != nil {
				cfg.OnFrame(ScreenYUVFrame{
					OwnerClientID: ev.OwnerClientID,
					StreamID:      ev.StreamID,
					Width:         ev.Width,
					Height:        ev.Height,
					YStride:       ev.YStride,
					UVStride:      ev.UVStride,
					Y:             ev.Y,
					UV:            ev.UV,
				})
			}
		},
		OnLog: func(format string, args ...any) {
			c.recordVLANLog(format, args...)
		},
	})
	var unsubMagic func()
	if directDT != nil {
		dtToucher, _ := directDT.(directPeerToucher)
		unsubMagic = directDT.RegisterMagicHandler(screenshare.WVS1Magic, func(from protocol.ClientId, frame []byte, receivedAt time.Time) {
			if sm.ConsumeDirectWVS1Frame(from, frame, receivedAt) && dtToucher != nil {
				dtToucher.TouchPeer(from, receivedAt)
			}
		})
	}
	unsub := vlanMgr.AddGroupCryptoListener(vlan.GroupCryptoHooks{
		OnPeerReady: func(peerID protocol.ClientId, _ protocol.Uid) {
			sm.OnPeerReady(peerID)
		},
		OnPeerLeft:     sm.OnPeerLeft,
		OnRekey:        sm.OnRekey,
		OnSessionReset: sm.OnSessionReset,
	})

	c.mu.Lock()
	c.screen.mgr = sm
	c.screen.vlanMgr = vlanMgr
	c.screen.directDT = directDT
	c.screen.unsubVLAN = unsub
	c.screen.unsubMagic = unsubMagic
	c.mu.Unlock()
	return sm, nil
}

func (c *Client) isScreenWhisper(s2cPayload []byte) bool {
	mgr := c.getScreenShareManager()
	return mgr != nil && mgr.IsWhitelistedWhisper(s2cPayload)
}

func (c *Client) tryConsumeScreenWhisper(s2cPayload []byte, receivedAt time.Time) bool {
	mgr := c.getScreenShareManager()
	return mgr != nil && mgr.TryConsumeWhisper(s2cPayload, receivedAt)
}

func (c *Client) handleScreenPluginCommand(m *protocol.PluginCommand, at time.Time) {
	if m == nil || m.Name != screenshare.PluginName {
		return
	}
	sm, err := c.ensureScreenShareManager()
	if err != nil {
		return
	}
	c.wg.Add(1)
	stopCh := c.stopCh
	name, data, invID, invUID := m.Name, m.Data, m.InvokerId, m.InvokerUid
	go func() {
		defer c.wg.Done()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		done := make(chan struct{})
		go func() {
			select {
			case <-stopCh:
				cancel()
			case <-done:
			}
		}()
		_ = at
		sm.HandlePluginCommand(ctx, name, data, invID, invUID)
		close(done)
	}()
}

// ListScreenSources enumerates selectable monitors and windows.
func (c *Client) ListScreenSources(ctx context.Context) ([]ScreenCaptureSource, error) {
	raw, err := screenshare.ListCaptureSources(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]ScreenCaptureSource, len(raw))
	for i, s := range raw {
		out[i] = ScreenCaptureSource(s)
	}
	return out, nil
}

// StartScreenShare starts sharing a display or window in the active _vlan channel.
func (c *Client) StartScreenShare(ctx context.Context, sourceID uint64, isWindow bool, preset string, hideCursor bool) error {
	sm, err := c.ensureScreenShareManager()
	if err != nil {
		return err
	}
	return sm.StartShare(ctx, sourceID, isWindow, preset, hideCursor)
}

// StopScreenShare stops the active screen share.
func (c *Client) StopScreenShare(ctx context.Context) error {
	sm := c.getScreenShareManager()
	if sm == nil {
		return nil
	}
	return sm.StopShare(ctx, screenshare.StopReasonUser)
}

// SetScreenPreset hot-switches the sharing quality preset ("low"/"medium"/"high").
func (c *Client) SetScreenPreset(ctx context.Context, preset string) error {
	sm := c.getScreenShareManager()
	if sm == nil {
		c.mu.Lock()
		c.screen.cfg.DefaultPreset = screenshare.NormalizePreset(preset)
		c.mu.Unlock()
		return nil
	}
	return sm.SetPreset(ctx, preset)
}

// StartScreenWatch subscribes to ownerID's screen share.
func (c *Client) StartScreenWatch(ctx context.Context, ownerID protocol.ClientId) error {
	sm, err := c.ensureScreenShareManager()
	if err != nil {
		return err
	}
	return sm.StartWatch(ctx, ownerID)
}

// StopScreenWatch unsubscribes from the active screen share.
func (c *Client) StopScreenWatch(ctx context.Context) error {
	sm := c.getScreenShareManager()
	if sm == nil {
		return nil
	}
	return sm.StopWatch(ctx)
}

// SetScreenDecodeMode switches watching decode mode ("auto"/"hw"/"sw").
func (c *Client) SetScreenDecodeMode(mode string) error {
	c.mu.Lock()
	c.screen.cfg.DecodeMode = screenshare.ParseDecodeMode(mode).String()
	sm := c.screen.mgr
	c.mu.Unlock()
	if sm == nil {
		return nil
	}
	return sm.SetDecodeMode(screenshare.ParseDecodeMode(mode))
}

// ScreenShareStatus returns the current FEAT-030 screen-share status snapshot.
func (c *Client) ScreenShareStatus() ScreenShareStatus {
	sm := c.getScreenShareManager()
	if sm == nil {
		c.mu.Lock()
		cfg := c.screen.cfg
		c.mu.Unlock()
		return ScreenShareStatus{
			Available:   c.isVLANEnabled(),
			SharePreset: screenshare.NormalizePreset(cfg.DefaultPreset),
			DecodeMode:  screenshare.ParseDecodeMode(cfg.DecodeMode).String(),
		}
	}
	return toClientScreenStatus(sm.Status())
}
