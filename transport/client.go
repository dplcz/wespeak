package transport

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"ts3client/internal/command"
	"ts3client/internal/crypto"
	"ts3client/internal/packet"
	"ts3client/internal/quicklz"
	"ts3client/protocol"
)

// ErrConnectionClosed is returned when an operation fails because the transport connection closed.
var ErrConnectionClosed = errors.New("ts3: connection closed")

// ErrKeepaliveTimeout is returned when no valid packets arrive from the server within KeepaliveTimeout.
var ErrKeepaliveTimeout = errors.New("ts3: server keepalive timeout")

// ErrMigrationFailed is returned when MigrateSession receives no valid server response after probing.
var ErrMigrationFailed = errors.New("ts3: session migration probe timed out")

type ackGenTracker struct {
	initialized bool
	lastPId     uint16
	genID       uint32
}

func (t *ackGenTracker) estimate(pID uint16) uint32 {
	if !t.initialized {
		return 0
	}
	if t.lastPId > 60000 && pID < 5000 {
		return t.genID + 1
	}
	if t.lastPId < 5000 && pID > 60000 && t.genID > 0 {
		return t.genID - 1
	}
	return t.genID
}

func (t *ackGenTracker) observe(pID uint16, genID uint32) {
	if !t.initialized {
		t.initialized = true
		t.lastPId = pID
		t.genID = genID
		return
	}
	cur := (uint64(t.genID) << 16) | uint64(t.lastPId)
	seen := (uint64(genID) << 16) | uint64(pID)
	if seen > cur {
		t.lastPId = pID
		t.genID = genID
	}
}

type pendingPacket struct {
	pType       packet.PacketType
	pID         uint16
	wire        []byte
	firstSent   time.Time
	lastSent    time.Time
	backoff     time.Duration
	resendCount int
}

const (
	maxReorderBufferPackets  = 512
	maxFragmentedCommandSize = 4 * 1024 * 1024 // Matches quicklz.maxDecompSize.
)

type commandStream struct {
	initialized bool
	nextPId     uint16
	genID       uint32
	buffer      map[uint16]bufferedFragment

	inFrag         bool
	fragCompressed bool
	fragOverflow   bool
	fragBuf        []byte
}

type bufferedFragment struct {
	flags uint8
	data  []byte
}

func newCommandStream(startAt uint16, initialized bool) *commandStream {
	return &commandStream{
		initialized: initialized,
		nextPId:     startAt,
		buffer:      make(map[uint16]bufferedFragment),
	}
}

// Client is a low-level TeamSpeak 3 UDP protocol client handling handshake,
// encryption, fragmentation, selective-repeat ARQ, Ping/Pong, and commands.
type Client struct {
	cfg            Config
	conn           *net.UDPConn
	sockGen        uint64
	remoteAddrPort netip.AddrPort
	localIP        netip.Addr
	remoteIP       string
	identity       *crypto.Identity
	session        *crypto.Session
	serverInfo     ServerInfo

	mu          sync.Mutex
	clientID    uint16
	outPId      [9]uint16
	outGenID    [9]uint32
	pending     map[uint32]*pendingPacket // key = (uint32(pType)<<16) | uint32(pID)
	cmdIn       *commandStream
	cmdLowIn    *commandStream
	ackIn        ackGenTracker
	ackLowIn     ackGenTracker
	voiceInGen   ackGenTracker
	whisperInGen ackGenTracker
	pingFlags          uint8
	connected          bool
	disconnecting      bool
	closed             bool
	disconnectNotified bool
	lastAckTime        time.Time
	lastServerPacketAt time.Time
	serverPacketSeq    uint64

	// return_code request/response waiters
	rcSeq      atomic.Uint64
	waitMu     sync.Mutex
	waitClosed bool
	waiters    map[string]chan *protocol.CommandError

	// Handshake coordination channels
	handshakeCh chan *packet.S2CPacket
	loginDoneCh chan error
	inHandshake atomic.Bool

	// Basic & sliding-window stats for setconnectioninfo and local telemetry
	statsMu                  sync.Mutex
	connectedAt              time.Time
	packetsSentSpeech        uint64
	bytesSentSpeech          uint64
	packetsSentData          uint64
	bytesSentData            uint64
	packetsSentCtrl          uint64
	bytesSentCtrl            uint64
	packetsRetransmittedCtrl uint64
	packetsSentKeep          uint64
	bytesSentKeep            uint64
	packetsRecvSpeech        uint64
	bytesRecvSpeech          uint64
	packetsRecvData          uint64
	bytesRecvData            uint64
	packetsRecvCtrl          uint64
	bytesRecvCtrl            uint64
	packetsRecvKeep          uint64
	bytesRecvKeep            uint64
	txRing                   trafficRing
	rxRing                   trafficRing
	pings                    pingTracker
	lastServerPongAt         time.Time

	stopCh chan struct{}
	wg     sync.WaitGroup
}

// Dial connects to a TS3 server, completes both low-level and high-level handshakes,
// logs in with clientinit, and waits for initserver.
func Dial(ctx context.Context, cfg Config) (*Client, error) {
	cfg.applyDefaults()

	connCtx, cancel := context.WithTimeout(ctx, cfg.ConnectTimeout)
	defer cancel()

	candidates, err := resolveServerCandidates(connCtx, cfg.Address, netServerResolver{r: net.DefaultResolver}, cfg.Logger)
	if err != nil {
		return nil, err
	}

	id := cfg.Identity
	if id == nil {
		cfg.Logger.Printf("[identity] generating P-256 identity (mining security level >= %d)...", cfg.MinSecurityLevel)
		t0 := time.Now()
		id, err = crypto.GenerateIdentity(cfg.MinSecurityLevel)
		if err != nil {
			return nil, err
		}
		uid, _ := id.UID()
		lvl, _ := id.SecurityLevel()
		cfg.Logger.Printf("[identity] ready in %s | UID=%s | level=%d | offset=%d",
			time.Since(t0).Round(time.Millisecond), uid, lvl, id.KeyOffset)
	} else {
		uid, _ := id.UID()
		lvl, _ := id.SecurityLevel()
		cfg.Logger.Printf("[identity] loaded | UID=%s | level=%d | offset=%d", uid, lvl, id.KeyOffset)
	}

	var lastErr error
	for i, cand := range candidates {
		remoteAddrPort := normalizeAddrPort(cand.udpAddr.AddrPort())
		udpConn, err := openUnconnectedUDP(remoteAddrPort)
		if err != nil {
			lastErr = fmt.Errorf("ts3: listen UDP for %s: %w", cand.udpAddr, err)
			if i < len(candidates)-1 {
				cfg.Logger.Printf("[dns] open UDP socket for %s (%s) failed: %v; trying next candidate", cand.target, cand.udpAddr, err)
			}
			continue
		}

		c := &Client{
			cfg:                cfg,
			conn:               udpConn,
			remoteAddrPort:     remoteAddrPort,
			localIP:            probeRouteLocalIP(remoteAddrPort),
			remoteIP:           cand.udpAddr.IP.String(),
			identity:           id,
			session:            crypto.NewSession(),
			pending:            make(map[uint32]*pendingPacket),
			cmdIn:              newCommandStream(1, true),  // PId=0 is initivexpand(2), next is 1 (initserver)
			cmdLowIn:           newCommandStream(0, false), // Initialize on first CommandLow packet
			pingFlags:          packet.FlagUnencrypted,
			waiters:            make(map[string]chan *protocol.CommandError),
			handshakeCh:        make(chan *packet.S2CPacket, 32),
			loginDoneCh:        make(chan error, 1),
			pings:              newPingTracker(),
			stopCh:             make(chan struct{}),
			connectedAt:        time.Now(),
			lastAckTime:        time.Now(),
			lastServerPacketAt: time.Now(),
		}
		// Per ts3protocol.md §1.9.1: all Packet IDs start at 1 unless otherwise specified.
		// TypeCommand starts at 0 (clientinitiv in Init4) and TypeAck starts at 0 (Ack for initivexpand(2)).
		c.outPId[packet.TypeVoice] = 1
		c.outPId[packet.TypeVoiceWhisper] = 1
		c.outPId[packet.TypeCommandLow] = 1
		c.outPId[packet.TypePing] = 1
		c.outPId[packet.TypePong] = 1
		c.outPId[packet.TypeAckLow] = 1
		c.inHandshake.Store(true)

		// Start UDP reader loop
		c.wg.Add(1)
		go c.readLoop()

		attemptCtx, attemptCancel := candidateAttemptContext(connCtx, len(candidates)-i)
		err = c.performHandshakeAndLogin(attemptCtx)
		attemptCancel()
		if err == nil {
			return c, nil
		}

		_ = c.Close()
		lastErr = err
		if i < len(candidates)-1 && shouldRetryNextCandidate(connCtx, err) {
			cfg.Logger.Printf("[dns] candidate %s (%s) failed (%v); trying next candidate", cand.target, cand.udpAddr, err)
			continue
		}
		return nil, err
	}

	return nil, lastErr
}

