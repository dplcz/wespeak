package store

import (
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
