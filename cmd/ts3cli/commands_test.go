package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ts3client/book"
	"ts3client/client"
	"ts3client/protocol"
	"ts3client/storage"
	"ts3client/voice/pipeline"
)

func TestSplitAndCutArgs(t *testing.T) {
	args := splitArgs(`"Voice Room" secret123`)
	if len(args) != 2 || args[0] != "Voice Room" || args[1] != "secret123" {
		t.Fatalf("unexpected splitArgs: %#v", args)
	}
	args = splitArgs(`饥`)
	if len(args) != 1 || args[0] != "饥" {
		t.Fatalf("unexpected unicode splitArgs: %#v", args)
	}

	first, rest := cutFirstArg(`"Alice Smith" hello world`)
	if first != "Alice Smith" || rest != "hello world" {
		t.Fatalf("unexpected cutFirstArg quoted: %q / %q", first, rest)
	}
	first, rest = cutFirstArg(`/pm 12 hi there`)
	if first != "/pm" || rest != "12 hi there" {
		t.Fatalf("unexpected cutFirstArg plain: %q / %q", first, rest)
	}
}

func TestParseOnOffAndResolvers(t *testing.T) {
	if v, err := parseOnOff("", false); err != nil || !v {
		t.Fatalf("toggle false -> want true, got %v err=%v", v, err)
	}
	if v, err := parseOnOff("off", true); err != nil || v {
		t.Fatalf("off -> want false, got %v err=%v", v, err)
	}
	if _, err := parseOnOff("maybe", false); err == nil {
		t.Fatal("expected error for invalid on/off token")
	}

	b := book.New()
	b.Apply(&protocol.ChannelList{ChannelId: 16, Name: "饥", IsUnencrypted: false})
	b.Apply(&protocol.ClientEnterView{ClientId: 7, TargetChannelId: 16, Name: "Alice"})

	if ch, err := resolveChannel(b, "16"); err != nil || ch.Name != "饥" {
		t.Fatalf("resolveChannel by id failed: %v %+v", err, ch)
	}
	if ch, err := resolveChannel(b, "饥"); err != nil || ch.Id != 16 {
		t.Fatalf("resolveChannel by name failed: %v %+v", err, ch)
	}
	if cl, err := resolveClient(b, "alice"); err != nil || cl.Id != 7 {
		t.Fatalf("resolveClient case-insensitive failed: %v %+v", err, cl)
	}
}

func runCLITest(t *testing.T, args ...string) (string, string, error) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	err := runCLI(context.Background(), args, strings.NewReader(""), &stdout, &stderr)
	return stdout.String(), stderr.String(), err
}

