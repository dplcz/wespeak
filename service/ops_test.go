package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"strings"
	"testing"
	"time"

	"ts3client/client"
	"ts3client/internal/ts3mock"
	"ts3client/protocol"
)

func connectOpsApp(t *testing.T, srv *ts3mock.Server, debug bool, logBuf *bytes.Buffer) (*App, string, context.Context) {
	t.Helper()
	opts := AppOptions{
		ConfigDir:              t.TempDir(),
		AllowCustomLicenseRoot: true,
		DisableCapture:         true,
		DisablePlayback:        true,
	}
	if logBuf != nil {
		opts.DebugWriter = logBuf
		opts.Logger = log.New(logBuf, "", 0)
	}
	app, err := NewApp(opts)
	if err != nil {
		t.Fatalf("NewApp: %v", err)
	}
	t.Cleanup(func() { _ = app.Close() })

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)

	autoSub := false
	autoRec := false
	dbg := debug
	conn, err := app.Connection.Connect(ctx, ConnectReq{
		Address:          srv.Addr(),
		Nickname:         "OpsAdmin",
		NoAudio:          true,
		AutoSubscribeAll: &autoSub,
		AutoReconnect:    &autoRec,
		DebugPackets:     &dbg,
	})
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	return app, conn.SessionID, ctx
}

