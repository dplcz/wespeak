package service

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"ts3client/book"
	"ts3client/client"
	"ts3client/protocol"
)

// ErrChannelPartiallyUpdated identifies an acknowledged channel change followed
// by a failed permission update; the underlying TS3 error remains available.
var ErrChannelPartiallyUpdated = client.ErrChannelPartiallyUpdated

// ChannelService exposes channel tree snapshots, channel/client detail queries, channel joining,
// and channel view subscriptions via pure JSON DTOs.
type ChannelService struct {
	app *App
}

// GetTree returns a complete deep-copied, TS3-ordered snapshot of channels, visible clients, and groups.
func (s *ChannelService) GetTree(_ context.Context, req GetChannelTreeReq) (ChannelTreeSnapshotDTO, error) {
	sess, err := s.app.requireSession(req.SessionID)
	if err != nil {
		return ChannelTreeSnapshotDTO{}, err
	}
	return s.app.buildChannelTreeSnapshot(sess), nil
}

// GetChannel retrieves a channel by ID, name (or numeric token), or our current channel when unspecified.
func (s *ChannelService) GetChannel(ctx context.Context, req GetChannelReq) (ChannelDetailDTO, error) {
	sess, err := s.app.requireSession(req.SessionID)
	if err != nil {
		return ChannelDetailDTO{}, err
	}
	b := sess.cli.Book()

	var ch *book.Channel
	switch {
	case req.ChannelID != 0:
		var ok bool
		ch, ok = b.Channel(protocol.ChannelId(req.ChannelID))
		if !ok {
			return ChannelDetailDTO{}, newError(ErrCodeNotFound, fmt.Sprintf("channel #%d not found", req.ChannelID), nil)
		}
	case strings.TrimSpace(req.ChannelName) != "":
		var ok bool
		ch, ok = resolveBookChannel(b, req.ChannelName)
		if !ok {
			return ChannelDetailDTO{}, newError(ErrCodeNotFound, fmt.Sprintf("channel %q not found", req.ChannelName), nil)
		}
	default:
		me, ok := b.OwnClient()
		if !ok {
			return ChannelDetailDTO{}, newError(ErrCodeNotFound, "not currently in a channel", nil)
		}
		ch, ok = b.Channel(me.Channel)
		if !ok {
			return ChannelDetailDTO{}, newError(ErrCodeNotFound, fmt.Sprintf("channel #%d not found", me.Channel), nil)
		}
	}

	if req.RefreshDescription {
		fetchCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		if fresh, err := sess.cli.FetchChannelDescription(fetchCtx, ch.Id); err == nil && fresh != nil {
			ch = fresh
		}
		cancel()
	}

	enc, _ := b.IsChannelVoiceEncrypted(ch.Id)
	rawClients := b.ClientsInChannel(ch.Id)
	clients := make([]ClientDTO, len(rawClients))
	for i, cl := range rawClients {
		clients[i] = toClientDTO(cl)
	}

	return ChannelDetailDTO{
		SessionID: sess.id,
		Channel:   toChannelDTO(ch, enc),
		Clients:   clients,
	}, nil
}

