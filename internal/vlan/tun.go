//go:build !android && !ios

package vlan

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"

	"ts3client/protocol"
)

var (
	// ErrTUNUnsupported is returned when L3 TUN is requested on a platform/build without Wintun support.
	ErrTUNUnsupported = errors.New("vlan: L3 TUN requires Windows amd64/arm64 built with -tags experimental_vlan")
	// ErrTUNRequiresAdmin is returned when opening a Windows Wintun adapter without elevation.
	ErrTUNRequiresAdmin = errors.New("vlan: Windows L3 TUN requires Administrator privileges")
	// ErrWintunVerification is returned when wintun.dll fails SHA-256 pinning or Authenticode checks.
	ErrWintunVerification = errors.New("vlan: wintun.dll verification failed")
)

const (
	// DefaultTUNAdapterName is the default ephemeral Wintun interface name.
	DefaultTUNAdapterName = "WeSpeakVLAN"

	// DefaultTUNBroadcastPPS bounds controlled UDP broadcast replication rate per node.
	DefaultTUNBroadcastPPS = 5

	// MinTUNMTU is the smallest practical IPv4 MTU permitted for experimental TUN.
	MinTUNMTU = 296

	ipv4MinHeaderLen   = 20
	ipv4MaxPacketBuf   = 4096
	ipv4ProtoTCP       = 6
	ipv4ProtoUDP       = 17
	tcpMinHeaderLen    = 20
	tcpFlagSYN         = 0x02
	tcpOptEnd          = 0
	tcpOptNOP          = 1
	tcpOptMSS          = 2
	tcpOptMSSLen       = 4
	udpHeaderLen       = 8
	ipv4FragOffsetMask = 0x1FFF
	ipv4FlagMF         = 0x2000
	ipv4FragMask       = ipv4FlagMF | ipv4FragOffsetMask
)

// TUNConfig configures the optional Phase 3 L3 TUN adapter and bridge.
type TUNConfig struct {
	AdapterName         string
	WintunPath          string
	WintunSHA256        string
	ExtractDir          string
	AllowUnsignedWintun bool
	MTU                 int
	TCPMSS              int
	BroadcastPorts      []uint16
	BroadcastPPS        float64
	OnLog               func(format string, args ...any)
}

// WintunInfo summarizes pre-flight verification status for the Windows Wintun DLL and process elevation.
type WintunInfo struct {
	Path              string
	SHA256            string
	Embedded          bool
	AuthenticodeValid bool
	Elevated          bool
	Error             string
}

func (c *TUNConfig) applyDefaults(mgrMTU int, allowFrag, allowJumbo bool) {
	if c.AdapterName == "" {
		c.AdapterName = DefaultTUNAdapterName
	}
	if c.MTU <= 0 {
		if mgrMTU >= MinTUNMTU && mgrMTU <= FragMTU {
			c.MTU = mgrMTU
		} else {
			c.MTU = DefaultMTU
		}
	}
	if !allowFrag && !allowJumbo && c.MTU > DefaultMTU {
		c.MTU = DefaultMTU
	}
	if c.MTU < MinTUNMTU {
		c.MTU = MinTUNMTU
	}
	if c.MTU > FragMTU {
		c.MTU = FragMTU
	}
	// Reserve 20B IPv4 + 40B TCP (including RFC 1323 timestamps/SACK options) so segments never exceed c.MTU.
	// Without this margin, 440B mode clamping MSS to 400 emits 452B TCP segments that get dropped.
	maxMSS := c.MTU - 60
	if maxMSS < 216 {
		maxMSS = 216
	}
	if c.TCPMSS <= 0 || c.TCPMSS > maxMSS {
		c.TCPMSS = maxMSS
	}
	if c.BroadcastPPS <= 0 {
		c.BroadcastPPS = DefaultTUNBroadcastPPS
	}
}

// TUNDevice abstracts a Layer 3 IPv4 TUN adapter (implemented by Wintun on Windows
// and by in-memory fakes in offline tests).
type TUNDevice interface {
	Name() string
	ReadPacket(buf []byte) (int, error)
	WritePacket(pkt []byte) error
	ConfigureIPv4(prefix netip.Prefix, mtu int) error
	Close() error
}

