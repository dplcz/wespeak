package client

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"

	"ts3client/book"
	"ts3client/internal/command"
	"ts3client/internal/crypto"
	"ts3client/protocol"
	"ts3client/transport"
	"ts3client/voice"
)

var (
	// ErrNotConnected is returned when an operation requires an active server session.
	ErrNotConnected = errors.New("ts3client: not connected")
	// ErrAlreadyConnected is returned when Connect is called on a connected or connecting client.
	ErrAlreadyConnected = errors.New("ts3client: already connected or connecting")
	// ErrClientClosed is returned when operating on a permanently closed Client.
	ErrClientClosed = errors.New("ts3client: client closed")
	// ErrChannelNotFound is returned when JoinChannelByName cannot resolve the requested channel name.
	ErrChannelNotFound = errors.New("ts3client: channel not found")
	// ErrVLANUnsupported is returned when experimental VLAN APIs are called on mobile platforms (Android/iOS).
	ErrVLANUnsupported = errors.New("ts3client: VLAN is not supported on mobile platforms")
)

// HostMessageQuitError is returned when a server enforces virtualserver_hostmessage_mode=modalquit,
// causing the client to disconnect without starting voice capture/playback or entering auto-reconnect.
type HostMessageQuitError struct {
	ServerName  string
	HostMessage string
}

func (e *HostMessageQuitError) Error() string {
	if e == nil {
		return "<nil>"
	}
	if e.HostMessage != "" {
		return fmt.Sprintf("ts3client: server requested disconnect (modalquit): %s", e.HostMessage)
	}
	return "ts3client: server requested disconnect (modalquit)"
}

type notifyKey struct {
	kind string
	id   uint64
}

// Client is the high-level TeamSpeak 3 SDK managing connection lifecycle, Book state
// synchronization, typed events, channel/chat/profile actions, and auto-reconnection.
type Client struct {
	cfg   Config
	book  *book.Book
	bus   *eventBus
	voice *voice.Engine

	mu               sync.Mutex
	state            ConnectionState
	tr               *transport.Client
	identity         *crypto.Identity
	sessionGen       uint64
	connectLostCh    chan error // non-nil only while connectOnce is waiting for initial Book sync
	migrating        bool
	reconnecting     bool
	voluntaryDisc    bool
	closed           bool
	lastChannelID    protocol.ChannelId
	channelPasswords map[protocol.ChannelId]string
	avatarSeq        uint16
	avatars          map[uint16]*avatarTransfer
	avatarUpload     *avatarTransfer

	// Coalesced hardware status reporter (prevents goroutine pileup & handles 524 flood retry).
	hwReportMu      sync.Mutex
	hwReportPending bool
	hwReportRunning bool
	hwReportIn      bool
	hwReportOut     bool

	// Waiters for on-demand S2C notifications (notifyconnectioninfo, notifyserverconnectioninfo, etc.).
	notifyMu        sync.Mutex
	notifyClosed    bool
	notifyWaiters   map[notifyKey][]chan struct{}
	tokenAddActive  bool
	tokenAddBuf     []string
	tokenListActive bool
	tokenListBuf    []protocol.TokenList
	banListActive   bool
	banListBuf      []protocol.BanList

	// Per-command serialization for multi-row/response S2C collectors.
	tokenAddMu  sync.Mutex
	tokenListMu sync.Mutex
	banListMu   sync.Mutex

	directory         directoryCollector
	ops               opsCollector
	pendingOffline    *offlineRead                                // protected by mu
	rawWhisperHandler func(pkt transport.IncomingVoicePacket) bool // protected by mu
	pluginGate        pluginCmdGate
	vlan              vlanState   // protected by mu; zero-sized stub on mobile
	screen            screenState // protected by mu; zero-sized stub on mobile

	stopCh         chan struct{}
	reconnectNowCh chan struct{}
	wg             sync.WaitGroup
}

// New constructs a new disconnected Client. Callers may Subscribe() before calling Connect(ctx)
// to observe initial channel/client list and ReadyEvent without races.
func New(cfg Config) (*Client, error) {
	if cfg.Address == "" {
		return nil, errors.New("ts3client: Config.Address is required")
	}
	cfg.applyDefaults()
	c := &Client{
		cfg:              cfg,
		book:             book.New(),
		bus:              newEventBus(),
		state:            StateDisconnected,
		identity:         cfg.Identity,
		channelPasswords: make(map[protocol.ChannelId]string),
		notifyWaiters:    make(map[notifyKey][]chan struct{}),
		stopCh:           make(chan struct{}),
		reconnectNowCh:   make(chan struct{}, 1),
	}
	c.voice = c.newVoiceEngine()
	return c, nil
}