// GetClient retrieves a visible client by ID, nickname (or numeric token), or self when unspecified.
func (s *ChannelService) GetClient(ctx context.Context, req GetClientReq) (ClientDetailDTO, error) {
	sess, err := s.app.requireSession(req.SessionID)
	if err != nil {
		return ClientDetailDTO{}, err
	}
	b := sess.cli.Book()

	var cl *book.Client
	switch {
	case req.ClientID != 0:
		var ok bool
		cl, ok = b.Client(protocol.ClientId(req.ClientID))
		if !ok {
			return ClientDetailDTO{}, newError(ErrCodeNotFound, fmt.Sprintf("client #%d not found", req.ClientID), nil)
		}
	case strings.TrimSpace(req.ClientName) != "":
		var ok bool
		cl, ok = resolveBookClient(b, req.ClientName)
		if !ok {
			return ClientDetailDTO{}, newError(ErrCodeNotFound, fmt.Sprintf("client %q not found", req.ClientName), nil)
		}
	default:
		var ok bool
		cl, ok = b.OwnClient()
		if !ok {
			return ClientDetailDTO{}, newError(ErrCodeNotFound, "own client not yet in view", nil)
		}
	}

	doVars := req.RefreshVariables && (cl.OptionalData == nil || shouldRefreshClientVars(sess, uint16(cl.Id), max(15*time.Second, s.app.serverStatsTTL)))
	doConn := req.RefreshConnectionInfo && shouldRefreshClientConn(sess, uint16(cl.Id), s.app.serverStatsTTL)
	if doVars || doConn {
		var wg sync.WaitGroup
		if doVars {
			wg.Add(1)
			go func() {
				defer wg.Done()
				fetchCtx, cancel := context.WithTimeout(ctx, 1200*time.Millisecond)
				defer cancel()
				_, _ = sess.cli.FetchClientVariables(fetchCtx, cl.Id)
			}()
		}
		if doConn {
			wg.Add(1)
			go func() {
				defer wg.Done()
				fetchCtx, cancel := context.WithTimeout(ctx, 1200*time.Millisecond)
				defer cancel()
				_, _ = sess.cli.FetchClientConnectionInfo(fetchCtx, cl.Id)
			}()
		}
		wg.Wait()
		if fresh, ok := b.Client(cl.Id); ok {
			cl = fresh
		}
	}

	return ClientDetailDTO{
		SessionID:       sess.id,
		Client:          toClientDTO(cl),
		ChannelName:     channelNameOrID(b, cl.Channel),
		ConnectionStats: toServerClientStatsDTO(cl.ConnectionData),
	}, nil
}

// Join moves our client into a channel identified by ChannelID or ChannelName.
func (s *ChannelService) Join(ctx context.Context, req JoinChannelReq) (JoinChannelResp, error) {
	sess, err := s.app.requireSession(req.SessionID)
	if err != nil {
		return JoinChannelResp{}, err
	}
	b := sess.cli.Book()

	var targetID protocol.ChannelId
	switch {
	case req.ChannelID != 0:
		targetID = protocol.ChannelId(req.ChannelID)
	case strings.TrimSpace(req.ChannelName) != "":
		ch, ok := resolveBookChannel(b, req.ChannelName)
		if !ok {
			return JoinChannelResp{}, newError(ErrCodeNotFound, fmt.Sprintf("channel %q not found", req.ChannelName), nil)
		}
		targetID = ch.Id
	default:
		return JoinChannelResp{}, invalidArg("channelId or channelName is required")
	}

	if err := sess.cli.JoinChannel(ctx, targetID, req.Password); err != nil {
		return JoinChannelResp{}, mapError(err)
	}

	enc, _ := b.IsChannelVoiceEncrypted(targetID)
	if ch, ok := b.Channel(targetID); ok {
		return JoinChannelResp{
			SessionID: sess.id,
			Channel:   toChannelDTO(ch, enc),
		}, nil
	}
	return JoinChannelResp{
		SessionID: sess.id,
		Channel: ChannelDTO{
			ID:             uint64(targetID),
			VoiceEncrypted: enc,
		},
	}, nil
}

// Subscribe subscribes to a single channel or all channels when All is true (or target omitted).
func (s *ChannelService) Subscribe(ctx context.Context, req SubscribeChannelReq) (SubscribeChannelResp, error) {
	sess, err := s.app.requireSession(req.SessionID)
	if err != nil {
		return SubscribeChannelResp{}, err
	}
	if req.All || (req.ChannelID == 0 && strings.TrimSpace(req.ChannelName) == "") {
		if err := sess.cli.SubscribeAll(ctx); err != nil {
			return SubscribeChannelResp{}, mapError(err)
		}
		return SubscribeChannelResp{OK: true, All: true}, nil
	}

	b := sess.cli.Book()
	var targetID protocol.ChannelId
	var targetName string
	if req.ChannelID != 0 {
		targetID = protocol.ChannelId(req.ChannelID)
		if ch, ok := b.Channel(targetID); ok {
			targetName = ch.Name
		}
	} else {
		ch, ok := resolveBookChannel(b, req.ChannelName)
		if !ok {
			return SubscribeChannelResp{}, newError(ErrCodeNotFound, fmt.Sprintf("channel %q not found", req.ChannelName), nil)
		}
		targetID = ch.Id
		targetName = ch.Name
	}

	if err := sess.cli.SubscribeChannel(ctx, targetID); err != nil {
		return SubscribeChannelResp{}, mapError(err)
	}
	return SubscribeChannelResp{
		OK:          true,
		All:         false,
		ChannelID:   uint64(targetID),
		ChannelName: targetName,
	}, nil
}

