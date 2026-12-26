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
	if err := ctx.Err(); err != nil {
		return err
	}
	// Keep the fallback on the original connection if we reconnect mid-request.
	tr, err := c.activeTransport()
	if err != nil {
		return err
	}
	err = tr.SendMessageAndWait(ctx, &protocol.TokenUse{Token: key})
	if isTS3ErrorCode(err, protocol.ErrCommandNotFound) {
		if err := ctx.Err(); err != nil {
			return err
		}
		err = tr.SendMessageAndWait(ctx, &protocol.PrivilegeKeyUse{Token: key})
	}
	if err != nil {
		return privilegeKeyError(err)
	}
	c.mu.Lock()
	if c.tr == tr {
		c.book.ClearPrivilegeKeyPrompt()
	}
	c.mu.Unlock()
	return nil
}

// The server may echo the submitted secret in msg or extra_msg. Preserve
// structured error handling and flood backoff without surfacing arbitrary text.
func privilegeKeyError(err error) error {
	var tsErr *protocol.TS3Error
	if !errors.As(err, &tsErr) {
		return err
	}
	safe := *tsErr
	safe.Message = tsErr.Code.Description()
	safe.ExtraMessage = ""
	if retry, ok := tsErr.FloodRetryAfter(); ok {
		safe.ExtraMessage = fmt.Sprintf("retry in %d ms", retry.Milliseconds())
	}
	return &safe
}

// --- Moderation & Channel Administration ---

// KickClientFromChannel kicks targetClientID out of their current channel back to the default channel.
func (c *Client) KickClientFromChannel(ctx context.Context, targetClientID protocol.ClientId, reason string) error {
	return c.kickClient(ctx, targetClientID, protocol.ReasonKickChannel, reason)
}

// KickClientFromServer kicks targetClientID off the virtual server.
func (c *Client) KickClientFromServer(ctx context.Context, targetClientID protocol.ClientId, reason string) error {
	return c.kickClient(ctx, targetClientID, protocol.ReasonKickServer, reason)
}

func (c *Client) kickClient(ctx context.Context, targetClientID protocol.ClientId, scope protocol.Reason, reason string) error {
	if targetClientID == 0 {
		return fmt.Errorf("client: target client ID is required")
	}
	msg := &protocol.ClientKick{
		ClientId: targetClientID,
		Reason:   scope,
	}
	if r := strings.TrimSpace(reason); r != "" {
		msg.ReasonMessage = protocol.Ptr(r)
	}
	return c.SendMessageAndWait(ctx, msg)
}

// BanClient bans targetClientID from the virtual server. A duration <= 0 creates a permanent ban.
func (c *Client) BanClient(ctx context.Context, targetClientID protocol.ClientId, durationSec int64, reason string) error {
	if targetClientID == 0 {
		return fmt.Errorf("client: target client ID is required")
	}
	msg := &protocol.BanClient{
		ClientId: targetClientID,
	}
	if durationSec > 0 {
		d := protocol.DurationSeconds(durationSec)
		msg.Time = &d
	}
	if r := strings.TrimSpace(reason); r != "" {
		msg.BanReason = protocol.Ptr(r)
	}
	return c.SendMessageAndWait(ctx, msg)
}

// MoveClient moves targetClientID to channelID. A non-empty plaintext password is hashed
// via base64(sha1(password)) as required by clientmove.
func (c *Client) MoveClient(ctx context.Context, targetClientID protocol.ClientId, channelID protocol.ChannelId, password string) error {
	if targetClientID == 0 {
		return fmt.Errorf("client: target client ID is required")
	}
	if channelID == 0 {
		return fmt.Errorf("client: target channel ID is required")
	}
	msg := &protocol.ClientMove{
		ClientId:  targetClientID,
		ChannelId: channelID,
	}
	if password != "" {
		hashed := crypto.HashPassword(password)
		msg.ChannelPassword = &hashed
	}
	return c.SendMessageAndWait(ctx, msg)
}

// SetClientTalkPowerGranted grants or revokes channel talk power (client_is_talker) for targetClientID.
func (c *Client) SetClientTalkPowerGranted(ctx context.Context, targetClientID protocol.ClientId, granted bool) error {
	if targetClientID == 0 {
		return fmt.Errorf("client: target client ID is required")
	}
	return c.SendMessageAndWait(ctx, &protocol.ClientEdit{
		ClientId:         targetClientID,
		TalkPowerGranted: protocol.Ptr(granted),
	})
}

