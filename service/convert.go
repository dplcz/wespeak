package service

import (
	"fmt"
	"maps"
	"strings"
	"time"

	"ts3client/book"
	"ts3client/client"
	"ts3client/protocol"
	"ts3client/storage"
	"ts3client/transport"
	"ts3client/voice"
	"ts3client/voice/audio"
	"ts3client/voice/pipeline"
	vproto "ts3client/voice/protocol"
)

func connectionStateString(s client.ConnectionState) string {
	switch s {
	case client.StateDisconnected:
		return ConnectionStateDisconnected
	case client.StateConnecting:
		return ConnectionStateConnecting
	case client.StateConnected:
		return ConnectionStateConnected
	case client.StateReconnecting:
		return ConnectionStateReconnecting
	default:
		return strings.ToLower(s.String())
	}
}

func voiceEncryptionModeString(m protocol.CodecEncryptionMode) string {
	switch m {
	case protocol.CodecEncryptionModePerChannel:
		return VoiceEncryptionPerChannel
	case protocol.CodecEncryptionModeForcedOff:
		return VoiceEncryptionForcedOff
	case protocol.CodecEncryptionModeForcedOn:
		return VoiceEncryptionForcedOn
	default:
		return strings.ToLower(m.String())
	}
}

func codecString(c protocol.Codec) string {
	switch c {
	case protocol.CodecOpusVoice:
		return "opus_voice"
	case protocol.CodecOpusMusic:
		return "opus_music"
	case protocol.CodecSpeexNarrowband:
		return "speex_narrowband"
	case protocol.CodecSpeexWideband:
		return "speex_wideband"
	case protocol.CodecSpeexUltrawideband:
		return "speex_ultrawideband"
	case protocol.CodecCeltMono:
		return "celt_mono"
	default:
		return strings.ToLower(c.String())
	}
}

func channelTypeString(t protocol.ChannelType) string {
	return strings.ToLower(t.String())
}

func clientTypeString(t protocol.ClientType) string {
	switch t {
	case protocol.ClientTypeNormal:
		return "normal"
	case protocol.ClientTypeQuery:
		return "query"
	default:
		return strings.ToLower(t.String())
	}
}

func textTargetModeString(m protocol.TextMessageTargetMode) string {
	switch m {
	case protocol.TextMessageTargetModeClient:
		return ChatTargetClient
	case protocol.TextMessageTargetModeChannel:
		return ChatTargetChannel
	case protocol.TextMessageTargetModeServer:
		return ChatTargetServer
	default:
		return strings.ToLower(m.String())
	}
}

func deviceKindString(k audio.DeviceKind) string {
	switch k {
	case audio.DeviceKindCapture:
		return AudioDeviceKindCapture
	case audio.DeviceKindPlayback:
		return AudioDeviceKindPlayback
	default:
		return strings.ToLower(k.String())
	}
}

func groupWhisperTypeString(t vproto.GroupWhisperType) string {
	switch t {
	case vproto.GroupWhisperServerGroup:
		return WhisperGroupServerGroup
	case vproto.GroupWhisperChannelGroup:
		return WhisperGroupChannelGroup
	case vproto.GroupWhisperChannelCommander:
		return WhisperGroupChannelCommander
	case vproto.GroupWhisperAllClients:
		return WhisperGroupAllClients
	default:
		return strings.ToLower(t.String())
	}
}

func parseGroupWhisperTypeDTO(raw string) (vproto.GroupWhisperType, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case WhisperGroupServerGroup, "servergroup", "sg", "0":
		return vproto.GroupWhisperServerGroup, nil
	case WhisperGroupChannelGroup, "channelgroup", "cg", "1":
		return vproto.GroupWhisperChannelGroup, nil
	case WhisperGroupChannelCommander, "channelcommander", "cc", "commander", "2":
		return vproto.GroupWhisperChannelCommander, nil
	case WhisperGroupAllClients, "allclients", "all", "3":
		return vproto.GroupWhisperAllClients, nil
	default:
		return 0, invalidArg("unsupported whisper groupType %q (want server_group|channel_group|channel_commander|all_clients)", raw)
	}
}

func groupWhisperTargetString(t vproto.GroupWhisperTarget) string {
	switch t {
	case vproto.GroupWhisperTargetAllChannels:
		return WhisperTargetAllChannels
	case vproto.GroupWhisperTargetCurrentChannel:
		return WhisperTargetCurrentChannel
	case vproto.GroupWhisperTargetParentChannel:
		return WhisperTargetParentChannel
	case vproto.GroupWhisperTargetAllParentChannel:
		return WhisperTargetAllParentChannel
	case vproto.GroupWhisperTargetChannelFamily:
		return WhisperTargetChannelFamily
	case vproto.GroupWhisperTargetCompleteChannelFamily:
		return WhisperTargetCompleteChannelFamily
	case vproto.GroupWhisperTargetSubchannels:
		return WhisperTargetSubchannels
	default:
		return strings.ToLower(t.String())
	}
}

