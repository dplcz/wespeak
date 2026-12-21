package client

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"ts3client/book"
	"ts3client/internal/crypto"
	"ts3client/protocol"
)

// --- State Inspection ---

// Book returns the concurrency-safe synchronized server state tree.
func (c *Client) Book() *book.Book { return c.book }

// State returns the current ConnectionState.
func (c *Client) State() ConnectionState {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.state
}

// OwnClientID returns our client ID on the server.
func (c *Client) OwnClientID() protocol.ClientId { return c.book.OwnClientID() }

// Server returns a deep copy of the current Server state.
func (c *Client) Server() book.Server { return c.book.Server() }

// ChannelTree returns a deep-copied, properly ordered snapshot of the channel hierarchy and clients.
func (c *Client) ChannelTree() []*book.ChannelNode { return c.book.ChannelTree() }

// IsCurrentChannelVoiceEncrypted reports whether voice packets in our current channel must be encrypted.
func (c *Client) IsCurrentChannelVoiceEncrypted() bool {
	me, ok := c.book.OwnClient()
	if !ok {
		return false
	}
	enc, _ := c.book.IsChannelVoiceEncrypted(me.Channel)
	return enc
}

// PingRTT returns the latest measured UDP Ping/Pong RTT, or 0 if not connected.
func (c *Client) PingRTT() time.Duration {
	c.mu.Lock()
	tr := c.tr
	c.mu.Unlock()
	if tr == nil {
		return 0
	}
	return tr.PingRTT()
}

// Identity returns the P-256 identity used for this client session.
func (c *Client) Identity() *crypto.Identity {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.identity
}

// --- Low-level escape hatch ---

// SendMessage sends a typed C2S message without waiting for a return_code error response.
func (c *Client) SendMessage(msg protocol.C2SMessage) error {
	tr, err := c.activeTransport()
	if err != nil {
		return err
	}
	return tr.SendMessage(msg)
}

// SendMessageAndWait sends a typed C2S message with a return_code and waits for the server error acknowledgement.
func (c *Client) SendMessageAndWait(ctx context.Context, msg protocol.C2SMessage) error {
	tr, err := c.activeTransport()
	if err != nil {
		return err
	}
	return tr.SendMessageAndWait(ctx, msg)
}

// --- Channel & View Operations ---

// JoinChannel moves our own client into channelID. A non-empty plaintext password is automatically
// hashed via base64(sha1(password)) per ts3protocol.md §4.4.
func (c *Client) JoinChannel(ctx context.Context, channelID protocol.ChannelId, password string) error {
	ownID := c.book.OwnClientID()
	if ownID == 0 {
		return ErrNotConnected
	}
	msg := &protocol.ClientMove{
		ClientId:  ownID,
		ChannelId: channelID,
	}
	if password != "" {
		hashed := crypto.HashPassword(password)
		msg.ChannelPassword = &hashed
	}
	if err := c.SendMessageAndWait(ctx, msg); err != nil {
		return err
	}
	c.mu.Lock()
	if c.channelPasswords == nil {
		c.channelPasswords = make(map[protocol.ChannelId]string)
	}
	if password != "" {
		c.channelPasswords[channelID] = password
	} else {
		delete(c.channelPasswords, channelID)
	}
	c.mu.Unlock()
	return nil
}

// JoinChannelByName resolves channelName in Book (exact or case-insensitive) and joins it.
func (c *Client) JoinChannelByName(ctx context.Context, channelName, password string) (*book.Channel, error) {
	ch, ok := c.book.ChannelByName(channelName)
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrChannelNotFound, channelName)
	}
	if err := c.JoinChannel(ctx, ch.Id, password); err != nil {
		return nil, err
	}
	return ch, nil
}

// SubscribeChannel subscribes to a single channel so its clients enter our view.
func (c *Client) SubscribeChannel(ctx context.Context, channelID protocol.ChannelId) error {
	return c.SendMessageAndWait(ctx, &protocol.ChannelSubscribe{
		ChannelId: channelID,
	})
}

// SubscribeAll subscribes to all channels permitted by our permissions.
func (c *Client) SubscribeAll(ctx context.Context) error {
	return c.SendMessageAndWait(ctx, &protocol.ChannelSubscribeAll{})
}

// UnsubscribeChannel unsubscribes from a single channel.
func (c *Client) UnsubscribeChannel(ctx context.Context, channelID protocol.ChannelId) error {
	return c.SendMessageAndWait(ctx, &protocol.ChannelUnsubscribe{
		ChannelId: channelID,
	})
}

