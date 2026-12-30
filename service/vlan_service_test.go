package service

import (
	"context"
	"strings"
	"testing"
	"time"

	"ts3client/client"
	"ts3client/internal/ts3mock"
	"ts3client/storage"
)

func TestClassifyVLANQuality(t *testing.T) {
	if got := classifyVLANQuality(false, 2, 1, 10, 0, 0); got != "" {
		t.Fatalf("disabled quality = %q, want empty", got)
	}
	if got := classifyVLANQuality(true, 0, 0, 0, 0, 0); got != "waiting" {
		t.Fatalf("no peers quality = %q, want waiting", got)
	}
	if got := classifyVLANQuality(true, 1, 0, 0, 0, 0); got != "probing" {
		t.Fatalf("no probe samples yet quality = %q, want probing", got)
	}
	if got := classifyVLANQuality(true, 1, 1, 25, 0, 0); got != "good" {
		t.Fatalf("good quality = %q, want good", got)
	}
	if got := classifyVLANQuality(true, 1, 1, 110, 0, 0); got != "fair" {
		t.Fatalf("fair quality = %q, want fair", got)
	}
	if got := classifyVLANQuality(true, 1, 1, 200, 0, 0); got != "poor" {
		t.Fatalf("poor rtt quality = %q, want poor", got)
	}
	if got := classifyVLANQuality(true, 1, 0, 0, 10, 0); got != "poor" {
		t.Fatalf("poor loss quality = %q, want poor", got)
	}
	if got := classifyVLANQuality(true, 1, 1, 20, 0, 20); got != "poor" {
		t.Fatalf("poor drop rate quality = %q, want poor", got)
	}
}