// ChannelParams describes channel properties for CreateChannel and EditChannel.
// Per TS3 wire semantics, Password is transmitted as plaintext (the server hashes it);
// setting Password to an empty string on EditChannel clears the password.
type ChannelParams struct {
	ParentID             *protocol.ChannelId
	Name                 *string
	Topic                *string
	Description          *string
	Password             *string
	Codec                *protocol.Codec
	CodecQuality         *uint8
	MaxClients           *int32  // < 0 means unlimited; >= 0 means explicit cap
	ChannelType          *string // "permanent" | "semipermanent" | "temporary"
	IconID               *uint32
	NeededTalkPower      *int32
	NeededSubscribePower *int32
	IsDefault            *bool
	PhoneticName         *string
	MaxFamilyClients     *int32 // -2 inherits, -1 unlimited, otherwise a limit for this channel and its descendants
	IsUnencrypted        *bool
	DeleteDelaySec       *uint32
}

// CreateChannel creates a top-level or sub-channel using the provided parameters.
func (c *Client) CreateChannel(ctx context.Context, params ChannelParams) error {
	if params.Name == nil || strings.TrimSpace(*params.Name) == "" {
		return fmt.Errorf("client: channel name is required")
	}
	if err := params.ValidateAdvanced(); err != nil {
		return err
	}
	msg := &protocol.ChannelCreate{
		Name:         strings.TrimSpace(*params.Name),
		ParentId:     params.ParentID,
		Topic:        params.Topic,
		Description:  params.Description,
		Codec:        params.Codec,
		CodecQuality: params.CodecQuality,
	}
	if params.Password != nil && *params.Password != "" {
		msg.Password = params.Password
		msg.HasPassword = protocol.Ptr(true)
	}
	if params.MaxClients != nil {
		if *params.MaxClients < 0 {
			msg.IsMaxClientsUnlimited = protocol.Ptr(true)
			msg.MaxClients = protocol.Ptr(int32(-1))
		} else {
			msg.IsMaxClientsUnlimited = protocol.Ptr(false)
			msg.MaxClients = protocol.Ptr(*params.MaxClients)
		}
	}
	if params.ChannelType != nil {
		perm, semi, err := channelTypeFlags(*params.ChannelType)
		if err != nil {
			return err
		}
		msg.IsPermanent = protocol.Ptr(perm)
		msg.IsSemiPermanent = protocol.Ptr(semi)
	}
	return c.createChannelWithOptions(ctx, msg, params)
}

// EditChannel updates specified fields on channelID. Only non-nil fields are transmitted.
func (c *Client) EditChannel(ctx context.Context, channelID protocol.ChannelId, params ChannelParams) error {
	if channelID == 0 {
		return fmt.Errorf("client: channel ID is required")
	}
	if err := params.ValidateAdvanced(); err != nil {
		return err
	}
	msg := &protocol.ChannelEdit{
		ChannelId:    channelID,
		Topic:        params.Topic,
		Description:  params.Description,
		Codec:        params.Codec,
		CodecQuality: params.CodecQuality,
	}
	if params.Name != nil {
		name := strings.TrimSpace(*params.Name)
		if name == "" {
			return fmt.Errorf("client: channel name cannot be empty")
		}
		msg.Name = protocol.Ptr(name)
	}
	if params.Password != nil {
		msg.Password = params.Password
		msg.HasPassword = protocol.Ptr(*params.Password != "")
	}
	if params.MaxClients != nil {
		if *params.MaxClients < 0 {
			msg.IsMaxClientsUnlimited = protocol.Ptr(true)
			msg.MaxClients = protocol.Ptr(int32(-1))
		} else {
			msg.IsMaxClientsUnlimited = protocol.Ptr(false)
			msg.MaxClients = protocol.Ptr(*params.MaxClients)
		}
	}
	if params.ChannelType != nil {
		perm, semi, err := channelTypeFlags(*params.ChannelType)
		if err != nil {
			return err
		}
		msg.IsPermanent = protocol.Ptr(perm)
		msg.IsSemiPermanent = protocol.Ptr(semi)
	}
	return c.editChannelWithOptions(ctx, msg, params)
}