// UnsubscribeAll unsubscribes from all channels (other than our current channel).
func (c *Client) UnsubscribeAll(ctx context.Context) error {
	return c.SendMessageAndWait(ctx, &protocol.ChannelUnsubscribeAll{})
}

// --- Chat & Interactions ---

// SendServerMessage broadcasts a text message to the virtual server chat.
func (c *Client) SendServerMessage(ctx context.Context, message string) error {
	return c.SendMessageAndWait(ctx, &protocol.SendTextMessage{
		Target:  protocol.TextMessageTargetModeServer,
		Message: message,
	})
}

// SendChannelMessage sends a text message to our current channel chat.
func (c *Client) SendChannelMessage(ctx context.Context, message string) error {
	return c.SendMessageAndWait(ctx, &protocol.SendTextMessage{
		Target:  protocol.TextMessageTargetModeChannel,
		Message: message,
	})
}

// SendPrivateMessage sends a direct text message to targetClientID.
func (c *Client) SendPrivateMessage(ctx context.Context, targetClientID protocol.ClientId, message string) error {
	return c.SendMessageAndWait(ctx, &protocol.SendTextMessage{
		Target:         protocol.TextMessageTargetModeClient,
		TargetClientId: protocol.Ptr(targetClientID),
		Message:        message,
	})
}

// PokeClient sends a poke alert with message to targetClientID.
func (c *Client) PokeClient(ctx context.Context, targetClientID protocol.ClientId, message string) error {
	return c.SendMessageAndWait(ctx, &protocol.ClientPokeRequest{
		ClientId: targetClientID,
		Message:  message,
	})
}

// UsePrivilegeKey redeems a privilege key (token) on the active virtual server.
// Sends tokenuse first for broad TS3 2.x/3.x compatibility and falls back to
// privilegekeyuse if the server reports ErrCommandNotFound.
func (c *Client) UsePrivilegeKey(ctx context.Context, token string) error {
	key := strings.TrimSpace(token)
	if key == "" {
		return fmt.Errorf("client: privilege key is empty")
	}
	err := c.SendMessageAndWait(ctx, &protocol.TokenUse{Token: key})
	var tsErr *protocol.TS3Error
	if errors.As(err, &tsErr) && tsErr.Code == protocol.ErrCommandNotFound {
		return c.SendMessageAndWait(ctx, &protocol.PrivilegeKeyUse{Token: key})
	}
	return err
}

// --- Own Client Profile & State ---

// SetNickname changes our nickname on the server.
func (c *Client) SetNickname(ctx context.Context, nickname string) error {
	return c.SendMessageAndWait(ctx, &protocol.ClientUpdate{
		Name: protocol.Ptr(nickname),
	})
}

// SetAway updates our away flag and away message (clears away message when away is false).
func (c *Client) SetAway(ctx context.Context, away bool, message string) error {
	if !away {
		message = ""
	}
	return c.SendMessageAndWait(ctx, &protocol.ClientUpdate{
		IsAway:      protocol.Ptr(away),
		AwayMessage: protocol.Ptr(message),
	})
}

// SetInputMuted toggles our microphone mute status (syncs local voice TX and server clientupdate).
func (c *Client) SetInputMuted(ctx context.Context, muted bool) error {
	prev := false
	if c.voice != nil {
		prev = c.voice.Status().InputMuted
		if muted {
			c.voice.SetInputMuted(true)
		}
	}
	if err := c.SendMessageAndWait(ctx, &protocol.ClientUpdate{
		InputMuted: protocol.Ptr(muted),
	}); err != nil {
		if c.voice != nil && muted {
			c.voice.SetInputMuted(prev)
		}
		return err
	}
	if c.voice != nil {
		c.voice.SetInputMuted(muted)
	}
	return nil
}

// SetOutputMuted toggles our speaker/headphone mute (deafen) status.
// Per official TS3 semantics, OutputMuted locally silences playback and blocks TX transmission
// without modifying the server's client_input_muted flag.
func (c *Client) SetOutputMuted(ctx context.Context, muted bool) error {
	prev := false
	if c.voice != nil {
		prev = c.voice.Status().OutputMuted
		if muted {
			c.voice.SetOutputMuted(true)
		}
	}
	if err := c.SendMessageAndWait(ctx, &protocol.ClientUpdate{
		OutputMuted: protocol.Ptr(muted),
	}); err != nil {
		if c.voice != nil && muted {
			c.voice.SetOutputMuted(prev)
		}
		return err
	}
	if c.voice != nil {
		c.voice.SetOutputMuted(muted)
	}
	return nil
}

