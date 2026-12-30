package service

import (
	"fmt"
	"io"
	"log"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"

	"ts3client/client"
	"ts3client/storage"
	"ts3client/voice/audio"
	"ts3client/voice/btaudio"
)

const (
	// DefaultAudioLevelInterval is 50ms (20Hz), matching the 15~20Hz UI meter cadence.
	DefaultAudioLevelInterval = 50 * time.Millisecond
	// DefaultServerStatsTTL rate-limits on-demand getconnectioninfo / serverrequestconnectioninfo calls
	// to protect guest identities from triggering TS3 524 ErrClientIsFlooding.
	DefaultServerStatsTTL = 3 * time.Second
	// DefaultMiningEventInterval throttles Hashcash mining progress events to ~5Hz.
	DefaultMiningEventInterval = 200 * time.Millisecond
)

// AppOptions configures a headless service.App coordinator.
type AppOptions struct {
	// ConfigDir overrides the storage directory (empty uses storage.ResolveConfigDir defaults).
	ConfigDir string
	// Protector optionally overrides the storage.SecretProtector.
	Protector storage.SecretProtector
	// DeviceManager optionally injects a custom/mock audio.DeviceManager (useful for offline tests).
	DeviceManager audio.DeviceManager
	// LoadSound resolves an immutable cue name to WAV bytes on a PCM cache miss.
	LoadSound func(name string) ([]byte, error)
	// BluetoothAudioBackend optionally injects a custom/mock btaudio.Backend (useful for offline tests).
	BluetoothAudioBackend btaudio.Backend
	// AudioLevelInterval throttles emitted AudioLevelEvent cadence (default 50ms = 20Hz).
	AudioLevelInterval time.Duration
	// ServerStatsTTL bounds how often GetStats refreshes server-side ConnectionInfo (default 3s).
	// Set < 0 to disable TTL throttling (useful in unit tests).
	ServerStatsTTL time.Duration
	// Logger receives internal transport/voice/service diagnostics when debug logging is enabled.
	Logger *log.Logger
	// DebugWriter receives debug log output when ConnectReq.DebugPackets is true (default io.Discard).
	DebugWriter io.Writer
	// DisableCapture / DisablePlayback / DisableNoiseSuppression / DisableSpeechDSP are optional
	// global overrides primarily useful in headless automation and live verification tests.
	DisableCapture          bool
	DisablePlayback         bool
	DisableNoiseSuppression bool
	DisableSpeechDSP        bool
	// AllowCustomLicenseRoot permits non-official initivexpand2 root keys (for local ts3mock tests only).
	// Intentionally kept out of ConnectReq so UI/JSON callers cannot bypass official root pinning.
	AllowCustomLicenseRoot bool
}

// App is the top-level UI-agnostic coordinator owning local storage, the active TS3 session,
// the unified typed event bus, and the bindable service facades ready for egoist/mygo.
//
// IMPORTANT: Event subscription and lifecycle methods live exclusively on *App so each
// service struct exposes ONLY JSON-serializable Method(ctx, ReqDTO) (RespDTO, error) methods.
type App struct {
	Connection     *ConnectionService
	Channel        *ChannelService
	Chat           *ChatService
	Voice          *VoiceService
	Identity       *IdentityService
	Bookmark       *BookmarkService
	AudioDevice    *AudioDeviceService
	BluetoothAudio *BluetoothAudioService
	VLAN           *VLANService
	ScreenShare    *ScreenShareService
	Update         *UpdateService

	opts  AppOptions
	store *storage.Store
	bus   *eventBus

	audioLevelInterval time.Duration
	serverStatsTTL     time.Duration

	devMu      sync.Mutex
	devMgr     audio.DeviceManager
	ownsDevMgr bool

	micTestMu sync.Mutex
	micTest   *micTester
	micTestID uint64 // Invalidates pending opens when a test is stopped or replaced.

	soundPlayer *soundPlayer

	sessMu  sync.RWMutex
	session *activeSession
	sessSeq atomic.Uint64
	closed  bool

	wg sync.WaitGroup
}

type sessionMeta struct {
	Address          string
	BookmarkID       string
	BookmarkName     string
	Nickname         string
	ServerPassword   string
	DefaultChannel   string
	ChannelPassword  string
	DefaultToken     string
	AutoSubscribeAll bool
	Identity         SessionIdentityDTO
}

