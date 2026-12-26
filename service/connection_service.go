package service

import (
	"context"
	"io"
	"log"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"ts3client/book"
	"ts3client/client"
	"ts3client/internal/crypto"
	"ts3client/protocol"
	"ts3client/storage"
	"ts3client/voice"
)

// ConnectionService manages TS3 session lifecycle, server overview, connection statistics,
// own online profile/state, and persisted application settings.
// All exported methods strictly follow Method(ctx, ReqDTO) (RespDTO, error) for egoist/mygo binding.
type ConnectionService struct {
	app  *App
	opMu sync.Mutex
}

// Connect resolves bookmark/identity/settings defaults, connects to the TS3 server, syncs the
// initial Book state, starts voice (unless disabled), and emits Ready + ChannelTreeSnapshot events.
func (s *ConnectionService) Connect(ctx context.Context, req ConnectReq) (ConnectResp, error) {
	s.opMu.Lock()
	defer s.opMu.Unlock()

	// Reject if App is closed or an active non-disconnected session already exists.
	s.app.sessMu.Lock()
	if s.app.closed {
		s.app.sessMu.Unlock()
		return ConnectResp{}, newError(ErrCodeNotConnected, "application is closed", client.ErrClientClosed)
	}
	var staleSess *activeSession
	if s.app.session != nil {
		if s.app.session.cli.State() != client.StateDisconnected {
			s.app.sessMu.Unlock()
			return ConnectResp{}, newError(ErrCodeAlreadyConnected, "already connected or connecting", client.ErrAlreadyConnected)
		}
		staleSess = s.app.session
		s.app.session = nil
	}
	s.app.sessMu.Unlock()

	if staleSess != nil {
		_ = staleSess.cli.Close()
		if staleSess.unsubClient != nil {
			staleSess.unsubClient()
		}
		if staleSess.forwardDone != nil {
			<-staleSess.forwardDone
		}
	}

	// Stop any active offline microphone test before opening session voice streams.
	s.app.stopMicTest()

	// Reject conflicting explicit identity sources.
	explicitSources := 0
	if req.Ephemeral {
		explicitSources++
	}
	if strings.TrimSpace(req.IdentityString) != "" {
		explicitSources++
	}
	if strings.TrimSpace(req.IdentityFilePath) != "" {
		explicitSources++
	}
	if strings.TrimSpace(req.IdentityIDOrName) != "" {
		explicitSources++
	}
	if explicitSources > 1 {
		return ConnectResp{}, invalidArg("ephemeral, identityIdOrName, identityString, and identityFilePath are mutually exclusive")
	}

	settings, err := s.app.store.Settings.Load()
	if err != nil {
		return ConnectResp{}, mapError(err)
	}

	minSecLevel := settings.DefaultMinSecurityLevel
	if req.MinSecurityLevel > 0 {
		minSecLevel = req.MinSecurityLevel
	}
	if minSecLevel <= 0 {
		minSecLevel = storage.DefaultMinSecurityLevel
	}

	var (
		bookmark         *storage.Bookmark
		address          string
		nickname         string
		serverPassword   string
		defaultChannel   string
		channelPassword  string
		defaultToken     string
		boundIdentityRef string
		autoSubscribeAll = true
		autoReconnect    = true
		debugPackets     = settings.Logging.DebugPackets
	)

	// 1. Apply saved bookmark defaults when specified.
	if bmRef := strings.TrimSpace(req.BookmarkIDOrName); bmRef != "" {
		bm, err := s.app.store.Bookmarks.Find(bmRef)
		if err != nil {
			return ConnectResp{}, mapError(err)
		}
		bookmark = &bm
		address = bm.Address()
		serverPassword = bm.ServerPassword
		defaultChannel = bm.DefaultChannel
		channelPassword = bm.ChannelPassword
		defaultToken = bm.DefaultToken
		nickname = bm.Nickname
		autoSubscribeAll = bm.AutoSubscribeAll
		boundIdentityRef = bm.IdentityID
	}

	// 2. Apply explicit request overrides.
	if addr := strings.TrimSpace(req.Address); addr != "" {
		address = addr
	}
	if nick := strings.TrimSpace(req.Nickname); nick != "" {
		nickname = nick
	}
	if req.ServerPassword != nil {
		serverPassword = *req.ServerPassword
	}
	if req.DefaultChannel != nil {
		defaultChannel = *req.DefaultChannel
	}
	if req.ChannelPassword != nil {
		channelPassword = *req.ChannelPassword
	}
	if req.DefaultToken != nil {
		defaultToken = *req.DefaultToken
	}
	if req.AutoSubscribeAll != nil {
		autoSubscribeAll = *req.AutoSubscribeAll
	}
	if req.AutoReconnect != nil {
		autoReconnect = *req.AutoReconnect
	}
	if req.DebugPackets != nil {
		debugPackets = *req.DebugPackets
	}
	if idRef := strings.TrimSpace(req.IdentityIDOrName); idRef != "" {
		boundIdentityRef = idRef
	}

	if strings.TrimSpace(address) == "" {
		return ConnectResp{}, invalidArg("server address is required (specify address or bookmarkIdOrName)")
	}

	// 3. Resolve identity: IdentityString > IdentityFilePath > Ephemeral > IdentityID/Bookmark > Default stored.
	var (
		cryptoID *crypto.Identity
		sessIDTO = SessionIdentityDTO{ConfigDir: s.app.store.Dir()}
	)
	switch {
	case strings.TrimSpace(req.IdentityString) != "":
		id, err := crypto.ImportTS3Identity(strings.TrimSpace(req.IdentityString))
		if err != nil {
			return ConnectResp{}, invalidArg("import TS3 identity: %v", err)
		}
		cryptoID = id
		sessIDTO.Source = "inline"

	case strings.TrimSpace(req.IdentityFilePath) != "":
		raw, err := os.ReadFile(strings.TrimSpace(req.IdentityFilePath))
		if err != nil {
			return ConnectResp{}, mapError(err)
		}
		parsed, err := storage.ParseTS3IdentityINI(raw)
		if err != nil {
			return ConnectResp{}, mapError(err)
		}
		id, err := crypto.ImportTS3Identity(parsed.IdentityString)
		if err != nil {
			return ConnectResp{}, invalidArg("decode identity file: %v", err)
		}
		cryptoID = id
		sessIDTO.Source = "ini-file"
		if nickname == "" && parsed.Nickname != "" {
			nickname = parsed.Nickname
		}

	case req.Ephemeral:
		id, err := crypto.GenerateIdentityContext(ctx, minSecLevel)
		if err != nil {
			return ConnectResp{}, mapError(err)
		}
		cryptoID = id
		sessIDTO.Source = "ephemeral"

	case boundIdentityRef != "":
		prof, err := s.app.store.Identities.Find(boundIdentityRef)
		if err != nil {
			return ConnectResp{}, mapError(err)
		}
		id, err := s.app.store.Identities.LoadCryptoIdentity(prof.ID)
		if err != nil {
			return ConnectResp{}, mapError(err)
		}
		profDTO := toIdentityDTO(prof)
		cryptoID = id
		sessIDTO.Source = "stored"
		sessIDTO.Profile = &profDTO
		if nickname == "" && prof.DefaultNickname != "" {
			nickname = prof.DefaultNickname
		}

	default:
		prof, created, err := s.app.store.Identities.EnsureDefault(ctx, minSecLevel)
		if err != nil {
			return ConnectResp{}, mapError(err)
		}
		id, err := s.app.store.Identities.LoadCryptoIdentity(prof.ID)
		if err != nil {
			return ConnectResp{}, mapError(err)
		}
		profDTO := toIdentityDTO(prof)
		cryptoID = id
		sessIDTO.Source = "stored"
		sessIDTO.Profile = &profDTO
		sessIDTO.CreatedDefault = created
		if nickname == "" && prof.DefaultNickname != "" {
			nickname = prof.DefaultNickname
		}
	}

	uid, err := cryptoID.UID()
	if err != nil {
		return ConnectResp{}, mapError(err)
	}
	lvl, err := cryptoID.SecurityLevel()
	if err != nil {
		return ConnectResp{}, mapError(err)
	}
	sessIDTO.UID = uid
	sessIDTO.SecurityLevel = lvl

	if nickname == "" {
		nickname = "GoTS3Client"
	}

	audioCfg := settings.Audio
	if req.InputDevice != nil {
		audioCfg.InputDevice = *req.InputDevice
	}
	if req.OutputDevice != nil {
		audioCfg.OutputDevice = *req.OutputDevice
	}

	timeout := 20 * time.Second
	if req.TimeoutMs > 0 {
		timeout = time.Duration(req.TimeoutMs) * time.Millisecond
	}

	logger := s.app.opts.Logger
	if logger == nil {
		if debugPackets && s.app.opts.DebugWriter != nil {
			logger = log.New(s.app.opts.DebugWriter, "[debug] ", log.LstdFlags|log.Lmicroseconds)
		} else {
			logger = log.New(io.Discard, "", 0)
		}
	}

	cli, err := client.New(client.Config{
		Address:          address,
		Nickname:         nickname,
		ServerPassword:   serverPassword,
		DefaultChannel:   defaultChannel,
		ChannelPassword:  channelPassword,
		DefaultToken:     defaultToken,
		Identity:         cryptoID,
		MinSecurityLevel: minSecLevel,
		ConnectTimeout:   timeout,
		Logger:           logger,
		DebugPackets:           debugPackets,
		AllowCustomLicenseRoot: s.app.opts.AllowCustomLicenseRoot,
		AutoSubscribeAll:       client.Bool(autoSubscribeAll),
		VLAN:                   buildClientVLANConfig(settings.VLAN),
		Reconnect: client.ReconnectConfig{
			Enabled: client.Bool(autoReconnect),
		},
		Voice: client.VoiceConfig{
			Enabled:                 !req.NoAudio,
			DisableCapture:          s.app.opts.DisableCapture,
			DisablePlayback:         s.app.opts.DisablePlayback,
			DisableNoiseSuppression: s.app.opts.DisableNoiseSuppression,
			DisableSpeechDSP:        s.app.opts.DisableSpeechDSP,
			AudioSettings:           &audioCfg,
			DeviceManager:           s.app.activeOrSharedDeviceManager(),
			LevelInterval:           s.app.audioLevelInterval,
		},
	})
	if err != nil {
		return ConnectResp{}, mapError(err)
	}

	meta := sessionMeta{
		Address:          address,
		Nickname:         nickname,
		ServerPassword:   serverPassword,
		DefaultChannel:   defaultChannel,
		ChannelPassword:  channelPassword,
		DefaultToken:     defaultToken,
		AutoSubscribeAll: autoSubscribeAll,
		Identity:         sessIDTO,
	}
	if bookmark != nil {
		meta.BookmarkID = bookmark.ID
		meta.BookmarkName = bookmark.Name
	}

	evCh, unsub := cli.Subscribe(256)
	vadMode := audioCfg.VADMode
	if vadMode == "" {
		vadMode = storage.VADModeAuto
	}
	sess := &activeSession{
		id:               s.app.nextSessionID(),
		cli:              cli,
		meta:             meta,
		unsubClient:      unsub,
		forwardDone:      make(chan struct{}),
		vadMode:          vadMode,
		vadSensitivity:   audioCfg.VADSensitivity,
		lastClientConnAt: make(map[uint16]time.Time),
		lastClientVarsAt: make(map[uint16]time.Time),
	}

	s.app.sessMu.Lock()
	if s.app.closed {
		s.app.sessMu.Unlock()
		unsub()
		_ = cli.Close()
		return ConnectResp{}, newError(ErrCodeNotConnected, "application is closed", client.ErrClientClosed)
	}
	s.app.session = sess
	s.app.sessMu.Unlock()

	s.app.startEventForwarder(sess, evCh)

	connCtx := ctx
	var cancel context.CancelFunc
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		connCtx, cancel = context.WithTimeout(ctx, timeout+10*time.Second)
		defer cancel()
	}

	if err := cli.Connect(connCtx); err != nil {
		_ = cli.Close()
		unsub()
		<-sess.forwardDone
		s.app.sessMu.Lock()
		if s.app.session == sess {
			s.app.session = nil
		}
		s.app.sessMu.Unlock()
		return ConnectResp{}, mapError(err)
	}

	b := cli.Book()
	srv := b.Server()
	if bookmark != nil {
		_ = s.app.store.Bookmarks.MarkServerConnected(bookmark.ID, address, string(srv.Uid()), time.Now())
	}
	finalNick := nickname
	if me, ok := b.OwnClient(); ok && me.Name != "" {
		finalNick = me.Name
	}
	return ConnectResp{
		SessionID:    sess.id,
		State:        connectionStateString(cli.State()),
		Address:      meta.Address,
		BookmarkID:   meta.BookmarkID,
		BookmarkName: meta.BookmarkName,
		OwnClientID:  uint16(b.OwnClientID()),
		Nickname:     finalNick,
		Identity:     sessIDTO,
		Server:       toServerSummaryDTO(srv, len(b.Channels()), len(b.Clients()), cli.PingRTT()),
	}, nil
}

