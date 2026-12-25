package store

import (
	"testing"
	"time"

	"ts3client/internal/ts3mock"
	"ts3client/service"
)

func TestPrivilegeKeyLateResponses(t *testing.T) {
	srv := ts3mock.Start(t)
	defer srv.Close()
	srv.SetAskForPrivilegeKey(true, "VALID")
	app, err := service.NewApp(service.AppOptions{
		ConfigDir: t.TempDir(), DeviceManager: ts3mock.NewAudioDeviceManager(), AllowCustomLicenseRoot: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	resp, err := app.Connection.Connect(t.Context(), service.ConnectReq{
		Address: srv.Addr(), Nickname: "KeyTester", Ephemeral: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	st := NewAppStore(app)
	defer st.Shutdown()
	id := resp.SessionID
	st.ActiveSessionID = id
	sess := st.SessionByID(id)
	sess.State = service.ConnectionStateConnected
	sess.Server = resp.Server

	// Hold the response at the UI boundary so close/reopen ordering is deterministic.
	dispatch := make(chan func(), 4)
	st.Dispatch = func(f func()) { dispatch <- f }
	submit := func(key string) func() {
		t.Helper()
		st.OpenPrivilegeKeyModal(id, false)
		st.PrivilegeKeyModal.Token = key
		st.SubmitPrivilegeKeyModal()
		if !st.PrivilegeKeyModal.Submitting {
			t.Fatal("request did not start")
		}
		select {
		case f := <-dispatch:
			return f
		case <-time.After(4 * time.Second):
			t.Fatal("missing redemption callback")
			return nil
		}
	}

	for _, key := range []string{"INVALID", "VALID"} {
		complete := submit(key)
		st.ClosePrivilegeKeyModal()
		if st.PrivilegeKeyModal != (PrivilegeKeyModalState{}) {
			t.Fatal("closing retained sensitive input")
		}
		st.OpenPrivilegeKeyModal(id, false)
		st.PrivilegeKeyModal.Token = "new draft"
		st.SubmitPrivilegeKeyModal()
		if st.PrivilegeKeyModal.Submitting {
			t.Fatal("reopening allowed a second in-flight request")
		}
		complete()
		m := st.PrivilegeKeyModal
		if !m.Open || m.Token != "new draft" || m.Error != "" || st.PrivilegeKeyPending() {
			t.Fatal("late acknowledgment mutated a newer dialog")
		}
		if sess.Server.AskForPrivilegekey != (key == "INVALID") {
			t.Fatal("server hint does not reflect actual redemption outcome")
		}
	}
	if len(st.PendingToasts) != 0 || len(sess.ActivityFeed) != 1 {
		t.Fatal("expected one successful redemption in activity and no stale toasts")
	}

	// Reconnects can reuse the session ID, even while queued responses still exist.
	previous := submit("INVALID")
	st.ApplyEvent(service.Event{
		Name: service.EventReconnecting, SessionID: id,
		Payload: service.ReconnectingEvent{SessionID: id, Attempt: 1},
	})
	if st.PrivilegeKeyModal != (PrivilegeKeyModalState{}) {
		t.Fatal("disconnect retained the key")
	}
	sess.State = service.ConnectionStateConnected
	current := submit("VALID")
	previous()
	if !st.PrivilegeKeyModal.Submitting || st.PrivilegeKeyModal.Error != "" {
		t.Fatal("previous connection altered pending redemption")
	}
	current()
	if st.PrivilegeKeyModal.Open || len(st.PendingToasts) != 1 || st.PendingToasts[0].Type != "success" {
		t.Fatal("new redemption did not complete normally")
	}

	st.OpenPrivilegeKeyModal(id, false)
	st.PrivilegeKeyModal.Token = "unsubmitted"
	st.SessionByID("other")
	st.SelectSessionTab("other")
	st.SubmitPrivilegeKeyModal()
	if st.PrivilegeKeyModal != (PrivilegeKeyModalState{}) {
		t.Fatal("switched tab retained a key intended for another server")
	}
}