// Dial constructs a Client and connects it synchronously until Book sync & ReadyEvent complete.
func Dial(ctx context.Context, cfg Config) (*Client, error) {
	c, err := New(cfg)
	if err != nil {
		return nil, err
	}
	if err := c.Connect(ctx); err != nil {
		_ = c.Close()
		return nil, err
	}
	return c, nil
}

// Subscribe registers a non-blocking buffered channel for all Client events.
// Call the returned unsubscribe function when done to avoid leaking resources.
func (c *Client) Subscribe(bufSize int) (<-chan Event, func()) {
	return c.bus.subscribe(bufSize)
}

// OnEvent registers a callback invoked asynchronously in order for every emitted Event.
// Call the returned cancel function to stop receiving callbacks.
func (c *Client) OnEvent(fn func(Event)) func() {
	if fn == nil {
		return func() {}
	}
	ch, unsub := c.bus.subscribe(128)
	go func() {
		for ev := range ch {
			fn(ev)
		}
	}()
	return unsub
}

// Connect establishes a TS3 connection, syncs initial Book state through channellistfinished,
// optionally subscribes to all channels, and emits ReadyEvent.
func (c *Client) Connect(ctx context.Context) error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return ErrClientClosed
	}
	if c.state != StateDisconnected {
		c.mu.Unlock()
		return ErrAlreadyConnected
	}
	c.voluntaryDisc = false
	c.mu.Unlock()

	return c.connectOnce(ctx, false)
}