// Disconnect gracefully terminates the active session while keeping App alive for future connections.
func (s *ConnectionService) Disconnect(_ context.Context, req DisconnectReq) (DisconnectResp, error) {
	s.opMu.Lock()
	defer s.opMu.Unlock()

	s.app.sessMu.Lock()
	sess := s.app.session
	if sess == nil {
		s.app.sessMu.Unlock()
		return DisconnectResp{Disconnected: false}, nil
	}
	if req.SessionID != "" && sess.id != req.SessionID {
		s.app.sessMu.Unlock()
		return DisconnectResp{}, newError(ErrCodeSessionMismatch, "sessionId does not match active session", nil)
	}
	s.app.session = nil
	s.app.sessMu.Unlock()

	err := sess.cli.Disconnect(req.Reason)
	if sess.forwardDone != nil {
		<-sess.forwardDone
	}
	if sess.unsubClient != nil {
		sess.unsubClient()
	}
	if err != nil {
		return DisconnectResp{SessionID: sess.id, Disconnected: true}, mapError(err)
	}
	return DisconnectResp{SessionID: sess.id, Disconnected: true}, nil
}

// GetState returns the current session's connection state and identity/location metadata.
func (s *ConnectionService) GetState(_ context.Context, req GetStateReq) (ConnectionStateDTO, error) {
	sess, err := s.app.currentSession(req.SessionID)
	if err != nil {
		return ConnectionStateDTO{}, err
	}
	if sess == nil {
		return ConnectionStateDTO{
			State:     ConnectionStateDisconnected,
			Connected: false,
			ConfigDir: s.app.store.Dir(),
		}, nil
	}

	st := sess.cli.State()
	idCopy := sess.meta.Identity
	dto := ConnectionStateDTO{
		SessionID:        sess.id,
		State:            connectionStateString(st),
		Connected:        st == client.StateConnected,
		Address:          sess.meta.Address,
		BookmarkID:       sess.meta.BookmarkID,
		BookmarkName:     sess.meta.BookmarkName,
		OwnClientID:      uint16(sess.cli.OwnClientID()),
		OwnNickname:      sess.meta.Nickname,
		ChannelEncrypted: sess.cli.IsCurrentChannelVoiceEncrypted(),
		PingMs:           durationToMsFloat(sess.cli.PingRTT()),
		Revision:         sess.revision.Load(),
		Identity:         &idCopy,
		ConfigDir:        s.app.store.Dir(),
	}
	if me, ok := sess.cli.Book().OwnClient(); ok {
		dto.OwnChannelID = uint64(me.Channel)
		if me.Name != "" {
			dto.OwnNickname = me.Name
		}
	}
	return dto, nil
}