// DeleteChannel deletes channelID. When force is true, clients inside are moved to the default channel.
func (c *Client) DeleteChannel(ctx context.Context, channelID protocol.ChannelId, force bool) error {
	if channelID == 0 {
		return fmt.Errorf("client: channel ID is required")
	}
	return c.SendMessageAndWait(ctx, &protocol.ChannelDelete{
		ChannelId: channelID,
		Force:     force,
	})
}

// MoveChannel reparents and/or reorders channelID under parentID immediately after orderID
// (orderID == 0 places it as the first child of parentID).
// Same-parent reordering uses channeledit (channel_order) because TS3 servers return
// error 770 (channel_already_in) when channelmove receives the channel's current parent.
func (c *Client) MoveChannel(ctx context.Context, channelID, parentID, orderID protocol.ChannelId) error {
	if channelID == 0 {
		return fmt.Errorf("client: channel ID is required")
	}
	if channelID == parentID {
		return fmt.Errorf("client: cannot move channel into itself")
	}
	if parentID != 0 {
		// Prevent creating a parent cycle using the current book view.
		seen := map[protocol.ChannelId]bool{channelID: true}
		cur := parentID
		for cur != 0 {
			if seen[cur] {
				return fmt.Errorf("client: cannot move channel into its own descendant")
			}
			seen[cur] = true
			ch, ok := c.book.Channel(cur)
			if !ok {
				break
			}
			cur = ch.Parent
		}
	}
	if orderID == channelID {
		orderID = 0
	}
	if ch, ok := c.book.Channel(channelID); ok && ch.Parent == parentID {
		return c.SendMessageAndWait(ctx, &protocol.ChannelEdit{
			ChannelId: channelID,
			Order:     protocol.Ptr(orderID),
		})
	}
	err := c.SendMessageAndWait(ctx, &protocol.ChannelMove{
		ChannelId: channelID,
		ParentId:  parentID,
		Order:     protocol.Ptr(orderID),
	})
	if errors.Is(err, protocol.ErrChannelAlreadyIn) {
		// Race where the server already moved the channel under parentID: apply sibling order via channeledit.
		return c.SendMessageAndWait(ctx, &protocol.ChannelEdit{
			ChannelId: channelID,
			Order:     protocol.Ptr(orderID),
		})
	}
	return err
}

// --- Group Assignment, Privilege Keys, Server Settings & Bans (Batch 2) ---

// AddClientToServerGroup assigns clientDBID to serverGroupID.
func (c *Client) AddClientToServerGroup(ctx context.Context, serverGroupID protocol.ServerGroupId, clientDBID protocol.ClientDbId) error {
	if serverGroupID == 0 {
		return fmt.Errorf("client: server group ID is required")
	}
	if clientDBID == 0 {
		return fmt.Errorf("client: client database ID is required")
	}
	return c.SendMessageAndWait(ctx, &protocol.ServerGroupAddClient{
		ServerGroupId: serverGroupID,
		ClientDbId:    clientDBID,
	})
}

// RemoveClientFromServerGroup removes clientDBID from serverGroupID.
func (c *Client) RemoveClientFromServerGroup(ctx context.Context, serverGroupID protocol.ServerGroupId, clientDBID protocol.ClientDbId) error {
	if serverGroupID == 0 {
		return fmt.Errorf("client: server group ID is required")
	}
	if clientDBID == 0 {
		return fmt.Errorf("client: client database ID is required")
	}
	return c.SendMessageAndWait(ctx, &protocol.ServerGroupDelClient{
		ServerGroupId: serverGroupID,
		ClientDbId:    clientDBID,
	})
}

// SetClientChannelGroup assigns channelGroupID to clientDBID in channelID.
func (c *Client) SetClientChannelGroup(ctx context.Context, channelGroupID protocol.ChannelGroupId, channelID protocol.ChannelId, clientDBID protocol.ClientDbId) error {
	if channelGroupID == 0 {
		return fmt.Errorf("client: channel group ID is required")
	}
	if channelID == 0 {
		return fmt.Errorf("client: channel ID is required")
	}
	if clientDBID == 0 {
		return fmt.Errorf("client: client database ID is required")
	}
	return c.SendMessageAndWait(ctx, &protocol.SetClientChannelGroup{
		ChannelGroup: channelGroupID,
		ChannelId:    channelID,
		ClientDbId:   clientDBID,
	})
}

