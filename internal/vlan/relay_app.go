//go:build !android && !ios

package vlan

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"ts3client/protocol"
)

const (
	// RelayVersion is the Phase 2 PayloadAppRelay wire version.
	RelayVersion uint8 = 0x01

	// RelayBaseHeaderSize is Version(1) + Kind(1) + StreamID(4) + PortOrStatus(2).
	RelayBaseHeaderSize = 8

	// RelayTCPHeaderSize adds Seq(4) + Ack(4) + Sack(4) for selective-repeat ordering.
	RelayTCPHeaderSize = RelayBaseHeaderSize + 12

	// DefaultRelayTCPChunk fits comfortably inside DefaultMTU(440) without outer fragmentation.
	DefaultRelayTCPChunk = 420

	// DefaultRelayUDPMaxPayload fits inside DefaultMTU(440) without outer fragmentation.
	DefaultRelayUDPMaxPayload = 432

	// DefaultRelayWindow is the in-flight segment count per TCP stream.
	DefaultRelayWindow = 16

	// DefaultRelayRTO is the initial selective-repeat retransmit timeout.
	DefaultRelayRTO = 250 * time.Millisecond

	// MaxRelayStreamsPerPeer bounds concurrent streams opened by one peer.
	MaxRelayStreamsPerPeer = 32

	// MaxRelayUDPEntries bounds NAT session mappings per UDP forward/expose.
	MaxRelayUDPEntries = 64

	// DefaultRelayUDPIdleTTL evicts idle UDP relay mappings.
	DefaultRelayUDPIdleTTL = 60 * time.Second

	// RelayEchoTarget is a built-in loopback echo service for zero-dependency live PoC testing.
	RelayEchoTarget = "echo"
)

// Relay message kinds carried inside WVL1 PayloadAppRelay.
const (
	RelayKindUDPDgram   uint8 = 1
	RelayKindTCPOpen    uint8 = 2
	RelayKindTCPOpenAck uint8 = 3
	RelayKindTCPData    uint8 = 4
	RelayKindTCPAck     uint8 = 5
	RelayKindTCPClose   uint8 = 6
	RelayKindTCPReset   uint8 = 7
)

// TCPOpenAck status codes.
const (
	RelayStatusOK     uint16 = 0
	RelayStatusDenied uint16 = 1
	RelayStatusDial   uint16 = 2
	RelayStatusLimit  uint16 = 3
)

var (
	// ErrRelayClosed indicates the relay router has been closed.
	ErrRelayClosed = errors.New("vlan relay: closed")
	// ErrRelayDenied indicates the peer requested an unexposed protocol/port.
	ErrRelayDenied = errors.New("vlan relay: port not exposed")
	// ErrRelayStreamLimit indicates too many concurrent streams for a peer.
	ErrRelayStreamLimit = errors.New("vlan relay: stream limit reached")
)

// RelayForwardInfo describes an active local port forward rule.
type RelayForwardInfo struct {
	ID         string            `json:"id"`
	Proto      string            `json:"proto"`
	ListenAddr string            `json:"listenAddr"`
	PeerID     protocol.ClientId `json:"peerId"`
	PeerVIP    string            `json:"peerVip,omitempty"`
	RemotePort uint16            `json:"remotePort"`
	Active     int               `json:"active"`
	TXBytes    uint64            `json:"txBytes"`
	RXBytes    uint64            `json:"rxBytes"`
}

// RelayExposeInfo describes a port exposed to authenticated same-channel VLAN peers.
type RelayExposeInfo struct {
	Proto  string `json:"proto"`
	Port   uint16 `json:"port"`
	Target string `json:"target"`
}

// RelayStats summarizes Phase 2 application-layer port forwarding state.
type RelayStats struct {
	Forwards     []RelayForwardInfo `json:"forwards,omitempty"`
	Exposes      []RelayExposeInfo  `json:"exposes,omitempty"`
	StreamsOpen  int                `json:"streamsOpen"`
	TCPTXBytes   uint64             `json:"tcpTxBytes"`
	TCPRXBytes   uint64             `json:"tcpRxBytes"`
	TCPRetrans   uint64             `json:"tcpRetransmits"`
	UDPTXPackets uint64             `json:"udpTxPackets"`
	UDPRXPackets uint64             `json:"udpRxPackets"`
	UDPDrops     uint64             `json:"udpDrops"`
	DeniedCount  uint64             `json:"deniedCount"`
}

type relayKey struct {
	peerID   protocol.ClientId
	streamID uint32
}

type exposeKey struct {
	proto string
	port  uint16
}

type relaySender func(target protocol.ClientId, pType PayloadType, payload []byte) error
type peerResolver func(target string) (protocol.ClientId, string, error)

// RelayConfig configures AppRelay timing and chunking limits.
type RelayConfig struct {
	MaxTCPChunk int
	MaxUDPSize  int
	Window      int
	RTO         time.Duration
	DialTimeout time.Duration
	UDPIdleTTL  time.Duration
	OnLog       func(format string, args ...any)
}

func (c *RelayConfig) applyDefaults() {
	if c.MaxTCPChunk <= 0 {
		c.MaxTCPChunk = DefaultRelayTCPChunk
	}
	if c.MaxTCPChunk > FragMTU-RelayTCPHeaderSize {
		c.MaxTCPChunk = FragMTU - RelayTCPHeaderSize
	}
	if c.MaxUDPSize <= 0 {
		c.MaxUDPSize = DefaultRelayUDPMaxPayload
	}
	if c.MaxUDPSize > FragMTU-RelayBaseHeaderSize {
		c.MaxUDPSize = FragMTU - RelayBaseHeaderSize
	}
	if c.Window <= 0 {
		c.Window = DefaultRelayWindow
	}
	if c.Window > 32 {
		c.Window = 32
	}
	if c.RTO <= 0 {
		c.RTO = DefaultRelayRTO
	}
	if c.DialTimeout <= 0 {
		c.DialTimeout = 5 * time.Second
	}
	if c.UDPIdleTTL <= 0 {
		c.UDPIdleTTL = DefaultRelayUDPIdleTTL
	}
}