// Unsubscribe unsubscribes from a single channel or all channels when All is true.
func (s *ChannelService) Unsubscribe(ctx context.Context, req UnsubscribeChannelReq) (SubscribeChannelResp, error) {
	sess, err := s.app.requireSession(req.SessionID)
	if err != nil {
		return SubscribeChannelResp{}, err
	}
	if req.All {
		if err := sess.cli.UnsubscribeAll(ctx); err != nil {
			return SubscribeChannelResp{}, mapError(err)
		}
		return SubscribeChannelResp{OK: true, All: true}, nil
	}
	if req.ChannelID == 0 && strings.TrimSpace(req.ChannelName) == "" {
		return SubscribeChannelResp{}, invalidArg("channelId, channelName, or all=true is required")
	}

	b := sess.cli.Book()
	var targetID protocol.ChannelId
	var targetName string
	if req.ChannelID != 0 {
		targetID = protocol.ChannelId(req.ChannelID)
		if ch, ok := b.Channel(targetID); ok {
			targetName = ch.Name
		}
	} else {
		ch, ok := resolveBookChannel(b, req.ChannelName)
		if !ok {
			return SubscribeChannelResp{}, newError(ErrCodeNotFound, fmt.Sprintf("channel %q not found", req.ChannelName), nil)
		}
		targetID = ch.Id
		targetName = ch.Name
	}

	if err := sess.cli.UnsubscribeChannel(ctx, targetID); err != nil {
		return SubscribeChannelResp{}, mapError(err)
	}
	return SubscribeChannelResp{
		OK:          true,
		All:         false,
		ChannelID:   uint64(targetID),
		ChannelName: targetName,
	}, nil
}

// KickClient kicks a visible client from their current channel or from the server.
func (s *ChannelService) KickClient(ctx context.Context, req KickClientReq) (AckResp, error) {
	sess, err := s.app.requireSession(req.SessionID)
	if err != nil {
		return AckResp{}, err
	}
	targetID, err := resolveAdminClientID(sess.cli.Book(), req.TargetClientID, req.TargetClientName)
	if err != nil {
		return AckResp{}, err
	}
	switch strings.ToLower(strings.TrimSpace(req.Scope)) {
	case "channel":
		err = sess.cli.KickClientFromChannel(ctx, targetID, req.Reason)
	case "server":
		err = sess.cli.KickClientFromServer(ctx, targetID, req.Reason)
	default:
		return AckResp{}, invalidArg("scope must be %q or %q", "channel", "server")
	}
	if err != nil {
		return AckResp{}, mapError(err)
	}
	return AckResp{OK: true}, nil
}

// BanClient bans a visible client from the server (DurationSec <= 0 for permanent ban).
func (s *ChannelService) BanClient(ctx context.Context, req BanClientReq) (AckResp, error) {
	sess, err := s.app.requireSession(req.SessionID)
	if err != nil {
		return AckResp{}, err
	}
	targetID, err := resolveAdminClientID(sess.cli.Book(), req.TargetClientID, req.TargetClientName)
	if err != nil {
		return AckResp{}, err
	}
	if req.DurationSec < 0 {
		return AckResp{}, invalidArg("durationSec cannot be negative")
	}
	if err := sess.cli.BanClient(ctx, targetID, req.DurationSec, req.Reason); err != nil {
		return AckResp{}, mapError(err)
	}
	return AckResp{OK: true}, nil
}

// MoveClient moves a visible client to the specified channel.
func (s *ChannelService) MoveClient(ctx context.Context, req MoveClientReq) (AckResp, error) {
	sess, err := s.app.requireSession(req.SessionID)
	if err != nil {
		return AckResp{}, err
	}
	b := sess.cli.Book()
	targetID, err := resolveAdminClientID(b, req.TargetClientID, req.TargetClientName)
	if err != nil {
		return AckResp{}, err
	}
	chID, err := resolveAdminChannelID(b, req.ChannelID, req.ChannelName)
	if err != nil {
		return AckResp{}, err
	}
	if err := sess.cli.MoveClient(ctx, targetID, chID, req.Password); err != nil {
		return AckResp{}, mapError(err)
	}
	return AckResp{OK: true}, nil
}

