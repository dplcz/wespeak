package book

import (
	"crypto/ecdsa"
	"slices"
	"strings"
	"sync"

	"ts3client/protocol"
)

// Book is a concurrency-safe mirror of the TeamSpeak 3 server state tree (Server, Channels,
// Clients, ServerGroups, ChannelGroups) synchronized from decoded S2C protocol messages.
// All read methods return deep copies so callers can safely inspect state without holding locks.
type Book struct {
	mu   sync.RWMutex
	conn *Connection
}

// New creates an empty Book ready to receive S2C protocol updates.
func New() *Book {
	return &Book{
		conn: NewConnection(),
	}
}

// Reset clears all server, channel, client, and group state (e.g. before reconnecting).
func (b *Book) Reset() {
	b.mu.Lock()
	b.conn = NewConnection()
	b.mu.Unlock()
}

// SetServerPublicKey records the server's handshake P-256 public key, omega string, and UID.
func (b *Book) SetServerPublicKey(pub *ecdsa.PublicKey, omega string, uid protocol.Uid) {
	b.mu.Lock()
	b.conn.Server.PublicKey = PublicKey{
		Key:   pub,
		Omega: omega,
		Uid:   uid,
	}
	b.mu.Unlock()
}

// ClearPrivilegeKeyPrompt consumes the initserver hint after successful redemption.
func (b *Book) ClearPrivilegeKeyPrompt() {
	b.mu.Lock()
	b.conn.Server.AskForPrivilegekey = false
	b.mu.Unlock()
}

// Apply applies a single decoded S2C protocol message to the Book.
func (b *Book) Apply(msg protocol.S2CMessage) ApplyResult {
	b.mu.Lock()
	defer b.mu.Unlock()
	res, _ := b.conn.applyMessage(msg)
	return res
}

// ApplyBatch atomically applies all decoded rows of a single S2C command under one write lock.
// Full group snapshot commands (notifyservergrouplist / notifychannelgrouplist) replace the
// corresponding group map so deleted groups do not linger.
func (b *Book) ApplyBatch(msgs []protocol.S2CMessage) []ApplyResult {
	if len(msgs) == 0 {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()

	switch msgs[0].(type) {
	case *protocol.ServerGroupList:
		b.conn.ServerGroups = make(map[protocol.ServerGroupId]*ServerGroup, len(msgs))
	case *protocol.ChannelGroupList:
		b.conn.ChannelGroups = make(map[protocol.ChannelGroupId]*ChannelGroup, len(msgs))
	}

	results := make([]ApplyResult, len(msgs))
	for i, msg := range msgs {
		res, _ := b.conn.applyMessage(msg)
		results[i] = res
	}
	return results
}

// SetClientTalking updates runtime talking/whispering flags for a visible client.
// Returns true if the client exists and either flag changed.
func (b *Book) SetClientTalking(clientID protocol.ClientId, talking, whispering bool) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	cl, ok := b.conn.Clients[clientID]
	if !ok {
		return false
	}
	if cl.IsTalking == talking && cl.IsWhispering == whispering {
		return false
	}
	cl.IsTalking = talking
	cl.IsWhispering = whispering
	return true
}

// Snapshot returns a full deep-copied snapshot of the entire Connection state.
func (b *Book) Snapshot() *Connection {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.conn.Clone()
}

// OwnClientID returns our client ID on the server.
func (b *Book) OwnClientID() protocol.ClientId {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.conn.OwnClient
}

// OwnClient returns a deep copy of our own Client entry if currently in view.
func (b *Book) OwnClient() (*Client, bool) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	cl, ok := b.conn.Clients[b.conn.OwnClient]
	if !ok {
		return nil, false
	}
	return cl.Clone(), true
}

// Server returns a deep copy of the Server state.
func (b *Book) Server() Server {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return *b.conn.Server.Clone()
}

// Channel returns a deep copy of the channel with the given ID.
func (b *Book) Channel(id protocol.ChannelId) (*Channel, bool) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	ch, ok := b.conn.Channels[id]
	if !ok {
		return nil, false
	}
	return ch.Clone(), true
}

// ChannelByName looks up a channel by exact name (falling back to case-insensitive match).
func (b *Book) ChannelByName(name string) (*Channel, bool) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	var ciMatch *Channel
	for _, ch := range b.conn.Channels {
		if ch.Name == name {
			return ch.Clone(), true
		}
		if ciMatch == nil && strings.EqualFold(ch.Name, name) {
			ciMatch = ch
		}
	}
	if ciMatch != nil {
		return ciMatch.Clone(), true
	}
	return nil, false
}

