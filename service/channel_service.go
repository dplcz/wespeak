package service

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"ts3client/book"
	"ts3client/protocol"
)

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