// AppRelay implements driverless Phase 2 local TCP/UDP port forwarding over WVL1 PayloadAppRelay.
// All incoming forwarding requests are denied by default unless explicitly permitted by Expose.
type AppRelay struct {
	cfg     RelayConfig
	send    relaySender
	resolve peerResolver

	closed atomic.Bool

	mu          sync.Mutex
	nextStream  uint32
	exposes     map[exposeKey]string
	forwards    map[string]*relayForward
	tcpStreams  map[relayKey]*tcpStream
	tcpDialing  map[relayKey]bool
	udpTargets  map[relayKey]*udpServerSession
	tcpTXBytes  atomic.Uint64
	tcpRXBytes  atomic.Uint64
	tcpRetrans  atomic.Uint64
	udpTXPkts   atomic.Uint64
	udpRXPkts   atomic.Uint64
	udpDrops    atomic.Uint64
	deniedCount atomic.Uint64

	stopCh chan struct{}
	wg     sync.WaitGroup
}

// NewAppRelay constructs an AppRelay bound to a VLAN unicast sender and optional peer resolver.
func NewAppRelay(cfg RelayConfig, send relaySender, resolve peerResolver) *AppRelay {
	cfg.applyDefaults()
	r := &AppRelay{
		cfg:        cfg,
		send:       send,
		resolve:    resolve,
		exposes:    make(map[exposeKey]string),
		forwards:   make(map[string]*relayForward),
		tcpStreams: make(map[relayKey]*tcpStream),
		tcpDialing: make(map[relayKey]bool),
		udpTargets: make(map[relayKey]*udpServerSession),
		stopCh:     make(chan struct{}),
	}
	r.wg.Add(1)
	go r.maintenanceLoop()
	return r
}

func (r *AppRelay) logf(format string, args ...any) {
	if r.cfg.OnLog != nil {
		r.cfg.OnLog(format, args...)
	}
}

// Expose allows authenticated same-channel VLAN peers to reach target via proto/port.
// Target may be a TCP/UDP address (e.g. "127.0.0.1:22") or RelayEchoTarget ("echo").
func (r *AppRelay) Expose(proto string, port uint16, target string) error {
	proto = strings.ToLower(strings.TrimSpace(proto))
	if proto != "tcp" && proto != "udp" {
		return fmt.Errorf("vlan relay: unsupported proto %q (want tcp or udp)", proto)
	}
	if port == 0 {
		return errors.New("vlan relay: port must be > 0")
	}
	target = strings.TrimSpace(target)
	if target == "" {
		return errors.New("vlan relay: target must not be empty")
	}
	r.mu.Lock()
	r.exposes[exposeKey{proto: proto, port: port}] = target
	r.mu.Unlock()
	return nil
}

// Unexpose removes a previously exposed protocol/port rule.
func (r *AppRelay) Unexpose(proto string, port uint16) {
	proto = strings.ToLower(strings.TrimSpace(proto))
	r.mu.Lock()
	delete(r.exposes, exposeKey{proto: proto, port: port})
	r.mu.Unlock()
}

// AddForward binds listenAddr on localhost and forwards tcp or udp traffic to peerTarget:remotePort.
// peerTarget may be a decimal ClientId or a peer VIP (e.g. "10.244.1.42").
func (r *AppRelay) AddForward(proto, listenAddr, peerTarget string, remotePort uint16) (RelayForwardInfo, error) {
	if r.closed.Load() {
		return RelayForwardInfo{}, ErrRelayClosed
	}
	proto = strings.ToLower(strings.TrimSpace(proto))
	if proto != "tcp" && proto != "udp" {
		return RelayForwardInfo{}, fmt.Errorf("vlan relay: unsupported proto %q (want tcp or udp)", proto)
	}
	if remotePort == 0 {
		return RelayForwardInfo{}, errors.New("vlan relay: remote port must be > 0")
	}
	if r.resolve == nil {
		return RelayForwardInfo{}, errors.New("vlan relay: peer resolver unavailable")
	}
	peerID, peerVIP, err := r.resolve(peerTarget)
	if err != nil {
		return RelayForwardInfo{}, err
	}
	id := fmt.Sprintf("%s:%s->%d:%d", proto, listenAddr, peerID, remotePort)

	fw := &relayForward{
		relay:      r,
		id:         id,
		proto:      proto,
		peerID:     peerID,
		peerVIP:    peerVIP,
		remotePort: remotePort,
		udpByAddr:  make(map[netip.AddrPort]*udpClientMapping),
		udpByID:    make(map[uint32]*udpClientMapping),
		done:       make(chan struct{}),
	}

	if proto == "tcp" {
		ln, err := net.Listen("tcp", listenAddr)
		if err != nil {
			return RelayForwardInfo{}, err
		}
		fw.tcpLn = ln
		fw.listenAddr = ln.Addr().String()
		fw.id = fmt.Sprintf("tcp:%s->%d:%d", fw.listenAddr, peerID, remotePort)
	} else {
		pc, err := net.ListenPacket("udp", listenAddr)
		if err != nil {
			return RelayForwardInfo{}, err
		}
		fw.udpConn = pc
		fw.listenAddr = pc.LocalAddr().String()
		fw.id = fmt.Sprintf("udp:%s->%d:%d", fw.listenAddr, peerID, remotePort)
	}

	r.mu.Lock()
	if r.closed.Load() {
		r.mu.Unlock()
		fw.close()
		return RelayForwardInfo{}, ErrRelayClosed
	}
	r.forwards[fw.id] = fw
	r.mu.Unlock()

	r.wg.Add(1)
	if proto == "tcp" {
		go func() {
			defer r.wg.Done()
			fw.acceptTCPLoop()
		}()
	} else {
		go func() {
			defer r.wg.Done()
			fw.readUDPLoop()
		}()
	}
	return fw.snapshot(), nil
}