// GetServerInfo returns virtual server metadata, optionally refreshing OptionalServerData from server.
func (s *ConnectionService) GetServerInfo(ctx context.Context, req GetServerInfoReq) (ServerInfoDTO, error) {
	sess, err := s.app.requireSession(req.SessionID)
	if err != nil {
		return ServerInfoDTO{}, err
	}

	if req.Refresh {
		shouldFetch := true
		now := time.Now()
		sess.statsMu.Lock()
		if s.app.serverStatsTTL > 0 && !sess.lastServerVarsAt.IsZero() && now.Sub(sess.lastServerVarsAt) < s.app.serverStatsTTL {
			shouldFetch = false
		}
		if shouldFetch {
			sess.lastServerVarsAt = now
		}
		sess.statsMu.Unlock()

		if shouldFetch {
			fetchCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
			_, _ = sess.cli.FetchServerVariables(fetchCtx)
			cancel()
		}
	}

	b := sess.cli.Book()
	srv := b.Server()
	return ServerInfoDTO{
		SessionID: sess.id,
		Server:    toServerSummaryDTO(srv, len(b.Channels()), len(b.Clients()), sess.cli.PingRTT()),
	}, nil
}

// UsePrivilegeKey redeems a privilege key (token) on the active virtual server session.
func (s *ConnectionService) UsePrivilegeKey(ctx context.Context, req UsePrivilegeKeyReq) (AckResp, error) {
	token := strings.TrimSpace(req.Token)
	if token == "" {
		return AckResp{}, invalidArg("token is required")
	}
	sess, err := s.app.requireSession(req.SessionID)
	if err != nil {
		return AckResp{}, err
	}
	if err := sess.cli.UsePrivilegeKey(ctx, token); err != nil {
		return AckResp{}, mapError(err)
	}
	return AckResp{OK: true}, nil
}