func (c *Client) connectOnce(ctx context.Context, isReconnect bool) error {
	var (
		restoreChannelID protocol.ChannelId
		restoreChannelPw string
	)
	c.mu.Lock()
	if c.closed || c.voluntaryDisc {
		c.mu.Unlock()
		return ErrClientClosed
	}
	c.sessionGen++
	gen := c.sessionGen
	id := c.identity
	if isReconnect {
		restoreChannelID = c.lastChannelID
		if restoreChannelID != 0 {
			restoreChannelPw = c.channelPasswords[restoreChannelID]
		}
	}
	c.mu.Unlock()

	if !isReconnect {
		c.setState(StateConnecting, nil)
	}

	// Ensure a fresh Book state before dialing so reconnects never retain stale entities.
	c.book.Reset()

	// Pre-generate identity once so reconnects retain the exact same UID.
	if id == nil {
		var err error
		id, err = crypto.GenerateIdentity(c.cfg.MinSecurityLevel)
		if err != nil {
			if !isReconnect {
				c.setState(StateDisconnected, err)
			}
			return err
		}
		c.mu.Lock()
		c.identity = id
		c.mu.Unlock()
	}

	chanListDone := make(chan struct{}, 1)
	ownEnteredDone := make(chan struct{}, 1)
	connectLostCh := make(chan error, 1)
	var initialListDone atomic.Bool

	c.mu.Lock()
	c.connectLostCh = connectLostCh
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		if c.connectLostCh == connectLostCh {
			c.connectLostCh = nil
		}
		c.mu.Unlock()
	}()

	trCfg := transport.Config{
		Address:            c.cfg.Address,
		Nickname:           c.cfg.Nickname,
		ServerPassword:     c.cfg.ServerPassword,
		DefaultChannel:     c.cfg.DefaultChannel,
		ChannelPassword:    c.cfg.ChannelPassword,
		DefaultToken:       c.cfg.DefaultToken,
		HWID:               c.cfg.HWID,
		Identity:           id,
		MinSecurityLevel:   c.cfg.MinSecurityLevel,
		Version:            c.cfg.Version,
		SharedSecretMode:       c.cfg.SharedSecretMode,
		DisableOutCompress:     c.cfg.DisableOutCompress,
		AllowCustomLicenseRoot: c.cfg.AllowCustomLicenseRoot,
		ConnectTimeout:         c.cfg.ConnectTimeout,
		PingInterval:       c.cfg.PingInterval,
		KeepaliveTimeout:   c.cfg.KeepaliveTimeout,
		Logger:             c.cfg.Logger,
		DebugPackets:       c.cfg.DebugPackets,
		OnCommand: func(cmd *command.Command) {
			c.handleCommand(gen, cmd, &initialListDone, chanListDone, ownEnteredDone)
		},
		OnVoice: func(pkt transport.IncomingVoicePacket) {
			c.handleVoicePacket(gen, pkt)
		},
		IsNonVoiceWhisper: func(s2cPayload []byte) bool {
			return c.isVLANWhisper(s2cPayload) || c.isScreenWhisper(s2cPayload)
		},
		OnDisconnect: func(err error) {
			go c.handleTransportLost(gen, protocol.ReasonLostConnection, "", "", nil, err)
		},
		OnNetworkError: func(err error) {
			c.mu.Lock()
			canMigrate := c.cfg.Reconnect.isEnabled() && c.state == StateConnected && c.tr != nil
			c.mu.Unlock()
			if !canMigrate {
				go c.handleTransportLost(gen, protocol.ReasonLostConnection, "", "", nil, err)
				return
			}
			c.HandleNetworkChange()
		},
	}
	if c.cfg.Voice.Enabled {
		inInit := !c.cfg.Voice.DisableCapture
		outInit := !c.cfg.Voice.DisablePlayback
		trCfg.InitialInputHardware = &inInit
		trCfg.InitialOutputHardware = &outInit
	}

	tr, err := transport.Dial(ctx, trCfg)
	if err != nil {
		if !isReconnect {
			c.setState(StateDisconnected, err)
		}
		return err
	}

	// Populate server public key / UID learned during handshake.
	info := tr.ServerInfo()
	c.book.SetServerPublicKey(info.ServerPublicKey, info.ServerOmega, protocol.Uid(info.ServerUID))

	c.mu.Lock()
	if c.closed || c.voluntaryDisc || c.sessionGen != gen {
		c.mu.Unlock()
		_ = tr.Close()
		return ErrClientClosed
	}
	c.tr = tr
	c.mu.Unlock()

	// Wait for initial channellistfinished and our own ClientEnterView (bounded by ChannelListTimeout).
	waitTimer := time.NewTimer(c.cfg.ChannelListTimeout)
	defer waitTimer.Stop()

	select {
	case <-chanListDone:
	case lostErr := <-connectLostCh:
		_ = tr.Close()
		c.clearTransport(gen, tr)
		if !isReconnect {
			c.setState(StateDisconnected, lostErr)
		}
		return lostErr
	case <-waitTimer.C:
		c.cfg.Logger.Printf("[client] channellistfinished not received within %s; proceeding with synced channels", c.cfg.ChannelListTimeout)
	case <-ctx.Done():
		_ = tr.Close()
		c.clearTransport(gen, tr)
		if !isReconnect {
			c.setState(StateDisconnected, ctx.Err())
		}
		return ctx.Err()
	case <-c.stopCh:
		_ = tr.Close()
		c.clearTransport(gen, tr)
		return ErrClientClosed
	}

	// Auto-subscribe all channels if configured.
	if c.cfg.autoSubscribeAll() {
		subCtx, subCancel := context.WithTimeout(ctx, 5*time.Second)
		if err := tr.SendMessageAndWait(subCtx, &protocol.ChannelSubscribeAll{}); err != nil {
			// Permission errors on channelsubscribeall are non-fatal for low-privilege guests.
			c.cfg.Logger.Printf("[client] channelsubscribeall returned non-fatal error: %v", err)
		}
		subCancel()
	}

	// Ensure own ClientEnterView has arrived so Book.OwnClient() is ready before ReadyEvent.
	if _, ok := c.book.OwnClient(); !ok {
		select {
		case <-ownEnteredDone:
		case lostErr := <-connectLostCh:
			_ = tr.Close()
			c.clearTransport(gen, tr)
			if !isReconnect {
				c.setState(StateDisconnected, lostErr)
			}
			return lostErr
		case <-waitTimer.C:
		case <-ctx.Done():
			_ = tr.Close()
			c.clearTransport(gen, tr)
			if !isReconnect {
				c.setState(StateDisconnected, ctx.Err())
			}
			return ctx.Err()
		case <-c.stopCh:
			_ = tr.Close()
			c.clearTransport(gen, tr)
			return ErrClientClosed
		}
	}

	// Enforce virtualserver_hostmessage_mode=modalquit before restoring channels, entering StateConnected,
	// or starting voice capture/playback so rejected sessions never activate audio hardware or auto-reconnect.
	if srv := c.book.Server(); srv.HostmessageMode == protocol.HostMessageModeModalquit {
		quitErr := &HostMessageQuitError{
			ServerName:  srv.Name,
			HostMessage: srv.Hostmessage,
		}
		c.mu.Lock()
		if c.connectLostCh == connectLostCh {
			c.connectLostCh = nil
		}
		if c.sessionGen == gen {
			c.sessionGen++
		}
		if c.tr == tr {
			c.tr = nil
		}
		c.mu.Unlock()
		_ = tr.DisconnectFast("hostmessage modalquit", 200*time.Millisecond)
		if !isReconnect {
			c.setState(StateDisconnected, quitErr)
		}
		return quitErr
	}

	// On auto-reconnect, restore the channel occupied before disconnection before syncing
	// voice codec/encryption state and publishing ReadyEvent.
	if isReconnect && restoreChannelID != 0 {
		if me, ok := c.book.OwnClient(); ok && me.Channel != restoreChannelID {
			if ch, exists := c.book.Channel(restoreChannelID); exists {
				pw := restoreChannelPw
				if pw == "" && ch.HasPassword != nil && *ch.HasPassword {
					pw = c.cfg.ChannelPassword
				}
				moveMsg := &protocol.ClientMove{
					ClientId:  me.Id,
					ChannelId: restoreChannelID,
				}
				if pw != "" {
					hashed := crypto.HashPassword(pw)
					moveMsg.ChannelPassword = &hashed
				}
				moveCtx, moveCancel := context.WithTimeout(ctx, 5*time.Second)
				if err := tr.SendMessageAndWait(moveCtx, moveMsg); err != nil {
					c.cfg.Logger.Printf("[client] reconnect failed to restore channel %d (%q); staying in current channel: %v",
						restoreChannelID, ch.Name, err)
				}
				moveCancel()
			} else {
				c.cfg.Logger.Printf("[client] reconnect previous channel %d no longer exists; staying in current channel", restoreChannelID)
			}
		}
	}

	// Record the active channel once connected (after any reconnect channel restoration).
	if me, ok := c.book.OwnClient(); ok && me.Channel != 0 {
		c.mu.Lock()
		c.lastChannelID = me.Channel
		c.mu.Unlock()
	}

	// Clear connectLostCh before transitioning to StateConnected so future disconnects enter normal handling.
	c.mu.Lock()
	if c.connectLostCh == connectLostCh {
		c.connectLostCh = nil
	}
	c.mu.Unlock()

	c.setState(StateConnected, nil)

	// Attach transport & channel codec/encryption state to voice engine and start runtime loops.
	if c.voice != nil {
		c.voice.AttachSession(tr, c.book.OwnClientID())
		c.syncVoiceChannelState(isReconnect)
		if err := c.voice.Start(); err != nil {
			c.cfg.Logger.Printf("[client] voice.Start non-fatal error: %v", err)
		}
		if isReconnect {
			c.syncPostReconnectVoiceState(ctx)
		}
	}

	if c.cfg.VLAN.Enabled {
		if err := c.EnableVLAN(ctx); err != nil {
			c.cfg.Logger.Printf("[vlan] auto-enable non-fatal error: %v", err)
		}
	}

	c.bus.publish(ReadyEvent{
		BaseEvent:   nowBase(),
		OwnClientID: c.book.OwnClientID(),
		Server:      c.book.Server(),
		Reconnected: isReconnect,
	})
	return nil
}

