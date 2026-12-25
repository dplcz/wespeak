package transport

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
	"log"
	"math/big"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"filippo.io/edwards25519"

	"ts3client/internal/command"
	"ts3client/internal/crypto"
	"ts3client/internal/packet"
	"ts3client/internal/quicklz"
	"ts3client/protocol"
)

type testWriter struct{ t *testing.T }

func (w testWriter) Write(p []byte) (int, error) {
	w.t.Log(strings.TrimRight(string(p), "\n"))
	return len(p), nil
}

// TestFullUDPHandshakeAndLogin simulates a complete TS3 3.1+ UDP server locally and verifies:
// Init0 -> Init1 -> Init2 -> Init3 (RSA puzzle) -> Init4 (clientinitiv)
// -> initivexpand2 (ECDSA proof + 2-block ECQV license) -> Ack(0)
// -> clientek (ECDSA proof) -> Ack(1)
// -> clientinit -> initserver -> compressed + fragmented channellist
// -> Ping/Pong -> notifyconnectioninforequest/setconnectioninfo -> clientdisconnect.
func TestFullUDPHandshakeAndLogin(t *testing.T) {
	srvAddr, err := net.ResolveUDPAddr("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srvConn, err := net.ListenUDP("udp", srvAddr)
	if err != nil {
		t.Fatal(err)
	}
	defer srvConn.Close()

	// Generate server identity (P-256) and synthetic ECQV license root/chain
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
	licBuf.WriteString("Mock TS3 Server\x00")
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
	srvEphPriv := new(edwards25519.Scalar).MultiplyAdd(b1Priv, e1, d0)

	// Server-side helper to encrypt S2C packets
	var sharedIV [64]byte
	var sharedMac [8]byte
	deriveS2CKey := func(pType byte, pID uint16) ([16]byte, [16]byte) {
		tmp := make([]byte, 6+len(sharedIV))
		tmp[0] = byte(crypto.DirS2C)
		tmp[1] = pType & 0x0F
		copy(tmp[6:], sharedIV[:])
		kn := sha256.Sum256(tmp)
		var k, n [16]byte
		copy(k[:], kn[:16])
		copy(n[:], kn[16:32])
		k[0] ^= byte(pID >> 8)
		k[1] ^= byte(pID & 0xFF)
		return k, n
	}
	deriveC2SKey := func(pType byte, pID uint16) ([16]byte, [16]byte) {
		tmp := make([]byte, 6+len(sharedIV))
		tmp[0] = byte(crypto.DirC2S)
		tmp[1] = pType & 0x0F
		copy(tmp[6:], sharedIV[:])
		kn := sha256.Sum256(tmp)
		var k, n [16]byte
		copy(k[:], kn[:16])
		copy(n[:], kn[16:32])
		k[0] ^= byte(pID >> 8)
		k[1] ^= byte(pID & 0xFF)
		return k, n
	}
	sendS2C := func(clientAddr *net.UDPAddr, pType packet.PacketType, flags uint8, pID uint16, payload []byte, useFake bool) {
		meta := [3]byte{byte(pID >> 8), byte(pID), (flags & 0xF0) | byte(pType)}
		var ct []byte
		var mac [8]byte
		if useFake {
			ct, mac, _ = crypto.EAXEncrypt(crypto.FakeKey[:], crypto.FakeNonce[:], meta[:], payload)
		} else {
			k, n := deriveS2CKey(byte(pType), pID)
			ct, mac, _ = crypto.EAXEncrypt(k[:], n[:], meta[:], payload)
		}
		wire := make([]byte, 11+len(ct))
		copy(wire[0:8], mac[:])
		copy(wire[8:11], meta[:])
		copy(wire[11:], ct)
		_, _ = srvConn.WriteToUDP(wire, clientAddr)
	}

	var gotClientInit, gotConnInfo, gotDisconnect bool
	var srvMu sync.Mutex
	srvDone := make(chan struct{})

	go func() {
		defer close(srvDone)
		buf := make([]byte, 2048)
		var random1 [16]byte
		_, _ = rand.Read(random1[:])
		var xBuf, nBuf [64]byte
		big.NewInt(1337).FillBytes(xBuf[:])
		big.NewInt(9876543211).FillBytes(nBuf[:])
		const puzzleLevel uint32 = 12
		wantY := crypto.SolveRSAPuzzle(xBuf[:], nBuf[:], puzzleLevel)

		var clientAlpha, serverBeta []byte
		var clientPubP256, _ = crypto.DecodePublicKeyOmega(srvOmega) // replaced after clientinitiv
		_ = clientPubP256
		var hasShared bool
		s2cCmdPId := uint16(1)
		s2cCmdLowPId := uint16(1)
		s2cAckPId := uint16(1)
		s2cAckLowPId := uint16(1)

		for {
			_ = srvConn.SetReadDeadline(time.Now().Add(5 * time.Second))
			n, addr, err := srvConn.ReadFromUDP(buf)
			if err != nil {
				return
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
			t.Logf("[srv] rx pType=%s pid=%d len=%d hasShared=%v", pType, pID, n, hasShared)

			switch pType {
			case packet.TypeInit:
				if len(payload) < 5 {
					continue
				}
				step := payload[4]
				switch step {
				case 0:
					r0 := payload[9:13]
					resp := make([]byte, 11+21)
					copy(resp[0:8], packet.InitMAC[:])
					binary.BigEndian.PutUint16(resp[8:10], packet.InitPacketID)
					resp[10] = packet.FlagUnencrypted | byte(packet.TypeInit)
					resp[11] = 1
					copy(resp[12:28], random1[:])
					resp[28], resp[29], resp[30], resp[31] = r0[3], r0[2], r0[1], r0[0]
					_, _ = srvConn.WriteToUDP(resp, addr)
				case 2:
					resp := make([]byte, 11+233)
					copy(resp[0:8], packet.InitMAC[:])
					binary.BigEndian.PutUint16(resp[8:10], packet.InitPacketID)
					resp[10] = packet.FlagUnencrypted | byte(packet.TypeInit)
					resp[11] = 3
					copy(resp[12:76], xBuf[:])
					copy(resp[76:140], nBuf[:])
					binary.BigEndian.PutUint32(resp[140:144], puzzleLevel)
					_, _ = srvConn.WriteToUDP(resp, addr)
				case 4:
					gotY := payload[237:301]
					if !bytes.Equal(gotY, wantY[:]) {
						t.Errorf("server: puzzle y mismatch")
						return
					}
					ciCmd := command.Parse(string(payload[301:]))
					if ciCmd.Name != "clientinitiv" {
						t.Errorf("server: expected clientinitiv, got %q", ciCmd.Name)
						return
					}
					clientAlpha, _ = base64.StdEncoding.DecodeString(ciCmd.First().GetString("alpha"))
					clientPubP256, _ = crypto.DecodePublicKeyOmega(ciCmd.First().GetString("omega"))
					serverBeta = make([]byte, 54)
					_, _ = rand.Read(serverBeta)

					expand := command.NewBuilder("initivexpand2").
						Param("l", base64.StdEncoding.EncodeToString(licBytes)).
						Param("beta", base64.StdEncoding.EncodeToString(serverBeta)).
						Param("omega", srvOmega).
						Param("ot", "1").
						Param("proof", base64.StdEncoding.EncodeToString(licProof)).
						Param("tvd", "").
						Param("root", base64.StdEncoding.EncodeToString(rootPub.Bytes())).
						Bytes()
					sendS2C(addr, packet.TypeCommand, packet.FlagNewProtocol, 0, expand, true)
				}

			case packet.TypeCommand:
				var pt []byte
				if !hasShared {
					pt, err = crypto.EAXDecrypt(crypto.FakeKey[:], crypto.FakeNonce[:], meta, payload, mac)
				} else {
					k, nc := deriveC2SKey(byte(pType), pID)
					pt, err = crypto.EAXDecrypt(k[:], nc[:], meta, payload, mac)
				}
				if err != nil {
					t.Errorf("server: decrypt C2S Command pid=%d failed: %v", pID, err)
					return
				}
				if buf[12]&packet.FlagCompressed != 0 {
					pt, err = quicklz.Decompress(pt)
					if err != nil {
						t.Errorf("server: quicklz decompress C2S Command pid=%d failed: %v", pID, err)
						return
					}
				}
				cmd := command.Parse(string(pt))
				t.Logf("[srv] cmd=%q raw=%q", cmd.Name, string(pt[:min(60, len(pt))]))
				switch cmd.Name {
				case "clientek":
					ekBytes, _ := base64.StdEncoding.DecodeString(cmd.First().GetString("ek"))
					proofBytes, _ := base64.StdEncoding.DecodeString(cmd.First().GetString("proof"))
					proofIn := append(append([]byte(nil), ekBytes...), serverBeta...)
					if !crypto.VerifyProof(clientPubP256, proofIn, proofBytes) {
						t.Errorf("server: clientek proof invalid")
						return
					}
					ekPt, err := new(edwards25519.Point).SetBytes(ekBytes)
					if err != nil {
						t.Errorf("server: bad ek point: %v", err)
						return
					}
					sharedPt := new(edwards25519.Point).ScalarMult(srvEphPriv, ekPt)
					sharedIV = sha512.Sum512(sharedPt.Bytes())
					for i := 0; i < 10; i++ {
						sharedIV[i] ^= clientAlpha[i]
					}
					for i := 0; i < 54; i++ {
						sharedIV[10+i] ^= serverBeta[i]
					}
					mh := sha1.Sum(sharedIV[:])
					copy(sharedMac[:], mh[:8])
					hasShared = true

					// Ack clientek using NEW SharedIV!
					sendS2C(addr, packet.TypeAck, 0, s2cAckPId, packet.BuildAckPayload(pID), false)
					s2cAckPId++

				case "clientinit":
					srvMu.Lock()
					gotClientInit = true
					srvMu.Unlock()
					sendS2C(addr, packet.TypeAck, 0, s2cAckPId, packet.BuildAckPayload(pID), false)
					s2cAckPId++

					// Send initserver (PId=1)
					initSrv := command.NewBuilder("initserver").
						Param("virtualserver_name", "Mock TS3 Server").
						Param("virtualserver_welcomemessage", "Welcome to Go Mock!").
						Param("virtualserver_platform", "Linux").
						Param("virtualserver_version", "3.13.7").
						ParamInt("virtualserver_maxclients", 32).
						ParamInt("virtualserver_id", 1).
						Param("acn", cmd.First().GetString("client_nickname")).
						ParamInt("aclid", 7).
						ParamInt("pv", 6).
						Bytes()
					sendS2C(addr, packet.TypeCommand, packet.FlagNewProtocol, s2cCmdPId, initSrv, false)
					s2cCmdPId++

					// Send a QuickLZ-compressed AND 2-fragment channellist (testing decompression + reassembly!)
					var bigCh strings.Builder
					bigCh.WriteString("channellist ")
					for i := 1; i <= 40; i++ {
						if i > 1 {
							bigCh.WriteByte('|')
						}
						bigCh.WriteString("cid=" + string(rune('0'+i%10)) + " cpid=0 channel_name=Channel\\sLobby\\sWith\\sLong\\sUnique\\sName\\s" + string(rune('A'+i%26)) + " channel_topic=Welcome\\sEveryone\\sHere")
					}
					comp := quicklz.Compress([]byte(bigCh.String()))
					mid := len(comp) / 2
					sendS2C(addr, packet.TypeCommand, packet.FlagNewProtocol|packet.FlagCompressed|packet.FlagFragmented, s2cCmdPId, comp[:mid], false)
					s2cCmdPId++
					sendS2C(addr, packet.TypeCommand, packet.FlagNewProtocol|packet.FlagFragmented, s2cCmdPId, comp[mid:], false)
					s2cCmdPId++

					// Send notifyconnectioninforequest
					sendS2C(addr, packet.TypeCommand, packet.FlagNewProtocol, s2cCmdPId, []byte("notifyconnectioninforequest"), false)
					s2cCmdPId++

					// Send Ping
					pingWire := make([]byte, 11)
					copy(pingWire[0:8], sharedMac[:])
					binary.BigEndian.PutUint16(pingWire[8:10], 1)
					pingWire[10] = packet.FlagUnencrypted | byte(packet.TypePing)
					_, _ = srvConn.WriteToUDP(pingWire, addr)

				case "setconnectioninfo":
					srvMu.Lock()
					gotConnInfo = true
					srvMu.Unlock()
					sendS2C(addr, packet.TypeAck, 0, s2cAckPId, packet.BuildAckPayload(pID), false)
					s2cAckPId++

				case "clientdisconnect":
					srvMu.Lock()
					gotDisconnect = true
					srvMu.Unlock()
					sendS2C(addr, packet.TypeAck, 0, s2cAckPId, packet.BuildAckPayload(pID), false)
					return

				case "clientupdate":
					sendS2C(addr, packet.TypeAck, 0, s2cAckPId, packet.BuildAckPayload(pID), false)
					s2cAckPId++
					rc := cmd.First().GetString("return_code")
					if rc != "" {
						errResp := command.NewBuilder("error").
							ParamInt("id", 0).
							Param("msg", "ok").
							Param("return_code", rc).
							Bytes()
						sendS2C(addr, packet.TypeCommand, packet.FlagNewProtocol, s2cCmdPId, errResp, false)
						s2cCmdPId++
					}

				case "clientmove":
					sendS2C(addr, packet.TypeAck, 0, s2cAckPId, packet.BuildAckPayload(pID), false)
					s2cAckPId++
					rc := cmd.First().GetString("return_code")
					if rc != "" {
						// Simulate channel invalid password (0x030d = 781)
						errResp := command.NewBuilder("error").
							ParamInt("id", int64(protocol.ErrChannelInvalidPassword)).
							Param("msg", "invalid channel password").
							Param("return_code", rc).
							Bytes()
						sendS2C(addr, packet.TypeCommand, packet.FlagNewProtocol, s2cCmdPId, errResp, false)
						s2cCmdPId++
					}
				}

			case packet.TypeCommandLow:
				k, nc := deriveC2SKey(byte(pType), pID)
				pt, err := crypto.EAXDecrypt(k[:], nc[:], meta, payload, mac)
				if err != nil {
					t.Errorf("server: decrypt C2S CommandLow pid=%d failed: %v", pID, err)
					return
				}
				cmd := command.Parse(string(pt))
				sendS2C(addr, packet.TypeAckLow, 0, s2cAckLowPId, packet.BuildAckPayload(pID), false)
				s2cAckLowPId++

				if cmd.Name == "channelgetdescription" {
					// Reply on S2C CommandLow with ChannelEditedLow
					lowNotify := command.NewBuilder("notifychanneledited").
						ParamUint("cid", uint64(cmd.First().GetInt("cid"))).
						ParamInt("reasonid", int64(protocol.ReasonChanneledit)).
						Param("channel_description", "Low priority description").
						Bytes()
					sendS2C(addr, packet.TypeCommandLow, packet.FlagNewProtocol, s2cCmdLowPId, lowNotify, false)
					s2cCmdLowPId++

					if rc := cmd.First().GetString("return_code"); rc != "" {
						errResp := command.NewBuilder("error").
							ParamInt("id", 0).
							Param("msg", "ok").
							Param("return_code", rc).
							Bytes()
						sendS2C(addr, packet.TypeCommand, packet.FlagNewProtocol, s2cCmdPId, errResp, false)
						s2cCmdPId++
					}
				}
			}
		}
	}()

	gotInitServer := make(chan bool, 1)
	gotChannelList := make(chan int, 1)
	gotLowEdited := make(chan *protocol.ChannelEditedLow, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	client, err := Dial(ctx, Config{
		Address:                srvConn.LocalAddr().String(),
		Nickname:               "GoVerifyBot",
		MinSecurityLevel:       8,
		AllowCustomLicenseRoot: true,
		ConnectTimeout:         4 * time.Second,
		Logger:           log.New(testWriter{t}, "", 0),
		DebugPackets:     true,
		OnCommand: func(cmd *command.Command) {
			if cmd.Name == "initserver" {
				select {
				case gotInitServer <- true:
				default:
				}
			}
			if cmd.Name == "channellist" {
				select {
				case gotChannelList <- len(cmd.Rows):
				default:
				}
			}
			if cmd.Name == "notifychanneledited" && cmd.IsLow {
				if msgs, ok, err := protocol.DecodeS2C(cmd); err == nil && ok && len(msgs) == 1 {
					if cel, ok := msgs[0].(*protocol.ChannelEditedLow); ok {
						select {
						case gotLowEdited <- cel:
						default:
						}
					}
				}
			}
		},
	})
	if err != nil {
		t.Fatalf("Dial failed: %v", err)
	}

	info := client.ServerInfo()
	if info.ClientID != 7 || info.ServerName != "Mock TS3 Server" || info.AcceptedNickname != "GoVerifyBot" {
		t.Fatalf("unexpected ServerInfo: %+v", info)
	}
	if info.ServerPublicKey == nil || info.ServerOmega != srvOmega || info.ServerUID != crypto.UIDFromOmega(srvOmega) {
		t.Fatalf("missing/mismatched ServerPublicKey/UID: omega=%q uid=%q", info.ServerOmega, info.ServerUID)
	}
	select {
	case <-gotInitServer:
	default:
		t.Fatal("initserver must be delivered to OnCommand before Dial returns")
	}

	select {
	case rows := <-gotChannelList:
		if rows != 40 {
			t.Fatalf("expected 40 channels after QuickLZ+fragment reassembly, got %d", rows)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for compressed+fragmented channellist")
	}

	// Test return_code correlation: success path (ClientUpdate)
	if err := client.SendMessageAndWait(ctx, &protocol.ClientUpdate{
		Name: protocol.Ptr("RenamedBot"),
	}); err != nil {
		t.Fatalf("SendMessageAndWait(ClientUpdate) unexpected error: %v", err)
	}

	// Test return_code correlation: TS3 error path (ChannelInvalidPassword)
	err = client.SendMessageAndWait(ctx, &protocol.ClientMove{
		ClientId:  protocol.ClientId(info.ClientID),
		ChannelId: 99,
	})
	if !errors.Is(err, protocol.ErrChannelInvalidPassword) {
		t.Fatalf("expected ErrChannelInvalidPassword, got %v", err)
	}
	var tsErr *protocol.TS3Error
	if !errors.As(err, &tsErr) || tsErr.ReturnCode == "" {
		t.Fatalf("expected *protocol.TS3Error with ReturnCode, got %T %v", err, err)
	}

	// Test C2S CommandLow + S2C AckLow + S2C CommandLow (notifychanneledited -> ChannelEditedLow)
	if err := client.SendCommandLowAndWait(ctx, (&protocol.ChannelDescriptionRequest{ChannelId: 1}).EncodeString()); err != nil {
		t.Fatalf("SendCommandLowAndWait failed: %v", err)
	}
	select {
	case cel := <-gotLowEdited:
		if cel.ChannelId != 1 || cel.Description == nil || *cel.Description != "Low priority description" {
			t.Fatalf("unexpected ChannelEditedLow: %+v", cel)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for S2C CommandLow notifychanneledited")
	}

	// Give setconnectioninfo a moment to reach server, then disconnect cleanly.
	time.Sleep(100 * time.Millisecond)
	if err := client.Disconnect("test done"); err != nil {
		t.Fatalf("Disconnect: %v", err)
	}
	<-srvDone

	// Calling SendCommandAndWait after Close must fail immediately with ErrConnectionClosed.
	if err := client.SendCommandAndWait(ctx, "whoami"); !errors.Is(err, ErrConnectionClosed) {
		t.Fatalf("expected ErrConnectionClosed after disconnect, got %v", err)
	}

	srvMu.Lock()
	defer srvMu.Unlock()
	if !gotClientInit || !gotConnInfo || !gotDisconnect {
		t.Fatalf("missing server milestones: clientinit=%v setconnectioninfo=%v disconnect=%v",
			gotClientInit, gotConnInfo, gotDisconnect)
	}
}

func TestGenIDWraparoundAndAckTracker(t *testing.T) {
	// Verify outbound nextOutIDLocked increments genID immediately on 65535 -> 0 wrap (ts3protocol.md §1.9.2).
	c := &Client{
		session:  crypto.NewSession(),
		cmdIn:    newCommandStream(65534, true),
		cmdLowIn: newCommandStream(65534, true),
		pending:  make(map[uint32]*pendingPacket),
		waiters:  make(map[string]chan *protocol.CommandError),
		stopCh:   make(chan struct{}),
	}
	var sharedIV [64]byte
	for i := range sharedIV {
		sharedIV[i] = byte(i + 1)
	}
	if err := c.session.SetSharedSecret(sharedIV[:], [8]byte{}); err != nil {
		t.Fatal(err)
	}

	c.outPId[packet.TypeCommand] = 65534
	c.outGenID[packet.TypeCommand] = 0

	wantSeq := []struct {
		pid uint16
		gen uint32
	}{
		{65534, 0},
		{65535, 0},
		{0, 1},
		{1, 1},
	}
	for _, w := range wantSeq {
		pid, gen := c.nextOutIDLocked(packet.TypeCommand)
		if pid != w.pid || gen != w.gen {
			t.Fatalf("nextOutIDLocked: got (pid=%d, gen=%d), want (pid=%d, gen=%d)", pid, gen, w.pid, w.gen)
		}
	}

	// Verify ackGenTracker across 65534 -> 65535 -> 0 -> 1 with real AES-EAX S2C Ack decryption,
	// including out-of-order arrival (pid=0 arrives before pid=65535).
	encryptS2CAck := func(pType packet.PacketType, pID uint16, genID uint32, acked uint16) *packet.S2CPacket {
		meta := [3]byte{byte(pID >> 8), byte(pID), byte(pType)}
		tmp := make([]byte, 6+len(sharedIV))
		tmp[0] = byte(crypto.DirS2C)
		tmp[1] = byte(pType) & 0x0F
		binary.BigEndian.PutUint32(tmp[2:6], genID)
		copy(tmp[6:], sharedIV[:])
		kn := sha256.Sum256(tmp)
		var k, n [16]byte
		copy(k[:], kn[:16])
		copy(n[:], kn[16:32])
		k[0] ^= byte(pID >> 8)
		k[1] ^= byte(pID & 0xFF)
		ct, mac, err := crypto.EAXEncrypt(k[:], n[:], meta[:], packet.BuildAckPayload(acked))
		if err != nil {
			t.Fatal(err)
		}
		return &packet.S2CPacket{MAC: mac, PId: pID, Type: pType, Meta: meta, Payload: ct}
	}

	cases := []struct {
		pid   uint16
		gen   uint32
		acked uint16
	}{
		{65534, 0, 10},
		{0, 1, 12},     // wrapped early out-of-order!
		{65535, 0, 11}, // late previous-generation packet!
		{1, 1, 13},
	}
	for _, tc := range cases {
		pkt := encryptS2CAck(packet.TypeAckLow, tc.pid, tc.gen, tc.acked)
		est := c.ackLowIn.estimate(pkt.PId)
		pt, usedGen, err := c.decryptS2CSharedWithAdjacentGen(pkt, est)
		if err != nil {
			t.Fatalf("decrypt AckLow pid=%d gen=%d (est=%d) failed: %v", tc.pid, tc.gen, est, err)
		}
		if usedGen != tc.gen {
			t.Fatalf("AckLow pid=%d usedGen=%d, want %d", tc.pid, usedGen, tc.gen)
		}
		gotAcked, err := packet.ParseAckPayload(pt)
		if err != nil || gotAcked != tc.acked {
			t.Fatalf("AckLow payload mismatch: got %d err=%v, want %d", gotAcked, err, tc.acked)
		}
		c.ackLowIn.observe(pkt.PId, usedGen)
	}
	if c.ackLowIn.genID != 1 || c.ackLowIn.lastPId != 1 {
		t.Fatalf("unexpected final ackLowIn state: %+v", c.ackLowIn)
	}

	// Verify estimateRecvGenID across wrap boundary on commandStream.
	if g := c.estimateRecvGenID(c.cmdIn, 65535); g != 0 {
		t.Fatalf("expected gen 0 for 65535 when nextPId=65534, got %d", g)
	}
	if g := c.estimateRecvGenID(c.cmdIn, 0); g != 1 {
		t.Fatalf("expected gen 1 for wrapped 0 when nextPId=65534, got %d", g)
	}
	c.cmdIn.nextPId = 2
	c.cmdIn.genID = 1
	if g := c.estimateRecvGenID(c.cmdIn, 65535); g != 0 {
		t.Fatalf("expected gen 0 for late 65535 when nextPId=2 gen=1, got %d", g)
	}
}

func TestWaiterUnblocksOnCloseAndTimeout(t *testing.T) {
	// Ensure SendCommandAndWait properly unblocks on context timeout and failAllWaiters.
	c := &Client{
		waiters: make(map[string]chan *protocol.CommandError),
		stopCh:  make(chan struct{}),
	}

	// Simulate an already-registered waiter unblocked by failAllWaiters
	ch := make(chan *protocol.CommandError, 1)
	c.waitMu.Lock()
	c.waiters["g1"] = ch
	c.waitMu.Unlock()

	c.failAllWaiters()
	if _, ok := <-ch; ok {
		t.Fatal("expected waiter channel to be closed by failAllWaiters")
	}
	if err := c.sendAndWait(context.Background(), packet.TypeCommand, "whoami"); !errors.Is(err, ErrConnectionClosed) {
		t.Fatalf("expected ErrConnectionClosed after failAllWaiters, got %v", err)
	}
}

func TestUnencryptedS2CAckWithSharedMac(t *testing.T) {
	c := &Client{
		cfg:      Config{Logger: log.New(testWriter{t}, "", 0)},
		session:  crypto.NewSession(),
		cmdIn:    newCommandStream(1, true),
		cmdLowIn: newCommandStream(0, false),
		pending:  make(map[uint32]*pendingPacket),
		waiters:  make(map[string]chan *protocol.CommandError),
		stopCh:   make(chan struct{}),
	}
	var sharedIV [64]byte
	sharedMac := [8]byte{0x11, 0x22, 0x33, 0x44, 0x55, 0x66, 0x77, 0x88}
	if err := c.session.SetSharedSecret(sharedIV[:], sharedMac); err != nil {
		t.Fatal(err)
	}

	c.pending[pendingKey(packet.TypeCommand, 3)] = &pendingPacket{pType: packet.TypeCommand, pID: 3}

	// Forged unencrypted Ack with wrong SharedMac must be rejected.
	badPkt := &packet.S2CPacket{
		MAC:     [8]byte{0xDE, 0xAD, 0xBE, 0xEF, 0, 0, 0, 0},
		PId:     2,
		Flags:   packet.FlagUnencrypted,
		Type:    packet.TypeAck,
		Payload: packet.BuildAckPayload(3),
	}
	c.handlePostHandshakePacket(badPkt)
	if _, stillPending := c.pending[pendingKey(packet.TypeCommand, 3)]; !stillPending {
		t.Fatal("unencrypted Ack with wrong SharedMac should NOT clear pending packet")
	}

	// Valid unencrypted Ack with matching SharedMac (real TS3 3.13.7 behavior) must clear pending packet.
	goodPkt := &packet.S2CPacket{
		MAC:     sharedMac,
		PId:     2,
		Flags:   packet.FlagUnencrypted,
		Type:    packet.TypeAck,
		Payload: packet.BuildAckPayload(3),
	}
	c.handlePostHandshakePacket(goodPkt)
	if _, stillPending := c.pending[pendingKey(packet.TypeCommand, 3)]; stillPending {
		t.Fatal("valid unencrypted Ack with SharedMac should clear pending packet")
	}
}

func TestKeepaliveTimeoutTriggersDisconnectOnce(t *testing.T) {
	discCh := make(chan error, 4)
	c := &Client{
		cfg: Config{
			Logger:           log.New(testWriter{t}, "", 0),
			PingInterval:     50 * time.Millisecond,
			KeepaliveTimeout: 150 * time.Millisecond,
			OnDisconnect: func(err error) {
				discCh <- err
			},
		},
		session:            crypto.NewSession(),
		pending:            make(map[uint32]*pendingPacket),
		waiters:            make(map[string]chan *protocol.CommandError),
		pings:              newPingTracker(),
		stopCh:             make(chan struct{}),
		connected:          true,
		lastServerPacketAt: time.Now().Add(-200 * time.Millisecond),
	}
	// Dummy UDP socket so sendPing does not panic.
	laddr, err := net.ResolveUDPAddr("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	rconn, err := net.ListenUDP("udp", laddr)
	if err != nil {
		t.Fatal(err)
	}
	defer rconn.Close()
	udpConn, err := net.DialUDP("udp", nil, rconn.LocalAddr().(*net.UDPAddr))
	if err != nil {
		t.Fatal(err)
	}
	defer udpConn.Close()
	c.conn = udpConn

	c.wg.Add(1)
	go c.backgroundLoop()

	select {
	case err := <-discCh:
		if !errors.Is(err, ErrKeepaliveTimeout) {
			t.Fatalf("expected ErrKeepaliveTimeout, got %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for keepalive disconnect")
	}
	// Calling notifyDisconnect a second time must be a no-op.
	c.notifyDisconnect(errors.New("duplicate"))
	close(c.stopCh)
	c.wg.Wait()
	if len(discCh) != 0 {
		t.Fatalf("expected OnDisconnect to be called only once, got extra %d calls", len(discCh))
	}
}

func TestCustomLicenseRootRejectedByDefault(t *testing.T) {
	srvAddr, err := net.ResolveUDPAddr("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srvConn, err := net.ListenUDP("udp", srvAddr)
	if err != nil {
		t.Fatal(err)
	}
	defer srvConn.Close()

	srvID, err := crypto.GenerateIdentity(0)
	if err != nil {
		t.Fatal(err)
	}
	srvOmega, err := srvID.Omega()
	if err != nil {
		t.Fatal(err)
	}
	var b [64]byte
	_, _ = rand.Read(b[:])
	rootScalar, _ := new(edwards25519.Scalar).SetUniformBytes(b[:])
	customRootPub := new(edwards25519.Point).ScalarBaseMult(rootScalar)
	_, _ = rand.Read(b[:])
	b0Scalar, _ := new(edwards25519.Scalar).SetUniformBytes(b[:])
	b0Pub := new(edwards25519.Point).ScalarBaseMult(b0Scalar)
	_, _ = rand.Read(b[:])
	b1Scalar, _ := new(edwards25519.Scalar).SetUniformBytes(b[:])
	b1Pub := new(edwards25519.Point).ScalarBaseMult(b1Scalar)

	var licBuf bytes.Buffer
	licBuf.WriteByte(0x01)
	licBuf.WriteByte(0x00)
	licBuf.Write(b0Pub.Bytes())
	licBuf.WriteByte(byte(crypto.LicenseBlockTS3Server))
	_ = binary.Write(&licBuf, binary.BigEndian, uint32(100))
	_ = binary.Write(&licBuf, binary.BigEndian, uint32(999999999))
	licBuf.WriteByte(0x07)
	_ = binary.Write(&licBuf, binary.BigEndian, uint32(32))
	licBuf.WriteString("Mock TS3\x00")
	licBuf.WriteByte(0x00)
	licBuf.Write(b1Pub.Bytes())
	licBuf.WriteByte(byte(crypto.LicenseBlockEphemeral))
	_ = binary.Write(&licBuf, binary.BigEndian, uint32(100))
	_ = binary.Write(&licBuf, binary.BigEndian, uint32(999999999))
	licBytes := licBuf.Bytes()
	licProof, err := srvID.SignProof(licBytes)
	if err != nil {
		t.Fatal(err)
	}

	go func() {
		buf := make([]byte, 2048)
		var random1 [16]byte
		_, _ = rand.Read(random1[:])
		var xBuf, nBuf [64]byte
		big.NewInt(1337).FillBytes(xBuf[:])
		big.NewInt(9876543211).FillBytes(nBuf[:])
		for {
			_ = srvConn.SetReadDeadline(time.Now().Add(3 * time.Second))
			n, addr, err := srvConn.ReadFromUDP(buf)
			if err != nil || n < 18 {
				return
			}
			pType := packet.PacketType(buf[12] & 0x0F)
			if pType != packet.TypeInit {
				return
			}
			payload := buf[13:n]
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
				_, _ = srvConn.WriteToUDP(resp, addr)
			case 2:
				resp := make([]byte, 11+233)
				copy(resp[0:8], packet.InitMAC[:])
				binary.BigEndian.PutUint16(resp[8:10], packet.InitPacketID)
				resp[10] = packet.FlagUnencrypted | byte(packet.TypeInit)
				resp[11] = 3
				copy(resp[12:76], xBuf[:])
				copy(resp[76:140], nBuf[:])
				binary.BigEndian.PutUint32(resp[140:144], 4)
				_, _ = srvConn.WriteToUDP(resp, addr)
			case 4:
				beta := make([]byte, 54)
				_, _ = rand.Read(beta)
				expand := command.NewBuilder("initivexpand2").
					Param("l", base64.StdEncoding.EncodeToString(licBytes)).
					Param("beta", base64.StdEncoding.EncodeToString(beta)).
					Param("omega", srvOmega).
					Param("ot", "1").
					Param("proof", base64.StdEncoding.EncodeToString(licProof)).
					Param("root", base64.StdEncoding.EncodeToString(customRootPub.Bytes())).
					Bytes()
				meta := [3]byte{0, 0, packet.FlagNewProtocol | byte(packet.TypeCommand)}
				ct, mac, _ := crypto.EAXEncrypt(crypto.FakeKey[:], crypto.FakeNonce[:], meta[:], expand)
				wire := make([]byte, 11+len(ct))
				copy(wire[0:8], mac[:])
				copy(wire[8:11], meta[:])
				copy(wire[11:], ct)
				_, _ = srvConn.WriteToUDP(wire, addr)
				return
			}
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, err = Dial(ctx, Config{
		Address:          srvConn.LocalAddr().String(),
		Nickname:         "StrictRootTest",
		MinSecurityLevel: 0,
		ConnectTimeout:   2 * time.Second,
		Logger:           log.New(testWriter{t}, "", 0),
	})
	if !errors.Is(err, ErrCustomLicenseRootRejected) {
		t.Fatalf("expected ErrCustomLicenseRootRejected, got %v", err)
	}
}

func TestPostHandshakeRejectsFakeKey(t *testing.T) {
	var gotCmd bool
	c := &Client{
		cfg: Config{
			Logger: log.New(testWriter{t}, "", 0),
			OnCommand: func(cmd *command.Command) {
				gotCmd = true
			},
		},
		session:  crypto.NewSession(),
		cmdIn:    newCommandStream(1, true),
		cmdLowIn: newCommandStream(0, false),
		pending:  make(map[uint32]*pendingPacket),
		waiters:  make(map[string]chan *protocol.CommandError),
		stopCh:   make(chan struct{}),
	}
	var sharedIV [64]byte
	sharedMac := [8]byte{1, 2, 3, 4, 5, 6, 7, 8}
	if err := c.session.SetSharedSecret(sharedIV[:], sharedMac); err != nil {
		t.Fatal(err)
	}

	// Forged Command encrypted with FakeKey must be rejected post-handshake.
	cmdMeta := [3]byte{0, 1, packet.FlagNewProtocol | byte(packet.TypeCommand)}
	cmdCT, cmdMAC, err := crypto.EAXEncrypt(crypto.FakeKey[:], crypto.FakeNonce[:], cmdMeta[:], []byte("notifytextmessage msg=spoof"))
	if err != nil {
		t.Fatal(err)
	}
	c.handlePostHandshakePacket(&packet.S2CPacket{
		MAC:     cmdMAC,
		PId:     1,
		Flags:   packet.FlagNewProtocol,
		Type:    packet.TypeCommand,
		Meta:    cmdMeta,
		Payload: cmdCT,
	})
	if gotCmd {
		t.Fatal("post-handshake Command encrypted with FakeKey must be rejected")
	}

	// Forged Ack encrypted with FakeKey must NOT clear pending packets.
	c.pending[pendingKey(packet.TypeCommand, 5)] = &pendingPacket{pType: packet.TypeCommand, pID: 5}
	ackMeta := [3]byte{0, 1, byte(packet.TypeAck)}
	ackCT, ackMAC, err := crypto.EAXEncrypt(crypto.FakeKey[:], crypto.FakeNonce[:], ackMeta[:], packet.BuildAckPayload(5))
	if err != nil {
		t.Fatal(err)
	}
	c.handlePostHandshakePacket(&packet.S2CPacket{
		MAC:     ackMAC,
		PId:     1,
		Type:    packet.TypeAck,
		Meta:    ackMeta,
		Payload: ackCT,
	})
	if _, stillPending := c.pending[pendingKey(packet.TypeCommand, 5)]; !stillPending {
		t.Fatal("post-handshake Ack encrypted with FakeKey must NOT clear pending packet")
	}
}

func TestPingPongSharedMacValidation(t *testing.T) {
	laddr, err := net.ResolveUDPAddr("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	rconn, err := net.ListenUDP("udp", laddr)
	if err != nil {
		t.Fatal(err)
	}
	defer rconn.Close()
	udpConn, err := net.DialUDP("udp", nil, rconn.LocalAddr().(*net.UDPAddr))
	if err != nil {
		t.Fatal(err)
	}
	defer udpConn.Close()

	oldActivity := time.Now().Add(-5 * time.Second)
	c := &Client{
		cfg:                Config{Logger: log.New(testWriter{t}, "", 0)},
		conn:               udpConn,
		session:            crypto.NewSession(),
		pending:            make(map[uint32]*pendingPacket),
		waiters:            make(map[string]chan *protocol.CommandError),
		pings:              newPingTracker(),
		stopCh:             make(chan struct{}),
		lastServerPacketAt: oldActivity,
	}
	var sharedIV [64]byte
	sharedMac := [8]byte{0x10, 0x20, 0x30, 0x40, 0x50, 0x60, 0x70, 0x80}
	badMac := [8]byte{0xFF, 0xEE, 0xDD, 0xCC, 0xBB, 0xAA, 0x99, 0x88}
	if err := c.session.SetSharedSecret(sharedIV[:], sharedMac); err != nil {
		t.Fatal(err)
	}
	c.pings.recordSend(7, time.Now().Add(-20*time.Millisecond), time.Second)

	// Spoofed Ping & Pong with wrong SharedMac must be ignored.
	c.handlePostHandshakePacket(&packet.S2CPacket{MAC: badMac, PId: 1, Flags: packet.FlagUnencrypted, Type: packet.TypePing})
	c.handlePostHandshakePacket(&packet.S2CPacket{MAC: badMac, PId: 2, Flags: packet.FlagUnencrypted, Type: packet.TypePong, Payload: packet.BuildAckPayload(7)})
	if !c.lastServerPacketAt.Equal(oldActivity) || c.pingFlags != 0 || !c.lastServerPongAt.IsZero() {
		t.Fatalf("spoofed Ping/Pong mutated state: lastAct=%v pingFlags=0x%02x lastPong=%v",
			c.lastServerPacketAt, c.pingFlags, c.lastServerPongAt)
	}

	// Valid Ping & Pong with matching SharedMac must update state.
	c.handlePostHandshakePacket(&packet.S2CPacket{MAC: sharedMac, PId: 3, Flags: packet.FlagUnencrypted, Type: packet.TypePing})
	c.handlePostHandshakePacket(&packet.S2CPacket{MAC: sharedMac, PId: 4, Flags: packet.FlagUnencrypted, Type: packet.TypePong, Payload: packet.BuildAckPayload(7)})
	if !c.lastServerPacketAt.After(oldActivity) || c.pingFlags != packet.FlagUnencrypted || c.lastServerPongAt.IsZero() {
		t.Fatalf("valid Ping/Pong did not update state: lastAct=%v pingFlags=0x%02x lastPong=%v",
			c.lastServerPacketAt, c.pingFlags, c.lastServerPongAt)
	}
}

func TestReorderBufferAndFragBufBounds(t *testing.T) {
	laddr, err := net.ResolveUDPAddr("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	rconn, err := net.ListenUDP("udp", laddr)
	if err != nil {
		t.Fatal(err)
	}
	defer rconn.Close()
	udpConn, err := net.DialUDP("udp", nil, rconn.LocalAddr().(*net.UDPAddr))
	if err != nil {
		t.Fatal(err)
	}
	defer udpConn.Close()

	var gotCmds []string
	c := &Client{
		cfg: Config{
			Logger: log.New(testWriter{t}, "", 0),
			OnCommand: func(cmd *command.Command) {
				gotCmds = append(gotCmds, cmd.Name)
			},
		},
		conn:     udpConn,
		session:  crypto.NewSession(),
		cmdIn:    newCommandStream(1, true),
		cmdLowIn: newCommandStream(0, false),
		pending:  make(map[uint32]*pendingPacket),
		waiters:  make(map[string]chan *protocol.CommandError),
		stopCh:   make(chan struct{}),
	}
	var sharedIV [64]byte
	sharedMac := [8]byte{0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08}
	if err := c.session.SetSharedSecret(sharedIV[:], sharedMac); err != nil {
		t.Fatal(err)
	}

	makeS2CCmd := func(pID uint16, flags uint8, payload []byte) *packet.S2CPacket {
		meta := [3]byte{byte(pID >> 8), byte(pID), (flags & 0xF0) | byte(packet.TypeCommand)}
		tmp := make([]byte, 6+len(sharedIV))
		tmp[0] = byte(crypto.DirS2C)
		tmp[1] = byte(packet.TypeCommand) & 0x0F
		copy(tmp[6:], sharedIV[:])
		kn := sha256.Sum256(tmp)
		var key, nonce [16]byte
		copy(key[:], kn[:16])
		copy(nonce[:], kn[16:32])
		key[0] ^= byte(pID >> 8)
		key[1] ^= byte(pID & 0xFF)
		ct, mac, err := crypto.EAXEncrypt(key[:], nonce[:], meta[:], payload)
		if err != nil {
			t.Fatal(err)
		}
		return &packet.S2CPacket{
			MAC:     mac,
			PId:     pID,
			Flags:   flags,
			Type:    packet.TypeCommand,
			Meta:    meta,
			Payload: ct,
		}
	}

	// 1. Out-of-window packet must NOT be buffered and must NOT be ACKed.
	farPkt := makeS2CCmd(1+maxReorderBufferPackets, packet.FlagNewProtocol, []byte("noop"))
	c.handlePostHandshakePacket(farPkt)
	if len(c.cmdIn.buffer) != 0 {
		t.Fatalf("expected out-of-window packet to be dropped, got buffer len=%d", len(c.cmdIn.buffer))
	}
	_ = rconn.SetReadDeadline(time.Now().Add(80 * time.Millisecond))
	var ackBuf [64]byte
	if n, _, err := rconn.ReadFromUDP(ackBuf[:]); err == nil && n > 0 {
		t.Fatalf("expected no ACK for dropped out-of-window packet, got %d bytes", n)
	}

	// 2. Oversized fragmented command must be dropped cleanly, including trailing chunks until closing FlagFragmented,
	//    without corrupting the next normal command.
	c.cmdIn.inFrag = true
	c.cmdIn.fragBuf = make([]byte, maxFragmentedCommandSize-4)
	c.handlePostHandshakePacket(makeS2CCmd(1, packet.FlagNewProtocol, []byte("12345"))) // overflows -> sets fragOverflow
	c.handlePostHandshakePacket(makeS2CCmd(2, packet.FlagNewProtocol, []byte("trailing")))
	c.handlePostHandshakePacket(makeS2CCmd(3, packet.FlagNewProtocol|packet.FlagFragmented, []byte("end")))
	c.handlePostHandshakePacket(makeS2CCmd(4, packet.FlagNewProtocol, []byte("aftercmd")))
	if len(gotCmds) != 1 || gotCmds[0] != "aftercmd" {
		t.Fatalf("expected only [aftercmd] after oversized fragment drop, got %v", gotCmds)
	}
	if c.cmdIn.inFrag || c.cmdIn.fragOverflow || len(c.cmdIn.fragBuf) != 0 {
		t.Fatalf("fragment state not reset cleanly: inFrag=%v overflow=%v len=%d",
			c.cmdIn.inFrag, c.cmdIn.fragOverflow, len(c.cmdIn.fragBuf))
	}
}
