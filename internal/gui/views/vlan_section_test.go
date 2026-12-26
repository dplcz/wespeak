//go:build !android && !ios

package views

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/store"
	"ts3client/internal/ts3mock"
	"ts3client/service"
)

func TestVLANSectionHeadlessRenderStates(t *testing.T) {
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
	st.Navigate(store.PageSettings)

	// 1. Collapsed by default
	ui.NewTester(func(c *ui.Context) { AppView(c, st) }, 1200, 760).Frame()

	// 2. Expanded, disconnected
	st.VLAN.Expanded = true
	ui.NewTester(func(c *ui.Context) { AppView(c, st) }, 1200, 760).Frame()

	// 3. Expanded, active with peers, warnings, jumbo banner, embedded TUN info
	st.RelaunchElevated = func() error { return nil }
	st.VLAN.Config.AllowJumbo = true
	st.VLAN.Config.AutoEnableOnVLANChannel = true
	st.VLAN.Status = service.VLANStatusResp{
		Supported:            true,
		TUNSupported:         true,
		TUNEmbedded:          true,
		TUNElevated:          false,
		Connected:            true,
		CurrentChannelID:     7,
		CurrentChannelName:   "mc_vlan",
		CurrentChannelIsVLAN: true,
		Enabled:              true,
		OwnVIP:               "10.244.7.12",
		OwnEpoch:             2,
		MTU:                  1280,
		TXPackets:            123,
		RXPackets:            456,
		Warnings:             []string{"检测到对端高吞吐模式设置与本机不一致，请确保双方开关状态相同。"},
		Peers: []service.VLANPeerDTO{
			{ClientID: 2, UID: "peer2", VIP: "10.244.7.34", Established: true, Epoch: 2, Jumbo: false, LastSeen: time.Now()},
		},
	}
	st.VLAN.WintunInspected = true
	st.VLAN.WintunInfo = service.VLANInspectWintunResp{
		Supported:         true,
		Embedded:          true,
		Elevated:          false,
		SHA256:            "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		AuthenticodeValid: true,
	}
	ui.NewTester(func(c *ui.Context) { AppView(c, st) }, 1200, 760).Frame()

	// 4. Risk confirmation dialog open
	st.VLAN.RiskDialogOpen = true
	ui.NewTester(func(c *ui.Context) { AppView(c, st) }, 1200, 760).Frame()
}
