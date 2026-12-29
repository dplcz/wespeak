//go:build !android && !ios

package vlan

import (
	"context"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"ts3client/protocol"
)

func TestRedactAddrAndReport(t *testing.T) {
	if got := RedactAddr("123.45.67.89:45678"); got != "123.45.*.*:45678" {
		t.Fatalf("public v4 redact = %q", got)
	}
	if got := RedactAddr("192.168.1.5:45678"); got != "192.168.1.5:45678" {
		t.Fatalf("private v4 should stay readable, got %q", got)
	}
	if got := RedactAddr("100.64.1.2"); got != "100.64.1.2" {
		t.Fatalf("cgnat v4 should stay readable, got %q", got)
	}
	if got := RedactAddr("2409:8a00:1234:5678::1"); !strings.HasPrefix(got, "2409:8a00:") || strings.Contains(got, "5678") {
		t.Fatalf("public v6 redact = %q", got)
	}

	r := &NATProbeReport{
		Local: LocalNetworkSnapshot{Platform: "windows"},
		STUNv4: STUNNATResult{
			Family:  "ip4",
			NATType: NATTypeSym,
			ExtIP:   "123.45.67.89",
			Samples: []STUNSample{{Server: "s1", ResolvedIP: "8.8.8.8", MappedAddr: "123.45.67.89:40001"}},
		},
		UPnP: UPnPProbeResult{Found: true, ExternalIP: "100.64.5.6", ExternalIPClass: "cgnat"},
	}
	evaluateNATProbeReport(r)
	if !r.LikelyCGNAT || r.Verdict != "p2p_sym_random_fallback" {
		t.Fatalf("unexpected verdict/flags: %+v", r)
	}
	out := FormatNATProbeReport(r, false)
	if strings.Contains(out, "123.45.67.89") || strings.Contains(out, "8.8.8.8") {
		t.Fatalf("expected raw public IPs redacted in output:\n%s", out)
	}
	if !strings.Contains(out, "123.45.*.*") {
		t.Fatalf("expected masked prefix in output:\n%s", out)
	}
}

func TestRunNATProbeDisabledPrivacyMode(t *testing.T) {
	cfg := NATProbeConfig{
		EnableSTUN:     false,
		EnableUPnP:     false,
		EnableNATPMP:   false,
		EnableIPv6STUN: false,
	}
	r, err := RunNATProbe(context.Background(), cfg)
	if err != nil {
		t.Fatalf("RunNATProbe: %v", err)
	}
	if !r.STUNv4.Disabled || !r.UPnP.Disabled || !r.NATPMP.Disabled {
		t.Fatalf("expected all probes disabled: %+v", r)
	}
	if r.Verdict != "inconclusive" {
		t.Fatalf("expected inconclusive verdict, got %q", r.Verdict)
	}
}

func TestEvaluateNATProbeVerdicts(t *testing.T) {
	t.Run("ipv6_ready_with_v4_sym", func(t *testing.T) {
		r := &NATProbeReport{
			Local:  LocalNetworkSnapshot{GlobalIPv6Count: 1},
			STUNv4: STUNNATResult{Family: "ip4", NATType: NATTypeSym, SymmetricPattern: SymPatternRandom},
			STUNv6: STUNNATResult{Family: "ip6", Samples: []STUNSample{{MappedAddr: "[2001:db8::1]:40000"}}},
		}
		evaluateNATProbeReport(r)
		if !r.PublicIPv6Ready || r.Verdict != "p2p_ipv6_ready_v4_sym" {
			t.Fatalf("unexpected verdict: %+v", r)
		}
	})
	t.Run("double_nat_sym_sequential", func(t *testing.T) {
		r := &NATProbeReport{
			STUNv4: STUNNATResult{Family: "ip4", NATType: NATTypeSym, SymmetricPattern: SymPatternSequential, Deltas: []int{1, 1}},
			UPnP:   UPnPProbeResult{Found: true, ExternalIP: "192.168.0.2", ExternalIPClass: "double_nat"},
		}
		evaluateNATProbeReport(r)
		if !r.LikelyDoubleNAT || r.Verdict != "p2p_sym_sequential" {
			t.Fatalf("unexpected verdict: %+v", r)
		}
	})
}

type fakeHWEndpoint struct {
	id         protocol.ClientId
	peer       *fakeHWEndpoint
	dropFn     func(tx, rx *fakeHWEndpoint) bool
	mu         sync.Mutex
	inHW       bool
	outHW      bool
	inMuted    bool
	outMuted   bool
	whisperCb  func(WhisperRx)
	pluginChan chan PluginCmdMsg
}

func newFakeHWEndpoint(id protocol.ClientId) *fakeHWEndpoint {
	return &fakeHWEndpoint{id: id, inHW: true, outHW: true, pluginChan: make(chan PluginCmdMsg, 4)}
}