// ServerInfo returns server details learned from initserver.
func (c *Client) ServerInfo() ServerInfo {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.serverInfo
}

// LocalIP returns the local UDP source IP used to reach the server at dial time
// or after the last successful socket migration, or an invalid Addr if unavailable.
func (c *Client) LocalIP() netip.Addr {
	c.mu.Lock()
	ip := c.localIP
	conn := c.conn
	c.mu.Unlock()
	if ip.IsValid() && !ip.IsUnspecified() {
		return ip
	}
	if conn == nil {
		return netip.Addr{}
	}
	addr, ok := conn.LocalAddr().(*net.UDPAddr)
	if !ok || addr == nil {
		return netip.Addr{}
	}
	ip = addr.AddrPort().Addr().Unmap()
	if !ip.IsValid() || ip.IsUnspecified() {
		return netip.Addr{}
	}
	return ip
}

// RemoteIP returns the UDP server peer IP, including any IPv6 interface zone.
func (c *Client) RemoteIP() netip.Addr {
	c.mu.Lock()
	ap := c.remoteAddrPort
	conn := c.conn
	c.mu.Unlock()
	if ap.IsValid() {
		return ap.Addr()
	}
	if conn == nil {
		return netip.Addr{}
	}
	addr, ok := conn.RemoteAddr().(*net.UDPAddr)
	if !ok || addr == nil {
		return netip.Addr{}
	}
	return addr.AddrPort().Addr().Unmap()
}

// Done closes when this particular transport shuts down, including on reconnect.
func (c *Client) Done() <-chan struct{} { return c.stopCh }

// ClientID returns the assigned client ID learned from initserver.
func (c *Client) ClientID() uint16 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.clientID
}

// PingRTT returns the latest measured Ping/Pong round-trip time.
func (c *Client) PingRTT() time.Duration {
	c.statsMu.Lock()
	ms := c.pings.lastRTTMs
	c.statsMu.Unlock()
	return time.Duration(ms * float64(time.Millisecond))
}

func (c *Client) pingExpireDuration() time.Duration {
	if c.cfg.KeepaliveTimeout > 0 && c.cfg.KeepaliveTimeout < defaultPingExpire {
		return c.cfg.KeepaliveTimeout
	}
	return defaultPingExpire
}

// Stats returns a snapshot of speech, control, keepalive counters, ping jitter/loss, and bandwidth rates.
func (c *Client) Stats() ConnectionStats {
	now := time.Now()
	c.statsMu.Lock()
	defer c.statsMu.Unlock()

	c.pings.prune(now, c.pingExpireDuration())
	tx1s, tx1m := c.txRing.rates(now, c.connectedAt)
	rx1s, rx1m := c.rxRing.rates(now, c.connectedAt)

	return ConnectionStats{
		ConnectedAt:                   c.connectedAt,
		PingRTT:                       time.Duration(c.pings.lastRTTMs * float64(time.Millisecond)),
		PingDeviation:                 time.Duration(c.pings.deviationMs() * float64(time.Millisecond)),
		PingsSent:                     c.pings.pingsSent,
		PongsReceived:                 c.pings.pongsRecv,
		PingsLost:                     c.pings.pingsLost,
		PingLossRate:                  c.pings.lossRate(),
		PacketsRetransmittedCtrl:      c.packetsRetransmittedCtrl,
		PacketsSentSpeech:             c.packetsSentSpeech,
		BytesSentSpeech:               c.bytesSentSpeech,
		PacketsRecvSpeech:             c.packetsRecvSpeech,
		BytesRecvSpeech:               c.bytesRecvSpeech,
		PacketsSentData:               c.packetsSentData,
		BytesSentData:                 c.bytesSentData,
		PacketsRecvData:               c.packetsRecvData,
		BytesRecvData:                 c.bytesRecvData,
		PacketsSentCtrl:               c.packetsSentCtrl,
		BytesSentCtrl:                 c.bytesSentCtrl,
		PacketsRecvCtrl:               c.packetsRecvCtrl,
		BytesRecvCtrl:                 c.bytesRecvCtrl,
		PacketsSentKeep:               c.packetsSentKeep,
		BytesSentKeep:                 c.bytesSentKeep,
		PacketsRecvKeep:               c.packetsRecvKeep,
		BytesRecvKeep:                 c.bytesRecvKeep,
		BandwidthSentLastSecondSpeech: tx1s.speech,
		BandwidthSentLastSecondCtrl:   tx1s.ctrl,
		BandwidthSentLastSecondKeep:   tx1s.keep,
		BandwidthSentLastSecondTotal:  tx1s.total,
		BandwidthSentLastMinuteSpeech: tx1m.speech,
		BandwidthSentLastMinuteCtrl:   tx1m.ctrl,
		BandwidthSentLastMinuteKeep:   tx1m.keep,
		BandwidthSentLastMinuteTotal:  tx1m.total,
		BandwidthRecvLastSecondSpeech: rx1s.speech,
		BandwidthRecvLastSecondCtrl:   rx1s.ctrl,
		BandwidthRecvLastSecondKeep:   rx1s.keep,
		BandwidthRecvLastSecondTotal:  rx1s.total,
		BandwidthRecvLastMinuteSpeech: rx1m.speech,
		BandwidthRecvLastMinuteCtrl:   rx1m.ctrl,
		BandwidthRecvLastMinuteKeep:   rx1m.keep,
		BandwidthRecvLastMinuteTotal:  rx1m.total,
	}
}

// Identity returns the client's P-256 identity.
func (c *Client) Identity() *crypto.Identity {
	return c.identity
}

// SendCommand queues and sends a high-priority C2S command encrypted with SharedIV.
func (c *Client) SendCommand(cmdStr string) error {
	return c.sendCommandRaw(packet.TypeCommand, []byte(cmdStr), false)
}

// SendCommandLow queues and sends a low-priority C2S command (PacketTypeCommandLow) encrypted with SharedIV.
func (c *Client) SendCommandLow(cmdStr string) error {
	return c.sendCommandRaw(packet.TypeCommandLow, []byte(cmdStr), false)
}