// AddPrivilegeKey generates a new server-group or channel-group privilege key (token).
// Sends tokenadd first and falls back to privilegekeyadd on ErrCommandNotFound.
func (c *Client) AddPrivilegeKey(ctx context.Context, tokenType protocol.TokenType, groupID uint64, channelID protocol.ChannelId, description string) (string, error) {
	if !tokenType.Valid() {
		return "", fmt.Errorf("client: invalid token type %d", tokenType)
	}
	if groupID == 0 {
		return "", fmt.Errorf("client: group ID is required")
	}
	if tokenType == protocol.TokenTypeChannelGroup {
		if channelID == 0 {
			return "", fmt.Errorf("client: channel ID is required for channel group privilege key")
		}
	} else {
		channelID = 0
	}
	var descPtr *string
	if d := strings.TrimSpace(description); d != "" {
		descPtr = protocol.Ptr(d)
	}

	c.tokenAddMu.Lock()
	defer c.tokenAddMu.Unlock()

	tokens, err := c.sendTokenAdd(ctx, &protocol.TokenAddRequest{
		TokenType:        tokenType,
		TokenId1:         groupID,
		TokenId2:         channelID,
		TokenDescription: descPtr,
	})
	if isTS3ErrorCode(err, protocol.ErrCommandNotFound) {
		tokens, err = c.sendTokenAdd(ctx, &protocol.PrivilegeKeyAddRequest{
			TokenType:        tokenType,
			TokenId1:         groupID,
			TokenId2:         channelID,
			TokenDescription: descPtr,
		})
	}
	if err != nil {
		return "", err
	}
	if len(tokens) == 0 {
		return "", fmt.Errorf("client: server did not return a generated privilege key")
	}
	return tokens[0], nil
}

func (c *Client) sendTokenAdd(ctx context.Context, msg protocol.C2SMessage) ([]string, error) {
	c.notifyMu.Lock()
	c.tokenAddBuf = nil
	c.tokenAddActive = true
	c.notifyMu.Unlock()

	err := c.SendMessageAndWait(ctx, msg)

	c.notifyMu.Lock()
	rows := c.tokenAddBuf
	c.tokenAddBuf = nil
	c.tokenAddActive = false
	c.notifyMu.Unlock()

	return rows, err
}

// ListPrivilegeKeys lists unused privilege keys on the active virtual server.
// Sends tokenlist first and falls back to privilegekeylist on ErrCommandNotFound.
// ErrDatabaseEmptyResult is normalized to an empty slice with nil error.
func (c *Client) ListPrivilegeKeys(ctx context.Context) ([]protocol.TokenList, error) {
	c.tokenListMu.Lock()
	defer c.tokenListMu.Unlock()

	rows, err := c.sendTokenList(ctx, &protocol.TokenListRequest{})
	if isTS3ErrorCode(err, protocol.ErrCommandNotFound) {
		rows, err = c.sendTokenList(ctx, &protocol.PrivilegeKeyListRequest{})
	}
	if isTS3ErrorCode(err, protocol.ErrDatabaseEmptyResult) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return rows, nil
}

func (c *Client) sendTokenList(ctx context.Context, msg protocol.C2SMessage) ([]protocol.TokenList, error) {
	c.notifyMu.Lock()
	c.tokenListBuf = nil
	c.tokenListActive = true
	c.notifyMu.Unlock()

	err := c.SendMessageAndWait(ctx, msg)

	c.notifyMu.Lock()
	rows := c.tokenListBuf
	c.tokenListBuf = nil
	c.tokenListActive = false
	c.notifyMu.Unlock()

	return rows, err
}

// DeletePrivilegeKey deletes an unused privilege key (token).
// Sends tokendelete first and falls back to privilegekeydelete on ErrCommandNotFound.
func (c *Client) DeletePrivilegeKey(ctx context.Context, token string) error {
	key := strings.TrimSpace(token)
	if key == "" {
		return fmt.Errorf("client: privilege key is empty")
	}
	err := c.SendMessageAndWait(ctx, &protocol.TokenDelete{Token: key})
	if isTS3ErrorCode(err, protocol.ErrCommandNotFound) {
		return c.SendMessageAndWait(ctx, &protocol.PrivilegeKeyDelete{Token: key})
	}
	return err
}

