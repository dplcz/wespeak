//go:build !android && !ios

package vlan

import (
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/netip"
	"strconv"
	"strings"
	"time"

	ts3crypto "ts3client/internal/crypto"
	"ts3client/protocol"
)

const (
	// P2PPluginName is the TS3 plugincmd namespace used by FEAT-031 signaling.
	P2PPluginName = "wespeak.p2p.v1"

	// P2PProtocolVersion is the wire version for wespeak.p2p.v1 JSON envelopes.
	P2PProtocolVersion = 1

	// MaxP2PControlJSONBytes strictly matches FEAT-029's 1 KiB plugincmd ceiling.
	MaxP2PControlJSONBytes = 1024

	// MaxP2PCandidates caps serialized candidates per offer/answer so full IPv6 sets stay well under 1 KiB.
	MaxP2PCandidates = 6

	// MaxP2PTrickleCandidates caps a single optional p2p_cand update.
	MaxP2PTrickleCandidates = 2

	// MaxP2PCandidatePairs caps paired candidate checks per peer.
	MaxP2PCandidatePairs = 16

	// P2PTimestampSkew bounds replay/skew acceptance for signed P2P control messages.
	P2PTimestampSkew = 30 * time.Second

	// P2P control operations.
	P2POpOffer  = "p2p_offer"
	P2POpAnswer = "p2p_answer"
	P2POpCand   = "p2p_cand"
	P2POpGo     = "p2p_go"
	P2POpClose  = "p2p_close"
)

// CandidateType is the compact single-character candidate class used in wespeak.p2p.v1 JSON.
type CandidateType string

const (
	CandHostV6 CandidateType = "6" // public global unicast IPv6 (prio 120)
	CandHostV4 CandidateType = "h" // LAN RFC 1918 IPv4 (prio 110)
	CandUPnP   CandidateType = "u" // UPnP IGD / NAT-PMP public IPv4 (prio 95)
	CandSRFLX  CandidateType = "s" // STUN server-reflexive (prio 85)
	CandVPNV4  CandidateType = "v" // external VPN virtual IPv4 e.g. Tailscale/ZeroTier (prio 40)
	CandPRFLX  CandidateType = "p" // runtime peer-reflexive (never serialized in signaling)
)

// Default candidate base priorities from EXPERIMENTAL_VLAN_P2P.md §4.2.
const (
	PrioHostV6 = 120
	PrioHostV4 = 110
	PrioUPnP   = 95
	PrioSRFLX  = 85
	PrioSRFLX6 = 80
	PrioVPNV4  = 40
	PrioPRFLX  = 100
)

// Candidate represents one local or remote UDP endpoint candidate.
type Candidate struct {
	Type     CandidateType
	Addr     netip.AddrPort
	Priority int
}

// Encode serializes c into the compact "<type>|<ip>|<port>|<prio>" string.
func (c Candidate) Encode() string {
	return fmt.Sprintf("%s|%s|%d|%d", c.Type, c.Addr.Addr().Unmap().String(), c.Addr.Port(), c.Priority)
}

