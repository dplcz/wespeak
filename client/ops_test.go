package client_test

import (
	"bytes"
	"context"
	"errors"
	"log"
	"strings"
	"testing"
	"time"

	"ts3client/client"
	"ts3client/internal/crypto"
	"ts3client/internal/ts3mock"
	"ts3client/protocol"
)

func connectMockClientWithLogger(t *testing.T, srv *ts3mock.Server, debug bool, buf *bytes.Buffer) (*client.Client, context.Context) {
	t.Helper()
	id, err := crypto.GenerateIdentity(0)
	if err != nil {
		t.Fatal(err)
	}
	c, err := client.New(client.Config{
		Address:                srv.Addr(),
		Identity:               id,
		Nickname:               "OpsBot",
		DebugPackets:           debug,
		Logger:                 log.New(buf, "", 0),
		AllowCustomLicenseRoot: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	if err := c.Connect(ctx); err != nil {
		cancel()
		_ = c.Close()
		t.Fatalf("Connect: %v", err)
	}
	t.Cleanup(func() {
		cancel()
		_ = c.Close()
	})
	return c, ctx
}

func TestClientOpsNotConnectedAndClosed(t *testing.T) {
	id, err := crypto.GenerateIdentity(0)
	if err != nil {
		t.Fatal(err)
	}
	c, err := client.New(client.Config{Address: "127.0.0.1:9987", Identity: id})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	checks := []struct {
		name string
		fn   func() error
	}{
		{"SendChatClosed", func() error { return c.SendChatClosed(ctx, 20) }},
		{"ListComplains", func() error { _, err := c.ListComplains(ctx, 0); return err }},
		{"AddComplain", func() error { return c.AddComplain(ctx, 200, "spam") }},
		{"DeleteComplain", func() error { return c.DeleteComplain(ctx, 200, 100) }},
		{"DeleteAllComplains", func() error { return c.DeleteAllComplains(ctx, 200) }},
		{"ListTempPasswords", func() error { _, err := c.ListTempPasswords(ctx); return err }},
		{"AddTempPassword", func() error {
			return c.AddTempPassword(ctx, client.TempPasswordAddParams{Password: "pw1", DurationSec: 60})
		}},
		{"DeleteTempPassword", func() error { return c.DeleteTempPassword(ctx, "pw1") }},
		{"ViewServerLog", func() error { _, err := c.ViewServerLog(ctx, client.ServerLogQuery{}); return err }},
		{"DeleteAllBans", func() error { return c.DeleteAllBans(ctx) }},
	}
	for _, tc := range checks {
		if err := tc.fn(); !errors.Is(err, client.ErrNotConnected) {
			t.Errorf("%s when disconnected = %v, want ErrNotConnected", tc.name, err)
		}
	}

	_ = c.Close()
	if _, err := c.ListComplains(ctx, 0); !errors.Is(err, client.ErrClientClosed) {
		t.Errorf("ListComplains after Close = %v, want ErrClientClosed", err)
	}
}

func TestClientOpsChatClosed(t *testing.T) {
	srv := ts3mock.Start(t)
	defer srv.Close()
	c, ctx, _ := connectMockClient(t, srv)

	if err := c.SendChatClosed(ctx, 0); err == nil {
		t.Fatal("expected error for client ID 0")
	}
	if err := c.SendChatClosed(ctx, 999); !errors.Is(err, client.ErrChatTargetNotFound) {
		t.Fatalf("expected ErrChatTargetNotFound, got %v", err)
	}
	if err := c.SendChatClosed(ctx, 20); err != nil {
		t.Fatalf("SendChatClosed: %v", err)
	}
	if id, uid := srv.LastChatClosed(); id != 20 || uid != "aliceUID123=" {
		t.Fatalf("unexpected LastChatClosed: id=%d uid=%q", id, uid)
	}

	srv.InjectPermissionDenied("clientchatclosed")
	if err := c.SendChatClosed(ctx, 20); !errors.Is(err, protocol.ErrPermissionsClientInsufficient) {
		t.Fatalf("expected permission denied, got %v", err)
	}
}

func TestClientOpsComplains(t *testing.T) {
	srv := ts3mock.Start(t)
	defer srv.Close()
	c, ctx, _ := connectMockClient(t, srv)

	// Empty list normalizes ErrDatabaseEmptyResult -> empty slice, nil err.
	if list, err := c.ListComplains(ctx, 0); err != nil || len(list) != 0 {
		t.Fatalf("expected empty complains, got len=%d err=%v", len(list), err)
	}

	// Validation errors.
	if err := c.AddComplain(ctx, 0, "msg"); err == nil {
		t.Fatal("expected error for zero target DBID")
	}
	if err := c.AddComplain(ctx, 200, "   "); err == nil {
		t.Fatal("expected error for blank message")
	}
	if err := c.AddComplain(ctx, 200, "bad\x00msg"); err == nil {
		t.Fatal("expected error for NUL byte")
	}
	if err := c.AddComplain(ctx, 200, strings.Repeat("a", 513)); err == nil {
		t.Fatal("expected error for oversized message")
	}
	if err := c.DeleteComplain(ctx, 0, 100); err == nil {
		t.Fatal("expected error for zero target DBID")
	}
	if err := c.DeleteComplain(ctx, 200, 0); err == nil {
		t.Fatal("expected error for zero from DBID")
	}
	if err := c.DeleteAllComplains(ctx, 0); err == nil {
		t.Fatal("expected error for zero target DBID")
	}

	// Add multi-row complaints across two targets.
	if err := c.AddComplain(ctx, 200, "First issue"); err != nil {
		t.Fatalf("AddComplain 1: %v", err)
	}
	if err := c.AddComplain(ctx, 300, "Second issue"); err != nil {
		t.Fatalf("AddComplain 2: %v", err)
	}
	all, err := c.ListComplains(ctx, 0)
	if err != nil || len(all) != 2 {
		t.Fatalf("expected 2 complains, got %+v err=%v", all, err)
	}
	if all[0].TargetClientDbId != 200 || all[0].Message != "First issue" || all[0].FromClientDbId != 100 ||
		all[1].TargetClientDbId != 300 || all[1].Message != "Second issue" {
		t.Fatalf("unexpected complain rows: %+v", all)
	}
	filtered, err := c.ListComplains(ctx, 200)
	if err != nil || len(filtered) != 1 || filtered[0].TargetClientDbId != 200 {
		t.Fatalf("expected 1 filtered complain, got %+v err=%v", filtered, err)
	}

	// Delete one & confirm missing returns ErrDatabaseEmptyResult.
	if err := c.DeleteComplain(ctx, 200, 100); err != nil {
		t.Fatalf("DeleteComplain: %v", err)
	}
	if err := c.DeleteComplain(ctx, 200, 100); !errors.Is(err, protocol.ErrDatabaseEmptyResult) {
		t.Fatalf("expected ErrDatabaseEmptyResult deleting missing complain, got %v", err)
	}
	if err := c.DeleteAllComplains(ctx, 300); err != nil {
		t.Fatalf("DeleteAllComplains: %v", err)
	}
	if list, err := c.ListComplains(ctx, 0); err != nil || len(list) != 0 {
		t.Fatalf("expected empty list after deletes, got %+v err=%v", list, err)
	}

	// Permission denied and flood error mapping.
	srv.InjectPermissionDenied("complainlist")
	if _, err := c.ListComplains(ctx, 0); !errors.Is(err, protocol.ErrPermissionsClientInsufficient) {
		t.Fatalf("expected permission denied, got %v", err)
	}
	srv.InjectPermissionDenied("")
	srv.InjectFlood("complainadd", 1, "you may retry in 2 seconds")
	err = c.AddComplain(ctx, 200, "flooded")
	var tsErr *protocol.TS3Error
	if !errors.As(err, &tsErr) || tsErr.Code != protocol.ErrClientIsFlooding {
		t.Fatalf("expected ErrClientIsFlooding, got %v", err)
	}
	if retry, ok := tsErr.FloodRetryAfter(); !ok || retry != 2*time.Second {
		t.Fatalf("unexpected FloodRetryAfter: %v ok=%v", retry, ok)
	}
}

func TestClientOpsTempPasswordsAndRedaction(t *testing.T) {
	srv := ts3mock.Start(t)
	defer srv.Close()
	var logBuf bytes.Buffer
	c, ctx := connectMockClientWithLogger(t, srv, true, &logBuf)

	const secretPW = "UltraSecretTempPW!99"
	const secretChanPW = "ChannelSecret!42"

	// Validation.
	invalid := []client.TempPasswordAddParams{
		{Password: "", DurationSec: 60},
		{Password: "   ", DurationSec: 60},
		{Password: "bad\npw", DurationSec: 60},
		{Password: "pw", DurationSec: 0},
		{Password: "pw", DurationSec: -5},
		{Password: "pw", DurationSec: client.MaxTempPasswordDurationSec + 1},
		{Password: "pw", DurationSec: 60, Description: "line1\nline2"},
		{Password: "pw", DurationSec: 60, TargetChannelPassword: "cpw"},
		{Password: "pw", DurationSec: 60, TargetChannelID: 2, TargetChannelPassword: "cpw\r"},
	}
	for i, tc := range invalid {
		if err := c.AddTempPassword(ctx, tc); err == nil {
			t.Errorf("invalid AddTempPassword case %d unexpectedly succeeded", i)
		}
	}
	if err := c.DeleteTempPassword(ctx, ""); err == nil {
		t.Fatal("expected error for empty password on DeleteTempPassword")
	}

	// Empty list.
	if list, err := c.ListTempPasswords(ctx); err != nil || len(list) != 0 {
		t.Fatalf("expected empty temp password list, got %+v err=%v", list, err)
	}

	// Add two entries, list multi-row, delete one.
	if err := c.AddTempPassword(ctx, client.TempPasswordAddParams{
		Password:              secretPW,
		Description:           "Raid guest",
		DurationSec:           3600,
		TargetChannelID:       3,
		TargetChannelPassword: secretChanPW,
	}); err != nil {
		t.Fatalf("AddTempPassword 1: %v", err)
	}
	if err := c.AddTempPassword(ctx, client.TempPasswordAddParams{
		Password:    "GuestPW2",
		Description: "Lobby guest",
		DurationSec: 600,
	}); err != nil {
		t.Fatalf("AddTempPassword 2: %v", err)
	}
	list, err := c.ListTempPasswords(ctx)
	if err != nil || len(list) != 2 {
		t.Fatalf("expected 2 temp passwords, got %+v err=%v", list, err)
	}
	if list[0].PasswordClear != secretPW || list[0].TargetChannelId != 3 || list[0].TargetChannelPassword != secretChanPW || list[0].End <= list[0].Start {
		t.Fatalf("unexpected first temp password entry: %+v", list[0])
	}
	if list[1].PasswordClear != "GuestPW2" || list[1].Description != "Lobby guest" {
		t.Fatalf("unexpected second temp password entry: %+v", list[1])
	}

	// Secret echo redaction on TS3 error (preserves error code and flood retry hint).
	srv.InjectOpsError("servertemppasswordadd", protocol.ErrPermissionsClientInsufficient, "bad "+secretPW, "tcpw="+secretChanPW)
	err = c.AddTempPassword(ctx, client.TempPasswordAddParams{Password: secretPW, DurationSec: 60})
	if !errors.Is(err, protocol.ErrPermissionsClientInsufficient) {
		t.Fatalf("expected ErrPermissionsClientInsufficient, got %v", err)
	}
	if strings.Contains(err.Error(), secretPW) || strings.Contains(err.Error(), secretChanPW) {
		t.Fatalf("AddTempPassword error leaked raw password: %q", err.Error())
	}
	srv.InjectOpsError("servertemppassworddel", protocol.ErrClientIsFlooding, "echo "+secretPW, "you may retry in 2 seconds")
	err = c.DeleteTempPassword(ctx, secretPW)
	var tsErr *protocol.TS3Error
	if !errors.As(err, &tsErr) || tsErr.Code != protocol.ErrClientIsFlooding {
		t.Fatalf("expected ErrClientIsFlooding, got %v", err)
	}
	if strings.Contains(err.Error(), secretPW) {
		t.Fatalf("DeleteTempPassword error leaked raw password: %q", err.Error())
	}
	if retry, ok := tsErr.FloodRetryAfter(); !ok || retry != 2*time.Second {
		t.Fatalf("expected 2s retry hint after redaction, got %v ok=%v", retry, ok)
	}
	srv.ClearOpsErrors()

	if err := c.DeleteTempPassword(ctx, secretPW); err != nil {
		t.Fatalf("DeleteTempPassword: %v", err)
	}
	if err := c.DeleteTempPassword(ctx, secretPW); !errors.Is(err, protocol.ErrDatabaseEmptyResult) {
		t.Fatalf("expected ErrDatabaseEmptyResult deleting missing temp password, got %v", err)
	}

	// Verify DebugPackets log never leaked pw, pw_clear, or tcpw.
	logs := logBuf.String()
	if strings.Contains(logs, secretPW) || strings.Contains(logs, secretChanPW) || strings.Contains(logs, "GuestPW2") {
		t.Fatalf("DebugPackets logs exposed temporary password secret:\n%s", logs)
	}
	if !strings.Contains(logs, "notifyservertemppasswordlist [redacted]") {
		t.Fatalf("expected redacted notifyservertemppasswordlist in debug log, got:\n%s", logs)
	}
}

func TestClientOpsViewServerLogAndDeleteAllBans(t *testing.T) {
	srv := ts3mock.Start(t)
	defer srv.Close()
	c, ctx, _ := connectMockClient(t, srv)

	// Empty log.
	if res, err := c.ViewServerLog(ctx, client.ServerLogQuery{}); err != nil || len(res.Entries) != 0 {
		t.Fatalf("expected empty server log, got %+v err=%v", res, err)
	}
	if _, err := c.ViewServerLog(ctx, client.ServerLogQuery{Lines: client.MaxServerLogLines + 1}); err == nil {
		t.Fatal("expected error for lines > MaxServerLogLines")
	}

	srv.SeedServerLogs(false, "line 0", "line 1", "line 2", "line 3")
	srv.SeedServerLogs(true, "inst 0", "inst 1")

	pos := uint64(1)
	res, err := c.ViewServerLog(ctx, client.ServerLogQuery{Lines: 2, BeginPos: &pos})
	if err != nil || len(res.Entries) != 2 {
		t.Fatalf("ViewServerLog page: %+v err=%v", res, err)
	}
	if res.Entries[0].Log != "line 1" || res.Entries[1].Log != "line 2" || res.LastPos != 3 || res.FileSize != 4 {
		t.Fatalf("unexpected log page: %+v", res)
	}
	rev, err := c.ViewServerLog(ctx, client.ServerLogQuery{Lines: 2, Reverse: true})
	if err != nil || len(rev.Entries) != 2 || rev.Entries[0].Log != "line 3" || rev.Entries[1].Log != "line 2" {
		t.Fatalf("unexpected reverse log page: %+v err=%v", rev, err)
	}
	inst, err := c.ViewServerLog(ctx, client.ServerLogQuery{InstanceLog: true})
	if err != nil || len(inst.Entries) != 2 || inst.Entries[0].Log != "inst 0" || inst.FileSize != 2 {
		t.Fatalf("unexpected instance log page: %+v err=%v", inst, err)
	}
	if q := srv.LastLogQuery(); !strings.Contains(q, "lines=100") || !strings.Contains(q, "instance=true") {
		t.Fatalf("unexpected default lines / instance query flag: %q", q)
	}

	srv.InjectPermissionDenied("logview")
	if _, err := c.ViewServerLog(ctx, client.ServerLogQuery{}); !errors.Is(err, protocol.ErrPermissionsClientInsufficient) {
		t.Fatalf("expected permission denied on logview, got %v", err)
	}

	// DeleteAllBans.
	if err := c.AddBan(ctx, client.BanAddParams{UID: "ban1=", Reason: "r1"}); err != nil {
		t.Fatalf("AddBan 1: %v", err)
	}
	if err := c.AddBan(ctx, client.BanAddParams{UID: "ban2=", Reason: "r2"}); err != nil {
		t.Fatalf("AddBan 2: %v", err)
	}
	if err := c.DeleteAllBans(ctx); err != nil {
		t.Fatalf("DeleteAllBans: %v", err)
	}
	if bans, err := c.ListBans(ctx); err != nil || len(bans) != 0 {
		t.Fatalf("expected empty bans after DeleteAllBans, got %+v err=%v", bans, err)
	}
	srv.InjectPermissionDenied("bandelall")
	if err := c.DeleteAllBans(ctx); !errors.Is(err, protocol.ErrPermissionsClientInsufficient) {
		t.Fatalf("expected permission denied on bandelall, got %v", err)
	}
}

func TestClientOpsContextCancel(t *testing.T) {
	srv := ts3mock.Start(t)
	defer srv.Close()
	c, _, _ := connectMockClient(t, srv)

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.ListComplains(canceled, 0); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled for pre-canceled ListComplains, got %v", err)
	}

	srv.SetDropPackets(true)
	timeoutCtx, cancelTimeout := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancelTimeout()
	if _, err := c.ViewServerLog(timeoutCtx, client.ServerLogQuery{}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected context.DeadlineExceeded while server drops packets, got %v", err)
	}
}
