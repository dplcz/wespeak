package components

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"ts3client/service"
)

func TestServerHeaderDisconnectAndNetPopoverBytesRender(t *testing.T) {
	st, sess := newPopulatedTestStore(t)
	sess.Server.VoiceEncryptionMode = service.VoiceEncryptionPerChannel
	sess.RecordStats(service.ConnectionStatsDTO{
		SessionID:   sess.SessionID,
		Connected:   true,
		ConnectedMs: 95000,
		Local: service.LocalTransportStatsDTO{
			PingMs:               24.5,
			PingDeviationMs:      2.1,
			BytesSentSpeech:      1024 * 512,
			BytesSentCtrl:        4096,
			BytesSentKeep:        1024,
			BytesRecvSpeech:      1024 * 1024 * 2,
			BytesRecvCtrl:        8192,
			BytesRecvKeep:        2048,
			BandwidthSent1sTotal: 8192,
			BandwidthRecv1sTotal: 16384,
		},
	})
	sess.NetMoreOpen = true
	st.NetPopoverOpen = true
	st.Bump()

	// Render ChannelTreePane (server header with encryption shield next to server name + disconnect button)
	// in both connected and disconnected states.
	treeTester := ui.NewTester(func() {
		ChannelTreePane(st)
	}, 284, 600)
	defer treeTester.Close()
	treeTester.Frame()

	sess.State = service.ConnectionStateDisconnected
	st.Bump()
	treeTester.Frame()
	if _, ok := treeTester.Find("重新连接"); ok {
		t.Fatal("desktop server header should keep disconnect icon rather than switching to reconnect")
	}

	// Render ChatStage with NetworkStatusPopover open and "更多详情" expanded (showing cumulative bytes).
	sess.State = service.ConnectionStateConnected
	st.Bump()
	chatTester := ui.NewTester(func() {
		ChatStage(st)
	}, 720, 600)
	defer chatTester.Close()
	chatTester.Frame()
}
