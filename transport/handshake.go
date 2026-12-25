package transport

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"time"

	"ts3client/internal/command"
	"ts3client/internal/crypto"
	"ts3client/internal/packet"
)

func (c *Client) performHandshakeAndLogin(ctx context.Context) error {
	versionTS := packet.VersionTimestamp(c.cfg.Version.BuildTimestamp)
	initHdr := initPacketHeader()

	omega, err := c.identity.Omega()
	if err != nil {
		return err
	}

	var alpha []byte
	var initIvExpandPkt *packet.S2CPacket
	var initIvExpandCmd *command.Command

	const maxInitResets = 5
	for attempt := 1; attempt <= maxInitResets; attempt++ {
		// --- Step 0 -> Step 1 ---
		var random0 [4]byte
		r0, err := randBytes(4)
		if err != nil {
			return err
		}
		copy(random0[:], r0)

		init0Wire := initHdr.Encode(packet.BuildInit0(versionTS, uint32(time.Now().Unix()), random0))
		c.cfg.Logger.Printf("[handshake] -> Init0 (attempt %d, versionTS=0x%08x)", attempt, versionTS)

		init1, err := c.sendAndWaitInit1(ctx, init0Wire)
		if err != nil {
			return fmt.Errorf("handshake Init0->Init1: %w", err)
		}
		c.cfg.Logger.Printf("[handshake] <- Init1 received")

		// --- Step 2 -> Step 3 ---
		init2Wire := initHdr.Encode(packet.BuildInit2(versionTS, init1.Random1, init1.Random0R))
		c.cfg.Logger.Printf("[handshake] -> Init2")

		init3, err := c.sendAndWaitInit3(ctx, init2Wire)
		if errors.Is(err, packet.ErrInitReset) {
			c.cfg.Logger.Printf("[handshake] <- Init127 (server requested restart), retrying...")
			continue
		}
		if err != nil {
			return fmt.Errorf("handshake Init2->Init3: %w", err)
		}
		c.cfg.Logger.Printf("[handshake] <- Init3 received (RSA puzzle level=%d)", init3.Level)

		// --- Solve RSA Puzzle ---
		tPuzzle := time.Now()
		y, err := crypto.SolveRSAPuzzleContext(ctx, init3.X[:], init3.N[:], init3.Level)
		if err != nil {
			return fmt.Errorf("handshake Init3 RSA puzzle: %w", err)
		}
		c.cfg.Logger.Printf("[handshake] RSA puzzle solved in %s", time.Since(tPuzzle).Round(time.Millisecond))

		// --- Step 4 (Init4 + embedded clientinitiv) -> initivexpand / initivexpand2 ---
		alpha, err = randBytes(10)
		if err != nil {
			return err
		}
		clientInitIV := command.NewBuilder("clientinitiv").
			Param("alpha", b64(alpha)).
			Param("omega", omega).
			Param("ot", "1").
			Param("ip", c.remoteIP).
			Bytes()

		init4Wire := initHdr.Encode(packet.BuildInit4(versionTS, init3, y, clientInitIV))
		c.cfg.Logger.Printf("[handshake] -> Init4 + clientinitiv (%d B)", len(init4Wire))

		pkt, cmd, err := c.sendAndWaitInitIvExpand(ctx, init4Wire)
		if errors.Is(err, packet.ErrInitReset) {
			c.cfg.Logger.Printf("[handshake] <- Init127 after Init4, retrying...")
			continue
		}
		if err != nil {
			return fmt.Errorf("handshake Init4->initivexpand: %w", err)
		}
		initIvExpandPkt = pkt
		initIvExpandCmd = cmd
		break
	}

	if initIvExpandCmd == nil {
		return errors.New("handshake failed: too many Init127 resets")
	}

	// Consume C2S Command PId=0 (used by clientinitiv embedded in Init4).
	c.mu.Lock()
	c.outPId[packet.TypeCommand] = 1
	c.mu.Unlock()

	// Acknowledge initivexpand / initivexpand2 (S2C Command PId=0) using FakeKey.
	if err := c.sendAck(packet.TypeAck, initIvExpandPkt.PId, true); err != nil {
		return fmt.Errorf("handshake ack initivexpand: %w", err)
	}

	switch initIvExpandCmd.Name {
	case "initivexpand2":
		if err := c.handleInitIvExpand2(ctx, alpha, initIvExpandCmd); err != nil {
			return err
		}
	case "initivexpand":
		if err := c.handleInitIvExpand1(alpha, initIvExpandCmd); err != nil {
			return err
		}
	default:
		return fmt.Errorf("handshake: unexpected server command %q (want initivexpand or initivexpand2)", initIvExpandCmd.Name)
	}

	// Switch packet routing from handshake channel to steady-state handler,
	// drain any buffered packets, and start ARQ/Ping background loop.
	c.inHandshake.Store(false)
	c.wg.Add(1)
	go c.backgroundLoop()

	for {
		select {
		case p := <-c.handshakeCh:
			c.handlePostHandshakePacket(p)
		default:
			goto drained
		}
	}
drained:

	// Send clientinit (now encrypted with SharedIV!)
	if err := c.sendClientInit(); err != nil {
		return fmt.Errorf("send clientinit: %w", err)
	}
	c.cfg.Logger.Printf("[login] -> clientinit sent (nick=%q, version=%q)", c.cfg.Nickname, c.cfg.Version.Version)

	// Wait for initserver or server login error.
	select {
	case err := <-c.loginDoneCh:
		if err != nil {
			return err
		}
		info := c.ServerInfo()
		c.cfg.Logger.Printf("[login] <- initserver OK! ClientID=%d | Nick=%q | Server=%q (%s %s)",
			info.ClientID, info.AcceptedNickname, info.ServerName, info.Platform, info.Version)
		return nil
	case <-ctx.Done():
		return fmt.Errorf("timeout waiting for initserver: %w", ctx.Err())
	}
}