// TUNStats captures L3 TUN runtime state and security/drop counters.
type TUNStats struct {
	Running                bool     `json:"running"`
	AdapterName            string   `json:"adapterName,omitempty"`
	VIP                    string   `json:"vip,omitempty"`
	Subnet                 string   `json:"subnet,omitempty"`
	MTU                    int      `json:"mtu"`
	TCPMSS                 int      `json:"tcpMss"`
	BroadcastPorts         []uint16 `json:"broadcastPorts,omitempty"`
	TXPackets              uint64   `json:"txPackets"`
	TXBytes                uint64   `json:"txBytes"`
	RXPackets              uint64   `json:"rxPackets"`
	RXBytes                uint64   `json:"rxBytes"`
	TXBroadcastPackets     uint64   `json:"txBroadcastPackets"`
	RXBroadcastPackets     uint64   `json:"rxBroadcastPackets"`
	TXMSSClamped           uint64   `json:"txMssClamped"`
	RXMSSClamped           uint64   `json:"rxMssClamped"`
	DroppedNonIPv4         uint64   `json:"droppedNonIpv4"`
	DroppedMalformed       uint64   `json:"droppedMalformed"`
	DroppedSpoofedTX       uint64   `json:"droppedSpoofedTx"`
	DroppedSpoofedRX       uint64   `json:"droppedSpoofedRx"`
	DroppedNoRoute         uint64   `json:"droppedNoRoute"`
	DroppedOversized       uint64   `json:"droppedOversized"`
	DroppedBroadcastDenied uint64   `json:"droppedBroadcastDenied"`
	DroppedBroadcastRate   uint64   `json:"droppedBroadcastRate"`
	TXErrors               uint64   `json:"txErrors"`
	RXErrors               uint64   `json:"rxErrors"`
}

// IPv4Info summarizes validated IPv4 header fields.
type IPv4Info struct {
	IHL       int
	TotalLen  int
	FlagsFrag uint16
	Proto     uint8
	Src       netip.Addr
	Dst       netip.Addr
}

// ParseIPv4Packet validates IPv4 version, header length, and total length,
// returning the header summary and slice trimmed to TotalLen.
func ParseIPv4Packet(pkt []byte) (IPv4Info, []byte, bool) {
	if len(pkt) < ipv4MinHeaderLen {
		return IPv4Info{}, nil, false
	}
	if pkt[0]>>4 != 4 {
		return IPv4Info{}, nil, false
	}
	ihl := int(pkt[0]&0x0F) * 4
	if ihl < ipv4MinHeaderLen || ihl > len(pkt) {
		return IPv4Info{}, nil, false
	}
	totalLen := int(binary.BigEndian.Uint16(pkt[2:4]))
	if totalLen < ihl || totalLen > len(pkt) {
		return IPv4Info{}, nil, false
	}
	var src, dst [4]byte
	copy(src[:], pkt[12:16])
	copy(dst[:], pkt[16:20])
	return IPv4Info{
		IHL:       ihl,
		TotalLen:  totalLen,
		FlagsFrag: binary.BigEndian.Uint16(pkt[6:8]),
		Proto:     pkt[9],
		Src:       netip.AddrFrom4(src),
		Dst:       netip.AddrFrom4(dst),
	}, pkt[:totalLen], true
}

// IsIPv4Broadcast reports whether dst is limited broadcast (255.255.255.255)
// or the directed broadcast address of subnet.
func IsIPv4Broadcast(dst netip.Addr, subnet netip.Prefix) bool {
	if !dst.IsValid() || !dst.Is4() {
		return false
	}
	a := dst.As4()
	if a == [4]byte{255, 255, 255, 255} {
		return true
	}
	if !subnet.IsValid() || !subnet.Addr().Is4() || subnet.Bits() >= 31 {
		return false
	}
	if !subnet.Contains(dst) {
		return false
	}
	base := binary.BigEndian.Uint32(subnet.Masked().Addr().AsSlice())
	hostMask := uint32(1<<(32-subnet.Bits())) - 1
	bcast := base | hostMask
	return binary.BigEndian.Uint32(a[:]) == bcast
}

// UDPDstPort extracts the destination UDP port of an unfragmented IPv4 UDP datagram.
func UDPDstPort(pkt []byte, info IPv4Info) (uint16, bool) {
	if info.Proto != ipv4ProtoUDP || info.FlagsFrag&ipv4FragMask != 0 {
		return 0, false
	}
	if len(pkt) < info.IHL+udpHeaderLen {
		return 0, false
	}
	return binary.BigEndian.Uint16(pkt[info.IHL+2 : info.IHL+4]), true
}