// SendMessage encodes and sends a typed C2S protocol message using its declared channel (Command or CommandLow).
func (c *Client) SendMessage(msg protocol.C2SMessage) error {
	if msg == nil {
		return errors.New("ts3: nil C2S message")
	}
	if msg.IsLow() {
		return c.SendCommandLow(msg.EncodeString())
	}
	return c.SendCommand(msg.EncodeString())
}

// SendCommandAndWait attaches a unique return_code to cmdStr, sends it on Command,
// and waits for the matching server `error` response. Returns *protocol.TS3Error on non-zero TS3 error codes.
func (c *Client) SendCommandAndWait(ctx context.Context, cmdStr string) error {
	return c.sendAndWait(ctx, packet.TypeCommand, cmdStr)
}

// SendCommandLowAndWait attaches a unique return_code to cmdStr, sends it on CommandLow,
// and waits for the matching server `error` response.
func (c *Client) SendCommandLowAndWait(ctx context.Context, cmdStr string) error {
	return c.sendAndWait(ctx, packet.TypeCommandLow, cmdStr)
}

// SendMessageAndWait encodes a typed C2S message with a unique return_code, sends it,
// and waits for the server's `error` acknowledgement.
func (c *Client) SendMessageAndWait(ctx context.Context, msg protocol.C2SMessage) error {
	if msg == nil {
		return errors.New("ts3: nil C2S message")
	}
	pType := packet.TypeCommand
	if msg.IsLow() {
		pType = packet.TypeCommandLow
	}
	return c.sendAndWait(ctx, pType, msg.EncodeString())
}

func (c *Client) sendAndWait(ctx context.Context, pType packet.PacketType, cmdStr string) error {
	rc := fmt.Sprintf("g%d", c.rcSeq.Add(1))
	ch := make(chan *protocol.CommandError, 1)

	c.waitMu.Lock()
	if c.waitClosed {
		c.waitMu.Unlock()
		return ErrConnectionClosed
	}
	c.waiters[rc] = ch
	c.waitMu.Unlock()

	defer func() {
		c.waitMu.Lock()
		delete(c.waiters, rc)
		c.waitMu.Unlock()
	}()

	wireCmd := command.AppendReturnCode(cmdStr, rc)
	if err := c.sendCommandRaw(pType, []byte(wireCmd), false); err != nil {
		return err
	}

	select {
	case ce, ok := <-ch:
		if !ok {
			return ErrConnectionClosed
		}
		if tsErr := ce.ToError(); tsErr != nil {
			return tsErr
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-c.stopCh:
		return ErrConnectionClosed
	}
}

func (c *Client) failAllWaiters() {
	c.waitMu.Lock()
	if !c.waitClosed {
		c.waitClosed = true
		for rc, ch := range c.waiters {
			close(ch)
			delete(c.waiters, rc)
		}
	}
	c.waitMu.Unlock()
}

// SendTextMessage sends a chat message (targetMode: 1=Client, 2=Channel, 3=Server).
func (c *Client) SendTextMessage(targetMode int, targetClientID uint16, msg string) error {
	m := &protocol.SendTextMessage{
		Target:  protocol.TextMessageTargetMode(targetMode),
		Message: msg,
	}
	if protocol.TextMessageTargetMode(targetMode) == protocol.TextMessageTargetModeClient {
		m.TargetClientId = protocol.Ptr(protocol.ClientId(targetClientID))
	}
	return c.SendMessage(m)
}

// Disconnect gracefully sends clientdisconnect, waits briefly for server UDP Ack
// (with ARQ retransmit fallback), and closes the UDP connection.
func (c *Client) Disconnect(reasonMsg string) error {
	return c.disconnect(reasonMsg, 600*time.Millisecond, 150*time.Millisecond)
}

// DisconnectFast sends clientdisconnect and waits at most ackTimeout for server
// UDP Ack before closing the socket, minimizing exit latency for OS task removal.
func (c *Client) DisconnectFast(reasonMsg string, ackTimeout time.Duration) error {
	if ackTimeout <= 0 {
		ackTimeout = 200 * time.Millisecond
	}
	return c.disconnect(reasonMsg, ackTimeout, 40*time.Millisecond)
}

func (c *Client) disconnect(reasonMsg string, ackTimeout, sendFailSleep time.Duration) error {
	c.mu.Lock()
	alreadyClosed := c.closed
	wasConnected := c.connected
	c.disconnecting = true
	c.mu.Unlock()

	if !alreadyClosed && wasConnected {
		m := &protocol.Disconnect{
			Reason: protocol.Ptr(protocol.ReasonClientdisconnect),
		}
		if reasonMsg != "" {
			m.ReasonMessage = protocol.Ptr(reasonMsg)
		}
		if keys, err := c.sendMessageTracked(m); err == nil && len(keys) > 0 {
			c.waitPendingAcked(keys, ackTimeout)
		} else {
			time.Sleep(sendFailSleep)
		}
	}
	return c.Close()
}

func (c *Client) sendMessageTracked(msg protocol.C2SMessage) ([]uint32, error) {
	if msg == nil {
		return nil, errors.New("ts3: nil C2S message")
	}
	pType := packet.TypeCommand
	if msg.IsLow() {
		pType = packet.TypeCommandLow
	}
	return c.sendCommandRawTracked(pType, []byte(msg.EncodeString()), false)
}

func (c *Client) waitPendingAcked(keys []uint32, timeout time.Duration) {
	deadline := time.Now().Add(timeout)
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		c.mu.Lock()
		closed := c.closed
		remaining := 0
		for _, k := range keys {
			if _, ok := c.pending[k]; ok {
				remaining++
			}
		}
		c.mu.Unlock()
		if closed || remaining == 0 || time.Now().After(deadline) {
			return
		}
		select {
		case <-c.stopCh:
			return
		case <-ticker.C:
		}
	}
}

// Close immediately closes the client socket and background goroutines.
func (c *Client) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	conn := c.conn
	c.mu.Unlock()

	c.failAllWaiters()
	close(c.stopCh)
	var err error
	if conn != nil {
		err = conn.Close()
	}
	c.wg.Wait()
	return err
}

func (c *Client) nextOutIDLocked(pType packet.PacketType) (uint16, uint32) {
	id := c.outPId[pType]
	gen := c.outGenID[pType]
	c.outPId[pType]++
	if c.outPId[pType] == 0 {
		// Next packet will use gen+1; current packet still uses gen.
		// Wait: ts3protocol.md §1.9.2 says when id overflows from 65535 to 0, gen increments
		// and applies immediately to packet 0.
		c.outGenID[pType]++
	}
	return id, gen
}

// SendVoice sends a C2S Voice (0x00) payload, automatically encrypting with SharedIV
// or stamping FlagUnencrypted + SharedMac depending on encrypted.
func (c *Client) SendVoice(payload []byte, encrypted bool) (uint16, error) {
	return c.SendVoicePayload(packet.TypeVoice, 0, payload, encrypted)
}

// SendVoiceWhisper sends a C2S VoiceWhisper (0x01) payload with FlagNewProtocol set when newProtocol is true.
func (c *Client) SendVoiceWhisper(payload []byte, newProtocol bool, encrypted bool) (uint16, error) {
	var flags uint8
	if newProtocol {
		flags |= packet.FlagNewProtocol
	}
	return c.sendVoicePayload(packet.TypeVoiceWhisper, flags, payload, encrypted, false)
}

// MaxJumboWhisperWireSize caps opt-in experimental single-packet VoiceWhisper(NP=0) datagrams
// below typical Ethernet IPv4 UDP MTU (1500 - 20 - 8 = 1472) to avoid IP fragmentation.
// Regular voice/whisper sends remain strictly capped at packet.MaxPacketSize (500 B).
const (
	MaxJumboWhisperWireSize = 1400
	MaxJumboWhisperPayload  = MaxJumboWhisperWireSize - packet.C2SHeaderSize
)

