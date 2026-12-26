package ts3mock

import (
	"bytes"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"math/big"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"filippo.io/edwards25519"

	"ts3client/internal/command"
	"ts3client/internal/crypto"
	"ts3client/internal/packet"
	"ts3client/internal/quicklz"
	"ts3client/protocol"
)

// VoiceRx records a decrypted or verified incoming C2S Voice/VoiceWhisper packet.
type VoiceRx struct {
	Type      packet.PacketType
	Flags     uint8
	Encrypted bool
	Payload   []byte
}

// TokenRecord represents a privilege key stored by the mock server.
type TokenRecord struct {
	Token       string
	Type        int
	ID1         uint64
	ID2         uint64
	Created     int64
	Description string
}

// BanRecord represents a ban entry stored by the mock server.
type BanRecord struct {
	BanID        uint32
	IP           string
	Name         string
	UID          string
	LastNickname string
	Created      int64
	Duration     int64
	InvokerDBID  uint64
	InvokerName  string
	InvokerUID   string
	Reason       string
	Enforcements uint32
}

// GroupOpRecord captures the last group assignment command received by the mock server.
type GroupOpRecord struct {
	Command string
	GroupID uint64
	ChanID  uint64
	DBID    uint64
}

// ServerEditRecord captures the live server properties managed by the mock server.
type ServerEditRecord struct {
	Name              string
	Welcome           string
	HostMessage       string
	HostMsgMode       int
	BannerURL         string
	BannerGfxURL      string
	BannerGfxInterval int
	BannerMode        int
	ButtonTooltip     string
	ButtonURL         string
	ButtonGfxURL      string
	Password          string
	MaxClients        uint16
	SecurityLevel     uint8
}

// Server simulates a full TS3 3.1+ UDP server for offline service/CLI integration and stress tests.
type Server struct {
	t        testing.TB
	conn     *net.UDPConn
	srvID    *crypto.Identity
	srvOmega string
	rootPriv *edwards25519.Scalar
	rootPub  *edwards25519.Point
	srvEph   *edwards25519.Scalar
	licBytes []byte
	licProof []byte

	mu                    sync.Mutex
	sessions              int
	seenUIDs              []string
	lastNick              string
	lastDesc              string
	lastInputMuted        bool
	lastOutputMuted       bool
	lastChatMode          int
	lastChatTarget        uint16
	lastChatMsg           string
	lastPokeMsg           string
	mail                  mockMailbox
	ops                   mockOpsState
	lastMoveCpw           string
	subscribedAll         bool
	dropPackets           atomic.Bool
	disconnectSeen        atomic.Bool
	floodCmd              string
	floodRemaining        int
	floodExtraMsg         string
	denyCmd               string
	askForPrivilegeKey    bool
	validToken            string
	rejectTokenUseCmd     bool
	lastTokenCmd          string
	lastTokenValue        string
	lastKickClient        uint16
	lastKickReasonID      int
	lastKickMsg           string
	lastBanClient         uint16
	lastBanTime           int64
	lastBanMsg            string
	lastMovedClient       uint16
	lastMovedChannel      uint64
	lastTalkerClient      uint16
	lastTalkerGranted     bool
	nextChannelID         uint64
	lastCreatedChannel    string
	lastEditedChannelID   uint64
	lastEditedChannelName string
	lastEditedChannelPw   string
	lastDeletedChannelID  uint64
	lastDeletedForce      bool
	lastMovedChID         uint64
	lastMovedChParent     uint64
	lastMovedChOrder      uint64
	lastEditedChOrderID   uint64
	lastEditedChOrder     uint64
	chParents             map[uint64]uint64
	rejectTokenAdminCmd   bool
	lastTokenAdminCmd     string
	nextTokenSeq          uint64
	tokens                []TokenRecord
	nextBanID             uint32
	bans                  []BanRecord
	lastGroupOp           GroupOpRecord
	directoryDescription  string
	directoryDeleted      bool
	directoryUnsupported  map[string]bool
	srvInitCustom         bool
	srvNameCustom         bool
	srvState              ServerEditRecord
	connInfoReqCount      int
	srvConnInfoReqCount   int
	setConnInfoSeen       int
	rxVoices              []VoiceRx
	avatars               map[string][]byte
	icons                 map[string][]byte
	lastPluginCmd         string
	onPluginCmd           func(fromClientID uint16, name, data string, targetMode int, targetClientID uint16)
	onVoiceWhisper        func(fromClientID uint16, flags uint8, encrypted bool, payload []byte)

	curAddr      *net.UDPAddr
	curSharedIV  [64]byte
	curSharedMac [8]byte
	curHasShared bool
	s2cCmdPId    uint16
	s2cCmdLowPId uint16
	s2cAckPId    uint16
	s2cAckLowPId uint16
	s2cVoicePId  uint16
	s2cWhispPId  uint16

	stopCh chan struct{}
	doneCh chan struct{}
}

// Start launches a local UDP mock TS3 3.1+ server bound to 127.0.0.1:0.
func Start(t testing.TB) *Server {
	t.Helper()
	laddr, err := net.ResolveUDPAddr("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	conn, err := net.ListenUDP("udp", laddr)
	if err != nil {
		t.Fatal(err)
	}

	srvID, err := crypto.GenerateIdentity(0)
	if err != nil {
		_ = conn.Close()
		t.Fatal(err)
	}
	srvOmega, err := srvID.Omega()
	if err != nil {
		_ = conn.Close()
		t.Fatal(err)
	}

	genScalar := func() (*edwards25519.Scalar, *edwards25519.Point) {
		var b [64]byte
		_, _ = rand.Read(b[:])
		s, _ := new(edwards25519.Scalar).SetUniformBytes(b[:])
		return s, new(edwards25519.Point).ScalarBaseMult(s)
	}
	rootPriv, rootPub := genScalar()
	b0Priv, b0Pub := genScalar()
	b1Priv, b1Pub := genScalar()

	var licBuf bytes.Buffer
	licBuf.WriteByte(0x01)
	b0Start := licBuf.Len()
	licBuf.WriteByte(0x00)
	licBuf.Write(b0Pub.Bytes())
	licBuf.WriteByte(byte(crypto.LicenseBlockTS3Server))
	_ = binary.Write(&licBuf, binary.BigEndian, uint32(100))
	_ = binary.Write(&licBuf, binary.BigEndian, uint32(999999999))
	licBuf.WriteByte(0x07)
	_ = binary.Write(&licBuf, binary.BigEndian, uint32(32))
	licBuf.WriteString("Mock TS3 M5\x00")
	b0Raw := append([]byte(nil), licBuf.Bytes()[b0Start:]...)

	b1Start := licBuf.Len()
	licBuf.WriteByte(0x00)
	licBuf.Write(b1Pub.Bytes())
	licBuf.WriteByte(byte(crypto.LicenseBlockEphemeral))
	_ = binary.Write(&licBuf, binary.BigEndian, uint32(100))
	_ = binary.Write(&licBuf, binary.BigEndian, uint32(999999999))
	b1Raw := append([]byte(nil), licBuf.Bytes()[b1Start:]...)
	licBytes := licBuf.Bytes()

	licProof, err := srvID.SignProof(licBytes)
	if err != nil {
		_ = conn.Close()
		t.Fatal(err)
	}

	h0 := sha512.Sum512(b0Raw[1:])
	e0, _ := new(edwards25519.Scalar).SetBytesWithClamping(h0[:32])
	d0 := new(edwards25519.Scalar).MultiplyAdd(b0Priv, e0, rootPriv)
	h1 := sha512.Sum512(b1Raw[1:])
	e1, _ := new(edwards25519.Scalar).SetBytesWithClamping(h1[:32])
	srvEph := new(edwards25519.Scalar).MultiplyAdd(b1Priv, e1, d0)

	m := &Server{
		t:        t,
		conn:     conn,
		srvID:    srvID,
		srvOmega: srvOmega,
		rootPriv: rootPriv,
		rootPub:  rootPub,
		srvEph:   srvEph,
		licBytes: licBytes,
		licProof: licProof,
		stopCh:   make(chan struct{}),
		doneCh:   make(chan struct{}),
	}
	go m.serve()
	return m
}

func (m *Server) Addr() string { return m.conn.LocalAddr().String() }

func (m *Server) Close() {
	select {
	case <-m.stopCh:
		return
	default:
		close(m.stopCh)
	}
	_ = m.conn.Close()
	<-m.doneCh
}

func (m *Server) SetDropPackets(drop bool) { m.dropPackets.Store(drop) }

func (m *Server) InjectFlood(cmdName string, count int, extraMsg string) {
	m.mu.Lock()
	m.floodCmd = cmdName
	m.floodRemaining = count
	m.floodExtraMsg = extraMsg
	m.mu.Unlock()
}

func (m *Server) InjectPermissionDenied(cmdName string) {
	m.mu.Lock()
	m.denyCmd = cmdName
	m.mu.Unlock()
}

// SetAskForPrivilegeKey configures initserver's virtualserver_ask_for_privilegekey flag
// and an optional expected token value accepted by tokenuse / privilegekeyuse.
func (m *Server) SetAskForPrivilegeKey(ask bool, validToken string) {
	m.mu.Lock()
	m.askForPrivilegeKey = ask
	m.validToken = validToken
	m.mu.Unlock()
}

// SetRejectTokenUseCmd makes tokenuse return ErrCommandNotFound so clients can exercise
// fallback to privilegekeyuse.
func (m *Server) SetRejectTokenUseCmd(reject bool) {
	m.mu.Lock()
	m.rejectTokenUseCmd = reject
	m.mu.Unlock()
}

// LastTokenUsed returns the last token command name and value received by the mock server.
func (m *Server) LastTokenUsed() (cmdName, token string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.lastTokenCmd, m.lastTokenValue
}

// LastKick returns the last clientkick parameters recorded by the mock server.
func (m *Server) LastKick() (clid uint16, reasonID int, msg string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.lastKickClient, m.lastKickReasonID, m.lastKickMsg
}

// LastBan returns the last banclient parameters recorded by the mock server.
func (m *Server) LastBan() (clid uint16, durationSec int64, msg string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.lastBanClient, m.lastBanTime, m.lastBanMsg
}

// LastMove returns the last clientmove target client and channel.
func (m *Server) LastMove() (clid uint16, cid uint64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.lastMovedClient, m.lastMovedChannel
}

// LastTalker returns the last client_is_talker update recorded by the mock server.
func (m *Server) LastTalker() (clid uint16, granted bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.lastTalkerClient, m.lastTalkerGranted
}

// LastChannelAdmin returns the last channel create/edit/delete details observed by the mock server.
func (m *Server) LastChannelAdmin() (createdName string, editedID uint64, editedName, editedPw string, deletedID uint64, deletedForce bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.lastCreatedChannel, m.lastEditedChannelID, m.lastEditedChannelName, m.lastEditedChannelPw, m.lastDeletedChannelID, m.lastDeletedForce
}

// LastChannelMove returns the last channelmove command parameters received by the mock server.
func (m *Server) LastChannelMove() (cid, cpid, order uint64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.lastMovedChID, m.lastMovedChParent, m.lastMovedChOrder
}

// LastChannelEditOrder returns the last channeledit channel_order update received by the mock server.
func (m *Server) LastChannelEditOrder() (cid, order uint64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.lastEditedChOrderID, m.lastEditedChOrder
}

// SetIcon seeds a custom icon file served at /icon_<iconID> by the mock file-transfer listener.
func (m *Server) SetIcon(iconID uint32, data []byte) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.icons == nil {
		m.icons = make(map[string][]byte)
	}
	cp := make([]byte, len(data))
	copy(cp, data)
	m.icons[fmt.Sprintf("/icon_%d", iconID)] = cp
}

