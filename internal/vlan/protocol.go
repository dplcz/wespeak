//go:build !android && !ios

package vlan

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"net/netip"
	"strings"

	"ts3client/protocol"
)

const (
	// PluginName is the fixed TS3 plugincmd identifier for control-plane signaling.
	PluginName = "wespeak.vlan.v1"

	// MaxControlJSONBytes caps each serialized control-plane JSON message at 1 KiB.
	MaxControlJSONBytes = 1024

	// DefaultMaxNodes is the experimental PoC node limit (self + up to 3 peers).
	DefaultMaxNodes = 4

	// HardMaxNodes is the upper bound allowed by configuration.
	HardMaxNodes = 8
)

// Control message op codes.
const (
	OpHello      = "hello"
	OpHelloAck   = "hello_ack"
	OpIPConflict = "ip_conflict"
	OpRekey      = "rekey"
	OpPing       = "ping"
	OpLeave      = "leave"
)

var (
	// ErrControlTooLarge indicates a serialized control message exceeds 1 KiB.
	ErrControlTooLarge = errors.New("vlan: control message exceeds 1024 bytes")
	// ErrInvalidControl indicates malformed or incomplete control-plane JSON.
	ErrInvalidControl = errors.New("vlan: invalid control message")
)

// Capabilities advertises a node's supported data-plane MTU, fragmentation, and experimental jumbo mode.
type Capabilities struct {
	MTU   int  `json:"mtu"`
	Frag  bool `json:"frag"`
	Jumbo bool `json:"jumbo,omitempty"`
}

// ControlMessage is the JSON envelope transported over TS3 plugincmd (name="wespeak.vlan.v1").
// Binary keys (epk, gk_env, sig) use base64.RawURLEncoding to avoid JSON \/ escaping bloat.
// Omega uses TS3's standard base64(LibTomCrypt ASN.1 DER) format so UIDFromOmega(omega) == invokeruid.
type ControlMessage struct {
	Op     string        `json:"op"`
	SID    string        `json:"sid,omitempty"`
	EPK    string        `json:"epk,omitempty"`
	VIP    string        `json:"vip,omitempty"`
	Cap    *Capabilities `json:"cap,omitempty"`
	Codec  uint8         `json:"codec,omitempty"`
	Epoch  uint32        `json:"epoch,omitempty"`
	GKEnv  string        `json:"gk_env,omitempty"`
	Prio   string        `json:"prio,omitempty"`
	NewVIP string        `json:"new_vip,omitempty"`
	Seq    uint64        `json:"seq,omitempty"`
	T0     int64         `json:"t0,omitempty"`
	TS     int64         `json:"ts,omitempty"`
	Omega  string        `json:"omega,omitempty"`
	Sig    string        `json:"sig,omitempty"`
}

// EncodeControlMessage validates and serializes msg as compact JSON <= 1 KiB.
func EncodeControlMessage(msg ControlMessage) (string, error) {
	if msg.Op == "" {
		return "", fmt.Errorf("%w: missing op", ErrInvalidControl)
	}
	b, err := json.Marshal(msg)
	if err != nil {
		return "", err
	}
	if len(b) > MaxControlJSONBytes {
		return "", fmt.Errorf("%w: %d bytes", ErrControlTooLarge, len(b))
	}
	return string(b), nil
}

// DecodeControlMessage validates size limits and decodes a control-plane JSON envelope.
func DecodeControlMessage(raw string) (ControlMessage, error) {
	if len(raw) == 0 {
		return ControlMessage{}, fmt.Errorf("%w: empty payload", ErrInvalidControl)
	}
	if len(raw) > MaxControlJSONBytes {
		return ControlMessage{}, fmt.Errorf("%w: %d bytes", ErrControlTooLarge, len(raw))
	}
	var msg ControlMessage
	if err := json.Unmarshal([]byte(raw), &msg); err != nil {
		return ControlMessage{}, fmt.Errorf("%w: %v", ErrInvalidControl, err)
	}
	if msg.Op == "" {
		return ControlMessage{}, fmt.Errorf("%w: missing op", ErrInvalidControl)
	}
	return msg, nil
}

// EncodeKeyB64 encodes raw key/envelope bytes with base64.RawURLEncoding.
func EncodeKeyB64(b []byte) string {
	return base64.RawURLEncoding.EncodeToString(b)
}

// DecodeKeyB64 decodes base64.RawURLEncoding key/envelope bytes.
func DecodeKeyB64(s string) ([]byte, error) {
	return base64.RawURLEncoding.DecodeString(s)
}

// SubnetThirdOctet maps a TS3 channel ID into [0, 249] for 10.244.<third>.0/24.
func SubnetThirdOctet(cid protocol.ChannelId) byte {
	return byte(uint64(cid) % 250)
}

// SubnetForChannel returns the virtual IPv4 /24 prefix for cid.
func SubnetForChannel(cid protocol.ChannelId) netip.Prefix {
	addr := netip.AddrFrom4([4]byte{10, 244, SubnetThirdOctet(cid), 0})
	return netip.PrefixFrom(addr, 24)
}

// DeriveInitialVIP deterministically selects a host address in 10.244.<cid%250>.1..253 from uid.
func DeriveInitialVIP(cid protocol.ChannelId, uid protocol.Uid) netip.Addr {
	h := fnv.New32a()
	_, _ = h.Write([]byte(uid))
	host := byte(1 + (h.Sum32() % 253))
	return netip.AddrFrom4([4]byte{10, 244, SubnetThirdOctet(cid), host})
}

// NextVIP advances host within 1..253, avoiding .0, .254, and .255.
func NextVIP(cur netip.Addr) netip.Addr {
	a := cur.As4()
	host := a[3]
	if host < 1 || host >= 253 {
		host = 1
	} else {
		host++
	}
	a[3] = host
	return netip.AddrFrom4(a)
}

// CompareUIDPriority compares two UIDs lexicographically.
// Negative return means a has higher priority (keeps IP during conflict arbitration).
func CompareUIDPriority(a, b protocol.Uid) int {
	return strings.Compare(string(a), string(b))
}