// DecodeCandidate parses a compact "<type>|<ip>|<port>|<prio>" string.
func DecodeCandidate(raw string) (Candidate, error) {
	parts := strings.Split(strings.TrimSpace(raw), "|")
	if len(parts) != 4 {
		return Candidate{}, fmt.Errorf("p2p: invalid candidate format %q", raw)
	}
	ct := CandidateType(parts[0])
	switch ct {
	case CandHostV6, CandHostV4, CandUPnP, CandSRFLX, CandVPNV4:
	default:
		return Candidate{}, fmt.Errorf("p2p: unknown candidate type %q", parts[0])
	}
	ip, err := netip.ParseAddr(parts[1])
	if err != nil {
		return Candidate{}, fmt.Errorf("p2p: invalid candidate ip %q: %w", parts[1], err)
	}
	ip = ip.Unmap()
	portNum, err := strconv.Atoi(parts[2])
	if err != nil || portNum <= 0 || portNum > 65535 {
		return Candidate{}, fmt.Errorf("p2p: invalid candidate port %q", parts[2])
	}
	prio, err := strconv.Atoi(parts[3])
	if err != nil || prio < 0 || prio > 1000 {
		return Candidate{}, fmt.Errorf("p2p: invalid candidate priority %q", parts[3])
	}
	// Reject self-VLAN TUN subnet, loopback, link-local, unspecified, multicast, Teredo/6to4 on wire.
	if ip.IsUnspecified() || ip.IsMulticast() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() {
		return Candidate{}, fmt.Errorf("p2p: rejected non-routable candidate ip %s", ip)
	}
	if ip.Is4() && prefixWeSpeakV4.Contains(ip) {
		return Candidate{}, fmt.Errorf("p2p: rejected WeSpeakVLAN self subnet candidate %s", ip)
	}
	if ip.Is6() && (prefixTeredo.Contains(ip) || prefix6to4.Contains(ip) || prefixULA.Contains(ip)) {
		return Candidate{}, fmt.Errorf("p2p: rejected tunnel/ULA IPv6 candidate %s", ip)
	}
	return Candidate{
		Type:     ct,
		Addr:     netip.AddrPortFrom(ip, uint16(portNum)),
		Priority: prio,
	}, nil
}

// P2PControlMessage is the signed JSON envelope transmitted over plugincmd "wespeak.p2p.v1".
type P2PControlMessage struct {
	Op     string   `json:"op"`
	V      int      `json:"v"`
	PSID   string   `json:"psid"`
	VSID   string   `json:"vsid,omitempty"`
	EPKFP  string   `json:"epk_fp,omitempty"`
	CID32  uint32   `json:"cid32,omitempty"`
	NAT    string   `json:"nat,omitempty"`
	Delta  int      `json:"delta,omitempty"`
	C      []string `json:"c,omitempty"`
	GoMs   int      `json:"go_ms,omitempty"`
	Reason string   `json:"reason,omitempty"`
	TS     int64    `json:"ts"`
	Omega  string   `json:"omega,omitempty"`
	Sig    string   `json:"sig,omitempty"`
}

// P2PSignDigest computes the canonical SHA-256 digest binding a wespeak.p2p.v1 control message
// to channel ID, sender UID, session IDs, EPK fingerprint, ConnID, NAT hint, candidates, and timestamp.
func P2PSignDigest(cid protocol.ChannelId, uid protocol.Uid, msg P2PControlMessage) [32]byte {
	h := sha256.New()
	writeField := func(s string) {
		var lenBuf [4]byte
		binary.BigEndian.PutUint32(lenBuf[:], uint32(len(s)))
		h.Write(lenBuf[:])
		h.Write([]byte(s))
	}
	writeField("wespeak-p2p-v1|ctrl-sig")
	writeField(strconv.FormatUint(uint64(cid), 10))
	writeField(string(uid))
	writeField(msg.Op)
	writeField(strconv.Itoa(msg.V))
	writeField(msg.PSID)
	writeField(msg.VSID)
	writeField(msg.EPKFP)
	writeField(strconv.FormatUint(uint64(msg.CID32), 10))
	writeField(msg.NAT)
	writeField(strconv.Itoa(msg.Delta))
	writeField(strconv.Itoa(len(msg.C)))
	for _, c := range msg.C {
		writeField(c)
	}
	writeField(strconv.Itoa(msg.GoMs))
	writeField(msg.Reason)
	writeField(strconv.FormatInt(msg.TS, 10))
	var sum [32]byte
	h.Sum(sum[:0])
	return sum
}

// SignP2PMessage populates Omega and Sig on msg using the sender's prime256v1 identity.
func SignP2PMessage(id *ts3crypto.Identity, cid protocol.ChannelId, uid protocol.Uid, msg *P2PControlMessage) error {
	if id == nil || id.PrivateKey == nil {
		return errors.New("p2p: nil identity for signing")
	}
	omega, err := id.Omega()
	if err != nil {
		return err
	}
	msg.Omega = omega
	digest := P2PSignDigest(cid, uid, *msg)
	r, s, err := ecdsa.Sign(rand.Reader, id.PrivateKey, digest[:])
	if err != nil {
		return err
	}
	var rawSig [controlSigSize]byte
	r.FillBytes(rawSig[0:32])
	s.FillBytes(rawSig[32:64])
	msg.Sig = EncodeKeyB64(rawSig[:])
	return nil
}