// RemoveForward stops and removes an active forward by ID.
func (r *AppRelay) RemoveForward(id string) error {
	r.mu.Lock()
	fw, ok := r.forwards[id]
	if ok {
		delete(r.forwards, id)
	}
	r.mu.Unlock()
	if !ok {
		return fmt.Errorf("vlan relay: forward %q not found", id)
	}
	fw.close()
	return nil
}

// HandlePayload processes a decrypted PayloadAppRelay message from an authenticated peer.
func (r *AppRelay) HandlePayload(from protocol.ClientId, payload []byte) {
	if r.closed.Load() || len(payload) < RelayBaseHeaderSize || payload[0] != RelayVersion {
		return
	}
	kind := payload[1]
	streamID := binary.BigEndian.Uint32(payload[2:6])
	portOrStatus := binary.BigEndian.Uint16(payload[6:8])

	switch kind {
	case RelayKindUDPDgram:
		r.handleUDPDgram(from, streamID, portOrStatus, payload[RelayBaseHeaderSize:])
	case RelayKindTCPOpen:
		r.handleTCPOpen(from, streamID, portOrStatus)
	case RelayKindTCPOpenAck:
		r.handleTCPOpenAck(from, streamID, portOrStatus, payload[RelayBaseHeaderSize:])
	case RelayKindTCPData, RelayKindTCPAck, RelayKindTCPClose:
		if len(payload) < RelayTCPHeaderSize {
			return
		}
		seq := binary.BigEndian.Uint32(payload[8:12])
		ack := binary.BigEndian.Uint32(payload[12:16])
		sack := binary.BigEndian.Uint32(payload[16:20])
		data := payload[RelayTCPHeaderSize:]
		r.handleTCPSegment(from, streamID, kind, seq, ack, sack, data)
	case RelayKindTCPReset:
		r.handleTCPReset(from, streamID)
	}
}

// ClosePeer immediately tears down all TCP streams, UDP sessions, and forwards targeting peerID.
func (r *AppRelay) ClosePeer(peerID protocol.ClientId) {
	var streams []*tcpStream
	var udpSess []*udpServerSession
	var fws []*relayForward

	r.mu.Lock()
	for k, s := range r.tcpStreams {
		if k.peerID == peerID {
			streams = append(streams, s)
			delete(r.tcpStreams, k)
		}
	}
	for k, u := range r.udpTargets {
		if k.peerID == peerID {
			udpSess = append(udpSess, u)
			delete(r.udpTargets, k)
		}
	}
	for id, fw := range r.forwards {
		if fw.peerID == peerID {
			fws = append(fws, fw)
			delete(r.forwards, id)
		}
	}
	r.mu.Unlock()

	for _, s := range streams {
		s.abortLocal(false)
	}
	for _, u := range udpSess {
		u.close()
	}
	for _, fw := range fws {
		fw.close()
	}
}

// ResetActiveSessions drops all live TCP streams and UDP target sessions while keeping exposes/forwards configured.
func (r *AppRelay) ResetActiveSessions() {
	var streams []*tcpStream
	var udpSess []*udpServerSession
	r.mu.Lock()
	for k, s := range r.tcpStreams {
		streams = append(streams, s)
		delete(r.tcpStreams, k)
	}
	for k, u := range r.udpTargets {
		udpSess = append(udpSess, u)
		delete(r.udpTargets, k)
	}
	r.mu.Unlock()
	for _, s := range streams {
		s.abortLocal(false)
	}
	for _, u := range udpSess {
		u.close()
	}
}

// Close stops all listeners, forwards, streams, and background goroutines.
func (r *AppRelay) Close() error {
	if !r.closed.CompareAndSwap(false, true) {
		return nil
	}
	close(r.stopCh)

	r.mu.Lock()
	fws := make([]*relayForward, 0, len(r.forwards))
	for id, fw := range r.forwards {
		fws = append(fws, fw)
		delete(r.forwards, id)
	}
	streams := make([]*tcpStream, 0, len(r.tcpStreams))
	for k, s := range r.tcpStreams {
		streams = append(streams, s)
		delete(r.tcpStreams, k)
	}
	udpSess := make([]*udpServerSession, 0, len(r.udpTargets))
	for k, u := range r.udpTargets {
		udpSess = append(udpSess, u)
		delete(r.udpTargets, k)
	}
	r.mu.Unlock()

	for _, fw := range fws {
		fw.close()
	}
	for _, s := range streams {
		s.abortLocal(false)
	}
	for _, u := range udpSess {
		u.close()
	}
	r.wg.Wait()
	return nil
}

// Stats returns a snapshot of forwards, exposes, and relay counters.
func (r *AppRelay) Stats() RelayStats {
	r.mu.Lock()
	fws := make([]RelayForwardInfo, 0, len(r.forwards))
	for _, fw := range r.forwards {
		fws = append(fws, fw.snapshot())
	}
	exps := make([]RelayExposeInfo, 0, len(r.exposes))
	for k, tgt := range r.exposes {
		exps = append(exps, RelayExposeInfo{Proto: k.proto, Port: k.port, Target: tgt})
	}
	openCount := len(r.tcpStreams)
	r.mu.Unlock()

	sort.Slice(fws, func(i, j int) bool { return fws[i].ID < fws[j].ID })
	sort.Slice(exps, func(i, j int) bool {
		if exps[i].Proto != exps[j].Proto {
			return exps[i].Proto < exps[j].Proto
		}
		return exps[i].Port < exps[j].Port
	})
	return RelayStats{
		Forwards:     fws,
		Exposes:      exps,
		StreamsOpen:  openCount,
		TCPTXBytes:   r.tcpTXBytes.Load(),
		TCPRXBytes:   r.tcpRXBytes.Load(),
		TCPRetrans:   r.tcpRetrans.Load(),
		UDPTXPackets: r.udpTXPkts.Load(),
		UDPRXPackets: r.udpRXPkts.Load(),
		UDPDrops:     r.udpDrops.Load(),
		DeniedCount:  r.deniedCount.Load(),
	}
}