// ClampTCPMSS clamps the TCP MSS option in IPv4 SYN / SYN-ACK packets in place
// so MSS never exceeds maxMSS, updating the TCP checksum per RFC 1624.
// It never increases an existing MSS and skips fragmented packets.
func ClampTCPMSS(pkt []byte, maxMSS uint16) bool {
	if maxMSS == 0 {
		return false
	}
	info, trimmed, ok := ParseIPv4Packet(pkt)
	if !ok || info.Proto != ipv4ProtoTCP || info.FlagsFrag&ipv4FragMask != 0 {
		return false
	}
	if len(trimmed) < info.IHL+tcpMinHeaderLen {
		return false
	}
	tcp := trimmed[info.IHL:]
	flags := tcp[13]
	if flags&tcpFlagSYN == 0 {
		return false
	}
	dataOffset := int(tcp[12]>>4) * 4
	if dataOffset < tcpMinHeaderLen || dataOffset > len(tcp) {
		return false
	}
	opts := tcp[tcpMinHeaderLen:dataOffset]
	changed := false
	for i := 0; i < len(opts); {
		kind := opts[i]
		if kind == tcpOptEnd {
			break
		}
		if kind == tcpOptNOP {
			i++
			continue
		}
		if i+1 >= len(opts) {
			break
		}
		optLen := int(opts[i+1])
		if optLen < 2 || i+optLen > len(opts) {
			break
		}
		if kind == tcpOptMSS && optLen == tcpOptMSSLen {
			oldMSS := binary.BigEndian.Uint16(opts[i+2 : i+4])
			if oldMSS > maxMSS {
				binary.BigEndian.PutUint16(opts[i+2:i+4], maxMSS)
				oldCheck := binary.BigEndian.Uint16(tcp[16:18])
				newCheck := updateChecksum16(oldCheck, oldMSS, maxMSS)
				binary.BigEndian.PutUint16(tcp[16:18], newCheck)
				changed = true
			}
			break
		}
		i += optLen
	}
	return changed
}

// updateChecksum16 updates an RFC 1071 ones-complement checksum per RFC 1624:
// HC' = ~(~HC + ~m + m')
func updateChecksum16(oldCheck, oldVal, newVal uint16) uint16 {
	sum := uint32(^oldCheck) + uint32(^oldVal) + uint32(newVal)
	for sum>>16 != 0 {
		sum = (sum & 0xFFFF) + (sum >> 16)
	}
	return ^uint16(sum)
}

// TUNBridge binds a TUNDevice to a VLAN Manager for L3 IPv4 unicast routing,
// TCP MSS clamping, and allowlisted UDP LAN broadcast replication.
type TUNBridge struct {
	dev          TUNDevice
	mgr          *Manager
	cfg          TUNConfig
	bcastAllowed map[uint16]struct{}
	bcastPorts   []uint16
	bcastBucket  *TokenBucket
	nowFn        func() time.Time

	mu      sync.Mutex
	curVIP  netip.Addr
	curNet  netip.Prefix
	stats   TUNStats
	started bool

	closed   atomic.Bool
	stopOnce sync.Once
	readDone chan struct{}
}

// NewTUNBridge constructs an unstarted TUNBridge over dev and mgr.
func NewTUNBridge(dev TUNDevice, mgr *Manager, cfg TUNConfig) (*TUNBridge, error) {
	if dev == nil || mgr == nil {
		return nil, errors.New("vlan: TUN device and manager are required")
	}
	cfg.applyDefaults(mgr.Config().MTU, mgr.Config().AllowFrag, mgr.Config().AllowJumbo)
	allowed := make(map[uint16]struct{}, len(cfg.BroadcastPorts))
	ports := make([]uint16, 0, len(cfg.BroadcastPorts))
	for _, p := range cfg.BroadcastPorts {
		if p == 0 {
			continue
		}
		if _, dup := allowed[p]; !dup {
			allowed[p] = struct{}{}
			ports = append(ports, p)
		}
	}
	burst := cfg.BroadcastPPS * 2
	if burst < 4 {
		burst = 4
	}
	now := time.Now()
	return &TUNBridge{
		dev:          dev,
		mgr:          mgr,
		cfg:          cfg,
		bcastAllowed: allowed,
		bcastPorts:   ports,
		bcastBucket:  NewTokenBucket(cfg.BroadcastPPS, burst, now),
		nowFn:        time.Now,
		readDone:     make(chan struct{}),
		stats: TUNStats{
			AdapterName:    dev.Name(),
			MTU:            cfg.MTU,
			TCPMSS:         cfg.TCPMSS,
			BroadcastPorts: append([]uint16(nil), ports...),
		},
	}, nil
}

func (b *TUNBridge) logf(format string, args ...any) {
	if b.cfg.OnLog != nil {
		b.cfg.OnLog(format, args...)
	}
}