// SendDataWhisper sends a non-voice C2S VoiceWhisper payload (e.g. experimental VLAN WVL1)
// using separate PacketsSentData/BytesSentData counters so speech stats reported via
// setconnectioninfo are not polluted.
func (c *Client) SendDataWhisper(payload []byte, newProtocol bool, encrypted bool) (uint16, error) {
	var flags uint8
	if newProtocol {
		flags |= packet.FlagNewProtocol
	}
	return c.sendVoicePayload(packet.TypeVoiceWhisper, flags, payload, encrypted, true)
}

// SendDataWhisperJumbo sends an opt-in experimental non-voice C2S VoiceWhisper payload up to
// MaxJumboWhisperPayload (1387 B; total UDP <= 1400 B). Callers must only enable this on
// self-hosted test servers; official TS3 protocol specifies 500 B max UDP packet size.
func (c *Client) SendDataWhisperJumbo(payload []byte, newProtocol bool, encrypted bool) (uint16, error) {
	var flags uint8
	if newProtocol {
		flags |= packet.FlagNewProtocol
	}
	return c.sendVoicePayloadWithLimit(packet.TypeVoiceWhisper, flags, payload, encrypted, true, MaxJumboWhisperPayload)
}

// SendVoicePayload sends a C2S Voice or VoiceWhisper UDP datagram using the packet type's
// independent PId/GenId counter without ARQ retransmission (ts3protocol.md §1.11).
func (c *Client) SendVoicePayload(pType packet.PacketType, flags uint8, payload []byte, encrypted bool) (uint16, error) {
	return c.sendVoicePayload(pType, flags, payload, encrypted, false)
}

func (c *Client) sendVoicePayload(pType packet.PacketType, flags uint8, payload []byte, encrypted bool, countAsData bool) (uint16, error) {
	return c.sendVoicePayloadWithLimit(pType, flags, payload, encrypted, countAsData, packet.MaxC2SPayload)
}

func (c *Client) sendVoicePayloadWithLimit(pType packet.PacketType, flags uint8, payload []byte, encrypted bool, countAsData bool, maxPayload int) (uint16, error) {
	if pType != packet.TypeVoice && pType != packet.TypeVoiceWhisper {
		return 0, fmt.Errorf("ts3: SendVoicePayload requires Voice or VoiceWhisper type, got %s", pType)
	}
	if len(payload) > maxPayload {
		return 0, fmt.Errorf("ts3: voice payload %dB exceeds max %dB", len(payload), maxPayload)
	}

	// Preserve only valid voice flags (NewProtocol for NP=1 Whisper); encryption bit is controlled by encrypted.
	cleanFlags := flags & packet.FlagNewProtocol
	if !encrypted {
		cleanFlags |= packet.FlagUnencrypted
	}

	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return 0, ErrConnectionClosed
	}
	cid := c.clientID
	pID, genID := c.nextOutIDLocked(pType)
	c.mu.Unlock()

	hdr := packet.C2SHeader{
		PId:   pID,
		CId:   cid,
		Flags: cleanFlags,
		Type:  pType,
	}

	var wireBuf [packet.MaxPacketSize]byte
	var wire []byte
	buf := wireBuf[:]
	if len(payload) > packet.MaxC2SPayload {
		buf = make([]byte, packet.C2SHeaderSize+len(payload))
	}
	if !encrypted {
		hdr.MAC = c.session.SharedMac()
		wire = hdr.EncodeTo(buf[:0], payload)
	} else {
		meta := hdr.Meta()
		ct, mac, err := c.session.EncryptC2STo(buf[packet.C2SHeaderSize:packet.C2SHeaderSize], byte(pType), pID, genID, meta[:], payload, false)
		if err != nil {
			return 0, fmt.Errorf("ts3: encrypt %s pid=%d gen=%d: %w", pType, pID, genID, err)
		}
		hdr.MAC = mac
		hdr.WriteTo(buf[:packet.C2SHeaderSize])
		wire = buf[:packet.C2SHeaderSize+len(ct)]
	}

	if c.cfg.DebugPackets {
		c.cfg.Logger.Printf("[tx] %s pid=%d gen=%d flags=0x%02x enc=%v payload=%dB",
			pType, pID, genID, cleanFlags, encrypted, len(payload))
	}
	if err := c.writeVoiceRaw(wire, countAsData); err != nil {
		return 0, err
	}
	return pID, nil
}

func (c *Client) writeToRemote(wire []byte) error {
	c.mu.Lock()
	conn := c.conn
	dst := c.remoteAddrPort
	c.mu.Unlock()
	if conn == nil {
		return ErrConnectionClosed
	}
	if !dst.IsValid() {
		_, err := conn.Write(wire)
		return err
	}
	_, err := conn.WriteToUDPAddrPort(wire, dst)
	return err
}

func (c *Client) writeVoiceRaw(wire []byte, countAsData bool) error {
	err := c.writeToRemote(wire)
	if err != nil {
		c.reportWriteError(err)
		return err
	}
	now := time.Now()
	n := uint64(len(wire))
	c.statsMu.Lock()
	if countAsData {
		c.packetsSentData++
		c.bytesSentData += n
	} else {
		c.packetsSentSpeech++
		c.bytesSentSpeech += n
		c.txRing.add(now, n, 0, 0)
	}
	c.statsMu.Unlock()
	return nil
}

// writeInitRaw transmits a pre-session TypeInit handshake datagram without counting it
// toward post-session control packet statistics reported via setconnectioninfo.
func (c *Client) writeInitRaw(wire []byte) error {
	return c.writeToRemote(wire)
}

func (c *Client) writeRaw(wire []byte, isKeepalive bool) error {
	err := c.writeToRemote(wire)
	if err != nil {
		c.reportWriteError(err)
		return err
	}
	now := time.Now()
	n := uint64(len(wire))
	c.statsMu.Lock()
	if isKeepalive {
		c.packetsSentKeep++
		c.bytesSentKeep += n
		c.txRing.add(now, 0, 0, n)
	} else {
		c.packetsSentCtrl++
		c.bytesSentCtrl += n
		c.txRing.add(now, 0, n, 0)
	}
	c.statsMu.Unlock()
	return nil
}

func (c *Client) reportWriteError(err error) {
	if !isFatalWriteError(err) {
		return
	}
	c.mu.Lock()
	shouldNotify := c.connected && !c.disconnecting && !c.closed && !c.disconnectNotified
	onNetErr := c.cfg.OnNetworkError
	c.mu.Unlock()
	if !shouldNotify {
		return
	}
	if onNetErr != nil {
		onNetErr(err)
		return
	}
	c.cfg.Logger.Printf("[tx] UDP write error: %v", err)
	c.notifyDisconnect(fmt.Errorf("ts3: UDP write error: %w", err))
}

func (c *Client) sendCommandRaw(pType packet.PacketType, payload []byte, useFake bool) error {
	_, err := c.sendCommandRawTracked(pType, payload, useFake)
	return err
}