// SetAudioHardware reports both client_input_hardware and client_output_hardware in one clientupdate.
func (c *Client) SetAudioHardware(ctx context.Context, inputEnabled, outputEnabled bool) error {
	return c.SendMessageAndWait(ctx, &protocol.ClientUpdate{
		InputHardwareEnabled:  protocol.Ptr(inputEnabled),
		OutputHardwareEnabled: protocol.Ptr(outputEnabled),
	})
}

// SetInputHardware reports whether our audio capture hardware is enabled.
func (c *Client) SetInputHardware(ctx context.Context, enabled bool) error {
	return c.SendMessageAndWait(ctx, &protocol.ClientUpdate{
		InputHardwareEnabled: protocol.Ptr(enabled),
	})
}

// SetOutputHardware reports whether our audio playback hardware is enabled.
func (c *Client) SetOutputHardware(ctx context.Context, enabled bool) error {
	return c.SendMessageAndWait(ctx, &protocol.ClientUpdate{
		OutputHardwareEnabled: protocol.Ptr(enabled),
	})
}

// SetDescription updates our own client description (via clientedit clid=<own>).
func (c *Client) SetDescription(ctx context.Context, description string) error {
	ownID := c.book.OwnClientID()
	if ownID == 0 {
		return ErrNotConnected
	}
	return c.SendMessageAndWait(ctx, &protocol.ClientEdit{
		ClientId:    ownID,
		Description: protocol.Ptr(description),
	})
}

// RequestTalkPower requests (request=true) or cancels (request=false) talk power in a moderated channel.
func (c *Client) RequestTalkPower(ctx context.Context, request bool, message string) error {
	if !request {
		message = ""
	}
	return c.SendMessageAndWait(ctx, &protocol.ClientUpdate{
		TalkPowerRequest:        protocol.Ptr(request),
		TalkPowerRequestMessage: protocol.Ptr(message),
	})
}

// --- On-demand Optional / Connection Data Requests ---

// RequestChannelDescription fetches OptionalChannelData.Description via CommandLow notifychanneledited.
func (c *Client) RequestChannelDescription(ctx context.Context, channelID protocol.ChannelId) error {
	return c.SendMessageAndWait(ctx, &protocol.ChannelDescriptionRequest{
		ChannelId: channelID,
	})
}

// RequestServerVariables fetches OptionalServerData via notifyserverupdated.
func (c *Client) RequestServerVariables(ctx context.Context) error {
	return c.SendMessageAndWait(ctx, &protocol.ServerVariablesRequest{})
}

// RequestServerConnectionInfo fetches ConnectionServerData via notifyserverconnectioninfo.
func (c *Client) RequestServerConnectionInfo(ctx context.Context) error {
	return c.SendMessageAndWait(ctx, &protocol.ServerConnectionInfoRequest{})
}

// RequestClientVariables fetches OptionalClientData for clientID via notifyclientupdated.
func (c *Client) RequestClientVariables(ctx context.Context, clientID protocol.ClientId) error {
	return c.SendMessageAndWait(ctx, &protocol.ClientVariablesRequest{
		ClientId: clientID,
	})
}

// RequestClientConnectionInfo fetches ConnectionClientData for clientID via notifyconnectioninfo.
func (c *Client) RequestClientConnectionInfo(ctx context.Context, clientID protocol.ClientId) error {
	return c.SendMessageAndWait(ctx, &protocol.ClientConnectionInfoRequest{
		ClientId: clientID,
	})
}

const defaultNotifyFetchWait = 1500 * time.Millisecond

func (c *Client) registerNotifyWaiter(key notifyKey) (chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	c.notifyMu.Lock()
	if c.notifyClosed {
		c.notifyMu.Unlock()
		close(ch)
		return ch, func() {}
	}
	c.notifyWaiters[key] = append(c.notifyWaiters[key], ch)
	c.notifyMu.Unlock()

	cancel := func() {
		c.notifyMu.Lock()
		list := c.notifyWaiters[key]
		for i, item := range list {
			if item == ch {
				list = append(list[:i], list[i+1:]...)
				break
			}
		}
		if len(list) == 0 {
			delete(c.notifyWaiters, key)
		} else {
			c.notifyWaiters[key] = list
		}
		c.notifyMu.Unlock()
	}
	return ch, cancel
}

