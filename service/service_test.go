package service

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ts3client/internal/ts3mock"
)

func boolPtr(v bool) *bool       { return &v }
func strPtr(v string) *string    { return &v }
func f64Ptr(v float64) *float64  { return &v }
func intPtr(v int) *int          { return &v }

func TestSevenServicesEndToEndAndErrorBranches(t *testing.T) {
	srv := ts3mock.Start(t)
	defer srv.Close()

	mockAudio := ts3mock.NewAudioDeviceManager()
	dir := t.TempDir()
	app, err := NewApp(AppOptions{
		ConfigDir:              dir,
		DeviceManager:          mockAudio,
		AudioLevelInterval:     50 * time.Millisecond,
		AllowCustomLicenseRoot: true,
		ServerStatsTTL:     3 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	// --- 1. Offline state & NotConnected boundaries ---
	stOff, err := app.Connection.GetState(ctx, GetStateReq{})
	if err != nil || stOff.State != ConnectionStateDisconnected || stOff.Connected {
		t.Fatalf("unexpected offline state: %+v err=%v", stOff, err)
	}
	if _, err := app.Channel.GetTree(ctx, GetChannelTreeReq{}); CodeOf(err) != ErrCodeNotConnected {
		t.Fatalf("expected NOT_CONNECTED for offline GetTree, got %v", err)
	}
	if _, err := app.Chat.SendChannelMessage(ctx, SendChannelMessageReq{Message: "hi"}); CodeOf(err) != ErrCodeNotConnected {
		t.Fatalf("expected NOT_CONNECTED for offline SendChannelMessage, got %v", err)
	}
	if _, err := app.Voice.Start(ctx, StartVoiceReq{}); CodeOf(err) != ErrCodeNotConnected {
		t.Fatalf("expected NOT_CONNECTED for offline Voice.Start, got %v", err)
	}

	// --- 2. IdentityService CRUD + INI + Mining progress event ---
	id1, err := app.Identity.Create(ctx, CreateIdentityReq{
		Name:             "Alpha",
		DefaultNickname:  "AlphaNick",
		MinSecurityLevel: 8,
		SetDefault:       true,
	})
	if err != nil || !id1.IsDefault || id1.SecurityLevel < 8 {
		t.Fatalf("Identity.Create failed: %+v err=%v", id1, err)
	}
	if _, err := app.Identity.Create(ctx, CreateIdentityReq{Name: "Alpha"}); CodeOf(err) != ErrCodeAlreadyExists {
		t.Fatalf("expected ALREADY_EXISTS for duplicate identity name, got %v", err)
	}
	id2, err := app.Identity.Create(ctx, CreateIdentityReq{Name: "Beta", MinSecurityLevel: 8})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := app.Identity.SetDefault(ctx, SetDefaultIdentityReq{IDOrName: "Beta"}); err != nil {
		t.Fatal(err)
	}
	defID, err := app.Identity.GetDefault(ctx, GetDefaultIdentityReq{})
	if err != nil || defID.ID != id2.ID {
		t.Fatalf("expected Beta as default, got %+v err=%v", defID, err)
	}
	if _, err := app.Identity.Update(ctx, UpdateIdentityReq{IDOrName: id1.ID, Name: strPtr("AlphaPrime")}); err != nil {
		t.Fatal(err)
	}

	// Mine with event observation.
	evCh, unsub := app.Subscribe(256)
	defer unsub()
	mineResp, err := app.Identity.ImproveSecurityLevel(ctx, ImproveSecurityLevelReq{IDOrName: "AlphaPrime", TargetLevel: 11})
	if err != nil || !mineResp.Completed || mineResp.Identity.SecurityLevel < 11 {
		t.Fatalf("ImproveSecurityLevel failed: %+v err=%v", mineResp, err)
	}
	sawMineEv := false
	drainFor(evCh, 50*time.Millisecond, func(ev Event) {
		if ev.Name == EventIdentityMiningProgress {
			sawMineEv = true
		}
	})
	if !sawMineEv {
		t.Fatal("expected EventIdentityMiningProgress during mining")
	}

	// Export INI (content + file) and re-import into a second isolated App.
	expContent, err := app.Identity.ExportINI(ctx, ExportIdentityINIReq{IDOrName: "AlphaPrime"})
	if err != nil || !strings.Contains(expContent.Content, "[Identity]") {
		t.Fatalf("ExportINI content failed: %+v err=%v", expContent, err)
	}
	iniFile := filepath.Join(t.TempDir(), "alpha.ini")
	if _, err := app.Identity.ExportINI(ctx, ExportIdentityINIReq{IDOrName: "AlphaPrime", FilePath: iniFile}); err != nil {
		t.Fatalf("ExportINI file failed: %v", err)
	}
	app2, err := NewApp(AppOptions{ConfigDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer app2.Close()
	imp, err := app2.Identity.ImportINI(ctx, ImportIdentityINIReq{FilePath: iniFile, SetDefault: true})
	if err != nil || imp.UID != id1.UID || imp.SecurityLevel != mineResp.Identity.SecurityLevel {
		t.Fatalf("ImportINI mismatch: got %+v want uid=%s level=%d err=%v", imp, id1.UID, mineResp.Identity.SecurityLevel, err)
	}
	if _, err := app.Identity.Delete(ctx, DeleteIdentityReq{IDOrName: "Beta"}); err != nil {
		t.Fatal(err)
	}

	// --- 3. BookmarkService CRUD + Secret Masking ---
	bm, err := app.Bookmark.Create(ctx, CreateBookmarkReq{
		Name:             "MainLab",
		Host:             srv.Addr(),
		ServerPassword:   "top-secret-srv-pw",
		DefaultChannel:   "/Lobby",
		ChannelPassword:  "top-secret-ch-pw",
		DefaultToken:     "top-secret-tok",
		IdentityIDOrName: "AlphaPrime",
		Nickname:         "LabTester",
		AutoSubscribeAll: boolPtr(true),
		Notes:            "primary test server",
	})
	if err != nil {
		t.Fatalf("Bookmark.Create failed: %v", err)
	}
	bmJSON, _ := json.Marshal(bm)
	for _, secret := range []string{"top-secret-srv-pw", "top-secret-ch-pw", "top-secret-tok"} {
		if strings.Contains(string(bmJSON), secret) {
			t.Fatalf("BookmarkDTO leaked plaintext secret %q in JSON: %s", secret, string(bmJSON))
		}
	}
	if !bm.HasServerPassword || !bm.HasChannelPassword || !bm.HasDefaultToken || bm.IdentityID != id1.ID {
		t.Fatalf("unexpected BookmarkDTO fields: %+v", bm)
	}
	if _, err := app.Bookmark.Update(ctx, UpdateBookmarkReq{IDOrName: "MainLab", Notes: strPtr("updated")}); err != nil {
		t.Fatal(err)
	}

	// --- 4. AudioDeviceService offline ---
	devs, err := app.AudioDevice.ListDevices(ctx, ListAudioDevicesReq{})
	if err != nil || len(devs.CaptureDevices) != 2 || len(devs.PlaybackDevices) != 2 {
		t.Fatalf("offline ListDevices unexpected: %+v err=%v", devs, err)
	}

	// --- 5. ConnectionService.Connect via Bookmark ---
	connResp, err := app.Connection.Connect(ctx, ConnectReq{
		BookmarkIDOrName: "MainLab",
		AutoReconnect:    boolPtr(false),
	})
	if err != nil {
		t.Fatalf("Connect via bookmark failed: %v", err)
	}
	if connResp.SessionID == "" || connResp.OwnClientID == 0 || connResp.Identity.UID != id1.UID || connResp.BookmarkID != bm.ID {
		t.Fatalf("unexpected ConnectResp: %+v", connResp)
	}
	// Second concurrent/duplicate Connect must fail with ALREADY_CONNECTED.
	if _, err := app.Connection.Connect(ctx, ConnectReq{Address: srv.Addr()}); CodeOf(err) != ErrCodeAlreadyConnected {
		t.Fatalf("expected ALREADY_CONNECTED, got %v", err)
	}
	// Wrong SessionID must fail with SESSION_MISMATCH.
	if _, err := app.Channel.GetTree(ctx, GetChannelTreeReq{SessionID: "sess_wrong"}); CodeOf(err) != ErrCodeSessionMismatch {
		t.Fatalf("expected SESSION_MISMATCH, got %v", err)
	}

	// Verify Ready + ChannelTreeSnapshot events arrived.
	var sawReady, sawSnap bool
	waitForEvent(t, evCh, 2*time.Second, func(ev Event) bool {
		if ev.Name == EventReady {
			sawReady = true
		}
		if ev.Name == EventChannelTreeSnapshot {
			sawSnap = true
		}
		return sawReady && sawSnap
	})

	// --- 6. ChannelService & ChatService ---
	tree, err := app.Channel.GetTree(ctx, GetChannelTreeReq{})
	if err != nil || len(tree.Tree) < 4 || tree.OwnClientID != connResp.OwnClientID {
		t.Fatalf("unexpected GetTree: %+v err=%v", tree, err)
	}
	// Wrong channel password returns TS3_INVALID_PASSWORD.
	if _, err := app.Channel.Join(ctx, JoinChannelReq{ChannelName: "Locked", Password: "wrong"}); CodeOf(err) != ErrCodeTS3InvalidPassword {
		t.Fatalf("expected TS3_INVALID_PASSWORD, got %v", err)
	}
	joinResp, err := app.Channel.Join(ctx, JoinChannelReq{ChannelName: "饥"})
	if err != nil || !joinResp.Channel.VoiceEncrypted || joinResp.Channel.ID != 2 {
		t.Fatalf("Join encrypted channel failed: %+v err=%v", joinResp, err)
	}
	chDetail, err := app.Channel.GetChannel(ctx, GetChannelReq{ChannelID: 2, RefreshDescription: true})
	if err != nil || chDetail.Channel.Description != "Mock Channel Description" {
		t.Fatalf("GetChannel with RefreshDescription failed: %+v err=%v", chDetail, err)
	}
	clDetail, err := app.Channel.GetClient(ctx, GetClientReq{ClientName: "Alice", RefreshVariables: true, RefreshConnectionInfo: true})
	if err != nil || clDetail.Client.ConnectionsTotal != 42 || clDetail.ConnectionStats == nil {
		t.Fatalf("GetClient(Alice) failed: %+v err=%v", clDetail, err)
	}

	if _, err := app.Chat.SendServerMessage(ctx, SendServerMessageReq{Message: "srv msg"}); err != nil {
		t.Fatal(err)
	}
	if _, err := app.Chat.SendChannelMessage(ctx, SendChannelMessageReq{Message: "ch msg"}); err != nil {
		t.Fatal(err)
	}
	if _, err := app.Chat.SendPrivateMessage(ctx, SendPrivateMessageReq{TargetClientName: "Alice", Message: "pm msg"}); err != nil {
		t.Fatal(err)
	}
	if _, err := app.Chat.PokeClient(ctx, PokeClientReq{TargetClientName: "Alice", Message: "poke!"}); err != nil {
		t.Fatal(err)
	}
	var sawText, sawPoke bool
	waitForEvent(t, evCh, 2*time.Second, func(ev Event) bool {
		if ev.Name == EventTextMessage {
			sawText = true
		}
		if ev.Name == EventPoke {
			sawPoke = true
		}
		return sawText && sawPoke
	})

	// Test 524 flooding error propagation with RetryAfterMs.
	srv.InjectFlood("sendtextmessage", 1, "you may retry in 250 ms")
	_, floodErr := app.Chat.SendChannelMessage(ctx, SendChannelMessageReq{Message: "flooded"})
	var seFlood *Error
	if !errors.As(floodErr, &seFlood) || seFlood.Code != ErrCodeTS3Flooding || seFlood.RetryAfterMs != 250 {
		t.Fatalf("expected TS3_FLOODING with 250ms retry hint, got %v", floodErr)
	}

	// Test online privilege key redemption (empty rejected, invalid mapped, valid accepted).
	if _, err := app.Connection.UsePrivilegeKey(ctx, UsePrivilegeKeyReq{Token: "   "}); CodeOf(err) != ErrCodeInvalidArgument {
		t.Fatalf("expected INVALID_ARGUMENT for empty token, got %v", err)
	}
	srv.SetAskForPrivilegeKey(true, "SECRET-KEY-42")
	if _, err := app.Connection.UsePrivilegeKey(ctx, UsePrivilegeKeyReq{Token: "WRONG"}); CodeOf(err) != ErrCodeTS3InvalidPrivilegeKey {
		t.Fatalf("expected TS3_INVALID_PRIVILEGE_KEY for wrong token, got %v", err)
	}
	if _, err := app.Connection.UsePrivilegeKey(ctx, UsePrivilegeKeyReq{Token: "  SECRET-KEY-42  "}); err != nil {
		t.Fatalf("UsePrivilegeKey valid failed: %v", err)
	}
	if cmd, tok := srv.LastTokenUsed(); cmd != "tokenuse" || tok != "SECRET-KEY-42" {
		t.Fatalf("unexpected token command recorded by mock: cmd=%q tok=%q", cmd, tok)
	}

	// --- 7. VoiceService, AudioDeviceService hot-switch, and synthetic Opus TX ---
	if _, err := app.Voice.SetCaptureMode(ctx, SetCaptureModeReq{Mode: CaptureModeContinuous}); err != nil {
		t.Fatal(err)
	}
	frame := make([]float32, 960)
	for i := range frame {
		frame[i] = float32(0.1 * math.Sin(2*math.Pi*440*float64(i)/48000))
	}
	for i := 0; i < 4; i++ {
		if err := app.SendSyntheticVoiceFrame(frame, 1); err != nil {
			t.Fatalf("SendSyntheticVoiceFrame[%d]: %v", i, err)
		}
	}
	_ = app.FlushVoiceTX()
	waitForCondition(t, 2*time.Second, "mock server to receive encrypted C2S voice frames", func() bool {
		return srv.VoiceRxCount() > 0
	})

	if _, err := app.AudioDevice.SetInputDevice(ctx, SetAudioDeviceReq{DeviceID: "mic-usb"}); err != nil {
		t.Fatal(err)
	}
	if _, err := app.AudioDevice.SetInputDevice(ctx, SetAudioDeviceReq{DeviceID: "nonexistent-mic"}); CodeOf(err) != ErrCodeNotFound {
		t.Fatalf("expected NOT_FOUND for unknown mic, got %v", err)
	}
	if _, err := app.Voice.SetInputMuted(ctx, SetMuteReq{Muted: boolPtr(true)}); err != nil {
		t.Fatal(err)
	}
	if _, err := app.Voice.SetOutputMuted(ctx, SetMuteReq{Muted: boolPtr(true)}); err != nil {
		t.Fatal(err)
	}
	if _, err := app.Voice.SetInputMuted(ctx, SetMuteReq{}); err != nil { // toggle back false
		t.Fatal(err)
	}
	if _, err := app.Voice.SetOutputMuted(ctx, SetMuteReq{}); err != nil { // toggle back false
		t.Fatal(err)
	}
	if _, err := app.Voice.SetNoiseSuppression(ctx, SetNoiseSuppressionReq{Level: NoiseSuppressionHigh}); err != nil {
		t.Fatal(err)
	}
	if _, err := app.Voice.SetInputGain(ctx, SetInputGainReq{GainDB: 3.5}); err != nil {
		t.Fatal(err)
	}
	if _, err := app.Voice.SetSpeechDSP(ctx, SetSpeechDSPReq{Enabled: boolPtr(true)}); err != nil {
		t.Fatal(err)
	}
	if _, err := app.Voice.SetVAD(ctx, SetVADReq{Mode: VADModeAuto, Sensitivity: f64Ptr(0.65), HangoverMs: intPtr(450)}); err != nil {
		t.Fatal(err)
	}
	if _, err := app.Voice.SetWhisperTarget(ctx, SetWhisperTargetReq{
		Target:      WhisperTargetDTO{GroupMode: false},
		ClientNames: []string{"Alice"},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := app.Voice.SetWhisperActive(ctx, SetWhisperActiveReq{Active: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := app.Voice.ClearWhisper(ctx, ClearWhisperReq{}); err != nil {
		t.Fatal(err)
	}

	// --- 8. ConnectionService.GetStats + TTL Anti-Flood Caching + Permission Degradation ---
	cBefore, sBefore := srv.ConnInfoRequests()
	st1, err := app.Connection.GetStats(ctx, GetConnectionStatsReq{RefreshServerStats: true, IncludeServer: true})
	if err != nil {
		t.Fatalf("GetStats #1 failed: %v", err)
	}
	if !st1.ServerClientStatsAvailable || !st1.ServerStatsAvailable || st1.Local.PacketsSentSpeech == 0 {
		t.Fatalf("unexpected GetStats #1: %+v", st1)
	}
	// Second immediate call within 3s TTL must NOT issue extra getconnectioninfo requests.
	st2, err := app.Connection.GetStats(ctx, GetConnectionStatsReq{RefreshServerStats: true, IncludeServer: true})
	if err != nil || !st2.ServerClientStatsAvailable {
		t.Fatalf("GetStats #2 (cached) failed: %+v err=%v", st2, err)
	}
	cAfter, sAfter := srv.ConnInfoRequests()
	if cAfter-cBefore != 1 || sAfter-sBefore != 1 {
		t.Fatalf("expected TTL to limit server stats queries to 1 each, got client=%d server=%d", cAfter-cBefore, sAfter-sBefore)
	}

	// Verify graceful degradation when server denies getconnectioninfo on a peer.
	srv.InjectPermissionDenied("getconnectioninfo")
	stDegraded, err := app.Connection.GetStats(ctx, GetConnectionStatsReq{RefreshServerStats: true})
	if err != nil || !stDegraded.Connected {
		t.Fatalf("GetStats should degrade gracefully on permission denied, got err=%v", err)
	}
	srv.InjectPermissionDenied("")

	// --- 8b. Moderation & Channel Administration (FEAT-007 / FEAT-008) ---
	if _, err := app.Channel.KickClient(ctx, KickClientReq{TargetClientID: 20, Scope: "invalid"}); CodeOf(err) != ErrCodeInvalidArgument {
		t.Fatalf("expected INVALID_ARGUMENT for invalid kick scope, got %v", err)
	}
	if _, err := app.Channel.CreateChannel(ctx, CreateChannelReq{Name: "   "}); CodeOf(err) != ErrCodeInvalidArgument {
		t.Fatalf("expected INVALID_ARGUMENT for blank channel name, got %v", err)
	}
	srv.InjectPermissionDenied("clientkick")
	if _, err := app.Channel.KickClient(ctx, KickClientReq{TargetClientName: "Alice", Scope: "channel"}); CodeOf(err) != ErrCodeTS3PermissionDenied {
		t.Fatalf("expected TS3_PERMISSION_DENIED for clientkick, got %v", err)
	}
	srv.InjectPermissionDenied("")
	if _, err := app.Channel.MoveClient(ctx, MoveClientReq{TargetClientName: "Alice", ChannelName: "Music"}); err != nil {
		t.Fatalf("MoveClient failed: %v", err)
	}
	if _, err := app.Channel.SetClientTalkPower(ctx, SetClientTalkPowerReq{TargetClientName: "Alice", Granted: true}); err != nil {
		t.Fatalf("SetClientTalkPower failed: %v", err)
	}
	if _, err := app.Channel.CreateChannel(ctx, CreateChannelReq{Name: "AdminRoom", Codec: "opus_music"}); err != nil {
		t.Fatalf("CreateChannel failed: %v", err)
	}
	newTopic := "Updated topic"
	if _, err := app.Channel.EditChannel(ctx, EditChannelReq{ChannelID: 2, Topic: &newTopic}); err != nil {
		t.Fatalf("EditChannel failed: %v", err)
	}
	if _, err := app.Channel.DeleteChannel(ctx, DeleteChannelReq{ChannelName: "AdminRoom", Force: true}); err != nil {
		t.Fatalf("DeleteChannel failed: %v", err)
	}
	// Run ban last because mock emits notifyclientleftview and removes Alice from Book.
	if _, err := app.Channel.BanClient(ctx, BanClientReq{TargetClientName: "Alice", DurationSec: 600, Reason: "test"}); err != nil {
		t.Fatalf("BanClient failed: %v", err)
	}

	// --- 9. Save current session as bookmark, Disconnect, and Reconnect on the SAME App ---
	if _, err := app.Bookmark.SaveCurrentSession(ctx, SaveCurrentSessionBookmarkReq{Name: "SavedOnline"}); err != nil {
		t.Fatalf("SaveCurrentSession failed: %v", err)
	}
	discResp, err := app.Connection.Disconnect(ctx, DisconnectReq{Reason: "done 1"})
	if err != nil || !discResp.Disconnected {
		t.Fatalf("Disconnect failed: %+v err=%v", discResp, err)
	}
	if stAfter, _ := app.Connection.GetState(ctx, GetStateReq{}); stAfter.Connected || stAfter.State != ConnectionStateDisconnected {
		t.Fatalf("expected disconnected state after Disconnect, got %+v", stAfter)
	}

	// Reconnect on the same App instance (proves App & bus stay alive across sessions).
	conn2, err := app.Connection.Connect(ctx, ConnectReq{
		BookmarkIDOrName: "SavedOnline",
		AutoReconnect:    boolPtr(false),
	})
	if err != nil || conn2.SessionID == connResp.SessionID {
		t.Fatalf("second Connect on same App failed: %+v err=%v", conn2, err)
	}
	if _, err := app.Connection.Disconnect(ctx, DisconnectReq{Reason: "done 2"}); err != nil {
		t.Fatal(err)
	}
}

func TestBatch2AdminServices(t *testing.T) {
	srv := ts3mock.Start(t)
	defer srv.Close()

	app, err := NewApp(AppOptions{
		ConfigDir:              t.TempDir(),
		DeviceManager:          ts3mock.NewAudioDeviceManager(),
		AllowCustomLicenseRoot: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	autoRec := false
	if _, err := app.Connection.Connect(ctx, ConnectReq{
		Address:       srv.Addr(),
		Nickname:      "AdminSvc",
		NoAudio:       true,
		AutoReconnect: &autoRec,
	}); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer app.Connection.Disconnect(ctx, DisconnectReq{Reason: "test done"})

	// 1. Groups DTO exposes GroupType and group mutations work by name/ID/DBID.
	tree, err := app.Channel.GetTree(ctx, GetChannelTreeReq{})
	if err != nil {
		t.Fatalf("GetTree: %v", err)
	}
	foundTemplate := false
	foundRegular := false
	for _, g := range tree.ServerGroups {
		if g.GroupType == "template" {
			foundTemplate = true
		}
		if g.GroupType == "regular" && g.ID == 6 {
			foundRegular = true
		}
	}
	if !foundTemplate || !foundRegular {
		t.Fatalf("expected template and regular server groups, got %+v", tree.ServerGroups)
	}
	if _, err := app.Channel.AddClientToServerGroup(ctx, SetClientServerGroupReq{
		TargetClientName: "Alice",
		ServerGroupID:    6,
	}); err != nil {
		t.Fatalf("AddClientToServerGroup: %v", err)
	}
	if _, err := app.Channel.RemoveClientFromServerGroup(ctx, SetClientServerGroupReq{
		ClientDatabaseID: 200,
		ServerGroupID:    6,
	}); err != nil {
		t.Fatalf("RemoveClientFromServerGroup: %v", err)
	}
	if _, err := app.Channel.SetClientChannelGroup(ctx, SetClientChannelGroupReq{
		TargetClientID: 20,
		ChannelGroupID: 5,
	}); err != nil {
		t.Fatalf("SetClientChannelGroup: %v", err)
	}

	// 2. Privilege key create / list (with enriched group & channel names) / delete.
	if _, err := app.Connection.CreatePrivilegeKey(ctx, CreatePrivilegeKeyReq{
		Type:    "channel_group",
		GroupID: 5,
	}); CodeOf(err) != ErrCodeInvalidArgument {
		t.Fatalf("expected INVALID_ARGUMENT when channelId missing, got %v", err)
	}
	sgKey, err := app.Connection.CreatePrivilegeKey(ctx, CreatePrivilegeKeyReq{
		Type:        "server_group",
		GroupID:     6,
		Description: "Admin key",
	})
	if err != nil || sgKey.Token == "" || sgKey.Key.GroupName != "Server Admin" {
		t.Fatalf("unexpected sgKey: %+v err=%v", sgKey, err)
	}
	cgKey, err := app.Connection.CreatePrivilegeKey(ctx, CreatePrivilegeKeyReq{
		Type:      "channel_group",
		GroupID:   5,
		ChannelID: 1,
	})
	if err != nil || cgKey.Token == "" || cgKey.Key.ChannelName != "Lobby" {
		t.Fatalf("unexpected cgKey: %+v err=%v", cgKey, err)
	}
	listResp, err := app.Connection.ListPrivilegeKeys(ctx, ListPrivilegeKeysReq{})
	if err != nil || len(listResp.Keys) != 2 {
		t.Fatalf("expected 2 privilege keys, got %+v err=%v", listResp, err)
	}
	if _, err := app.Connection.DeletePrivilegeKey(ctx, DeletePrivilegeKeyReq{Token: sgKey.Token}); err != nil {
		t.Fatalf("DeletePrivilegeKey: %v", err)
	}
	// Permission denied propagates as TS3_PERMISSION_DENIED.
	srv.InjectPermissionDenied("tokendelete")
	if _, err := app.Connection.DeletePrivilegeKey(ctx, DeletePrivilegeKeyReq{Token: cgKey.Token}); CodeOf(err) != ErrCodeTS3PermissionDenied {
		t.Fatalf("expected TS3_PERMISSION_DENIED, got %v", err)
	}
	srv.InjectPermissionDenied("")

	// 3. Server edit validation + live summary refresh.
	if _, err := app.Connection.EditServer(ctx, EditServerReq{}); CodeOf(err) != ErrCodeInvalidArgument {
		t.Fatalf("expected INVALID_ARGUMENT for empty EditServerReq, got %v", err)
	}
	maxCl := uint16(48)
	secLvl := uint8(14)
	info, err := app.Connection.EditServer(ctx, EditServerReq{
		Name:                        strPtr("Studio Server"),
		WelcomeMessage:              strPtr("Hello studio"),
		HostMessage:                 strPtr("Rules updated"),
		HostMessageMode:             strPtr("log"),
		Password:                    strPtr("secretpw"),
		MaxClients:                  &maxCl,
		NeededIdentitySecurityLevel: &secLvl,
	})
	if err != nil {
		t.Fatalf("EditServer: %v", err)
	}
	if info.Server.Name != "Studio Server" || info.Server.WelcomeMessage != "Hello studio" ||
		info.Server.HostMessage != "Rules updated" || info.Server.HostMessageMode != "log" ||
		info.Server.MaxClients != 48 || info.Server.HasPassword == nil || !*info.Server.HasPassword ||
		info.Server.NeededSecurityLevel == nil || *info.Server.NeededSecurityLevel != 14 {
		t.Fatalf("unexpected edited ServerSummaryDTO: %+v", info.Server)
	}

	// 4. Bans add / list / delete + validation.
	if _, err := app.Connection.AddBan(ctx, AddBanReq{Reason: "missing target"}); CodeOf(err) != ErrCodeInvalidArgument {
		t.Fatalf("expected INVALID_ARGUMENT for empty ban target, got %v", err)
	}
	if _, err := app.Connection.AddBan(ctx, AddBanReq{UID: "badUID=", DurationSec: 600, Reason: "abuse"}); err != nil {
		t.Fatalf("AddBan: %v", err)
	}
	bans, err := app.Connection.ListBans(ctx, ListBansReq{})
	if err != nil || len(bans.Bans) != 1 || bans.Bans[0].UID != "badUID=" {
		t.Fatalf("unexpected ListBans: %+v err=%v", bans, err)
	}
	if _, err := app.Connection.DeleteBan(ctx, DeleteBanReq{BanID: bans.Bans[0].BanID}); err != nil {
		t.Fatalf("DeleteBan: %v", err)
	}
	if _, err := app.Connection.DeleteBan(ctx, DeleteBanReq{BanID: 9999}); CodeOf(err) != ErrCodeNotFound {
		t.Fatalf("expected NOT_FOUND for invalid ban id, got %v", err)
	}
}

func waitForCondition(t *testing.T, timeout time.Duration, desc string, pred func() bool) {
	t.Helper()
	if pred() {
		return
	}
	deadline := time.Now().Add(timeout)
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for time.Now().Before(deadline) {
		<-ticker.C
		if pred() {
			return
		}
	}
	if !pred() {
		t.Fatalf("timed out after %s waiting for %s", timeout, desc)
	}
}

func waitForEvent(t *testing.T, ch <-chan Event, timeout time.Duration, pred func(Event) bool) {
	t.Helper()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		select {
		case ev, ok := <-ch:
			if !ok {
				t.Fatal("event channel closed before predicate matched")
			}
			if pred(ev) {
				return
			}
		case <-timer.C:
			t.Fatalf("timed out after %s waiting for event", timeout)
		}
	}
}

func drainFor(ch <-chan Event, dur time.Duration, fn func(Event)) {
	timer := time.NewTimer(dur)
	defer timer.Stop()
	for {
		select {
		case ev, ok := <-ch:
			if !ok {
				return
			}
			fn(ev)
		case <-timer.C:
			return
		}
	}
}