func (c *Client) sendCommandRawTracked(pType packet.PacketType, payload []byte, useFake bool) ([]uint32, error) {
	data := payload
	compressed := false
	if !useFake && !c.cfg.DisableOutCompress && len(payload) > packet.MaxC2SPayload {
		comp := quicklz.Compress(payload)
		if len(comp) < len(payload) {
			data = comp
			compressed = true
		}
	}

	frags := packet.SplitCommand(data, compressed)

	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil, errors.New("ts3: client closed")
	}
	cid := c.clientID

	var toSend []*pendingPacket
	keys := make([]uint32, 0, len(frags))
	for _, f := range frags {
		pID, genID := c.nextOutIDLocked(pType)
		hdr := packet.C2SHeader{
			PId:   pID,
			CId:   cid,
			Flags: f.Flags,
			Type:  pType,
		}
		meta := hdr.Meta()
		ct, mac, err := c.session.EncryptC2S(byte(pType), pID, genID, meta[:], f.Data, useFake)
		if err != nil {
			c.mu.Unlock()
			return nil, fmt.Errorf("ts3: encrypt %s pid=%d: %w", pType, pID, err)
		}
		hdr.MAC = mac
		wire := hdr.Encode(ct)
		now := time.Now()
		pp := &pendingPacket{
			pType:     pType,
			pID:       pID,
			wire:      wire,
			firstSent: now,
			lastSent:  now,
			backoff:   300 * time.Millisecond,
		}
		k := pendingKey(pType, pID)
		c.pending[k] = pp
		keys = append(keys, k)
		toSend = append(toSend, pp)
	}
	c.mu.Unlock()

	for _, pp := range toSend {
		if c.cfg.DebugPackets {
			c.cfg.Logger.Printf("[tx] %s pid=%d len=%d fake=%v", pp.pType, pp.pID, len(pp.wire), useFake)
		}
		if err := c.writeRaw(pp.wire, false); err != nil {
			return nil, err
		}
	}
	return keys, nil
}

func (c *Client) sendAck(ackType packet.PacketType, ackedPId uint16, useFake bool) error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	cid := c.clientID
	pID, genID := c.nextOutIDLocked(ackType)
	c.mu.Unlock()

	hdr := packet.C2SHeader{
		PId:   pID,
		CId:   cid,
		Flags: 0,
		Type:  ackType,
	}
	meta := hdr.Meta()
	payload := packet.BuildAckPayload(ackedPId)
	ct, mac, err := c.session.EncryptC2S(byte(ackType), pID, genID, meta[:], payload, useFake)
	if err != nil {
		return err
	}
	hdr.MAC = mac
	wire := hdr.Encode(ct)
	if c.cfg.DebugPackets {
		c.cfg.Logger.Printf("[tx] %s pid=%d acking=%d cid=%d fake=%v", ackType, pID, ackedPId, cid, useFake)
	}
	return c.writeRaw(wire, false)
}

func (c *Client) sendPong(pingPId uint16, flags uint8) error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	cid := c.clientID
	pID, _ := c.nextOutIDLocked(packet.TypePong)
	c.mu.Unlock()

	hdr := packet.C2SHeader{
		MAC:   c.session.SharedMac(),
		PId:   pID,
		CId:   cid,
		Flags: flags,
		Type:  packet.TypePong,
	}
	var ackBuf [2]byte
	binary.BigEndian.PutUint16(ackBuf[:], pingPId)
	var wireBuf [packet.C2SHeaderSize + 2]byte
	wire := hdr.EncodeTo(wireBuf[:0], ackBuf[:])
	if c.cfg.DebugPackets {
		c.cfg.Logger.Printf("[tx] Pong pid=%d for ping=%d flags=0x%02x", pID, pingPId, flags)
	}
	return c.writeRaw(wire, true)
}

func (c *Client) sendPing() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	cid := c.clientID
	flags := c.pingFlags
	pID, _ := c.nextOutIDLocked(packet.TypePing)
	c.mu.Unlock()

	c.statsMu.Lock()
	c.pings.recordSend(pID, time.Now(), c.pingExpireDuration())
	c.statsMu.Unlock()

	hdr := packet.C2SHeader{
		MAC:   c.session.SharedMac(),
		PId:   pID,
		CId:   cid,
		Flags: flags,
		Type:  packet.TypePing,
	}
	var wireBuf [packet.C2SHeaderSize]byte
	wire := hdr.EncodeTo(wireBuf[:0], nil)
	if c.cfg.DebugPackets {
		c.cfg.Logger.Printf("[tx] Ping pid=%d flags=0x%02x", pID, flags)
	}
	return c.writeRaw(wire, true)
}

func pendingKey(pType packet.PacketType, pID uint16) uint32 {
	return (uint32(pType) << 16) | uint32(pID)
}

func (c *Client) notifyDisconnect(err error) {
	c.mu.Lock()
	if c.closed || c.disconnectNotified {
		c.mu.Unlock()
		return
	}
	c.disconnectNotified = true
	cb := c.cfg.OnDisconnect
	c.mu.Unlock()

	c.failAllWaiters()
	if cb != nil {
		cb(err)
	}
}

func (c *Client) markServerActivity() {
	c.mu.Lock()
	c.lastServerPacketAt = time.Now()
	c.serverPacketSeq++
	c.mu.Unlock()
}

func (c *Client) readLoop() {
	defer c.wg.Done()
	var buf [2048]byte
	var ptBuf [packet.MaxPacketSize]byte
	var pkt packet.S2CPacket

	for {
		c.mu.Lock()
		conn := c.conn
		sockGen := c.sockGen
		expectedPeer := c.remoteAddrPort
		c.mu.Unlock()
		if conn == nil {
			return
		}

		n, from, err := conn.ReadFromUDPAddrPort(buf[:])
		if err != nil {
			c.mu.Lock()
			closed := c.closed
			swapped := c.sockGen != sockGen
			onNetErr := c.cfg.OnNetworkError
			connected := c.connected && !c.disconnecting
			c.mu.Unlock()
			if closed {
				return
			}
			if swapped {
				// Socket was intentionally rebound during session migration; continue on new conn.
				continue
			}
			if connected && onNetErr != nil && isFatalWriteError(err) {
				onNetErr(err)
				timer := time.NewTimer(100 * time.Millisecond)
				select {
				case <-c.stopCh:
					timer.Stop()
					return
				case <-timer.C:
					continue
				}
			}
			c.cfg.Logger.Printf("[rx] UDP read error: %v", err)
			c.notifyDisconnect(err)
			return
		}
		if expectedPeer.IsValid() && !sameUDPPeer(from, expectedPeer) {
			if c.cfg.DebugPackets {
				c.cfg.Logger.Printf("[rx] ignoring packet from unexpected peer %s (want %s)", from, expectedPeer)
			}
			continue
		}

		if err := packet.ParseS2CTo(&pkt, buf[:n]); err != nil {
			if c.cfg.DebugPackets {
				c.cfg.Logger.Printf("[rx] ignoring malformed packet (%d B): %v", n, err)
			}
			continue
		}

		if c.cfg.DebugPackets {
			c.cfg.Logger.Printf("[rx] %s pid=%d flags=0x%02x payload=%dB", pkt.Type, pkt.PId, pkt.Flags, len(pkt.Payload))
		}

		if c.inHandshake.Load() {
			cloned := pkt
			cloned.Payload = append([]byte(nil), pkt.Payload...)
			select {
			case c.handshakeCh <- &cloned:
			default:
				c.cfg.Logger.Printf("[rx] handshake queue full, dropping %s pid=%d", pkt.Type, pkt.PId)
			}
			continue
		}

		c.handlePostHandshakePacketTo(&pkt, ptBuf[:0])
	}
}

func (c *Client) handlePostHandshakePacket(pkt *packet.S2CPacket) {
	var ptBuf [packet.MaxPacketSize]byte
	c.handlePostHandshakePacketTo(pkt, ptBuf[:0])
}