func parseGroupWhisperTargetDTO(raw string) (vproto.GroupWhisperTarget, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case WhisperTargetAllChannels, "allchannels", "all", "0":
		return vproto.GroupWhisperTargetAllChannels, nil
	case WhisperTargetCurrentChannel, "currentchannel", "current", "1":
		return vproto.GroupWhisperTargetCurrentChannel, nil
	case WhisperTargetParentChannel, "parentchannel", "parent", "2":
		return vproto.GroupWhisperTargetParentChannel, nil
	case WhisperTargetAllParentChannel, "allparentchannel", "allparent", "3":
		return vproto.GroupWhisperTargetAllParentChannel, nil
	case WhisperTargetChannelFamily, "channelfamily", "family", "4":
		return vproto.GroupWhisperTargetChannelFamily, nil
	case WhisperTargetCompleteChannelFamily, "completechannelfamily", "complete", "5":
		return vproto.GroupWhisperTargetCompleteChannelFamily, nil
	case WhisperTargetSubchannels, "sub", "6":
		return vproto.GroupWhisperTargetSubchannels, nil
	default:
		return 0, invalidArg("unsupported whisper groupTarget %q", raw)
	}
}

func toIdentityDTO(p storage.IdentityProfile) IdentityDTO {
	return IdentityDTO{
		ID:               p.ID,
		Name:             p.Name,
		DefaultNickname:  p.DefaultNickname,
		PhoneticNickname: p.PhoneticNickname,
		UID:              p.UID,
		SecurityLevel:    p.SecurityLevel,
		KeyOffset:        p.KeyOffset,
		IsDefault:        p.IsDefault,
		CreatedAt:        p.CreatedAt,
		UpdatedAt:        p.UpdatedAt,
	}
}

func toBookmarkDTO(b storage.Bookmark) BookmarkDTO {
	var lastConn *time.Time
	if b.LastConnectedAt != nil {
		t := *b.LastConnectedAt
		lastConn = &t
	}
	return BookmarkDTO{
		ID:                 b.ID,
		Name:               b.Name,
		Host:               b.Host,
		Port:               b.Port,
		Address:            b.Address(),
		ServerUID:          b.ServerUID,
		HasServerPassword:  b.ServerPassword != "",
		DefaultChannel:     b.DefaultChannel,
		HasChannelPassword: b.ChannelPassword != "",
		IdentityID:         b.IdentityID,
		Nickname:           b.Nickname,
		HasDefaultToken:    b.DefaultToken != "",
		AutoSubscribeAll:   b.AutoSubscribeAll,
		Notes:              b.Notes,
		CreatedAt:          b.CreatedAt,
		UpdatedAt:          b.UpdatedAt,
		LastConnectedAt:    lastConn,
	}
}

func toSettingsDTO(s storage.Settings) SettingsDTO {
	uv := make(map[string]float64, len(s.Audio.UserVolumes))
	maps.Copy(uv, s.Audio.UserVolumes)
	customHK := make(map[string]string, len(s.Hotkeys.Custom))
	maps.Copy(customHK, s.Hotkeys.Custom)
	return SettingsDTO{
		SchemaVersion: s.SchemaVersion,
		Audio: AudioSettingsDTO{
			InputDevice:      s.Audio.InputDevice,
			OutputDevice:     s.Audio.OutputDevice,
			CaptureMode:      string(s.Audio.CaptureMode),
			VADMode:          string(s.Audio.VADMode),
			VADSensitivity:   s.Audio.VADSensitivity,
			VADThresholdDB:   s.Audio.VADThresholdDB,
			VADHangoverMs:    s.Audio.VADHangoverMs,
			NoiseSuppression: string(s.Audio.NoiseSuppression),
			InputGainDB:      s.Audio.InputGainDB,
			SpeechDSPEnabled: s.Audio.SpeechDSPEnabled,
			EchoCancellation: s.Audio.EchoCancellation && voice.EchoCancellationSupported(),
			MasterVolume:     s.Audio.MasterVolume,
			UserVolumes:      uv,
		},
		Hotkeys: HotkeySettingsDTO{
			PushToTalk:       s.Hotkeys.PushToTalk,
			ToggleInputMute:  s.Hotkeys.ToggleInputMute,
			ToggleOutputMute: s.Hotkeys.ToggleOutputMute,
			Whisper:          s.Hotkeys.Whisper,
			Custom:           customHK,
		},
		Logging: LoggingSettingsDTO{
			Level:        s.Logging.Level,
			DebugPackets: s.Logging.DebugPackets,
			FilePath:     s.Logging.FilePath,
		},
		DefaultMinSecurityLevel: s.DefaultMinSecurityLevel,
	}
}