// ListPrivilegeKeys lists unused privilege keys on the active virtual server.
func (s *ConnectionService) ListPrivilegeKeys(ctx context.Context, req ListPrivilegeKeysReq) (ListPrivilegeKeysResp, error) {
	sess, err := s.app.requireSession(req.SessionID)
	if err != nil {
		return ListPrivilegeKeysResp{}, err
	}
	rows, err := sess.cli.ListPrivilegeKeys(ctx)
	if err != nil {
		return ListPrivilegeKeysResp{}, mapError(err)
	}
	b := sess.cli.Book()
	keys := make([]PrivilegeKeyDTO, 0, len(rows))
	for _, r := range rows {
		keys = append(keys, toPrivilegeKeyDTO(b, r))
	}
	return ListPrivilegeKeysResp{
		SessionID: sess.id,
		Keys:      keys,
	}, nil
}

// CreatePrivilegeKey generates a new server-group or channel-group privilege key.
func (s *ConnectionService) CreatePrivilegeKey(ctx context.Context, req CreatePrivilegeKeyReq) (CreatePrivilegeKeyResp, error) {
	tokType, err := parseTokenType(req.Type)
	if err != nil {
		return CreatePrivilegeKeyResp{}, err
	}
	if req.GroupID == 0 {
		return CreatePrivilegeKeyResp{}, invalidArg("groupId is required")
	}
	chID := protocol.ChannelId(req.ChannelID)
	if tokType == protocol.TokenTypeChannelGroup {
		if chID == 0 {
			return CreatePrivilegeKeyResp{}, invalidArg("channelId is required for channel_group privilege key")
		}
	} else {
		chID = 0
	}
	sess, err := s.app.requireSession(req.SessionID)
	if err != nil {
		return CreatePrivilegeKeyResp{}, err
	}
	desc := strings.TrimSpace(req.Description)
	tok, err := sess.cli.AddPrivilegeKey(ctx, tokType, req.GroupID, chID, desc)
	if err != nil {
		return CreatePrivilegeKeyResp{}, mapError(err)
	}
	keyDTO := toPrivilegeKeyDTO(sess.cli.Book(), protocol.TokenList{
		Token:            tok,
		TokenType:        tokType,
		TokenId1:         req.GroupID,
		TokenId2:         chID,
		TokenCreateTime:  protocol.DateTime(time.Now().Unix()),
		TokenDescription: desc,
	})
	return CreatePrivilegeKeyResp{
		SessionID: sess.id,
		Token:     tok,
		Key:       keyDTO,
	}, nil
}

// DeletePrivilegeKey deletes an unused privilege key from the active virtual server.
func (s *ConnectionService) DeletePrivilegeKey(ctx context.Context, req DeletePrivilegeKeyReq) (AckResp, error) {
	token := strings.TrimSpace(req.Token)
	if token == "" {
		return AckResp{}, invalidArg("token is required")
	}
	sess, err := s.app.requireSession(req.SessionID)
	if err != nil {
		return AckResp{}, err
	}
	if err := sess.cli.DeletePrivilegeKey(ctx, token); err != nil {
		return AckResp{}, mapError(err)
	}
	return AckResp{OK: true}, nil
}

