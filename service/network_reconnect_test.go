package service

import (
	"context"
	"testing"
	"time"

	"ts3client/internal/ts3mock"
)

func TestNotifyNetworkChangedTriggersFastReconnect(t *testing.T) {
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

	// Offline call is a safe no-op.
	app.NotifyNetworkChanged()

	evCh, unsub := app.Subscribe(64)
	defer unsub()

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	autoRec := true
	resp, err := app.Connection.Connect(ctx, ConnectReq{
		Address:       srv.Addr(),
		Nickname:      "NetSwitch",
		Ephemeral:     true,
		AutoReconnect: &autoRec,
	})
	if err != nil {
		t.Fatalf("Connect failed: %v", err)
	}

	// Drain initial events.
	drain := true
	for drain {
		select {
		case <-evCh:
		default:
			drain = false
		}
	}

	start := time.Now()
	app.NotifyNetworkChanged()

	var sawDisc, sawReconn, sawReady bool
	deadline := time.After(5 * time.Second)
	for !sawReady {
		select {
		case ev := <-evCh:
			switch ev.Name {
			case EventDisconnected:
				p, ok := ev.Payload.(DisconnectedEvent)
				if ok && !p.Voluntary && p.WillReconnect {
					sawDisc = true
				}
			case EventReconnecting:
				sawReconn = true
			case EventReady:
				p, ok := ev.Payload.(ReadyEvent)
				if ok && p.Reconnected && p.SessionID == resp.SessionID {
					sawReady = true
				}
			}
		case <-deadline:
			t.Fatalf("timed out waiting for fast reconnect (disc=%v reconn=%v ready=%v)", sawDisc, sawReconn, sawReady)
		}
	}
	if !sawDisc || !sawReconn {
		t.Fatalf("expected Disconnected(WillReconnect) and Reconnecting events, got disc=%v reconn=%v", sawDisc, sawReconn)
	}
	if elapsed := time.Since(start); elapsed > 4*time.Second {
		t.Fatalf("expected fast reconnect well before keepalive timeout, took %v", elapsed)
	}

	// After voluntary disconnect, NotifyNetworkChanged must stay a no-op.
	if _, err := app.Connection.Disconnect(ctx, DisconnectReq{SessionID: resp.SessionID, Reason: "leaving"}); err != nil {
		t.Fatalf("Disconnect failed: %v", err)
	}
	app.NotifyNetworkChanged()
	time.Sleep(150 * time.Millisecond)
	st, err := app.Connection.GetState(ctx, GetStateReq{})
	if err != nil || st.Connected || st.State != ConnectionStateDisconnected {
		t.Fatalf("expected disconnected state after NotifyNetworkChanged post-Disconnect, got %+v err=%v", st, err)
	}
}
