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
	st.Dispatch = func(func()) {}
	st.Bootstrap()
	st.Navigate(store.PageSettings)

	// 1. Collapsed by default
	t1 := ui.NewTester(func() { AppView(st) }, 1200, 760)
	t1.Frame()
	t1.Close()

	// 2. Expanded, disconnected
	st.VLAN.Expanded = true
	st.Bump()
	t2 := ui.NewTester(func() { AppView(st) }, 1200, 760)
	t2.Frame()
	t2.Close()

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
	t3 := ui.NewTester(func() { AppView(st) }, 1200, 760)
	t3.Frame()
	t3.Close()

	// 4. Risk confirmation dialog open
	st.VLAN.RiskDialogOpen = true
	st.Bump()
	t4 := ui.NewTester(func() { AppView(st) }, 1200, 760)
	t4.Frame()
	t4.Close()

	// 5. P2P privacy risk dialog + expanded advanced options + peer path badges
	st.VLAN.RiskDialogOpen = false
	st.VLAN.P2PRiskDialogOpen = true
	st.VLAN.P2PAdvancedOpen = true
	st.VLAN.Config.P2PEnabled = true
	st.VLAN.Config.P2PEnableSTUN = true
	st.VLAN.Config.P2PEnableUPnP = true
	st.VLAN.Status.P2PEnabled = true
	st.VLAN.Status.Peers = []service.VLANPeerDTO{
		{ClientID: 2, UID: "peer2", VIP: "10.244.7.34", Established: true, Epoch: 2, PathMode: "p2p_lan", P2PState: "established", DirectRTTMs: 1, LastSeen: time.Now()},
		{ClientID: 3, UID: "peer3", VIP: "10.244.7.35", Established: true, Epoch: 2, PathMode: "whisper", P2PState: "punching", LastSeen: time.Now()},
		{ClientID: 4, UID: "peer4", VIP: "10.244.7.36", Established: true, Epoch: 2, PathMode: "whisper", P2PState: "fallback", BackoffLocked: true, LastSeen: time.Now()},
	}
	st.Bump()
	tt := ui.NewTester(func() { AppView(st) }, 1200, 760)
	defer tt.Close()
	tt.Frame()
	for _, want := range []string{"优先点对点直连（实验性）", "高级连接选项", "允许使用公网地址探测服务", "允许路由器自动端口映射", "自定义探测服务器地址", "局域网直连", "连接尝试中", "兼容转发"} {
		if !tt.HasText(want) {
			t.Fatalf("expected P2P settings text %q, got texts=%v", want, tt.Texts())
		}
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Errorf("static effects: %v", se)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned writes: %v", ow)
	}
}
