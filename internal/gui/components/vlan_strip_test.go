package components

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/store"
	"ts3client/internal/ts3mock"
	"ts3client/service"
)

func TestVLANChannelStripAndPopoverHeadlessRender(t *testing.T) {
	app, err := service.NewApp(service.AppOptions{
		ConfigDir:              t.TempDir(),
		DeviceManager:          ts3mock.NewAudioDeviceManager(),
		AllowCustomLicenseRoot: true,
	})
	if err != nil {
		t.Fatalf("NewApp: %v", err)
	}
	defer func() { _ = app.Close() }()

	st := store.NewAppStore(app)
	defer st.Shutdown()
	st.Bootstrap()

	sess := &store.SessionState{
		SessionID:   "sess-1",
		State:       service.ConnectionStateConnected,
		OwnClientID: 1,
		ChannelsByID: map[uint64]service.ChannelDTO{
			5: {ID: 5, Name: "mc_vlan"},
		},
		ClientsByID: map[uint16]service.ClientDTO{
			1: {ID: 1, ChannelID: 5, Name: "Self"},
		},
	}
	st.Sessions["sess-1"] = sess
	st.ActiveSessionID = "sess-1"

	// 1. Inside mc_vlan, local switch off -> reminder banner + badge
	st.VLAN.Status = service.VLANStatusResp{
		Supported:            true,
		Connected:            true,
		CurrentChannelID:     5,
		CurrentChannelName:   "mc_vlan",
		CurrentChannelIsVLAN: true,
		Enabled:              false,
	}
	ui.NewTester(func(c *ui.Context) { ChatStage(c, st) }, 1200, 760).Frame()

	// 2. Active VLAN with metrics, warnings, sparkline, and popover open
	st.RelaunchElevated = func() error { return nil }
	st.VLAN.Status = service.VLANStatusResp{
		Supported:            true,
		TUNSupported:         true,
		TUNElevated:          false,
		Connected:            true,
		CurrentChannelID:     5,
		CurrentChannelName:   "mc_vlan",
		CurrentChannelIsVLAN: true,
		Enabled:              true,
		AllowJumbo:           true,
		OwnVIP:               "10.244.5.12",
		OwnEpoch:             3,
		MTU:                  1280,
		AvgRTTMs:             24,
		MaxRTTMs:             31,
		ProbeLossPct:         1.5,
		TXBytesPerSec:        12800,
		RXBytesPerSec:        9600,
		DroppedTotal:         4,
		DroppedPerSec:        0,
		Quality:              "good",
		Warnings:             []string{"检测到对端高吞吐模式设置与本机不一致，请确保双方开关状态相同。"},
		Peers: []service.VLANPeerDTO{
			{ClientID: 2, UID: "peer2", VIP: "10.244.5.34", Established: true, Epoch: 3, Jumbo: true, RTTMs: 24, LastSeen: time.Now()},
		},
		TUN: service.VLANTUNStatusDTO{Running: false},
	}
	st.VLAN.RTTHistory = []float64{20, 22, 25, 24, 31, 24}
	st.VLAN.PopoverOpen = true
	st.VLAN.DetailsOpen = true
	ui.NewTester(func(c *ui.Context) { ChatStage(c, st) }, 1200, 760).Frame()
	ui.NewTester(func(c *ui.Context) { VLANStatusPopoverContent(c, st) }, 400, 600).Frame()
}