// Disconnect gracefully sends clientdisconnect, stops any active reconnect loop,
// emits DisconnectedEvent(Voluntary=true), and closes the Client permanently.
func (c *Client) Disconnect(reasonMsg string) error {
	return c.disconnect(reasonMsg, false)
}

// QuickDisconnect detaches voice TX immediately, sends clientdisconnect with a
// short ACK timeout before waiting for audio hardware teardown, and closes the
// Client permanently. Intended for urgent OS task-removal shutdown paths.
func (c *Client) QuickDisconnect(reasonMsg string) error {
	return c.disconnect(reasonMsg, true)
}

func (c *Client) disconnect(reasonMsg string, fast bool) error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.voluntaryDisc = true
	c.closed = true
	tr := c.tr
	c.tr = nil
	oldState := c.state
	c.state = StateDisconnected
	close(c.stopCh)
	c.mu.Unlock()

	c.failAllNotifyWaiters()
	c.failPendingOps()
	c.notifyVLANDisconnected()

	var err error
	if fast {
		// Detach TX immediately without blocking on audio hardware shutdown so
		// clientdisconnect leaves the device before the OS reaps the process.
		if c.voice != nil {
			c.voice.DetachSession(false)
		}
		if tr != nil {
			err = tr.DisconnectFast(reasonMsg, 200*time.Millisecond)
		}
		if c.voice != nil {
			_ = c.voice.Close()
		}
	} else {
		// Flush any active speech EOS and stop audio hardware before sending clientdisconnect.
		if c.voice != nil {
			c.voice.DetachSession(true)
			_ = c.voice.Close()
		}
		if tr != nil {
			err = tr.Disconnect(reasonMsg)
		}
	}
	c.wg.Wait()

	if oldState != StateDisconnected {
		c.bus.publish(StateChangedEvent{
			BaseEvent: nowBase(),
			OldState:  oldState,
			NewState:  StateDisconnected,
		})
	}
	c.bus.publish(DisconnectedEvent{
		BaseEvent:     nowBase(),
		Reason:        protocol.ReasonClientdisconnect,
		ReasonMessage: reasonMsg,
		Voluntary:     true,
		WillReconnect: false,
	})
	c.bus.close()
	return err
}