func (c *Client) signalNotify(key notifyKey) {
	c.notifyMu.Lock()
	list := c.notifyWaiters[key]
	delete(c.notifyWaiters, key)
	c.notifyMu.Unlock()
	for _, ch := range list {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

func (c *Client) failAllNotifyWaiters() {
	c.notifyMu.Lock()
	if !c.notifyClosed {
		c.notifyClosed = true
		for k, list := range c.notifyWaiters {
			for _, ch := range list {
				close(ch)
			}
			delete(c.notifyWaiters, k)
		}
	}
	c.notifyMu.Unlock()
}

func (c *Client) waitNotify(ctx context.Context, ch <-chan struct{}) {
	waitDur := defaultNotifyFetchWait
	if deadline, ok := ctx.Deadline(); ok {
		if rem := time.Until(deadline); rem < waitDur {
			waitDur = rem
		}
	}
	if waitDur <= 0 {
		return
	}
	timer := time.NewTimer(waitDur)
	defer timer.Stop()
	select {
	case <-ch:
	case <-timer.C:
	case <-ctx.Done():
	case <-c.stopCh:
	}
}

// FetchClientConnectionInfo requests ConnectionClientData for clientID and waits briefly for the
// asynchronous notifyconnectioninfo notification to update Book before returning a deep copy.
func (c *Client) FetchClientConnectionInfo(ctx context.Context, clientID protocol.ClientId) (*book.ConnectionClientData, error) {
	waitCh, cleanup := c.registerNotifyWaiter(notifyKey{kind: "client_conn", id: uint64(clientID)})
	defer cleanup()
	if err := c.RequestClientConnectionInfo(ctx, clientID); err != nil {
		return nil, err
	}
	c.waitNotify(ctx, waitCh)
	if cl, ok := c.book.Client(clientID); ok && cl.ConnectionData != nil {
		return cl.ConnectionData, nil
	}
	return nil, nil
}

// FetchServerConnectionInfo requests ConnectionServerData and waits briefly for notifyserverconnectioninfo.
func (c *Client) FetchServerConnectionInfo(ctx context.Context) (*book.ConnectionServerData, error) {
	waitCh, cleanup := c.registerNotifyWaiter(notifyKey{kind: "server_conn", id: 0})
	defer cleanup()
	if err := c.RequestServerConnectionInfo(ctx); err != nil {
		return nil, err
	}
	c.waitNotify(ctx, waitCh)
	srv := c.book.Server()
	return srv.ConnectionData, nil
}

// FetchChannelDescription requests OptionalChannelData.Description and waits briefly for notifychanneledited.
func (c *Client) FetchChannelDescription(ctx context.Context, channelID protocol.ChannelId) (*book.Channel, error) {
	waitCh, cleanup := c.registerNotifyWaiter(notifyKey{kind: "channel_desc", id: uint64(channelID)})
	defer cleanup()
	if err := c.RequestChannelDescription(ctx, channelID); err != nil {
		return nil, err
	}
	c.waitNotify(ctx, waitCh)
	ch, _ := c.book.Channel(channelID)
	return ch, nil
}

// FetchClientVariables requests OptionalClientData for clientID and waits briefly for notifyclientupdated.
func (c *Client) FetchClientVariables(ctx context.Context, clientID protocol.ClientId) (*book.Client, error) {
	waitCh, cleanup := c.registerNotifyWaiter(notifyKey{kind: "client_vars", id: uint64(clientID)})
	defer cleanup()
	if err := c.RequestClientVariables(ctx, clientID); err != nil {
		return nil, err
	}
	c.waitNotify(ctx, waitCh)
	cl, _ := c.book.Client(clientID)
	return cl, nil
}

// FetchServerVariables requests OptionalServerData and waits briefly for notifyserverupdated.
func (c *Client) FetchServerVariables(ctx context.Context) (book.Server, error) {
	waitCh, cleanup := c.registerNotifyWaiter(notifyKey{kind: "server_vars", id: 0})
	defer cleanup()
	if err := c.RequestServerVariables(ctx); err != nil {
		return book.Server{}, err
	}
	c.waitNotify(ctx, waitCh)
	return c.book.Server(), nil
}