// SetClientTalkPower grants or revokes channel talk power for a visible client.
func (s *ChannelService) SetClientTalkPower(ctx context.Context, req SetClientTalkPowerReq) (AckResp, error) {
	sess, err := s.app.requireSession(req.SessionID)
	if err != nil {
		return AckResp{}, err
	}
	targetID, err := resolveAdminClientID(sess.cli.Book(), req.TargetClientID, req.TargetClientName)
	if err != nil {
		return AckResp{}, err
	}
	if err := sess.cli.SetClientTalkPowerGranted(ctx, targetID, req.Granted); err != nil {
		return AckResp{}, mapError(err)
	}
	return AckResp{OK: true}, nil
}

// AddClientToServerGroup adds a client (by DB ID or visible client ID/name) to a server group.
func (s *ChannelService) AddClientToServerGroup(ctx context.Context, req SetClientServerGroupReq) (AckResp, error) {
	if req.ServerGroupID == 0 {
		return AckResp{}, invalidArg("serverGroupId is required")
	}
	sess, err := s.app.requireSession(req.SessionID)
	if err != nil {
		return AckResp{}, err
	}
	dbID, _, err := resolveAdminClientDBID(sess.cli.Book(), req.ClientDatabaseID, req.TargetClientID, req.TargetClientName)
	if err != nil {
		return AckResp{}, err
	}
	if err := sess.cli.AddClientToServerGroup(ctx, protocol.ServerGroupId(req.ServerGroupID), dbID); err != nil {
		return AckResp{}, mapError(err)
	}
	return AckResp{OK: true}, nil
}

// RemoveClientFromServerGroup removes a client (by DB ID or visible client ID/name) from a server group.
func (s *ChannelService) RemoveClientFromServerGroup(ctx context.Context, req SetClientServerGroupReq) (AckResp, error) {
	if req.ServerGroupID == 0 {
		return AckResp{}, invalidArg("serverGroupId is required")
	}
	sess, err := s.app.requireSession(req.SessionID)
	if err != nil {
		return AckResp{}, err
	}
	dbID, _, err := resolveAdminClientDBID(sess.cli.Book(), req.ClientDatabaseID, req.TargetClientID, req.TargetClientName)
	if err != nil {
		return AckResp{}, err
	}
	if err := sess.cli.RemoveClientFromServerGroup(ctx, protocol.ServerGroupId(req.ServerGroupID), dbID); err != nil {
		return AckResp{}, mapError(err)
	}
	return AckResp{OK: true}, nil
}

// SetClientChannelGroup assigns a client's channel group in ChannelID (defaults to the client's current channel).
func (s *ChannelService) SetClientChannelGroup(ctx context.Context, req SetClientChannelGroupReq) (AckResp, error) {
	if req.ChannelGroupID == 0 {
		return AckResp{}, invalidArg("channelGroupId is required")
	}
	sess, err := s.app.requireSession(req.SessionID)
	if err != nil {
		return AckResp{}, err
	}
	b := sess.cli.Book()
	dbID, cl, err := resolveAdminClientDBID(b, req.ClientDatabaseID, req.TargetClientID, req.TargetClientName)
	if err != nil {
		return AckResp{}, err
	}
	chID := protocol.ChannelId(req.ChannelID)
	if chID == 0 && cl != nil {
		chID = cl.Channel
	}
	if chID == 0 {
		return AckResp{}, invalidArg("channelId is required when target client channel is unknown")
	}
	if err := sess.cli.SetClientChannelGroup(ctx, protocol.ChannelGroupId(req.ChannelGroupID), chID, dbID); err != nil {
		return AckResp{}, mapError(err)
	}
	return AckResp{OK: true}, nil
}