func TestCLIIdentityBookmarkAndSettingsSubcommands(t *testing.T) {
	dir1 := t.TempDir()
	dir2 := t.TempDir()

	// 1. Identity lifecycle: create -> list -> show -> update -> mine -> export -> import into dir2 -> delete.
	out, _, err := runCLITest(t, "-config-dir", dir1, "identity", "create", "-name", "Main", "-nick", "Alice", "-level", "8")
	if err != nil || !strings.Contains(out, "Created identity") {
		t.Fatalf("identity create failed: out=%q err=%v", out, err)
	}
	out, _, err = runCLITest(t, "-config-dir", dir1, "identity", "list")
	if err != nil || !strings.Contains(out, `"Main"`) || !strings.Contains(out, "*") {
		t.Fatalf("identity list unexpected: out=%q err=%v", out, err)
	}
	out, _, err = runCLITest(t, "-config-dir", dir1, "identity", "show", "Main")
	if err != nil || !strings.Contains(out, "UID") || !strings.Contains(out, "Alice") {
		t.Fatalf("identity show unexpected: out=%q err=%v", out, err)
	}
	if _, _, err := runCLITest(t, "-config-dir", dir1, "identity", "update", "Main", "-name", "Primary", "-nick", "Alice2"); err != nil {
		t.Fatalf("identity update failed: %v", err)
	}
	if _, _, err := runCLITest(t, "-config-dir", dir1, "identity", "mine", "Primary", "-level", "11"); err != nil {
		t.Fatalf("identity mine failed: %v", err)
	}

	iniFile := filepath.Join(t.TempDir(), "primary.ini")
	if _, _, err := runCLITest(t, "-config-dir", dir1, "identity", "export", "Primary", iniFile); err != nil {
		t.Fatalf("identity export failed: %v", err)
	}
	if _, _, err := runCLITest(t, "-config-dir", dir2, "identity", "import", iniFile, "-default"); err != nil {
		t.Fatalf("identity import failed: %v", err)
	}

	st1, _ := storage.Open(storage.Options{Dir: dir1})
	st2, _ := storage.Open(storage.Options{Dir: dir2})
	p1, err := st1.Identities.Find("Primary")
	if err != nil {
		t.Fatal(err)
	}
	p2, err := st2.Identities.Find("Primary")
	if err != nil {
		t.Fatal(err)
	}
	if p1.UID != p2.UID || p1.SecurityLevel < 11 || p2.SecurityLevel != p1.SecurityLevel {
		t.Fatalf("CLI export/import UID or level mismatch: p1=%+v p2=%+v", p1, p2)
	}

	// 2. Bookmark lifecycle (ensure secrets are masked in show output).
	if _, _, err := runCLITest(t, "-config-dir", dir1, "bookmark", "add",
		"-name", "Squad",
		"-host", "squad.example.invalid:9989",
		"-password", "super-secret-pw",
		"-channel", "/Voice",
		"-channel-password", "ch-secret-pw",
		"-token", "priv-tok",
		"-identity", "Primary",
		"-nick", "Commander",
		"-auto-subscribe=false",
	); err != nil {
		t.Fatalf("bookmark add failed: %v", err)
	}
	bmShow, _, err := runCLITest(t, "-config-dir", dir1, "bookmark", "show", "Squad")
	if err != nil {
		t.Fatalf("bookmark show failed: %v", err)
	}
	for _, secret := range []string{"super-secret-pw", "ch-secret-pw", "priv-tok"} {
		if strings.Contains(bmShow, secret) {
			t.Fatalf("bookmark show leaked secret %q:\n%s", secret, bmShow)
		}
	}
	if !strings.Contains(bmShow, "**** (set)") || !strings.Contains(bmShow, p1.ID) {
		t.Fatalf("bookmark show missing masked indicator or bound identity:\n%s", bmShow)
	}
	if _, _, err := runCLITest(t, "-config-dir", dir1, "bookmark", "edit", "Squad", "-nick", "Leader", "-auto-subscribe=true"); err != nil {
		t.Fatalf("bookmark edit failed: %v", err)
	}
	bm, err := st1.Bookmarks.Find("Squad")
	if err != nil || bm.Nickname != "Leader" || !bm.AutoSubscribeAll || bm.ServerPassword != "super-secret-pw" {
		t.Fatalf("bookmark edit did not preserve/update expected fields: %+v err=%v", bm, err)
	}
	if _, _, err := runCLITest(t, "-config-dir", dir1, "bookmark", "delete", "Squad"); err != nil {
		t.Fatalf("bookmark delete failed: %v", err)
	}

	// 3. Settings lifecycle.
	if _, _, err := runCLITest(t, "-config-dir", dir1, "settings", "set", "audio.capture_mode", "ptt"); err != nil {
		t.Fatalf("settings set capture_mode failed: %v", err)
	}
	if _, _, err := runCLITest(t, "-config-dir", dir1, "settings", "set", "hotkeys.push_to_talk", "CapsLock"); err != nil {
		t.Fatalf("settings set hotkey failed: %v", err)
	}
	if _, _, err := runCLITest(t, "-config-dir", dir1, "settings", "user-volume", "set", "uid_peer_1", "1.35"); err != nil {
		t.Fatalf("settings user-volume set failed: %v", err)
	}
	cfg, err := st1.Settings.Load()
	if err != nil || cfg.Audio.CaptureMode != storage.CaptureModePTT || cfg.Hotkeys.PushToTalk != "CapsLock" || cfg.Audio.UserVolumes["uid_peer_1"] != 1.35 {
		t.Fatalf("settings mismatch after CLI updates: %+v err=%v", cfg, err)
	}
	if _, _, err := runCLITest(t, "-config-dir", dir1, "settings", "reset"); err != nil {
		t.Fatalf("settings reset failed: %v", err)
	}
	cfg, _ = st1.Settings.Load()
	if cfg.Audio.CaptureMode != storage.CaptureModeVAD {
		t.Fatalf("settings reset failed: %+v", cfg)
	}
}

