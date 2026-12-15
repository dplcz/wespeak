package book

import (
	"cmp"
	"crypto/ecdsa"
	"encoding/json"
	"fmt"
	"net"
	"slices"
	"strconv"

	"ts3client/protocol"
)

// PublicKey holds the server's P-256 public key learned during the handshake (initivexpand/initivexpand2),
// along with its raw TS3 omega representation and derived server UID (base64(sha1(omega))).
type PublicKey struct {
	Key   *ecdsa.PublicKey `json:"-"`
	Omega string           `json:"omega,omitempty"`
	Uid   protocol.Uid     `json:"uid,omitempty"`
}

// Clone returns a copy of PublicKey (ecdsa.PublicKey is treated as immutable).
func (p PublicKey) Clone() PublicKey {
	return p
}

// MaxClientsKind classifies a channel's client limit policy.
type MaxClientsKind uint8

const (
	MaxClientsUnlimited MaxClientsKind = iota
	MaxClientsInherited
	MaxClientsLimited
)

func (k MaxClientsKind) String() string {
	switch k {
	case MaxClientsUnlimited:
		return "Unlimited"
	case MaxClientsInherited:
		return "Inherited"
	case MaxClientsLimited:
		return "Limited"
	default:
		return fmt.Sprintf("MaxClientsKind(%d)", uint8(k))
	}
}

// MaxClients represents a channel's MaxClients or MaxFamilyClients policy from Book.toml.
type MaxClients struct {
	Kind  MaxClientsKind `json:"kind"`
	Limit uint16         `json:"limit,omitempty"`
}

func UnlimitedClients() MaxClients { return MaxClients{Kind: MaxClientsUnlimited} }
func InheritedClients() MaxClients { return MaxClients{Kind: MaxClientsInherited} }
func LimitedClients(n uint16) MaxClients {
	return MaxClients{Kind: MaxClientsLimited, Limit: n}
}

func (m MaxClients) String() string {
	switch m.Kind {
	case MaxClientsUnlimited:
		return "Unlimited"
	case MaxClientsInherited:
		return "Inherited"
	case MaxClientsLimited:
		return strconv.FormatUint(uint64(m.Limit), 10)
	default:
		return m.Kind.String()
	}
}

// TalkPowerRequest represents an active request for talk power by a client.
type TalkPowerRequest struct {
	Time    protocol.DateTime `json:"time"`
	Message string            `json:"message,omitempty"`
}

// SocketAddr represents a client's IP address and UDP port (when visible to our permissions).
type SocketAddr struct {
	IP   string `json:"ip"`
	Port uint16 `json:"port"`
}

func (a SocketAddr) String() string {
	if a.IP == "" {
		return ""
	}
	if a.Port == 0 {
		return a.IP
	}
	return net.JoinHostPort(a.IP, strconv.FormatUint(uint64(a.Port), 10))
}

// ClientRuntime holds local real-time voice activity flags embedded in Client.
type ClientRuntime struct {
	IsTalking    bool `json:"isTalking"`
	IsWhispering bool `json:"isWhispering"`
}

// Set is a generic JSON-serializable ordered-friendly set for Book.toml `mod="set"` properties.
type Set[T cmp.Ordered] map[T]struct{}

// NewSet builds a Set from a slice of elements.
func NewSet[T cmp.Ordered](items []T) Set[T] {
	if len(items) == 0 {
		return nil
	}
	s := make(Set[T], len(items))
	for _, it := range items {
		s[it] = struct{}{}
	}
	return s
}

// Add inserts v into the set, allocating the underlying map if nil.
func (s *Set[T]) Add(v T) {
	if *s == nil {
		*s = make(Set[T])
	}
	(*s)[v] = struct{}{}
}

// Remove deletes v from the set.
func (s *Set[T]) Remove(v T) {
	if *s == nil {
		return
	}
	delete(*s, v)
}

// Has reports whether v is present in the set.
func (s Set[T]) Has(v T) bool {
	if s == nil {
		return false
	}
	_, ok := s[v]
	return ok
}

// Len returns the number of elements in the set.
func (s Set[T]) Len() int {
	return len(s)
}

// Clone returns a deep copy of the set.
func (s Set[T]) Clone() Set[T] {
	if s == nil {
		return nil
	}
	cp := make(Set[T], len(s))
	for k := range s {
		cp[k] = struct{}{}
	}
	return cp
}

// Slice returns all elements sorted in ascending order.
func (s Set[T]) Slice() []T {
	if len(s) == 0 {
		return nil
	}
	out := make([]T, 0, len(s))
	for k := range s {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// MarshalJSON encodes the set as a deterministic sorted JSON array.
func (s Set[T]) MarshalJSON() ([]byte, error) {
	if len(s) == 0 {
		return []byte("[]"), nil
	}
	return json.Marshal(s.Slice())
}

// UnmarshalJSON decodes a JSON array back into a Set.
func (s *Set[T]) UnmarshalJSON(data []byte) error {
	var items []T
	if err := json.Unmarshal(data, &items); err != nil {
		return err
	}
	*s = NewSet(items)
	return nil
}

// ApplyResult carries pre-mutation context returned by Book.Apply for downstream event emission.
type ApplyResult struct {
	Applied        bool
	RemovedClient  *Client
	RemovedChannel *Channel
	OldChannelID   protocol.ChannelId // Previous channel on ClientMoved, or previous parent on ChannelMoved
	OldOrder       protocol.ChannelId // Previous predecessor order on ChannelMoved
}

// Uid returns the server's unique identifier derived from its handshake public key.
func (s Server) Uid() protocol.Uid {
	return s.PublicKey.Uid
}

// IsChannelVoiceEncrypted computes whether voice packets in ch must be encrypted,
// combining Server.CodecEncryptionMode and Channel.IsUnencrypted (channel_codec_is_unencrypted).
func (s Server) IsChannelVoiceEncrypted(ch *Channel) bool {
	switch s.CodecEncryptionMode {
	case protocol.CodecEncryptionModeForcedOn:
		return true
	case protocol.CodecEncryptionModeForcedOff:
		return false
	default: // CodecEncryptionModePerChannel
		return ch != nil && ch.IsUnencrypted != nil && !*ch.IsUnencrypted
	}
}

// IsAway reports whether the client is currently marked away.
func (cl *Client) IsAway() bool {
	return cl != nil && cl.AwayMessage != nil
}