// Start configures the virtual IPv4 prefix and MTU on the adapter and begins reading packets.
func (b *TUNBridge) Start() error {
	if err := b.SyncInterface(); err != nil {
		return err
	}
	b.mu.Lock()
	if b.started {
		b.mu.Unlock()
		return nil
	}
	b.started = true
	b.stats.Running = true
	b.mu.Unlock()

	go b.readLoop()
	return nil
}

// SyncInterface applies the manager's current VIP/subnet and MTU to the TUN adapter if changed.
func (b *TUNBridge) SyncInterface() error {
	if b.closed.Load() {
		return nil
	}
	vip := b.mgr.OwnVIP()
	subnet := b.mgr.Subnet()
	if !vip.IsValid() || !vip.Is4() || !subnet.IsValid() {
		return errors.New("vlan: manager has no active virtual IPv4 address")
	}

	b.mu.Lock()
	if b.curVIP == vip && b.curNet == subnet {
		b.mu.Unlock()
		return nil
	}
	b.mu.Unlock()

	prefix := netip.PrefixFrom(vip, subnet.Bits())
	if err := b.dev.ConfigureIPv4(prefix, b.cfg.MTU); err != nil {
		return fmt.Errorf("vlan: configure TUN IPv4 %s mtu=%d: %w", prefix, b.cfg.MTU, err)
	}

	b.mu.Lock()
	b.curVIP = vip
	b.curNet = subnet
	b.stats.VIP = vip.String()
	b.stats.Subnet = subnet.String()
	b.mu.Unlock()
	b.logf("[vlan-tun] adapter=%s configured %s mtu=%d mss=%d", b.dev.Name(), prefix, b.cfg.MTU, b.cfg.TCPMSS)
	return nil
}

func (b *TUNBridge) readLoop() {
	defer close(b.readDone)
	var buf [ipv4MaxPacketBuf]byte
	for !b.closed.Load() {
		n, err := b.dev.ReadPacket(buf[:])
		if err != nil {
			if b.closed.Load() || errors.Is(err, io.EOF) {
				return
			}
			b.mu.Lock()
			b.stats.RXErrors++
			b.mu.Unlock()
			b.logf("[vlan-tun] read error: %v", err)
			time.Sleep(10 * time.Millisecond)
			continue
		}
		if n <= 0 {
			continue
		}
		b.handleLocalPacket(buf[:n])
	}
}

func (b *TUNBridge) handleLocalPacket(raw []byte) {
	if len(raw) == 0 {
		return
	}
	// Silently ignore non-IPv4 OS noise (e.g. IPv6 RS/mDNS/LLMNR probes).
	if raw[0]>>4 != 4 {
		b.mu.Lock()
		b.stats.DroppedNonIPv4++
		b.mu.Unlock()
		return
	}
	info, pkt, ok := ParseIPv4Packet(raw)
	if !ok {
		b.mu.Lock()
		b.stats.DroppedMalformed++
		b.mu.Unlock()
		return
	}

	// Keep TUN IP synced if IP conflict arbitration reassigned our VIP.
	if liveVIP := b.mgr.OwnVIP(); liveVIP.IsValid() {
		b.mu.Lock()
		mismatch := b.curVIP != liveVIP
		b.mu.Unlock()
		if mismatch {
			_ = b.SyncInterface()
		}
	}

	b.mu.Lock()
	curVIP := b.curVIP
	curNet := b.curNet
	b.mu.Unlock()

	if !curVIP.IsValid() || info.Src != curVIP {
		b.mu.Lock()
		b.stats.DroppedSpoofedTX++
		b.mu.Unlock()
		return
	}
	if info.Dst == curVIP {
		return
	}
	if len(pkt) > b.cfg.MTU {
		b.mu.Lock()
		b.stats.DroppedOversized++
		b.mu.Unlock()
		return
	}

	if IsIPv4Broadcast(info.Dst, curNet) {
		dstPort, ok := UDPDstPort(pkt, info)
		if !ok {
			b.mu.Lock()
			b.stats.DroppedBroadcastDenied++
			b.mu.Unlock()
			return
		}
		if _, allowed := b.bcastAllowed[dstPort]; !allowed {
			b.mu.Lock()
			b.stats.DroppedBroadcastDenied++
			b.mu.Unlock()
			return
		}
		if !b.bcastBucket.Allow(1, b.nowFn()) {
			b.mu.Lock()
			b.stats.DroppedBroadcastRate++
			b.mu.Unlock()
			return
		}
		if !b.mgr.HasEstablishedPeers() {
			return
		}
		if err := b.mgr.SendBroadcast(PayloadIPv4, pkt); err != nil {
			b.mu.Lock()
			b.stats.TXErrors++
			b.mu.Unlock()
			return
		}
		b.mu.Lock()
		b.stats.TXPackets++
		b.stats.TXBroadcastPackets++
		b.stats.TXBytes += uint64(len(pkt))
		b.mu.Unlock()
		return
	}

	if !curNet.Contains(info.Dst) {
		b.mu.Lock()
		b.stats.DroppedNoRoute++
		b.mu.Unlock()
		return
	}
	peerID, ok := b.mgr.LookupPeerByVIP(info.Dst)
	if !ok {
		b.mu.Lock()
		b.stats.DroppedNoRoute++
		b.mu.Unlock()
		return
	}

	clamped := ClampTCPMSS(pkt, uint16(b.cfg.TCPMSS))
	if err := b.mgr.SendUnicast(peerID, PayloadIPv4, pkt); err != nil {
		b.mu.Lock()
		b.stats.TXErrors++
		if clamped {
			b.stats.TXMSSClamped++
		}
		b.mu.Unlock()
		return
	}
	b.mu.Lock()
	b.stats.TXPackets++
	b.stats.TXBytes += uint64(len(pkt))
	if clamped {
		b.stats.TXMSSClamped++
	}
	b.mu.Unlock()
}