// EditServer edits virtual server properties and returns the refreshed server summary.
func (s *ConnectionService) EditServer(ctx context.Context, req EditServerReq) (ServerInfoDTO, error) {
	var params client.ServerEditParams
	if req.Name != nil {
		trimmed := strings.TrimSpace(*req.Name)
		if trimmed == "" {
			return ServerInfoDTO{}, invalidArg("server name cannot be empty")
		}
		params.Name = &trimmed
	}
	params.WelcomeMessage = req.WelcomeMessage
	params.HostMessage = req.HostMessage
	if req.HostMessageMode != nil {
		mode, err := parseHostMessageMode(*req.HostMessageMode)
		if err != nil {
			return ServerInfoDTO{}, err
		}
		params.HostMessageMode = &mode
	}
	params.Password = req.Password
	if req.MaxClients != nil {
		if *req.MaxClients == 0 {
			return ServerInfoDTO{}, invalidArg("maxClients must be at least 1")
		}
		params.MaxClients = req.MaxClients
	}
	params.NeededIdentitySecurityLevel = req.NeededIdentitySecurityLevel
	params.HostBannerURL = req.HostBannerURL
	params.HostBannerGfxURL = req.HostBannerGfxURL
	params.HostBannerGfxIntervalSec = req.HostBannerGfxIntervalSec
	params.HostBannerMode = req.HostBannerMode
	params.HostButtonTooltip = req.HostButtonTooltip
	params.HostButtonURL = req.HostButtonURL
	params.HostButtonGfxURL = req.HostButtonGfxURL
	params.IconID = req.IconID
	params.DefaultServerGroupID = req.DefaultServerGroupID
	params.DefaultChannelGroupID = req.DefaultChannelGroupID
	params.DefaultChannelAdminGroupID = req.DefaultChannelAdminGroupID
	params.MinClientVersion = req.MinClientVersion
	params.MinAndroidVersion = req.MinAndroidVersion
	params.MinIOSVersion = req.MinIOSVersion
	params.AntifloodPointsTickReduce = req.AntifloodPointsTickReduce
	params.AntifloodPointsToCommandBlock = req.AntifloodPointsToCommandBlock
	params.AntifloodPointsToIPBlock = req.AntifloodPointsToIPBlock
	params.AntifloodPointsToPluginBlock = req.AntifloodPointsToPluginBlock
	params.ComplainAutobanCount = req.ComplainAutobanCount
	params.ComplainAutobanTimeSec = req.ComplainAutobanTimeSec
	params.ComplainRemoveTimeSec = req.ComplainRemoveTimeSec
	if req.VoiceEncryptionMode != nil {
		var mode protocol.CodecEncryptionMode
		switch *req.VoiceEncryptionMode {
		case VoiceEncryptionPerChannel:
			mode = protocol.CodecEncryptionModePerChannel
		case VoiceEncryptionForcedOff:
			mode = protocol.CodecEncryptionModeForcedOff
		case VoiceEncryptionForcedOn:
			mode = protocol.CodecEncryptionModeForcedOn
		default:
			return ServerInfoDTO{}, invalidArg("invalid voice encryption mode")
		}
		params.CodecEncryptionMode = &mode
	}
	if err := params.ValidateAdvanced(); err != nil {
		return ServerInfoDTO{}, invalidArg("%s", err)
	}
	if params == (client.ServerEditParams{}) {
		return ServerInfoDTO{}, invalidArg("at least one server property must be specified")
	}
	sess, err := s.app.requireSession(req.SessionID)
	if err != nil {
		return ServerInfoDTO{}, err
	}
	if err := sess.cli.EditServer(ctx, params); err != nil {
		return ServerInfoDTO{}, mapError(err)
	}
	sess.statsMu.Lock()
	sess.lastServerVarsAt = time.Now()
	sess.statsMu.Unlock()

	b := sess.cli.Book()
	srv := b.Server()
	return ServerInfoDTO{
		SessionID: sess.id,
		Server:    toServerSummaryDTO(srv, len(b.Channels()), len(b.Clients()), sess.cli.PingRTT()),
	}, nil
}

// ListBans lists active ban rules on the virtual server.
func (s *ConnectionService) ListBans(ctx context.Context, req ListBansReq) (ListBansResp, error) {
	sess, err := s.app.requireSession(req.SessionID)
	if err != nil {
		return ListBansResp{}, err
	}
	rows, err := sess.cli.ListBans(ctx)
	if err != nil {
		return ListBansResp{}, mapError(err)
	}
	bans := make([]BanEntryDTO, 0, len(rows))
	for _, r := range rows {
		bans = append(bans, toBanEntryDTO(r))
	}
	return ListBansResp{
		SessionID: sess.id,
		Bans:      bans,
	}, nil
}

// AddBan adds a manual ban rule matching IP, Name, and/or UID.
func (s *ConnectionService) AddBan(ctx context.Context, req AddBanReq) (AckResp, error) {
	ip := strings.TrimSpace(req.IP)
	name := strings.TrimSpace(req.Name)
	uid := strings.TrimSpace(req.UID)
	if ip == "" && name == "" && uid == "" {
		return AckResp{}, invalidArg("at least one of ip, name, or uid is required")
	}
	if req.DurationSec < 0 {
		return AckResp{}, invalidArg("durationSec cannot be negative")
	}
	sess, err := s.app.requireSession(req.SessionID)
	if err != nil {
		return AckResp{}, err
	}
	if err := sess.cli.AddBan(ctx, client.BanAddParams{
		IP:          ip,
		Name:        name,
		UID:         uid,
		DurationSec: req.DurationSec,
		Reason:      req.Reason,
	}); err != nil {
		return AckResp{}, mapError(err)
	}
	return AckResp{OK: true}, nil
}

// DeleteBan removes an active ban rule by BanID.
func (s *ConnectionService) DeleteBan(ctx context.Context, req DeleteBanReq) (AckResp, error) {
	if req.BanID == 0 {
		return AckResp{}, invalidArg("banId is required")
	}
	sess, err := s.app.requireSession(req.SessionID)
	if err != nil {
		return AckResp{}, err
	}
	if err := sess.cli.DeleteBan(ctx, req.BanID); err != nil {
		return AckResp{}, mapError(err)
	}
	return AckResp{OK: true}, nil
}