// ServerEditParams specifies virtual server fields for EditServer. Nil pointers are left unchanged.
// Per TS3 wire semantics, Password is transmitted as plaintext over the encrypted command stream;
// setting Password to an empty string clears the server password.
type ServerEditParams struct {
	Name                          *string
	WelcomeMessage                *string
	HostMessage                   *string
	HostMessageMode               *protocol.HostMessageMode
	Password                      *string
	MaxClients                    *uint16
	NeededIdentitySecurityLevel   *uint8
	HostBannerURL                 *string
	HostBannerGfxURL              *string
	HostBannerGfxIntervalSec      *uint32
	HostBannerMode                *uint8
	HostButtonTooltip             *string
	HostButtonURL                 *string
	HostButtonGfxURL              *string
	IconID                        *uint32
	CodecEncryptionMode           *protocol.CodecEncryptionMode
	DefaultServerGroupID          *uint64
	DefaultChannelGroupID         *uint64
	DefaultChannelAdminGroupID    *uint64
	MinClientVersion              *uint32
	MinAndroidVersion             *uint32
	MinIOSVersion                 *uint32
	AntifloodPointsTickReduce     *uint32
	AntifloodPointsToCommandBlock *uint32
	AntifloodPointsToIPBlock      *uint32
	AntifloodPointsToPluginBlock  *uint32
	ComplainAutobanCount          *uint32
	ComplainAutobanTimeSec        *uint32
	ComplainRemoveTimeSec         *uint32
}

// EditServer updates the specified virtual server settings and refreshes OptionalServerData
// so Book.Server() immediately reflects properties omitted from notifyserveredited.
func (c *Client) EditServer(ctx context.Context, params ServerEditParams) error {
	if params == (ServerEditParams{}) {
		return fmt.Errorf("client: at least one server property is required")
	}
	msg := &protocol.ServerEdit{
		WelcomeMessage:              params.WelcomeMessage,
		Hostmessage:                 params.HostMessage,
		HostmessageMode:             params.HostMessageMode,
		Password:                    params.Password,
		MaxClients:                  params.MaxClients,
		NeededIdentitySecurityLevel: params.NeededIdentitySecurityLevel,
	}
	if params.Name != nil {
		name := strings.TrimSpace(*params.Name)
		if name == "" {
			return fmt.Errorf("client: server name cannot be empty")
		}
		msg.Name = protocol.Ptr(name)
	}
	if params.HostMessageMode != nil && !params.HostMessageMode.Valid() {
		return fmt.Errorf("client: invalid host message mode %d", *params.HostMessageMode)
	}
	if params.MaxClients != nil && *params.MaxClients == 0 {
		return fmt.Errorf("client: max clients must be at least 1")
	}
	if err := params.ValidateAdvanced(); err != nil {
		return err
	}
	if err := c.SendMessageAndWait(ctx, params.serverEditCommand(msg)); err != nil {
		return err
	}
	refreshCtx, cancel := context.WithTimeout(ctx, defaultNotifyFetchWait)
	defer cancel()
	_, _ = c.FetchServerVariables(refreshCtx)
	return nil
}

// BanAddParams describes a manual ban rule created via banadd.
// At least one of IP, Name, or UID must be provided. DurationSec <= 0 creates a permanent ban.
type BanAddParams struct {
	IP          string
	Name        string
	UID         string
	DurationSec int64
	Reason      string
}

// ListBans fetches all active ban records from the virtual server.
// ErrDatabaseEmptyResult is normalized to an empty slice with nil error.
func (c *Client) ListBans(ctx context.Context) ([]protocol.BanList, error) {
	c.banListMu.Lock()
	defer c.banListMu.Unlock()

	c.notifyMu.Lock()
	c.banListBuf = nil
	c.banListActive = true
	c.notifyMu.Unlock()

	err := c.SendMessageAndWait(ctx, &protocol.BanListRequest{})

	c.notifyMu.Lock()
	rows := c.banListBuf
	c.banListBuf = nil
	c.banListActive = false
	c.notifyMu.Unlock()

	if isTS3ErrorCode(err, protocol.ErrDatabaseEmptyResult) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return rows, nil
}