// HandleRemoteIPv4 validates and injects a decrypted PayloadIPv4 packet from an authenticated peer.
func (b *TUNBridge) HandleRemoteIPv4(_ protocol.ClientId, fromVIP netip.Addr, raw []byte) {
	if b.closed.Load() {
		return
	}
	info, pkt, ok := ParseIPv4Packet(raw)
	if !ok {
		b.mu.Lock()
		b.stats.DroppedMalformed++
		b.mu.Unlock()
		return
	}
	if !fromVIP.IsValid() || info.Src != fromVIP {
		b.mu.Lock()
		b.stats.DroppedSpoofedRX++
		b.mu.Unlock()
		return
	}

	// Keep TUN IP synced if IP conflict arbitration reassigned our VIP before an outbound packet fired.
	if liveVIP := b.mgr.OwnVIP(); liveVIP.IsValid() {
		b.mu.Lock()
		mismatch := b.curVIP != liveVIP
		b.mu.Unlock()
		if mismatch {
			_ = b.SyncInterface()
		}
	}

	b.mu.Lock()
	curVIP := b.curVIP
	curNet := b.curNet
	b.mu.Unlock()
	if !curVIP.IsValid() {
		return
	}

	isBcast := IsIPv4Broadcast(info.Dst, curNet)
	if isBcast {
		dstPort, ok := UDPDstPort(pkt, info)
		if !ok {
			b.mu.Lock()
			b.stats.DroppedBroadcastDenied++
			b.mu.Unlock()
			return
		}
		if _, allowed := b.bcastAllowed[dstPort]; !allowed {
			b.mu.Lock()
			b.stats.DroppedBroadcastDenied++
			b.mu.Unlock()
			return
		}
	} else if info.Dst != curVIP {
		b.mu.Lock()
		b.stats.DroppedSpoofedRX++
		b.mu.Unlock()
		return
	}

	clamped := false
	if !isBcast {
		clamped = ClampTCPMSS(pkt, uint16(b.cfg.TCPMSS))
	}
	if err := b.dev.WritePacket(pkt); err != nil {
		if !b.closed.Load() {
			b.mu.Lock()
			b.stats.RXErrors++
			b.mu.Unlock()
		}
		return
	}
	b.mu.Lock()
	b.stats.RXPackets++
	b.stats.RXBytes += uint64(len(pkt))
	if isBcast {
		b.stats.RXBroadcastPackets++
	}
	if clamped {
		b.stats.RXMSSClamped++
	}
	b.mu.Unlock()
}

// Stats returns a thread-safe snapshot of TUN state and counters.
func (b *TUNBridge) Stats() TUNStats {
	b.mu.Lock()
	st := b.stats
	st.Running = b.started && !b.closed.Load()
	st.BroadcastPorts = append([]uint16(nil), b.bcastPorts...)
	b.mu.Unlock()
	return st
}

// Close closes the underlying TUN device and waits for the reader goroutine to exit.
func (b *TUNBridge) Close() error {
	var closeErr error
	b.stopOnce.Do(func() {
		b.closed.Store(true)
		closeErr = b.dev.Close()
		b.mu.Lock()
		wasStarted := b.started
		b.stats.Running = false
		b.mu.Unlock()
		if wasStarted {
			<-b.readDone
		}
	})
	return closeErr
}
