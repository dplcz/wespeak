package client

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"log"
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

type testLogWriter struct{ t *testing.T }

func (w testLogWriter) Write(p []byte) (int, error) {
	w.t.Log(strings.TrimRight(string(p), "\n"))
	return len(p), nil
}

// mockTS3Server simulates a full TS3 3.1+ UDP server supporting multiple sequential sessions
// (for testing reconnects, kicks, encrypted channels, chat, pokes, and state updates).
type mockTS3Server struct {
	t        *testing.T
	conn     *net.UDPConn
	srvID    *crypto.Identity
	srvOmega string
	rootPriv *edwards25519.Scalar
	rootPub  *edwards25519.Point
	srvEph   *edwards25519.Scalar
	licBytes []byte
	licProof []byte

	mu             sync.Mutex
	sessions       int
	seenUIDs       []string
	subscribedAll  bool
	lastMoveCpw    string
	lastChatMode   int
	lastChatTarget uint16
	lastChatMsg    string
	lastPokeMsg    string
	lastDesc       string
	lastNick       string
	dropPackets    atomic.Bool
	kickOnCommand  string // if non-empty, kick client with ReasonKickServer when this command arrives
	disconnectSeen atomic.Bool

	// Current active session crypto & counters (for server-initiated pushes).
	curAddr       *net.UDPAddr
	curSharedIV   [64]byte
	curSharedMac  [8]byte
	curHasShared  bool
	s2cCmdPId     uint16
	s2cCmdLowPId  uint16
	s2cAckPId     uint16
	s2cAckLowPId  uint16
	s2cVoicePId   uint16
	s2cWhisperPId uint16
	rxVoices      []mockVoiceRx

	stopCh chan struct{}
	doneCh chan struct{}
}

type mockVoiceRx struct {
	pType     packet.PacketType
	flags     uint8
	encrypted bool
	payload   []byte
}