// SetRejectTokenAdminCmd makes tokenadd/tokenlist/tokendelete return ErrCommandNotFound
// so clients can exercise fallback to privilegekeyadd/privilegekeylist/privilegekeydelete.
func (m *Server) SetRejectTokenAdminCmd(reject bool) {
	m.mu.Lock()
	m.rejectTokenAdminCmd = reject
	m.mu.Unlock()
}

// LastTokenAdminCmd returns the last token admin command received by the mock server.
func (m *Server) LastTokenAdminCmd() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.lastTokenAdminCmd
}

// LastGroupOp returns the last server/channel group assignment received by the mock server.
func (m *Server) LastGroupOp() GroupOpRecord {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.lastGroupOp
}

// ServerEditState returns the current live mock server settings.
func (m *Server) ServerEditState() ServerEditRecord {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ensureSrvStateLocked(m.sessions)
	return m.srvState
}

// SetServerState mutates the mock server's live properties (used by initserver/serveredit/servergetvariables tests).
func (m *Server) SetServerState(fn func(*ServerEditRecord)) {
	if fn == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ensureSrvStateLocked(m.sessions)
	prevName := m.srvState.Name
	fn(&m.srvState)
	if m.srvState.Name != prevName {
		m.srvNameCustom = true
	}
}

// TokensSnapshot returns a copy of active mock privilege keys.
func (m *Server) TokensSnapshot() []TokenRecord {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]TokenRecord(nil), m.tokens...)
}

// BansSnapshot returns a copy of active mock ban records.
func (m *Server) BansSnapshot() []BanRecord {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]BanRecord(nil), m.bans...)
}

func (m *Server) ensureSrvStateLocked(sessNum int) {
	if !m.srvInitCustom {
		m.srvInitCustom = true
		m.srvState = ServerEditRecord{
			Name:          fmt.Sprintf("Mock TS3 #%d", sessNum),
			Welcome:       "Welcome",
			MaxClients:    32,
			SecurityLevel: 8,
		}
	} else if !m.srvNameCustom {
		m.srvState.Name = fmt.Sprintf("Mock TS3 #%d", sessNum)
	}
}

func (m *Server) Sessions() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sessions
}

func (m *Server) LastMuteFlags() (inMuted, outMuted bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.lastInputMuted, m.lastOutputMuted
}

func (m *Server) ConnInfoRequests() (clientReqs, serverReqs int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.connInfoReqCount, m.srvConnInfoReqCount
}

func (m *Server) VoiceRxCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.rxVoices)
}

func (m *Server) DisconnectSeen() bool {
	return m.disconnectSeen.Load()
}

func (m *Server) VoiceRxSnapshot() []VoiceRx {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]VoiceRx(nil), m.rxVoices...)
}

func (m *Server) PushCommand(raw string, low bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.curHasShared || m.curAddr == nil {
		return
	}
	if low {
		m.sendS2CCommandLocked(packet.TypeCommandLow, []byte(raw))
	} else {
		m.sendS2CCommandLocked(packet.TypeCommand, []byte(raw))
	}
}

func (m *Server) PushVoice(pType packet.PacketType, encrypted bool, payload []byte) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.curHasShared || m.curAddr == nil {
		return
	}
	var flags uint8
	if !encrypted {
		flags = packet.FlagUnencrypted
	}
	var pid uint16
	if pType == packet.TypeVoiceWhisper {
		m.s2cWhispPId++
		pid = m.s2cWhispPId
	} else {
		m.s2cVoicePId++
		pid = m.s2cVoicePId
	}
	m.sendS2CLocked(pType, flags, pid, payload, false)
}

// SetPluginCmdHandler installs a callback invoked for each incoming C2S plugincmd command.
func (m *Server) SetPluginCmdHandler(fn func(fromClientID uint16, name, data string, targetMode int, targetClientID uint16)) {
	m.mu.Lock()
	m.onPluginCmd = fn
	m.mu.Unlock()
}

// SetVoiceWhisperHandler installs a callback invoked for each verified/decrypted C2S VoiceWhisper packet.
func (m *Server) SetVoiceWhisperHandler(fn func(fromClientID uint16, flags uint8, encrypted bool, payload []byte)) {
	m.mu.Lock()
	m.onVoiceWhisper = fn
	m.mu.Unlock()
}

// PushPluginCmd injects an S2C notifyplugincmd notification into the active session.
func (m *Server) PushPluginCmd(name, data string, invokerID uint16, invokerName, invokerUID string) {
	raw := fmt.Sprintf("notifyplugincmd name=%s data=%s invokerid=%d invokername=%s invokeruid=%s",
		command.Escape(name), command.Escape(data), invokerID, command.Escape(invokerName), command.Escape(invokerUID))
	m.PushCommand(raw, false)
}

// SimulateServerShutdown sends ReasonClientdisconnectServerShutdown for the active client so
// clients with auto-reconnect enabled trigger exponential backoff reconnection immediately.
func (m *Server) SimulateServerShutdown() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.curHasShared || m.curAddr == nil {
		return
	}
	curID := uint16(10 + m.sessions)
	msg := fmt.Sprintf(`notifyclientleftview cfid=1 ctid=0 reasonid=%d reasonmsg=server\srestarting clid=%d`,
		protocol.ReasonClientdisconnectServerShutdown, curID)
	m.sendS2CCommandLocked(packet.TypeCommand, []byte(msg))
}

func (m *Server) deriveKey(dir crypto.Direction, pType byte, pID uint16, iv [64]byte) ([16]byte, [16]byte) {
	tmp := make([]byte, 6+len(iv))
	tmp[0] = byte(dir)
	tmp[1] = pType & 0x0F
	copy(tmp[6:], iv[:])
	kn := sha256.Sum256(tmp)
	var k, n [16]byte
	copy(k[:], kn[:16])
	copy(n[:], kn[16:32])
	k[0] ^= byte(pID >> 8)
	k[1] ^= byte(pID & 0xFF)
	return k, n
}

func (m *Server) sendS2CLocked(pType packet.PacketType, flags uint8, pID uint16, payload []byte, useFake bool) {
	meta := [3]byte{byte(pID >> 8), byte(pID), (flags & 0xF0) | byte(pType)}
	var ct []byte
	var mac [8]byte
	if flags&packet.FlagUnencrypted != 0 {
		mac = m.curSharedMac
		ct = payload
	} else if useFake {
		ct, mac, _ = crypto.EAXEncrypt(crypto.FakeKey[:], crypto.FakeNonce[:], meta[:], payload)
	} else {
		k, n := m.deriveKey(crypto.DirS2C, byte(pType), pID, m.curSharedIV)
		ct, mac, _ = crypto.EAXEncrypt(k[:], n[:], meta[:], payload)
	}
	wire := make([]byte, 11+len(ct))
	copy(wire[0:8], mac[:])
	copy(wire[8:11], meta[:])
	copy(wire[11:], ct)
	_, _ = m.conn.WriteToUDP(wire, m.curAddr)
}

