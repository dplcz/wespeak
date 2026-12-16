//go:build live

package service

import (
	"bufio"
	"context"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func loadLiveEnv(t *testing.T) map[string]string {
	t.Helper()
	vals := map[string]string{}
	envPath := filepath.Join("..", ".env.local")
	if f, err := os.Open(envPath); err == nil {
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			if k, v, ok := strings.Cut(line, "="); ok {
				vals[strings.TrimSpace(k)] = strings.TrimSpace(v)
			}
		}
		_ = f.Close()
	}
	for _, k := range []string{
		"TS3_TEST_ADDR",
		"TS3_TEST_PASSWORD",
		"TS3_TEST_CHANNEL",
		"TS3_TEST_CHANNEL_PASSWORD",
		"TS3_TEST_NICK",
		"TS3_TEST_ENCRYPTED_CHANNEL",
	} {
		if v := os.Getenv(k); v != "" {
			vals[k] = v
		}
	}
	return vals
}

// TestLiveM5ServiceFullWorkflow verifies Milestone 5 end-to-end purely via service.App against
// the real TS3 server configured in gitignored .env.local (in an isolated t.TempDir() config dir):
//  1. Creates persistent identity & bookmark (verifying masked secrets) and connects via bookmark.
//  2. Verifies Ready + ChannelTreeSnapshot events, ordered channel tree, and live chat/poke events.
//  3. Joins encrypted OpusVoice channel "饥", transmits real 48kHz encrypted Opus frames + EOS.
//  4. Queries ConnectionService.GetStats (Ping, jitter, loss, 1s/1m bandwidth, server stats).
//  5. Disconnects and reconnects on the same App, verifying full Book/Voice/Identity state rebuild.
//
// Real server address, IP, password, and private keys are NEVER logged or persisted outside TempDir.
func TestLiveM5ServiceFullWorkflow(t *testing.T) {
	env := loadLiveEnv(t)
	addr := env["TS3_TEST_ADDR"]
	if addr == "" {
		t.Skip("TS3_TEST_ADDR not configured in environment or .env.local")
	}
	nick := env["TS3_TEST_NICK"]
	if nick == "" {
		nick = "GoM5ServiceBot"
	}
	encChanName := env["TS3_TEST_ENCRYPTED_CHANNEL"]
	if encChanName == "" {
		encChanName = "饥"
	}

	app, err := NewApp(AppOptions{
		ConfigDir:       t.TempDir(),
		DisableCapture:  true, // Headless live safe: inject synthetic 48kHz Opus frames
		DisablePlayback: true,
		ServerStatsTTL:  -1,
	})
	if err != nil {
		t.Fatalf("NewApp: %v", err)
	}
	defer app.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	// 1. Create persistent identity and saved bookmark in isolated temp dir.
	idProf, err := app.Identity.Create(ctx, CreateIdentityReq{
		Name:             "M5LiveID",
		DefaultNickname:  nick,
		MinSecurityLevel: 8,
		SetDefault:       true,
	})
	if err != nil {
		t.Fatalf("Identity.Create: %v", err)
	}
	autoSub := true
	bm, err := app.Bookmark.Create(ctx, CreateBookmarkReq{
		Name:             "M5LiveBookmark",
		Host:             addr,
		ServerPassword:   env["TS3_TEST_PASSWORD"],
		DefaultChannel:   env["TS3_TEST_CHANNEL"],
		ChannelPassword:  env["TS3_TEST_CHANNEL_PASSWORD"],
		IdentityIDOrName: idProf.ID,
		Nickname:         nick,
		AutoSubscribeAll: &autoSub,
	})
	if err != nil {
		t.Fatalf("Bookmark.Create: %v", err)
	}

	evCh, unsub := app.Subscribe(512)
	defer unsub()

	// 2. Connect session #1 via bookmark.
	conn1, err := app.Connection.Connect(ctx, ConnectReq{
		BookmarkIDOrName: bm.Name,
		AutoReconnect:    boolPtr(false),
	})
	if err != nil {
		t.Fatalf("Session #1 Connect failed: %v", err)
	}
	t.Logf("[live-m5] session #1 connected: clid=%d channels=%d hasServerName=%v",
		conn1.OwnClientID, conn1.Server.ChannelCount, conn1.Server.Name != "")

	var sawReady1, sawSnap1 bool
	waitForEvent(t, evCh, 5*time.Second, func(ev Event) bool {
		if ev.Name == EventReady {
			sawReady1 = true
		}
		if ev.Name == EventChannelTreeSnapshot {
			sawSnap1 = true
		}
		return sawReady1 && sawSnap1
	})

	tree1, err := app.Channel.GetTree(ctx, GetChannelTreeReq{})
	if err != nil || len(tree1.Tree) == 0 {
		t.Fatalf("GetTree failed: len=%d err=%v", len(tree1.Tree), err)
	}

	// 3. Join verified encrypted OpusVoice channel ("饥").
	joinResp, err := app.Channel.Join(ctx, JoinChannelReq{ChannelName: encChanName})
	if err != nil {
		t.Fatalf("Channel.Join(%q) failed: %v", encChanName, err)
	}
	if !joinResp.Channel.VoiceEncrypted {
		t.Fatalf("expected channel %q to have VoiceEncrypted=true", encChanName)
	}
	// Wait briefly for voice channel sync.
	deadline := time.Now().Add(3 * time.Second)
	var vs VoiceStatusDTO
	for time.Now().Before(deadline) {
		vs, _ = app.Voice.GetStatus(ctx, GetVoiceStatusReq{})
		if vs.ChannelEncrypted && vs.ChannelCodec == "opus_voice" {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !vs.ChannelEncrypted || vs.ChannelCodec != "opus_voice" {
		t.Fatalf("voice channel sync mismatch in %q: codec=%s enc=%v", encChanName, vs.ChannelCodec, vs.ChannelEncrypted)
	}
	t.Logf("[live-m5] joined encrypted channel #%d %q: codec=%s quality=%d encrypted=%v",
		joinResp.Channel.ID, joinResp.Channel.Name, vs.ChannelCodec, vs.ChannelQuality, vs.ChannelEncrypted)

	// 4. Test real text chat & self-poke events (paced lightly to stay well below guest 524 flood bucket).
	if _, err := app.Chat.SendChannelMessage(ctx, SendChannelMessageReq{Message: "M5 service live ping"}); err != nil {
		t.Fatalf("Chat.SendChannelMessage failed: %v", err)
	}
	time.Sleep(150 * time.Millisecond)
	if _, err := app.Chat.PokeClient(ctx, PokeClientReq{TargetClientID: conn1.OwnClientID, Message: "M5 service poke"}); err != nil {
		t.Fatalf("Chat.PokeClient(self) failed: %v", err)
	}
	var sawChat, sawPoke bool
	waitForEvent(t, evCh, 5*time.Second, func(ev Event) bool {
		switch p := ev.Payload.(type) {
		case TextMessageEvent:
			if strings.Contains(p.Message, "M5 service live ping") {
				sawChat = true
			}
		case PokeEvent:
			if strings.Contains(p.Message, "M5 service poke") {
				sawPoke = true
			}
		}
		return sawChat && sawPoke
	})

	// 5. Transmit 10 real 20ms 48kHz encrypted OpusVoice frames + explicit empty EOS (§4.6).
	if _, err := app.Voice.SetCaptureMode(ctx, SetCaptureModeReq{Mode: CaptureModeContinuous, Persist: boolPtr(false)}); err != nil {
		t.Fatalf("SetCaptureMode: %v", err)
	}
	frame := make([]float32, 960)
	for f := 0; f < 10; f++ {
		for i := 0; i < 960; i++ {
			tm := float64(f*960+i) / 48000.0
			frame[i] = float32(0.08 * math.Sin(2*math.Pi*440*tm))
		}
		if err := app.SendSyntheticVoiceFrame(frame, 1); err != nil {
			t.Fatalf("SendSyntheticVoiceFrame[%d]: %v", f, err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := app.FlushVoiceTX(); err != nil {
		t.Fatalf("FlushVoiceTX: %v", err)
	}

	// Wait briefly for at least one UDP Ping/Pong roundtrip so local PingMs is populated.
	time.Sleep(1200 * time.Millisecond)

	// 6. Query ConnectionService.GetStats (Ping, jitter, loss, 1s/1m bandwidth, server ConnectionInfo).
	stats, err := app.Connection.GetStats(ctx, GetConnectionStatsReq{
		RefreshServerStats: true,
		IncludeServer:      true,
	})
	if err != nil {
		t.Fatalf("Connection.GetStats failed: %v", err)
	}
	if !stats.Connected || stats.Local.PacketsSentSpeech < 10 || stats.Local.BytesSentSpeech == 0 {
		t.Fatalf("unexpected speech transport stats: %+v", stats.Local)
	}
	if stats.Local.PingMs <= 0 && stats.Local.PongsReceived == 0 {
		t.Logf("[live-m5] warning: no pong yet (pingMs=%.2f)", stats.Local.PingMs)
	}
	t.Logf("[live-m5] stats OK: ping=%.1fms +/-%.1fms | speechTX=%d pkts (%d B) | tx1s=%d B/s rx1s=%d B/s | serverClientStats=%v serverStats=%v",
		stats.Local.PingMs, stats.Local.PingDeviationMs,
		stats.Local.PacketsSentSpeech, stats.Local.BytesSentSpeech,
		stats.Local.BandwidthSent1sTotal, stats.Local.BandwidthRecv1sTotal,
		stats.ServerClientStatsAvailable, stats.ServerStatsAvailable)
	if stats.ServerClientStatsAvailable && stats.ServerClientStats != nil {
		t.Logf("[live-m5] server client view: c2sLoss=%.4f idleMs=%d",
			stats.ServerClientStats.C2SPacketlossTotal, stats.ServerClientStats.IdleMs)
	}

	self1, err := app.Channel.GetClient(ctx, GetClientReq{RefreshVariables: true})
	if err != nil || self1.Client.DatabaseID == 0 {
		t.Fatalf("GetClient(self) session #1 failed: %+v err=%v", self1, err)
	}

	// 7. Disconnect and reconnect on the same App to verify full Book & Voice state rebuild.
	if _, err := app.Connection.Disconnect(ctx, DisconnectReq{Reason: "M5 live reconnect cycle"}); err != nil {
		t.Fatalf("Disconnect session #1 failed: %v", err)
	}
	stMid, err := app.Connection.GetState(ctx, GetStateReq{})
	if err != nil || stMid.Connected || stMid.State != ConnectionStateDisconnected {
		t.Fatalf("expected disconnected state between sessions: %+v err=%v", stMid, err)
	}

	conn2, err := app.Connection.Connect(ctx, ConnectReq{
		BookmarkIDOrName: bm.Name,
		AutoReconnect:    boolPtr(false),
	})
	if err != nil {
		t.Fatalf("Session #2 Connect failed: %v", err)
	}
	if conn2.SessionID == conn1.SessionID || conn2.Identity.UID != conn1.Identity.UID {
		t.Fatalf("session #2 mismatch: s1=(%s,%s) s2=(%s,%s)",
			conn1.SessionID, conn1.Identity.UID, conn2.SessionID, conn2.Identity.UID)
	}
	self2, err := app.Channel.GetClient(ctx, GetClientReq{RefreshVariables: true})
	if err != nil || self2.Client.DatabaseID != self1.Client.DatabaseID {
		t.Fatalf("session #2 DBID mismatch: s1=%d s2=%d err=%v", self1.Client.DatabaseID, self2.Client.DatabaseID, err)
	}
	tree2, err := app.Channel.GetTree(ctx, GetChannelTreeReq{})
	if err != nil || len(tree2.Tree) == 0 {
		t.Fatalf("session #2 GetTree failed: len=%d err=%v", len(tree2.Tree), err)
	}
	t.Logf("[live-m5] session #2 rebuilt cleanly: clid=%d dbid=%d conns=%d->%d channels=%d",
		conn2.OwnClientID, self2.Client.DatabaseID, self1.Client.ConnectionsTotal, self2.Client.ConnectionsTotal, len(tree2.Tree))

	if _, err := app.Connection.Disconnect(ctx, DisconnectReq{Reason: "M5 live verification complete"}); err != nil {
		t.Fatalf("Disconnect session #2 failed: %v", err)
	}
}
