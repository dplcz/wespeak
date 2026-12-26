package store

import (
	"errors"
	"strings"
	"testing"
	"time"

	"ts3client/internal/ts3mock"
	"ts3client/service"
)

func newTestStoreForVLAN(t *testing.T) *AppStore {
	t.Helper()
	app, err := service.NewApp(service.AppOptions{
		ConfigDir:              t.TempDir(),
		DeviceManager:          ts3mock.NewAudioDeviceManager(),
		AllowCustomLicenseRoot: true,
	})
	if err != nil {
		t.Fatalf("NewApp: %v", err)
	}
	t.Cleanup(func() {
		_ = app.Close()
	})
	st := NewAppStore(app)
	st.Dispatch = func(fn func()) { fn() }
	t.Cleanup(st.Shutdown)
	return st
}

func TestVLANRiskConfirmationAndAutoEnable(t *testing.T) {
	st := newTestStoreForVLAN(t)

	// Default collapsed and unaccepted.
	if st.VLAN.Expanded {
		t.Fatal("expected VLAN panel collapsed by default")
	}
	if st.VLAN.Config.AcceptedRisk || st.VLAN.Config.AutoEnableOnVLANChannel {
		t.Fatalf("expected risk & auto-enable default false, got %+v", st.VLAN.Config)
	}

	// Turning on local VLAN switch before accepting risk opens confirmation dialog.
	st.SetVLANEnabled(true)
	if !st.VLAN.RiskDialogOpen {
		t.Fatal("expected risk dialog opened when enabling VLAN before risk acceptance")
	}

	// Confirming persists acceptance and auto-enable.
	st.ConfirmVLANRisk()
	deadline := time.Now().Add(3 * time.Second)
	for st.VLAN.Busy && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if !st.VLAN.Config.AcceptedRisk || !st.VLAN.Config.AutoEnableOnVLANChannel {
		t.Fatalf("expected acceptedRisk=true & autoEnable=true, got %+v", st.VLAN.Config)
	}
}

func TestVLANConfigActionsAndEventApplication(t *testing.T) {
	st := newTestStoreForVLAN(t)

	st.SetVLANAllowJumbo(true)
	deadline := time.Now().Add(3 * time.Second)
	for st.VLAN.Busy && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if !st.VLAN.Config.AllowJumbo {
		t.Fatal("expected AllowJumbo persisted true")
	}

	st.SaveVLANBroadcastPorts("27015,4445")
	deadline = time.Now().Add(3 * time.Second)
	for st.VLAN.Busy && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if st.VLAN.Config.BroadcastPorts != "4445,27015" {
		t.Fatalf("BroadcastPorts = %q, want 4445,27015", st.VLAN.Config.BroadcastPorts)
	}

	// Event updates state and queues toast on enable transition.
	st.ApplyVLANEvent(service.VLANStateChangedEvent{
		Status: service.VLANStatusResp{
			Supported:            true,
			Enabled:              true,
			CurrentChannelName:   "game_vlan",
			CurrentChannelIsVLAN: true,
			Notice:               "已进入 _vlan 频道“game_vlan”，虚拟局域网已启动。",
		},
	})
	defer st.stopVLANPolling()
	if !st.VLAN.Status.Enabled {
		t.Fatalf("expected status updated from event, got %+v", st.VLAN.Status)
	}
	if len(st.PendingToasts) == 0 {
		t.Fatal("expected toast queued on auto-enable transition")
	}
}

func TestStartVLANTUNRelaunchesElevatedWhenNotAdmin(t *testing.T) {
	// 1. User cancels UAC prompt -> keeps app open, clears Busy, shows friendly notice.
	st := newTestStoreForVLAN(t)
	done := make(chan struct{}, 4)
	st.Dispatch = func(fn func()) {
		fn()
		done <- struct{}{}
	}
	st.VLAN.Status = service.VLANStatusResp{
		Supported:    true,
		TUNSupported: true,
		TUNElevated:  false,
	}
	called := 0
	st.RelaunchElevated = func() error {
		called++
		return ErrElevationCancelled
	}

	st.StartVLANTUN()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for elevated relaunch cancel dispatch")
	}
	if called != 1 {
		t.Fatalf("expected RelaunchElevated called once, got %d", called)
	}
	if st.VLAN.Busy {
		t.Fatal("expected Busy=false after UAC cancellation")
	}
	if st.VLAN.LastError != "" {
		t.Fatalf("expected empty LastError on UAC cancellation, got %q", st.VLAN.LastError)
	}
	if !strings.Contains(st.VLAN.Notice, "取消") {
		t.Fatalf("expected friendly cancel notice, got %q", st.VLAN.Notice)
	}

	// 2. OS launch failure -> clears Busy and surfaces LastError.
	st.RelaunchElevated = func() error {
		called++
		return errors.New("shell execute denied")
	}
	st.StartVLANTUN()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for elevated relaunch error dispatch")
	}
	if called != 2 {
		t.Fatalf("expected RelaunchElevated called twice, got %d", called)
	}
	if st.VLAN.Busy {
		t.Fatal("expected Busy=false after relaunch failure")
	}
	if !strings.Contains(st.VLAN.LastError, "shell execute denied") {
		t.Fatalf("expected error detail in LastError, got %q", st.VLAN.LastError)
	}

	// 3. Successful UAC launch -> keeps Busy=true while graceful quit proceeds and sets notice.
	st.RelaunchElevated = func() error {
		called++
		return nil
	}
	st.StartVLANTUN()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for elevated relaunch success dispatch")
	}
	if called != 3 {
		t.Fatalf("expected RelaunchElevated called three times, got %d", called)
	}
	if !st.VLAN.Busy {
		t.Fatal("expected Busy=true while relaunching")
	}
	if st.VLAN.LastError != "" || !strings.Contains(st.VLAN.Notice, "重新启动") {
		t.Fatalf("unexpected success state: notice=%q err=%q", st.VLAN.Notice, st.VLAN.LastError)
	}

	// 4. Unsupported platform (nil hook) -> sets error without panic.
	st.VLAN.Busy = false
	st.RelaunchElevated = nil
	st.RelaunchElevatedForVLAN()
	if st.VLAN.LastError == "" {
		t.Fatal("expected unsupported platform error when RelaunchElevated is nil")
	}
}