func (c *Client) sendAndWaitInit1(ctx context.Context, wire []byte) (*packet.Init1Data, error) {
	resend := time.NewTicker(500 * time.Millisecond)
	defer resend.Stop()

	if err := c.writeInitRaw(wire); err != nil {
		return nil, err
	}
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-resend.C:
			if err := c.writeInitRaw(wire); err != nil {
				return nil, err
			}
		case pkt := <-c.handshakeCh:
			if pkt.Type != packet.TypeInit {
				continue
			}
			d, err := packet.ParseInit1(pkt.Payload)
			if err == nil {
				return d, nil
			}
		}
	}
}

func (c *Client) sendAndWaitInit3(ctx context.Context, wire []byte) (*packet.Init3Data, error) {
	resend := time.NewTicker(500 * time.Millisecond)
	defer resend.Stop()

	if err := c.writeInitRaw(wire); err != nil {
		return nil, err
	}
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-resend.C:
			if err := c.writeInitRaw(wire); err != nil {
				return nil, err
			}
		case pkt := <-c.handshakeCh:
			if pkt.Type != packet.TypeInit {
				continue
			}
			d, err := packet.ParseInit3(pkt.Payload)
			if errors.Is(err, packet.ErrInitReset) {
				return nil, err
			}
			if err == nil {
				return d, nil
			}
		}
	}
}

func (c *Client) sendAndWaitInitIvExpand(ctx context.Context, wire []byte) (*packet.S2CPacket, *command.Command, error) {
	resend := time.NewTicker(700 * time.Millisecond)
	defer resend.Stop()

	if err := c.writeInitRaw(wire); err != nil {
		return nil, nil, err
	}
	for {
		select {
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		case <-resend.C:
			if err := c.writeInitRaw(wire); err != nil {
				return nil, nil, err
			}
		case pkt := <-c.handshakeCh:
			if pkt.Type == packet.TypeInit && len(pkt.Payload) > 0 && pkt.Payload[0] == 127 {
				return nil, nil, packet.ErrInitReset
			}
			if pkt.Type != packet.TypeCommand {
				continue
			}
			pt, err := c.session.DecryptS2C(byte(pkt.Type), pkt.PId, 0, pkt.Meta[:], pkt.Payload, pkt.MAC, true)
			if err != nil {
				c.cfg.Logger.Printf("[handshake] failed to decrypt S2C Command pid=%d with FakeKey: %v", pkt.PId, err)
				continue
			}
			cmd := command.Parse(string(pt))
			c.cfg.Logger.Printf("[handshake] <- %s (pid=%d)", cmd.Name, pkt.PId)
			if cmd.Name == "initivexpand2" || cmd.Name == "initivexpand" {
				return pkt, cmd, nil
			}
			if cmd.Name == "error" {
				row := cmd.First()
				return nil, nil, fmt.Errorf("server error during handshake: id=%d msg=%q extra=%q",
					row.GetInt("id"), row.GetString("msg"), row.GetString("extra_msg"))
			}
		}
	}
}