func (r *AppRelay) nextStreamID() uint32 {
	r.mu.Lock()
	r.nextStream++
	if r.nextStream == 0 {
		r.nextStream = 1
	}
	id := r.nextStream
	r.mu.Unlock()
	return id
}

func (r *AppRelay) countPeerStreamsLocked(peerID protocol.ClientId) int {
	n := 0
	for k := range r.tcpStreams {
		if k.peerID == peerID {
			n++
		}
	}
	return n
}

func (r *AppRelay) encodeBase(kind uint8, streamID uint32, portOrStatus uint16, payload []byte) []byte {
	buf := make([]byte, RelayBaseHeaderSize+len(payload))
	buf[0] = RelayVersion
	buf[1] = kind
	binary.BigEndian.PutUint32(buf[2:6], streamID)
	binary.BigEndian.PutUint16(buf[6:8], portOrStatus)
	copy(buf[RelayBaseHeaderSize:], payload)
	return buf
}

func (r *AppRelay) encodeTCP(kind uint8, streamID uint32, seq, ack, sack uint32, data []byte) []byte {
	buf := make([]byte, RelayTCPHeaderSize+len(data))
	buf[0] = RelayVersion
	buf[1] = kind
	binary.BigEndian.PutUint32(buf[2:6], streamID)
	binary.BigEndian.PutUint16(buf[6:8], 0)
	binary.BigEndian.PutUint32(buf[8:12], seq)
	binary.BigEndian.PutUint32(buf[12:16], ack)
	binary.BigEndian.PutUint32(buf[16:20], sack)
	copy(buf[RelayTCPHeaderSize:], data)
	return buf
}

// sendReliable retries transient ErrRateLimited and ErrVoiceYield without aborting TCP control/data.
func (r *AppRelay) sendReliable(stop <-chan struct{}, peerID protocol.ClientId, payload []byte) error {
	deadline := time.Now().Add(4 * time.Second)
	for {
		if r.closed.Load() {
			return ErrRelayClosed
		}
		err := r.send(peerID, PayloadAppRelay, payload)
		if err == nil {
			return nil
		}
		if !errors.Is(err, ErrRateLimited) && !errors.Is(err, ErrVoiceYield) {
			return err
		}
		if time.Now().After(deadline) {
			return err
		}
		wait := 20 * time.Millisecond
		if errors.Is(err, ErrVoiceYield) {
			wait = 40 * time.Millisecond
		}
		t := time.NewTimer(wait)
		select {
		case <-t.C:
		case <-stop:
			t.Stop()
			return ErrRelayClosed
		case <-r.stopCh:
			t.Stop()
			return ErrRelayClosed
		}
	}
}

func (r *AppRelay) maintenanceLoop() {
	defer r.wg.Done()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	var ticks uint64
	for {
		select {
		case <-r.stopCh:
			return
		case now := <-ticker.C:
			ticks++
			var activeStreams []*tcpStream
			r.mu.Lock()
			for _, s := range r.tcpStreams {
				activeStreams = append(activeStreams, s)
			}
			r.mu.Unlock()
			for _, s := range activeStreams {
				s.tickRetransmit(now)
			}
			// Evict idle UDP mappings once per second.
			if ticks%20 == 0 {
				r.gcUDP(now)
			}
		}
	}
}

func (r *AppRelay) gcUDP(now time.Time) {
	var expired []*udpServerSession
	var fws []*relayForward
	r.mu.Lock()
	for k, u := range r.udpTargets {
		if now.Sub(time.Unix(0, u.lastUsed.Load())) >= r.cfg.UDPIdleTTL {
			expired = append(expired, u)
			delete(r.udpTargets, k)
		}
	}
	for _, fw := range r.forwards {
		if fw.proto == "udp" {
			fws = append(fws, fw)
		}
	}
	r.mu.Unlock()
	for _, u := range expired {
		u.close()
	}
	for _, fw := range fws {
		fw.gcUDP(now, r.cfg.UDPIdleTTL)
	}
}

// --- Local forward listener ---

type relayForward struct {
	relay      *AppRelay
	id         string
	proto      string
	listenAddr string
	peerID     protocol.ClientId
	peerVIP    string
	remotePort uint16

	tcpLn   net.Listener
	udpConn net.PacketConn

	mu        sync.Mutex
	udpByAddr map[netip.AddrPort]*udpClientMapping
	udpByID   map[uint32]*udpClientMapping
	active    atomic.Int64
	txBytes   atomic.Uint64
	rxBytes   atomic.Uint64
	closed    atomic.Bool
	done      chan struct{}
}

type udpClientMapping struct {
	streamID uint32
	addr     netip.AddrPort
	lastUsed atomic.Int64
}

func (fw *relayForward) snapshot() RelayForwardInfo {
	return RelayForwardInfo{
		ID:         fw.id,
		Proto:      fw.proto,
		ListenAddr: fw.listenAddr,
		PeerID:     fw.peerID,
		PeerVIP:    fw.peerVIP,
		RemotePort: fw.remotePort,
		Active:     int(fw.active.Load()),
		TXBytes:    fw.txBytes.Load(),
		RXBytes:    fw.rxBytes.Load(),
	}
}

func (fw *relayForward) close() {
	if !fw.closed.CompareAndSwap(false, true) {
		return
	}
	close(fw.done)
	if fw.tcpLn != nil {
		_ = fw.tcpLn.Close()
	}
	if fw.udpConn != nil {
		_ = fw.udpConn.Close()
	}
}

