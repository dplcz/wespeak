//go:build live

package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A dedicated test identity can be reused between live probes. This prevents
// creating a new server database entry on every run. Never use a user's profile.
func testIdentityDir(t *testing.T) string {
	t.Helper()
	if root := os.Getenv("WESPEAK_TEST_ROOT"); root != "" {
		if !filepath.IsAbs(root) {
			t.Fatal("WESPEAK_TEST_ROOT must be absolute")
		}
		return filepath.Join(root, "wespeak-integration-identity")
	}
	return t.TempDir()
}

func TestLiveChannelStatus(t *testing.T) {
	addr, nick := strings.TrimSpace(os.Getenv("TS3_TEST_ADDR")), strings.TrimSpace(os.Getenv("TS3_TEST_NICK"))
	if addr == "" || nick == "" {
		t.Skip("set TS3_TEST_ADDR and TS3_TEST_NICK")
	}
	app, err := NewApp(AppOptions{ConfigDir: testIdentityDir(t), DisableCapture: true, DisablePlayback: true})
	if err != nil {
		t.Fatal("test app initialization failed")
	}
	defer app.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	off := false
	pass := os.Getenv("TS3_TEST_PASSWORD")
	conn, err := app.Connection.Connect(ctx, ConnectReq{
		Address: addr, Nickname: nick, ServerPassword: &pass, NoAudio: true,
		AutoSubscribeAll: &off, AutoReconnect: &off, DebugPackets: &off,
	})
	if err != nil {
		t.Fatalf("connect: %s", CodeOf(err))
	}
	get := GetClientReq{SessionID: conn.SessionID, ClientID: conn.OwnClientID}
	self, err := app.Channel.GetClient(ctx, get)
	if err != nil || self.Client.Name != nick || self.Client.UID != conn.Identity.UID {
		t.Fatal("unexpected test identity or nickname")
	}
	t.Run("silent_self", func(t *testing.T) {
		// Check only this no-audio session. Never use a live channel for test audio.
		for range 5 {
			member, err := app.Channel.GetClient(ctx, get)
			if err != nil || member.Client.IsTalking || member.Client.IsWhispering {
				t.Fatal("idle test member should be silent")
			}
			status, err := app.Voice.GetStatus(ctx, GetVoiceStatusReq{SessionID: conn.SessionID})
			if err != nil || status.InputHardware || status.OutputHardware || status.Talking || status.Whispering {
				t.Fatal("expected an idle voice engine with no active audio hardware")
			}
			time.Sleep(100 * time.Millisecond)
		}
	})
	t.Run("read_settings", func(t *testing.T) {
		server, err := app.Connection.GetServerInfo(ctx, GetServerInfoReq{SessionID: conn.SessionID, Refresh: true})
		if err != nil || server.Server.Name == "" || server.Server.VoiceEncryptionMode == "" {
			t.Fatal("incomplete server settings")
		}
		current, err := app.Channel.GetChannel(ctx, GetChannelReq{SessionID: conn.SessionID, ChannelID: self.Client.ChannelID})
		if err != nil || current.Channel.ID != self.Client.ChannelID || current.Channel.Name == "" {
			t.Fatal("current channel missing")
		}
		t.Logf("Optional settings exposed: default server group %t, channel group %t, rate limit %t, delete delay %t",
			server.Server.DefaultServerGroupID != 0, server.Server.DefaultChannelGroupID != 0, server.Server.AntifloodPointsTickReduce != nil, current.Channel.DeleteDelaySec != nil)
	})
	if os.Getenv("WESPEAK_TEST_COMMANDER") != "1" {
		return
	}
	t.Run("toggle_self", func(t *testing.T) {
		original := self.Client.IsChannelCommander
		change := func(enabled bool) error {
			_, err := app.Connection.SetChannelCommander(ctx, SetChannelCommanderReq{SessionID: conn.SessionID, Enabled: enabled})
			return err
		}
		observed := func(want bool) bool {
			until := time.Now().Add(3 * time.Second)
			for time.Now().Before(until) {
				val, err := app.Channel.GetClient(ctx, get)
				if err == nil && val.Client.UID == conn.Identity.UID && val.Client.IsChannelCommander == want {
					return true
				}
				time.Sleep(30 * time.Millisecond)
			}
			return false
		}
		if err := change(!original); err != nil {
			var se *Error
			if errors.As(err, &se) {
				t.Fatalf("toggle: %s (TS3 %d)", se.Code, se.TS3Code)
			}
			t.Fatal("toggle failed")
		}
		defer func() {
			if err := change(original); err != nil || !observed(original) {
				t.Error("failed to confirm restored commander status")
			}
		}()
		if !observed(!original) {
			t.Error("server acknowledged but no corresponding status update arrived")
		}
	})
}
