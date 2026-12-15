//go:build live

package client

import (
	"bufio"
	"context"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ts3client/book"
	"ts3client/protocol"
)

func loadLiveEnv(t *testing.T) map[string]string {
	t.Helper()
	vals := map[string]string{}
	envPath := filepath.Join("..", ".env.local")
	if f, err := os.Open(envPath); err == nil {
		defer f.Close()
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			k, v, ok := strings.Cut(line, "=")
			if !ok {
				continue
			}
			vals[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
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

// TestLiveM2BookAndClient validates Book state sync, ordered channel tree, channel switching
// into the voice-encrypted channel ("饥"), channel chat, and own client state updates against
// the real TS3 server configured in gitignored .env.local.
// Real server address and passwords are NEVER logged.
func TestLiveM2BookAndClient(t *testing.T) {
	env := loadLiveEnv(t)
	addr := env["TS3_TEST_ADDR"]
	if addr == "" {
		t.Skip("TS3_TEST_ADDR not configured in environment or .env.local")
	}
	nick := env["TS3_TEST_NICK"]
	if nick == "" {
		nick = "GoM2VerifyBot"
	}
	encChanName := env["TS3_TEST_ENCRYPTED_CHANNEL"]
	if encChanName == "" {
		encChanName = "饥"
	}

	c, err := New(Config{
		Address:          addr,
		Nickname:         nick,
		ServerPassword:   env["TS3_TEST_PASSWORD"],
		DefaultChannel:   env["TS3_TEST_CHANNEL"],
		ChannelPassword:  env["TS3_TEST_CHANNEL_PASSWORD"],
		MinSecurityLevel: 8,
		ConnectTimeout:   15 * time.Second,
		Logger:           log.New(testLogWriter{t}, "", 0),
		AutoSubscribeAll: Bool(true),
		Reconnect:        ReconnectConfig{Enabled: Bool(false)},
	})
	if err != nil {
		t.Fatalf("client.New failed: %v", err)
	}

	evCh, unsub := c.Subscribe(256)
	defer unsub()

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	if err := c.Connect(ctx); err != nil {
		t.Fatalf("live Connect failed: %v", err)
	}
	defer c.Disconnect("M2 live verification complete")

	srv := c.Server()
	me, ok := c.Book().OwnClient()
	if !ok {
		t.Fatal("Book.OwnClient() not available after Connect")
	}
	t.Logf("[live] Ready! server=%q version=%q platform=%q uid=%s encMode=%s ownClid=%d nick=%q channel=%d",
		srv.Name, srv.Version, srv.Platform, srv.Uid(), srv.CodecEncryptionMode, me.Id, me.Name, me.Channel)

	if srv.Uid() == "" || srv.PublicKey.Key == nil {
		t.Fatal("expected Server PublicKey and UID populated from handshake")
	}
	if len(c.Book().Channels()) == 0 {
		t.Fatal("expected non-empty channel list in Book")
	}
	t.Logf("[live] synced counts: channels=%d clients=%d serverGroups=%d channelGroups=%d",
		len(c.Book().Channels()), len(c.Book().Clients()), len(c.Book().ServerGroups()), len(c.Book().ChannelGroups()))
	t.Logf("[live] ordered channel tree:\n%s", book.FormatChannelTree(c.ChannelTree(), c.OwnClientID()))

	// 1. Verify server variables & own client variables sync into OptionalData.
	reqCtx, reqCancel := context.WithTimeout(ctx, 35*time.Second)
	defer reqCancel()

	// Helper to avoid tripping TS3's guest anti-flood bucket during rapid automated checks.
	paced := func(label string, fn func() error) error {
		for attempt := 0; attempt < 3; attempt++ {
			err := fn()
			if err == nil || !errors.Is(err, protocol.ErrClientIsFlooding) {
				return err
			}
			t.Logf("[live] %s hit TS3 anti-flood (%v), backing off 6.5s...", label, err)
			select {
			case <-time.After(6500 * time.Millisecond):
			case <-reqCtx.Done():
				return reqCtx.Err()
			}
		}
		return fn()
	}

	if err := c.RequestServerVariables(reqCtx); err != nil {
		t.Logf("[live] RequestServerVariables returned: %v", err)
	} else {
		waitCondition(t, 3*time.Second, func() bool {
			return c.Server().OptionalData != nil
		}, "Server.OptionalData not populated after RequestServerVariables")
		opt := c.Server().OptionalData
		t.Logf("[live] Server.OptionalData synced: uptime=%s clientsOnline=%d channelsOnline=%d secLevel=%d",
			opt.Uptime, opt.ClientCount, opt.ChannelCount, opt.NeededIdentitySecurityLevel)
	}

	if err := c.RequestClientVariables(reqCtx, me.Id); err != nil {
		t.Logf("[live] RequestClientVariables returned: %v", err)
	} else {
		waitCondition(t, 3*time.Second, func() bool {
			cl, ok := c.Book().OwnClient()
			return ok && cl.OptionalData != nil
		}, "OwnClient.OptionalData not populated after RequestClientVariables")
		cl, _ := c.Book().OwnClient()
		t.Logf("[live] OwnClient.OptionalData synced: version=%q platform=%q totalConns=%d",
			cl.OptionalData.Version, cl.OptionalData.Platform, cl.OptionalData.ConnectionsTotal)
	}

	// 2. Locate and verify voice-encrypted channel ("饥").
	encCh, found := c.Book().ChannelByName(encChanName)
	if !found {
		t.Fatalf("expected test channel %q in Book, not found", encChanName)
	}
	isEnc, ok := c.Book().IsChannelVoiceEncrypted(encCh.Id)
	if !ok || !isEnc {
		t.Fatalf("expected channel %q (cid=%d) to have voice encryption enabled (serverMode=%s, channel.IsUnencrypted=%v)",
			encCh.Name, encCh.Id, srv.CodecEncryptionMode, encCh.IsUnencrypted)
	}
	hasPw := encCh.HasPassword != nil && *encCh.HasPassword
	var isUnencVal bool
	if encCh.IsUnencrypted != nil {
		isUnencVal = *encCh.IsUnencrypted
	}
	t.Logf("[live] verified encrypted channel %q: cid=%d parent=%d codec=%s quality=%v isUnencrypted=%v hasPassword=%v effectiveVoiceEncrypted=%v",
		encCh.Name, encCh.Id, encCh.Parent, encCh.Codec, ptrUint8(encCh.CodecQuality), isUnencVal, hasPw, isEnc)

	// 3. Join encrypted channel "饥" and verify Book + subscription + encryption flag.
	origCID := me.Channel
	if origCID != encCh.Id {
		if err := c.JoinChannel(reqCtx, encCh.Id, env["TS3_TEST_CHANNEL_PASSWORD"]); err != nil {
			t.Fatalf("JoinChannel(%q, cid=%d) failed: %v", encCh.Name, encCh.Id, err)
		}
		waitCondition(t, 3*time.Second, func() bool {
			cl, ok := c.Book().OwnClient()
			return ok && cl.Channel == encCh.Id
		}, "Book did not reflect moving into encrypted channel")
	}
	if !c.IsCurrentChannelVoiceEncrypted() {
		t.Fatal("IsCurrentChannelVoiceEncrypted() must be true while inside encrypted channel")
	}
	encChNow, _ := c.Book().Channel(encCh.Id)
	if !encChNow.Subscribed {
		t.Fatal("current encrypted channel must be marked Subscribed=true (§4.8)")
	}
	t.Logf("[live] joined encrypted channel %q (cid=%d), IsCurrentChannelVoiceEncrypted=%v, Subscribed=%v",
		encChNow.Name, encChNow.Id, c.IsCurrentChannelVoiceEncrypted(), encChNow.Subscribed)

	// Request description of encrypted channel (tests CommandLow path if description is set).
	if err := c.RequestChannelDescription(reqCtx, encCh.Id); err != nil {
		t.Logf("[live] RequestChannelDescription(cid=%d): %v", encCh.Id, err)
	}

	// 4. Send 1 short channel test message inside "饥".
	const testChatMsg = "[Go ts3client M2] encrypted channel live check ok"
	if err := c.SendChannelMessage(reqCtx, testChatMsg); err != nil {
		t.Fatalf("SendChannelMessage in %q failed: %v", encCh.Name, err)
	}
	t.Logf("[live] sent channel message in %q -> ok", encCh.Name)

	// 5. Own client state updates & restore cleanly (away, input/output muted, description, nickname).
	origNick := me.Name

	if err := paced("SetAway(true)", func() error { return c.SetAway(reqCtx, true, "M2 live check") }); err != nil {
		t.Fatalf("SetAway(true): %v", err)
	}
	waitCondition(t, 3*time.Second, func() bool {
		cl, ok := c.Book().OwnClient()
		return ok && cl.IsAway() && *cl.AwayMessage == "M2 live check"
	}, "SetAway(true) not synced in Book")
	if err := paced("SetAway(false)", func() error { return c.SetAway(reqCtx, false, "") }); err != nil {
		t.Fatalf("SetAway(false): %v", err)
	}
	waitCondition(t, 3*time.Second, func() bool {
		cl, ok := c.Book().OwnClient()
		return ok && !cl.IsAway()
	}, "SetAway(false) not synced in Book")

	if err := paced("SetInputMuted(true)", func() error { return c.SetInputMuted(reqCtx, true) }); err != nil {
		t.Fatalf("SetInputMuted(true): %v", err)
	}
	waitCondition(t, 3*time.Second, func() bool {
		cl, ok := c.Book().OwnClient()
		return ok && cl.InputMuted
	}, "SetInputMuted(true) not synced in Book")
	if err := paced("SetInputMuted(false)", func() error { return c.SetInputMuted(reqCtx, false) }); err != nil {
		t.Fatalf("SetInputMuted(false): %v", err)
	}
	waitCondition(t, 3*time.Second, func() bool {
		cl, ok := c.Book().OwnClient()
		return ok && !cl.InputMuted
	}, "SetInputMuted(false) not synced in Book")

	if err := paced("SetOutputMuted(true)", func() error { return c.SetOutputMuted(reqCtx, true) }); err != nil {
		t.Fatalf("SetOutputMuted(true): %v", err)
	}
	waitCondition(t, 3*time.Second, func() bool {
		cl, ok := c.Book().OwnClient()
		return ok && cl.OutputMuted
	}, "SetOutputMuted(true) not synced in Book")
	if err := paced("SetOutputMuted(false)", func() error { return c.SetOutputMuted(reqCtx, false) }); err != nil {
		t.Fatalf("SetOutputMuted(false): %v", err)
	}
	waitCondition(t, 3*time.Second, func() bool {
		cl, ok := c.Book().OwnClient()
		return ok && !cl.OutputMuted
	}, "SetOutputMuted(false) not synced in Book")

	if err := paced("SetDescription", func() error { return c.SetDescription(reqCtx, "Go TS3 M2 live check") }); err != nil {
		if errors.Is(err, protocol.ErrPermissionsClientInsufficient) {
			t.Logf("[live] SetDescription skipped (guest lacks b_client_modify_own_description): %v", err)
		} else {
			t.Fatalf("SetDescription unexpected error: %v", err)
		}
	} else {
		waitCondition(t, 3*time.Second, func() bool {
			cl, ok := c.Book().OwnClient()
			return ok && cl.Description == "Go TS3 M2 live check"
		}, "SetDescription not synced in Book")
		_ = paced("SetDescription(clear)", func() error { return c.SetDescription(reqCtx, "") })
		t.Log("[live] SetDescription + restore -> ok")
	}

	altNick := origNick + "_m2"
	if err := paced("SetNickname(alt)", func() error { return c.SetNickname(reqCtx, altNick) }); err != nil {
		t.Fatalf("SetNickname(%q): %v", altNick, err)
	}
	waitCondition(t, 3*time.Second, func() bool {
		cl, ok := c.Book().OwnClient()
		return ok && cl.Name == altNick
	}, "SetNickname not synced in Book")
	if err := paced("SetNickname(restore)", func() error { return c.SetNickname(reqCtx, origNick) }); err != nil {
		t.Fatalf("SetNickname restore(%q): %v", origNick, err)
	}
	waitCondition(t, 3*time.Second, func() bool {
		cl, ok := c.Book().OwnClient()
		return ok && cl.Name == origNick
	}, "SetNickname restore not synced in Book")
	t.Log("[live] SetAway / SetInputMuted / SetOutputMuted / SetNickname + restore -> all synced OK")

	// 6. Move back to original channel if we started elsewhere.
	if origCID != encCh.Id {
		if err := paced("JoinChannel(orig)", func() error { return c.JoinChannel(reqCtx, origCID, "") }); err != nil {
			t.Fatalf("JoinChannel back to origCID=%d failed: %v", origCID, err)
		}
		waitCondition(t, 3*time.Second, func() bool {
			cl, ok := c.Book().OwnClient()
			return ok && cl.Channel == origCID
		}, "failed to move back to original channel")
		t.Logf("[live] moved back to original channel cid=%d -> ok", origCID)
	}

	// Drain event bus to verify key events were emitted cleanly.
	var sawReady, sawMoved, sawUpdated, sawChatEcho bool
	drainLoop := true
	for drainLoop {
		select {
		case ev := <-evCh:
			switch e := ev.(type) {
			case ReadyEvent:
				sawReady = true
			case ClientMovedEvent:
				if e.ToChannel == encCh.Id {
					sawMoved = true
				}
			case ClientUpdatedEvent:
				sawUpdated = true
			case TextMessageEvent:
				if e.Message == testChatMsg {
					sawChatEcho = true
				}
			}
		default:
			drainLoop = false
		}
	}
	t.Logf("[live] observed events: ready=%v movedToEncrypted=%v clientUpdated=%v chatEcho=%v",
		sawReady, sawMoved, sawUpdated, sawChatEcho)
	if !sawReady {
		t.Fatal("expected ReadyEvent on event bus")
	}
	if origCID != encCh.Id && !sawMoved {
		t.Fatal("expected ClientMovedEvent into encrypted channel on event bus")
	}
	if !sawUpdated {
		t.Fatal("expected ClientUpdatedEvent on event bus")
	}
}

func ptrUint8(p *uint8) any {
	if p == nil {
		return nil
	}
	return *p
}
