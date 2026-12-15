//go:build live

package transport

import (
	"bufio"
	"context"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"ts3client/internal/command"
	"ts3client/protocol"
)

func loadLiveEnv(t *testing.T) map[string]string {
	t.Helper()
	vals := map[string]string{}
	// Load .env.local from repo root if present (without overriding explicit OS env).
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
	for _, k := range []string{"TS3_TEST_ADDR", "TS3_TEST_PASSWORD", "TS3_TEST_CHANNEL", "TS3_TEST_NICK"} {
		if v := os.Getenv(k); v != "" {
			vals[k] = v
		}
	}
	return vals
}

// TestLiveM1ProtocolAndTransport validates M1 against a real TS3 server configured via .env.local.
// Server address is never logged to keep test output safe.
func TestLiveM1ProtocolAndTransport(t *testing.T) {
	env := loadLiveEnv(t)
	addr := env["TS3_TEST_ADDR"]
	if addr == "" {
		t.Skip("TS3_TEST_ADDR not configured in environment or .env.local")
	}
	nick := env["TS3_TEST_NICK"]
	if nick == "" {
		nick = "GoM1VerifyBot"
	}

	var mu sync.Mutex
	decodedCounts := make(map[string]int)
	var decodeErrors []string
	var lowCmds []string
	var firstChannelID protocol.ChannelId
	chanListFinished := make(chan struct{}, 1)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	c, err := Dial(ctx, Config{
		Address:          addr,
		Nickname:         nick,
		ServerPassword:   env["TS3_TEST_PASSWORD"],
		DefaultChannel:   env["TS3_TEST_CHANNEL"],
		MinSecurityLevel: 8,
		ConnectTimeout:   15 * time.Second,
		Logger:           log.New(testWriter{t}, "", 0),
		OnCommand: func(cmd *command.Command) {
			msgs, known, derr := protocol.DecodeS2C(cmd)
			mu.Lock()
			defer mu.Unlock()
			if cmd.IsLow {
				lowCmds = append(lowCmds, cmd.Name)
			}
			if derr != nil {
				decodeErrors = append(decodeErrors, cmd.Name+": "+derr.Error())
				return
			}
			if known {
				decodedCounts[cmd.Name] += len(msgs)
				for _, m := range msgs {
					switch v := m.(type) {
					case *protocol.ChannelList:
						if firstChannelID == 0 {
							firstChannelID = v.ChannelId
						}
					case *protocol.ChannelListFinished:
						select {
						case chanListFinished <- struct{}{}:
						default:
						}
					}
				}
			} else {
				decodedCounts["(unknown)"+cmd.Name]++
			}
		},
	})
	if err != nil {
		t.Fatalf("live Dial failed: %v", err)
	}
	defer c.Disconnect("M1 live verification complete")

	info := c.ServerInfo()
	t.Logf("[live] logged in: server=%q version=%q platform=%q myClientID=%d acceptedNick=%q",
		info.ServerName, info.Version, info.Platform, info.ClientID, info.AcceptedNickname)

	select {
	case <-chanListFinished:
	case <-time.After(5 * time.Second):
		t.Log("[live] channellistfinished not seen within 5s (continuing)")
	}

	// 1. Verify return_code success path: ServerVariablesRequest (servergetvariables)
	reqCtx, reqCancel := context.WithTimeout(ctx, 5*time.Second)
	defer reqCancel()
	if err := c.SendMessageAndWait(reqCtx, &protocol.ServerVariablesRequest{}); err != nil {
		t.Fatalf("SendMessageAndWait(ServerVariablesRequest) failed: %v", err)
	}
	t.Log("[live] SendMessageAndWait(servergetvariables) -> ok")

	// 2. Verify return_code typed TS3Error path: moving to a non-existent channel ID
	err = c.SendMessageAndWait(reqCtx, &protocol.ClientMove{
		ClientId:  protocol.ClientId(info.ClientID),
		ChannelId: 9999999,
	})
	if !errors.Is(err, protocol.ErrChannelInvalidId) {
		t.Fatalf("expected ErrChannelInvalidId for bogus channel move, got: %v", err)
	}
	t.Logf("[live] SendMessageAndWait(invalid channel move) -> properly returned typed error: %v", err)

	// 3. Verify channelgetdescription (triggers S2C CommandLow notifychanneledited if channel has description)
	mu.Lock()
	chID := firstChannelID
	mu.Unlock()
	if chID > 0 {
		if err := c.SendMessageAndWait(reqCtx, &protocol.ChannelDescriptionRequest{ChannelId: chID}); err != nil {
			t.Logf("[live] channelgetdescription(cid=%d) returned: %v", chID, err)
		} else {
			t.Logf("[live] channelgetdescription(cid=%d) -> ok", chID)
		}
	}

	time.Sleep(300 * time.Millisecond)

	c.mu.Lock()
	unacked := len(c.pending)
	c.mu.Unlock()
	if unacked != 0 {
		t.Fatalf("expected 0 unacknowledged outbound packets after live commands, got %d", unacked)
	}

	mu.Lock()
	defer mu.Unlock()
	t.Logf("[live] decoded S2C command counts: %v | low-priority cmds: %v", decodedCounts, lowCmds)
	if len(decodeErrors) > 0 {
		t.Fatalf("protocol.DecodeS2C encountered parse errors on real server traffic: %v", decodeErrors)
	}
	if decodedCounts["initserver"] < 1 {
		t.Fatalf("expected initserver decoded at least once, counts=%v", decodedCounts)
	}
}