func (c *Client) handleInitIvExpand1(alpha []byte, cmd *command.Command) error {
	row := cmd.First()
	if gotAlpha := row.GetString("alpha"); gotAlpha != b64(alpha) {
		return fmt.Errorf("initivexpand: alpha mismatch (got %q)", gotAlpha)
	}
	beta, err := decodeB64(row.GetString("beta"))
	if err != nil {
		return fmt.Errorf("initivexpand: decode beta: %w", err)
	}
	omegaStr := row.GetString("omega")
	serverPub, err := crypto.DecodePublicKeyOmega(omegaStr)
	if err != nil {
		return fmt.Errorf("initivexpand: decode server omega: %w", err)
	}
	c.mu.Lock()
	c.serverInfo.ServerPublicKey = serverPub
	c.serverInfo.ServerOmega = omegaStr
	c.serverInfo.ServerUID = crypto.UIDFromOmega(omegaStr)
	c.mu.Unlock()
	sharedIV, sharedMac, err := crypto.DeriveSessionV1(c.identity.PrivateKey, serverPub, alpha, beta)
	if err != nil {
		return err
	}
	if err := c.session.SetSharedSecret(sharedIV[:], sharedMac); err != nil {
		return err
	}
	c.cfg.Logger.Printf("[handshake] legacy v1 ECDH session key established (SharedIV=20B)")
	return nil
}

func (c *Client) handleInitIvExpand2(ctx context.Context, alpha []byte, cmd *command.Command) error {
	row := cmd.First()
	lBytes, err := decodeB64(row.GetString("l"))
	if err != nil {
		return fmt.Errorf("initivexpand2: decode license l: %w", err)
	}
	betaBytes, err := decodeB64(row.GetString("beta"))
	if err != nil {
		return fmt.Errorf("initivexpand2: decode beta: %w", err)
	}
	proofBytes, err := decodeB64(row.GetString("proof"))
	if err != nil {
		return fmt.Errorf("initivexpand2: decode proof: %w", err)
	}
	omegaStr := row.GetString("omega")
	serverPub, err := crypto.DecodePublicKeyOmega(omegaStr)
	if err != nil {
		return fmt.Errorf("initivexpand2: decode server omega: %w", err)
	}
	c.mu.Lock()
	c.serverInfo.ServerPublicKey = serverPub
	c.serverInfo.ServerOmega = omegaStr
	c.serverInfo.ServerUID = crypto.UIDFromOmega(omegaStr)
	c.mu.Unlock()

	if !crypto.VerifyProof(serverPub, lBytes, proofBytes) {
		return errors.New("initivexpand2: server license proof verification failed")
	}
	c.cfg.Logger.Printf("[handshake] server license proof verified OK")

	chain, err := crypto.ParseLicenseChain(lBytes)
	if err != nil {
		return fmt.Errorf("initivexpand2: %w", err)
	}
	for i, b := range chain.Blocks {
		c.cfg.Logger.Printf("[handshake] license[%d] type=0x%02x issuer=%q maxClients=%d valid=%s..%s",
			i, b.BlockType, b.Issuer, b.MaxClients, b.NotBefore.Format("2006-01-02"), b.NotAfter.Format("2006-01-02"))
	}

	if err := chain.ValidateValidity(time.Now().UTC()); err != nil {
		return fmt.Errorf("initivexpand2: %w", err)
	}

	var customRoot []byte
	if rootStr := row.GetString("root"); rootStr != "" {
		r, rerr := base64.StdEncoding.DecodeString(rootStr)
		if rerr != nil || len(r) != 32 {
			return errors.New("initivexpand2: malformed server license root parameter")
		}
		if !bytes.Equal(r, crypto.TS3RootLicenseKey[:]) {
			if !c.cfg.AllowCustomLicenseRoot {
				return fmt.Errorf("initivexpand2: %w", ErrCustomLicenseRootRejected)
			}
			c.cfg.Logger.Printf("[handshake] WARNING: trusting non-official custom license root (AllowCustomLicenseRoot=true)")
			customRoot = r
		}
	}

	serverEphPub, err := crypto.DeriveServerEphemeralKey(chain, customRoot)
	if err != nil {
		return fmt.Errorf("initivexpand2: derive server key: %w", err)
	}

	res, err := crypto.DeriveSessionV2(alpha, betaBytes, serverEphPub, c.cfg.SharedSecretMode)
	if err != nil {
		return fmt.Errorf("initivexpand2: derive session v2: %w", err)
	}

	// Build clientek ek=base64(client_public_key) proof=base64(ECDSA_Sign(client_public_key || beta))
	proofInput := make([]byte, 0, len(res.ClientPublicKey)+len(betaBytes))
	proofInput = append(proofInput, res.ClientPublicKey[:]...)
	proofInput = append(proofInput, betaBytes...)
	clientProof, err := c.identity.SignProof(proofInput)
	if err != nil {
		return fmt.Errorf("initivexpand2: sign clientek proof: %w", err)
	}

	clientEKCmd := command.NewBuilder("clientek").
		Param("ek", b64(res.ClientPublicKey[:])).
		Param("proof", b64(clientProof)).
		Bytes()

	// Send clientek (PId=1) encrypted with FakeKey BEFORE installing SharedIV for outgoing commands.
	if err := c.sendCommandRaw(packet.TypeCommand, clientEKCmd, true); err != nil {
		return fmt.Errorf("initivexpand2: send clientek: %w", err)
	}
	c.cfg.Logger.Printf("[handshake] -> clientek sent (pid=1)")

	// Install SharedIV now so we can decrypt server's Ack(1) (whether encrypted with SharedIV or FakeKey).
	if err := c.session.SetSharedSecret(res.SharedIV[:], res.SharedMac); err != nil {
		return err
	}

	// Wait for server Ack(1) confirming clientek.
	if err := c.waitForClientEKAck(ctx, 1); err != nil {
		return fmt.Errorf("initivexpand2: wait clientek ack: %w", err)
	}
	c.cfg.Logger.Printf("[handshake] <- Ack(clientek) received! SharedIV (64B) active")
	return nil
}