func (m *Server) sendS2CCommandLocked(pType packet.PacketType, payload []byte) {
	data := payload
	compressed := false
	if len(payload) > 480 {
		comp := quicklz.Compress(payload)
		if len(comp) < len(payload) {
			data = comp
			compressed = true
		}
	}
	frags := packet.SplitCommand(data, compressed)
	for _, f := range frags {
		flags := packet.FlagNewProtocol | f.Flags
		if pType == packet.TypeCommandLow {
			m.sendS2CLocked(packet.TypeCommandLow, flags, m.s2cCmdLowPId, f.Data, false)
			m.s2cCmdLowPId++
		} else {
			m.sendS2CLocked(packet.TypeCommand, flags, m.s2cCmdPId, f.Data, false)
			m.s2cCmdPId++
		}
	}
}

func (m *Server) serve() {
	defer close(m.doneCh)
	buf := make([]byte, 2048)

	var random1 [16]byte
	_, _ = rand.Read(random1[:])
	var xBuf, nBuf [64]byte
	big.NewInt(1337).FillBytes(xBuf[:])
	big.NewInt(9876543211).FillBytes(nBuf[:])
	const puzzleLevel uint32 = 8
	wantY := crypto.SolveRSAPuzzle(xBuf[:], nBuf[:], puzzleLevel)

	var clientAlpha, serverBeta []byte
	var curClientID uint16
	var curNick string
	var curUID string
	var c2sFragActive bool
	var c2sFragComp bool
	var c2sFragBuf []byte

	for {
		_ = m.conn.SetReadDeadline(time.Now().Add(50 * time.Millisecond))
		n, addr, err := m.conn.ReadFromUDP(buf)
		if err != nil {
			select {
			case <-m.stopCh:
				return
			default:
				continue
			}
		}
		if m.dropPackets.Load() {
			continue
		}
		if n < 13 {
			continue
		}
		var mac [8]byte
		copy(mac[:], buf[0:8])
		pID := binary.BigEndian.Uint16(buf[8:10])
		meta := buf[8:13]
		pType := packet.PacketType(buf[12] & 0x0F)
		payload := buf[13:n]

		m.mu.Lock()
		switch pType {
		case packet.TypeVoice, packet.TypeVoiceWhisper:
			flags := buf[12] & 0xF0
			var pt []byte
			encrypted := (flags & packet.FlagUnencrypted) == 0
			if !encrypted {
				if mac == m.curSharedMac {
					pt = append([]byte(nil), payload...)
				}
			} else if m.curHasShared {
				k, nonce := m.deriveKey(crypto.DirC2S, byte(pType), pID, m.curSharedIV)
				if dec, derr := crypto.EAXDecrypt(k[:], nonce[:], meta, payload, mac); derr == nil {
					pt = dec
				}
			}
			if pt != nil {
				m.rxVoices = append(m.rxVoices, VoiceRx{
					Type:      pType,
					Flags:     flags,
					Encrypted: encrypted,
					Payload:   pt,
				})
				if pType == packet.TypeVoiceWhisper && m.onVoiceWhisper != nil {
					cb := m.onVoiceWhisper
					from := curClientID
					cp := append([]byte(nil), pt...)
					m.mu.Unlock()
					cb(from, flags, encrypted, cp)
					m.mu.Lock()
				}
			}

		case packet.TypeInit:
			if len(payload) < 5 {
				m.mu.Unlock()
				continue
			}
			switch payload[4] {
			case 0:
				r0 := payload[9:13]
				resp := make([]byte, 11+21)
				copy(resp[0:8], packet.InitMAC[:])
				binary.BigEndian.PutUint16(resp[8:10], packet.InitPacketID)
				resp[10] = packet.FlagUnencrypted | byte(packet.TypeInit)
				resp[11] = 1
				copy(resp[12:28], random1[:])
				resp[28], resp[29], resp[30], resp[31] = r0[3], r0[2], r0[1], r0[0]
				_, _ = m.conn.WriteToUDP(resp, addr)
			case 2:
				resp := make([]byte, 11+233)
				copy(resp[0:8], packet.InitMAC[:])
				binary.BigEndian.PutUint16(resp[8:10], packet.InitPacketID)
				resp[10] = packet.FlagUnencrypted | byte(packet.TypeInit)
				resp[11] = 3
				copy(resp[12:76], xBuf[:])
				copy(resp[76:140], nBuf[:])
				binary.BigEndian.PutUint32(resp[140:144], puzzleLevel)
				_, _ = m.conn.WriteToUDP(resp, addr)
			case 4:
				if !bytes.Equal(payload[237:301], wantY[:]) {
					m.mu.Unlock()
					continue
				}
				ciCmd := command.Parse(string(payload[301:]))
				clientAlpha, _ = base64.StdEncoding.DecodeString(ciCmd.First().GetString("alpha"))
				clientOmega := ciCmd.First().GetString("omega")
				curUID = crypto.UIDFromOmega(clientOmega)
				serverBeta = make([]byte, 54)
				_, _ = rand.Read(serverBeta)

				m.curAddr = addr
				m.curHasShared = false
				m.s2cCmdPId = 1
				m.s2cCmdLowPId = 1
				m.s2cAckPId = 1
				m.s2cAckLowPId = 1
				c2sFragActive = false
				c2sFragComp = false
				c2sFragBuf = c2sFragBuf[:0]

				expand := command.NewBuilder("initivexpand2").
					Param("l", base64.StdEncoding.EncodeToString(m.licBytes)).
					Param("beta", base64.StdEncoding.EncodeToString(serverBeta)).
					Param("omega", m.srvOmega).
					Param("ot", "1").
					Param("proof", base64.StdEncoding.EncodeToString(m.licProof)).
					Param("tvd", "").
					Param("root", base64.StdEncoding.EncodeToString(m.rootPub.Bytes())).
					Bytes()
				m.sendS2CLocked(packet.TypeCommand, packet.FlagNewProtocol, 0, expand, true)
			}

		case packet.TypePing:
			if m.curHasShared && m.curAddr != nil {
				m.sendS2CLocked(packet.TypePong, packet.FlagUnencrypted, pID, packet.BuildAckPayload(pID), false)
			}

		case packet.TypeCommand, packet.TypeCommandLow:
			if m.curAddr == nil || addr.String() != m.curAddr.String() {
				m.mu.Unlock()
				continue
			}
			var pt []byte
			if !m.curHasShared {
				pt, err = crypto.EAXDecrypt(crypto.FakeKey[:], crypto.FakeNonce[:], meta, payload, mac)
			} else {
				k, nc := m.deriveKey(crypto.DirC2S, byte(pType), pID, m.curSharedIV)
				pt, err = crypto.EAXDecrypt(k[:], nc[:], meta, payload, mac)
			}
			if err != nil {
				m.mu.Unlock()
				continue
			}

			ackType := packet.TypeAck
			ackPId := m.s2cAckPId
			if pType == packet.TypeCommandLow {
				ackType = packet.TypeAckLow
				ackPId = m.s2cAckLowPId
			}

			isFrag := (buf[12] & packet.FlagFragmented) != 0
			isComp := (buf[12] & packet.FlagCompressed) != 0
			if !c2sFragActive && isFrag {
				c2sFragActive = true
				c2sFragComp = isComp
				c2sFragBuf = append(c2sFragBuf[:0], pt...)
				// ACK intermediate fragment immediately and wait for closing fragment.
				m.sendS2CLocked(ackType, packet.FlagUnencrypted, ackPId, packet.BuildAckPayload(pID), false)
				if pType == packet.TypeCommandLow {
					m.s2cAckLowPId++
				} else {
					m.s2cAckPId++
				}
				m.mu.Unlock()
				continue
			} else if c2sFragActive {
				c2sFragBuf = append(c2sFragBuf, pt...)
				if !isFrag {
					m.sendS2CLocked(ackType, packet.FlagUnencrypted, ackPId, packet.BuildAckPayload(pID), false)
					if pType == packet.TypeCommandLow {
						m.s2cAckLowPId++
					} else {
						m.s2cAckPId++
					}
					m.mu.Unlock()
					continue
				}
				pt = append([]byte(nil), c2sFragBuf...)
				isComp = c2sFragComp
				c2sFragActive = false
				c2sFragComp = false
				c2sFragBuf = c2sFragBuf[:0]
			}
			if isComp {
				pt, err = quicklz.Decompress(pt)
				if err != nil {
					m.mu.Unlock()
					continue
				}
			}
			cmd := command.Parse(string(pt))
			rc := cmd.First().GetString("return_code")

			sendAckAndErrExtra := func(errCode protocol.ErrorCode, errMsg, extraMsg string) {
				m.sendS2CLocked(ackType, packet.FlagUnencrypted, ackPId, packet.BuildAckPayload(pID), false)
				if pType == packet.TypeCommandLow {
					m.s2cAckLowPId++
				} else {
					m.s2cAckPId++
				}
				if rc != "" {
					eb := command.NewBuilder("error").
						ParamInt("id", int64(errCode)).
						Param("msg", errMsg).
						Param("return_code", rc)
					if extraMsg != "" {
						eb.Param("extra_msg", extraMsg)
					}
					m.sendS2CLocked(packet.TypeCommand, packet.FlagNewProtocol, m.s2cCmdPId, eb.Bytes(), false)
					m.s2cCmdPId++
				}
			}
			sendAckAndErr := func(errCode protocol.ErrorCode, errMsg string) {
				sendAckAndErrExtra(errCode, errMsg, "")
			}

			if cmd.Name == "clientek" {
				ekBytes, _ := base64.StdEncoding.DecodeString(cmd.First().GetString("ek"))
				ekPt, err := new(edwards25519.Point).SetBytes(ekBytes)
				if err == nil {
					sharedPt := new(edwards25519.Point).ScalarMult(m.srvEph, ekPt)
					m.curSharedIV = sha512.Sum512(sharedPt.Bytes())
					for i := 0; i < 10; i++ {
						m.curSharedIV[i] ^= clientAlpha[i]
					}
					for i := 0; i < 54; i++ {
						m.curSharedIV[10+i] ^= serverBeta[i]
					}
					mh := sha1.Sum(m.curSharedIV[:])
					copy(m.curSharedMac[:], mh[:8])
					m.curHasShared = true
					m.sendS2CLocked(packet.TypeAck, packet.FlagUnencrypted, m.s2cAckPId, packet.BuildAckPayload(pID), false)
					m.s2cAckPId++
				}
				m.mu.Unlock()
				continue
			}

			if m.floodCmd != "" && cmd.Name == m.floodCmd && m.floodRemaining > 0 {
				m.floodRemaining--
				sendAckAndErrExtra(protocol.ErrClientIsFlooding, "client is flooding", m.floodExtraMsg)
				m.mu.Unlock()
				continue
			}
			if m.denyCmd != "" && cmd.Name == m.denyCmd {
				sendAckAndErr(protocol.ErrPermissionsClientInsufficient, "insufficient client permissions")
				m.mu.Unlock()
				continue
			}

			switch cmd.Name {
			case "clientinit":
				m.sessions++
				sessNum := m.sessions
				m.seenUIDs = append(m.seenUIDs, curUID)
				curClientID = uint16(10 + sessNum)
				curNick = cmd.First().GetString("client_nickname")
				m.lastInputMuted = false
				m.lastOutputMuted = false
				m.sendS2CLocked(packet.TypeAck, packet.FlagUnencrypted, m.s2cAckPId, packet.BuildAckPayload(pID), false)
				m.s2cAckPId++

				askKey := 0
				if m.askForPrivilegeKey {
					askKey = 1
				}
				m.ensureSrvStateLocked(sessNum)
				initSrv := fmt.Sprintf(`initserver virtualserver_name=%s virtualserver_welcomemessage=%s virtualserver_platform=Linux virtualserver_version=3.13.7 virtualserver_maxclients=%d virtualserver_created=0 virtualserver_codec_encryption_mode=0 virtualserver_hostmessage=%s virtualserver_hostmessage_mode=%d virtualserver_default_server_group=8 virtualserver_default_channel_group=8 virtualserver_hostbanner_url=%s virtualserver_hostbanner_gfx_url=%s virtualserver_hostbanner_gfx_interval=%d virtualserver_priority_speaker_dimm_modificator=-18 virtualserver_id=1 virtualserver_hostbutton_tooltip=%s virtualserver_hostbutton_url=%s virtualserver_hostbutton_gfx_url=%s virtualserver_name_phonetic virtualserver_icon_id=0 virtualserver_ask_for_privilegekey=%d virtualserver_hostbanner_mode=%d virtualserver_channel_temp_delete_delay_default=0 pv=6 lt=7 aclid=%d acn=%s client_talk_power=50 client_needed_serverquery_view_power=75`,
					command.Escape(m.srvState.Name), command.Escape(m.srvState.Welcome), m.srvState.MaxClients,
					command.Escape(m.srvState.HostMessage), m.srvState.HostMsgMode,
					command.Escape(m.srvState.BannerURL), command.Escape(m.srvState.BannerGfxURL), m.srvState.BannerGfxInterval,
					command.Escape(m.srvState.ButtonTooltip), command.Escape(m.srvState.ButtonURL), command.Escape(m.srvState.ButtonGfxURL),
					askKey, m.srvState.BannerMode, curClientID, command.Escape(curNick))
				m.sendS2CCommandLocked(packet.TypeCommand, []byte(initSrv))

				chRows := []string{
					`channellist cid=2 cpid=0 channel_name=饥 channel_topic=Encrypted\sVoice channel_codec=4 channel_codec_quality=6 channel_maxclients=-1 channel_maxfamilyclients=-1 channel_order=1 channel_flag_permanent=1 channel_flag_semi_permanent=0 channel_flag_default=0 channel_flag_password=0 channel_codec_latency_factor=1 channel_codec_is_unencrypted=0 channel_delete_delay=0 channel_flag_maxclients_unlimited=1 channel_flag_maxfamilyclients_unlimited=1 channel_flag_maxfamilyclients_inherited=0 channel_needed_talk_power=0 channel_forced_silence=0 channel_name_phonetic channel_icon_id=0`,
					`cid=1 cpid=0 channel_name=Lobby channel_topic=Main channel_codec=4 channel_codec_quality=6 channel_maxclients=-1 channel_maxfamilyclients=-1 channel_order=0 channel_flag_permanent=1 channel_flag_semi_permanent=0 channel_flag_default=1 channel_flag_password=0 channel_codec_latency_factor=1 channel_codec_is_unencrypted=1 channel_delete_delay=0 channel_flag_maxclients_unlimited=1 channel_flag_maxfamilyclients_unlimited=1 channel_flag_maxfamilyclients_inherited=0 channel_needed_talk_power=0 channel_forced_silence=0 channel_name_phonetic channel_icon_id=0`,
					`cid=3 cpid=0 channel_name=Locked channel_topic channel_codec=4 channel_codec_quality=6 channel_maxclients=-1 channel_maxfamilyclients=-1 channel_order=2 channel_flag_permanent=1 channel_flag_semi_permanent=0 channel_flag_default=0 channel_flag_password=1 channel_codec_latency_factor=1 channel_codec_is_unencrypted=1 channel_delete_delay=0 channel_flag_maxclients_unlimited=1 channel_flag_maxfamilyclients_unlimited=1 channel_flag_maxfamilyclients_inherited=0 channel_needed_talk_power=0 channel_forced_silence=0 channel_name_phonetic channel_icon_id=0`,
					`cid=4 cpid=0 channel_name=Music channel_topic=Stereo\sMusic channel_codec=5 channel_codec_quality=8 channel_maxclients=-1 channel_maxfamilyclients=-1 channel_order=3 channel_flag_permanent=1 channel_flag_semi_permanent=0 channel_flag_default=0 channel_flag_password=0 channel_codec_latency_factor=1 channel_codec_is_unencrypted=1 channel_delete_delay=0 channel_flag_maxclients_unlimited=1 channel_flag_maxfamilyclients_unlimited=1 channel_flag_maxfamilyclients_inherited=0 channel_needed_talk_power=0 channel_forced_silence=0 channel_name_phonetic channel_icon_id=0`,
				}
				if sessNum == 1 {
					chRows = append(chRows, `cid=99 cpid=0 channel_name=Session1Only channel_topic channel_codec=4 channel_codec_quality=6 channel_maxclients=-1 channel_maxfamilyclients=-1 channel_order=4 channel_flag_permanent=0 channel_flag_semi_permanent=0 channel_flag_default=0 channel_flag_password=0 channel_codec_latency_factor=1 channel_codec_is_unencrypted=1 channel_delete_delay=0 channel_flag_maxclients_unlimited=1 channel_flag_maxfamilyclients_unlimited=1 channel_flag_maxfamilyclients_inherited=0 channel_needed_talk_power=0 channel_forced_silence=0 channel_name_phonetic channel_icon_id=0`)
				}
				m.sendS2CCommandLocked(packet.TypeCommand, []byte(strings.Join(chRows, "|")))
				m.sendS2CCommandLocked(packet.TypeCommand, []byte("channellistfinished"))
				m.sendS2CCommandLocked(packet.TypeCommand, []byte(`notifyservergrouplist sgid=3 name=Server\sAdmin\sTemplate type=0 iconid=0 savedb=1 sortid=0 namemode=0 n_modifyp=100 n_member_addp=100|sgid=6 name=Server\sAdmin type=1 iconid=300 savedb=1 sortid=0 namemode=0 n_modifyp=75 n_member_addp=75|sgid=7 name=Normal type=1 iconid=0 savedb=1 sortid=1 namemode=0 n_modifyp=75 n_member_addp=50|sgid=8 name=Guest type=1 iconid=0 savedb=0 sortid=2 namemode=0 n_modifyp=75 n_member_addp=50`))
				m.sendS2CCommandLocked(packet.TypeCommand, []byte(`notifychannelgrouplist cgid=1 name=CA\sTemplate type=0 iconid=0 savedb=1 sortid=0 namemode=0 n_modifyp=100 n_member_addp=100|cgid=5 name=Channel\sAdmin type=1 iconid=100 savedb=1 sortid=0 namemode=0 n_modifyp=75 n_member_addp=50|cgid=6 name=Operator type=1 iconid=200 savedb=1 sortid=1 namemode=0 n_modifyp=75 n_member_addp=50|cgid=8 name=Guest type=1 iconid=0 savedb=0 sortid=2 namemode=0 n_modifyp=75 n_member_addp=50`))

				enterSelf := fmt.Sprintf(`notifycliententerview cfid=0 ctid=1 reasonid=0 clid=%d client_unique_identifier=%s client_nickname=%s client_input_muted=0 client_output_muted=0 client_outputonly_muted=0 client_input_hardware=1 client_output_hardware=1 client_meta_data client_is_recording=0 client_database_id=100 client_channel_group_id=8 client_servergroups=8 client_away=0 client_away_message client_type=0 client_flag_avatar client_talk_power=50 client_talk_request=0 client_talk_request_msg client_description client_is_talker=0 client_is_priority_speaker=0 client_unread_messages=0 client_nickname_phonetic client_needed_serverquery_view_power=75 client_icon_id=0 client_is_channel_commander=0 client_country client_channel_group_inherited_channel_id=1 client_badges`,
					curClientID, command.Escape(curUID), command.Escape(curNick))
				enterPeer := `notifycliententerview cfid=0 ctid=2 reasonid=0 clid=20 client_unique_identifier=aliceUID123= client_nickname=Alice client_input_muted=0 client_output_muted=0 client_outputonly_muted=0 client_input_hardware=1 client_output_hardware=1 client_meta_data client_is_recording=0 client_database_id=200 client_channel_group_id=8 client_servergroups=8 client_away=0 client_away_message client_type=0 client_flag_avatar client_talk_power=50 client_talk_request=0 client_talk_request_msg client_description client_is_talker=0 client_is_priority_speaker=0 client_unread_messages=0 client_nickname_phonetic client_needed_serverquery_view_power=75 client_icon_id=0 client_is_channel_commander=0 client_country client_channel_group_inherited_channel_id=2 client_badges`
				m.sendS2CCommandLocked(packet.TypeCommand, []byte(enterSelf))
				m.sendS2CCommandLocked(packet.TypeCommand, []byte(enterPeer))

			case "channelsubscribeall":
				m.subscribedAll = true
				m.sendS2CCommandLocked(packet.TypeCommand, []byte(`notifychannelsubscribed cid=2|cid=3|cid=4`))
				sendAckAndErr(protocol.ErrOk, "ok")

			case "channelsubscribe":
				cid := uint64(cmd.First().GetInt("cid"))
				m.sendS2CCommandLocked(packet.TypeCommand, []byte(fmt.Sprintf(`notifychannelsubscribed cid=%d`, cid)))
				sendAckAndErr(protocol.ErrOk, "ok")

			case "channelunsubscribe":
				cid := uint64(cmd.First().GetInt("cid"))
				m.sendS2CCommandLocked(packet.TypeCommand, []byte(fmt.Sprintf(`notifychannelunsubscribed cid=%d`, cid)))
				sendAckAndErr(protocol.ErrOk, "ok")

			case "channelunsubscribeall":
				m.sendS2CCommandLocked(packet.TypeCommand, []byte(`notifychannelunsubscribed cid=2|cid=3|cid=4`))
				sendAckAndErr(protocol.ErrOk, "ok")

			case "clientmove":
				clid := uint16(cmd.First().GetInt("clid"))
				if clid == 0 {
					clid = curClientID
				}
				targetCID := uint64(cmd.First().GetInt("cid"))
				cpw := cmd.First().GetString("cpw")
				m.lastMoveCpw = cpw
				m.lastMovedClient = clid
				m.lastMovedChannel = targetCID
				if targetCID == 3 && clid == curClientID && cpw != crypto.HashPassword("secret") {
					sendAckAndErr(protocol.ErrChannelInvalidPassword, "invalid channel password")
				} else {
					mv := fmt.Sprintf(`notifyclientmoved ctid=%d reasonid=0 clid=%d`, targetCID, clid)
					m.sendS2CCommandLocked(packet.TypeCommand, []byte(mv))
					sendAckAndErr(protocol.ErrOk, "ok")
				}

			case "clientkick":
				clid := uint16(cmd.First().GetInt("clid"))
				reasonID := int(cmd.First().GetInt("reasonid"))
				msg := cmd.First().GetString("reasonmsg")
				m.lastKickClient = clid
				m.lastKickReasonID = reasonID
				m.lastKickMsg = msg
				if reasonID == int(protocol.ReasonKickChannel) {
					mv := fmt.Sprintf(`notifyclientmoved ctid=1 reasonid=%d invokerid=%d invokername=%s invokeruid=%s reasonmsg=%s clid=%d`,
						reasonID, curClientID, command.Escape(curNick), command.Escape(curUID), command.Escape(msg), clid)
					m.sendS2CCommandLocked(packet.TypeCommand, []byte(mv))
				} else {
					left := fmt.Sprintf(`notifyclientleftview cfid=2 ctid=0 reasonid=%d invokerid=%d invokername=%s invokeruid=%s reasonmsg=%s clid=%d`,
						reasonID, curClientID, command.Escape(curNick), command.Escape(curUID), command.Escape(msg), clid)
					m.sendS2CCommandLocked(packet.TypeCommand, []byte(left))
				}
				sendAckAndErr(protocol.ErrOk, "ok")

			case "banclient":
				clid := uint16(cmd.First().GetInt("clid"))
				dur := cmd.First().GetInt("time")
				msg := cmd.First().GetString("banreason")
				m.lastBanClient = clid
				m.lastBanTime = dur
				m.lastBanMsg = msg
				m.nextBanID++
				m.bans = append(m.bans, BanRecord{
					BanID:        m.nextBanID,
					LastNickname: fmt.Sprintf("client-%d", clid),
					Created:      time.Now().Unix(),
					Duration:     dur,
					InvokerDBID:  100,
					InvokerName:  curNick,
					InvokerUID:   curUID,
					Reason:       msg,
				})
				left := fmt.Sprintf(`notifyclientleftview cfid=2 ctid=0 reasonid=%d invokerid=%d invokername=%s invokeruid=%s reasonmsg=%s bantime=%d clid=%d`,
					protocol.ReasonKickServerBan, curClientID, command.Escape(curNick), command.Escape(curUID), command.Escape(msg), dur, clid)
				m.sendS2CCommandLocked(packet.TypeCommand, []byte(left))
				sendAckAndErr(protocol.ErrOk, "ok")

			case "servergroupaddclient":
				row := cmd.First()
				sgid := uint64(row.GetInt("sgid"))
				dbid := uint64(row.GetInt("cldbid"))
				m.lastGroupOp = GroupOpRecord{Command: cmd.Name, GroupID: sgid, DBID: dbid}
				targetCLID := curClientID
				targetUID := curUID
				targetName := curNick
				if dbid == 200 {
					targetCLID = 20
					targetUID = "aliceUID123="
					targetName = "Alice"
				}
				ev := fmt.Sprintf(`notifyservergroupclientadded name=%s sgid=%d invokerid=%d invokername=%s invokeruid=%s clid=%d cluid=%s`,
					command.Escape(targetName), sgid, curClientID, command.Escape(curNick), command.Escape(curUID), targetCLID, command.Escape(targetUID))
				m.sendS2CCommandLocked(packet.TypeCommand, []byte(ev))
				sendAckAndErr(protocol.ErrOk, "ok")

			case "servergroupdelclient":
				row := cmd.First()
				sgid := uint64(row.GetInt("sgid"))
				dbid := uint64(row.GetInt("cldbid"))
				m.lastGroupOp = GroupOpRecord{Command: cmd.Name, GroupID: sgid, DBID: dbid}
				targetCLID := curClientID
				targetUID := curUID
				targetName := curNick
				if dbid == 200 {
					targetCLID = 20
					targetUID = "aliceUID123="
					targetName = "Alice"
				}
				ev := fmt.Sprintf(`notifyservergroupclientdeleted name=%s sgid=%d invokerid=%d invokername=%s invokeruid=%s clid=%d cluid=%s`,
					command.Escape(targetName), sgid, curClientID, command.Escape(curNick), command.Escape(curUID), targetCLID, command.Escape(targetUID))
				m.sendS2CCommandLocked(packet.TypeCommand, []byte(ev))
				sendAckAndErr(protocol.ErrOk, "ok")

			case "setclientchannelgroup":
				row := cmd.First()
				cgid := uint64(row.GetInt("cgid"))
				cid := uint64(row.GetInt("cid"))
				dbid := uint64(row.GetInt("cldbid"))
				m.lastGroupOp = GroupOpRecord{Command: cmd.Name, GroupID: cgid, ChanID: cid, DBID: dbid}
				targetCLID := curClientID
				if dbid == 200 {
					targetCLID = 20
				}
				ev := fmt.Sprintf(`notifyclientchannelgroupchanged invokerid=%d invokername=%s invokeruid=%s cgid=%d cgi=%d cid=%d clid=%d`,
					curClientID, command.Escape(curNick), command.Escape(curUID), cgid, cid, cid, targetCLID)
				m.sendS2CCommandLocked(packet.TypeCommand, []byte(ev))
				sendAckAndErr(protocol.ErrOk, "ok")

			case "tokenadd", "privilegekeyadd":
				if cmd.Name == "tokenadd" && m.rejectTokenAdminCmd {
					sendAckAndErr(protocol.ErrCommandNotFound, "command not found")
				} else {
					row := cmd.First()
					m.lastTokenAdminCmd = cmd.Name
					m.nextTokenSeq++
					tok := fmt.Sprintf("MOCK-KEY-%d", m.nextTokenSeq)
					rec := TokenRecord{
						Token:       tok,
						Type:        int(row.GetInt("tokentype")),
						ID1:         uint64(row.GetInt("tokenid1")),
						ID2:         uint64(row.GetInt("tokenid2")),
						Created:     time.Now().Unix(),
						Description: row.GetString("tokendescription"),
					}
					m.tokens = append(m.tokens, rec)
					m.sendS2CCommandLocked(packet.TypeCommand, []byte(fmt.Sprintf(`notifytokenadd token=%s`, command.Escape(tok))))
					sendAckAndErr(protocol.ErrOk, "ok")
				}

			case "tokenlist", "privilegekeylist":
				if cmd.Name == "tokenlist" && m.rejectTokenAdminCmd {
					sendAckAndErr(protocol.ErrCommandNotFound, "command not found")
				} else {
					m.lastTokenAdminCmd = cmd.Name
					if len(m.tokens) == 0 {
						sendAckAndErr(protocol.ErrDatabaseEmptyResult, "database empty result set")
					} else {
						parts := make([]string, 0, len(m.tokens))
						for i, rec := range m.tokens {
							prefix := ""
							if i == 0 {
								prefix = "notifytokenlist "
							}
							parts = append(parts, fmt.Sprintf(`%stoken=%s token_type=%d token_id1=%d token_id2=%d token_created=%d token_description=%s`,
								prefix, command.Escape(rec.Token), rec.Type, rec.ID1, rec.ID2, rec.Created, command.Escape(rec.Description)))
						}
						m.sendS2CCommandLocked(packet.TypeCommand, []byte(strings.Join(parts, "|")))
						sendAckAndErr(protocol.ErrOk, "ok")
					}
				}

			case "tokendelete", "privilegekeydelete":
				if cmd.Name == "tokendelete" && m.rejectTokenAdminCmd {
					sendAckAndErr(protocol.ErrCommandNotFound, "command not found")
				} else {
					m.lastTokenAdminCmd = cmd.Name
					tok := cmd.First().GetString("token")
					idx := -1
					for i, rec := range m.tokens {
						if rec.Token == tok {
							idx = i
							break
						}
					}
					if idx < 0 {
						sendAckAndErr(protocol.ErrPrivilegeKeyInvalid, "invalid privilege key")
					} else {
						m.tokens = append(m.tokens[:idx], m.tokens[idx+1:]...)
						sendAckAndErr(protocol.ErrOk, "ok")
					}
				}

			case "serveredit":
				m.ensureSrvStateLocked(m.sessions)
				row := cmd.First()
				eb := command.NewBuilder("notifyserveredited").
					ParamUint("invokerid", uint64(curClientID)).
					Param("invokername", curNick).
					Param("invokeruid", curUID).
					ParamInt("reasonid", int64(protocol.ReasonChanneledit))
				if name, ok := row.Get("virtualserver_name"); ok {
					m.srvNameCustom = true
					m.srvState.Name = name
					eb.Param("virtualserver_name", name)
				}
				if w, ok := row.Get("virtualserver_welcomemessage"); ok {
					m.srvState.Welcome = w
				}
				if hm, ok := row.Get("virtualserver_hostmessage"); ok {
					m.srvState.HostMessage = hm
				}
				if mode, ok := row.Get("virtualserver_hostmessage_mode"); ok {
					_ = mode
					m.srvState.HostMsgMode = int(row.GetInt("virtualserver_hostmessage_mode"))
				}
				if v, ok := row.Get("virtualserver_hostbanner_url"); ok {
					m.srvState.BannerURL = v
					eb.Param("virtualserver_hostbanner_url", v)
				}
				if v, ok := row.Get("virtualserver_hostbanner_gfx_url"); ok {
					m.srvState.BannerGfxURL = v
					eb.Param("virtualserver_hostbanner_gfx_url", v)
				}
				if _, ok := row.Get("virtualserver_hostbanner_gfx_interval"); ok {
					iv := int(row.GetInt("virtualserver_hostbanner_gfx_interval"))
					m.srvState.BannerGfxInterval = iv
					eb.ParamInt("virtualserver_hostbanner_gfx_interval", int64(iv))
				}
				if _, ok := row.Get("virtualserver_hostbanner_mode"); ok {
					bm := int(row.GetInt("virtualserver_hostbanner_mode"))
					m.srvState.BannerMode = bm
					eb.ParamInt("virtualserver_hostbanner_mode", int64(bm))
				}
				if v, ok := row.Get("virtualserver_hostbutton_tooltip"); ok {
					m.srvState.ButtonTooltip = v
					eb.Param("virtualserver_hostbutton_tooltip", v)
				}
				if v, ok := row.Get("virtualserver_hostbutton_url"); ok {
					m.srvState.ButtonURL = v
					eb.Param("virtualserver_hostbutton_url", v)
				}
				if v, ok := row.Get("virtualserver_hostbutton_gfx_url"); ok {
					m.srvState.ButtonGfxURL = v
					eb.Param("virtualserver_hostbutton_gfx_url", v)
				}
				if pw, ok := row.Get("virtualserver_password"); ok {
					m.srvState.Password = pw
				}
				if _, ok := row.Get("virtualserver_maxclients"); ok {
					m.srvState.MaxClients = uint16(row.GetInt("virtualserver_maxclients"))
				}
				if _, ok := row.Get("virtualserver_needed_identity_security_level"); ok {
					m.srvState.SecurityLevel = uint8(row.GetInt("virtualserver_needed_identity_security_level"))
				}
				m.sendS2CCommandLocked(packet.TypeCommand, eb.Bytes())
				sendAckAndErr(protocol.ErrOk, "ok")

			case "banlist":
				if len(m.bans) == 0 {
					sendAckAndErr(protocol.ErrDatabaseEmptyResult, "database empty result set")
				} else {
					parts := make([]string, 0, len(m.bans))
					for i, rec := range m.bans {
						prefix := ""
						if i == 0 {
							prefix = "notifybanlist "
						}
						parts = append(parts, fmt.Sprintf(`%sbanid=%d ip=%s name=%s uid=%s lastnickname=%s created=%d duration=%d invokercldbid=%d invokername=%s invokeruid=%s reason=%s enforcements=%d`,
							prefix, rec.BanID, command.Escape(rec.IP), command.Escape(rec.Name), command.Escape(rec.UID),
							command.Escape(rec.LastNickname), rec.Created, rec.Duration, rec.InvokerDBID,
							command.Escape(rec.InvokerName), command.Escape(rec.InvokerUID), command.Escape(rec.Reason), rec.Enforcements))
					}
					m.sendS2CCommandLocked(packet.TypeCommand, []byte(strings.Join(parts, "|")))
					sendAckAndErr(protocol.ErrOk, "ok")
				}

			case "banadd":
				row := cmd.First()
				m.nextBanID++
				m.bans = append(m.bans, BanRecord{
					BanID:       m.nextBanID,
					IP:          row.GetString("ip"),
					Name:        row.GetString("name"),
					UID:         row.GetString("uid"),
					Created:     time.Now().Unix(),
					Duration:    row.GetInt("time"),
					InvokerDBID: 100,
					InvokerName: curNick,
					InvokerUID:  curUID,
					Reason:      row.GetString("banreason"),
				})
				sendAckAndErr(protocol.ErrOk, "ok")

			case "bandel":
				banID := uint32(cmd.First().GetInt("banid"))
				idx := -1
				for i, rec := range m.bans {
					if rec.BanID == banID {
						idx = i
						break
					}
				}
				if idx < 0 {
					sendAckAndErr(protocol.ErrBanInvalidId, "invalid ban id")
				} else {
					m.bans = append(m.bans[:idx], m.bans[idx+1:]...)
					sendAckAndErr(protocol.ErrOk, "ok")
				}

			case "channelcreate":
				row := cmd.First()
				if m.nextChannelID < 200 {
					m.nextChannelID = 200
				}
				cid := m.nextChannelID
				m.nextChannelID++
				name := row.GetString("channel_name")
				m.lastCreatedChannel = name
				cpid := uint64(row.GetInt("cpid"))
				if m.chParents == nil {
					m.chParents = make(map[uint64]uint64)
				}
				m.chParents[cid] = cpid
				topic := row.GetString("channel_topic")
				codec := row.GetInt("channel_codec")
				if codec == 0 {
					codec = int64(protocol.CodecOpusVoice)
				}
				qual := row.GetInt("channel_codec_quality")
				if qual == 0 {
					qual = 6
				}
				maxCl := row.GetInt("channel_maxclients")
				unlim := 1
				if v, ok := row.Get("channel_flag_maxclients_unlimited"); ok {
					if v == "0" {
						unlim = 0
					}
				} else if maxCl >= 0 {
					maxCl = -1
				}
				perm := 1
				if v, ok := row.Get("channel_flag_permanent"); ok && v == "0" {
					perm = 0
				}
				semi := 0
				if v, ok := row.Get("channel_flag_semi_permanent"); ok && v == "1" {
					semi = 1
				}
				hasPw := 0
				if v, ok := row.Get("channel_flag_password"); ok && v == "1" {
					hasPw = 1
				}
				ev := fmt.Sprintf(`notifychannelcreated cid=%d cpid=%d channel_name=%s channel_topic=%s channel_codec=%d channel_codec_quality=%d channel_maxclients=%d channel_maxfamilyclients=-1 channel_order=0 channel_flag_permanent=%d channel_flag_semi_permanent=%d channel_flag_default=0 channel_flag_password=%d channel_codec_latency_factor=1 channel_codec_is_unencrypted=0 channel_delete_delay=0 channel_flag_maxclients_unlimited=%d channel_flag_maxfamilyclients_unlimited=1 channel_flag_maxfamilyclients_inherited=0 channel_needed_talk_power=0 channel_forced_silence=0 channel_name_phonetic channel_icon_id=0 invokerid=%d invokername=%s invokeruid=%s`,
					cid, cpid, command.Escape(name), command.Escape(topic), codec, qual, maxCl, perm, semi, hasPw, unlim, curClientID, command.Escape(curNick), command.Escape(curUID))
				m.sendS2CCommandLocked(packet.TypeCommand, []byte(ev))
				sendAckAndErr(protocol.ErrOk, "ok")

			case "channeledit":
				row := cmd.First()
				cid := uint64(row.GetInt("cid"))
				m.lastEditedChannelID = cid
				eb := command.NewBuilder("notifychanneledited").
					ParamUint("cid", cid).
					ParamInt("reasonid", int64(protocol.ReasonChanneledit)).
					ParamUint("invokerid", uint64(curClientID)).
					Param("invokername", curNick).
					Param("invokeruid", curUID)
				if name, ok := row.Get("channel_name"); ok {
					m.lastEditedChannelName = name
					eb.Param("channel_name", name)
				}
				if topic, ok := row.Get("channel_topic"); ok {
					eb.Param("channel_topic", topic)
				}
				if desc, ok := row.Get("channel_description"); ok {
					eb.Param("channel_description", desc)
				}
				if pw, ok := row.Get("channel_password"); ok {
					m.lastEditedChannelPw = pw
					if pw == "" {
						eb.Param("channel_flag_password", "0")
					} else {
						eb.Param("channel_flag_password", "1")
					}
				}
				if v, ok := row.Get("channel_codec"); ok {
					eb.Param("channel_codec", v)
				}
				if v, ok := row.Get("channel_codec_quality"); ok {
					eb.Param("channel_codec_quality", v)
				}
				if v, ok := row.Get("channel_maxclients"); ok {
					eb.Param("channel_maxclients", v)
				}
				if v, ok := row.Get("channel_flag_maxclients_unlimited"); ok {
					eb.Param("channel_flag_maxclients_unlimited", v)
				}
				if v, ok := row.Get("channel_flag_permanent"); ok {
					eb.Param("channel_flag_permanent", v)
				}
				if v, ok := row.Get("channel_flag_semi_permanent"); ok {
					eb.Param("channel_flag_semi_permanent", v)
				}
				if v, ok := row.Get("channel_order"); ok {
					m.lastEditedChOrderID = cid
					m.lastEditedChOrder = uint64(row.GetInt("channel_order"))
					eb.Param("channel_order", v)
				}
				m.sendS2CCommandLocked(packet.TypeCommand, eb.Bytes())
				sendAckAndErr(protocol.ErrOk, "ok")

			case "channeldelete":
				row := cmd.First()
				cid := uint64(row.GetInt("cid"))
				force := row.GetString("force") == "1"
				m.lastDeletedChannelID = cid
				m.lastDeletedForce = force
				ev := fmt.Sprintf(`notifychanneldeleted cid=%d invokerid=%d invokername=%s invokeruid=%s`,
					cid, curClientID, command.Escape(curNick), command.Escape(curUID))
				m.sendS2CCommandLocked(packet.TypeCommand, []byte(ev))
				sendAckAndErr(protocol.ErrOk, "ok")

			case "messagelist", "messageget", "messageadd", "messageupdateflag", "messagedel":
				code := m.handleMailLocked(cmd, curUID, curClientID)
				sendAckAndErr(code, code.Description())

			case "clientchatclosed",
				"complainlist", "complainadd", "complaindel", "complaindelall",
				"servertemppasswordlist", "servertemppasswordadd", "servertemppassworddel",
				"logview", "bandelall":
				code, msg, extra := m.handleOpsLocked(cmd, curUID, curNick)
				sendAckAndErrExtra(code, msg, extra)
			case "channelmove":
				row := cmd.First()
				cid := uint64(row.GetInt("cid"))
				cpid := uint64(row.GetInt("cpid"))
				order := uint64(row.GetInt("order"))
				curParent := uint64(0)
				if m.chParents != nil {
					curParent = m.chParents[cid]
				}
				if cpid == curParent {
					sendAckAndErr(protocol.ErrChannelAlreadyIn, "already member of channel")
					break
				}
				if m.chParents == nil {
					m.chParents = make(map[uint64]uint64)
				}
				m.chParents[cid] = cpid
				m.lastMovedChID = cid
				m.lastMovedChParent = cpid
				m.lastMovedChOrder = order
				ev := fmt.Sprintf(`notifychannelmoved cid=%d cpid=%d order=%d reasonid=1 invokerid=%d invokername=%s invokeruid=%s`,
					cid, cpid, order, curClientID, command.Escape(curNick), command.Escape(curUID))
				m.sendS2CCommandLocked(packet.TypeCommand, []byte(ev))
				sendAckAndErr(protocol.ErrOk, "ok")

			case "sendtextmessage":
				mode := int(cmd.First().GetInt("targetmode"))
				target := uint16(cmd.First().GetInt("target"))
				msg := cmd.First().GetString("msg")
				m.lastChatMode = mode
				m.lastChatTarget = target
				m.lastChatMsg = msg
				echo := fmt.Sprintf(`notifytextmessage targetmode=%d msg=%s invokerid=%d invokername=%s invokeruid=%s`,
					mode, command.Escape(msg), curClientID, command.Escape(curNick), command.Escape(curUID))
				if mode == int(protocol.TextMessageTargetModeClient) {
					echo += fmt.Sprintf(" target=%d", target)
				}
				m.sendS2CCommandLocked(packet.TypeCommand, []byte(echo))
				sendAckAndErr(protocol.ErrOk, "ok")

			case "tokenuse", "privilegekeyuse":
				if cmd.Name == "tokenuse" && m.rejectTokenUseCmd {
					sendAckAndErr(protocol.ErrCommandNotFound, "command not found")
				} else {
					tok := cmd.First().GetString("token")
					m.lastTokenCmd = cmd.Name
					m.lastTokenValue = tok
					if tok == "" || tok == "invalid" || (m.validToken != "" && tok != m.validToken) {
						sendAckAndErr(protocol.ErrPrivilegeKeyInvalid, "invalid privilege key")
					} else {
						m.askForPrivilegeKey = false
						note := fmt.Sprintf(`notifytokenused token=%s clid=%d cldbid=100 cluid=%s`,
							command.Escape(tok), curClientID, command.Escape(curUID))
						m.sendS2CCommandLocked(packet.TypeCommand, []byte(note))
						sendAckAndErr(protocol.ErrOk, "ok")
					}
				}

			case "clientpoke":
				msg := cmd.First().GetString("msg")
				m.lastPokeMsg = msg
				poke := fmt.Sprintf(`notifyclientpoke invokerid=%d invokername=%s invokeruid=%s msg=%s`,
					curClientID, command.Escape(curNick), command.Escape(curUID), command.Escape(msg))
				m.sendS2CCommandLocked(packet.TypeCommandLow, []byte(poke))
				sendAckAndErr(protocol.ErrOk, "ok")

			case "plugincmd":
				name := cmd.First().GetString("name")
				data := cmd.First().GetString("data")
				tmode := cmd.First().GetInt("targetmode")
				var targetCID uint16
				if rawT, ok := cmd.First().Get("target"); ok {
					var parsed uint64
					for _, ch := range rawT {
						if ch < '0' || ch > '9' {
							break
						}
						parsed = parsed*10 + uint64(ch-'0')
					}
					targetCID = uint16(parsed)
				}
				m.lastPluginCmd = data
				cb := m.onPluginCmd
				from := curClientID
				sendAckAndErr(protocol.ErrOk, "ok")
				if cb != nil {
					m.mu.Unlock()
					cb(from, name, data, int(tmode), targetCID)
					m.mu.Lock()
				}

			case "clientdblist", "clientdbfind", "clientdbinfo", "clientdbedit", "clientdbdelete",
				"clientgetnamefromuid", "clientgetnamefromdbid", "clientgetdbidfromuid",
				"clientgetuidfromclid", "clientgetids", "clientfind", "channelfind":
				code := m.directoryCommandLocked(cmd, curClientID, curUID, curNick)
				sendAckAndErr(code, code.Description())

			case "ftinitupload", "ftinitdownload":
				sendAckAndErr(protocol.ErrOk, "ok")
				m.startAvatarLocked(cmd, curUID)

			case "ftgetfileinfo":
				name := cmd.First().GetString("name")
				data := m.avatars[name]
				if len(data) == 0 {
					sendAckAndErr(protocol.ErrFileNotFound, "no such avatar")
					break
				}
				info := command.NewBuilder("notifyfileinfo").ParamInt("cid", 0).Param("path", "/").
					Param("name", strings.TrimPrefix(name, "/")).ParamInt("size", int64(len(data)))
				m.sendS2CCommandLocked(packet.TypeCommand, info.Bytes())
				sendAckAndErr(protocol.ErrOk, "ok")

			case "clientupdate":
				row := cmd.First()
				ub := command.NewBuilder("notifyclientupdated").ParamUint("clid", uint64(curClientID))
				if nick, ok := row.Get("client_nickname"); ok {
					curNick = nick
					m.lastNick = nick
					ub.Param("client_nickname", nick)
				}
				if v, ok := row.Get("client_is_channel_commander"); ok {
					ub.Param("client_is_channel_commander", v)
				}
				if v, ok := row.Get("client_away"); ok {
					ub.Param("client_away", v)
				}
				if v, ok := row.Get("client_flag_avatar"); ok {
					ub.Param("client_flag_avatar", v)
				}
				if v, ok := row.Get("client_away_message"); ok {
					ub.Param("client_away_message", v)
				}
				if v, ok := row.Get("client_input_muted"); ok {
					m.lastInputMuted = v == "1"
					ub.Param("client_input_muted", v)
				}
				if v, ok := row.Get("client_output_muted"); ok {
					m.lastOutputMuted = v == "1"
					ub.Param("client_output_muted", v)
				}
				if v, ok := row.Get("client_input_hardware"); ok {
					ub.Param("client_input_hardware", v)
				}
				if v, ok := row.Get("client_output_hardware"); ok {
					ub.Param("client_output_hardware", v)
				}
				if v, ok := row.Get("client_talk_request"); ok {
					if v == "1" {
						ub.ParamInt("client_talk_request", 1700000123)
					} else {
						ub.ParamInt("client_talk_request", 0)
					}
				}
				if v, ok := row.Get("client_talk_request_msg"); ok {
					ub.Param("client_talk_request_msg", v)
				}
				m.sendS2CCommandLocked(packet.TypeCommand, ub.Bytes())
				sendAckAndErr(protocol.ErrOk, "ok")

			case "clientedit":
				row := cmd.First()
				clid := uint16(row.GetInt("clid"))
				if clid == 0 {
					clid = curClientID
				}
				ub := command.NewBuilder("notifyclientupdated").ParamUint("clid", uint64(clid))
				if desc, ok := row.Get("client_description"); ok {
					m.lastDesc = desc
					ub.Param("client_description", desc)
				}
				if talker, ok := row.Get("client_is_talker"); ok {
					m.lastTalkerClient = clid
					m.lastTalkerGranted = talker == "1"
					ub.Param("client_is_talker", talker)
				}
				m.sendS2CCommandLocked(packet.TypeCommand, ub.Bytes())
				sendAckAndErr(protocol.ErrOk, "ok")

			case "channelgetdescription":
				cid := uint64(cmd.First().GetInt("cid"))
				low := fmt.Sprintf(`notifychanneledited cid=%d reasonid=10 channel_description=Mock\sChannel\sDescription`, cid)
				m.sendS2CCommandLocked(packet.TypeCommandLow, []byte(low))
				sendAckAndErr(protocol.ErrOk, "ok")

			case "clientgetvariables":
				clid := uint64(cmd.First().GetInt("clid"))
				up := fmt.Sprintf(`notifyclientupdated clid=%d client_version=3.6.3 client_platform=Windows client_created=1700000000 client_lastconnected=1700001000 client_totalconnections=42 client_month_bytes_uploaded=0 client_month_bytes_downloaded=0 client_total_bytes_uploaded=0 client_total_bytes_downloaded=0`, clid)
				m.sendS2CCommandLocked(packet.TypeCommand, []byte(up))
				sendAckAndErr(protocol.ErrOk, "ok")

			case "servergetvariables":
				m.ensureSrvStateLocked(m.sessions)
				hasPw := 0
				if m.srvState.Password != "" {
					hasPw = 1
				}
				up := fmt.Sprintf(`notifyserverupdated virtualserver_welcomemessage=%s virtualserver_maxclients=%d virtualserver_hostmessage=%s virtualserver_hostmessage_mode=%d virtualserver_uptime=3600 virtualserver_flag_password=%d virtualserver_default_channel_admin_group=5 virtualserver_max_download_total_bandwidth=0 virtualserver_max_upload_total_bandwidth=0 virtualserver_complain_autoban_count=5 virtualserver_complain_autoban_time=1200 virtualserver_complain_remove_time=3600 virtualserver_min_clients_in_channel_before_forced_silence=100 virtualserver_antiflood_points_tick_reduce=5 virtualserver_antiflood_points_needed_command_block=150 virtualserver_antiflood_points_needed_ip_block=250 virtualserver_antiflood_points_needed_plugin_block=0 virtualserver_client_connections=12 virtualserver_channelsonline=4 virtualserver_clientsonline=2 virtualserver_query_client_connections=0 virtualserver_queryclientsonline=0 virtualserver_download_quota=0 virtualserver_upload_quota=0 virtualserver_month_bytes_downloaded=0 virtualserver_month_bytes_uploaded=0 virtualserver_total_bytes_downloaded=0 virtualserver_total_bytes_uploaded=0 virtualserver_port=9987 virtualserver_autostart=1 virtualserver_machine_id virtualserver_needed_identity_security_level=%d virtualserver_log_client=0 virtualserver_log_query=0 virtualserver_log_channel=0 virtualserver_log_permissions=0 virtualserver_log_server=0 virtualserver_log_filetransfer=0 virtualserver_min_client_version=0 virtualserver_reserved_slots=0 virtualserver_total_packetloss_speech=0.01 virtualserver_total_packetloss_keepalive=0.00 virtualserver_total_packetloss_control=0.00 virtualserver_total_packetloss_total=0.005 virtualserver_total_ping=22.5 virtualserver_weblist_enabled=0 virtualserver_min_android_version=0 virtualserver_min_ios_version=0`,
					command.Escape(m.srvState.Welcome), m.srvState.MaxClients, command.Escape(m.srvState.HostMessage), m.srvState.HostMsgMode, hasPw, m.srvState.SecurityLevel)
				m.sendS2CCommandLocked(packet.TypeCommand, []byte(up))
				sendAckAndErr(protocol.ErrOk, "ok")

			case "getconnectioninfo":
				m.connInfoReqCount++
				clid := uint64(cmd.First().GetInt("clid"))
				info := fmt.Sprintf(`notifyconnectioninfo clid=%d connection_ping=24.5000 connection_ping_deviation=2.1000 connection_connected_time=15000 connection_packets_sent_speech=120 connection_packets_sent_keepalive=15 connection_packets_sent_control=30 connection_bytes_sent_speech=9600 connection_bytes_sent_keepalive=300 connection_bytes_sent_control=2400 connection_packets_received_speech=118 connection_packets_received_keepalive=15 connection_packets_received_control=29 connection_bytes_received_speech=9440 connection_bytes_received_keepalive=300 connection_bytes_received_control=2300 connection_server2client_packetloss_speech=0.0150 connection_server2client_packetloss_keepalive=0.0000 connection_server2client_packetloss_control=0.0000 connection_server2client_packetloss_total=0.0100 connection_client2server_packetloss_speech=0.0050 connection_client2server_packetloss_keepalive=0.0000 connection_client2server_packetloss_control=0.0000 connection_client2server_packetloss_total=0.0040 connection_bandwidth_sent_last_second_speech=4000 connection_bandwidth_sent_last_second_keepalive=40 connection_bandwidth_sent_last_second_control=200 connection_bandwidth_sent_last_minute_speech=3800 connection_bandwidth_sent_last_minute_keepalive=40 connection_bandwidth_sent_last_minute_control=150 connection_bandwidth_received_last_second_speech=3900 connection_bandwidth_received_last_second_keepalive=40 connection_bandwidth_received_last_second_control=180 connection_bandwidth_received_last_minute_speech=3700 connection_bandwidth_received_last_minute_keepalive=40 connection_bandwidth_received_last_minute_control=140 connection_filetransfer_bandwidth_sent=0 connection_filetransfer_bandwidth_received=0 connection_idle_time=1200`, clid)
				m.sendS2CCommandLocked(packet.TypeCommandLow, []byte(info))
				sendAckAndErr(protocol.ErrOk, "ok")

			case "serverrequestconnectioninfo":
				m.srvConnInfoReqCount++
				info := `notifyserverconnectioninfo connection_filetransfer_bandwidth_sent=0 connection_filetransfer_bandwidth_received=0 connection_filetransfer_bytes_sent_total=0 connection_filetransfer_bytes_received_total=0 connection_packets_sent_total=500 connection_bytes_sent_total=45000 connection_packets_received_total=490 connection_bytes_received_total=44000 connection_bandwidth_sent_last_second_total=5200 connection_bandwidth_sent_last_minute_total=4800 connection_bandwidth_received_last_second_total=5100 connection_bandwidth_received_last_minute_total=4700 connection_connected_time=3600000 connection_packetloss_total=0.0080 connection_ping=21.2500`
				m.sendS2CCommandLocked(packet.TypeCommandLow, []byte(info))
				sendAckAndErr(protocol.ErrOk, "ok")

			case "setconnectioninfo":
				m.setConnInfoSeen++
				sendAckAndErr(protocol.ErrOk, "ok")

			case "clientdisconnect":
				m.disconnectSeen.Store(true)
				m.sendS2CLocked(packet.TypeAck, packet.FlagUnencrypted, m.s2cAckPId, packet.BuildAckPayload(pID), false)
				m.s2cAckPId++

			default:
				sendAckAndErr(protocol.ErrOk, "ok")
			}
		}
		m.mu.Unlock()
	}
}