// GetStats returns local real-time UDP transport & voice RX statistics merged with optional
// TTL-guarded server-reported ConnectionClientData / ConnectionServerData.
func (s *ConnectionService) GetStats(ctx context.Context, req GetConnectionStatsReq) (ConnectionStatsDTO, error) {
	sess, err := s.app.requireSession(req.SessionID)
	if err != nil {
		return ConnectionStatsDTO{}, err
	}

	b := sess.cli.Book()
	ownID := b.OwnClientID()
	targetID := ownID
	targetName := ""

	if req.TargetClientID != 0 {
		cl, ok := b.Client(protocol.ClientId(req.TargetClientID))
		if !ok {
			return ConnectionStatsDTO{}, newError(ErrCodeNotFound, "client not found", nil)
		}
		targetID = cl.Id
		targetName = cl.Name
	} else if name := strings.TrimSpace(req.TargetClientName); name != "" {
		cl, ok := resolveBookClient(b, name)
		if !ok {
			return ConnectionStatsDTO{}, newError(ErrCodeNotFound, "client not found", nil)
		}
		targetID = cl.Id
		targetName = cl.Name
	} else if me, ok := b.OwnClient(); ok {
		targetName = me.Name
	}

	// On-demand server connection info refresh with TTL guard to prevent 524 flooding.
	if req.RefreshServerStats && targetID != 0 {
		if shouldRefreshClientConn(sess, uint16(targetID), s.app.serverStatsTTL) {
			fetchCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
			_, _ = sess.cli.FetchClientConnectionInfo(fetchCtx, targetID)
			cancel()
		}
	}
	if req.IncludeServer && req.RefreshServerStats {
		if shouldRefreshServerConn(sess, s.app.serverStatsTTL) {
			fetchCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
			_, _ = sess.cli.FetchServerConnectionInfo(fetchCtx)
			cancel()
		}
	}

	ts := sess.cli.TransportStats()
	vs := sess.cli.VoiceStatus()
	now := time.Now().UTC()

	var connAt *time.Time
	var connMs int64
	if !ts.ConnectedAt.IsZero() {
		t := ts.ConnectedAt.UTC()
		connAt = &t
		connMs = time.Since(ts.ConnectedAt).Milliseconds()
		if connMs < 0 {
			connMs = 0
		}
	}

	var srvClientStats *ServerClientStatsDTO
	if cl, ok := b.Client(targetID); ok && cl.ConnectionData != nil {
		srvClientStats = toServerClientStatsDTO(cl.ConnectionData)
		if targetName == "" {
			targetName = cl.Name
		}
	}

	var srvStats *ServerConnectionStatsDTO
	if req.IncludeServer {
		srv := b.Server()
		if srv.ConnectionData != nil {
			srvStats = toServerConnectionStatsDTO(srv.ConnectionData)
		}
	}

	return ConnectionStatsDTO{
		SessionID:                  sess.id,
		ClientID:                   uint16(targetID),
		ClientName:                 targetName,
		IsSelf:                     targetID == ownID,
		Connected:                  sess.cli.State() == client.StateConnected,
		ConnectedAt:                connAt,
		ConnectedMs:                connMs,
		Local:                      toLocalTransportStatsDTO(ts),
		VoiceRX:                    toVoiceRXStatsDTO(vs.MixerStats, vs.CaptureOverruns, vs.PlaybackUnderflow),
		ServerClientStatsAvailable: srvClientStats != nil,
		ServerClientStats:          srvClientStats,
		ServerStatsAvailable:       srvStats != nil,
		ServerStats:                srvStats,
		CollectedAt:                now,
	}, nil
}

func shouldRefreshClientVars(sess *activeSession, clientID uint16, ttl time.Duration) bool {
	now := time.Now()
	sess.statsMu.Lock()
	defer sess.statsMu.Unlock()
	if ttl > 0 {
		if last, ok := sess.lastClientVarsAt[clientID]; ok && now.Sub(last) < ttl {
			return false
		}
	}
	sess.lastClientVarsAt[clientID] = now
	return true
}

func shouldRefreshClientConn(sess *activeSession, clientID uint16, ttl time.Duration) bool {
	now := time.Now()
	sess.statsMu.Lock()
	defer sess.statsMu.Unlock()
	if ttl > 0 {
		if last, ok := sess.lastClientConnAt[clientID]; ok && now.Sub(last) < ttl {
			return false
		}
	}
	sess.lastClientConnAt[clientID] = now
	return true
}

func shouldRefreshServerConn(sess *activeSession, ttl time.Duration) bool {
	now := time.Now()
	sess.statsMu.Lock()
	defer sess.statsMu.Unlock()
	if ttl > 0 && !sess.lastServerConnAt.IsZero() && now.Sub(sess.lastServerConnAt) < ttl {
		return false
	}
	sess.lastServerConnAt = now
	return true
}