func (fw *relayForward) acceptTCPLoop() {
	for {
		conn, err := fw.tcpLn.Accept()
		if err != nil {
			if fw.closed.Load() {
				return
			}
			continue
		}
		streamID := fw.relay.nextStreamID()
		s := newTCPStream(fw.relay, fw.peerID, streamID, fw.remotePort, conn, true, fw)
		fw.relay.mu.Lock()
		if fw.relay.closed.Load() || fw.relay.countPeerStreamsLocked(fw.peerID) >= MaxRelayStreamsPerPeer {
			fw.relay.mu.Unlock()
			_ = conn.Close()
			continue
		}
		fw.relay.tcpStreams[relayKey{peerID: fw.peerID, streamID: streamID}] = s
		fw.relay.mu.Unlock()
		fw.active.Add(1)
		s.start()
	}
}

func (fw *relayForward) readUDPLoop() {
	buf := make([]byte, 2048)
	for {
		n, addr, err := fw.udpConn.ReadFrom(buf)
		if err != nil {
			if fw.closed.Load() {
				return
			}
			continue
		}
		if n > fw.relay.cfg.MaxUDPSize {
			fw.relay.udpDrops.Add(1)
			continue
		}
		ap, err := netip.ParseAddrPort(addr.String())
		if err != nil {
			continue
		}
		streamID := fw.getOrCreateUDP(ap)
		if streamID == 0 {
			fw.relay.udpDrops.Add(1)
			continue
		}
		pkt := fw.relay.encodeBase(RelayKindUDPDgram, streamID, fw.remotePort, buf[:n])
		if err := fw.relay.send(fw.peerID, PayloadAppRelay, pkt); err != nil {
			fw.relay.udpDrops.Add(1)
			continue
		}
		fw.txBytes.Add(uint64(n))
		fw.relay.udpTXPkts.Add(1)
	}
}

func (fw *relayForward) getOrCreateUDP(ap netip.AddrPort) uint32 {
	now := time.Now().UnixNano()
	fw.mu.Lock()
	defer fw.mu.Unlock()
	if m, ok := fw.udpByAddr[ap]; ok {
		m.lastUsed.Store(now)
		return m.streamID
	}
	if len(fw.udpByAddr) >= MaxRelayUDPEntries {
		return 0
	}
	sid := fw.relay.nextStreamID()
	m := &udpClientMapping{streamID: sid, addr: ap}
	m.lastUsed.Store(now)
	fw.udpByAddr[ap] = m
	fw.udpByID[sid] = m
	fw.active.Store(int64(len(fw.udpByAddr)))
	return sid
}

func (fw *relayForward) deliverUDPReply(streamID uint32, data []byte) bool {
	fw.mu.Lock()
	m, ok := fw.udpByID[streamID]
	fw.mu.Unlock()
	if !ok || fw.udpConn == nil {
		return false
	}
	m.lastUsed.Store(time.Now().UnixNano())
	udpAddr := net.UDPAddrFromAddrPort(m.addr)
	if _, err := fw.udpConn.WriteTo(data, udpAddr); err != nil {
		return false
	}
	fw.rxBytes.Add(uint64(len(data)))
	fw.relay.udpRXPkts.Add(1)
	return true
}

func (fw *relayForward) gcUDP(now time.Time, ttl time.Duration) {
	fw.mu.Lock()
	for id, m := range fw.udpByID {
		if now.Sub(time.Unix(0, m.lastUsed.Load())) >= ttl {
			delete(fw.udpByID, id)
			delete(fw.udpByAddr, m.addr)
		}
	}
	fw.active.Store(int64(len(fw.udpByAddr)))
	fw.mu.Unlock()
}

// --- UDP remote target handler ---

type udpServerSession struct {
	relay    *AppRelay
	peerID   protocol.ClientId
	streamID uint32
	port     uint16
	conn     *net.UDPConn
	lastUsed atomic.Int64
	closed   atomic.Bool
}

func (u *udpServerSession) close() {
	if u.closed.CompareAndSwap(false, true) {
		if u.conn != nil {
			_ = u.conn.Close()
		}
	}
}

func (u *udpServerSession) readLoop() {
	buf := make([]byte, 2048)
	for {
		n, err := u.conn.Read(buf)
		if err != nil {
			if u.closed.Load() {
				return
			}
			continue
		}
		u.lastUsed.Store(time.Now().UnixNano())
		if n > u.relay.cfg.MaxUDPSize {
			u.relay.udpDrops.Add(1)
			continue
		}
		pkt := u.relay.encodeBase(RelayKindUDPDgram, u.streamID, u.port, buf[:n])
		if err := u.relay.send(u.peerID, PayloadAppRelay, pkt); err != nil {
			u.relay.udpDrops.Add(1)
			continue
		}
		u.relay.udpTXPkts.Add(1)
	}
}

func (r *AppRelay) handleUDPDgram(from protocol.ClientId, streamID uint32, port uint16, data []byte) {
	// First check whether this is a reply for an active local UDP forward.
	r.mu.Lock()
	var matchedFW *relayForward
	for _, fw := range r.forwards {
		if fw.proto == "udp" && fw.peerID == from {
			fw.mu.Lock()
			_, ok := fw.udpByID[streamID]
			fw.mu.Unlock()
			if ok {
				matchedFW = fw
				break
			}
		}
	}
	r.mu.Unlock()
	if matchedFW != nil {
		matchedFW.deliverUDPReply(streamID, data)
		return
	}

	// Otherwise treat as incoming request targeting an exposed UDP port.
	r.mu.Lock()
	target, allowed := r.exposes[exposeKey{proto: "udp", port: port}]
	r.mu.Unlock()
	if !allowed {
		r.deniedCount.Add(1)
		return
	}
	r.udpRXPkts.Add(1)

	if target == RelayEchoTarget {
		pkt := r.encodeBase(RelayKindUDPDgram, streamID, port, data)
		if err := r.send(from, PayloadAppRelay, pkt); err != nil {
			r.udpDrops.Add(1)
			return
		}
		r.udpTXPkts.Add(1)
		return
	}

	key := relayKey{peerID: from, streamID: streamID}
	r.mu.Lock()
	sess := r.udpTargets[key]
	if sess == nil {
		if len(r.udpTargets) >= MaxRelayUDPEntries*HardMaxNodes {
			r.mu.Unlock()
			r.udpDrops.Add(1)
			return
		}
		raddr, err := net.ResolveUDPAddr("udp", target)
		if err != nil {
			r.mu.Unlock()
			r.udpDrops.Add(1)
			return
		}
		conn, err := net.DialUDP("udp", nil, raddr)
		if err != nil {
			r.mu.Unlock()
			r.udpDrops.Add(1)
			return
		}
		sess = &udpServerSession{
			relay:    r,
			peerID:   from,
			streamID: streamID,
			port:     port,
			conn:     conn,
		}
		sess.lastUsed.Store(time.Now().UnixNano())
		r.udpTargets[key] = sess
		r.wg.Add(1)
		go func() {
			defer r.wg.Done()
			sess.readLoop()
		}()
	}
	r.mu.Unlock()
	sess.lastUsed.Store(time.Now().UnixNano())
	if _, err := sess.conn.Write(data); err != nil {
		r.udpDrops.Add(1)
	}
}

