//go:build live

package service

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

// TestLiveOfflineInbox never consults saved profiles or .env files. The default
// probe lists headers only. Writes require an explicit second opt-in, and are
// restricted to a unique self-addressed message on this disposable identity.
func TestLiveOfflineInbox(t *testing.T) {
	addr, nick := strings.TrimSpace(os.Getenv("TS3_TEST_ADDR")), strings.TrimSpace(os.Getenv("TS3_TEST_NICK"))
	if addr == "" || nick == "" {
		t.Skip("TS3_TEST_ADDR and TS3_TEST_NICK required")
	}
	app, err := NewApp(AppOptions{ConfigDir: testIdentityDir(t), DisableCapture: true, DisablePlayback: true})
	checkOfflineLive(t, "init", err)
	defer app.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	off := false
	password := os.Getenv("TS3_TEST_PASSWORD")
	conn, err := app.Connection.Connect(ctx, ConnectReq{
		Address: addr, Nickname: nick, ServerPassword: &password, NoAudio: true,
		AutoReconnect: &off, AutoSubscribeAll: &off, DebugPackets: &off,
	})
	checkOfflineLive(t, "connect", err)
	list := ListOfflineMessagesReq{SessionID: conn.SessionID}
	before, err := app.Chat.ListOfflineMessages(ctx, list)
	checkOfflineLive(t, "list", err)
	if os.Getenv("WESPEAK_TEST_SELF_MESSAGE") != "1" {
		return
	}
	uid := conn.Identity.UID
	if uid == "" || conn.SessionID == "" {
		t.Fatal("missing local session identity")
	}
	previous := make(map[uint32]bool)
	for _, row := range before.Messages {
		previous[row.ID] = true
	}
	req := SendOfflineMessageReq{
		SessionID: conn.SessionID, TargetUID: uid, Subject: "WeSpeak-" + rand.Text(), Message: "self-test " + rand.Text(),
	}
	_, err = app.Chat.SendOfflineMessage(ctx, req)
	checkOfflineLive(t, "send to self", err)
	after, err := app.Chat.ListOfflineMessages(ctx, list)
	checkOfflineLive(t, "list after send", err)
	var id uint32
	for _, row := range after.Messages {
		if row.ID != 0 && !previous[row.ID] && row.SenderUID == uid && row.Subject == req.Subject {
			if id != 0 {
				t.Fatal("ambiguous result; no message selected for mutation")
			}
			id = row.ID
		}
	}
	if id == 0 {
		t.Fatal("could not identify unique new self message; no message selected for mutation")
	}
	item := OfflineMessageReq{SessionID: conn.SessionID, ID: id}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		_, err := app.Chat.DeleteOfflineMessage(cleanup, item)
		checkOfflineLive(t, "delete self-test", err)
		left, err := app.Chat.ListOfflineMessages(cleanup, list)
		checkOfflineLive(t, "verify cleanup", err)
		for _, row := range left.Messages {
			if row.ID == id {
				t.Fatal("self-test message still present")
			}
		}
	}()
	got, err := app.Chat.GetOfflineMessage(ctx, item)
	checkOfflineLive(t, "read self-test", err)
	if got.SenderUID != uid || got.Subject != req.Subject || got.Message != req.Message {
		t.Fatal("self-test content mismatch")
	}
	_, err = app.Chat.SetOfflineMessageRead(ctx, SetOfflineMessageReadReq{SessionID: conn.SessionID, ID: id, Read: true})
	checkOfflineLive(t, "mark self-test read", err)
	marked, err := app.Chat.ListOfflineMessages(ctx, list)
	checkOfflineLive(t, "verify read flag", err)
	for _, row := range marked.Messages {
		if row.ID == id && row.Read && row.SenderUID == uid && row.Subject == req.Subject {
			return
		}
	}
	t.Fatal("self-test read flag not set")
}

// Raw transport and server errors may contain the address or message contents.
func checkOfflineLive(t *testing.T, step string, err error) {
	t.Helper()
	if err == nil {
		return
	}
	var se *Error
	if errors.As(err, &se) {
		t.Fatalf("%s: %s (TS3 %d)", step, se.Code, se.TS3Code)
	}
	t.Fatalf("%s failed", step)
}