// Close immediately shuts down the transport, stops reconnection, and closes the event bus.
func (c *Client) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.voluntaryDisc = true
	c.closed = true
	tr := c.tr
	c.tr = nil
	oldState := c.state
	c.state = StateDisconnected
	close(c.stopCh)
	c.mu.Unlock()

	c.failAllNotifyWaiters()
	c.failPendingOps()
	c.notifyVLANDisconnected()

	if c.voice != nil {
		c.voice.DetachSession(false)
		_ = c.voice.Close()
	}

	var err error
	if tr != nil {
		err = tr.Close()
	}
	c.wg.Wait()

	if oldState != StateDisconnected {
		c.bus.publish(StateChangedEvent{
			BaseEvent: nowBase(),
			OldState:  oldState,
			NewState:  StateDisconnected,
		})
	}
	c.bus.close()
	return err
}

func (c *Client) setState(next ConnectionState, err error) {
	c.mu.Lock()
	old := c.state
	if old == next {
		c.mu.Unlock()
		return
	}
	c.state = next
	c.mu.Unlock()

	c.bus.publish(StateChangedEvent{
		BaseEvent: nowBase(),
		OldState:  old,
		NewState:  next,
		Err:       err,
	})
}

func (c *Client) clearTransport(gen uint64, tr *transport.Client) {
	c.mu.Lock()
	if c.sessionGen == gen && c.tr == tr {
		c.tr = nil
	}
	c.mu.Unlock()
}

func (c *Client) activeTransport() (*transport.Client, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil, ErrClientClosed
	}
	if c.tr == nil {
		return nil, ErrNotConnected
	}
	return c.tr, nil
}

// ActiveEndpoints returns the connected UDP transport's local and remote IPs.
// Returns ok=false when closed, disconnected, or currently reconnecting.
func (c *Client) ActiveEndpoints() (local, remote netip.Addr, ok bool) {
	c.mu.Lock()
	if c.closed || c.state != StateConnected || c.tr == nil {
		c.mu.Unlock()
		return netip.Addr{}, netip.Addr{}, false
	}
	tr := c.tr
	c.mu.Unlock()
	local = tr.LocalIP()
	remote = tr.RemoteIP()
	if !remote.IsValid() {
		return netip.Addr{}, netip.Addr{}, false
	}
	return local, remote, true
}

