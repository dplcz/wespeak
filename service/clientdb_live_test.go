//go:build live

package service

import (
	"context"
	"errors"
	"io"
	"log"
	"os"
	"strings"
	"testing"
	"time"

	"ts3client/internal/ts3mock"
)

// TestLiveMemberDirectoryReadOnly only looks up this test identity and the
// current channel. No database enumeration, admin actions, or packet logs.
func TestLiveMemberDirectoryReadOnly(t *testing.T) {
	addr, nick := strings.TrimSpace(os.Getenv("TS3_TEST_ADDR")), strings.TrimSpace(os.Getenv("TS3_TEST_NICK"))
	if addr == "" || nick == "" {
		t.Skip("set TS3_TEST_ADDR and TS3_TEST_NICK for an explicitly authorized test server")
	}
	app, err := NewApp(AppOptions{ConfigDir: testIdentityDir(t), DisableCapture: true, DisablePlayback: true, DeviceManager: ts3mock.NewAudioDeviceManager(), Logger: log.New(io.Discard, "", 0), DebugWriter: io.Discard})
	if err != nil {
		t.Fatal("test app initialization failed")
	}
	defer app.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	off := false
	pass := os.Getenv("TS3_TEST_PASSWORD")
	conn, err := app.Connection.Connect(ctx, ConnectReq{Address: addr, Nickname: nick, ServerPassword: &pass, NoAudio: true, AutoSubscribeAll: &off, AutoReconnect: &off, DebugPackets: &off})
	if err != nil {
		t.Fatalf("connect: %s", CodeOf(err))
	}
	self, err := app.Channel.GetClient(ctx, GetClientReq{SessionID: conn.SessionID, ClientID: conn.OwnClientID})
	if err != nil || self.Client.DatabaseID == 0 || self.Client.Name == "" || conn.Identity.UID == "" {
		t.Fatalf("self snapshot unavailable: %s", CodeOf(err))
	}
	ch, err := app.Channel.GetChannel(ctx, GetChannelReq{SessionID: conn.SessionID, ChannelID: self.Client.ChannelID})
	if err != nil || ch.Channel.Name == "" {
		t.Fatalf("current channel unavailable: %s", CodeOf(err))
	}
	check := func(t *testing.T, err error) {
		t.Helper()
		if err == nil {
			return
		}
		var se *Error
		errors.As(err, &se)
		if se != nil {
			if se.Code == ErrCodeTS3PermissionDenied {
				t.Skipf("denied by server permissions (TS3 %d)", se.TS3Code)
			}
			t.Fatalf("query failed: %s (TS3 %d)", se.Code, se.TS3Code)
		}
		t.Fatal("query failed")
	}
	for _, mode := range []string{"nickname", "uid", "online", "online_uid"} {
		t.Run(mode, func(t *testing.T) {
			pattern := self.Client.Name
			if strings.HasSuffix(mode, "uid") {
				pattern = conn.Identity.UID
			}
			res, err := app.Connection.ListClientDB(ctx, ListClientDBReq{SessionID: conn.SessionID, Mode: mode, Pattern: pattern})
			check(t, err)
			if res.VisibleOnly {
				t.Log("command unavailable; verified visible-client fallback")
			}
			for _, m := range res.Clients {
				if (m.DatabaseID == self.Client.DatabaseID || m.ClientID == conn.OwnClientID) && (m.UID == "" || m.UID == conn.Identity.UID) {
					return
				}
			}
			t.Fatal("self not found in search")
		})
	}
	t.Run("self_by_client_id", func(t *testing.T) {
		m, err := app.Connection.LookupClient(ctx, LookupClientReq{SessionID: conn.SessionID, ClientID: conn.OwnClientID})
		check(t, err)
		if m.DatabaseID != self.Client.DatabaseID || m.UID != conn.Identity.UID {
			t.Fatal("self identity mismatch")
		}
	})
	t.Run("self_by_database_id", func(t *testing.T) {
		m, err := app.Connection.LookupClient(ctx, LookupClientReq{SessionID: conn.SessionID, DatabaseID: self.Client.DatabaseID})
		check(t, err)
		if m.UID != conn.Identity.UID {
			t.Fatal("self identity mismatch")
		}
	})
	t.Run("current_channel", func(t *testing.T) {
		res, err := app.Connection.FindChannels(ctx, FindChannelsReq{SessionID: conn.SessionID, Pattern: ch.Channel.Name})
		check(t, err)
		if res.VisibleOnly {
			t.Log("command unavailable; verified visible-channel fallback")
		}
		for _, result := range res.Channels {
			if result.ID == ch.Channel.ID {
				return
			}
		}
		t.Fatal("current channel missing")
	})
}