// --- Reliable selective-repeat TCP stream ---

type sentSegment struct {
	seq      uint32
	kind     uint8
	pkt      []byte
	sentAt   time.Time
	rto      time.Duration
	attempts int
}

type tcpStream struct {
	relay      *AppRelay
	peerID     protocol.ClientId
	streamID   uint32
	remotePort uint16
	conn       net.Conn
	initiator  bool
	fw         *relayForward

	echoMode bool

	mu             sync.Mutex
	openAcked      bool
	openWaitCh     chan uint16
	openWaitClosed bool
	nextTXSeq      uint32
	unacked        map[uint32]*sentSegment
	expectedRXSeq  uint32
	rxBuf          map[uint32][]byte
	deliverQ       [][]byte
	deliverFIN     bool
	deliverCh      chan struct{}
	remoteFINSeq   uint32
	remoteFINDone  chan struct{}
	remoteFINFired bool
	localFINSeq    uint32
	winCond        *sync.Cond
	closed         bool
	done           chan struct{}
}

func newTCPStream(r *AppRelay, peerID protocol.ClientId, streamID uint32, remotePort uint16, conn net.Conn, initiator bool, fw *relayForward) *tcpStream {
	s := &tcpStream{
		relay:         r,
		peerID:        peerID,
		streamID:      streamID,
		remotePort:    remotePort,
		conn:          conn,
		initiator:     initiator,
		fw:            fw,
		openWaitCh:    make(chan uint16, 1),
		nextTXSeq:     1,
		unacked:       make(map[uint32]*sentSegment),
		expectedRXSeq: 1,
		rxBuf:         make(map[uint32][]byte),
		deliverCh:     make(chan struct{}, 1),
		remoteFINDone: make(chan struct{}),
		done:          make(chan struct{}),
	}
	s.winCond = sync.NewCond(&s.mu)
	return s
}

func (s *tcpStream) start() {
	s.relay.wg.Add(2)
	go func() {
		defer s.relay.wg.Done()
		s.writeLoop()
	}()
	go func() {
		defer s.relay.wg.Done()
		s.run()
	}()
}

func (s *tcpStream) run() {
	defer s.cleanup()
	if s.initiator {
		if !s.waitOpenAck() {
			return
		}
	}
	if s.echoMode {
		select {
		case <-s.remoteFINDone:
		case <-s.done:
		}
		return
	}

	buf := make([]byte, s.relay.cfg.MaxTCPChunk)
	for {
		n, err := s.conn.Read(buf)
		if n > 0 {
			chunk := make([]byte, n)
			copy(chunk, buf[:n])
			if errSend := s.sendOrdered(RelayKindTCPData, chunk); errSend != nil {
				return
			}
			s.relay.tcpTXBytes.Add(uint64(n))
			if s.fw != nil {
				s.fw.txBytes.Add(uint64(n))
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				_ = s.sendOrdered(RelayKindTCPClose, nil)
				s.waitFlush(3 * time.Second)
				// Support half-close: keep reading peer responses until remote FIN arrives.
				select {
				case <-s.remoteFINDone:
				case <-s.done:
				}
			}
			return
		}
	}
}

func (s *tcpStream) signalDeliver() {
	select {
	case s.deliverCh <- struct{}{}:
	default:
	}
}

func (s *tcpStream) markRemoteFINLocked() {
	if !s.remoteFINFired {
		s.remoteFINFired = true
		close(s.remoteFINDone)
	}
}

func (s *tcpStream) writeLoop() {
	for {
		s.mu.Lock()
		if len(s.deliverQ) == 0 && !s.deliverFIN {
			if s.closed {
				s.mu.Unlock()
				return
			}
			s.mu.Unlock()
			select {
			case <-s.deliverCh:
				continue
			case <-s.done:
				return
			}
		}
		batch := s.deliverQ
		s.deliverQ = nil
		gotFIN := s.deliverFIN
		s.deliverFIN = false
		s.mu.Unlock()

		for _, chunk := range batch {
			if s.echoMode {
				s.relay.tcpRXBytes.Add(uint64(len(chunk)))
				if err := s.sendOrdered(RelayKindTCPData, chunk); err != nil {
					s.abortLocal(false)
					return
				}
				s.relay.tcpTXBytes.Add(uint64(len(chunk)))
			} else if len(chunk) > 0 {
				if _, err := s.conn.Write(chunk); err != nil {
					s.abortLocal(true)
					return
				}
				s.relay.tcpRXBytes.Add(uint64(len(chunk)))
				if s.fw != nil {
					s.fw.rxBytes.Add(uint64(len(chunk)))
				}
			}
		}
		if gotFIN {
			if s.echoMode {
				_ = s.sendOrdered(RelayKindTCPClose, nil)
				s.waitFlush(2 * time.Second)
				s.mu.Lock()
				s.markRemoteFINLocked()
				s.mu.Unlock()
				s.abortLocal(false)
				return
			}
			if tc, ok := s.conn.(*net.TCPConn); ok {
				_ = tc.CloseWrite()
			} else if s.conn != nil {
				_ = s.conn.Close()
			}
			s.mu.Lock()
			s.markRemoteFINLocked()
			bothDone := s.localFINSeq != 0
			s.mu.Unlock()
			if bothDone {
				s.waitFlush(2 * time.Second)
				s.abortLocal(false)
				return
			}
		}
	}
}