func (c *Client) handleCommand(gen uint64, cmd *command.Command, initialListDone *atomic.Bool, chanListDone, ownEnteredDone chan struct{}) {
	// Ignore commands arriving from a superseded session generation.
	c.mu.Lock()
	stale := c.sessionGen != gen || c.closed
	c.mu.Unlock()
	if stale {
		return
	}

	if c.collectDirectory(gen, cmd) {
		return
	}

	msgs, known, err := protocol.DecodeS2C(cmd)
	if err != nil {
		c.cfg.Logger.Printf("[client] DecodeS2C(%q) tolerant skip: %v", cmd.Name, err)
		return
	}
	if !known || len(msgs) == 0 {
		return
	}

	// Capture response-only S2C payloads before touching Book state.
	switch msgs[0].(type) {
	case *protocol.FileDownload, *protocol.FileUpload, *protocol.FiletransferStatus, *protocol.FileInfo:
		c.handleAvatar(gen, msgs)
		return
	case *protocol.OfflineMessageList, *protocol.OfflineMessage:
		c.collectOffline(gen, msgs)
		return
	case *protocol.ComplainList, *protocol.ServerTempPasswordList, *protocol.ServerLog:
		c.collectOps(gen, msgs)
		return
	case *protocol.TokenAdd:
		c.notifyMu.Lock()
		if c.tokenAddActive {
			for _, msg := range msgs {
				if m, ok := msg.(*protocol.TokenAdd); ok && m.Token != "" {
					c.tokenAddBuf = append(c.tokenAddBuf, m.Token)
				}
			}
		}
		c.notifyMu.Unlock()
		return
	case *protocol.TokenList:
		c.notifyMu.Lock()
		if c.tokenListActive {
			for _, msg := range msgs {
				if m, ok := msg.(*protocol.TokenList); ok {
					c.tokenListBuf = append(c.tokenListBuf, *m)
				}
			}
		}
		c.notifyMu.Unlock()
		return
	case *protocol.BanList:
		c.notifyMu.Lock()
		if c.banListActive {
			for _, msg := range msgs {
				if m, ok := msg.(*protocol.BanList); ok {
					c.banListBuf = append(c.banListBuf, *m)
				}
			}
		}
		c.notifyMu.Unlock()
		return
	}

	results := c.book.ApplyBatch(msgs)

	// Emit batch-level group refresh events once per group list command.
	switch msgs[0].(type) {
	case *protocol.ServerGroupList:
		c.bus.publish(ServerGroupsUpdatedEvent{
			BaseEvent: nowBase(),
			Groups:    c.book.ServerGroups(),
		})
		return
	case *protocol.ChannelGroupList:
		c.bus.publish(ChannelGroupsUpdatedEvent{
			BaseEvent: nowBase(),
			Groups:    c.book.ChannelGroups(),
		})
		return
	}

	ownID := c.book.OwnClientID()

	for i, msg := range msgs {
		var res book.ApplyResult
		if i < len(results) {
			res = results[i]
		}
		switch m := msg.(type) {
		case *protocol.ChannelListFinished:
			initialListDone.Store(true)
			select {
			case chanListDone <- struct{}{}:
			default:
			}

		case *protocol.ChannelList:
			if ch, ok := c.book.Channel(m.ChannelId); ok {
				c.bus.publish(ChannelAddedEvent{
					BaseEvent:       nowBase(),
					Channel:         ch,
					FromInitialList: !initialListDone.Load(),
				})
			}

		case *protocol.ChannelCreated:
			if ch, ok := c.book.Channel(m.ChannelId); ok {
				invID := m.InvokerId
				invName := m.InvokerName
				c.bus.publish(ChannelAddedEvent{
					BaseEvent:       nowBase(),
					Channel:         ch,
					FromInitialList: false,
					InvokerID:       &invID,
					InvokerName:     &invName,
				})
			}

		case *protocol.ChannelEdited:
			if ch, ok := c.book.Channel(m.ChannelId); ok {
				if me, okMe := c.book.OwnClient(); okMe && me.Channel == ch.Id {
					c.syncVoiceChannelState(false)
				}
				if m.Description != nil {
					c.signalNotify(notifyKey{kind: "channel_desc", id: uint64(m.ChannelId)})
				}
				c.bus.publish(ChannelUpdatedEvent{
					BaseEvent:          nowBase(),
					Channel:            ch,
					Reason:             m.Reason,
					InvokerID:          m.InvokerId,
					InvokerName:        m.InvokerName,
					DescriptionChanged: m.Description != nil,
				})
			}

		case *protocol.ChannelEditedLow:
			if ch, ok := c.book.Channel(m.ChannelId); ok {
				c.signalNotify(notifyKey{kind: "channel_desc", id: uint64(m.ChannelId)})
				c.bus.publish(ChannelUpdatedEvent{
					BaseEvent:          nowBase(),
					Channel:            ch,
					Reason:             m.Reason,
					DescriptionChanged: m.Description != nil,
				})
			}

		case *protocol.ChannelDescriptionChanged:
			if ch, ok := c.book.Channel(m.ChannelId); ok {
				c.bus.publish(ChannelUpdatedEvent{
					BaseEvent:          nowBase(),
					Channel:            ch,
					DescriptionChanged: true,
				})
			}

		case *protocol.ChannelMoved:
			if ch, ok := c.book.Channel(m.ChannelId); ok {
				c.bus.publish(ChannelMovedEvent{
					BaseEvent:   nowBase(),
					Channel:     ch,
					OldParent:   res.OldChannelID,
					NewParent:   ch.Parent,
					OldOrder:    res.OldOrder,
					NewOrder:    ch.Order,
					InvokerID:   m.InvokerId,
					InvokerName: m.InvokerName,
				})
			}

		case *protocol.ChannelDeleted:
			c.bus.publish(ChannelRemovedEvent{
				BaseEvent:   nowBase(),
				ChannelID:   m.ChannelId,
				Channel:     res.RemovedChannel,
				InvokerID:   m.InvokerId,
				InvokerName: m.InvokerName,
			})

		case *protocol.ChannelSubscribed:
			c.bus.publish(ChannelSubscriptionChangedEvent{
				BaseEvent:  nowBase(),
				ChannelID:  m.ChannelId,
				Subscribed: true,
			})

		case *protocol.ChannelUnsubscribed:
			c.bus.publish(ChannelSubscriptionChangedEvent{
				BaseEvent:  nowBase(),
				ChannelID:  m.ChannelId,
				Subscribed: false,
			})

		case *protocol.ClientEnterView:
			if m.ClientId == ownID {
				select {
				case ownEnteredDone <- struct{}{}:
				default:
				}
			}
			if cl, ok := c.book.Client(m.ClientId); ok {
				c.bus.publish(ClientEnteredEvent{
					BaseEvent:   nowBase(),
					Client:      cl,
					Reason:      m.Reason,
					InvokerID:   m.InvokerId,
					InvokerName: m.InvokerName,
				})
			}

		case *protocol.ClientLeftView:
			var reason protocol.Reason
			if m.Reason != nil {
				reason = *m.Reason
			}
			var reasonMsg string
			if m.ReasonMessage != nil {
				reasonMsg = *m.ReasonMessage
			}
			var banDur *time.Duration
			if m.BanTime != nil {
				d := (*m.BanTime).Duration()
				banDur = &d
			}
			if c.voice != nil {
				c.voice.OnClientLeft(m.ClientId)
			}
			c.notifyVLANPeerLeft(m.ClientId)
			c.bus.publish(ClientLeftEvent{
				BaseEvent:     nowBase(),
				ClientID:      m.ClientId,
				Client:        res.RemovedClient,
				Reason:        reason,
				ReasonMessage: reasonMsg,
				InvokerID:     m.InvokerId,
				InvokerName:   m.InvokerName,
				BanTime:       banDur,
			})

			// If the server removed our own client (kick, ban, shutdown, timeout), terminate session immediately.
			if ownID != 0 && m.ClientId == ownID {
				var invName string
				if m.InvokerName != nil {
					invName = *m.InvokerName
				}
				errReason := fmt.Errorf("ts3client: disconnected by server (reason=%s msg=%q)", reason, reasonMsg)
				go c.handleTransportLost(gen, reason, reasonMsg, invName, banDur, errReason)
			}

		case *protocol.ClientMoved:
			if cl, ok := c.book.Client(m.ClientId); ok {
				if m.ClientId == ownID {
					c.mu.Lock()
					if c.state == StateConnected && cl.Channel != 0 {
						c.lastChannelID = cl.Channel
					}
					c.mu.Unlock()
					c.syncVoiceChannelState(true)
					c.notifyVLANChannelChanged(cl.Channel)
				} else if me, okMe := c.book.OwnClient(); okMe && res.OldChannelID == me.Channel && cl.Channel != me.Channel {
					c.notifyVLANPeerLeft(m.ClientId)
				}
				var reasonMsg string
				if m.ReasonMessage != nil {
					reasonMsg = *m.ReasonMessage
				}
				c.bus.publish(ClientMovedEvent{
					BaseEvent:     nowBase(),
					Client:        cl,
					FromChannel:   res.OldChannelID,
					ToChannel:     cl.Channel,
					Reason:        m.Reason,
					ReasonMessage: reasonMsg,
					InvokerID:     m.InvokerId,
					InvokerName:   m.InvokerName,
				})
			}

		case *protocol.ClientUpdated:
			c.signalNotify(notifyKey{kind: "client_vars", id: uint64(m.ClientId)})
			if cl, ok := c.book.Client(m.ClientId); ok {
				c.bus.publish(ClientUpdatedEvent{
					BaseEvent:   nowBase(),
					Client:      cl,
					InvokerID:   m.InvokerId,
					InvokerName: m.InvokerName,
				})
			}

		case *protocol.ClientConnectionInfo:
			c.signalNotify(notifyKey{kind: "client_conn", id: uint64(m.ClientId)})
			if cl, ok := c.book.Client(m.ClientId); ok {
				c.bus.publish(ClientUpdatedEvent{
					BaseEvent: nowBase(),
					Client:    cl,
				})
			}

		case *protocol.ClientChannelGroupChanged:
			if cl, ok := c.book.Client(m.ClientId); ok {
				invID := m.InvokerId
				invName := m.InvokerName
				c.bus.publish(ClientUpdatedEvent{
					BaseEvent:   nowBase(),
					Client:      cl,
					InvokerID:   &invID,
					InvokerName: &invName,
				})
			}

		case *protocol.ClientServerGroupAdded:
			if cl, ok := c.book.Client(m.ClientId); ok {
				invID := m.InvokerId
				invName := m.InvokerName
				c.bus.publish(ClientUpdatedEvent{
					BaseEvent:   nowBase(),
					Client:      cl,
					InvokerID:   &invID,
					InvokerName: &invName,
				})
			}

		case *protocol.ClientServerGroupRemoved:
			if cl, ok := c.book.Client(m.ClientId); ok {
				invID := m.InvokerId
				invName := m.InvokerName
				c.bus.publish(ClientUpdatedEvent{
					BaseEvent:   nowBase(),
					Client:      cl,
					InvokerID:   &invID,
					InvokerName: &invName,
				})
			}

		case *protocol.ClientPermissionHints:
			if cl, ok := c.book.Client(m.ClientId); ok {
				c.bus.publish(ClientUpdatedEvent{
					BaseEvent: nowBase(),
					Client:    cl,
				})
			}

		case *protocol.ServerEdited:
			if m.CodecEncryptionMode != nil {
				c.syncVoiceChannelState(false)
			}
			invID := m.InvokerId
			invName := m.InvokerName
			c.bus.publish(ServerUpdatedEvent{
				BaseEvent:   nowBase(),
				Server:      c.book.Server(),
				Edited:      true,
				InvokerID:   &invID,
				InvokerName: &invName,
			})

		case *protocol.ServerUpdated:
			c.signalNotify(notifyKey{kind: "server_vars", id: 0})
			c.bus.publish(ServerUpdatedEvent{
				BaseEvent: nowBase(),
				Server:    c.book.Server(),
				Edited:    false,
			})

		case *protocol.ServerConnectionInfo:
			c.signalNotify(notifyKey{kind: "server_conn", id: 0})
			c.bus.publish(ServerUpdatedEvent{
				BaseEvent: nowBase(),
				Server:    c.book.Server(),
				Edited:    false,
			})

		case *protocol.TextMessage:
			c.bus.publish(TextMessageEvent{
				BaseEvent:      nowBase(),
				TargetMode:     m.Target,
				TargetClientID: m.TargetClientId,
				Message:        m.Message,
				InvokerID:      m.InvokerId,
				InvokerName:    m.InvokerName,
				InvokerUID:     m.InvokerUid,
			})

		case *protocol.ClientPoke:
			c.bus.publish(PokeEvent{
				BaseEvent:   nowBase(),
				InvokerID:   m.InvokerId,
				InvokerName: m.InvokerName,
				InvokerUID:  m.InvokerUid,
				Message:     m.Message,
			})

		case *protocol.ClientChatComposing:
			c.bus.publish(ChatComposingEvent{
				BaseEvent: nowBase(),
				ClientID:  m.ClientId,
				ClientUID: m.ClientUid,
			})

		case *protocol.ClientChatClosed:
			c.bus.publish(ChatClosedEvent{
				BaseEvent: nowBase(),
				ClientID:  m.ClientId,
				ClientUID: m.ClientUid,
			})

		case *protocol.PluginCommand:
			c.handleVLANPluginCommand(m, time.Now())
			c.handleScreenPluginCommand(m, time.Now())
			c.bus.publish(PluginCommandEvent{
				BaseEvent:   nowBase(),
				Name:        m.Name,
				Data:        m.Data,
				InvokerID:   m.InvokerId,
				InvokerName: m.InvokerName,
				InvokerUID:  m.InvokerUid,
			})
		}
	}
}