func (f *fakeHWEndpoint) OwnClientID() protocol.ClientId { return f.id }
func (f *fakeHWEndpoint) OwnUID() protocol.Uid           { return protocol.Uid("uid") }
func (f *fakeHWEndpoint) ChannelInfo() ProbeChannelInfo {
	return ProbeChannelInfo{ID: 1, Name: "test_vlan", Codec: uint8(protocol.CodecOpusVoice), CodecName: "OpusVoice"}
}
func (f *fakeHWEndpoint) PingRTT() time.Duration              { return 10 * time.Millisecond }
func (f *fakeHWEndpoint) PluginCmdEvents() <-chan PluginCmdMsg { return f.pluginChan }
func (f *fakeHWEndpoint) SendPluginCmd(context.Context, string, string, protocol.PluginTargetMode, *protocol.ClientId) error {
	return nil
}
func (f *fakeHWEndpoint) SetWhisperReceiver(fn func(WhisperRx)) {
	f.mu.Lock()
	f.whisperCb = fn
	f.mu.Unlock()
}
func (f *fakeHWEndpoint) SetAudioHardware(_ context.Context, in, out bool) error {
	f.mu.Lock()
	f.inHW, f.outHW = in, out
	f.mu.Unlock()
	return nil
}
func (f *fakeHWEndpoint) SetInputMuted(_ context.Context, m bool) error {
	f.mu.Lock()
	f.inMuted = m
	f.mu.Unlock()
	return nil
}
func (f *fakeHWEndpoint) SetOutputMuted(_ context.Context, m bool) error {
	f.mu.Lock()
	f.outMuted = m
	f.mu.Unlock()
	return nil
}
func (f *fakeHWEndpoint) SendWhisper(codec uint8, _ protocol.ClientId, data []byte, encrypted bool) error {
	if f.dropFn != nil && f.dropFn(f, f.peer) {
		return nil
	}
	f.peer.mu.Lock()
	cb := f.peer.whisperCb
	f.peer.mu.Unlock()
	if cb != nil {
		cp := append([]byte(nil), data...)
		cb(WhisperRx{FromClientID: f.id, Codec: codec, Data: cp, Encrypted: encrypted, ReceivedAt: time.Now()})
	}
	return nil
}

func TestRunHWProbeCleanAndDropVerdicts(t *testing.T) {
	cfg := HWProbeConfig{
		PacketsPerCase:      5,
		PacketSize:          120,
		PacketInterval:      0,
		FlagSettleWait:      0,
		RxSettleWait:        10 * time.Millisecond,
		IncludeMuteBaseline: true,
	}

	t.Run("clean_relay", func(t *testing.T) {
		tx := newFakeHWEndpoint(1)
		rx := newFakeHWEndpoint(2)
		tx.peer, rx.peer = rx, tx
		rep, err := RunHWProbe(context.Background(), tx, rx, cfg)
		if err != nil {
			t.Fatalf("RunHWProbe: %v", err)
		}
		if rep.Verdict != "no_hardware_relays_cleanly" {
			t.Fatalf("unexpected verdict %q:\n%s", rep.Verdict, FormatHWProbeReport(rep))
		}
	})

	t.Run("drops_when_input_hw_zero", func(t *testing.T) {
		tx := newFakeHWEndpoint(1)
		rx := newFakeHWEndpoint(2)
		tx.peer, rx.peer = rx, tx
		tx.dropFn = func(a, b *fakeHWEndpoint) bool {
			return !a.inHW || a.inMuted || b.outMuted
		}
		rep, err := RunHWProbe(context.Background(), tx, rx, cfg)
		if err != nil {
			t.Fatalf("RunHWProbe: %v", err)
		}
		if rep.Verdict != "ts3server_drops_no_hardware" {
			t.Fatalf("unexpected verdict %q:\n%s", rep.Verdict, FormatHWProbeReport(rep))
		}
	})

	t.Run("baseline_failed", func(t *testing.T) {
		tx := newFakeHWEndpoint(1)
		rx := newFakeHWEndpoint(2)
		tx.peer, rx.peer = rx, tx
		tx.dropFn = func(*fakeHWEndpoint, *fakeHWEndpoint) bool { return true }
		rep, err := RunHWProbe(context.Background(), tx, rx, cfg)
		if err != nil {
			t.Fatalf("RunHWProbe: %v", err)
		}
		if rep.Verdict != "inconclusive_baseline_failed" {
			t.Fatalf("unexpected verdict %q", rep.Verdict)
		}
	})
}

func TestExcludeTeredo6to4AndVirtualAdapters(t *testing.T) {
	if got := classifyLocalAddrScope(netip.MustParseAddr("2001:0:4136:e378:8000:63bf:3fff:fdd2")); got != "teredo_tunnel" {
		t.Fatalf("expected teredo_tunnel, got %q", got)
	}
	if got := classifyLocalAddrScope(netip.MustParseAddr("2002:cb00:7101::1")); got != "6to4_tunnel" {
		t.Fatalf("expected 6to4_tunnel, got %q", got)
	}
	if got := classifyLocalAddrScope(netip.MustParseAddr("2409:895a:1234::1")); got != "public" {
		t.Fatalf("expected public native IPv6, got %q", got)
	}
	for _, name := range []string{"Teredo Tunneling Pseudo-Interface", "Microsoft ISATAP Adapter", "6to4 Adapter", "Npcap Loopback Adapter", "WeSpeakVLAN"} {
		if ex, _ := isExcludedAdapterName(name, ""); !ex {
			t.Errorf("expected adapter %q excluded", name)
		}
	}
	if ex, _ := isExcludedAdapterName("WLAN", "Intel Wi-Fi 6"); ex {
		t.Error("expected normal WLAN adapter not excluded")
	}
}
