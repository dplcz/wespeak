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
	st.Bump()
	offView := ui.NewTester(func() { ChatStage(st) }, 1200, 760)
	defer offView.Close()
	offView.Frame()
	if !offView.HasText("VLAN · 未开启") || !offView.HasText("前往设置") {
		t.Fatalf("expected disabled reminder banner and badge, texts=%v", offView.Texts())
	}

	// 2. Enabled on a TUN-capable build, but virtual adapter is NOT running:
	// hide channel metrics/monitor/peer status and show adapter-not-started prompt instead.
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
	st.VLAN.PopoverOpen = false
	st.Bump()
	noTUNStrip := ui.NewTester(func() { ChatStage(st) }, 1200, 760)
	defer noTUNStrip.Close()
	noTUNStrip.Frame()
	if !noTUNStrip.HasText("VLAN · 网卡未启动") || !noTUNStrip.HasText("以管理员权限重启") || !noTUNStrip.HasText("前往设置") {
		t.Fatalf("expected adapter-not-started prompt in strip/badge, texts=%v", noTUNStrip.Texts())
	}
	for _, hidden := range []string{"10.244.5.12", "对端 1 人", "通道良好", "监控", "高吞吐", "延迟 24 ms"} {
		if noTUNStrip.HasText(hidden) {
			t.Fatalf("expected channel metric %q hidden when TUN not running, texts=%v", hidden, noTUNStrip.Texts())
		}
	}

	st.VLAN.PopoverOpen = true
	st.Bump()
	noTUNPop := ui.NewTester(func() { VLANStatusPopoverContent(st) }, 400, 600)
	defer noTUNPop.Close()
	noTUNPop.Frame()
	if !noTUNPop.HasText("网卡未启动") || !noTUNPop.HasText("打开虚拟局域网设置") {
		t.Fatalf("expected adapter-not-started prompt in popover, texts=%v", noTUNPop.Texts())
	}
	for _, hidden := range []string{"平均延迟", "探测丢包", "实时流量", "10.244.5.34", "轮换密钥", "网卡与更多统计"} {
		if noTUNPop.HasText(hidden) {
			t.Fatalf("expected popover metric %q hidden when TUN not running, texts=%v", hidden, noTUNPop.Texts())
		}
	}

	// 2b. Elevated but TUN still not running -> shows start button instead of relaunch.
	st.VLAN.Status.TUNElevated = true
	st.Bump()
	noTUNElev := ui.NewTester(func() { ChatStage(st) }, 1200, 760)
	defer noTUNElev.Close()
	noTUNElev.Frame()
	if !noTUNElev.HasText("启动虚拟网卡") || noTUNElev.HasText("以管理员权限重启") || noTUNElev.HasText("10.244.5.12") {
		t.Fatalf("expected elevated adapter-not-started prompt without metrics, texts=%v", noTUNElev.Texts())
	}

	// 3. Active VLAN with TUN running -> shows full metrics, warnings, sparkline, and popover details.
	st.VLAN.Status.TUN.Running = true
	st.VLAN.Status.TUN.AdapterName = "WeSpeak-VLAN"
	st.VLAN.Status.TUN.Subnet = "10.244.5.0/24"
	st.VLAN.DetailsOpen = true
	st.Bump()
	activeStrip := ui.NewTester(func() { ChatStage(st) }, 1200, 760)
	defer activeStrip.Close()
	activeStrip.Frame()
	for _, want := range []string{"通道良好", "10.244.5.12", "对端 1 人", "监控"} {
		if !activeStrip.HasText(want) {
			t.Fatalf("expected active metric %q when TUN is running, texts=%v", want, activeStrip.Texts())
		}
	}
	activePop := ui.NewTester(func() { VLANStatusPopoverContent(st) }, 400, 600)
	defer activePop.Close()
	activePop.Frame()
	for _, want := range []string{"平均延迟", "探测丢包", "实时流量", "10.244.5.34", "轮换密钥"} {
		if !activePop.HasText(want) {
			t.Fatalf("expected active popover text %q when TUN is running, texts=%v", want, activePop.Texts())
		}
	}
	assertCleanReactiveTest(t, activePop)
}