func fromSettingsDTO(dto SettingsDTO) storage.Settings {
	uv := make(map[string]float64, len(dto.Audio.UserVolumes))
	maps.Copy(uv, dto.Audio.UserVolumes)
	customHK := make(map[string]string, len(dto.Hotkeys.Custom))
	maps.Copy(customHK, dto.Hotkeys.Custom)
	return storage.Settings{
		SchemaVersion: dto.SchemaVersion,
		Audio: storage.AudioSettings{
			InputDevice:      dto.Audio.InputDevice,
			OutputDevice:     dto.Audio.OutputDevice,
			CaptureMode:      storage.CaptureMode(dto.Audio.CaptureMode),
			VADMode:          storage.VADMode(dto.Audio.VADMode),
			VADSensitivity:   dto.Audio.VADSensitivity,
			VADThresholdDB:   dto.Audio.VADThresholdDB,
			VADHangoverMs:    dto.Audio.VADHangoverMs,
			NoiseSuppression: storage.NoiseSuppressionLevel(dto.Audio.NoiseSuppression),
			InputGainDB:      dto.Audio.InputGainDB,
			SpeechDSPEnabled: dto.Audio.SpeechDSPEnabled,
			EchoCancellation: dto.Audio.EchoCancellation && voice.EchoCancellationSupported(),
			MasterVolume:     dto.Audio.MasterVolume,
			UserVolumes:      uv,
		},
		Hotkeys: storage.HotkeySettings{
			PushToTalk:       dto.Hotkeys.PushToTalk,
			ToggleInputMute:  dto.Hotkeys.ToggleInputMute,
			ToggleOutputMute: dto.Hotkeys.ToggleOutputMute,
			Whisper:          dto.Hotkeys.Whisper,
			Custom:           customHK,
		},
		Logging: storage.LoggingSettings{
			Level:        dto.Logging.Level,
			DebugPackets: dto.Logging.DebugPackets,
			FilePath:     dto.Logging.FilePath,
		},
		DefaultMinSecurityLevel: dto.DefaultMinSecurityLevel,
	}
}

func hostMessageModeString(m protocol.HostMessageMode) string {
	switch m {
	case protocol.HostMessageModeLog:
		return "log"
	case protocol.HostMessageModeModal:
		return "modal"
	case protocol.HostMessageModeModalquit:
		return "modalquit"
	default:
		return "none"
	}
}

func parseHostMessageMode(raw string) (protocol.HostMessageMode, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "none", "0", "":
		return protocol.HostMessageModeNone, nil
	case "log", "1":
		return protocol.HostMessageModeLog, nil
	case "modal", "2":
		return protocol.HostMessageModeModal, nil
	case "modalquit", "modal_quit", "3":
		return protocol.HostMessageModeModalquit, nil
	default:
		return 0, invalidArg("hostMessageMode must be none, log, modal, or modalquit")
	}
}

func groupTypeString(t protocol.GroupType) string {
	switch t {
	case protocol.GroupTypeTemplate:
		return "template"
	case protocol.GroupTypeRegular:
		return "regular"
	case protocol.GroupTypeQuery:
		return "query"
	default:
		return strings.ToLower(t.String())
	}
}

func tokenTypeString(t protocol.TokenType) string {
	switch t {
	case protocol.TokenTypeChannelGroup:
		return "channel_group"
	default:
		return "server_group"
	}
}

func parseTokenType(raw string) (protocol.TokenType, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "server_group", "servergroup", "server", "sg", "0":
		return protocol.TokenTypeServerGroup, nil
	case "channel_group", "channelgroup", "channel", "cg", "1":
		return protocol.TokenTypeChannelGroup, nil
	default:
		return 0, invalidArg("type must be server_group or channel_group")
	}
}