func TestServiceOpsDisconnectedErrors(t *testing.T) {
	app, err := NewApp(AppOptions{ConfigDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = app.Close() }()
	ctx := context.Background()

	cases := []struct {
		name string
		fn   func() error
	}{
		{"SendChatClosed", func() error { _, err := app.Chat.SendChatClosed(ctx, SendChatClosedReq{TargetClientID: 20}); return err }},
		{"ListComplains", func() error { _, err := app.Connection.ListComplains(ctx, ListComplainsReq{}); return err }},
		{"AddComplain", func() error {
			_, err := app.Connection.AddComplain(ctx, AddComplainReq{TargetClientDBID: 200, Message: "hi"})
			return err
		}},
		{"DeleteComplain", func() error {
			_, err := app.Connection.DeleteComplain(ctx, DeleteComplainReq{TargetClientDBID: 200, FromClientDBID: 100})
			return err
		}},
		{"DeleteAllComplains", func() error {
			_, err := app.Connection.DeleteAllComplains(ctx, DeleteAllComplainsReq{TargetClientDBID: 200})
			return err
		}},
		{"ListTempPasswords", func() error {
			_, err := app.Connection.ListTempPasswords(ctx, ListTempPasswordsReq{})
			return err
		}},
		{"AddTempPassword", func() error {
			_, err := app.Connection.AddTempPassword(ctx, AddTempPasswordReq{Password: "pw1", DurationSec: 60})
			return err
		}},
		{"DeleteTempPassword", func() error {
			_, err := app.Connection.DeleteTempPassword(ctx, DeleteTempPasswordReq{Password: "pw1"})
			return err
		}},
		{"ViewServerLog", func() error {
			_, err := app.Connection.ViewServerLog(ctx, ViewServerLogReq{})
			return err
		}},
		{"DeleteAllBans", func() error {
			_, err := app.Connection.DeleteAllBans(ctx, DeleteAllBansReq{})
			return err
		}},
	}
	for _, tc := range cases {
		if err := tc.fn(); CodeOf(err) != ErrCodeNotConnected {
			t.Errorf("%s code = %q, want %q (err=%v)", tc.name, CodeOf(err), ErrCodeNotConnected, err)
		}
	}
}

func TestServiceOpsEndToEnd(t *testing.T) {
	srv := ts3mock.Start(t)
	defer srv.Close()
	var logBuf bytes.Buffer
	app, sid, ctx := connectOpsApp(t, srv, true, &logBuf)

	// ts3mock emits enterPeer (Alice) immediately after enterSelf; because connectOpsApp
	// disables AutoSubscribeAll, wait briefly until Alice is populated in Book.
	deadline := time.Now().Add(2 * time.Second)
	for {
		if _, err := app.Channel.GetClient(ctx, GetClientReq{SessionID: sid, ClientName: "Alice"}); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for peer Alice to enter Book")
		}
		time.Sleep(10 * time.Millisecond)
	}

	// 1. Chat closed.
	if _, err := app.Chat.SendChatClosed(ctx, SendChatClosedReq{SessionID: sid}); CodeOf(err) != ErrCodeInvalidArgument {
		t.Fatalf("expected INVALID_ARGUMENT, got %v", err)
	}
	if _, err := app.Chat.SendChatClosed(ctx, SendChatClosedReq{SessionID: sid, TargetClientName: "Nobody"}); CodeOf(err) != ErrCodeNotFound {
		t.Fatalf("expected NOT_FOUND for unknown peer, got %v", err)
	}
	if _, err := app.Chat.SendChatClosed(ctx, SendChatClosedReq{SessionID: sid, TargetClientID: 999}); CodeOf(err) != ErrCodeNotFound {
		t.Fatalf("expected NOT_FOUND for missing client ID, got %v", err)
	}
	if _, err := app.Chat.SendChatClosed(ctx, SendChatClosedReq{SessionID: sid, TargetClientName: "Alice"}); err != nil {
		t.Fatalf("SendChatClosed: %v", err)
	}
	if id, uid := srv.LastChatClosed(); id != 20 || uid != "aliceUID123=" {
		t.Fatalf("unexpected LastChatClosed: id=%d uid=%q", id, uid)
	}

	// 2. Complaints.
	if _, err := app.Connection.AddComplain(ctx, AddComplainReq{SessionID: sid, TargetClientDBID: 0, Message: "x"}); CodeOf(err) != ErrCodeInvalidArgument {
		t.Fatalf("expected INVALID_ARGUMENT, got %v", err)
	}
	if _, err := app.Connection.AddComplain(ctx, AddComplainReq{SessionID: sid, TargetClientDBID: 200, Message: " "}); CodeOf(err) != ErrCodeInvalidArgument {
		t.Fatalf("expected INVALID_ARGUMENT for blank message, got %v", err)
	}
	if _, err := app.Connection.DeleteComplain(ctx, DeleteComplainReq{SessionID: sid, TargetClientDBID: 200}); CodeOf(err) != ErrCodeInvalidArgument {
		t.Fatalf("expected INVALID_ARGUMENT for missing fromClientDbId, got %v", err)
	}
	if _, err := app.Connection.DeleteAllComplains(ctx, DeleteAllComplainsReq{SessionID: sid}); CodeOf(err) != ErrCodeInvalidArgument {
		t.Fatalf("expected INVALID_ARGUMENT for missing targetClientDbId, got %v", err)
	}

	empty, err := app.Connection.ListComplains(ctx, ListComplainsReq{SessionID: sid})
	if err != nil || len(empty.Complains) != 0 {
		t.Fatalf("expected empty complains, got %+v err=%v", empty, err)
	}
	if _, err := app.Connection.AddComplain(ctx, AddComplainReq{SessionID: sid, TargetClientDBID: 200, Message: "Mic spam"}); err != nil {
		t.Fatalf("AddComplain 1: %v", err)
	}
	if _, err := app.Connection.AddComplain(ctx, AddComplainReq{SessionID: sid, TargetClientDBID: 300, Message: "Off topic"}); err != nil {
		t.Fatalf("AddComplain 2: %v", err)
	}
	list, err := app.Connection.ListComplains(ctx, ListComplainsReq{SessionID: sid})
	if err != nil || len(list.Complains) != 2 || list.Complains[0].Message != "Mic spam" {
		t.Fatalf("unexpected ListComplains: %+v err=%v", list, err)
	}
	if _, err := app.Connection.DeleteComplain(ctx, DeleteComplainReq{SessionID: sid, TargetClientDBID: 200, FromClientDBID: 100}); err != nil {
		t.Fatalf("DeleteComplain: %v", err)
	}
	if _, err := app.Connection.DeleteAllComplains(ctx, DeleteAllComplainsReq{SessionID: sid, TargetClientDBID: 300}); err != nil {
		t.Fatalf("DeleteAllComplains: %v", err)
	}

	// 3. Temporary server passwords (targetChannelPassword masked in DTO + redacted in logs/errors).
	const secretPW = "SvcSecretTempPW!77"
	const secretChanPW = "SvcChanSecret!88"
	if _, err := app.Connection.AddTempPassword(ctx, AddTempPasswordReq{SessionID: sid, Password: "", DurationSec: 60}); CodeOf(err) != ErrCodeInvalidArgument {
		t.Fatalf("expected INVALID_ARGUMENT for empty password, got %v", err)
	}
	if _, err := app.Connection.AddTempPassword(ctx, AddTempPasswordReq{SessionID: sid, Password: "x", DurationSec: client.MaxTempPasswordDurationSec + 1}); CodeOf(err) != ErrCodeInvalidArgument {
		t.Fatalf("expected INVALID_ARGUMENT for excessive duration, got %v", err)
	}
	if _, err := app.Connection.AddTempPassword(ctx, AddTempPasswordReq{SessionID: sid, Password: "x", DurationSec: 60, TargetChannelPassword: "cpw"}); CodeOf(err) != ErrCodeInvalidArgument {
		t.Fatalf("expected INVALID_ARGUMENT for tcpw without tcid, got %v", err)
	}
	if _, err := app.Connection.DeleteTempPassword(ctx, DeleteTempPasswordReq{SessionID: sid, Password: " "}); CodeOf(err) != ErrCodeInvalidArgument {
		t.Fatalf("expected INVALID_ARGUMENT for blank password, got %v", err)
	}

	if _, err := app.Connection.AddTempPassword(ctx, AddTempPasswordReq{
		SessionID:             sid,
		Password:              secretPW,
		Description:           "Event pass",
		DurationSec:           1800,
		TargetChannelID:       3,
		TargetChannelPassword: secretChanPW,
	}); err != nil {
		t.Fatalf("AddTempPassword: %v", err)
	}
	pws, err := app.Connection.ListTempPasswords(ctx, ListTempPasswordsReq{SessionID: sid})
	if err != nil || len(pws.Passwords) != 1 {
		t.Fatalf("unexpected ListTempPasswords: %+v err=%v", pws, err)
	}
	tp := pws.Passwords[0]
	if tp.Password != secretPW || !tp.HasTargetChannelPassword || tp.TargetChannelID != 3 || tp.Description != "Event pass" {
		t.Fatalf("unexpected TempPasswordEntryDTO: %+v", tp)
	}
	rawJSON, err := json.Marshal(pws)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	if strings.Contains(string(rawJSON), secretChanPW) {
		t.Fatalf("ListTempPasswords JSON leaked targetChannelPassword: %s", rawJSON)
	}
	if _, err := app.Connection.DeleteTempPassword(ctx, DeleteTempPasswordReq{SessionID: sid, Password: tp.Password}); err != nil {
		t.Fatalf("DeleteTempPassword: %v", err)
	}

	// Verify permission denied + flood + secret error redaction mapping.
	srv.InjectOpsError("servertemppasswordadd", protocol.ErrClientIsFlooding, "leaked "+secretPW, "retry in 500 ms")
	_, err = app.Connection.AddTempPassword(ctx, AddTempPasswordReq{SessionID: sid, Password: secretPW, DurationSec: 60})
	var se *Error
	if !errors.As(err, &se) || se.Code != ErrCodeTS3Flooding || se.RetryAfterMs != 500 {
		t.Fatalf("expected TS3_FLOODING with 500ms hint, got %v", err)
	}
	if strings.Contains(err.Error(), secretPW) {
		t.Fatalf("service error leaked password: %q", err.Error())
	}
	srv.ClearOpsErrors()

	// 4. Server log viewer.
	if _, err := app.Connection.ViewServerLog(ctx, ViewServerLogReq{SessionID: sid, Lines: client.MaxServerLogLines + 1}); CodeOf(err) != ErrCodeInvalidArgument {
		t.Fatalf("expected INVALID_ARGUMENT for lines > 100, got %v", err)
	}
	srv.SeedServerLogs(false, "boot ok", "client joined", "channel created")
	logResp, err := app.Connection.ViewServerLog(ctx, ViewServerLogReq{SessionID: sid, Lines: 2})
	if err != nil || len(logResp.Entries) != 2 || logResp.Entries[0].Line != "boot ok" || logResp.FileSize != 3 || logResp.LastPos != 2 {
		t.Fatalf("unexpected ViewServerLog: %+v err=%v", logResp, err)
	}
	srv.InjectPermissionDenied("logview")
	if _, err := app.Connection.ViewServerLog(ctx, ViewServerLogReq{SessionID: sid}); CodeOf(err) != ErrCodeTS3PermissionDenied {
		t.Fatalf("expected TS3_PERMISSION_DENIED on logview, got %v", err)
	}

	// 5. DeleteAllBans.
	if _, err := app.Connection.AddBan(ctx, AddBanReq{SessionID: sid, UID: "u1=", Reason: "r1"}); err != nil {
		t.Fatalf("AddBan: %v", err)
	}
	if _, err := app.Connection.DeleteAllBans(ctx, DeleteAllBansReq{SessionID: sid}); err != nil {
		t.Fatalf("DeleteAllBans: %v", err)
	}
	bans, err := app.Connection.ListBans(ctx, ListBansReq{SessionID: sid})
	if err != nil || len(bans.Bans) != 0 {
		t.Fatalf("expected empty bans after DeleteAllBans, got %+v err=%v", bans, err)
	}

	// 6. Debug log output must never contain temporary passwords.
	logs := logBuf.String()
	if strings.Contains(logs, secretPW) || strings.Contains(logs, secretChanPW) {
		t.Fatalf("service debug log exposed secret password:\n%s", logs)
	}

	// 7. Context canceled.
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := app.Connection.ListTempPasswords(canceled, ListTempPasswordsReq{SessionID: sid}); CodeOf(err) != ErrCodeCanceled {
		t.Fatalf("expected CANCELED, got %v", err)
	}
}