func (s *tcpStream) waitOpenAck() bool {
	openPkt := s.relay.encodeBase(RelayKindTCPOpen, s.streamID, s.remotePort, nil)
	for attempt := 0; attempt < 8; attempt++ {
		if err := s.relay.sendReliable(s.done, s.peerID, openPkt); err != nil {
			return false
		}
		t := time.NewTimer(s.relay.cfg.RTO)
		select {
		case status := <-s.openWaitCh:
			t.Stop()
			return status == RelayStatusOK
		case <-t.C:
		case <-s.done:
			t.Stop()
			return false
		case <-s.relay.stopCh:
			t.Stop()
			return false
		}
	}
	return false
}

func (s *tcpStream) sendOrdered(kind uint8, data []byte) error {
	s.mu.Lock()
	for len(s.unacked) >= s.relay.cfg.Window && !s.closed {
		s.winCond.Wait()
	}
	if s.closed {
		s.mu.Unlock()
		return ErrRelayClosed
	}
	seq := s.nextTXSeq
	s.nextTXSeq++
	if kind == RelayKindTCPClose {
		s.localFINSeq = seq
	}
	ack, sack := s.ackStateLocked()
	pkt := s.relay.encodeTCP(kind, s.streamID, seq, ack, sack, data)
	s.unacked[seq] = &sentSegment{
		seq:      seq,
		kind:     kind,
		pkt:      pkt,
		sentAt:   time.Now(),
		rto:      s.relay.cfg.RTO,
		attempts: 1,
	}
	s.mu.Unlock()
	return s.relay.sendReliable(s.done, s.peerID, pkt)
}

func (s *tcpStream) waitFlush(timeout time.Duration) {
	deadline := time.Now().Add(timeout)
	for {
		s.mu.Lock()
		empty := len(s.unacked) == 0 || s.closed
		s.mu.Unlock()
		if empty || time.Now().After(deadline) {
			return
		}
		t := time.NewTimer(25 * time.Millisecond)
		select {
		case <-t.C:
		case <-s.done:
			t.Stop()
			return
		}
	}
}

func (s *tcpStream) ackStateLocked() (ack uint32, sack uint32) {
	ack = s.expectedRXSeq - 1
	for seq := range s.rxBuf {
		if seq > s.expectedRXSeq {
			diff := seq - s.expectedRXSeq - 1
			if diff < 32 {
				sack |= 1 << diff
			}
		}
	}
	return ack, sack
}

func (s *tcpStream) sendAckOnly() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	ack, sack := s.ackStateLocked()
	s.mu.Unlock()
	pkt := s.relay.encodeTCP(RelayKindTCPAck, s.streamID, 0, ack, sack, nil)
	_ = s.relay.send(s.peerID, PayloadAppRelay, pkt)
}

func (s *tcpStream) processAck(ack, sack uint32) {
	s.mu.Lock()
	changed := false
	for seq := range s.unacked {
		if seq <= ack {
			delete(s.unacked, seq)
			changed = true
			continue
		}
		// SACK bit i marks receipt of seq = ack + 2 + i (ack+1 is the missing expectedRXSeq hole).
		if seq > ack+1 {
			diff := seq - ack - 2
			if diff < 32 && (sack&(1<<diff)) != 0 {
				delete(s.unacked, seq)
				changed = true
			}
		}
	}
	if changed {
		s.winCond.Broadcast()
	}
	s.mu.Unlock()
}

func (s *tcpStream) tickRetransmit(now time.Time) {
	var toSend [][]byte
	var giveUp bool
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	for _, seg := range s.unacked {
		if now.Sub(seg.sentAt) < seg.rto {
			continue
		}
		if seg.attempts >= 12 {
			giveUp = true
			break
		}
		seg.attempts++
		seg.sentAt = now
		seg.rto *= 2
		if seg.rto > 1500*time.Millisecond {
			seg.rto = 1500 * time.Millisecond
		}
		toSend = append(toSend, seg.pkt)
	}
	s.mu.Unlock()

	if giveUp {
		s.abortLocal(true)
		return
	}
	for _, pkt := range toSend {
		if err := s.relay.send(s.peerID, PayloadAppRelay, pkt); err == nil {
			s.relay.tcpRetrans.Add(1)
		}
	}
}

func (s *tcpStream) handleSegment(kind uint8, seq, ack, sack uint32, data []byte) {
	s.processAck(ack, sack)
	if kind == RelayKindTCPAck || seq == 0 {
		return
	}

	enqueued := false
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	if seq < s.expectedRXSeq || seq >= s.expectedRXSeq+uint32(s.relay.cfg.Window*2) {
		s.mu.Unlock()
		s.sendAckOnly()
		return
	}
	if kind == RelayKindTCPClose {
		s.remoteFINSeq = seq
		s.rxBuf[seq] = nil
	} else {
		cp := make([]byte, len(data))
		copy(cp, data)
		s.rxBuf[seq] = cp
	}

	for {
		chunk, exists := s.rxBuf[s.expectedRXSeq]
		if !exists {
			break
		}
		delete(s.rxBuf, s.expectedRXSeq)
		if s.remoteFINSeq != 0 && s.expectedRXSeq == s.remoteFINSeq {
			s.expectedRXSeq++
			s.deliverFIN = true
			enqueued = true
			break
		}
		s.expectedRXSeq++
		s.deliverQ = append(s.deliverQ, chunk)
		enqueued = true
	}
	s.mu.Unlock()

	s.sendAckOnly()
	if enqueued {
		s.signalDeliver()
	}
}