func toServerSummaryDTO(srv book.Server, channelCount, visibleClientCount int, pingRTT time.Duration) ServerSummaryDTO {
	dto := ServerSummaryDTO{
		ID:                       srv.Id,
		UID:                      string(srv.Uid()),
		Name:                     srv.Name,
		WelcomeMessage:           srv.WelcomeMessage,
		HostMessage:              srv.Hostmessage,
		HostMessageMode:          hostMessageModeString(srv.HostmessageMode),
		Platform:                 srv.Platform,
		Version:                  srv.Version,
		MaxClients:               srv.MaxClients,
		VoiceEncryptionMode:      voiceEncryptionModeString(srv.CodecEncryptionMode),
		ChannelCount:             channelCount,
		VisibleClientCount:       visibleClientCount,
		PingMs:                   durationToMsFloat(pingRTT),
		AskForPrivilegekey:       srv.AskForPrivilegekey,
		HostBannerURL:            srv.HostbannerUrl,
		HostBannerGfxURL:         srv.HostbannerGfxUrl,
		HostBannerGfxIntervalSec: uint32(srv.HostbannerGfxInterval / time.Second),
		HostBannerMode:           uint8(srv.HostbannerMode),
		HostButtonTooltip:        srv.HostbuttonTooltip,
		HostButtonURL:            srv.HostbuttonUrl,
		HostButtonGfxURL:         srv.HostbuttonGfxUrl,
		IconID:                   uint32(srv.Icon),
		DefaultServerGroupID:     uint64(srv.DefaultServerGroup),
		DefaultChannelGroupID:    uint64(srv.DefaultChannelGroup),
	}
	if srv.OptionalData != nil {
		up := srv.OptionalData.Uptime.Milliseconds()
		online := srv.OptionalData.ClientCount
		sec := srv.OptionalData.NeededIdentitySecurityLevel
		hasPw := srv.OptionalData.HasPassword
		dto.UptimeMs = &up
		dto.OnlineClients = &online
		dto.NeededSecurityLevel = &sec
		dto.HasPassword = &hasPw
		opt := srv.OptionalData
		dto.DefaultChannelAdminGroupID = protocol.Ptr(uint64(opt.DefaultChannelAdminGroup))
		dto.MinClientVersion = protocol.Ptr(uint32(opt.MinClientVersion))
		dto.MinAndroidVersion = protocol.Ptr(uint32(opt.MinAndroidVersion))
		dto.MinIOSVersion = protocol.Ptr(uint32(opt.MinIosVersion))
		dto.AntifloodPointsTickReduce = protocol.Ptr(opt.AntifloodPointsTickReduce)
		dto.AntifloodPointsToCommandBlock = protocol.Ptr(opt.AntifloodPointsToCommandBlock)
		dto.AntifloodPointsToIPBlock = protocol.Ptr(opt.AntifloodPointsToIpBlock)
		dto.AntifloodPointsToPluginBlock = protocol.Ptr(opt.AntifloodPointsToPluginBlock)
		dto.ComplainAutobanCount = protocol.Ptr(opt.ComplainAutobanCount)
		dto.ComplainAutobanTimeSec = protocol.Ptr(uint32(opt.ComplainAutobanTime / time.Second))
		dto.ComplainRemoveTimeSec = protocol.Ptr(uint32(opt.ComplainRemoveTime / time.Second))
	}
	return dto
}



func toServerGroupDTO(g *book.ServerGroup) ServerGroupDTO {
	if g == nil {
		return ServerGroupDTO{}
	}
	return ServerGroupDTO{
		ID:          uint64(g.Id),
		Name:        g.Name,
		GroupType:   groupTypeString(g.GroupType),
		IconID:      uint32(g.Icon),
		SortID:      g.SortId,
		IsPermanent: g.IsPermanent,
	}
}

func toChannelGroupDTO(g *book.ChannelGroup) ChannelGroupDTO {
	if g == nil {
		return ChannelGroupDTO{}
	}
	return ChannelGroupDTO{
		ID:          uint64(g.Id),
		Name:        g.Name,
		GroupType:   groupTypeString(g.GroupType),
		IconID:      uint32(g.Icon),
		SortID:      g.SortId,
		IsPermanent: g.IsPermanent,
	}
}

func toPrivilegeKeyDTO(b *book.Book, row protocol.TokenList) PrivilegeKeyDTO {
	dto := PrivilegeKeyDTO{
		Token:       row.Token,
		Type:        tokenTypeString(row.TokenType),
		GroupID:     row.TokenId1,
		ChannelID:   uint64(row.TokenId2),
		CreatedUnix: int64(row.TokenCreateTime),
		Description: row.TokenDescription,
	}
	if row.TokenType == protocol.TokenTypeChannelGroup {
		if cg, ok := b.ChannelGroup(protocol.ChannelGroupId(row.TokenId1)); ok {
			dto.GroupName = cg.Name
		}
		if row.TokenId2 != 0 {
			if ch, ok := b.Channel(row.TokenId2); ok {
				dto.ChannelName = ch.Name
			}
		}
	} else {
		if sg, ok := b.ServerGroup(protocol.ServerGroupId(row.TokenId1)); ok {
			dto.GroupName = sg.Name
		}
	}
	return dto
}

func toBanEntryDTO(row protocol.BanList) BanEntryDTO {
	return BanEntryDTO{
		BanID:             row.BanId,
		IP:                string(row.Ip),
		Name:              row.Name,
		UID:               string(row.Uid),
		LastNickname:      row.LastNickname,
		CreatedUnix:       int64(row.Created),
		DurationSec:       int64(row.Duration),
		InvokerDatabaseID: uint64(row.InvokerDatabaseId),
		InvokerName:       row.InvokerName,
		Reason:            row.Reason,
		Enforcements:      row.Enforcements,
	}
}