// AddBan creates a ban rule matching IP, Name, and/or UID.
func (c *Client) AddBan(ctx context.Context, params BanAddParams) error {
	ip := strings.TrimSpace(params.IP)
	name := strings.TrimSpace(params.Name)
	uid := strings.TrimSpace(params.UID)
	if ip == "" && name == "" && uid == "" {
		return fmt.Errorf("client: at least one of ip, name, or uid is required")
	}
	if params.DurationSec < 0 {
		return fmt.Errorf("client: ban duration cannot be negative")
	}
	msg := &protocol.BanAdd{}
	if ip != "" {
		v := protocol.IpAddr(ip)
		msg.Ip = &v
	}
	if name != "" {
		msg.Name = protocol.Ptr(name)
	}
	if uid != "" {
		v := protocol.Uid(uid)
		msg.Uid = &v
	}
	if params.DurationSec > 0 {
		d := protocol.DurationSeconds(params.DurationSec)
		msg.Time = &d
	}
	if r := strings.TrimSpace(params.Reason); r != "" {
		msg.BanReason = protocol.Ptr(r)
	}
	return c.SendMessageAndWait(ctx, msg)
}

// DeleteBan removes the ban rule with banID.
func (c *Client) DeleteBan(ctx context.Context, banID uint32) error {
	if banID == 0 {
		return fmt.Errorf("client: ban ID is required")
	}
	return c.SendMessageAndWait(ctx, &protocol.BanDel{BanId: banID})
}

func isTS3ErrorCode(err error, code protocol.ErrorCode) bool {
	var tsErr *protocol.TS3Error
	return errors.As(err, &tsErr) && tsErr.Code == code
}

func channelTypeFlags(channelType string) (permanent, semiPermanent bool, err error) {
	switch strings.ToLower(strings.TrimSpace(channelType)) {
	case "permanent":
		return true, false, nil
	case "semipermanent", "semi_permanent", "semi-permanent":
		return false, true, nil
	case "temporary":
		return false, false, nil
	default:
		return false, false, fmt.Errorf("client: invalid channel type %q", channelType)
	}
}

// --- Own Client Profile & State ---

// SetNickname changes our nickname on the server.
func (c *Client) SetNickname(ctx context.Context, nickname string) error {
	return c.SendMessageAndWait(ctx, &protocol.ClientUpdate{
		Name: protocol.Ptr(nickname),
	})
}

// SetChannelCommander changes only our own commander flag.
func (c *Client) SetChannelCommander(ctx context.Context, enabled bool) error {
	return c.SendMessageAndWait(ctx, &protocol.ClientUpdate{IsChannelCommander: &enabled})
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
// While experimental VLAN is active, ts3server silently drops outgoing VoiceWhisper packets when
// client_input_muted=1, so muting is enforced strictly locally in voice.Engine and synced to the
// server when VLAN stops.
func (c *Client) SetInputMuted(ctx context.Context, muted bool) error {
	if c.isVLANEnabled() {
		if c.voice != nil {
			c.voice.SetInputMuted(muted)
		}
		c.setVLANServerMuteDeferred(muted)
		if me, ok := c.Book().OwnClient(); ok && me.InputMuted {
			_ = c.SendMessageAndWait(ctx, &protocol.ClientUpdate{
				InputMuted: protocol.Ptr(false),
			})
		}
		return nil
	}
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
// While experimental VLAN is active, ts3server also drops VoiceWhisper packets when
// client_output_muted=1, so deafen is enforced strictly locally in voice.Engine and synced to
// the server when VLAN stops.
func (c *Client) SetOutputMuted(ctx context.Context, muted bool) error {
	if c.isVLANEnabled() {
		if c.voice != nil {
			c.voice.SetOutputMuted(muted)
		}
		c.setVLANServerOutputMuteDeferred(muted)
		if me, ok := c.Book().OwnClient(); ok && me.OutputMuted {
			_ = c.SendMessageAndWait(ctx, &protocol.ClientUpdate{
				OutputMuted: protocol.Ptr(false),
			})
		}
		return nil
	}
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