type activeSession struct {
	id       string
	cli      *client.Client
	meta     sessionMeta
	revision atomic.Uint64

	unsubClient func()
	forwardDone chan struct{}

	levelMu        sync.Mutex
	lastLevelEmit  time.Time
	vadMode        storage.VADMode
	vadSensitivity float64

	statsMu          sync.Mutex
	lastClientConnAt map[uint16]time.Time
	lastClientVarsAt map[uint16]time.Time
	lastServerConnAt time.Time
	lastServerVarsAt time.Time
}

func (s *activeSession) setVADCache(mode storage.VADMode, sens float64) {
	if s == nil {
		return
	}
	if mode == "" {
		mode = storage.VADModeAuto
	}
	s.levelMu.Lock()
	s.vadMode = mode
	s.vadSensitivity = sens
	s.levelMu.Unlock()
}

// NewApp constructs a new service.App rooted at opts.ConfigDir (or portable/user default).
func NewApp(opts AppOptions) (*App, error) {
	st, err := storage.Open(storage.Options{
		Dir:       opts.ConfigDir,
		Protector: opts.Protector,
	})
	if err != nil {
		return nil, mapError(err)
	}

	lvlInt := opts.AudioLevelInterval
	if lvlInt <= 0 {
		lvlInt = DefaultAudioLevelInterval
	}
	statsTTL := opts.ServerStatsTTL
	if statsTTL == 0 {
		statsTTL = DefaultServerStatsTTL
	} else if statsTTL < 0 {
		statsTTL = 0
	}

	app := &App{
		opts:               opts,
		store:              st,
		bus:                newEventBus(),
		audioLevelInterval: lvlInt,
		serverStatsTTL:     statsTTL,
		devMgr:             opts.DeviceManager,
	}
	app.Connection = &ConnectionService{app: app}
	app.Channel = &ChannelService{app: app}
	app.Chat = &ChatService{app: app}
	app.Voice = &VoiceService{app: app}
	app.Identity = &IdentityService{app: app}
	app.Bookmark = &BookmarkService{app: app}
	app.AudioDevice = &AudioDeviceService{app: app}
	app.BluetoothAudio = newBluetoothAudioService(app, opts.BluetoothAudioBackend)
	app.VLAN = newVLANService(app)
	app.ScreenShare = newScreenShareService(app)
	app.Update = newUpdateService(app)
	app.soundPlayer = newSoundPlayer(app)
	return app, nil
}

// ConfigDir returns the resolved local persistence directory.
func (a *App) ConfigDir() string {
	return a.store.Dir()
}

// Version returns the build version string injected at compile time (or "dev").
func (a *App) Version() string {
	return BuildVersion
}

// Subscribe registers a non-blocking buffered channel receiving all service events.
// Call the returned unsubscribe function when done.
func (a *App) Subscribe(bufSize int) (<-chan Event, func()) {
	return a.bus.subscribe(bufSize)
}

// OnEvent registers an ordered asynchronous callback for all service events.
// Call the returned cancel function to stop receiving callbacks and release the worker goroutine.
func (a *App) OnEvent(fn func(Event)) func() {
	if fn == nil {
		return func() {}
	}
	ch, unsub := a.bus.subscribe(128)
	done := make(chan struct{})
	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		defer close(done)
		for ev := range ch {
			fn(ev)
		}
	}()
	return func() {
		unsub()
		<-done
	}
}