func toChannelDTO(ch *book.Channel, encrypted bool) ChannelDTO {
	if ch == nil {
		return ChannelDTO{}
	}
	dto := ChannelDTO{
		ID:             uint64(ch.Id),
		ParentID:       uint64(ch.Parent),
		Order:          uint64(ch.Order),
		Name:           ch.Name,
		ChannelType:    channelTypeString(ch.ChannelType),
		Codec:          codecString(ch.Codec),
		VoiceEncrypted: encrypted,
		Subscribed:     ch.Subscribed,
		ForcedSilence:  ch.ForcedSilence,
	}
	if ch.Topic != nil {
		dto.Topic = *ch.Topic
	}
	if ch.OptionalData != nil {
		dto.Description = ch.OptionalData.Description
	}
	if ch.CodecQuality != nil {
		dto.CodecQuality = *ch.CodecQuality
	}
	if ch.IsDefault != nil {
		dto.IsDefault = *ch.IsDefault
	}
	if ch.HasPassword != nil {
		dto.HasPassword = *ch.HasPassword
	}
	if ch.IsUnencrypted != nil {
		v := *ch.IsUnencrypted
		dto.IsUnencrypted = &v
	}
	if ch.NeededTalkPower != nil {
		dto.NeededTalkPower = *ch.NeededTalkPower
	}
	if ch.MaxClients != nil {
		dto.MaxClients = ch.MaxClients.String()
	}
	if ch.MaxFamilyClients != nil {
		dto.MaxFamilyClients = ch.MaxFamilyClients.String()
	}
	if ch.DeleteDelay != nil && *ch.DeleteDelay >= 0 {
		dto.DeleteDelaySec = protocol.Ptr(uint32(*ch.DeleteDelay / time.Second))
	}
	if ch.PhoneticName != nil {
		dto.PhoneticName = *ch.PhoneticName
	}
	if ch.Icon != nil {
		dto.IconID = uint32(*ch.Icon)
	}
	return dto
}

func toClientDTO(cl *book.Client) ClientDTO {
	if cl == nil {
		return ClientDTO{}
	}
	groupsRaw := cl.ServerGroups.Slice()
	groups := make([]uint64, len(groupsRaw))
	for i, g := range groupsRaw {
		groups[i] = uint64(g)
	}
	dto := ClientDTO{
		ID:                    uint16(cl.Id),
		DatabaseID:            uint64(cl.DatabaseId),
		ChannelID:             uint64(cl.Channel),
		Name:                  cl.Name,
		PhoneticName:          cl.PhoneticName,
		Description:           cl.Description,
		ClientType:            clientTypeString(cl.ClientType),
		InputMuted:            cl.InputMuted,
		OutputMuted:           cl.OutputMuted,
		OutputOnlyMuted:       cl.OutputOnlyMuted,
		InputHardwareEnabled:  cl.InputHardwareEnabled,
		OutputHardwareEnabled: cl.OutputHardwareEnabled,
		TalkPower:             cl.TalkPower,
		TalkPowerGranted:      cl.TalkPowerGranted,
		IsAway:                cl.IsAway(),
		IsPrioritySpeaker:     cl.IsPrioritySpeaker,
		IsChannelCommander:    cl.IsChannelCommander,
		UnreadMessages:        cl.UnreadMessages,
		IsRecording:           cl.IsRecording,
		IsTalking:             cl.IsTalking,
		IsWhispering:          cl.IsWhispering,
		CountryCode:           cl.CountryCode,
		ServerGroups:          groups,
		ChannelGroupID:        uint64(cl.ChannelGroup),
		IconID:                uint32(cl.Icon),
		AvatarHash:            cl.AvatarHash,
	}
	if cl.Uid != nil {
		dto.UID = string(*cl.Uid)
	}
	if cl.PermissionHints != nil {
		canMove := cl.PermissionHints.Has(protocol.ClientPermissionHintMoveClient)
		dto.CanMove = &canMove
	}
	if cl.AwayMessage != nil {
		dto.AwayMessage = *cl.AwayMessage
	}
	if cl.TalkPowerRequest != nil {
		dto.TalkPowerRequesting = true
		dto.TalkPowerRequestMsg = cl.TalkPowerRequest.Message
	}
	if cl.OptionalData != nil {
		dto.Version = cl.OptionalData.Version
		dto.Platform = cl.OptionalData.Platform
		dto.ConnectionsTotal = cl.OptionalData.ConnectionsTotal
	}
	return dto
}

func toChannelTreeNodesDTO(nodes []*book.ChannelNode) []ChannelTreeNodeDTO {
	if len(nodes) == 0 {
		return []ChannelTreeNodeDTO{}
	}
	out := make([]ChannelTreeNodeDTO, 0, len(nodes))
	for _, n := range nodes {
		if n == nil || n.Channel == nil {
			continue
		}
		clients := make([]ClientDTO, 0, len(n.Clients))
		for _, cl := range n.Clients {
			clients = append(clients, toClientDTO(cl))
		}
		var children []ChannelTreeNodeDTO
		if len(n.Children) > 0 {
			children = toChannelTreeNodesDTO(n.Children)
		}
		out = append(out, ChannelTreeNodeDTO{
			Channel:  toChannelDTO(n.Channel, n.Encrypted),
			Clients:  clients,
			Children: children,
			Depth:    n.Depth,
		})
	}
	return out
}

