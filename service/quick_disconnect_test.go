package service

import (
	"context"
	"testing"
	"time"

	"ts3client/internal/ts3mock"
)

func TestQuickDisconnectSendsDisconnectAndKeepsAppReusable(t *testing.T) {
	srv := ts3mock.Start(t)
	defer srv.Close()

	mockAudio := ts3mock.NewAudioDeviceManager()
	app, err := NewApp(AppOptions{
		ConfigDir:              t.TempDir(),
		DeviceManager:          mockAudio,
		AllowCustomLicenseRoot: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()

	evCh, unsub := app.Subscribe(32)
	defer unsub()

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	// Offline QuickDisconnect is a safe no-op.
	if err := app.QuickDisconnect("app closed"); err != nil {
		t.Fatalf("offline QuickDisconnect failed: %v", err)
	}

	autoRec := false
	resp1, err := app.Connection.Connect(ctx, ConnectReq{
		Address:       srv.Addr(),
		Nickname:      "TaskSwipe1",
		Ephemeral:     true,
		AutoReconnect: &autoRec,
	})
	if err != nil {
		t.Fatalf("first Connect failed: %v", err)
	}
	if resp1.SessionID == "" {
		t.Fatal("expected non-empty sessionId")
	}

	start := time.Now()
	if err := app.QuickDisconnect("app closed"); err != nil {
		t.Fatalf("QuickDisconnect failed: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("QuickDisconnect took too long: %v", elapsed)
	}
	if !srv.DisconnectSeen() {
		t.Fatal("expected server to receive clientdisconnect command")
	}

	// Verify Voluntary DisconnectedEvent was emitted.
	sawDisc := false
	deadline := time.After(2 * time.Second)
	for !sawDisc {
		select {
		case ev := <-evCh:
			if ev.Name == EventDisconnected {
				p, ok := ev.Payload.(DisconnectedEvent)
				if !ok || !p.Voluntary || p.WillReconnect {
					t.Fatalf("unexpected DisconnectedEvent payload: %+v", ev.Payload)
				}
				sawDisc = true
			}
		case <-deadline:
			t.Fatal("timed out waiting for DisconnectedEvent after QuickDisconnect")
		}
	}

	stOff, err := app.Connection.GetState(ctx, GetStateReq{})
	if err != nil || stOff.Connected || stOff.State != ConnectionStateDisconnected {
		t.Fatalf("expected disconnected state after QuickDisconnect, got %+v err=%v", stOff, err)
	}

	// App must stay reusable if Android retains the cached process after task removal.
	resp2, err := app.Connection.Connect(ctx, ConnectReq{
		Address:       srv.Addr(),
		Nickname:      "TaskSwipe2",
		Ephemeral:     true,
		AutoReconnect: &autoRec,
	})
	if err != nil {
		t.Fatalf("second Connect after QuickDisconnect failed: %v", err)
	}
	if resp2.SessionID == "" || resp2.SessionID == resp1.SessionID {
		t.Fatalf("expected fresh sessionId after reconnect, got %q (prev %q)", resp2.SessionID, resp1.SessionID)
	}
}
