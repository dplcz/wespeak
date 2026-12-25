package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"ts3client/internal/ts3mock"
	"ts3client/protocol"
)

func TestConnectModalQuitReturnsStructuredServiceError(t *testing.T) {
	srv := ts3mock.Start(t)
	defer srv.Close()
	srv.SetServerState(func(r *ts3mock.ServerEditRecord) {
		r.Name = "Maintenance TS3"
		r.HostMessage = "Please rejoin later"
		r.HostMsgMode = int(protocol.HostMessageModeModalquit)
	})

	app, err := NewApp(AppOptions{
		ConfigDir:              t.TempDir(),
		DeviceManager:          ts3mock.NewAudioDeviceManager(),
		AllowCustomLicenseRoot: true,
	})
	if err != nil {
		t.Fatalf("NewApp: %v", err)
	}
	defer app.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err = app.Connection.Connect(ctx, ConnectReq{
		Address:  srv.Addr(),
		Nickname: "ServiceTester",
	})
	var se *Error
	if !errors.As(err, &se) {
		t.Fatalf("expected *service.Error, got %v", err)
	}
	if se.Code != ErrCodeHostMessageQuit {
		t.Fatalf("expected code %s, got %s", ErrCodeHostMessageQuit, se.Code)
	}
	if se.ServerName != "Maintenance TS3" || se.HostMessage != "Please rejoin later" {
		t.Fatalf("unexpected modalquit error payload: %+v", se)
	}
	st, stErr := app.Connection.GetState(ctx, GetStateReq{})
	if stErr != nil {
		t.Fatalf("GetState: %v", stErr)
	}
	if st.State != ConnectionStateDisconnected {
		t.Fatalf("expected disconnected after modalquit, got %s", st.State)
	}
}
