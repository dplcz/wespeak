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

	// 4. P2P all direct -> strip shows "直连", popover shows "局域网直连" / "直连" and hides retry button.
	st.VLAN.Status.P2PEnabled = true
	st.VLAN.Status.Peers = []service.VLANPeerDTO{
		{ClientID: 2, UID: "peer2", VIP: "10.244.5.34", Established: true, Epoch: 3, PathMode: "p2p_lan", P2PState: "established", DirectRTTMs: 1, RTTMs: 24, LastSeen: time.Now()},
		{ClientID: 3, UID: "peer3", VIP: "10.244.5.35", Established: true, Epoch: 3, PathMode: "p2p_v6", P2PState: "established", DirectRTTMs: 18, RTTMs: 55, LastSeen: time.Now()},
	}
	st.Bump()
	directStrip := ui.NewTester(func() { ChatStage(st) }, 1200, 760)
	defer directStrip.Close()
	directStrip.Frame()
	if !directStrip.HasText("直连") || directStrip.HasText("混合转发") {
		t.Fatalf("expected strip summary 直连 when all established peers are direct, texts=%v", directStrip.Texts())
	}
	directPop := ui.NewTester(func() { VLANStatusPopoverContent(st) }, 400, 600)
	defer directPop.Close()
	directPop.Frame()
	for _, want := range []string{"局域网直连", "直连", "1 ms", "18 ms"} {
		if !directPop.HasText(want) {
			t.Fatalf("expected direct popover text %q, texts=%v", want, directPop.Texts())
		}
	}
	if directPop.HasText("重新尝试直连") {
		t.Fatalf("did not expect retry button when all peers are direct, texts=%v", directPop.Texts())
	}
	assertCleanReactiveTest(t, directPop)

	// 5. P2P mixed topology (direct + punching + fallback) -> strip shows "混合转发", popover shows badges & retry button.
	st.VLAN.Status.Peers = []service.VLANPeerDTO{
		{ClientID: 2, UID: "peer2", VIP: "10.244.5.34", Established: true, Epoch: 3, PathMode: "p2p_lan", P2PState: "established", DirectRTTMs: 1, LastSeen: time.Now()},
		{ClientID: 3, UID: "peer3", VIP: "10.244.5.35", Established: true, Epoch: 3, PathMode: "whisper", P2PState: "punching", RTTMs: 42, LastSeen: time.Now()},
		{ClientID: 4, UID: "peer4", VIP: "10.244.5.36", Established: true, Epoch: 3, PathMode: "whisper", P2PState: "fallback", BackoffLocked: true, FallbackReason: "dual_sym_no_bypass", RTTMs: 65, LastSeen: time.Now()},
	}
	st.Bump()
	mixedStrip := ui.NewTester(func() { ChatStage(st) }, 1200, 760)
	defer mixedStrip.Close()
	mixedStrip.Frame()
	if !mixedStrip.HasText("混合转发") {
		t.Fatalf("expected strip summary 混合转发 for mixed peers, texts=%v", mixedStrip.Texts())
	}
	mixedPop := ui.NewTester(func() { VLANStatusPopoverContent(st) }, 400, 600)
	defer mixedPop.Close()
	mixedPop.Frame()
	for _, want := range []string{"局域网直连", "连接尝试中", "兼容转发", "重新尝试直连"} {
		if !mixedPop.HasText(want) {
			t.Fatalf("expected mixed popover text %q, texts=%v", want, mixedPop.Texts())
		}
	}
	if mixedPop.HasText("dual_sym_no_bypass") {
		t.Fatalf("must not leak raw fallbackReason into UI, texts=%v", mixedPop.Texts())
	}
	assertCleanReactiveTest(t, mixedPop)

	// 6. Screen-share WVS1 traffic is reflected in combined headline/strip speeds and breakdown rows.
	st.VLAN.Status.TXPackets = 10
	st.VLAN.Status.TXBytes = 5000
	st.VLAN.Status.RXPackets = 4
	st.VLAN.Status.RXBytes = 1200
	st.VLAN.Status.TXBytesPerSec = 1024
	st.VLAN.Status.RXBytesPerSec = 512
	st.VLAN.Status.ScreenTXPackets = 250
	st.VLAN.Status.ScreenTXBytes = 120000
	st.VLAN.Status.ScreenRXPackets = 120
	st.VLAN.Status.ScreenRXBytes = 64000
	st.VLAN.Status.ScreenTXBytesPerSec = 102400
	st.VLAN.Status.ScreenRXBytesPerSec = 51200
	st.VLAN.DetailsOpen = true
	st.Bump()
	ssPop := ui.NewTester(func() { VLANStatusPopoverContent(st) }, 400, 760)
	defer ssPop.Close()
	ssPop.Frame()
	for _, want := range []string{"屏幕共享速率", "屏幕共享累计", "260 包", "124 包", "151.5 KB/s"} {
		if !ssPop.HasText(want) {
			t.Fatalf("expected screen-share stats text %q in popover, texts=%v", want, ssPop.Texts())
		}
	}
	assertCleanReactiveTest(t, ssPop)
}