// UpdateProfile updates our own nickname and/or description on the server.
func (s *ConnectionService) UpdateProfile(ctx context.Context, req UpdateProfileReq) (ClientDTO, error) {
	sess, err := s.app.requireSession(req.SessionID)
	if err != nil {
		return ClientDTO{}, err
	}
	if req.Nickname == nil && req.Description == nil {
		return ClientDTO{}, invalidArg("at least one of nickname or description must be provided")
	}
	if req.Nickname != nil {
		nick := strings.TrimSpace(*req.Nickname)
		if nick == "" {
			return ClientDTO{}, invalidArg("nickname cannot be empty")
		}
		if err := sess.cli.SetNickname(ctx, nick); err != nil {
			return ClientDTO{}, mapError(err)
		}
	}
	if req.Description != nil {
		if err := sess.cli.SetDescription(ctx, *req.Description); err != nil {
			return ClientDTO{}, mapError(err)
		}
	}
	if me, ok := sess.cli.Book().OwnClient(); ok {
		return toClientDTO(me), nil
	}
	return ClientDTO{ID: uint16(sess.cli.OwnClientID())}, nil
}

type SetChannelCommanderReq struct {
	SessionID string `json:"sessionId,omitempty"`
	Enabled   bool   `json:"enabled"`
}

// SetChannelCommander waits for the server's acknowledgement. The regular
// client update notification supplies the authoritative state to all views.
func (s *ConnectionService) SetChannelCommander(ctx context.Context, req SetChannelCommanderReq) (AckResp, error) {
	sess, err := s.app.requireSession(req.SessionID)
	if err != nil {
		return AckResp{}, err
	}
	if err := sess.cli.SetChannelCommander(ctx, req.Enabled); err != nil {
		return AckResp{}, mapError(err)
	}
	return AckResp{OK: true}, nil
}

// SetAway toggles our away status and optional away message.
func (s *ConnectionService) SetAway(ctx context.Context, req SetAwayReq) (ClientDTO, error) {
	sess, err := s.app.requireSession(req.SessionID)
	if err != nil {
		return ClientDTO{}, err
	}
	if err := sess.cli.SetAway(ctx, req.Away, req.Message); err != nil {
		return ClientDTO{}, mapError(err)
	}
	if me, ok := sess.cli.Book().OwnClient(); ok {
		return toClientDTO(me), nil
	}
	return ClientDTO{ID: uint16(sess.cli.OwnClientID())}, nil
}

// RequestTalkPower requests or cancels talk power in a moderated channel.
func (s *ConnectionService) RequestTalkPower(ctx context.Context, req RequestTalkPowerReq) (AckResp, error) {
	sess, err := s.app.requireSession(req.SessionID)
	if err != nil {
		return AckResp{}, err
	}
	if err := sess.cli.RequestTalkPower(ctx, req.Request, req.Message); err != nil {
		return AckResp{}, mapError(err)
	}
	return AckResp{OK: true}, nil
}

// --- Application Settings (persisted in settings.json & hot-synced to active voice session) ---

// GetSettings loads the persisted application settings.
func (s *ConnectionService) GetSettings(_ context.Context, _ GetSettingsReq) (SettingsResp, error) {
	cfg, err := s.app.store.Settings.Load()
	if err != nil {
		return SettingsResp{}, mapError(err)
	}
	return SettingsResp{
		ConfigDir: s.app.store.Dir(),
		Settings:  toSettingsDTO(cfg),
	}, nil
}

// UpdateSettings validates, persists, and live-applies application settings.
func (s *ConnectionService) UpdateSettings(_ context.Context, req UpdateSettingsReq) (SettingsResp, error) {
	stCfg := fromSettingsDTO(req.Settings)
	if err := s.app.store.Settings.Save(stCfg); err != nil {
		return SettingsResp{}, mapError(err)
	}
	fresh, err := s.app.store.Settings.Load()
	if err != nil {
		return SettingsResp{}, mapError(err)
	}
	if sess, _ := s.app.currentSession(""); sess != nil {
		_ = sess.cli.ApplyAudioSettings(fresh.Audio)
		sess.setVADCache(fresh.Audio.VADMode, fresh.Audio.VADSensitivity)
	} else {
		s.app.syncMicTestSettings(fresh.Audio)
	}
	return SettingsResp{
		ConfigDir: s.app.store.Dir(),
		Settings:  toSettingsDTO(fresh),
	}, nil
}

// SetSetting updates a single dotted setting key (e.g. "audio.capture_mode", "hotkeys.push_to_talk").
func (s *ConnectionService) SetSetting(_ context.Context, req SetSettingReq) (SettingsResp, error) {
	key := strings.TrimSpace(req.Key)
	if key == "" {
		return SettingsResp{}, invalidArg("setting key is required")
	}
	updated, err := s.app.store.Settings.Update(func(cfg *storage.Settings) error {
		return applySettingKeyValue(cfg, key, req.Value)
	})
	if err != nil {
		return SettingsResp{}, mapError(err)
	}
	if strings.HasPrefix(strings.ToLower(key), "audio.") {
		if sess, _ := s.app.currentSession(""); sess != nil {
			_ = sess.cli.ApplyAudioSettings(updated.Audio)
			sess.setVADCache(updated.Audio.VADMode, updated.Audio.VADSensitivity)
		} else {
			s.app.syncMicTestSettings(updated.Audio)
		}
	}
	return SettingsResp{
		ConfigDir: s.app.store.Dir(),
		Settings:  toSettingsDTO(updated),
	}, nil
}