func resolveAdminClientDBID(b *book.Book, dbID uint64, clID uint16, name string) (protocol.ClientDbId, *book.Client, error) {
	if dbID != 0 {
		var cl *book.Client
		if clID != 0 {
			cl, _ = b.Client(protocol.ClientId(clID))
		}
		return protocol.ClientDbId(dbID), cl, nil
	}
	targetID, err := resolveAdminClientID(b, clID, name)
	if err != nil {
		return 0, nil, err
	}
	cl, ok := b.Client(targetID)
	if !ok {
		return 0, nil, newError(ErrCodeNotFound, fmt.Sprintf("client #%d not found", targetID), nil)
	}
	if cl.DatabaseId == 0 {
		return 0, nil, newError(ErrCodeNotFound, fmt.Sprintf("client #%d database ID is unavailable", targetID), nil)
	}
	return cl.DatabaseId, cl, nil
}

// CreateChannel creates a new channel or sub-channel.
func (s *ChannelService) CreateChannel(ctx context.Context, req CreateChannelReq) (AckResp, error) {
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return AckResp{}, invalidArg("channel name is required")
	}
	sess, err := s.app.requireSession(req.SessionID)
	if err != nil {
		return AckResp{}, err
	}
	chType := strings.TrimSpace(req.ChannelType)
	if chType == "" {
		chType = "permanent"
	}
	chType, err = normalizeChannelType(chType)
	if err != nil {
		return AckResp{}, err
	}
	codec := protocol.CodecOpusVoice
	if strings.TrimSpace(req.Codec) != "" {
		codec, err = parseCodecName(req.Codec)
		if err != nil {
			return AckResp{}, err
		}
	}
	quality := uint8(6)
	if req.CodecQuality != nil {
		if *req.CodecQuality > 10 {
			return AckResp{}, invalidArg("codecQuality must be between 0 and 10")
		}
		quality = *req.CodecQuality
	}
	params := client.ChannelParams{
		Name:                 &name,
		ChannelType:          &chType,
		Codec:                &codec,
		CodecQuality:         &quality,
		MaxClients:           req.MaxClients,
		IconID:               req.IconID,
		NeededTalkPower:      req.NeededTalkPower,
		NeededSubscribePower: req.NeededSubscribePower,
		IsDefault:            req.IsDefault,
		PhoneticName:         req.PhoneticName,
		MaxFamilyClients:     req.MaxFamilyClients,
		IsUnencrypted:        req.IsUnencrypted,
		DeleteDelaySec:       req.DeleteDelaySec,
	}
	if req.ParentID != 0 {
		pid := protocol.ChannelId(req.ParentID)
		params.ParentID = &pid
	}
	if req.Topic != "" {
		t := req.Topic
		params.Topic = &t
	}
	if req.Description != "" {
		d := req.Description
		params.Description = &d
	}
	if req.Password != "" {
		pw := req.Password
		params.Password = &pw
	}
	if err := params.ValidateAdvanced(); err != nil {
		return AckResp{}, invalidArg("%s", err)
	}
	if err := sess.cli.CreateChannel(ctx, params); err != nil {
		return AckResp{}, mapError(err)
	}
	return AckResp{OK: true}, nil
}

// EditChannel updates specified fields on an existing channel.
func (s *ChannelService) EditChannel(ctx context.Context, req EditChannelReq) (AckResp, error) {
	if req.ChannelID == 0 {
		return AckResp{}, invalidArg("channelId is required")
	}
	sess, err := s.app.requireSession(req.SessionID)
	if err != nil {
		return AckResp{}, err
	}
	var params client.ChannelParams
	if req.Name != nil {
		trimmed := strings.TrimSpace(*req.Name)
		if trimmed == "" {
			return AckResp{}, invalidArg("channel name cannot be empty")
		}
		params.Name = &trimmed
	}
	params.Topic = req.Topic
	params.Description = req.Description
	params.Password = req.Password
	params.MaxClients = req.MaxClients
	params.IconID = req.IconID
	params.NeededTalkPower = req.NeededTalkPower
	params.NeededSubscribePower = req.NeededSubscribePower
	params.IsDefault = req.IsDefault
	params.PhoneticName = req.PhoneticName
	params.MaxFamilyClients = req.MaxFamilyClients
	params.IsUnencrypted = req.IsUnencrypted
	params.DeleteDelaySec = req.DeleteDelaySec
	if req.ChannelType != nil {
		chType, err := normalizeChannelType(*req.ChannelType)
		if err != nil {
			return AckResp{}, err
		}
		params.ChannelType = &chType
	}
	if req.Codec != nil {
		codec, err := parseCodecName(*req.Codec)
		if err != nil {
			return AckResp{}, err
		}
		params.Codec = &codec
	}
	if req.CodecQuality != nil {
		if *req.CodecQuality > 10 {
			return AckResp{}, invalidArg("codecQuality must be between 0 and 10")
		}
		params.CodecQuality = req.CodecQuality
	}
	if params == (client.ChannelParams{}) {
		return AckResp{}, invalidArg("at least one channel property must be specified")
	}
	if err := params.ValidateAdvanced(); err != nil {
		return AckResp{}, invalidArg("%s", err)
	}
	if err := sess.cli.EditChannel(ctx, protocol.ChannelId(req.ChannelID), params); err != nil {
		return AckResp{}, mapError(err)
	}
	return AckResp{OK: true}, nil
}

