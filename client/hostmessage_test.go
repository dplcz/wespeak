package client_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"ts3client/client"
	"ts3client/internal/crypto"
	"ts3client/internal/ts3mock"
	"ts3client/protocol"
)

func TestHostMessageModalQuitAndNonQuitModes(t *testing.T) {
	srv := ts3mock.Start(t)
	defer srv.Close()

	srv.SetServerState(func(r *ts3mock.ServerEditRecord) {
		r.Name = "Quit Gate"
		r.HostMessage = "Server is closed for maintenance"
		r.HostMsgMode = int(protocol.HostMessageModeModalquit)
		r.BannerURL = "https://example.org/banner"
		r.BannerGfxURL = "https://cdn.example.org/banner.png"
		r.BannerGfxInterval = 60
		r.BannerMode = int(protocol.HostBannerModeAdjustKeepAspect)
		r.ButtonTooltip = "Website"
		r.ButtonURL = "https://example.org/"
		r.ButtonGfxURL = "https://cdn.example.org/btn.png"
	})

	id, err := crypto.GenerateIdentity(0)
	if err != nil {
		t.Fatal(err)
	}
	c, err := client.New(client.Config{
		Address:                srv.Addr(),
		Identity:               id,
		Nickname:               "QuitTester",
		AllowCustomLicenseRoot: true,
		Reconnect: client.ReconnectConfig{Enabled: protocol.Ptr(true), InitialBackoff: 10 * time.Millisecond, MaxBackoff: 20 * time.Millisecond},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err = c.Connect(ctx)
	var quitErr *client.HostMessageQuitError
	if !errors.As(err, &quitErr) {
		t.Fatalf("expected *client.HostMessageQuitError, got %v", err)
	}
	if quitErr.ServerName != "Quit Gate" || quitErr.HostMessage != "Server is closed for maintenance" {
		t.Fatalf("unexpected quitErr: %+v", quitErr)
	}
	if c.State() != client.StateDisconnected {
		t.Fatalf("expected StateDisconnected after modalquit, got %v", c.State())
	}

	// Switch server to modal mode and verify normal connection + Banner/Button sync.
	srv.SetServerState(func(r *ts3mock.ServerEditRecord) {
		r.HostMessage = "Welcome aboard"
		r.HostMsgMode = int(protocol.HostMessageModeModal)
	})
	c2, err := client.New(client.Config{
		Address:                srv.Addr(),
		Identity:               id,
		Nickname:               "ModalTester",
		AllowCustomLicenseRoot: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer c2.Close()

	if err := c2.Connect(ctx); err != nil {
		t.Fatalf("Connect(modal): %v", err)
	}
	gotSrv := c2.Server()
	if gotSrv.HostmessageMode != protocol.HostMessageModeModal || gotSrv.Hostmessage != "Welcome aboard" {
		t.Fatalf("unexpected hostmessage state: mode=%v msg=%q", gotSrv.HostmessageMode, gotSrv.Hostmessage)
	}
	if gotSrv.HostbannerUrl != "https://example.org/banner" ||
		gotSrv.HostbannerGfxUrl != "https://cdn.example.org/banner.png" ||
		gotSrv.HostbannerGfxInterval != 60*time.Second ||
		gotSrv.HostbannerMode != protocol.HostBannerModeAdjustKeepAspect ||
		gotSrv.HostbuttonTooltip != "Website" ||
		gotSrv.HostbuttonUrl != "https://example.org/" ||
		gotSrv.HostbuttonGfxUrl != "https://cdn.example.org/btn.png" {
		t.Fatalf("unexpected banner/button fields from initserver: %+v", gotSrv)
	}

	// Editing hostmessage_mode to modalquit mid-session must NOT disconnect the admin.
	newMode := protocol.HostMessageModeModalquit
	newBanner := "https://example.org/updated"
	if err := c2.EditServer(ctx, client.ServerEditParams{
		HostMessageMode: &newMode,
		HostBannerURL:   &newBanner,
	}); err != nil {
		t.Fatalf("EditServer: %v", err)
	}
	if c2.State() != client.StateConnected {
		t.Fatalf("mid-session serveredit to modalquit must not disconnect, got state=%v", c2.State())
	}
	if c2.Server().HostbannerUrl != newBanner {
		t.Fatalf("expected updated HostbannerUrl=%q, got %q", newBanner, c2.Server().HostbannerUrl)
	}
}

func TestHostMessageModalQuitOnReconnectStopsLoop(t *testing.T) {
	srv := ts3mock.Start(t)
	defer srv.Close()

	id, err := crypto.GenerateIdentity(0)
	if err != nil {
		t.Fatal(err)
	}
	c, err := client.New(client.Config{
		Address:                srv.Addr(),
		Identity:               id,
		Nickname:               "ReconnectQuitTester",
		AllowCustomLicenseRoot: true,
		Reconnect: client.ReconnectConfig{
			Enabled:        protocol.Ptr(true),
			InitialBackoff: 10 * time.Millisecond,
			MaxBackoff:     20 * time.Millisecond,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	events, unsub := c.Subscribe(64)
	defer unsub()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := c.Connect(ctx); err != nil {
		t.Fatalf("Connect: %v", err)
	}

	// Enable modalquit on the server before triggering a reconnect.
	srv.SetServerState(func(r *ts3mock.ServerEditRecord) {
		r.Name = "Lockdown"
		r.HostMessage = "Access disabled"
		r.HostMsgMode = int(protocol.HostMessageModeModalquit)
	})
	c.TriggerNetworkReconnect()

	deadline := time.After(4 * time.Second)
	for {
		select {
		case ev := <-events:
			if d, ok := ev.(client.DisconnectedEvent); ok && d.HostMessageQuit {
				if d.WillReconnect {
					t.Fatalf("modalquit must not schedule reconnect: %+v", d)
				}
				if d.ServerName != "Lockdown" || d.ReasonMessage != "Access disabled" {
					t.Fatalf("unexpected DisconnectedEvent: %+v", d)
				}
				return
			}
		case <-deadline:
			t.Fatalf("timed out waiting for DisconnectedEvent with HostMessageQuit=true (state=%v)", c.State())
		}
	}
}