func (c *Client) waitForClientEKAck(ctx context.Context, expectedPId uint16) error {
	resend := time.NewTicker(500 * time.Millisecond)
	defer resend.Stop()

	key := pendingKey(packet.TypeCommand, expectedPId)
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-resend.C:
			c.mu.Lock()
			pp := c.pending[key]
			c.mu.Unlock()
			if pp != nil {
				_ = c.writeRaw(pp.wire, false)
			}
		case pkt := <-c.handshakeCh:
			if pkt.Type == packet.TypeAck {
				var pt []byte
				var err error
				usedKey := "SharedIV"
				if pkt.Flags&packet.FlagUnencrypted != 0 {
					if c.session.IsInitialized() && pkt.MAC != c.session.SharedMac() {
						c.cfg.Logger.Printf("[handshake] unencrypted Ack pid=%d SharedMac mismatch", pkt.PId)
						continue
					}
					pt = pkt.Payload
					usedKey = "Unencrypted(SharedMac)"
				} else {
					// Try SharedIV first, then FakeKey (handles servers that ACK clientek either before or after key switch).
					pt, err = c.session.DecryptS2C(byte(pkt.Type), pkt.PId, 0, pkt.Meta[:], pkt.Payload, pkt.MAC, false)
					if err != nil {
						pt, err = c.session.DecryptS2C(byte(pkt.Type), pkt.PId, 0, pkt.Meta[:], pkt.Payload, pkt.MAC, true)
						usedKey = "FakeKey"
					}
					if err != nil {
						c.cfg.Logger.Printf("[handshake] Ack pid=%d failed decryption with both SharedIV and FakeKey: %v", pkt.PId, err)
						continue
					}
				}
				acked, err := packet.ParseAckPayload(pt)
				if err == nil && acked == expectedPId {
					c.mu.Lock()
					delete(c.pending, key)
					c.mu.Unlock()
					if c.cfg.DebugPackets {
						c.cfg.Logger.Printf("[handshake] clientek Ack decrypted using %s", usedKey)
					}
					return nil
				}
			} else if pkt.Type == packet.TypeCommand && pkt.PId == 0 {
				// Server resent initivexpand2 because our Ack(0) was lost; re-ACK it!
				_ = c.sendAck(packet.TypeAck, 0, true)
			} else if pkt.Type == packet.TypeCommand {
				// Possibly an error or early post-handshake command; check FakeKey/SharedIV.
				pt, err := c.decryptS2CAdaptive(pkt, 0)
				if err == nil {
					cmd := command.Parse(string(pt))
					if cmd.Name == "error" {
						row := cmd.First()
						return fmt.Errorf("server rejected clientek: error id=%d msg=%q extra=%q",
							row.GetInt("id"), row.GetString("msg"), row.GetString("extra_msg"))
					}
				}
			}
		}
	}
}

func (c *Client) sendClientInit() error {
	inHW := true
	if c.cfg.InitialInputHardware != nil {
		inHW = *c.cfg.InitialInputHardware
	}
	outHW := true
	if c.cfg.InitialOutputHardware != nil {
		outHW = *c.cfg.InitialOutputHardware
	}
	b := command.NewBuilder("clientinit").
		Param("client_nickname", c.cfg.Nickname).
		Param("client_version", c.cfg.Version.Version).
		Param("client_platform", c.cfg.Version.Platform).
		ParamBool("client_input_hardware", inHW).
		ParamBool("client_output_hardware", outHW).
		Param("client_default_channel", c.cfg.DefaultChannel).
		Param("client_default_channel_password", crypto.HashPassword(c.cfg.ChannelPassword)).
		Param("client_server_password", crypto.HashPassword(c.cfg.ServerPassword)).
		Param("client_meta_data", "").
		Param("client_version_sign", c.cfg.Version.Sign).
		ParamUint("client_key_offset", c.identity.KeyOffset).
		Param("client_nickname_phonetic", "").
		Param("client_default_token", c.cfg.DefaultToken).
		Param("hwid", c.cfg.HWID)

	return c.SendCommand(b.String())
}