// Channels returns deep copies of all channels sorted by ChannelId.
func (b *Book) Channels() []*Channel {
	b.mu.RLock()
	defer b.mu.RUnlock()
	out := make([]*Channel, 0, len(b.conn.Channels))
	for _, ch := range b.conn.Channels {
		out = append(out, ch.Clone())
	}
	slices.SortFunc(out, func(a, b *Channel) int {
		if a.Id < b.Id {
			return -1
		}
		if a.Id > b.Id {
			return 1
		}
		return 0
	})
	return out
}

// Client returns a deep copy of the visible client with the given ID.
func (b *Book) Client(id protocol.ClientId) (*Client, bool) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	cl, ok := b.conn.Clients[id]
	if !ok {
		return nil, false
	}
	return cl.Clone(), true
}

// ClientByName looks up a visible client by exact nickname (falling back to case-insensitive match).
func (b *Book) ClientByName(name string) (*Client, bool) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	var ciMatch *Client
	for _, cl := range b.conn.Clients {
		if cl.Name == name {
			return cl.Clone(), true
		}
		if ciMatch == nil && strings.EqualFold(cl.Name, name) {
			ciMatch = cl
		}
	}
	if ciMatch != nil {
		return ciMatch.Clone(), true
	}
	return nil, false
}

// Clients returns deep copies of all visible clients sorted by ClientId.
func (b *Book) Clients() []*Client {
	b.mu.RLock()
	defer b.mu.RUnlock()
	out := make([]*Client, 0, len(b.conn.Clients))
	for _, cl := range b.conn.Clients {
		out = append(out, cl.Clone())
	}
	slices.SortFunc(out, compareClientsTS3)
	return out
}

// ClientsInChannel returns deep copies of all visible clients currently in channelID,
// ordered using official TeamSpeak 3 display sorting (TalkPower desc, Name asc, Id asc).
func (b *Book) ClientsInChannel(channelID protocol.ChannelId) []*Client {
	b.mu.RLock()
	defer b.mu.RUnlock()
	var out []*Client
	for _, cl := range b.conn.Clients {
		if cl.Channel == channelID {
			out = append(out, cl.Clone())
		}
	}
	slices.SortFunc(out, compareClientsTS3)
	return out
}

// ServerGroup returns a deep copy of the server group with the given ID.
func (b *Book) ServerGroup(id protocol.ServerGroupId) (*ServerGroup, bool) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	sg, ok := b.conn.ServerGroups[id]
	if !ok {
		return nil, false
	}
	return sg.Clone(), true
}

// ServerGroups returns deep copies of all server groups sorted by SortId then Id.
func (b *Book) ServerGroups() []*ServerGroup {
	b.mu.RLock()
	defer b.mu.RUnlock()
	out := make([]*ServerGroup, 0, len(b.conn.ServerGroups))
	for _, sg := range b.conn.ServerGroups {
		out = append(out, sg.Clone())
	}
	slices.SortFunc(out, func(a, b *ServerGroup) int {
		if a.SortId != b.SortId {
			if a.SortId < b.SortId {
				return -1
			}
			return 1
		}
		if a.Id < b.Id {
			return -1
		}
		if a.Id > b.Id {
			return 1
		}
		return 0
	})
	return out
}

// ChannelGroup returns a deep copy of the channel group with the given ID.
func (b *Book) ChannelGroup(id protocol.ChannelGroupId) (*ChannelGroup, bool) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	cg, ok := b.conn.ChannelGroups[id]
	if !ok {
		return nil, false
	}
	return cg.Clone(), true
}

// ChannelGroups returns deep copies of all channel groups sorted by SortId then Id.
func (b *Book) ChannelGroups() []*ChannelGroup {
	b.mu.RLock()
	defer b.mu.RUnlock()
	out := make([]*ChannelGroup, 0, len(b.conn.ChannelGroups))
	for _, cg := range b.conn.ChannelGroups {
		out = append(out, cg.Clone())
	}
	slices.SortFunc(out, func(a, b *ChannelGroup) int {
		if a.SortId != b.SortId {
			if a.SortId < b.SortId {
				return -1
			}
			return 1
		}
		if a.Id < b.Id {
			return -1
		}
		if a.Id > b.Id {
			return 1
		}
		return 0
	})
	return out
}

// IsChannelVoiceEncrypted reports whether voice packets in channelID must be encrypted
// according to Server.CodecEncryptionMode and Channel.IsUnencrypted.
func (b *Book) IsChannelVoiceEncrypted(channelID protocol.ChannelId) (encrypted bool, ok bool) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	ch, exists := b.conn.Channels[channelID]
	if !exists {
		return false, false
	}
	return b.conn.Server.IsChannelVoiceEncrypted(ch), true
}

// ChannelTree returns a deep-copied, ordered snapshot of the full channel hierarchy and clients.
func (b *Book) ChannelTree() []*ChannelNode {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return BuildChannelTree(b.conn)
}