func toAudioDeviceDTO(d audio.DeviceInfo) AudioDeviceDTO {
	return AudioDeviceDTO{
		ID:        d.ID,
		Name:      d.Name,
		Kind:      deviceKindString(d.Kind),
		IsDefault: d.IsDefault,
	}
}

func toAudioLevelDTO(lvl pipeline.AudioLevel, vadMode storage.VADMode, vadSens, noiseFloorFallback float64) AudioLevelDTO {
	nf := lvl.NoiseFloorDB
	if nf == 0 {
		nf = noiseFloorFallback
	}
	if nf == 0 {
		nf = -65.0
	}
	dynThr := pipeline.AutoVADDynamicThresholdDB(nf, vadSens)
	if vadMode != storage.VADModeAuto {
		dynThr = 0
	}
	return AudioLevelDTO{
		RMSDB:              lvl.RMSDB,
		PeakDB:             lvl.PeakDB,
		NoiseFloorDB:       nf,
		DynamicThresholdDB: dynThr,
		SpeechProb:         lvl.SpeechProb,
		Active:             lvl.Active,
		Whispering:         lvl.Whispering,
	}
}

func toWhisperTargetDTO(t *vproto.WhisperTarget) *WhisperTargetDTO {
	if t == nil {
		return nil
	}
	dto := &WhisperTargetDTO{
		GroupMode: t.GroupMode,
		TargetID:  t.TargetID,
	}
	if t.GroupMode {
		dto.GroupType = groupWhisperTypeString(t.GroupType)
		dto.GroupTarget = groupWhisperTargetString(t.GroupTarget)
	} else {
		if len(t.ChannelIDs) > 0 {
			dto.ChannelIDs = make([]uint64, len(t.ChannelIDs))
			for i, cid := range t.ChannelIDs {
				dto.ChannelIDs[i] = uint64(cid)
			}
		}
		if len(t.ClientIDs) > 0 {
			dto.ClientIDs = make([]uint16, len(t.ClientIDs))
			for i, clid := range t.ClientIDs {
				dto.ClientIDs[i] = uint16(clid)
			}
		}
	}
	return dto
}

func toVoiceRXStatsDTO(m pipeline.MixerStats, capOverruns, playUnderflows uint64) VoiceRXStatsDTO {
	var lossRate float64
	if total := m.PacketsPlayed + m.PacketsLost; total > 0 {
		lossRate = float64(m.PacketsLost) / float64(total)
	}
	return VoiceRXStatsDTO{
		ActiveDecoders:     m.ActiveDecoders,
		ActiveTalkers:      m.ActiveTalkers,
		PacketsReceived:    m.PacketsReceived,
		PacketsPlayed:      m.PacketsPlayed,
		PacketsLost:        m.PacketsLost,
		PacketLossRate:     lossRate,
		FECRecovered:       m.FECRecovered,
		PLCCount:           m.PLCCount,
		DecodeErrors:       m.DecodeErrors,
		CaptureOverruns:    capOverruns,
		PlaybackUnderflows: playUnderflows,
	}
}

func toVoiceStatusDTO(sessionID string, vs voice.EngineStatus) VoiceStatusDTO {
	nf := vs.NoiseFloorDB
	if nf == 0 {
		nf = -65.0
	}
	dynThr := pipeline.AutoVADDynamicThresholdDB(nf, vs.VADSensitivity)
	return VoiceStatusDTO{
		SessionID:          sessionID,
		Running:            vs.Running,
		InputHardware:      vs.InputHardware,
		OutputHardware:     vs.OutputHardware,
		InputDevice:        toAudioDeviceDTO(vs.InputDevice),
		OutputDevice:       toAudioDeviceDTO(vs.OutputDevice),
		CaptureMode:        string(vs.CaptureMode),
		VADMode:            string(vs.VADMode),
		VADSensitivity:     vs.VADSensitivity,
		VADThresholdDB:     vs.VADThresholdDB,
		VADHangoverMs:      vs.VADHangoverMs,
		NoiseFloorDB:       nf,
		DynamicThresholdDB: dynThr,
		NoiseSuppression:   string(vs.NoiseSuppression),
		InputGainDB:        vs.InputGainDB,
		SpeechDSPEnabled:   vs.SpeechDSPEnabled,
		InputMuted:         vs.InputMuted,
		OutputMuted:        vs.OutputMuted,
		MasterVolume:       vs.MasterVolume,
		ChannelCodec:       codecString(vs.ChannelCodec),
		ChannelQuality:     vs.ChannelQuality,
		ChannelEncrypted:   vs.ChannelEncrypted,
		Talking:            vs.Talking,
		Whispering:         vs.Whispering,
		WhisperActive:      vs.WhisperActive,
		WhisperTarget:      toWhisperTargetDTO(vs.WhisperTarget),
		LastLevel:          toAudioLevelDTO(vs.LastLevel, vs.VADMode, vs.VADSensitivity, nf),
		VoiceRX:            toVoiceRXStatsDTO(vs.MixerStats, vs.CaptureOverruns, vs.PlaybackUnderflow),

		EchoCancellation:          vs.EchoCancellation,
		EchoCancellationSupported: voice.EchoCancellationSupported(),
	}
}