// VerifyP2PSignature checks that msg.Omega hashes to senderUID and msg.Sig validly signs P2PSignDigest.
func VerifyP2PSignature(cid protocol.ChannelId, senderUID protocol.Uid, msg P2PControlMessage) error {
	if msg.Omega == "" || msg.Sig == "" {
		return fmt.Errorf("%w: missing omega or sig", ErrInvalidControlSig)
	}
	gotUID := ts3crypto.UIDFromOmega(msg.Omega)
	if len(gotUID) != len(senderUID) || subtle.ConstantTimeCompare([]byte(gotUID), []byte(senderUID)) != 1 {
		return fmt.Errorf("%w: omega UID mismatch", ErrInvalidControlSig)
	}
	pub, err := ts3crypto.DecodePublicKeyOmega(msg.Omega)
	if err != nil {
		return fmt.Errorf("%w: decode omega: %v", ErrInvalidControlSig, err)
	}
	rawSig, err := DecodeKeyB64(msg.Sig)
	if err != nil || len(rawSig) != controlSigSize {
		return fmt.Errorf("%w: invalid signature encoding", ErrInvalidControlSig)
	}
	r := new(big.Int).SetBytes(rawSig[0:32])
	s := new(big.Int).SetBytes(rawSig[32:64])
	digest := P2PSignDigest(cid, senderUID, msg)
	if !ecdsa.Verify(pub, digest[:], r, s) {
		return fmt.Errorf("%w: ECDSA verification failed", ErrInvalidControlSig)
	}
	return nil
}

// MarshalP2PMessage serializes msg to compact JSON and enforces the 1024-byte plugincmd ceiling.
func MarshalP2PMessage(msg P2PControlMessage) (string, error) {
	if msg.V == 0 {
		msg.V = P2PProtocolVersion
	}
	b, err := json.Marshal(msg)
	if err != nil {
		return "", err
	}
	if len(b) > MaxP2PControlJSONBytes {
		return "", fmt.Errorf("p2p: control JSON %dB exceeds limit %dB", len(b), MaxP2PControlJSONBytes)
	}
	return string(b), nil
}

// ParseP2PMessage decodes and structurally validates a wespeak.p2p.v1 JSON payload.
func ParseP2PMessage(raw string) (P2PControlMessage, error) {
	if len(raw) == 0 || len(raw) > MaxP2PControlJSONBytes {
		return P2PControlMessage{}, fmt.Errorf("p2p: invalid control JSON size %d", len(raw))
	}
	var msg P2PControlMessage
	if err := json.Unmarshal([]byte(raw), &msg); err != nil {
		return P2PControlMessage{}, fmt.Errorf("p2p: decode control JSON: %w", err)
	}
	if msg.V != P2PProtocolVersion {
		return P2PControlMessage{}, fmt.Errorf("p2p: unsupported version %d", msg.V)
	}
	if msg.PSID == "" || len(msg.PSID) > 32 {
		return P2PControlMessage{}, errors.New("p2p: missing or invalid psid")
	}
	switch msg.Op {
	case P2POpOffer, P2POpAnswer:
		if len(msg.C) > MaxP2PCandidates {
			return P2PControlMessage{}, fmt.Errorf("p2p: too many candidates %d", len(msg.C))
		}
		if msg.CID32 == 0 {
			return P2PControlMessage{}, errors.New("p2p: missing cid32")
		}
	case P2POpCand:
		if len(msg.C) == 0 || len(msg.C) > MaxP2PTrickleCandidates {
			return P2PControlMessage{}, fmt.Errorf("p2p: invalid trickle candidate count %d", len(msg.C))
		}
	case P2POpGo, P2POpClose:
	default:
		return P2PControlMessage{}, fmt.Errorf("p2p: unknown op %q", msg.Op)
	}
	return msg, nil
}