func (c *Client) handlePostHandshakePacketTo(pkt *packet.S2CPacket, ptDst []byte) {
	switch pkt.Type {
	case packet.TypeVoice, packet.TypeVoiceWhisper:
		rxNow := time.Now()
		rxBytes := uint64(packet.S2CHeaderSize + len(pkt.Payload))

		c.mu.Lock()
		tracker := &c.voiceInGen
		if pkt.Type == packet.TypeVoiceWhisper {
			tracker = &c.whisperInGen
		}
		estGen := tracker.estimate(pkt.PId)
		c.mu.Unlock()

		var (
			pt        []byte
			usedGen   uint32
			encrypted bool
		)
		if pkt.Flags&packet.FlagUnencrypted != 0 {
			if c.session.IsInitialized() && pkt.MAC != c.session.SharedMac() {
				if c.cfg.DebugPackets {
					c.cfg.Logger.Printf("[rx] unencrypted %s pid=%d rejected: SharedMac mismatch", pkt.Type, pkt.PId)
				}
				return
			}
			pt = pkt.Payload
			usedGen = estGen
			encrypted = false
		} else {
			var err error
			pt, usedGen, err = c.decryptS2CSharedWithAdjacentGenTo(ptDst, pkt, estGen)
			if err != nil {
				if c.cfg.DebugPackets {
					c.cfg.Logger.Printf("[rx] decrypt %s pid=%d gen=%d failed: %v", pkt.Type, pkt.PId, estGen, err)
				}
				return
			}
			encrypted = true
		}

		now := time.Now()
		c.mu.Lock()
		tracker.observe(pkt.PId, usedGen)
		c.lastServerPacketAt = now
		c.serverPacketSeq++
		cb := c.cfg.OnVoice
		nonVoiceFn := c.cfg.IsNonVoiceWhisper
		c.mu.Unlock()

		isData := pkt.Type == packet.TypeVoiceWhisper && nonVoiceFn != nil && nonVoiceFn(pt)
		c.statsMu.Lock()
		if isData {
			c.packetsRecvData++
			c.bytesRecvData += rxBytes
		} else {
			c.packetsRecvSpeech++
			c.bytesRecvSpeech += rxBytes
			c.rxRing.add(rxNow, rxBytes, 0, 0)
		}
		c.statsMu.Unlock()

		if cb != nil {
			cb(IncomingVoicePacket{
				Type:       pkt.Type,
				PacketID:   pkt.PId,
				Flags:      pkt.Flags,
				Payload:    pt,
				Encrypted:  encrypted,
				ReceivedAt: now,
			})
		}

	case packet.TypePing:
		if !c.session.IsInitialized() || pkt.MAC != c.session.SharedMac() {
			if c.cfg.DebugPackets {
				c.cfg.Logger.Printf("[rx] %s pid=%d rejected: SharedMac mismatch", pkt.Type, pkt.PId)
			}
			return
		}
		c.markServerActivity()
		rxNow := time.Now()
		rxBytes := uint64(packet.S2CHeaderSize + len(pkt.Payload))
		c.statsMu.Lock()
		c.packetsRecvKeep++
		c.bytesRecvKeep += rxBytes
		c.rxRing.add(rxNow, 0, 0, rxBytes)
		c.statsMu.Unlock()

		// Mirror server's Ping flags (e.g. 0x00 vs 0x80) for Pong & future client Pings.
		c.mu.Lock()
		c.pingFlags = pkt.Flags
		c.mu.Unlock()

		if err := c.sendPong(pkt.PId, pkt.Flags); err != nil && c.cfg.DebugPackets {
			c.cfg.Logger.Printf("[tx] sendPong error: %v", err)
		}

	case packet.TypePong:
		if !c.session.IsInitialized() || pkt.MAC != c.session.SharedMac() {
			if c.cfg.DebugPackets {
				c.cfg.Logger.Printf("[rx] %s pid=%d rejected: SharedMac mismatch", pkt.Type, pkt.PId)
			}
			return
		}
		c.markServerActivity()
		rxNow := time.Now()
		rxBytes := uint64(packet.S2CHeaderSize + len(pkt.Payload))
		c.statsMu.Lock()
		c.packetsRecvKeep++
		c.bytesRecvKeep += rxBytes
		c.rxRing.add(rxNow, 0, 0, rxBytes)
		if ackPId, err := packet.ParseAckPayload(pkt.Payload); err == nil {
			c.pings.recordPong(ackPId, rxNow)
			c.lastServerPongAt = rxNow
		}
		c.statsMu.Unlock()

	case packet.TypeAck, packet.TypeAckLow:
		rxNow := time.Now()
		rxBytes := uint64(packet.S2CHeaderSize + len(pkt.Payload))
		c.statsMu.Lock()
		c.packetsRecvCtrl++
		c.bytesRecvCtrl += rxBytes
		c.rxRing.add(rxNow, 0, rxBytes, 0)
		c.statsMu.Unlock()

		c.mu.Lock()
		tracker := &c.ackIn
		if pkt.Type == packet.TypeAckLow {
			tracker = &c.ackLowIn
		}
		genID := tracker.estimate(pkt.PId)
		c.mu.Unlock()

		var pt []byte
		var usedGen uint32
		if pkt.Flags&packet.FlagUnencrypted != 0 {
			// Real TS3 servers (e.g. 3.13.7) send unencrypted Ack/AckLow packets authenticated with SharedMac (§1.6.4).
			if c.session.IsInitialized() && pkt.MAC != c.session.SharedMac() {
				c.cfg.Logger.Printf("[rx] unencrypted %s pid=%d rejected: SharedMac mismatch", pkt.Type, pkt.PId)
				return
			}
			pt = pkt.Payload
			usedGen = genID
		} else {
			var err error
			pt, usedGen, err = c.decryptS2CSharedWithAdjacentGenTo(ptDst, pkt, genID)
			if err != nil {
				c.cfg.Logger.Printf("[rx] decrypt %s pid=%d flags=0x%02x gen=%d failed: %v",
					pkt.Type, pkt.PId, pkt.Flags, genID, err)
				return
			}
		}
		ackedPId, err := packet.ParseAckPayload(pt)
		if err != nil {
			return
		}
		targetType := packet.TypeCommand
		if pkt.Type == packet.TypeAckLow {
			targetType = packet.TypeCommandLow
		}
		c.mu.Lock()
		tracker.observe(pkt.PId, usedGen)
		delete(c.pending, pendingKey(targetType, ackedPId))
		now := time.Now()
		c.lastAckTime = now
		c.lastServerPacketAt = now
		c.serverPacketSeq++
		c.mu.Unlock()
		if c.cfg.DebugPackets {
			c.cfg.Logger.Printf("[rx] %s confirmed %s pid=%d", pkt.Type, targetType, ackedPId)
		}

	case packet.TypeCommand, packet.TypeCommandLow:
		rxNow := time.Now()
		rxBytes := uint64(packet.S2CHeaderSize + len(pkt.Payload))
		c.statsMu.Lock()
		c.packetsRecvCtrl++
		c.bytesRecvCtrl += rxBytes
		c.rxRing.add(rxNow, 0, rxBytes, 0)
		c.statsMu.Unlock()

		isLow := pkt.Type == packet.TypeCommandLow
		stream := c.cmdIn
		ackType := packet.TypeAck
		if isLow {
			stream = c.cmdLowIn
			ackType = packet.TypeAckLow
		}

		genID := c.estimateRecvGenID(stream, pkt.PId)
		pt, _, err := c.decryptS2CSharedWithAdjacentGenTo(ptDst, pkt, genID)
		if err != nil {
			c.cfg.Logger.Printf("[rx] decrypt %s pid=%d gen=%d failed: %v", pkt.Type, pkt.PId, genID, err)
			return
		}
		c.markServerActivity()

		// Reorder & defragment with bounded reorder window and fragment buffer.
		// Only ACK packets that were already processed or accepted into the reorder buffer
		// so dropped out-of-window packets are retransmitted once the window advances.
		var readyCmds []string
		var shouldAck bool
		var fragOverflowed bool
		c.mu.Lock()
		if !stream.initialized {
			stream.initialized = true
			stream.nextPId = pkt.PId
		}
		diff := int32(pkt.PId) - int32(stream.nextPId)
		// Normalize wrap-around signed distance in [-32768, 32767]
		if diff < -32768 {
			diff += 65536
		} else if diff > 32767 {
			diff -= 65536
		}
		if diff < 0 {
			shouldAck = true
		} else if diff < maxReorderBufferPackets {
			if _, exists := stream.buffer[pkt.PId]; exists {
				shouldAck = true
			} else if len(stream.buffer) < maxReorderBufferPackets {
				stream.buffer[pkt.PId] = bufferedFragment{flags: pkt.Flags, data: append([]byte(nil), pt...)}
				shouldAck = true
			}
			for {
				frag, ok := stream.buffer[stream.nextPId]
				if !ok {
					break
				}
				delete(stream.buffer, stream.nextPId)
				stream.nextPId++
				if stream.nextPId == 0 {
					stream.genID++
				}

				isFrag := (frag.flags & packet.FlagFragmented) != 0
				isComp := (frag.flags & packet.FlagCompressed) != 0

				if !stream.inFrag && !isFrag {
					rawData := frag.data
					if isComp {
						decomp, derr := quicklz.Decompress(rawData)
						if derr != nil {
							c.cfg.Logger.Printf("[rx] QuickLZ decompress failed: %v", derr)
							continue
						}
						rawData = decomp
					}
					readyCmds = append(readyCmds, string(rawData))
				} else if !stream.inFrag && isFrag {
					stream.inFrag = true
					stream.fragCompressed = isComp
					stream.fragOverflow = false
					if len(frag.data) > maxFragmentedCommandSize {
						stream.fragOverflow = true
						stream.fragCompressed = false
						stream.fragBuf = stream.fragBuf[:0]
						fragOverflowed = true
					} else {
						stream.fragBuf = append(stream.fragBuf[:0], frag.data...)
					}
				} else {
					if stream.fragOverflow {
						if isFrag {
							stream.inFrag = false
							stream.fragOverflow = false
							stream.fragCompressed = false
							stream.fragBuf = stream.fragBuf[:0]
						}
						continue
					}
					if len(stream.fragBuf)+len(frag.data) > maxFragmentedCommandSize {
						stream.fragBuf = stream.fragBuf[:0]
						stream.fragCompressed = false
						fragOverflowed = true
						if isFrag {
							stream.inFrag = false
							stream.fragOverflow = false
						} else {
							stream.fragOverflow = true
						}
						continue
					}
					stream.fragBuf = append(stream.fragBuf, frag.data...)
					if isFrag {
						rawData := append([]byte(nil), stream.fragBuf...)
						wasComp := stream.fragCompressed
						stream.inFrag = false
						stream.fragCompressed = false
						stream.fragOverflow = false
						stream.fragBuf = stream.fragBuf[:0]
						if wasComp {
							decomp, derr := quicklz.Decompress(rawData)
							if derr != nil {
								c.cfg.Logger.Printf("[rx] fragmented QuickLZ decompress failed: %v", derr)
								continue
							}
							rawData = decomp
						}
						readyCmds = append(readyCmds, string(rawData))
					}
				}
			}
		}
		c.mu.Unlock()

		if fragOverflowed {
			c.cfg.Logger.Printf("[rx] %s fragmented command exceeded %d bytes; dropped", pkt.Type, maxFragmentedCommandSize)
		}
		if shouldAck {
			if err := c.sendAck(ackType, pkt.PId, false); err != nil && c.cfg.DebugPackets {
				c.cfg.Logger.Printf("[tx] sendAck error: %v", err)
			}
		} else if c.cfg.DebugPackets {
			c.cfg.Logger.Printf("[rx] %s pid=%d dropped: reorder buffer full/out of window (diff=%d)", pkt.Type, pkt.PId, diff)
		}

		for _, rawCmd := range readyCmds {
			c.dispatchCommand(rawCmd, isLow)
		}
	}
}