func toLocalTransportStatsDTO(ts transport.ConnectionStats) LocalTransportStatsDTO {
	return LocalTransportStatsDTO{
		PingMs:                   durationToMsFloat(ts.PingRTT),
		PingDeviationMs:          durationToMsFloat(ts.PingDeviation),
		PingsSent:                ts.PingsSent,
		PongsReceived:            ts.PongsReceived,
		PingsLost:                ts.PingsLost,
		PingLossRate:             float64(ts.PingLossRate),
		PacketsRetransmittedCtrl: ts.PacketsRetransmittedCtrl,
		PacketsSentSpeech:        ts.PacketsSentSpeech,
		BytesSentSpeech:          ts.BytesSentSpeech,
		PacketsRecvSpeech:        ts.PacketsRecvSpeech,
		BytesRecvSpeech:          ts.BytesRecvSpeech,
		PacketsSentCtrl:          ts.PacketsSentCtrl,
		BytesSentCtrl:            ts.BytesSentCtrl,
		PacketsRecvCtrl:          ts.PacketsRecvCtrl,
		BytesRecvCtrl:            ts.BytesRecvCtrl,
		PacketsSentKeep:          ts.PacketsSentKeep,
		BytesSentKeep:            ts.BytesSentKeep,
		PacketsRecvKeep:          ts.PacketsRecvKeep,
		BytesRecvKeep:            ts.BytesRecvKeep,
		BandwidthSent1sSpeech:    ts.BandwidthSentLastSecondSpeech,
		BandwidthSent1sCtrl:      ts.BandwidthSentLastSecondCtrl,
		BandwidthSent1sKeep:      ts.BandwidthSentLastSecondKeep,
		BandwidthSent1sTotal:     ts.BandwidthSentLastSecondTotal,
		BandwidthSent1mSpeech:    ts.BandwidthSentLastMinuteSpeech,
		BandwidthSent1mCtrl:      ts.BandwidthSentLastMinuteCtrl,
		BandwidthSent1mKeep:      ts.BandwidthSentLastMinuteKeep,
		BandwidthSent1mTotal:     ts.BandwidthSentLastMinuteTotal,
		BandwidthRecv1sSpeech:    ts.BandwidthRecvLastSecondSpeech,
		BandwidthRecv1sCtrl:      ts.BandwidthRecvLastSecondCtrl,
		BandwidthRecv1sKeep:      ts.BandwidthRecvLastSecondKeep,
		BandwidthRecv1sTotal:     ts.BandwidthRecvLastSecondTotal,
		BandwidthRecv1mSpeech:    ts.BandwidthRecvLastMinuteSpeech,
		BandwidthRecv1mCtrl:      ts.BandwidthRecvLastMinuteCtrl,
		BandwidthRecv1mKeep:      ts.BandwidthRecvLastMinuteKeep,
		BandwidthRecv1mTotal:     ts.BandwidthRecvLastMinuteTotal,
	}
}

