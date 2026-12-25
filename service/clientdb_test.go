package service

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"ts3client/internal/ts3mock"
)

func directoryTestApp(t *testing.T) (*App, *ts3mock.Server, ConnectResp) {
	t.Helper()
	srv := ts3mock.Start(t)
	t.Cleanup(srv.Close)
	app, err := NewApp(AppOptions{ConfigDir: t.TempDir(), DisableCapture: true, DisablePlayback: true, DeviceManager: ts3mock.NewAudioDeviceManager(), AllowCustomLicenseRoot: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { app.Close() })
	off := false
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	conn, err := app.Connection.Connect(ctx, ConnectReq{Address: srv.Addr(), Nickname: "Directory tester", Ephemeral: true, NoAudio: true, AutoReconnect: &off})
	if err != nil {
		t.Fatal(err)
	}
	return app, srv, conn
}

func TestClientDBSearchAndIdentity(t *testing.T) {
	a, srv, conn := directoryTestApp(t)
	ctx := t.Context()
	s := a.Connection
	sid := conn.SessionID
	page, err := s.ListClientDB(ctx, ListClientDBReq{SessionID: sid, Limit: 2})
	if err != nil || len(page.Clients) != 2 || !page.HasMore || page.Clients[0].DatabaseID != 100 {
		t.Fatalf("first page: %+v %v", page, err)
	}
	page, err = s.ListClientDB(ctx, ListClientDBReq{SessionID: sid, Offset: 2, Limit: 2})
	if err != nil || len(page.Clients) != 1 || page.HasMore || page.Clients[0].DatabaseID != 300 || page.Clients[0].Connections != 5 {
		t.Fatalf("second page: %+v %v", page, err)
	}
	b, _ := json.Marshal(page)
	if strings.Contains(string(b), "192.0.2.22") {
		t.Fatal("last IP leaked")
	}
	for _, tc := range []struct {
		mode, pattern string
		id            uint64
		clid          uint16
	}{
		{"nickname", "line 用户", 300, 0}, {"uid", "offline+uid/=", 300, 0}, {"online", "alice", 0, 20}, {"online_uid", "aliceUID123=", 0, 20},
	} {
		res, err := s.ListClientDB(ctx, ListClientDBReq{SessionID: sid, Mode: tc.mode, Pattern: tc.pattern})
		if err != nil || len(res.Clients) != 1 || res.Clients[0].DatabaseID != tc.id || res.Clients[0].ClientID != tc.clid {
			t.Errorf("%s: %+v %v", tc.mode, res, err)
		}
	}
	res, err := s.ListClientDB(ctx, ListClientDBReq{SessionID: sid, Mode: "nickname", Pattern: "no | such user"})
	if err != nil || len(res.Clients) != 0 {
		t.Errorf("no results: %+v %v", res, err)
	}
	detail, err := s.LookupClient(ctx, LookupClientReq{SessionID: sid, ClientID: conn.OwnClientID})
	if err != nil || detail.UID != conn.Identity.UID || detail.DatabaseID != 100 || !detail.HasDescription {
		t.Errorf("self: %+v %v", detail, err)
	}
	channels, err := s.FindChannels(ctx, FindChannelsReq{SessionID: sid, Pattern: "lo"})
	if err != nil || channels.VisibleOnly || len(channels.Channels) != 2 {
		t.Errorf("channels: %+v %v", channels, err)
	}
	srv.InjectPermissionDenied("clientfind")
	if _, err = s.ListClientDB(ctx, ListClientDBReq{SessionID: sid, Mode: "online", Pattern: "Alice"}); CodeOf(err) != ErrCodeTS3PermissionDenied {
		t.Errorf("permission: %v", err)
	}
	srv.InjectPermissionDenied("")
	srv.DisableDirectoryCommands("clientfind", "channelfind", "clientgetnamefromuid", "clientdbinfo")
	detail, err = s.LookupClient(ctx, LookupClientReq{SessionID: sid, UID: "offline+uid/="})
	if err != nil || detail.DatabaseID != 300 || detail.Name != "Offline 用户" || detail.HasDescription {
		t.Errorf("partial detail: %+v %v", detail, err)
	}
	channels, err = s.FindChannels(ctx, FindChannelsReq{SessionID: sid, Pattern: "lobby"})
	if err != nil || !channels.VisibleOnly || len(channels.Channels) != 1 {
		t.Errorf("visible channels: %+v %v", channels, err)
	}
	res, err = s.ListClientDB(ctx, ListClientDBReq{SessionID: sid, Mode: "online", Pattern: "Alice"})
	if err != nil || !res.VisibleOnly || len(res.Clients) != 1 || res.Clients[0].DatabaseID != 200 {
		t.Errorf("visible member: %+v %v", res, err)
	}
}

func TestClientDBWriteGuardsAndEscaping(t *testing.T) {
	a, srv, conn := directoryTestApp(t)
	ctx := t.Context()
	s := a.Connection
	sid := conn.SessionID
	req := DeleteClientDBReq{SessionID: sid, DatabaseID: 300, UID: "offline+uid/="}
	for _, bad := range []DeleteClientDBReq{
		{SessionID: sid, DatabaseID: 300, UID: "stale"},
		{SessionID: sid, DatabaseID: 100, UID: conn.Identity.UID},
		{SessionID: sid, DatabaseID: 200, UID: "aliceUID123="},
		{SessionID: sid, DatabaseID: 300},
		{SessionID: "unknown", DatabaseID: 300, UID: req.UID},
		{DatabaseID: 300, UID: req.UID},
	} {
		if _, err := s.DeleteClientDB(ctx, bad); err == nil {
			t.Fatal("accepted unsafe deletion")
		}
	}
	for _, desc := range []string{"备注 \\ | cldbid=100 / α\nnew line", ""} {
		ack, err := s.EditClientDB(ctx, EditClientDBReq{SessionID: sid, DatabaseID: 300, UID: req.UID, Description: desc})
		if err != nil || !ack.OK {
			t.Fatalf("edit: %v", err)
		}
		member, err := s.LookupClient(ctx, LookupClientReq{SessionID: sid, DatabaseID: 300})
		if err != nil || member.Description != desc || !member.HasDescription {
			t.Errorf("round trip: %+v %v", member, err)
		}
	}
	srv.InjectPermissionDenied("clientdbdelete")
	if _, err := s.DeleteClientDB(ctx, req); CodeOf(err) != ErrCodeTS3PermissionDenied {
		t.Fatalf("delete permission: %v", err)
	}
	srv.InjectPermissionDenied("")
	if ack, err := s.DeleteClientDB(ctx, req); err != nil || !ack.OK {
		t.Fatalf("delete: %v", err)
	}
	if _, err := s.LookupClient(ctx, LookupClientReq{SessionID: sid, DatabaseID: 300}); CodeOf(err) != ErrCodeNotFound {
		t.Errorf("deleted member: %v", err)
	}
}

func TestClientDBConcurrentLookups(t *testing.T) {
	a, _, conn := directoryTestApp(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		id := uint64((1 + i%3) * 100)
		wg.Go(func() {
			m, err := a.Connection.LookupClient(ctx, LookupClientReq{SessionID: conn.SessionID, DatabaseID: id})
			if err != nil || m.DatabaseID != id {
				t.Errorf("wanted %d, got %d: %v", id, m.DatabaseID, err)
			}
		})
	}
	wg.Wait()
}