// Close gracefully disconnects any active session, closes Bluetooth A2DP Sink and owned audio
// resources, shuts down the event bus, and waits for all background goroutines to exit cleanly.
func (a *App) Close() error {
	a.sessMu.Lock()
	if a.closed {
		a.sessMu.Unlock()
		return nil
	}
	a.closed = true
	sess := a.session
	a.session = nil
	a.sessMu.Unlock()

	var firstErr error
	if a.Update != nil {
		a.Update.close()
	}
	if a.BluetoothAudio != nil {
		if err := a.BluetoothAudio.close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if a.VLAN != nil {
		a.VLAN.close()
	}
	if a.ScreenShare != nil {
		a.ScreenShare.close()
	}
	a.stopMicTest()
	if a.soundPlayer != nil {
		a.soundPlayer.Close()
	}

	if sess != nil {
		if err := sess.cli.Disconnect("app shutdown"); err != nil && firstErr == nil {
			firstErr = err
		}
		if sess.unsubClient != nil {
			sess.unsubClient()
		}
		if sess.forwardDone != nil {
			<-sess.forwardDone
		}
	}

	a.bus.close()
	a.wg.Wait()

	a.devMu.Lock()
	mgr := a.devMgr
	owns := a.ownsDevMgr
	a.devMgr = nil
	a.ownsDevMgr = false
	a.devMu.Unlock()
	if owns && mgr != nil {
		if err := mgr.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return mapError(firstErr)
}

// QuickDisconnect urgently sends clientdisconnect for the active session before
// waiting on audio hardware teardown, while keeping App alive in case the OS
// retains the process. Intended for Android task-removal handling.
func (a *App) QuickDisconnect(reason string) error {
	a.sessMu.Lock()
	sess := a.session
	a.session = nil
	a.sessMu.Unlock()

	var firstErr error
	if sess != nil {
		if err := sess.cli.QuickDisconnect(reason); err != nil {
			firstErr = err
		}
	}
	a.stopMicTest()
	if sess != nil {
		if sess.forwardDone != nil {
			<-sess.forwardDone
		}
		if sess.unsubClient != nil {
			sess.unsubClient()
		}
	}
	return mapError(firstErr)
}

// ActiveEndpoints returns the active session's bound local UDP IP and remote server IP.
// Returns ok=false when there is no active connected session.
func (a *App) ActiveEndpoints() (local, remote netip.Addr, ok bool) {
	a.sessMu.RLock()
	sess := a.session
	a.sessMu.RUnlock()
	if sess == nil {
		return netip.Addr{}, netip.Addr{}, false
	}
	return sess.cli.ActiveEndpoints()
}

// HandleNetworkChanged attempts to migrate the active session's UDP socket
// seamlessly across a network switch, falling back to immediate reconnect
// only if the server does not respond to migration probes.
func (a *App) HandleNetworkChanged() {
	a.sessMu.RLock()
	sess := a.session
	a.sessMu.RUnlock()
	if sess == nil {
		return
	}
	sess.cli.HandleNetworkChange()
}

// NotifyNetworkChanged triggers immediate reconnection for the active session
// when the OS reports a primary network switch (e.g. Wi-Fi to cellular).
func (a *App) NotifyNetworkChanged() {
	a.sessMu.Lock()
	sess := a.session
	a.sessMu.Unlock()
	if sess == nil {
		return
	}
	sess.cli.TriggerNetworkReconnect()
}

// SendSyntheticVoiceFrame injects a 20ms float32 PCM frame through the active session's voice
// TX pipeline (non-bound helper for headless automation and live verification tests).
func (a *App) SendSyntheticVoiceFrame(pcm []float32, channels int) error {
	sess, err := a.requireSession("")
	if err != nil {
		return err
	}
	return mapError(sess.cli.SendSyntheticVoiceFrame(pcm, channels))
}

// FlushVoiceTX sends an explicit empty TS3 end-of-stream voice packet if currently transmitting.
func (a *App) FlushVoiceTX() error {
	sess, err := a.requireSession("")
	if err != nil {
		return err
	}
	return mapError(sess.cli.FlushVoiceTX())
}

// --- Internal session & resource helpers ---

func (a *App) nextSessionID() string {
	return fmt.Sprintf("sess_%d", a.sessSeq.Add(1))
}

func (a *App) currentSession(sessionID string) (*activeSession, error) {
	a.sessMu.RLock()
	defer a.sessMu.RUnlock()
	if a.session == nil {
		return nil, nil
	}
	if sessionID != "" && a.session.id != sessionID {
		return nil, newError(ErrCodeSessionMismatch, fmt.Sprintf("session %q does not match active session %q", sessionID, a.session.id), nil)
	}
	return a.session, nil
}

func (a *App) requireSession(sessionID string) (*activeSession, error) {
	sess, err := a.currentSession(sessionID)
	if err != nil {
		return nil, err
	}
	if sess == nil {
		return nil, newError(ErrCodeNotConnected, "no active TS3 session", client.ErrNotConnected)
	}
	return sess, nil
}

func (a *App) ensureDeviceManager() (audio.DeviceManager, error) {
	a.devMu.Lock()
	defer a.devMu.Unlock()
	if a.devMgr != nil {
		return a.devMgr, nil
	}
	mgr, err := audio.NewDeviceManager()
	if err != nil {
		return nil, mapError(err)
	}
	a.devMgr = mgr
	a.ownsDevMgr = true
	return mgr, nil
}

func (a *App) activeOrSharedDeviceManager() audio.DeviceManager {
	a.devMu.Lock()
	defer a.devMu.Unlock()
	return a.devMgr
}

func (a *App) buildChannelTreeSnapshot(sess *activeSession) ChannelTreeSnapshotDTO {
	b := sess.cli.Book()
	srv := b.Server()
	chans := b.Channels()
	cls := b.Clients()
	sgsRaw := b.ServerGroups()
	cgsRaw := b.ChannelGroups()

	sgs := make([]ServerGroupDTO, len(sgsRaw))
	for i, g := range sgsRaw {
		sgs[i] = toServerGroupDTO(g)
	}
	cgs := make([]ChannelGroupDTO, len(cgsRaw))
	for i, g := range cgsRaw {
		cgs[i] = toChannelGroupDTO(g)
	}

	return ChannelTreeSnapshotDTO{
		SessionID:     sess.id,
		Revision:      sess.revision.Load(),
		OwnClientID:   uint16(b.OwnClientID()),
		Server:        toServerSummaryDTO(srv, len(chans), len(cls), sess.cli.PingRTT()),
		Tree:          toChannelTreeNodesDTO(b.ChannelTree()),
		ServerGroups:  sgs,
		ChannelGroups: cgs,
	}
}

func (a *App) startEventForwarder(sess *activeSession, evCh <-chan client.Event) {
	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		defer close(sess.forwardDone)
		for ev := range evCh {
			a.forwardClientEvent(sess, ev)
		}
	}()
}

func (a *App) forwardClientEvent(sess *activeSession, ev client.Event) {
	at := ev.Timestamp()
	if at.IsZero() {
		at = time.Now().UTC()
	}
	b := sess.cli.Book()

	switch e := ev.(type) {
	case client.StateChangedEvent:
		a.bus.publish(Event{
			Name:      EventConnectionStateChanged,
			SessionID: sess.id,
			At:        at,
			Payload: ConnectionStateChangedEvent{
				SessionID: sess.id,
				OldState:  connectionStateString(e.OldState),
				NewState:  connectionStateString(e.NewState),
				Error:     errString(e.Err),
			},
		})

	case client.ReadyEvent:
		rev := sess.revision.Add(1)
		srvDTO := toServerSummaryDTO(e.Server, len(b.Channels()), len(b.Clients()), sess.cli.PingRTT())
		a.bus.publish(Event{
			Name:      EventReady,
			SessionID: sess.id,
			Revision:  rev,
			At:        at,
			Payload: ReadyEvent{
				SessionID:    sess.id,
				Address:      sess.meta.Address,
				BookmarkID:   sess.meta.BookmarkID,
				BookmarkName: sess.meta.BookmarkName,
				OwnClientID:  uint16(e.OwnClientID),
				Server:       srvDTO,
				Reconnected:  e.Reconnected,
			},
		})
		// Emit a full ordered channel tree snapshot immediately on ready / reconnect.
		snap := a.buildChannelTreeSnapshot(sess)
		a.bus.publish(Event{
			Name:      EventChannelTreeSnapshot,
			SessionID: sess.id,
			Revision:  rev,
			At:        at,
			Payload:   ChannelTreeSnapshotEvent{Snapshot: snap},
		})
		if a.ScreenShare != nil {
			a.ScreenShare.attachClient(sess)
		}
		if a.VLAN != nil {
			var cid uint64
			if me, ok := b.OwnClient(); ok {
				cid = uint64(me.Channel)
			}
			a.VLAN.onChannelStateChanged(sess.id, cid)
		}

	case client.DisconnectedEvent:
		if a.ScreenShare != nil {
			a.ScreenShare.onDisconnected(sess.id)
		}
		if a.VLAN != nil {
			a.VLAN.onDisconnected(sess.id)
		}
		a.bus.publish(Event{
			Name:      EventDisconnected,
			SessionID: sess.id,
			At:        at,
			Payload: DisconnectedEvent{
				SessionID:       sess.id,
				Reason:          e.Reason.String(),
				ReasonMessage:   e.ReasonMessage,
				InvokerName:     e.InvokerName,
				ServerName:      e.ServerName,
				HostMessageQuit: e.HostMessageQuit,
				BanTimeSec:      cloneDurationSecPtr(e.BanTime),
				Error:           errString(e.Err),
				Voluntary:       e.Voluntary,
				WillReconnect:   e.WillReconnect,
			},
		})

	case client.ReconnectingEvent:
		a.bus.publish(Event{
			Name:      EventReconnecting,
			SessionID: sess.id,
			At:        at,
			Payload: ReconnectingEvent{
				SessionID: sess.id,
				Attempt:   e.Attempt,
				DelayMs:   e.Delay.Milliseconds(),
				Error:     errString(e.Err),
			},
		})

	case client.ServerUpdatedEvent:
		rev := sess.revision.Add(1)
		a.bus.publish(Event{
			Name:      EventServerUpdated,
			SessionID: sess.id,
			Revision:  rev,
			At:        at,
			Payload: ServerUpdatedEvent{
				SessionID:   sess.id,
				Revision:    rev,
				Server:      toServerSummaryDTO(e.Server, len(b.Channels()), len(b.Clients()), sess.cli.PingRTT()),
				Edited:      e.Edited,
				InvokerID:   cloneClientIDPtr(e.InvokerID),
				InvokerName: clonePtr(e.InvokerName),
			},
		})

	case client.ServerGroupsUpdatedEvent:
		rev := sess.revision.Add(1)
		groups := make([]ServerGroupDTO, len(e.Groups))
		for i, g := range e.Groups {
			groups[i] = toServerGroupDTO(g)
		}
		a.bus.publish(Event{
			Name:      EventServerGroupsUpdated,
			SessionID: sess.id,
			Revision:  rev,
			At:        at,
			Payload: ServerGroupsUpdatedEvent{
				SessionID: sess.id,
				Revision:  rev,
				Groups:    groups,
			},
		})

	case client.ChannelGroupsUpdatedEvent:
		rev := sess.revision.Add(1)
		groups := make([]ChannelGroupDTO, len(e.Groups))
		for i, g := range e.Groups {
			groups[i] = toChannelGroupDTO(g)
		}
		a.bus.publish(Event{
			Name:      EventChannelGroupsUpdated,
			SessionID: sess.id,
			Revision:  rev,
			At:        at,
			Payload: ChannelGroupsUpdatedEvent{
				SessionID: sess.id,
				Revision:  rev,
				Groups:    groups,
			},
		})

	case client.ChannelAddedEvent:
		if e.Channel == nil {
			return
		}
		rev := sess.revision.Add(1)
		enc, _ := b.IsChannelVoiceEncrypted(e.Channel.Id)
		a.bus.publish(Event{
			Name:      EventChannelAdded,
			SessionID: sess.id,
			Revision:  rev,
			At:        at,
			Payload: ChannelAddedEvent{
				SessionID:       sess.id,
				Revision:        rev,
				Channel:         toChannelDTO(e.Channel, enc),
				FromInitialList: e.FromInitialList,
				InvokerID:       cloneClientIDPtr(e.InvokerID),
				InvokerName:     clonePtr(e.InvokerName),
			},
		})

	case client.ChannelUpdatedEvent:
		if e.Channel == nil {
			return
		}
		rev := sess.revision.Add(1)
		enc, _ := b.IsChannelVoiceEncrypted(e.Channel.Id)
		a.bus.publish(Event{
			Name:      EventChannelUpdated,
			SessionID: sess.id,
			Revision:  rev,
			At:        at,
			Payload: ChannelUpdatedEvent{
				SessionID:          sess.id,
				Revision:           rev,
				Channel:            toChannelDTO(e.Channel, enc),
				Reason:             e.Reason.String(),
				InvokerID:          cloneClientIDPtr(e.InvokerID),
				InvokerName:        clonePtr(e.InvokerName),
				DescriptionChanged: e.DescriptionChanged,
			},
		})
		if a.VLAN != nil {
			if me, ok := b.OwnClient(); ok && me.Channel == e.Channel.Id {
				a.VLAN.onChannelStateChanged(sess.id, uint64(e.Channel.Id))
			}
		}

	case client.ChannelMovedEvent:
		if e.Channel == nil {
			return
		}
		rev := sess.revision.Add(1)
		enc, _ := b.IsChannelVoiceEncrypted(e.Channel.Id)
		a.bus.publish(Event{
			Name:      EventChannelMoved,
			SessionID: sess.id,
			Revision:  rev,
			At:        at,
			Payload: ChannelMovedEvent{
				SessionID:   sess.id,
				Revision:    rev,
				Channel:     toChannelDTO(e.Channel, enc),
				OldParentID: uint64(e.OldParent),
				NewParentID: uint64(e.NewParent),
				OldOrder:    uint64(e.OldOrder),
				NewOrder:    uint64(e.NewOrder),
				InvokerID:   uint16(e.InvokerID),
				InvokerName: e.InvokerName,
			},
		})

	case client.ChannelRemovedEvent:
		rev := sess.revision.Add(1)
		var chDTO *ChannelDTO
		if e.Channel != nil {
			dto := toChannelDTO(e.Channel, false)
			chDTO = &dto
		}
		a.bus.publish(Event{
			Name:      EventChannelRemoved,
			SessionID: sess.id,
			Revision:  rev,
			At:        at,
			Payload: ChannelRemovedEvent{
				SessionID:   sess.id,
				Revision:    rev,
				ChannelID:   uint64(e.ChannelID),
				Channel:     chDTO,
				InvokerID:   uint16(e.InvokerID),
				InvokerName: e.InvokerName,
			},
		})

	case client.ChannelSubscriptionChangedEvent:
		rev := sess.revision.Add(1)
		a.bus.publish(Event{
			Name:      EventChannelSubscriptionChanged,
			SessionID: sess.id,
			Revision:  rev,
			At:        at,
			Payload: ChannelSubscriptionChangedEvent{
				SessionID:  sess.id,
				Revision:   rev,
				ChannelID:  uint64(e.ChannelID),
				Subscribed: e.Subscribed,
			},
		})

	case client.ClientEnteredEvent:
		if e.Client == nil {
			return
		}
		rev := sess.revision.Add(1)
		a.bus.publish(Event{
			Name:      EventClientEntered,
			SessionID: sess.id,
			Revision:  rev,
			At:        at,
			Payload: ClientEnteredEvent{
				SessionID:   sess.id,
				Revision:    rev,
				Client:      toClientDTO(e.Client),
				ChannelName: channelNameOrID(b, e.Client.Channel),
				Reason:      e.Reason.String(),
				InvokerID:   cloneClientIDPtr(e.InvokerID),
				InvokerName: clonePtr(e.InvokerName),
			},
		})

	case client.ClientLeftEvent:
		rev := sess.revision.Add(1)
		var clDTO *ClientDTO
		if e.Client != nil {
			dto := toClientDTO(e.Client)
			clDTO = &dto
		}
		a.bus.publish(Event{
			Name:      EventClientLeft,
			SessionID: sess.id,
			Revision:  rev,
			At:        at,
			Payload: ClientLeftEvent{
				SessionID:     sess.id,
				Revision:      rev,
				ClientID:      uint16(e.ClientID),
				Client:        clDTO,
				Reason:        e.Reason.String(),
				ReasonMessage: e.ReasonMessage,
				InvokerID:     cloneClientIDPtr(e.InvokerID),
				InvokerName:   clonePtr(e.InvokerName),
				BanTimeSec:    cloneDurationSecPtr(e.BanTime),
			},
		})

	case client.ClientMovedEvent:
		if e.Client == nil {
			return
		}
		rev := sess.revision.Add(1)
		a.bus.publish(Event{
			Name:      EventClientMoved,
			SessionID: sess.id,
			Revision:  rev,
			At:        at,
			Payload: ClientMovedEvent{
				SessionID:       sess.id,
				Revision:        rev,
				Client:          toClientDTO(e.Client),
				FromChannelID:   uint64(e.FromChannel),
				FromChannelName: channelNameOrID(b, e.FromChannel),
				ToChannelID:     uint64(e.ToChannel),
				ToChannelName:   channelNameOrID(b, e.ToChannel),
				Reason:          e.Reason.String(),
				ReasonMessage:   e.ReasonMessage,
				InvokerID:       cloneClientIDPtr(e.InvokerID),
				InvokerName:     clonePtr(e.InvokerName),
			},
		})
		if a.VLAN != nil && e.Client.Id == b.OwnClientID() {
			a.VLAN.onChannelStateChanged(sess.id, uint64(e.ToChannel))
		}

	case client.ClientUpdatedEvent:
		if e.Client == nil {
			return
		}
		rev := sess.revision.Add(1)
		a.bus.publish(Event{
			Name:      EventClientUpdated,
			SessionID: sess.id,
			Revision:  rev,
			At:        at,
			Payload: ClientUpdatedEvent{
				SessionID:   sess.id,
				Revision:    rev,
				Client:      toClientDTO(e.Client),
				InvokerID:   cloneClientIDPtr(e.InvokerID),
				InvokerName: clonePtr(e.InvokerName),
			},
		})

	case client.TextMessageEvent:
		var uid string
		if e.InvokerUID != nil {
			uid = string(*e.InvokerUID)
		}
		a.bus.publish(Event{
			Name:      EventTextMessage,
			SessionID: sess.id,
			At:        at,
			Payload: TextMessageEvent{
				SessionID:      sess.id,
				TargetMode:     textTargetModeString(e.TargetMode),
				TargetClientID: cloneClientIDPtr(e.TargetClientID),
				Message:        e.Message,
				InvokerID:      uint16(e.InvokerID),
				InvokerName:    e.InvokerName,
				InvokerUID:     uid,
			},
		})

	case client.PokeEvent:
		var uid string
		if e.InvokerUID != nil {
			uid = string(*e.InvokerUID)
		}
		a.bus.publish(Event{
			Name:      EventPoke,
			SessionID: sess.id,
			At:        at,
			Payload: PokeEvent{
				SessionID:   sess.id,
				InvokerID:   uint16(e.InvokerID),
				InvokerName: e.InvokerName,
				InvokerUID:  uid,
				Message:     e.Message,
			},
		})

	case client.ChatComposingEvent:
		a.bus.publish(Event{
			Name:      EventChatComposing,
			SessionID: sess.id,
			At:        at,
			Payload: ChatComposingEvent{
				SessionID: sess.id,
				ClientID:  uint16(e.ClientID),
				ClientUID: string(e.ClientUID),
			},
		})

	case client.ChatClosedEvent:
		a.bus.publish(Event{
			Name:      EventChatClosed,
			SessionID: sess.id,
			At:        at,
			Payload: ChatClosedEvent{
				SessionID: sess.id,
				ClientID:  uint16(e.ClientID),
				ClientUID: string(e.ClientUID),
			},
		})

	case client.ClientTalkingChangedEvent:
		name := ""
		if cl, ok := b.Client(e.ClientID); ok {
			name = cl.Name
		}
		activeCount := 0
		for _, cl := range b.Clients() {
			if cl.IsTalking || cl.IsWhispering {
				activeCount++
			}
		}
		a.bus.publish(Event{
			Name:      EventClientTalkingChanged,
			Revision:  sess.revision.Add(1),
			SessionID: sess.id,
			At:        at,
			Payload: ClientTalkingChangedEvent{
				SessionID:   sess.id,
				ClientID:    uint16(e.ClientID),
				ClientName:  name,
				Talking:     e.Talking,
				Whispering:  e.Whispering,
				ActiveCount: activeCount,
			},
		})

	case client.AudioLevelEvent:
		sess.levelMu.Lock()
		if !sess.lastLevelEmit.IsZero() && at.Sub(sess.lastLevelEmit) < a.audioLevelInterval {
			sess.levelMu.Unlock()
			return
		}
		sess.lastLevelEmit = at
		vadMode := sess.vadMode
		vadSens := sess.vadSensitivity
		sess.levelMu.Unlock()

		a.bus.publish(Event{
			Name:      EventAudioLevel,
			SessionID: sess.id,
			At:        at,
			Payload: AudioLevelEvent{
				SessionID: sess.id,
				Level:     toAudioLevelDTO(e.Level, vadMode, vadSens, -65.0),
			},
		})

	case client.VoiceDeviceEvent:
		a.bus.publish(Event{
			Name:      EventVoiceDevice,
			SessionID: sess.id,
			At:        at,
			Payload: VoiceDeviceEvent{
				SessionID: sess.id,
				Kind:      deviceKindString(e.Kind),
				Device:    toAudioDeviceDTO(e.Device),
				Error:     errString(e.Err),
				ErrorCode: CodeOf(mapError(e.Err)),
			},
		})
	}
}