func (c *Client) estimateRecvGenID(stream *commandStream, pID uint16) uint32 {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !stream.initialized {
		return 0
	}
	gen := stream.genID
	// If expected is near 65535 and received wrapped past 0:
	if stream.nextPId > 60000 && pID < 5000 {
		return gen + 1
	}
	// If expected already wrapped past 0 and received is an old late packet near 65535:
	if stream.nextPId < 5000 && pID > 60000 && gen > 0 {
		return gen - 1
	}
	return gen
}

func (c *Client) decryptS2CSharedWithAdjacentGen(pkt *packet.S2CPacket, genID uint32) ([]byte, uint32, error) {
	return c.decryptS2CSharedWithAdjacentGenTo(nil, pkt, genID)
}

func (c *Client) decryptS2CSharedWithAdjacentGenTo(dst []byte, pkt *packet.S2CPacket, genID uint32) ([]byte, uint32, error) {
	if pt, err := c.session.DecryptS2CTo(dst, byte(pkt.Type), pkt.PId, genID, pkt.Meta[:], pkt.Payload, pkt.MAC, false); err == nil {
		return pt, genID, nil
	} else if pt2, err2 := c.session.DecryptS2CTo(dst, byte(pkt.Type), pkt.PId, genID+1, pkt.Meta[:], pkt.Payload, pkt.MAC, false); err2 == nil {
		return pt2, genID + 1, nil
	} else if genID > 0 {
		if pt3, err3 := c.session.DecryptS2CTo(dst, byte(pkt.Type), pkt.PId, genID-1, pkt.Meta[:], pkt.Payload, pkt.MAC, false); err3 == nil {
			return pt3, genID - 1, nil
		}
		return nil, genID, err
	} else {
		return nil, genID, err
	}
}

func (c *Client) decryptS2CAdaptive(pkt *packet.S2CPacket, genID uint32) ([]byte, error) {
	if c.session.IsInitialized() {
		pt, err := c.session.DecryptS2C(byte(pkt.Type), pkt.PId, genID, pkt.Meta[:], pkt.Payload, pkt.MAC, false)
		if err == nil {
			return pt, nil
		}
	}
	return c.session.DecryptS2C(byte(pkt.Type), pkt.PId, genID, pkt.Meta[:], pkt.Payload, pkt.MAC, true)
}

// Inspect every row before truncation. Even errors can echo a supplied key in free text.
func commandLogPreview(cmd *command.Command, raw string) string {
	switch cmd.Name {
	case "error":
		return fmt.Sprintf("error id=%d", cmd.First().GetInt("id"))
	case "notifystatusfiletransfer":
		return fmt.Sprintf("notifystatusfiletransfer status=%d", cmd.First().GetInt("status"))
	}
	for _, row := range cmd.Rows {
		for _, field := range row {
			key := strings.ToLower(field.Key)
			if key == "ftkey" || key == "privilegekey" || key == "pw" || key == "pw_clear" || key == "tcpw" || strings.Contains(key, "token") || strings.HasSuffix(key, "password") {
				return cmd.Name + " [redacted]"
			}
		}
	}
	if len(raw) > 220 {
		return raw[:220] + "...(truncated)"
	}
	return raw
}

