package service

import (
	"context"
	"fmt"
	"strings"

	"ts3client/protocol"
)

// ChatService provides server, channel, private text messaging and client poke operations.
type ChatService struct {
	app *App
}

// SendServerMessage broadcasts a text message to virtual server chat.
func (s *ChatService) SendServerMessage(ctx context.Context, req SendServerMessageReq) (AckResp, error) {
	if req.Message == "" {
		return AckResp{}, invalidArg("message is required")
	}
	sess, err := s.app.requireSession(req.SessionID)
	if err != nil {
		return AckResp{}, err
	}
	if err := sess.cli.SendServerMessage(ctx, req.Message); err != nil {
		return AckResp{}, mapError(err)
	}
	return AckResp{OK: true}, nil
}

// SendChannelMessage sends a text message to our current channel chat.
func (s *ChatService) SendChannelMessage(ctx context.Context, req SendChannelMessageReq) (AckResp, error) {
	if req.Message == "" {
		return AckResp{}, invalidArg("message is required")
	}
	sess, err := s.app.requireSession(req.SessionID)
	if err != nil {
		return AckResp{}, err
	}
	if err := sess.cli.SendChannelMessage(ctx, req.Message); err != nil {
		return AckResp{}, mapError(err)
	}
	return AckResp{OK: true}, nil
}

// SendPrivateMessage sends a direct text message to a visible client by ID or nickname.
func (s *ChatService) SendPrivateMessage(ctx context.Context, req SendPrivateMessageReq) (AckResp, error) {
	if req.Message == "" {
		return AckResp{}, invalidArg("message is required")
	}
	sess, err := s.app.requireSession(req.SessionID)
	if err != nil {
		return AckResp{}, err
	}
	targetID, err := resolveTargetClientID(sess, req.TargetClientID, req.TargetClientName)
	if err != nil {
		return AckResp{}, err
	}
	if err := sess.cli.SendPrivateMessage(ctx, targetID, req.Message); err != nil {
		return AckResp{}, mapError(err)
	}
	return AckResp{OK: true}, nil
}

// PokeClient sends a poke alert with an optional message to a visible client by ID or nickname.
func (s *ChatService) PokeClient(ctx context.Context, req PokeClientReq) (AckResp, error) {
	sess, err := s.app.requireSession(req.SessionID)
	if err != nil {
		return AckResp{}, err
	}
	targetID, err := resolveTargetClientID(sess, req.TargetClientID, req.TargetClientName)
	if err != nil {
		return AckResp{}, err
	}
	if err := sess.cli.PokeClient(ctx, targetID, req.Message); err != nil {
		return AckResp{}, mapError(err)
	}
	return AckResp{OK: true}, nil
}

func resolveTargetClientID(sess *activeSession, clientID uint16, clientName string) (protocol.ClientId, error) {
	if clientID != 0 {
		return protocol.ClientId(clientID), nil
	}
	tok := strings.TrimSpace(clientName)
	if tok == "" {
		return 0, invalidArg("targetClientId or targetClientName is required")
	}
	cl, ok := resolveBookClient(sess.cli.Book(), tok)
	if !ok {
		return 0, newError(ErrCodeNotFound, fmt.Sprintf("client %q not found", tok), nil)
	}
	return cl.Id, nil
}