// ResetSettings restores default settings and applies them to any running voice session.
func (s *ConnectionService) ResetSettings(_ context.Context, _ ResetSettingsReq) (SettingsResp, error) {
	def, err := s.app.store.Settings.Reset()
	if err != nil {
		return SettingsResp{}, mapError(err)
	}
	if sess, _ := s.app.currentSession(""); sess != nil {
		_ = sess.cli.ApplyAudioSettings(def.Audio)
		sess.setVADCache(def.Audio.VADMode, def.Audio.VADSensitivity)
	} else {
		s.app.syncMicTestSettings(def.Audio)
	}
	return SettingsResp{
		ConfigDir: s.app.store.Dir(),
		Settings:  toSettingsDTO(def),
	}, nil
}

func applySettingKeyValue(cfg *storage.Settings, key, val string) error {
	k := strings.ToLower(strings.TrimSpace(key))
	if action, ok := strings.CutPrefix(k, "hotkeys.custom."); ok {
		if action == "" {
			return invalidArg("empty custom hotkey action")
		}
		if val == "" {
			delete(cfg.Hotkeys.Custom, action)
		} else {
			cfg.Hotkeys.Custom[action] = val
		}
		return nil
	}
	switch k {
	case "audio.input_device", "audio.inputdevice":
		cfg.Audio.InputDevice = val
	case "audio.output_device", "audio.outputdevice":
		cfg.Audio.OutputDevice = val
	case "audio.capture_mode", "audio.capturemode":
		cfg.Audio.CaptureMode = storage.CaptureMode(val)
	case "audio.vad_mode", "audio.vadmode":
		cfg.Audio.VADMode = storage.VADMode(val)
	case "audio.vad_sensitivity", "audio.vadsensitivity":
		v, err := strconv.ParseFloat(val, 64)
		if err != nil {
			return invalidArg("parse float %q: %v", val, err)
		}
		cfg.Audio.VADSensitivity = v
	case "audio.vad_threshold_db", "audio.vadthresholddb":
		v, err := strconv.ParseFloat(val, 64)
		if err != nil {
			return invalidArg("parse float %q: %v", val, err)
		}
		cfg.Audio.VADThresholdDB = v
	case "audio.vad_hangover_ms", "audio.vadhangoverms":
		v, err := strconv.Atoi(val)
		if err != nil {
			return invalidArg("parse int %q: %v", val, err)
		}
		cfg.Audio.VADHangoverMs = v
	case "audio.noise_suppression", "audio.noisesuppression":
		cfg.Audio.NoiseSuppression = storage.NoiseSuppressionLevel(val)
	case "audio.input_gain_db", "audio.inputgaindb":
		v, err := strconv.ParseFloat(val, 64)
		if err != nil {
			return invalidArg("parse float %q: %v", val, err)
		}
		cfg.Audio.InputGainDB = v
	case "audio.speech_dsp_enabled", "audio.speechdspenabled":
		v, err := strconv.ParseBool(val)
		if err != nil {
			return invalidArg("parse bool %q: %v", val, err)
		}
		cfg.Audio.SpeechDSPEnabled = v
	case "audio.echo_cancellation", "audio.echocancellation":
		v, err := strconv.ParseBool(val)
		if err != nil {
			return invalidArg("parse bool %q: %v", val, err)
		}
		if v && !voice.EchoCancellationSupported() {
			return invalidArg("software echo cancellation is not supported on this platform")
		}
		cfg.Audio.EchoCancellation = v
	case "audio.master_volume", "audio.mastervolume":
		v, err := strconv.ParseFloat(val, 64)
		if err != nil {
			return invalidArg("parse float %q: %v", val, err)
		}
		cfg.Audio.MasterVolume = v
	case "hotkeys.push_to_talk", "hotkeys.pushtotalk":
		cfg.Hotkeys.PushToTalk = val
	case "hotkeys.toggle_input_mute", "hotkeys.toggleinputmute":
		cfg.Hotkeys.ToggleInputMute = val
	case "hotkeys.toggle_output_mute", "hotkeys.toggleoutputmute":
		cfg.Hotkeys.ToggleOutputMute = val
	case "hotkeys.whisper":
		cfg.Hotkeys.Whisper = val
	case "logging.level":
		cfg.Logging.Level = val
	case "logging.debug_packets", "logging.debugpackets":
		v, err := strconv.ParseBool(val)
		if err != nil {
			return invalidArg("parse bool %q: %v", val, err)
		}
		cfg.Logging.DebugPackets = v
	case "logging.file_path", "logging.filepath":
		cfg.Logging.FilePath = val
	case "default_min_security_level", "defaultminsecuritylevel":
		v, err := strconv.Atoi(val)
		if err != nil {
			return invalidArg("parse int %q: %v", val, err)
		}
		cfg.DefaultMinSecurityLevel = v
	default:
		return invalidArg("unknown setting key %q", key)
	}
	return nil
}

func resolveBookChannel(b *book.Book, token string) (*book.Channel, bool) {
	tok := strings.TrimSpace(token)
	if tok == "" {
		return nil, false
	}
	if id, err := strconv.ParseUint(tok, 10, 64); err == nil {
		if ch, ok := b.Channel(protocol.ChannelId(id)); ok {
			return ch, true
		}
	}
	return b.ChannelByName(tok)
}

func resolveBookClient(b *book.Book, token string) (*book.Client, bool) {
	tok := strings.TrimSpace(token)
	if tok == "" {
		return nil, false
	}
	if id, err := strconv.ParseUint(tok, 10, 16); err == nil {
		if cl, ok := b.Client(protocol.ClientId(id)); ok {
			return cl, true
		}
	}
	return b.ClientByName(tok)
}