func (c *Client) dispatchCommand(raw string, isLow bool) {
	cmd := command.Parse(raw)
	cmd.IsLow = isLow
	if c.cfg.DebugPackets {
		tag := "cmd"
		if isLow {
			tag = "cmdlow"
		}
		c.cfg.Logger.Printf("[%s <-] %s", tag, commandLogPreview(cmd, raw))
	}

	switch cmd.Name {
	case "initserver":
		row := cmd.First()
		aclid := uint16(row.GetInt("aclid"))
		c.mu.Lock()
		info := ServerInfo{
			ClientID:         aclid,
			AcceptedNickname: row.GetString("acn"),
			ServerName:       row.GetString("virtualserver_name"),
			WelcomeMessage:   row.GetString("virtualserver_welcomemessage"),
			Platform:         row.GetString("virtualserver_platform"),
			Version:          row.GetString("virtualserver_version"),
			MaxClients:       int(row.GetInt("virtualserver_maxclients")),
			VirtualServerID:  uint64(row.GetInt("virtualserver_id")),
			ProtocolVersion:  int(row.GetInt("pv")),
			ServerPublicKey:  c.serverInfo.ServerPublicKey,
			ServerOmega:      c.serverInfo.ServerOmega,
			ServerUID:        c.serverInfo.ServerUID,
		}
		c.clientID = aclid
		c.serverInfo = info
		wasConnected := c.connected
		c.connected = true
		c.lastServerPacketAt = time.Now()
		c.serverPacketSeq++
		c.mu.Unlock()

		// Deliver initserver to OnCommand BEFORE unblocking Dial so downstream Book state
		// is guaranteed to have observed initserver by the time Dial returns.
		if c.cfg.OnCommand != nil {
			c.cfg.OnCommand(cmd)
		}
		if !wasConnected {
			select {
			case c.loginDoneCh <- nil:
			default:
			}
		}
		return

	case "error":
		var ce protocol.CommandError
		if parsed, perr := protocol.ParseCommandError(cmd); perr == nil && len(parsed) > 0 {
			ce = parsed[0]
		} else {
			row := cmd.First()
			ce.Id = protocol.ErrorCode(row.GetInt("id"))
			ce.Message = row.GetString("msg")
			if rc, ok := row.Get("return_code"); ok {
				ce.ReturnCode = &rc
			}
			if ex, ok := row.Get("extra_msg"); ok {
				ce.ExtraMessage = &ex
			}
		}

		if ce.ReturnCode != nil && *ce.ReturnCode != "" {
			rc := *ce.ReturnCode
			c.waitMu.Lock()
			ch, ok := c.waiters[rc]
			if ok {
				delete(c.waiters, rc)
			}
			c.waitMu.Unlock()
			if ok {
				ceCopy := ce
				select {
				case ch <- &ceCopy:
				default:
				}
			}
		}

		c.mu.Lock()
		isConnected := c.connected
		c.mu.Unlock()
		if !isConnected && ce.Id != protocol.ErrOk {
			select {
			case c.loginDoneCh <- ce.ToError():
			default:
			}
		}

	case "notifyconnectioninforequest":
		// Respond as a full client with current connection metrics (ts3protocol.md §4.?).
		// Safe to Add to wg here because readLoop holds an active wg reference until it returns.
		c.wg.Add(1)
		go func() {
			defer c.wg.Done()
			if err := c.sendConnectionInfo(); err != nil && c.cfg.DebugPackets {
				c.cfg.Logger.Printf("[tx] setconnectioninfo error: %v", err)
			}
		}()
	}

	if c.cfg.OnCommand != nil {
		c.cfg.OnCommand(cmd)
	}
}

func (c *Client) sendConnectionInfo() error {
	c.statsMu.Lock()
	ping := c.pings.lastRTTMs
	pingDev := c.pings.deviationMs()
	pSentSpeech := c.packetsSentSpeech
	bSentSpeech := c.bytesSentSpeech
	pSentCtrl := c.packetsSentCtrl
	bSentCtrl := c.bytesSentCtrl
	pSentKeep := c.packetsSentKeep
	bSentKeep := c.bytesSentKeep
	pRecvSpeech := c.packetsRecvSpeech
	bRecvSpeech := c.bytesRecvSpeech
	pRecvCtrl := c.packetsRecvCtrl
	bRecvCtrl := c.bytesRecvCtrl
	pRecvKeep := c.packetsRecvKeep
	bRecvKeep := c.bytesRecvKeep
	c.statsMu.Unlock()

	msg := &protocol.SetConnectionInfo{
		Ping:                     protocol.DurationMillisecondsFloat(ping),
		PingDeviation:            protocol.DurationMillisecondsFloat(pingDev),
		PacketsSentSpeech:        pSentSpeech,
		PacketsSentKeepalive:     pSentKeep,
		PacketsSentControl:       pSentCtrl,
		BytesSentSpeech:          bSentSpeech,
		BytesSentKeepalive:       bSentKeep,
		BytesSentControl:         bSentCtrl,
		PacketsReceivedSpeech:    pRecvSpeech,
		PacketsReceivedKeepalive: pRecvKeep,
		PacketsReceivedControl:   pRecvCtrl,
		BytesReceivedSpeech:      bRecvSpeech,
		BytesReceivedKeepalive:   bRecvKeep,
		BytesReceivedControl:     bRecvCtrl,
	}
	return c.SendMessage(msg)
}

func (c *Client) backgroundLoop() {
	defer c.wg.Done()
	arqTicker := time.NewTicker(100 * time.Millisecond)
	pingTicker := time.NewTicker(c.cfg.PingInterval)
	defer arqTicker.Stop()
	defer pingTicker.Stop()

	for {
		select {
		case <-c.stopCh:
			return
		case now := <-arqTicker.C:
			var resend [][]byte
			var timedOut error

			c.mu.Lock()
			for _, pp := range c.pending {
				if now.Sub(pp.firstSent) > 30*time.Second {
					timedOut = fmt.Errorf("ts3: packet %s pid=%d unacknowledged for >30s", pp.pType, pp.pID)
					break
				}
				if now.Sub(pp.lastSent) >= pp.backoff {
					pp.lastSent = now
					pp.resendCount++
					if pp.backoff < 5*time.Second {
						pp.backoff *= 2
					}
					resend = append(resend, pp.wire)
				}
			}
			if timedOut == nil && c.connected && c.cfg.KeepaliveTimeout > 0 && now.Sub(c.lastServerPacketAt) > c.cfg.KeepaliveTimeout {
				timedOut = ErrKeepaliveTimeout
			}
			c.mu.Unlock()

			if timedOut != nil {
				c.cfg.Logger.Printf("[arq] %v", timedOut)
				c.notifyDisconnect(timedOut)
				return
			}
			for _, w := range resend {
				if err := c.writeRaw(w, false); err == nil {
					c.statsMu.Lock()
					c.packetsRetransmittedCtrl++
					c.statsMu.Unlock()
				}
			}

		case <-pingTicker.C:
			c.mu.Lock()
			isConn := c.connected
			c.mu.Unlock()
			if isConn {
				_ = c.sendPing()
			}
		}
	}
}

// Helper for random bytes in handshake.
func randBytes(n int) ([]byte, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	return b, nil
}

func b64(data []byte) string {
	return base64.StdEncoding.EncodeToString(data)
}

func decodeB64(s string) ([]byte, error) {
	return base64.StdEncoding.DecodeString(s)
}

func initPacketHeader() packet.C2SHeader {
	return packet.C2SHeader{
		MAC:   packet.InitMAC,
		PId:   packet.InitPacketID,
		CId:   0,
		Flags: packet.FlagUnencrypted,
		Type:  packet.TypeInit,
	}
}

// unused guard to keep binary imported if needed in helpers
var _ = binary.BigEndian
