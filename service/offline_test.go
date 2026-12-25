package service

import (
	"fmt"
	"testing"
	"time"

	"ts3client/internal/ts3mock"
)

func TestOfflineInbox(t *testing.T) {
	srv := ts3mock.Start(t)
	defer srv.Close()
	app, err := NewApp(AppOptions{ConfigDir: t.TempDir(), DeviceManager: ts3mock.NewAudioDeviceManager(), AllowCustomLicenseRoot: true})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	ctx := t.Context()
	conn, err := app.Connection.Connect(ctx, ConnectReq{Address: srv.Addr(), Nickname: "Mail test", NoAudio: true})
	if err != nil {
		t.Fatal(err)
	}
	sid, uid := conn.SessionID, conn.Identity.UID
	events, stop := app.Subscribe(128)
	defer stop()
	list := func() []OfflineMessageHeader {
		t.Helper()
		resp, err := app.Chat.ListOfflineMessages(ctx, ListOfflineMessagesReq{SessionID: sid})
		if err != nil {
			t.Fatal(err)
		}
		return resp.Messages
	}
	if len(list()) != 0 {
		t.Fatal("empty result not normalized")
	}
	if _, err = app.Chat.ListOfflineMessages(ctx, ListOfflineMessagesReq{SessionID: "stale"}); err == nil {
		t.Fatal("accepted stale session")
	}
	req := SendOfflineMessageReq{SessionID: sid, TargetUID: uid, Subject: "测试 / | = \\", Message: "line 1\nline 2 | /\t\\"}
	invalid := req
	invalid.TargetUID = " "
	if _, err = app.Chat.SendOfflineMessage(ctx, invalid); CodeOf(err) != ErrCodeInvalidArgument {
		t.Fatalf("empty UID: %v", err)
	}
	if _, err = app.Chat.GetOfflineMessage(ctx, OfflineMessageReq{SessionID: sid}); CodeOf(err) != ErrCodeInvalidArgument {
		t.Fatalf("missing id: %v", err)
	}
	for _, subject := range []string{req.Subject, "Second"} {
		msg := req
		msg.Subject = subject
		msg.Message += subject
		if _, err = app.Chat.SendOfflineMessage(ctx, msg); err != nil {
			t.Fatal(err)
		}
	}
	waitUnread := func(want uint32) {
		t.Helper()
		deadline := time.After(2 * time.Second)
		for {
			select {
			case ev := <-events:
				if up, ok := ev.Payload.(ClientUpdatedEvent); ok && up.Client.ID == conn.OwnClientID && up.Client.UnreadMessages == want {
					return
				}
			case <-deadline:
				t.Fatalf("no unread update %d", want)
			}
		}
	}
	waitUnread(2)
	rows := list()
	if len(rows) != 2 || rows[0].Subject != req.Subject || rows[1].Subject != "Second" || rows[0].SenderUID != uid || rows[0].SentAt.IsZero() || rows[0].Read {
		t.Fatalf("unexpected headers: %+v", rows)
	}
	// notifymessage replies have no command return code. Concurrent reads
	// must be serialized and matched by message ID.
	results := make(chan error, 8)
	for n := range cap(results) {
		row := rows[n%2]
		go func() {
			got, err := app.Chat.GetOfflineMessage(ctx, OfflineMessageReq{SessionID: sid, ID: row.ID})
			if err == nil && (got.ID != row.ID || got.SenderUID != uid || got.Subject != row.Subject || got.Message != req.Message+row.Subject) {
				err = fmt.Errorf("body mismatch for %d", row.ID)
			}
			results <- err
		}()
	}
	for range cap(results) {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	item := OfflineMessageReq{SessionID: sid, ID: rows[0].ID}
	for _, read := range []bool{true, false} {
		if _, err = app.Chat.SetOfflineMessageRead(ctx, SetOfflineMessageReadReq{SessionID: sid, ID: item.ID, Read: read}); err != nil {
			t.Fatal(err)
		}
		if got := list(); len(got) != 2 || got[0].Read != read || got[1].Read {
			t.Fatalf("bad read state: %+v", got)
		}
	}
	srv.InjectPermissionDenied("messagedel")
	if _, err = app.Chat.DeleteOfflineMessage(ctx, item); CodeOf(err) != ErrCodeTS3PermissionDenied {
		t.Fatalf("permission: %v", err)
	}
	srv.InjectPermissionDenied("")
	if len(list()) != 2 {
		t.Fatal("failed delete changed inbox")
	}
	if _, err = app.Chat.DeleteOfflineMessage(ctx, item); err != nil {
		t.Fatal(err)
	}
	if _, err = app.Chat.GetOfflineMessage(ctx, item); CodeOf(err) != ErrCodeNotFound {
		t.Fatalf("deleted message: %v", err)
	}
	if got := list(); len(got) != 1 || got[0].ID != rows[1].ID {
		t.Fatalf("wrong delete: %+v", got)
	}
}