func (s *tcpStream) deliverOpenAck(status uint16) {
	s.mu.Lock()
	if s.openAcked || s.closed {
		s.mu.Unlock()
		return
	}
	s.openAcked = true
	if !s.openWaitClosed {
		s.openWaitClosed = true
		s.openWaitCh <- status
		close(s.openWaitCh)
	}
	s.mu.Unlock()
}

func (s *tcpStream) abortLocal(sendReset bool) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	close(s.done)
	s.markRemoteFINLocked()
	if !s.openWaitClosed {
		s.openWaitClosed = true
		close(s.openWaitCh)
	}
	s.winCond.Broadcast()
	s.mu.Unlock()

	if sendReset {
		pkt := s.relay.encodeBase(RelayKindTCPReset, s.streamID, RelayStatusOK, nil)
		_ = s.relay.send(s.peerID, PayloadAppRelay, pkt)
	}
	if s.conn != nil {
		_ = s.conn.Close()
	}
}

func (s *tcpStream) cleanup() {
	s.abortLocal(false)
	s.relay.mu.Lock()
	k := relayKey{peerID: s.peerID, streamID: s.streamID}
	if cur, ok := s.relay.tcpStreams[k]; ok && cur == s {
		delete(s.relay.tcpStreams, k)
	}
	s.relay.mu.Unlock()
	if s.fw != nil {
		s.fw.active.Add(-1)
	}
}

func (r *AppRelay) handleTCPOpen(from protocol.ClientId, streamID uint32, port uint16) {
	if streamID == 0 {
		return
	}
	key := relayKey{peerID: from, streamID: streamID}
	r.mu.Lock()
	if _, exists := r.tcpStreams[key]; exists {
		r.mu.Unlock()
		ack := r.encodeBase(RelayKindTCPOpenAck, streamID, RelayStatusOK, nil)
		_ = r.send(from, PayloadAppRelay, ack)
		return
	}
	target, allowed := r.exposes[exposeKey{proto: "tcp", port: port}]
	if !allowed {
		r.mu.Unlock()
		r.deniedCount.Add(1)
		ack := r.encodeBase(RelayKindTCPOpenAck, streamID, RelayStatusDenied, nil)
		_ = r.send(from, PayloadAppRelay, ack)
		return
	}
	if r.countPeerStreamsLocked(from)+len(r.tcpDialing) >= MaxRelayStreamsPerPeer {
		r.mu.Unlock()
		ack := r.encodeBase(RelayKindTCPOpenAck, streamID, RelayStatusLimit, nil)
		_ = r.send(from, PayloadAppRelay, ack)
		return
	}
	if target == RelayEchoTarget {
		s := newTCPStream(r, from, streamID, port, nil, false, nil)
		s.echoMode = true
		r.tcpStreams[key] = s
		r.mu.Unlock()
		ack := r.encodeBase(RelayKindTCPOpenAck, streamID, RelayStatusOK, nil)
		_ = r.send(from, PayloadAppRelay, ack)
		s.start()
		return
	}
	if r.tcpDialing[key] {
		r.mu.Unlock()
		return
	}
	r.tcpDialing[key] = true
	r.wg.Add(1)
	r.mu.Unlock()

	// Dial asynchronously so transport.readLoop never stalls on slow/unreachable targets.
	go func() {
		defer r.wg.Done()
		defer func() {
			r.mu.Lock()
			delete(r.tcpDialing, key)
			r.mu.Unlock()
		}()
		conn, err := net.DialTimeout("tcp", target, r.cfg.DialTimeout)
		if err != nil {
			ack := r.encodeBase(RelayKindTCPOpenAck, streamID, RelayStatusDial, nil)
			_ = r.send(from, PayloadAppRelay, ack)
			return
		}
		r.mu.Lock()
		if r.closed.Load() {
			r.mu.Unlock()
			_ = conn.Close()
			return
		}
		if _, exists := r.tcpStreams[key]; exists {
			r.mu.Unlock()
			_ = conn.Close()
			ack := r.encodeBase(RelayKindTCPOpenAck, streamID, RelayStatusOK, nil)
			_ = r.send(from, PayloadAppRelay, ack)
			return
		}
		s := newTCPStream(r, from, streamID, port, conn, false, nil)
		r.tcpStreams[key] = s
		r.mu.Unlock()

		ack := r.encodeBase(RelayKindTCPOpenAck, streamID, RelayStatusOK, nil)
		_ = r.send(from, PayloadAppRelay, ack)
		s.start()
	}()
}

func (r *AppRelay) handleTCPOpenAck(from protocol.ClientId, streamID uint32, status uint16, _ []byte) {
	r.mu.Lock()
	s := r.tcpStreams[relayKey{peerID: from, streamID: streamID}]
	r.mu.Unlock()
	if s == nil {
		return
	}
	s.deliverOpenAck(status)
	if status != RelayStatusOK {
		s.abortLocal(false)
	}
}

func (r *AppRelay) handleTCPSegment(from protocol.ClientId, streamID uint32, kind uint8, seq, ack, sack uint32, data []byte) {
	r.mu.Lock()
	s := r.tcpStreams[relayKey{peerID: from, streamID: streamID}]
	r.mu.Unlock()
	if s == nil {
		return
	}
	s.handleSegment(kind, seq, ack, sack, data)
}

func (r *AppRelay) handleTCPReset(from protocol.ClientId, streamID uint32) {
	r.mu.Lock()
	s := r.tcpStreams[relayKey{peerID: from, streamID: streamID}]
	r.mu.Unlock()
	if s == nil {
		return
	}
	s.abortLocal(false)
}