func toServerClientStatsDTO(cd *book.ConnectionClientData) *ServerClientStatsDTO {
	if cd == nil {
		return nil
	}
	dto := &ServerClientStatsDTO{
		IdleMs:                   cd.IdleTime.Milliseconds(),
		C2SPacketlossSpeech:      float64(cd.ClientToServerPacketlossSpeech),
		C2SPacketlossKeepalive:   float64(cd.ClientToServerPacketlossKeepalive),
		C2SPacketlossControl:     float64(cd.ClientToServerPacketlossControl),
		C2SPacketlossTotal:       float64(cd.ClientToServerPacketlossTotal),
		PacketsSentSpeech:        clonePtr(cd.PacketsSentSpeech),
		PacketsSentKeepalive:     clonePtr(cd.PacketsSentKeepalive),
		PacketsSentControl:       clonePtr(cd.PacketsSentControl),
		BytesSentSpeech:          clonePtr(cd.BytesSentSpeech),
		BytesSentKeepalive:       clonePtr(cd.BytesSentKeepalive),
		BytesSentControl:         clonePtr(cd.BytesSentControl),
		PacketsReceivedSpeech:    clonePtr(cd.PacketsReceivedSpeech),
		PacketsReceivedKeepalive: clonePtr(cd.PacketsReceivedKeepalive),
		PacketsReceivedControl:   clonePtr(cd.PacketsReceivedControl),
		BytesReceivedSpeech:      clonePtr(cd.BytesReceivedSpeech),
		BytesReceivedKeepalive:   clonePtr(cd.BytesReceivedKeepalive),
		BytesReceivedControl:     clonePtr(cd.BytesReceivedControl),
		BandwidthSent1sSpeech:    clonePtr(cd.BandwidthSentLastSecondSpeech),
		BandwidthSent1sKeepalive: clonePtr(cd.BandwidthSentLastSecondKeepalive),
		BandwidthSent1sControl:   clonePtr(cd.BandwidthSentLastSecondControl),
		BandwidthSent1mSpeech:    clonePtr(cd.BandwidthSentLastMinuteSpeech),
		BandwidthSent1mKeepalive: clonePtr(cd.BandwidthSentLastMinuteKeepalive),
		BandwidthSent1mControl:   clonePtr(cd.BandwidthSentLastMinuteControl),
		BandwidthRecv1sSpeech:    clonePtr(cd.BandwidthReceivedLastSecondSpeech),
		BandwidthRecv1sKeepalive: clonePtr(cd.BandwidthReceivedLastSecondKeepalive),
		BandwidthRecv1sControl:   clonePtr(cd.BandwidthReceivedLastSecondControl),
		BandwidthRecv1mSpeech:    clonePtr(cd.BandwidthReceivedLastMinuteSpeech),
		BandwidthRecv1mKeepalive: clonePtr(cd.BandwidthReceivedLastMinuteKeepalive),
		BandwidthRecv1mControl:   clonePtr(cd.BandwidthReceivedLastMinuteControl),
	}
	if cd.Ping != nil {
		v := durationToMsFloat(*cd.Ping)
		dto.PingMs = &v
	}
	if cd.PingDeviation != nil {
		v := durationToMsFloat(*cd.PingDeviation)
		dto.PingDeviationMs = &v
	}
	if cd.ConnectedTime != nil {
		v := cd.ConnectedTime.Milliseconds()
		dto.ConnectedMs = &v
	}
	if cd.ClientAddress != nil {
		dto.ClientAddress = cd.ClientAddress.String()
	}
	if cd.ServerToClientPacketlossSpeech != nil {
		v := float64(*cd.ServerToClientPacketlossSpeech)
		dto.S2CPacketlossSpeech = &v
	}
	if cd.ServerToClientPacketlossKeepalive != nil {
		v := float64(*cd.ServerToClientPacketlossKeepalive)
		dto.S2CPacketlossKeepalive = &v
	}
	if cd.ServerToClientPacketlossControl != nil {
		v := float64(*cd.ServerToClientPacketlossControl)
		dto.S2CPacketlossControl = &v
	}
	if cd.ServerToClientPacketlossTotal != nil {
		v := float64(*cd.ServerToClientPacketlossTotal)
		dto.S2CPacketlossTotal = &v
	}
	return dto
}

func toServerConnectionStatsDTO(sd *book.ConnectionServerData) *ServerConnectionStatsDTO {
	if sd == nil {
		return nil
	}
	return &ServerConnectionStatsDTO{
		PingMs:               durationToMsFloat(sd.Ping),
		PacketlossTotal:      float64(sd.PacketlossTotal),
		ConnectedTimeMs:      sd.ConnectedTimeTotal.Milliseconds(),
		PacketsSentTotal:     sd.PacketsSentTotal,
		BytesSentTotal:       sd.BytesSentTotal,
		PacketsReceivedTotal: sd.PacketsReceivedTotal,
		BytesReceivedTotal:   sd.BytesReceivedTotal,
		BandwidthSent1sTotal: sd.BandwidthSentLastSecondTotal,
		BandwidthSent1mTotal: sd.BandwidthSentLastMinuteTotal,
		BandwidthRecv1sTotal: sd.BandwidthReceivedLastSecondTotal,
		BandwidthRecv1mTotal: sd.BandwidthReceivedLastMinuteTotal,
	}
}

func durationToMsFloat(d time.Duration) float64 {
	return float64(d.Microseconds()) / 1000.0
}

func clonePtr[T any](p *T) *T {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func cloneClientIDPtr(p *protocol.ClientId) *uint16 {
	if p == nil {
		return nil
	}
	v := uint16(*p)
	return &v
}

func cloneDurationSecPtr(p *time.Duration) *int64 {
	if p == nil {
		return nil
	}
	v := int64(p.Seconds())
	return &v
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func channelNameOrID(b *book.Book, cid protocol.ChannelId) string {
	if ch, ok := b.Channel(cid); ok {
		return ch.Name
	}
	return fmt.Sprintf("#%d", cid)
}