func startMockTS3Server(t *testing.T) *mockTS3Server {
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
		t.Fatal(err)
	}
	srvOmega, err := srvID.Omega()
	if err != nil {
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
	licBuf.WriteString("Mock TS3 M2\x00")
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
		t.Fatal(err)
	}

	h0 := sha512.Sum512(b0Raw[1:])
	e0, _ := new(edwards25519.Scalar).SetBytesWithClamping(h0[:32])
	d0 := new(edwards25519.Scalar).MultiplyAdd(b0Priv, e0, rootPriv)
	h1 := sha512.Sum512(b1Raw[1:])
	e1, _ := new(edwards25519.Scalar).SetBytesWithClamping(h1[:32])
	srvEph := new(edwards25519.Scalar).MultiplyAdd(b1Priv, e1, d0)

	m := &mockTS3Server{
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

func (m *mockTS3Server) addr() string { return m.conn.LocalAddr().String() }

func (m *mockTS3Server) close() {
	close(m.stopCh)
	_ = m.conn.Close()
	<-m.doneCh
}

func (m *mockTS3Server) deriveKey(dir crypto.Direction, pType byte, pID uint16, iv [64]byte) ([16]byte, [16]byte) {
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

func (m *mockTS3Server) sendS2CLocked(pType packet.PacketType, flags uint8, pID uint16, payload []byte, useFake bool) {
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

func (m *mockTS3Server) sendS2CCommandLocked(pType packet.PacketType, payload []byte) {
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

func (m *mockTS3Server) pushCmd(raw string, low bool) {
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

func (m *mockTS3Server) pushVoice(pType packet.PacketType, encrypted bool, payload []byte) {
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
		m.s2cWhisperPId++
		pid = m.s2cWhisperPId
	} else {
		m.s2cVoicePId++
		pid = m.s2cVoicePId
	}
	m.sendS2CLocked(pType, flags, pid, payload, false)
}

func (m *mockTS3Server) serve() {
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
	var curChannelID uint64
	var curNick string
	var curUID string

	for {
		_ = m.conn.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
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
				m.rxVoices = append(m.rxVoices, mockVoiceRx{
					pType:     pType,
					flags:     flags,
					encrypted: encrypted,
					payload:   pt,
				})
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

				// Reset per-session state for new handshake.
				m.curAddr = addr
				m.curHasShared = false
				m.s2cCmdPId = 1
				m.s2cCmdLowPId = 1
				m.s2cAckPId = 1
				m.s2cAckLowPId = 1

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
				// Reply with Pong carrying Ping's PId.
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
			if buf[12]&packet.FlagCompressed != 0 {
				pt, err = quicklz.Decompress(pt)
				if err != nil {
					m.mu.Unlock()
					continue
				}
			}
			cmd := command.Parse(string(pt))
			rc := cmd.First().GetString("return_code")

			ackType := packet.TypeAck
			ackPId := m.s2cAckPId
			if pType == packet.TypeCommandLow {
				ackType = packet.TypeAckLow
				ackPId = m.s2cAckLowPId
			}

			sendAckAndErr := func(errCode protocol.ErrorCode, errMsg string) {
				// Send unencrypted SharedMac Ack just like real TS3 3.13.7!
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
						Param("return_code", rc).
						Bytes()
					m.sendS2CLocked(packet.TypeCommand, packet.FlagNewProtocol, m.s2cCmdPId, eb, false)
					m.s2cCmdPId++
				}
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

			if m.kickOnCommand != "" && cmd.Name == m.kickOnCommand {
				sendAckAndErr(protocol.ErrOk, "ok")
				kick := fmt.Sprintf(`notifyclientleftview cfid=%d ctid=0 reasonid=%d reasonmsg=kicked\sby\sadmin invokerid=1 invokername=Admin clid=%d`,
					curChannelID, protocol.ReasonKickServer, curClientID)
				m.sendS2CLocked(packet.TypeCommand, packet.FlagNewProtocol, m.s2cCmdPId, []byte(kick), false)
				m.s2cCmdPId++
				m.mu.Unlock()
				continue
			}

			switch cmd.Name {
			case "clientinit":
				m.sessions++
				sessNum := m.sessions
				m.seenUIDs = append(m.seenUIDs, curUID)
				curClientID = uint16(10 + sessNum)
				curChannelID = 1
				curNick = cmd.First().GetString("client_nickname")
				m.sendS2CLocked(packet.TypeAck, packet.FlagUnencrypted, m.s2cAckPId, packet.BuildAckPayload(pID), false)
				m.s2cAckPId++

				initSrv := fmt.Sprintf(`initserver virtualserver_name=Mock\sTS3\s#%d virtualserver_welcomemessage=Welcome virtualserver_platform=Linux virtualserver_version=3.13.7 virtualserver_maxclients=32 virtualserver_created=0 virtualserver_codec_encryption_mode=0 virtualserver_hostmessage virtualserver_hostmessage_mode=0 virtualserver_default_server_group=8 virtualserver_default_channel_group=8 virtualserver_hostbanner_url virtualserver_hostbanner_gfx_url virtualserver_hostbanner_gfx_interval=0 virtualserver_priority_speaker_dimm_modificator=-18 virtualserver_id=1 virtualserver_hostbutton_tooltip virtualserver_hostbutton_url virtualserver_hostbutton_gfx_url virtualserver_name_phonetic virtualserver_icon_id=0 virtualserver_ask_for_privilegekey=0 virtualserver_hostbanner_mode=0 virtualserver_channel_temp_delete_delay_default=0 pv=6 lt=7 aclid=%d acn=%s client_talk_power=50 client_needed_serverquery_view_power=75`,
					sessNum, curClientID, command.Escape(curNick))
				m.sendS2CCommandLocked(packet.TypeCommand, []byte(initSrv))

				// Channels: 1=Lobby (default, unencrypted), 2=饥 (voice encrypted, no pw), 3=Locked (pw="secret")
				// Session 1 also has an extra temp channel 99 to verify Book resets cleanly on reconnect!
				chRows := []string{
					`channellist cid=2 cpid=0 channel_name=饥 channel_topic=Encrypted\sVoice channel_codec=4 channel_codec_quality=8 channel_maxclients=-1 channel_maxfamilyclients=-1 channel_order=1 channel_flag_permanent=1 channel_flag_semi_permanent=0 channel_flag_default=0 channel_flag_password=0 channel_codec_latency_factor=1 channel_codec_is_unencrypted=0 channel_delete_delay=0 channel_flag_maxclients_unlimited=1 channel_flag_maxfamilyclients_unlimited=1 channel_flag_maxfamilyclients_inherited=0 channel_needed_talk_power=0 channel_forced_silence=0 channel_name_phonetic channel_icon_id=0`,
					`cid=1 cpid=0 channel_name=Lobby channel_topic=Main channel_codec=4 channel_codec_quality=6 channel_maxclients=-1 channel_maxfamilyclients=-1 channel_order=0 channel_flag_permanent=1 channel_flag_semi_permanent=0 channel_flag_default=1 channel_flag_password=0 channel_codec_latency_factor=1 channel_codec_is_unencrypted=1 channel_delete_delay=0 channel_flag_maxclients_unlimited=1 channel_flag_maxfamilyclients_unlimited=1 channel_flag_maxfamilyclients_inherited=0 channel_needed_talk_power=0 channel_forced_silence=0 channel_name_phonetic channel_icon_id=0`,
					`cid=3 cpid=0 channel_name=Locked channel_topic channel_codec=4 channel_codec_quality=6 channel_maxclients=-1 channel_maxfamilyclients=-1 channel_order=2 channel_flag_permanent=1 channel_flag_semi_permanent=0 channel_flag_default=0 channel_flag_password=1 channel_codec_latency_factor=1 channel_codec_is_unencrypted=1 channel_delete_delay=0 channel_flag_maxclients_unlimited=1 channel_flag_maxfamilyclients_unlimited=1 channel_flag_maxfamilyclients_inherited=0 channel_needed_talk_power=0 channel_forced_silence=0 channel_name_phonetic channel_icon_id=0`,
				}
				if sessNum == 1 {
					chRows = append(chRows, `cid=99 cpid=0 channel_name=Session1Only channel_topic channel_codec=4 channel_codec_quality=6 channel_maxclients=-1 channel_maxfamilyclients=-1 channel_order=3 channel_flag_permanent=0 channel_flag_semi_permanent=0 channel_flag_default=0 channel_flag_password=0 channel_codec_latency_factor=1 channel_codec_is_unencrypted=1 channel_delete_delay=0 channel_flag_maxclients_unlimited=1 channel_flag_maxfamilyclients_unlimited=1 channel_flag_maxfamilyclients_inherited=0 channel_needed_talk_power=0 channel_forced_silence=0 channel_name_phonetic channel_icon_id=0`)
				}
				m.sendS2CCommandLocked(packet.TypeCommand, []byte(strings.Join(chRows, "|")))
				m.sendS2CCommandLocked(packet.TypeCommand, []byte("channellistfinished"))
				m.sendS2CCommandLocked(packet.TypeCommand, []byte(`notifyservergrouplist sgid=8 name=Guest type=1 iconid=0 savedb=0 sortid=1 namemode=0 n_modifyp=75 n_member_addp=50`))

				enter := fmt.Sprintf(`notifycliententerview cfid=0 ctid=1 reasonid=0 clid=%d client_unique_identifier=%s client_nickname=%s client_input_muted=0 client_output_muted=0 client_outputonly_muted=0 client_input_hardware=1 client_output_hardware=1 client_meta_data client_is_recording=0 client_database_id=100 client_channel_group_id=8 client_servergroups=8 client_away=0 client_away_message client_type=0 client_flag_avatar client_talk_power=50 client_talk_request=0 client_talk_request_msg client_description client_is_talker=0 client_is_priority_speaker=0 client_unread_messages=0 client_nickname_phonetic client_needed_serverquery_view_power=75 client_icon_id=0 client_is_channel_commander=0 client_country client_channel_group_inherited_channel_id=1 client_badges`,
					curClientID, command.Escape(curUID), command.Escape(curNick))
				m.sendS2CCommandLocked(packet.TypeCommand, []byte(enter))

			case "channelsubscribeall":
				m.subscribedAll = true
				m.sendS2CLocked(packet.TypeCommand, packet.FlagNewProtocol, m.s2cCmdPId, []byte(`notifychannelsubscribed cid=2|cid=3`), false)
				m.s2cCmdPId++
				sendAckAndErr(protocol.ErrOk, "ok")

			case "clientmove":
				targetCID := uint64(cmd.First().GetInt("cid"))
				cpw := cmd.First().GetString("cpw")
				m.lastMoveCpw = cpw
				if targetCID == 3 && cpw != crypto.HashPassword("secret") {
					sendAckAndErr(protocol.ErrChannelInvalidPassword, "invalid channel password")
				} else {
					oldCID := curChannelID
					curChannelID = targetCID
					mv := fmt.Sprintf(`notifyclientmoved ctid=%d reasonid=0 clid=%d`, targetCID, curClientID)
					m.sendS2CLocked(packet.TypeCommand, packet.FlagNewProtocol, m.s2cCmdPId, []byte(mv), false)
					m.s2cCmdPId++
					_ = oldCID
					sendAckAndErr(protocol.ErrOk, "ok")
				}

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
				m.sendS2CLocked(packet.TypeCommand, packet.FlagNewProtocol, m.s2cCmdPId, []byte(echo), false)
				m.s2cCmdPId++
				sendAckAndErr(protocol.ErrOk, "ok")

			case "clientpoke":
				msg := cmd.First().GetString("msg")
				m.lastPokeMsg = msg
				// Real TS3 delivers notifyclientpoke over CommandLow!
				poke := fmt.Sprintf(`notifyclientpoke invokerid=%d invokername=%s invokeruid=%s msg=%s`,
					curClientID, command.Escape(curNick), command.Escape(curUID), command.Escape(msg))
				m.sendS2CLocked(packet.TypeCommandLow, packet.FlagNewProtocol, m.s2cCmdLowPId, []byte(poke), false)
				m.s2cCmdLowPId++
				sendAckAndErr(protocol.ErrOk, "ok")

			case "clientupdate":
				row := cmd.First()
				ub := command.NewBuilder("notifyclientupdated").ParamUint("clid", uint64(curClientID))
				if nick, ok := row.Get("client_nickname"); ok {
					curNick = nick
					m.lastNick = nick
					ub.Param("client_nickname", nick)
				}
				if v, ok := row.Get("client_away"); ok {
					ub.Param("client_away", v)
				}
				if v, ok := row.Get("client_away_message"); ok {
					ub.Param("client_away_message", v)
				}
				if v, ok := row.Get("client_input_muted"); ok {
					ub.Param("client_input_muted", v)
				}
				if v, ok := row.Get("client_output_muted"); ok {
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
				m.sendS2CLocked(packet.TypeCommand, packet.FlagNewProtocol, m.s2cCmdPId, ub.Bytes(), false)
				m.s2cCmdPId++
				sendAckAndErr(protocol.ErrOk, "ok")

			case "clientedit":
				desc := cmd.First().GetString("client_description")
				m.lastDesc = desc
				ub := command.NewBuilder("notifyclientupdated").
					ParamUint("clid", uint64(curClientID)).
					Param("client_description", desc)
				m.sendS2CLocked(packet.TypeCommand, packet.FlagNewProtocol, m.s2cCmdPId, ub.Bytes(), false)
				m.s2cCmdPId++
				sendAckAndErr(protocol.ErrOk, "ok")

			case "channelgetdescription":
				cid := uint64(cmd.First().GetInt("cid"))
				low := fmt.Sprintf(`notifychanneledited cid=%d reasonid=10 channel_description=Voice\sEncrypted\sTest\sChannel`, cid)
				m.sendS2CLocked(packet.TypeCommandLow, packet.FlagNewProtocol, m.s2cCmdLowPId, []byte(low), false)
				m.s2cCmdLowPId++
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

func TestClientEndToEndActionsAndEvents(t *testing.T) {
	srv := startMockTS3Server(t)
	defer srv.close()

	c, err := New(Config{
		Address:                srv.addr(),
		Nickname:               "M2Bot",
		MinSecurityLevel:       8,
		AllowCustomLicenseRoot: true,
		ConnectTimeout:   4 * time.Second,
		Logger:           log.New(testLogWriter{t}, "", 0),
		Reconnect:        ReconnectConfig{Enabled: Bool(false)},
	})
	if err != nil {
		t.Fatal(err)
	}

	evCh, unsub := c.Subscribe(128)
	defer unsub()

	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()

	if err := c.Connect(ctx); err != nil {
		t.Fatalf("Connect failed: %v", err)
	}

	// Verify ReadyEvent arrived and Book is fully populated.
	var gotReady bool
	drainUntil := time.After(2 * time.Second)
	for !gotReady {
		select {
		case ev := <-evCh:
			if re, ok := ev.(ReadyEvent); ok {
				gotReady = true
				if re.Reconnected || re.OwnClientID != 11 {
					t.Fatalf("unexpected ReadyEvent: %+v", re)
				}
			}
		case <-drainUntil:
			t.Fatal("timed out waiting for ReadyEvent")
		}
	}

	// Verify server UID from handshake + ordered channel tree + voice encryption detection.
	if c.Server().Uid() != protocol.Uid(crypto.UIDFromOmega(srv.srvOmega)) {
		t.Fatalf("server UID mismatch: got %q", c.Server().Uid())
	}
	tree := c.ChannelTree()
	if len(tree) != 4 || tree[0].Channel.Name != "Lobby" || tree[1].Channel.Name != "饥" || tree[2].Channel.Name != "Locked" {
		t.Fatalf("unexpected ordered channel tree:\n%s", formatNames(tree))
	}
	if c.IsCurrentChannelVoiceEncrypted() {
		t.Fatal("Lobby should NOT be voice encrypted")
	}

	// Join encrypted channel "饥" by name and verify Book + voice encryption flag flip to true!
	chEnc, err := c.JoinChannelByName(ctx, "饥", "")
	if err != nil {
		t.Fatalf("JoinChannelByName(饥) failed: %v", err)
	}
	if chEnc.Id != 2 || !c.IsCurrentChannelVoiceEncrypted() {
		t.Fatalf("expected current channel to be encrypted channel 饥 (id=2), enc=%v", c.IsCurrentChannelVoiceEncrypted())
	}

	// Request channel description over CommandLow and verify OptionalChannelData sync.
	if err := c.RequestChannelDescription(ctx, chEnc.Id); err != nil {
		t.Fatalf("RequestChannelDescription failed: %v", err)
	}
	waitCondition(t, 2*time.Second, func() bool {
		ch, ok := c.Book().Channel(chEnc.Id)
		return ok && ch.OptionalData != nil && ch.OptionalData.Description == "Voice Encrypted Test Channel"
	}, "OptionalChannelData.Description did not sync from CommandLow")

	// Passworded channel: wrong password -> ErrChannelInvalidPassword; right password -> hashed & succeeds.
	err = c.JoinChannel(ctx, 3, "wrong")
	if !errors.Is(err, protocol.ErrChannelInvalidPassword) {
		t.Fatalf("expected ErrChannelInvalidPassword, got %v", err)
	}
	if err := c.JoinChannel(ctx, 3, "secret"); err != nil {
		t.Fatalf("JoinChannel(Locked, secret) failed: %v", err)
	}
	srv.mu.Lock()
	gotCpw := srv.lastMoveCpw
	srv.mu.Unlock()
	if gotCpw != crypto.HashPassword("secret") {
		t.Fatalf("channel password was not hashed properly: got %q", gotCpw)
	}

	// Text chat & Poke (over CommandLow)
	if err := c.SendChannelMessage(ctx, "hello encrypted world"); err != nil {
		t.Fatalf("SendChannelMessage: %v", err)
	}
	if err := c.SendServerMessage(ctx, "server hello"); err != nil {
		t.Fatalf("SendServerMessage: %v", err)
	}
	if err := c.SendPrivateMessage(ctx, c.OwnClientID(), "pm hello"); err != nil {
		t.Fatalf("SendPrivateMessage: %v", err)
	}
	if err := c.PokeClient(ctx, c.OwnClientID(), "wake up!"); err != nil {
		t.Fatalf("PokeClient: %v", err)
	}

	// Own profile & state updates
	if err := c.SetNickname(ctx, "M2BotRenamed"); err != nil {
		t.Fatalf("SetNickname: %v", err)
	}
	if err := c.SetAway(ctx, true, "Coffee"); err != nil {
		t.Fatalf("SetAway(true): %v", err)
	}
	if err := c.SetInputMuted(ctx, true); err != nil {
		t.Fatalf("SetInputMuted: %v", err)
	}
	if err := c.SetOutputMuted(ctx, true); err != nil {
		t.Fatalf("SetOutputMuted: %v", err)
	}
	if err := c.SetDescription(ctx, "Go TS3 SDK"); err != nil {
		t.Fatalf("SetDescription: %v", err)
	}
	if err := c.RequestTalkPower(ctx, true, "Please"); err != nil {
		t.Fatalf("RequestTalkPower: %v", err)
	}

	waitCondition(t, 2*time.Second, func() bool {
		me, ok := c.Book().OwnClient()
		return ok && me.Name == "M2BotRenamed" && me.IsAway() && *me.AwayMessage == "Coffee" &&
			me.InputMuted && me.OutputMuted && me.Description == "Go TS3 SDK" &&
			me.TalkPowerRequest != nil && me.TalkPowerRequest.Message == "Please"
	}, "own client profile updates did not sync into Book")

	// Clear away & talk power request
	if err := c.SetAway(ctx, false, ""); err != nil {
		t.Fatalf("SetAway(false): %v", err)
	}
	if err := c.RequestTalkPower(ctx, false, ""); err != nil {
		t.Fatalf("RequestTalkPower(false): %v", err)
	}
	waitCondition(t, 2*time.Second, func() bool {
		me, ok := c.Book().OwnClient()
		return ok && !me.IsAway() && me.TalkPowerRequest == nil
	}, "clearing away/talk power did not sync into Book")

	// Verify PokeEvent & TextMessageEvent were received on event bus.
	var sawText, sawPoke bool
	deadline := time.After(1 * time.Second)
	for !(sawText && sawPoke) {
		select {
		case ev := <-evCh:
			switch e := ev.(type) {
			case TextMessageEvent:
				if e.Message == "pm hello" && e.TargetMode == protocol.TextMessageTargetModeClient {
					sawText = true
				}
			case PokeEvent:
				if e.Message == "wake up!" {
					sawPoke = true
				}
			}
		case <-deadline:
			t.Fatalf("missing expected events: sawText=%v sawPoke=%v", sawText, sawPoke)
		}
	}

	// Graceful Disconnect must send clientdisconnect and emit Voluntary DisconnectedEvent.
	if err := c.Disconnect("bye"); err != nil {
		t.Fatalf("Disconnect: %v", err)
	}
	if !srv.disconnectSeen.Load() {
		t.Fatal("server did not observe clientdisconnect")
	}
	if c.State() != StateDisconnected {
		t.Fatalf("expected StateDisconnected, got %v", c.State())
	}
}

func TestClientKickDoesNotAutoReconnectByDefault(t *testing.T) {
	srv := startMockTS3Server(t)
	defer srv.close()
	srv.mu.Lock()
	srv.kickOnCommand = "sendtextmessage"
	srv.mu.Unlock()

	c, err := New(Config{
		Address:                srv.addr(),
		Nickname:               "KickMe",
		MinSecurityLevel:       8,
		AllowCustomLicenseRoot: true,
		ConnectTimeout:   4 * time.Second,
		Logger:           log.New(testLogWriter{t}, "", 0),
		Reconnect: ReconnectConfig{
			Enabled:        Bool(true),
			InitialBackoff: 50 * time.Millisecond,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	evCh, unsub := c.Subscribe(64)
	defer unsub()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := c.Connect(ctx); err != nil {
		t.Fatalf("Connect: %v", err)
	}

	// Trigger server kick on our own client.
	_ = c.SendChannelMessage(ctx, "trigger kick")

	var gotDisc bool
	deadline := time.After(2 * time.Second)
	for !gotDisc {
		select {
		case ev := <-evCh:
			if d, ok := ev.(DisconnectedEvent); ok {
				gotDisc = true
				if d.Reason != protocol.ReasonKickServer || d.WillReconnect || d.InvokerName != "Admin" {
					t.Fatalf("unexpected kick DisconnectedEvent: %+v", d)
				}
			}
		case <-deadline:
			t.Fatal("timed out waiting for kick DisconnectedEvent")
		}
	}

	// Wait briefly to confirm no reconnect attempt occurs.
	time.Sleep(200 * time.Millisecond)
	srv.mu.Lock()
	sessions := srv.sessions
	srv.mu.Unlock()
	if sessions != 1 || c.State() != StateDisconnected {
		t.Fatalf("kicked client should not reconnect by default: sessions=%d state=%v", sessions, c.State())
	}
}

func TestClientAutoReconnectRebuildsBookAndKeepsIdentity(t *testing.T) {
	srv := startMockTS3Server(t)
	defer srv.close()

	c, err := New(Config{
		Address:                srv.addr(),
		Nickname:               "ReconnBot",
		MinSecurityLevel:       8,
		AllowCustomLicenseRoot: true,
		ConnectTimeout:   4 * time.Second,
		PingInterval:     50 * time.Millisecond,
		KeepaliveTimeout: 200 * time.Millisecond,
		Logger:           log.New(testLogWriter{t}, "", 0),
		Reconnect: ReconnectConfig{
			Enabled:        Bool(true),
			InitialBackoff: 100 * time.Millisecond,
			MaxBackoff:     200 * time.Millisecond,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	evCh, unsub := c.Subscribe(128)
	defer unsub()

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if err := c.Connect(ctx); err != nil {
		t.Fatalf("Connect: %v", err)
	}

	// Session 1 has channel 99 ("Session1Only").
	if _, ok := c.Book().Channel(99); !ok {
		t.Fatal("expected Session1Only channel 99 in session 1")
	}

	// Simulate silent network drop so KeepaliveTimeout fires -> disconnect -> auto-reconnect!
	srv.dropPackets.Store(true)

	var sawDisc, sawReconnecting, sawReconnectedReady bool
	deadline := time.After(6 * time.Second)
	for !sawReconnectedReady {
		select {
		case ev := <-evCh:
			switch e := ev.(type) {
			case DisconnectedEvent:
				if !e.Voluntary && e.WillReconnect {
					sawDisc = true
					// Restore network right after disconnect detected!
					srv.dropPackets.Store(false)
				}
			case ReconnectingEvent:
				sawReconnecting = true
			case ReadyEvent:
				if e.Reconnected {
					sawReconnectedReady = true
				}
			}
		case <-deadline:
			t.Fatalf("reconnect did not complete: sawDisc=%v sawReconnecting=%v sawReconnectedReady=%v state=%v",
				sawDisc, sawReconnecting, sawReconnectedReady, c.State())
		}
	}

	// Verify Book was cleared and rebuilt cleanly (Session1Only channel 99 MUST be gone!).
	if _, stale := c.Book().Channel(99); stale {
		t.Fatal("stale channel 99 from session 1 survived reconnect!")
	}
	if c.Server().Name != "Mock TS3 #2" {
		t.Fatalf("expected Server.Name='Mock TS3 #2' after reconnect, got %q", c.Server().Name)
	}
	// Verify the exact same Identity UID was reused across sessions.
	srv.mu.Lock()
	uids := append([]string(nil), srv.seenUIDs...)
	srv.mu.Unlock()
	if len(uids) != 2 || uids[0] == "" || uids[0] != uids[1] {
		t.Fatalf("expected identical Identity UID across reconnect, got %v", uids)
	}
}

func TestClientAutoReconnectRestoresPreviousChannel(t *testing.T) {
	srv := startMockTS3Server(t)
	defer srv.close()

	c, err := New(Config{
		Address:                srv.addr(),
		Nickname:               "RestoreChBot",
		MinSecurityLevel:       8,
		AllowCustomLicenseRoot: true,
		ConnectTimeout:   4 * time.Second,
		PingInterval:     50 * time.Millisecond,
		KeepaliveTimeout: 200 * time.Millisecond,
		Logger:           log.New(testLogWriter{t}, "", 0),
		Reconnect: ReconnectConfig{
			Enabled:        Bool(true),
			InitialBackoff: 100 * time.Millisecond,
			MaxBackoff:     200 * time.Millisecond,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	evCh, unsub := c.Subscribe(128)
	defer unsub()

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if err := c.Connect(ctx); err != nil {
		t.Fatalf("Connect: %v", err)
	}

	// Join password-protected channel 3 ("Locked") before disconnecting.
	if err := c.JoinChannel(ctx, 3, "secret"); err != nil {
		t.Fatalf("JoinChannel(3, secret) failed: %v", err)
	}
	if me, ok := c.Book().OwnClient(); !ok || me.Channel != 3 {
		t.Fatalf("expected OwnClient in channel 3 before disconnect, got %+v (ok=%v)", me, ok)
	}

	// Clear recorded move password so we can verify reconnect sends it again.
	srv.mu.Lock()
	srv.lastMoveCpw = ""
	srv.mu.Unlock()

	srv.dropPackets.Store(true)

	var sawReconnectedReady bool
	deadline := time.After(6 * time.Second)
	for !sawReconnectedReady {
		select {
		case ev := <-evCh:
			switch e := ev.(type) {
			case DisconnectedEvent:
				if !e.Voluntary && e.WillReconnect {
					srv.dropPackets.Store(false)
				}
			case ReadyEvent:
				if e.Reconnected {
					sawReconnectedReady = true
				}
			}
		case <-deadline:
			t.Fatalf("reconnect did not complete (state=%v)", c.State())
		}
	}

	me, ok := c.Book().OwnClient()
	if !ok || me.Channel != 3 {
		t.Fatalf("expected auto-reconnect to restore previous channel 3, got channel %d (ok=%v)", me.Channel, ok)
	}
	srv.mu.Lock()
	gotCpw := srv.lastMoveCpw
	srv.mu.Unlock()
	if gotCpw != crypto.HashPassword("secret") {
		t.Fatalf("expected reconnect channel move to reuse hashed password, got %q", gotCpw)
	}
}

func TestClientAutoReconnectFallsBackWhenPreviousChannelDeleted(t *testing.T) {
	srv := startMockTS3Server(t)
	defer srv.close()

	c, err := New(Config{
		Address:                srv.addr(),
		Nickname:               "FallbackChBot",
		MinSecurityLevel:       8,
		AllowCustomLicenseRoot: true,
		ConnectTimeout:   4 * time.Second,
		PingInterval:     50 * time.Millisecond,
		KeepaliveTimeout: 200 * time.Millisecond,
		Logger:           log.New(testLogWriter{t}, "", 0),
		Reconnect: ReconnectConfig{
			Enabled:        Bool(true),
			InitialBackoff: 100 * time.Millisecond,
			MaxBackoff:     200 * time.Millisecond,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	evCh, unsub := c.Subscribe(128)
	defer unsub()

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if err := c.Connect(ctx); err != nil {
		t.Fatalf("Connect: %v", err)
	}

	// Join temporary channel 99 ("Session1Only"), which will no longer exist on session 2.
	if err := c.JoinChannel(ctx, 99, ""); err != nil {
		t.Fatalf("JoinChannel(99) failed: %v", err)
	}

	srv.dropPackets.Store(true)

	var sawReconnectedReady bool
	deadline := time.After(6 * time.Second)
	for !sawReconnectedReady {
		select {
		case ev := <-evCh:
			switch e := ev.(type) {
			case DisconnectedEvent:
				if !e.Voluntary && e.WillReconnect {
					srv.dropPackets.Store(false)
				}
			case ReadyEvent:
				if e.Reconnected {
					sawReconnectedReady = true
				}
			}
		case <-deadline:
			t.Fatalf("reconnect did not complete (state=%v)", c.State())
		}
	}

	me, ok := c.Book().OwnClient()
	if !ok || me.Channel != 1 {
		t.Fatalf("expected fallback to default channel 1 when channel 99 is gone, got channel %d (ok=%v)", me.Channel, ok)
	}
}

func waitCondition(t *testing.T, timeout time.Duration, fn func() bool, msg string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatal(msg)
}

func formatNames(nodes interface{}) string {
	return fmt.Sprintf("%+v", nodes)
}