// DeleteChannel deletes an existing channel by ID or name.
func (s *ChannelService) DeleteChannel(ctx context.Context, req DeleteChannelReq) (AckResp, error) {
	sess, err := s.app.requireSession(req.SessionID)
	if err != nil {
		return AckResp{}, err
	}
	chID, err := resolveAdminChannelID(sess.cli.Book(), req.ChannelID, req.ChannelName)
	if err != nil {
		return AckResp{}, err
	}
	if err := sess.cli.DeleteChannel(ctx, chID, req.Force); err != nil {
		return AckResp{}, mapError(err)
	}
	return AckResp{OK: true}, nil
}

// MoveChannel reparents and/or reorders an existing channel.
func (s *ChannelService) MoveChannel(ctx context.Context, req MoveChannelReq) (AckResp, error) {
	if req.ChannelID == 0 {
		return AckResp{}, invalidArg("channelId is required")
	}
	if req.ChannelID == req.ParentID {
		return AckResp{}, invalidArg("cannot move channel into itself")
	}
	sess, err := s.app.requireSession(req.SessionID)
	if err != nil {
		return AckResp{}, err
	}
	if req.ParentID != 0 {
		b := sess.cli.Book()
		seen := map[protocol.ChannelId]bool{protocol.ChannelId(req.ChannelID): true}
		cur := protocol.ChannelId(req.ParentID)
		for cur != 0 {
			if seen[cur] {
				return AckResp{}, invalidArg("cannot move channel into its own descendant")
			}
			seen[cur] = true
			ch, ok := b.Channel(cur)
			if !ok {
				break
			}
			cur = ch.Parent
		}
	}
	if err := sess.cli.MoveChannel(ctx, protocol.ChannelId(req.ChannelID), protocol.ChannelId(req.ParentID), protocol.ChannelId(req.OrderID)); err != nil {
		return AckResp{}, mapError(err)
	}
	return AckResp{OK: true}, nil
}

func resolveAdminClientID(b *book.Book, id uint16, name string) (protocol.ClientId, error) {
	if id != 0 {
		return protocol.ClientId(id), nil
	}
	if strings.TrimSpace(name) == "" {
		return 0, invalidArg("targetClientId or targetClientName is required")
	}
	cl, ok := resolveBookClient(b, name)
	if !ok {
		return 0, newError(ErrCodeNotFound, fmt.Sprintf("client %q not found", name), nil)
	}
	return cl.Id, nil
}

func resolveAdminChannelID(b *book.Book, id uint64, name string) (protocol.ChannelId, error) {
	if id != 0 {
		return protocol.ChannelId(id), nil
	}
	if strings.TrimSpace(name) == "" {
		return 0, invalidArg("channelId or channelName is required")
	}
	ch, ok := resolveBookChannel(b, name)
	if !ok {
		return 0, newError(ErrCodeNotFound, fmt.Sprintf("channel %q not found", name), nil)
	}
	return ch.Id, nil
}

func normalizeChannelType(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "permanent":
		return "permanent", nil
	case "semipermanent", "semi_permanent", "semi-permanent":
		return "semipermanent", nil
	case "temporary":
		return "temporary", nil
	default:
		return "", invalidArg("channelType must be permanent, semipermanent, or temporary")
	}
}

func parseCodecName(raw string) (protocol.Codec, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "opus_voice", "voice":
		return protocol.CodecOpusVoice, nil
	case "opus_music", "music":
		return protocol.CodecOpusMusic, nil
	default:
		return 0, invalidArg("codec must be opus_voice or opus_music")
	}
}