func TestResolveConnectPlanPrecedenceAndAutoDefaultIdentity(t *testing.T) {
	ctx := context.Background()
	var stderr bytes.Buffer

	// 1. Ephemeral mode in a fresh dir must NOT create identities.json.
	ephDir := t.TempDir()
	planEph, err := resolveConnectPlan(ctx, ephDir, []string{"-addr", "srv.example.invalid:9987", "-ephemeral"}, &stderr)
	if err != nil {
		t.Fatalf("resolveConnectPlan ephemeral: %v", err)
	}
	if planEph.IdentitySource != "ephemeral" || planEph.IdentityProfile != nil || len(planEph.IdentityUID) != 28 {
		t.Fatalf("unexpected ephemeral plan: %+v", planEph)
	}
	if _, err := os.Stat(filepath.Join(ephDir, storage.IdentitiesFileName)); !os.IsNotExist(err) {
		t.Fatalf("ephemeral mode should not persist identities.json, stat err=%v", err)
	}

	// 2. Default mode auto-creates & persists Default identity on first run, and reuses same UID on second run.
	persistDir := t.TempDir()
	plan1, err := resolveConnectPlan(ctx, persistDir, []string{"-addr", "srv.example.invalid:9987"}, &stderr)
	if err != nil {
		t.Fatalf("resolveConnectPlan #1: %v", err)
	}
	if !plan1.IdentityCreated || plan1.IdentityProfile == nil || plan1.IdentitySource != "stored" {
		t.Fatalf("expected auto-created default identity on first run: %+v", plan1)
	}
	plan2, err := resolveConnectPlan(ctx, persistDir, []string{"-addr", "srv.example.invalid:9987"}, &stderr)
	if err != nil {
		t.Fatalf("resolveConnectPlan #2: %v", err)
	}
	if plan2.IdentityCreated || plan2.IdentityUID != plan1.IdentityUID || plan2.IdentityProfile.ID != plan1.IdentityProfile.ID {
		t.Fatalf("expected second run to reuse persisted default identity: p1=%s p2=%s created=%v",
			plan1.IdentityUID, plan2.IdentityUID, plan2.IdentityCreated)
	}

	// 3. Bookmark resolution + explicit CLI overrides.
	st, _ := storage.Open(storage.Options{Dir: persistDir})
	altID, err := st.Identities.Create(ctx, storage.CreateIdentityOptions{
		Name:             "AltID",
		DefaultNickname:  "AltDefaultNick",
		MinSecurityLevel: 8,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Bookmarks.Create(storage.Bookmark{
		Name:             "Lab",
		Host:             "lab.example.invalid",
		Port:             9991,
		ServerPassword:   "bm-pw",
		DefaultChannel:   "/Room1",
		ChannelPassword:  "bm-chpw",
		IdentityID:       altID.ID,
		Nickname:         "BookmarkNick",
		DefaultToken:     "bm-tok",
		AutoSubscribeAll: false,
	}); err != nil {
		t.Fatal(err)
	}

	bmPlan, err := resolveConnectPlan(ctx, persistDir, []string{"-bookmark", "Lab"}, &stderr)
	if err != nil {
		t.Fatalf("resolveConnectPlan bookmark: %v", err)
	}
	if bmPlan.Address != "lab.example.invalid:9991" ||
		bmPlan.Nickname != "BookmarkNick" ||
		bmPlan.ServerPassword != "bm-pw" ||
		bmPlan.DefaultChannel != "/Room1" ||
		bmPlan.ChannelPassword != "bm-chpw" ||
		bmPlan.DefaultToken != "bm-tok" ||
		bmPlan.AutoSubscribeAll ||
		bmPlan.IdentityUID != altID.UID {
		t.Fatalf("bookmark connect plan mismatch: %+v", bmPlan)
	}

	// Explicit flags override bookmark defaults.
	bmOverride, err := resolveConnectPlan(ctx, persistDir, []string{"-bookmark", "Lab", "-nick", "OverrideNick", "-auto-subscribe=true"}, &stderr)
	if err != nil {
		t.Fatalf("resolveConnectPlan bookmark override: %v", err)
	}
	if bmOverride.Nickname != "OverrideNick" || !bmOverride.AutoSubscribeAll {
		t.Fatalf("explicit flags did not override bookmark: nick=%q autoSub=%v", bmOverride.Nickname, bmOverride.AutoSubscribeAll)
	}

	// 4. Conflicting identity flags must fail cleanly.
	if _, err := resolveConnectPlan(ctx, persistDir, []string{"-addr", "srv.example.invalid", "-ephemeral", "-identity-id", "AltID"}, &stderr); err == nil {
		t.Fatal("expected error for mutually exclusive -ephemeral and -identity-id")
	}
}

func TestREPLBookmarkSaveAndInfoIdentity(t *testing.T) {
	st, err := storage.Open(storage.Options{Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	prof, _, err := st.Identities.EnsureDefault(context.Background(), 8)
	if err != nil {
		t.Fatal(err)
	}
	cli, err := client.New(client.Config{Address: "repl.example.invalid:9987", Nickname: "ReplUser"})
	if err != nil {
		t.Fatal(err)
	}
	defer cli.Close()

	sess := &sessionContext{
		Store:            st,
		Address:          "repl.example.invalid:9988",
		Nickname:         "ReplUser",
		ServerPassword:   "pw1",
		DefaultChannel:   "/Lobby",
		AutoSubscribeAll: true,
		IdentityProfile:  &prof,
		IdentityUID:      prof.UID,
		IdentityLevel:    prof.SecurityLevel,
		IdentitySource:   "stored",
	}

	_, infoOut, err := executeLineWithSession(context.Background(), cli, sess, "/info identity")
	if err != nil || !strings.Contains(infoOut, prof.UID) || !strings.Contains(infoOut, prof.Name) {
		t.Fatalf("/info identity unexpected: out=%q err=%v", infoOut, err)
	}

	_, saveOut, err := executeLineWithSession(context.Background(), cli, sess, "/bookmark save MySession")
	if err != nil || !strings.Contains(saveOut, "MySession") {
		t.Fatalf("/bookmark save failed: out=%q err=%v", saveOut, err)
	}
	bm, err := st.Bookmarks.Find("MySession")
	if err != nil || bm.Address() != "repl.example.invalid:9988" || bm.IdentityID != prof.ID || bm.ServerPassword != "pw1" {
		t.Fatalf("saved REPL bookmark mismatch: %+v err=%v", bm, err)
	}
}

func TestREPLVoiceCommandsAndSettingsPersistence(t *testing.T) {
	dir := t.TempDir()
	st, err := storage.Open(storage.Options{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}

	// Verify -no-audio / -input-device / -output-device plan resolution.
	var stderr bytes.Buffer
	plan, err := resolveConnectPlan(context.Background(), dir, []string{
		"-addr", "voice.example.invalid",
		"-ephemeral",
		"-no-audio",
		"-input-device", "MicA",
		"-output-device", "SpkB",
	}, &stderr)
	if err != nil {
		t.Fatalf("resolveConnectPlan voice flags: %v", err)
	}
	if !plan.NoAudio || plan.AudioSettings.InputDevice != "MicA" || plan.AudioSettings.OutputDevice != "SpkB" {
		t.Fatalf("unexpected voice plan fields: noAudio=%v audio=%+v", plan.NoAudio, plan.AudioSettings)
	}

	cli, err := client.New(client.Config{
		Address:  "voice.example.invalid:9987",
		Nickname: "VoiceCLI",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer cli.Close()

	// Populate Book with sample channels & clients so /whisper and /vol can resolve by name/id.
	cli.Book().Apply(&protocol.ChannelList{ChannelId: 2, Name: "饥", IsUnencrypted: false})
	aliceUID := protocol.Uid("aliceUID123=")
	cli.Book().Apply(&protocol.ClientEnterView{
		ClientId:        15,
		TargetChannelId: 2,
		Name:            "Alice",
		Uid:             aliceUID,
	})

	sess := &sessionContext{Store: st}
	ctx := context.Background()

	// /mode ptt -> persisted
	if _, out, err := executeLineWithSession(ctx, cli, sess, "/mode ptt"); err != nil || !strings.Contains(out, "ptt") {
		t.Fatalf("/mode ptt failed: out=%q err=%v", out, err)
	}
	if cli.VoiceStatus().CaptureMode != storage.CaptureModePTT {
		t.Fatalf("expected CaptureModePTT, got %s", cli.VoiceStatus().CaptureMode)
	}

	// /vad -38.5 250 -> switches to manual mode and persists
	if _, out, err := executeLineWithSession(ctx, cli, sess, "/vad -38.5 250"); err != nil || !strings.Contains(out, "-38.5") {
		t.Fatalf("/vad failed: out=%q err=%v", out, err)
	}
	if stCfg, err := st.Settings.Load(); err != nil || stCfg.Audio.VADMode != storage.VADModeManual || stCfg.Audio.VADThresholdDB != -38.5 || stCfg.Audio.VADHangoverMs != 250 || stCfg.Audio.CaptureMode != storage.CaptureModePTT {
		t.Fatalf("settings persistence mismatch: %+v err=%v", stCfg.Audio, err)
	}
	// /vad auto 75 600 -> switches to auto mode (0.75 sensitivity, 600ms hangover) and persists
	if _, out, err := executeLineWithSession(ctx, cli, sess, "/vad auto 75 600"); err != nil || !strings.Contains(out, "auto") || !strings.Contains(out, "0.75") {
		t.Fatalf("/vad auto failed: out=%q err=%v", out, err)
	}
	if stCfg, err := st.Settings.Load(); err != nil || stCfg.Audio.VADMode != storage.VADModeAuto || stCfg.Audio.VADSensitivity != 0.75 || stCfg.Audio.VADHangoverMs != 600 {
		t.Fatalf("auto vad persistence mismatch: %+v err=%v", stCfg.Audio, err)
	}
	if _, out, err := executeLineWithSession(ctx, cli, sess, "/vad"); err != nil || !strings.Contains(out, "mode=auto") {
		t.Fatalf("/vad status failed: out=%q err=%v", out, err)
	}

	// /ptt on & /ptt off
	if _, out, err := executeLineWithSession(ctx, cli, sess, "/ptt on"); err != nil || !strings.Contains(out, "PTT=on") {
		t.Fatalf("/ptt on failed: out=%q err=%v", out, err)
	}
	if _, out, err := executeLineWithSession(ctx, cli, sess, "/ptt off"); err != nil || !strings.Contains(out, "PTT=off") {
		t.Fatalf("/ptt off failed: out=%q err=%v", out, err)
	}

	// /vol master 1.5 & /vol user Alice 0.75 & /vol reset Alice
	if _, out, err := executeLineWithSession(ctx, cli, sess, "/vol master 1.5"); err != nil || !strings.Contains(out, "1.50") {
		t.Fatalf("/vol master failed: out=%q err=%v", out, err)
	}
	if _, out, err := executeLineWithSession(ctx, cli, sess, "/vol user Alice 0.75"); err != nil || !strings.Contains(out, "0.75") {
		t.Fatalf("/vol user failed: out=%q err=%v", out, err)
	}
	if stCfg, err := st.Settings.Load(); err != nil || stCfg.Audio.MasterVolume != 1.5 || stCfg.Audio.UserVolumes[string(aliceUID)] != 0.75 {
		t.Fatalf("persisted volume mismatch: %+v err=%v", stCfg.Audio, err)
	}
	if _, _, err := executeLineWithSession(ctx, cli, sess, "/vol reset Alice"); err != nil {
		t.Fatalf("/vol reset failed: %v", err)
	}

	// /whisper client, channel, group, on, off, clear
	if _, out, err := executeLineWithSession(ctx, cli, sess, "/whisper client Alice"); err != nil || !strings.Contains(out, "NP=0") {
		t.Fatalf("/whisper client failed: out=%q err=%v", out, err)
	}
	if _, out, err := executeLineWithSession(ctx, cli, sess, "/whisper on"); err != nil || !strings.Contains(out, "Whisper=on") {
		t.Fatalf("/whisper on failed: out=%q err=%v", out, err)
	}
	if _, out, err := executeLineWithSession(ctx, cli, sess, "/whisper off"); err != nil || !strings.Contains(out, "Whisper=off") {
		t.Fatalf("/whisper off failed: out=%q err=%v", out, err)
	}
	if _, out, err := executeLineWithSession(ctx, cli, sess, "/whisper channel 饥"); err != nil || !strings.Contains(out, "#2") {
		t.Fatalf("/whisper channel failed: out=%q err=%v", out, err)
	}
	if _, out, err := executeLineWithSession(ctx, cli, sess, "/whisper group servergroup all 6"); err != nil || !strings.Contains(out, "NP=1") {
		t.Fatalf("/whisper group failed: out=%q err=%v", out, err)
	}
	if _, _, err := executeLineWithSession(ctx, cli, sess, "/whisper clear"); err != nil {
		t.Fatalf("/whisper clear failed: %v", err)
	}

	// /voice status, /voice dsp on/off (persisted), /voice log on, /voice meter
	if _, out, err := executeLineWithSession(ctx, cli, sess, "/voice status"); err != nil || !strings.Contains(out, "Voice Status") || !strings.Contains(out, "DSP=false") {
		t.Fatalf("/voice status failed: out=%q err=%v", out, err)
	}
	if _, out, err := executeLineWithSession(ctx, cli, sess, "/voice dsp on"); err != nil || !cli.VoiceStatus().SpeechDSPEnabled || !strings.Contains(out, "DSP=on") {
		t.Fatalf("/voice dsp on failed: out=%q err=%v", out, err)
	}
	if stCfg, err := st.Settings.Load(); err != nil || !stCfg.Audio.SpeechDSPEnabled {
		t.Fatalf("expected SpeechDSPEnabled=true persisted, got %+v err=%v", stCfg.Audio, err)
	}
	if _, out, err := executeLineWithSession(ctx, cli, sess, "/voice dsp off"); err != nil || cli.VoiceStatus().SpeechDSPEnabled || !strings.Contains(out, "DSP=off") {
		t.Fatalf("/voice dsp off failed: out=%q err=%v", out, err)
	}
	if stCfg, err := st.Settings.Load(); err != nil || stCfg.Audio.SpeechDSPEnabled {
		t.Fatalf("expected SpeechDSPEnabled=false persisted, got %+v err=%v", stCfg.Audio, err)
	}
	if _, out, err := executeLineWithSession(ctx, cli, sess, "/voice log on"); err != nil || !sess.isVoiceLogEnabled() || !strings.Contains(out, "true") {
		t.Fatalf("/voice log on failed: out=%q err=%v", out, err)
	}
	if _, out, err := executeLineWithSession(ctx, cli, sess, "/voice meter once"); err != nil || !strings.Contains(out, "rms=") || !strings.Contains(out, "prob=") || sess.isMeterActive() {
		t.Fatalf("/voice meter once (auto) failed: out=%q active=%v err=%v", out, sess.isMeterActive(), err)
	}
	if _, out, err := executeLineWithSession(ctx, cli, sess, "/voice meter"); err != nil || !strings.Contains(out, "rms=") || !sess.isMeterActive() {
		t.Fatalf("/voice meter toggle on failed: out=%q active=%v err=%v", out, sess.isMeterActive(), err)
	}
	if _, out, err := executeLineWithSession(ctx, cli, sess, "/voice meter"); err != nil || !strings.Contains(out, "meter=off") || sess.isMeterActive() {
		t.Fatalf("/voice meter toggle off failed: out=%q active=%v err=%v", out, sess.isMeterActive(), err)
	}
	sess.cancelTimers()
}

func TestLiveVoiceMeterRenderingAndEventInterleaving(t *testing.T) {
	cli, err := client.New(client.Config{
		Address:  "meter.example.invalid:9987",
		Nickname: "MeterBot",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer cli.Close()
	cli.SetVADMode(storage.VADModeManual, 0.5)
	cli.SetVAD(-45.0, 500*time.Millisecond)

	var buf bytes.Buffer
	out := &cliOutput{w: &buf}
	sess := &sessionContext{}

	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

	// When meter is off, AudioLevelEvent must produce zero output.
	renderEvent(client.AudioLevelEvent{
		BaseEvent: client.BaseEvent{At: t0},
		Level:     pipeline.AudioLevel{RMSDB: -30.0, PeakDB: -22.0, Active: true},
	}, cli, sess, out)
	if buf.Len() != 0 {
		t.Fatalf("expected no output while meter is off, got %q", buf.String())
	}

	// Turn live meter ON and verify throttled in-place '\r' rendering with VAD '|' marker.
	sess.setMeterActive(true)
	renderEvent(client.AudioLevelEvent{
		BaseEvent: client.BaseEvent{At: t0},
		Level:     pipeline.AudioLevel{RMSDB: -32.0, PeakDB: -24.0, Active: true},
	}, cli, sess, out)
	// Within 100ms throttle window -> skipped.
	renderEvent(client.AudioLevelEvent{
		BaseEvent: client.BaseEvent{At: t0.Add(40 * time.Millisecond)},
		Level:     pipeline.AudioLevel{RMSDB: -20.0, PeakDB: -15.0, Active: true},
	}, cli, sess, out)
	if strings.Contains(buf.String(), "-20.0") {
		t.Fatalf("expected second event within 100ms throttle window to be skipped, got %q", buf.String())
	}

	// Past 100ms -> refreshed in-place with '\r'.
	renderEvent(client.AudioLevelEvent{
		BaseEvent: client.BaseEvent{At: t0.Add(120 * time.Millisecond)},
		Level:     pipeline.AudioLevel{RMSDB: -25.0, PeakDB: -18.0, Active: true, Whispering: true},
	}, cli, sess, out)
	rendered := buf.String()
	if !strings.Contains(rendered, "\r[") || !strings.Contains(rendered, "|") || !strings.Contains(rendered, "thr=-45.0") || !strings.Contains(rendered, "(WHISP)") {
		t.Fatalf("unexpected live meter output: %q", rendered)
	}

	// Interleaved async text message must clear the meter line cleanly and end with newline.
	renderEvent(client.TextMessageEvent{
		BaseEvent:   client.BaseEvent{At: t0.Add(150 * time.Millisecond)},
		TargetMode:  protocol.TextMessageTargetModeChannel,
		InvokerID:   3,
		InvokerName: "Bob",
		Message:     "hello",
	}, cli, sess, out)
	if !strings.Contains(buf.String(), "[CHANNEL] Bob(3): hello\n") {
		t.Fatalf("interleaved message missing or garbled: %q", buf.String())
	}

	// Switch to Auto VAD mode and verify live meter prints noise floor (nf=) and neural probability (prob=).
	cli.SetVADMode(storage.VADModeAuto, 0.6)
	renderEvent(client.AudioLevelEvent{
		BaseEvent: client.BaseEvent{At: t0.Add(300 * time.Millisecond)},
		Level:     pipeline.AudioLevel{RMSDB: -54.0, PeakDB: -46.0, NoiseFloorDB: -66.5, SpeechProb: 0.84, Active: true},
	}, cli, sess, out)
	if !strings.Contains(buf.String(), "nf=-66.5") || !strings.Contains(buf.String(), "prob=0.84") {
		t.Fatalf("expected auto meter nf/prob output, got %q", buf.String())
	}

	// Timed meter stops cleanly and invokes callback.
	stoppedCh := make(chan string, 1)
	sess.onMeterStopped = func(reason string) {
		out.FinishMeter(reason)
		stoppedCh <- reason
	}
	sess.startTimedMeter(30 * time.Millisecond)
	select {
	case reason := <-stoppedCh:
		if !strings.Contains(reason, "stopped") || sess.isMeterActive() {
			t.Fatalf("unexpected timed stop state: reason=%q active=%v", reason, sess.isMeterActive())
		}
	case <-time.After(1 * time.Second):
		t.Fatal("timed meter did not stop as expected")
	}
}

func TestVoiceNSAndGainCommandsAndSettingsPersistence(t *testing.T) {
	ctx := context.Background()
	st, err := storage.Open(storage.Options{Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defAudio := storage.DefaultSettings().Audio
	cli, err := client.New(client.Config{
		Address: "127.0.0.1:9987",
		Voice: client.VoiceConfig{
			Enabled:       false,
			AudioSettings: &defAudio,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer cli.Close()
	sess := &sessionContext{Store: st}

	// Default NS=medium, InputGain=0.0 dB.
	if vs := cli.VoiceStatus(); vs.NoiseSuppression != storage.NoiseSuppressionMedium || vs.InputGainDB != 0 {
		t.Fatalf("unexpected defaults: ns=%s gain=%.1f", vs.NoiseSuppression, vs.InputGainDB)
	}

	// /voice ns high -> persisted.
	_, out, err := executeLineWithSession(ctx, cli, sess, "/voice ns high")
	if err != nil || !strings.Contains(out, "RNNoise)=high") {
		t.Fatalf("/voice ns high failed: out=%q err=%v", out, err)
	}
	if cli.VoiceStatus().NoiseSuppression != storage.NoiseSuppressionHigh {
		t.Fatalf("expected live NS=high, got %s", cli.VoiceStatus().NoiseSuppression)
	}

	// /voice ns off -> persisted.
	_, out, err = executeLineWithSession(ctx, cli, sess, "/voice ns off")
	if err != nil || !strings.Contains(out, "RNNoise)=off") {
		t.Fatalf("/voice ns off failed: out=%q err=%v", out, err)
	}

	// /voice ns on -> restores medium.
	_, out, err = executeLineWithSession(ctx, cli, sess, "/voice ns on")
	if err != nil || !strings.Contains(out, "RNNoise)=medium") {
		t.Fatalf("/voice ns on failed: out=%q err=%v", out, err)
	}

	// /voice gain -4.5 -> persisted.
	_, out, err = executeLineWithSession(ctx, cli, sess, "/voice gain -4.5")
	if err != nil || !strings.Contains(out, "-4.5 dB") {
		t.Fatalf("/voice gain -4.5 failed: out=%q err=%v", out, err)
	}
	if cli.VoiceStatus().InputGainDB != -4.5 {
		t.Fatalf("expected live gain=-4.5, got %.2f", cli.VoiceStatus().InputGainDB)
	}

	// Verify persisted settings.json.
	saved, err := st.Settings.Load()
	if err != nil {
		t.Fatal(err)
	}
	if saved.Audio.NoiseSuppression != storage.NoiseSuppressionMedium || saved.Audio.InputGainDB != -4.5 {
		t.Fatalf("persisted audio settings mismatch: ns=%s gain=%.2f", saved.Audio.NoiseSuppression, saved.Audio.InputGainDB)
	}

	// /voice gain reset -> 0.0 dB.
	if _, _, err := executeLineWithSession(ctx, cli, sess, "/voice gain reset"); err != nil {
		t.Fatalf("/voice gain reset failed: %v", err)
	}
	if cli.VoiceStatus().InputGainDB != 0 {
		t.Fatalf("expected gain=0 after reset, got %.2f", cli.VoiceStatus().InputGainDB)
	}

	// /voice status includes NS= and gain=.
	_, statusOut, err := executeLineWithSession(ctx, cli, sess, "/voice status")
	if err != nil || !strings.Contains(statusOut, "NS=medium") || !strings.Contains(statusOut, "gain=+0.0dB") {
		t.Fatalf("unexpected /voice status output: %q err=%v", statusOut, err)
	}

	// Invalid arguments rejected cleanly.
	if _, _, err := executeLineWithSession(ctx, cli, sess, "/voice ns invalid"); err == nil {
		t.Fatal("expected error for invalid /voice ns preset")
	}
	if _, _, err := executeLineWithSession(ctx, cli, sess, "/voice gain 50"); err == nil {
		t.Fatal("expected error for out-of-range /voice gain")
	}
}