func TestVLANChannelNameSuffix(t *testing.T) {
	cases := []struct {
		name string
		want bool
	}{
		{"game_vlan", true},
		{"MC_VLAN", true},
		{"  room_vlan  ", true},
		{"_vlan", true},
		{"lobby", false},
		{"vlan", false},
		{"vlan_lobby", false},
		{"", false},
	}
	for _, tc := range cases {
		if got := isVLANChannelName(tc.name); got != tc.want {
			t.Errorf("isVLANChannelName(%q) = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestVLANErrorCodeMapping(t *testing.T) {
	cases := []struct {
		err  error
		want ErrorCode
	}{
		{client.ErrVLANUnsupported, ErrCodeVLANUnsupported},
		{client.ErrVLANTUNUnsupported, ErrCodeVLANUnsupported},
		{client.ErrVLANTUNRequiresAdmin, ErrCodeVLANRequiresAdmin},
		{client.ErrVLANWintunVerification, ErrCodeVLANWintunVerify},
		{client.ErrVLANDisabled, ErrCodeVLANDisabled},
	}
	for _, tc := range cases {
		if got := CodeOf(mapError(tc.err)); got != tc.want {
			t.Errorf("CodeOf(mapError(%v)) = %s, want %s", tc.err, got, tc.want)
		}
	}
}

func TestVLANConfigDefaultsValidationAndPresets(t *testing.T) {
	app, err := NewApp(AppOptions{
		ConfigDir:              t.TempDir(),
		DeviceManager:          ts3mock.NewAudioDeviceManager(),
		AllowCustomLicenseRoot: true,
	})
	if err != nil {
		t.Fatalf("NewApp: %v", err)
	}
	defer func() { _ = app.Close() }()

	ctx := context.Background()
	cfg, err := app.VLAN.GetConfig(ctx, VLANGetConfigReq{})
	if err != nil {
		t.Fatalf("GetConfig: %v", err)
	}
	if cfg.AcceptedRisk || cfg.AutoEnableOnVLANChannel || cfg.AllowJumbo {
		t.Fatalf("expected all opt-in flags default false, got %+v", cfg)
	}
	if cfg.FixedMTU != client.VLANOptimalMTU || cfg.FixedPPS != client.VLANOptimalPPS || cfg.FixedBytesPerSec != client.VLANOptimalFragBPS {
		t.Fatalf("unexpected default optimal presets: %+v", cfg)
	}

	// Reject auto-enable without risk acceptance.
	if _, err := app.VLAN.UpdateConfig(ctx, VLANUpdateConfigReq{
		AcceptedRisk:            false,
		AutoEnableOnVLANChannel: true,
	}); CodeOf(err) != ErrCodeInvalidArgument {
		t.Fatalf("expected INVALID_ARGUMENT without risk acceptance, got %v", err)
	}

	// Reject invalid port and invalid SHA-256.
	if _, err := app.VLAN.UpdateConfig(ctx, VLANUpdateConfigReq{
		BroadcastPorts: "99999",
	}); CodeOf(err) != ErrCodeInvalidArgument {
		t.Fatalf("expected INVALID_ARGUMENT for invalid port, got %v", err)
	}
	if _, err := app.VLAN.UpdateConfig(ctx, VLANUpdateConfigReq{
		WintunSHA256: "not-hex",
	}); CodeOf(err) != ErrCodeInvalidArgument {
		t.Fatalf("expected INVALID_ARGUMENT for invalid sha256, got %v", err)
	}

	// Save valid config with jumbo mode and ports.
	validSHA := strings.Repeat("ab", 32)
	updated, err := app.VLAN.UpdateConfig(ctx, VLANUpdateConfigReq{
		AcceptedRisk:            true,
		AutoEnableOnVLANChannel: true,
		AllowJumbo:              true,
		BroadcastPorts:          "27015, 4445, 4445",
		WintunSHA256:            "SHA256:" + strings.ToUpper(validSHA),
	})
	if err != nil {
		t.Fatalf("UpdateConfig: %v", err)
	}
	if updated.BroadcastPorts != "4445,27015" {
		t.Fatalf("normalized BroadcastPorts = %q, want 4445,27015", updated.BroadcastPorts)
	}
	if updated.WintunSHA256 != validSHA {
		t.Fatalf("normalized WintunSHA256 = %q, want %q", updated.WintunSHA256, validSHA)
	}
	if updated.FixedBytesPerSec != client.VLANOptimalJumboBPS {
		t.Fatalf("jumbo FixedBytesPerSec = %d, want %d", updated.FixedBytesPerSec, client.VLANOptimalJumboBPS)
	}
	if !updated.P2PEnableSTUN || !updated.P2PEnableUPnP {
		t.Fatalf("omitting *bool P2P probe flags must preserve default true, got stun=%v upnp=%v",
			updated.P2PEnableSTUN, updated.P2PEnableUPnP)
	}
}

func TestVLANP2PConfigValidationAndClientMapping(t *testing.T) {
	app, err := NewApp(AppOptions{
		ConfigDir:              t.TempDir(),
		DeviceManager:          ts3mock.NewAudioDeviceManager(),
		AllowCustomLicenseRoot: true,
	})
	if err != nil {
		t.Fatalf("NewApp: %v", err)
	}
	defer func() { _ = app.Close() }()

	ctx := context.Background()
	cfg, err := app.VLAN.GetConfig(ctx, VLANGetConfigReq{})
	if err != nil {
		t.Fatalf("GetConfig: %v", err)
	}
	if cfg.P2PAcceptedPrivacyRisk || cfg.P2PEnabled {
		t.Fatalf("expected P2P opt-in flags default false, got %+v", cfg)
	}
	if !cfg.P2PEnableSTUN || !cfg.P2PEnableUPnP {
		t.Fatalf("expected P2P STUN/UPnP default true, got %+v", cfg)
	}

	// Reject enabling P2P without privacy risk acknowledgement.
	if _, err := app.VLAN.UpdateConfig(ctx, VLANUpdateConfigReq{
		P2PEnabled:             true,
		P2PAcceptedPrivacyRisk: false,
	}); CodeOf(err) != ErrCodeInvalidArgument {
		t.Fatalf("expected INVALID_ARGUMENT without P2P privacy risk acceptance, got %v", err)
	}

	// Reject malformed custom probe server entries.
	for _, bad := range []string{"no-port", "stun.example.com:0", "stun.example.com:70000", ":3478"} {
		if _, err := app.VLAN.UpdateConfig(ctx, VLANUpdateConfigReq{
			P2PCustomSTUNServers: bad,
		}); CodeOf(err) != ErrCodeInvalidArgument {
			t.Fatalf("expected INVALID_ARGUMENT for %q, got %v", bad, err)
		}
	}

	// Persist explicit false values and normalized deduplicated probe server list.
	f := false
	updated, err := app.VLAN.UpdateConfig(ctx, VLANUpdateConfigReq{
		P2PAcceptedPrivacyRisk: true,
		P2PEnabled:             true,
		P2PEnableSTUN:          &f,
		P2PEnableUPnP:          &f,
		P2PCustomSTUNServers:   " stun.cloudflare.com:3478 , stun.nextcloud.com:3478, stun.cloudflare.com:3478 ",
	})
	if err != nil {
		t.Fatalf("UpdateConfig P2P: %v", err)
	}
	if !updated.P2PAcceptedPrivacyRisk || !updated.P2PEnabled {
		t.Fatalf("expected P2P enabled & accepted, got %+v", updated)
	}
	if updated.P2PEnableSTUN || updated.P2PEnableUPnP {
		t.Fatalf("expected P2PEnableSTUN=false & P2PEnableUPnP=false persisted, got %+v", updated)
	}
	wantServers := "stun.cloudflare.com:3478,stun.nextcloud.com:3478"
	if updated.P2PCustomSTUNServers != wantServers {
		t.Fatalf("P2PCustomSTUNServers = %q, want %q", updated.P2PCustomSTUNServers, wantServers)
	}

	// Reload from disk and verify persistence + client mapping gate.
	reloaded, err := app.VLAN.GetConfig(ctx, VLANGetConfigReq{})
	if err != nil {
		t.Fatalf("GetConfig reload: %v", err)
	}
	if reloaded.P2PEnableSTUN || reloaded.P2PEnableUPnP || !reloaded.P2PEnabled || reloaded.P2PCustomSTUNServers != wantServers {
		t.Fatalf("reloaded P2P config mismatch: %+v", reloaded)
	}

	gatedOff := buildClientVLANConfig(storage.VLANSettings{P2PEnabled: true, P2PAcceptedPrivacyRisk: false})
	if gatedOff.P2P {
		t.Fatal("buildClientVLANConfig must gate P2P=false without privacy risk acceptance")
	}
	mapped := buildClientVLANConfig(storage.VLANSettings{
		P2PEnabled:             true,
		P2PAcceptedPrivacyRisk: true,
		P2PEnableSTUN:          false,
		P2PEnableUPnP:          true,
		P2PCustomSTUNServers:   wantServers,
	})
	if !mapped.P2P || mapped.P2PEnableSTUN == nil || *mapped.P2PEnableSTUN || mapped.P2PEnableUPnP == nil || !*mapped.P2PEnableUPnP {
		t.Fatalf("unexpected mapped P2P client config: %+v", mapped)
	}
	if len(mapped.P2PCustomSTUNServers) != 2 || mapped.P2PCustomSTUNServers[0] != "stun.cloudflare.com:3478" {
		t.Fatalf("unexpected mapped P2PCustomSTUNServers: %+v", mapped.P2PCustomSTUNServers)
	}
}

func TestVLANRetryP2PErrorsAndNoopWhenP2POff(t *testing.T) {
	srv := ts3mock.Start(t)
	app, err := NewApp(AppOptions{
		ConfigDir:              t.TempDir(),
		DeviceManager:          ts3mock.NewAudioDeviceManager(),
		AllowCustomLicenseRoot: true,
	})
	if err != nil {
		t.Fatalf("NewApp: %v", err)
	}
	defer func() { _ = app.Close() }()

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	conn, err := app.Connection.Connect(ctx, ConnectReq{
		Address:  srv.Addr(),
		Nickname: "RetryVLAN",
		NoAudio:  true,
	})
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	sessID := conn.SessionID

	if _, err := app.VLAN.RetryP2P(ctx, VLANRetryP2PReq{SessionID: sessID}); CodeOf(err) != ErrCodeVLANDisabled {
		t.Fatalf("expected VLAN_DISABLED when VLAN inactive, got %v", err)
	}

	if _, err := app.Channel.CreateChannel(ctx, CreateChannelReq{
		SessionID:   sessID,
		Name:        "p2p_vlan",
		ChannelType: "permanent",
	}); err != nil {
		t.Fatalf("CreateChannel: %v", err)
	}
	chID := findChannelIDByName(t, ctx, app, sessID, "p2p_vlan")
	evCh, unsub := app.Subscribe(32)
	defer unsub()
	if _, err := app.VLAN.UpdateConfig(ctx, VLANUpdateConfigReq{
		SessionID:               sessID,
		AcceptedRisk:            true,
		AutoEnableOnVLANChannel: true,
	}); err != nil {
		t.Fatalf("UpdateConfig: %v", err)
	}
	if _, err := app.Channel.Join(ctx, JoinChannelReq{SessionID: sessID, ChannelID: chID}); err != nil {
		t.Fatalf("Join: %v", err)
	}
	waitVLANState(t, evCh, func(st VLANStatusResp) bool { return st.Enabled }, "VLAN enabled")

	resp, err := app.VLAN.RetryP2P(ctx, VLANRetryP2PReq{SessionID: sessID})
	if err != nil {
		t.Fatalf("RetryP2P with VLAN enabled and P2P off: %v", err)
	}
	if resp.P2PEnabled {
		t.Fatalf("expected P2PEnabled=false, got %+v", resp)
	}
	if !strings.Contains(resp.Notice, "未开启点对点直连") {
		t.Fatalf("unexpected RetryP2P notice: %q", resp.Notice)
	}
}

func TestVLANActivationRequiresBothLocalSwitchAndChannelSuffix(t *testing.T) {
	srv := ts3mock.Start(t)
	app, err := NewApp(AppOptions{
		ConfigDir:              t.TempDir(),
		DeviceManager:          ts3mock.NewAudioDeviceManager(),
		AllowCustomLicenseRoot: true,
	})
	if err != nil {
		t.Fatalf("NewApp: %v", err)
	}
	defer func() { _ = app.Close() }()

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	evCh, unsub := app.Subscribe(64)
	defer unsub()

	conn, err := app.Connection.Connect(ctx, ConnectReq{
		Address:  srv.Addr(),
		Nickname: "VLANUser",
		NoAudio:  true,
	})
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	sessID := conn.SessionID

	// Create a regular channel and a *_vlan channel.
	if _, err := app.Channel.CreateChannel(ctx, CreateChannelReq{
		SessionID:   sessID,
		Name:        "mc_vlan",
		ChannelType: "permanent",
	}); err != nil {
		t.Fatalf("CreateChannel mc_vlan: %v", err)
	}
	if _, err := app.Channel.CreateChannel(ctx, CreateChannelReq{
		SessionID:   sessID,
		Name:        "chat_room",
		ChannelType: "permanent",
	}); err != nil {
		t.Fatalf("CreateChannel chat_room: %v", err)
	}
	chVLANID := findChannelIDByName(t, ctx, app, sessID, "mc_vlan")
	chRegularID := findChannelIDByName(t, ctx, app, sessID, "chat_room")

	// 1. Local=false + mc_vlan -> must stay disabled.
	if _, err := app.Channel.Join(ctx, JoinChannelReq{SessionID: sessID, ChannelID: chVLANID}); err != nil {
		t.Fatalf("Join mc_vlan: %v", err)
	}
	time.Sleep(150 * time.Millisecond)
	st, err := app.VLAN.GetStatus(ctx, VLANGetStatusReq{SessionID: sessID})
	if err != nil {
		t.Fatalf("GetStatus: %v", err)
	}
	if !st.CurrentChannelIsVLAN || st.Enabled {
		t.Fatalf("expected disabled with local=false in mc_vlan, got %+v", st)
	}

	// 2. Turn local=true while already inside mc_vlan -> immediately activates.
	if _, err := app.VLAN.UpdateConfig(ctx, VLANUpdateConfigReq{
		SessionID:               sessID,
		AcceptedRisk:            true,
		AutoEnableOnVLANChannel: true,
	}); err != nil {
		t.Fatalf("UpdateConfig on: %v", err)
	}
	waitVLANState(t, evCh, func(st VLANStatusResp) bool {
		return st.CurrentChannelID == chVLANID && st.Enabled
	}, "enable when local=true in mc_vlan")

	// 3. Turn local=false while still inside mc_vlan -> immediately stops.
	if _, err := app.VLAN.UpdateConfig(ctx, VLANUpdateConfigReq{
		SessionID:               sessID,
		AcceptedRisk:            true,
		AutoEnableOnVLANChannel: false,
	}); err != nil {
		t.Fatalf("UpdateConfig off: %v", err)
	}
	waitVLANState(t, evCh, func(st VLANStatusResp) bool {
		return st.CurrentChannelID == chVLANID && !st.Enabled
	}, "disable when local=false in mc_vlan")

	// 4. Local=true + regular channel -> stays disabled.
	if _, err := app.Channel.Join(ctx, JoinChannelReq{SessionID: sessID, ChannelID: chRegularID}); err != nil {
		t.Fatalf("Join chat_room: %v", err)
	}
	if _, err := app.VLAN.UpdateConfig(ctx, VLANUpdateConfigReq{
		SessionID:               sessID,
		AcceptedRisk:            true,
		AutoEnableOnVLANChannel: true,
	}); err != nil {
		t.Fatalf("UpdateConfig on in chat_room: %v", err)
	}
	time.Sleep(150 * time.Millisecond)
	st, err = app.VLAN.GetStatus(ctx, VLANGetStatusReq{SessionID: sessID})
	if err != nil {
		t.Fatalf("GetStatus regular: %v", err)
	}
	if st.CurrentChannelIsVLAN || st.Enabled {
		t.Fatalf("expected disabled with local=true in chat_room, got %+v", st)
	}

	// 5. Rejoin mc_vlan with local=true -> activates again.
	if _, err := app.Channel.Join(ctx, JoinChannelReq{SessionID: sessID, ChannelID: chVLANID}); err != nil {
		t.Fatalf("Rejoin mc_vlan: %v", err)
	}
	waitVLANState(t, evCh, func(st VLANStatusResp) bool {
		return st.CurrentChannelID == chVLANID && st.Enabled
	}, "enable on rejoining mc_vlan with local=true")

	// 6. Leave to regular channel -> immediately stops.
	if _, err := app.Channel.Join(ctx, JoinChannelReq{SessionID: sessID, ChannelID: chRegularID}); err != nil {
		t.Fatalf("Leave to chat_room: %v", err)
	}
	waitVLANState(t, evCh, func(st VLANStatusResp) bool {
		return st.CurrentChannelID == chRegularID && !st.Enabled
	}, "disable on leaving _vlan channel")
}

func TestVLANInputMuteKeptLocalAndRestoredOnLeave(t *testing.T) {
	srv := ts3mock.Start(t)
	app, err := NewApp(AppOptions{
		ConfigDir:              t.TempDir(),
		DeviceManager:          ts3mock.NewAudioDeviceManager(),
		AllowCustomLicenseRoot: true,
	})
	if err != nil {
		t.Fatalf("NewApp: %v", err)
	}
	defer func() { _ = app.Close() }()

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	evCh, unsub := app.Subscribe(64)
	defer unsub()

	conn, err := app.Connection.Connect(ctx, ConnectReq{
		Address:  srv.Addr(),
		Nickname: "MuteVLAN",
		NoAudio:  false,
	})
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	sessID := conn.SessionID

	if _, err := app.Channel.CreateChannel(ctx, CreateChannelReq{
		SessionID:   sessID,
		Name:        "play_vlan",
		ChannelType: "permanent",
	}); err != nil {
		t.Fatalf("CreateChannel play_vlan: %v", err)
	}
	if _, err := app.Channel.CreateChannel(ctx, CreateChannelReq{
		SessionID:   sessID,
		Name:        "normal",
		ChannelType: "permanent",
	}); err != nil {
		t.Fatalf("CreateChannel normal: %v", err)
	}
	chVLANID := findChannelIDByName(t, ctx, app, sessID, "play_vlan")
	chNormID := findChannelIDByName(t, ctx, app, sessID, "normal")

	// Start both input-muted and output-muted (deafened) BEFORE entering play_vlan.
	muted := true
	if _, err := app.Voice.SetInputMuted(ctx, SetMuteReq{SessionID: sessID, Muted: &muted}); err != nil {
		t.Fatalf("SetInputMuted(true): %v", err)
	}
	if _, err := app.Voice.SetOutputMuted(ctx, SetMuteReq{SessionID: sessID, Muted: &muted}); err != nil {
		t.Fatalf("SetOutputMuted(true): %v", err)
	}
	if _, err := app.VLAN.UpdateConfig(ctx, VLANUpdateConfigReq{
		SessionID:               sessID,
		AcceptedRisk:            true,
		AutoEnableOnVLANChannel: true,
	}); err != nil {
		t.Fatalf("UpdateConfig: %v", err)
	}
	if _, err := app.Channel.Join(ctx, JoinChannelReq{SessionID: sessID, ChannelID: chVLANID}); err != nil {
		t.Fatalf("Join play_vlan: %v", err)
	}
	waitVLANState(t, evCh, func(st VLANStatusResp) bool {
		return st.Enabled && st.InputMuteLocalOnly && st.OutputMuteLocalOnly
	}, "VLAN enabled with local-only input and output mute")

	// Verify local voice engine stays muted/deafened while server flags are cleared to keep VoiceWhisper alive.
	vs, err := app.Voice.GetStatus(ctx, GetVoiceStatusReq{SessionID: sessID})
	if err != nil {
		t.Fatalf("Voice.GetStatus: %v", err)
	}
	if !vs.InputMuted || !vs.OutputMuted {
		t.Fatalf("expected local voice engine InputMuted & OutputMuted true inside _vlan channel, got %+v", vs)
	}
	sess, _ := app.currentSession(sessID)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if me, ok := sess.cli.Book().OwnClient(); ok && !me.InputMuted && !me.OutputMuted {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if me, ok := sess.cli.Book().OwnClient(); !ok || me.InputMuted || me.OutputMuted {
		t.Fatalf("expected server client_input_muted=false & client_output_muted=false while VLAN active, got %+v (ok=%v)", me, ok)
	}

	// Leaving play_vlan must restore both server mute flags.
	if _, err := app.Channel.Join(ctx, JoinChannelReq{SessionID: sessID, ChannelID: chNormID}); err != nil {
		t.Fatalf("Join normal: %v", err)
	}
	waitVLANState(t, evCh, func(st VLANStatusResp) bool {
		return !st.Enabled && !st.InputMuteLocalOnly && !st.OutputMuteLocalOnly
	}, "VLAN disabled after leaving play_vlan")
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if me, ok := sess.cli.Book().OwnClient(); ok && me.InputMuted && me.OutputMuted {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if me, ok := sess.cli.Book().OwnClient(); !ok || !me.InputMuted || !me.OutputMuted {
		t.Fatalf("expected server client_input_muted=true & client_output_muted=true restored on leaving _vlan, got %+v (ok=%v)", me, ok)
	}
}

func findChannelIDByName(t *testing.T, ctx context.Context, app *App, sessID, wantName string) uint64 {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		tree, err := app.Channel.GetTree(ctx, GetChannelTreeReq{SessionID: sessID})
		if err == nil {
			var walk func(nodes []ChannelTreeNodeDTO) uint64
			walk = func(nodes []ChannelTreeNodeDTO) uint64 {
				for _, n := range nodes {
					if n.Channel.Name == wantName {
						return n.Channel.ID
					}
					if id := walk(n.Children); id != 0 {
						return id
					}
				}
				return 0
			}
			if id := walk(tree.Tree); id != 0 {
				return id
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("channel %q not found in tree", wantName)
	return 0
}

func waitVLANState(t *testing.T, evCh <-chan Event, pred func(VLANStatusResp) bool, desc string) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case ev := <-evCh:
			if ev.Name != EventVLANStateChanged {
				continue
			}
			p, ok := ev.Payload.(VLANStateChangedEvent)
			if ok && pred(p.Status) {
				return
			}
		case <-deadline:
			t.Fatalf("timed out waiting for %s", desc)
		}
	}
}
