package main

import (
	"bytes"
	"context"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ts3client/internal/ts3mock"
	"ts3client/service"
)

// TestCLIConsumesOnlyServicePackage enforces the Milestone 5 layering contract:
// production files in cmd/ts3cli may only import ts3client/service (plus stdlib),
// never coupling directly to client/, book/, storage/, voice/, transport/, protocol/, or internal/.
func TestCLIConsumesOnlyServicePackage(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		for _, imp := range f.Imports {
			path := strings.Trim(imp.Path.Value, `"`)
			if strings.HasPrefix(path, "ts3client/") && path != "ts3client/service" {
				t.Errorf("%s directly imports forbidden internal layer %q (must use ts3client/service)", name, path)
			}
		}
	}
}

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

func TestParseOnOff(t *testing.T) {
	if v, err := parseOnOff("", false); err != nil || !v {
		t.Fatalf("toggle false -> want true, got %v err=%v", v, err)
	}
	if v, err := parseOnOff("off", true); err != nil || v {
		t.Fatalf("off -> want false, got %v err=%v", v, err)
	}
	if _, err := parseOnOff("maybe", false); err == nil {
		t.Fatal("expected error for invalid on/off token")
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

	app1, err := service.NewApp(service.AppOptions{ConfigDir: dir1})
	if err != nil {
		t.Fatal(err)
	}
	defer app1.Close()
	app2, err := service.NewApp(service.AppOptions{ConfigDir: dir2})
	if err != nil {
		t.Fatal(err)
	}
	defer app2.Close()

	ctx := context.Background()
	p1, err := app1.Identity.Get(ctx, service.GetIdentityReq{IDOrName: "Primary"})
	if err != nil {
		t.Fatal(err)
	}
	p2, err := app2.Identity.Get(ctx, service.GetIdentityReq{IDOrName: "Primary"})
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
	bm, err := app1.Bookmark.Get(ctx, service.GetBookmarkReq{IDOrName: "Squad"})
	if err != nil || bm.Nickname != "Leader" || !bm.AutoSubscribeAll || !bm.HasServerPassword {
		t.Fatalf("bookmark edit did not preserve/update expected fields: %+v err=%v", bm, err)
	}
	if _, _, err := runCLITest(t, "-config-dir", dir1, "bookmark", "delete", "Squad"); err != nil {
		t.Fatalf("bookmark delete failed: %v", err)
	}

	// 3. Settings lifecycle (including user-volume & reset).
	if _, _, err := runCLITest(t, "-config-dir", dir1, "settings", "set", "audio.capture_mode", "ptt"); err != nil {
		t.Fatalf("settings set capture_mode failed: %v", err)
	}
	if _, _, err := runCLITest(t, "-config-dir", dir1, "settings", "set", "hotkeys.push_to_talk", "CapsLock"); err != nil {
		t.Fatalf("settings set hotkey failed: %v", err)
	}
	if _, _, err := runCLITest(t, "-config-dir", dir1, "settings", "user-volume", "set", "uid_peer_1", "1.35"); err != nil {
		t.Fatalf("settings user-volume set failed: %v", err)
	}
	cfgResp, err := app1.Connection.GetSettings(ctx, service.GetSettingsReq{})
	if err != nil || cfgResp.Settings.Audio.CaptureMode != service.CaptureModePTT ||
		cfgResp.Settings.Hotkeys.PushToTalk != "CapsLock" ||
		cfgResp.Settings.Audio.UserVolumes["uid_peer_1"] != 1.35 {
		t.Fatalf("settings mismatch after CLI updates: %+v err=%v", cfgResp.Settings, err)
	}
	if _, _, err := runCLITest(t, "-config-dir", dir1, "settings", "user-volume", "delete", "uid_peer_1"); err != nil {
		t.Fatalf("settings user-volume delete failed: %v", err)
	}
	if _, _, err := runCLITest(t, "-config-dir", dir1, "settings", "reset"); err != nil {
		t.Fatalf("settings reset failed: %v", err)
	}
	cfgResp, _ = app1.Connection.GetSettings(ctx, service.GetSettingsReq{})
	if cfgResp.Settings.Audio.CaptureMode != service.CaptureModeVAD {
		t.Fatalf("settings reset failed: %+v", cfgResp.Settings)
	}
}

func TestParseConnectArgsValidationAndOverrides(t *testing.T) {
	dir := t.TempDir()
	var stderr bytes.Buffer

	parsed, err := parseConnectArgs(dir, []string{
		"-addr", "voice.example.invalid",
		"-ephemeral",
		"-no-audio",
		"-input-device", "MicA",
		"-output-device", "SpkB",
		"-auto-subscribe=false",
	}, &stderr)
	if err != nil {
		t.Fatalf("parseConnectArgs: %v", err)
	}
	if !parsed.Req.NoAudio || !parsed.Req.Ephemeral ||
		parsed.Req.InputDevice == nil || *parsed.Req.InputDevice != "MicA" ||
		parsed.Req.OutputDevice == nil || *parsed.Req.OutputDevice != "SpkB" ||
		parsed.Req.AutoSubscribeAll == nil || *parsed.Req.AutoSubscribeAll {
		t.Fatalf("unexpected parsed connect request: %+v", parsed.Req)
	}

	// Conflicting explicit identity flags must fail cleanly.
	if _, err := parseConnectArgs(dir, []string{"-addr", "srv.example.invalid", "-ephemeral", "-identity-id", "AltID"}, &stderr); err == nil {
		t.Fatal("expected error for mutually exclusive -ephemeral and -identity-id")
	}
	// Missing both -addr and -bookmark must fail cleanly.
	if _, err := parseConnectArgs(dir, []string{"-ephemeral"}, &stderr); err == nil {
		t.Fatal("expected error when neither -addr nor -bookmark is set")
	}
}

func TestREPLAllOnlineCommandsViaService(t *testing.T) {
	srv := ts3mock.Start(t)
	defer srv.Close()

	mockAudio := ts3mock.NewAudioDeviceManager()
	dir := t.TempDir()
	app, err := service.NewApp(service.AppOptions{
		ConfigDir:              dir,
		DeviceManager:          mockAudio,
		AudioLevelInterval:     50 * time.Millisecond,
		AllowCustomLicenseRoot: true,
		ServerStatsTTL:     -1, // disable TTL in unit test
	})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	autoRec := false
	connResp, err := app.Connection.Connect(ctx, service.ConnectReq{
		Address:       srv.Addr(),
		Nickname:      "ReplHero",
		AutoReconnect: &autoRec,
	})
	if err != nil {
		t.Fatalf("service Connect failed: %v", err)
	}
	if !connResp.Identity.CreatedDefault || connResp.OwnClientID == 0 {
		t.Fatalf("unexpected connect response: %+v", connResp)
	}

	state := &replState{}
	defer state.cancelTimers()

	exec := func(line string) string {
		t.Helper()
		_, out, err := executeLineWithState(ctx, app, state, line)
		if err != nil {
			t.Fatalf("command %q failed: %v (out=%q)", line, err, out)
		}
		return out
	}

	// 1. Tree, channel navigation, subscription
	treeOut := exec("/tree")
	if !strings.Contains(treeOut, "Lobby") || !strings.Contains(treeOut, "饥") || !strings.Contains(treeOut, "Alice") {
		t.Fatalf("unexpected /tree output:\n%s", treeOut)
	}
	joinOut := exec("/join 饥")
	if !strings.Contains(joinOut, "voiceEncrypted=true") {
		t.Fatalf("expected encrypted channel join, got %q", joinOut)
	}
	// Password-protected channel wrong password fails, right password succeeds
	if _, _, err := executeLineWithState(ctx, app, state, "/join Locked wrong"); err == nil {
		t.Fatal("expected wrong password error for /join Locked")
	}
	exec("/join Locked secret")
	exec("/sub 2")
	exec("/unsub 2")
	exec("/sub all")

	// 2. Chat, poke, profile, away, mute/deafen, talk power
	exec("plain channel chat message")
	exec("/say channel hello")
	exec("/server server broadcast")
	exec("/pm Alice private hi")
	exec("/poke Alice wake up")
	if out := exec("/token ADMIN-TOKEN-OK"); !strings.Contains(out, "Privilege key redeemed") {
		t.Fatalf("unexpected /token output: %q", out)
	}
	if out := exec("/mkch CliRoom"); !strings.Contains(out, "Created channel") {
		t.Fatalf("unexpected /mkch output: %q", out)
	}
	if out := exec("/editch CliRoom topic hello"); !strings.Contains(out, "Updated channel") {
		t.Fatalf("unexpected /editch output: %q", out)
	}
	if out := exec("/move Alice Music"); !strings.Contains(out, "Moved Alice") {
		t.Fatalf("unexpected /move output: %q", out)
	}
	if out := exec("/grant Alice on"); !strings.Contains(out, "TalkPowerGranted=true") {
		t.Fatalf("unexpected /grant output: %q", out)
	}
	if out := exec("/kickch Alice quiet"); !strings.Contains(out, "Kicked Alice (channel)") {
		t.Fatalf("unexpected /kickch output: %q", out)
	}
	if out := exec("/delch CliRoom force"); !strings.Contains(out, "Deleted channel") {
		t.Fatalf("unexpected /delch output: %q", out)
	}
	exec("/nick ReplHero2")
	exec("/away grabbing coffee")
	exec("/back")
	if out := exec("/mute on"); !strings.Contains(out, "InputMuted=true") {
		t.Fatalf("unexpected /mute on: %q", out)
	}
	if out := exec("/mute off"); !strings.Contains(out, "InputMuted=false") {
		t.Fatalf("unexpected /mute off: %q", out)
	}
	if out := exec("/deafen on"); !strings.Contains(out, "OutputMuted=true") {
		t.Fatalf("unexpected /deafen on: %q", out)
	}
	if out := exec("/deafen off"); !strings.Contains(out, "OutputMuted=false") {
		t.Fatalf("unexpected /deafen off: %q", out)
	}
	exec("/desc testing via service")
	exec("/talk please")
	exec("/untalk")

	// 3. /bookmark save & /info (server, channel, client, identity, stats)
	if out := exec("/bookmark save SavedFromREPL"); !strings.Contains(out, "SavedFromREPL") {
		t.Fatalf("unexpected /bookmark save: %q", out)
	}
	if bm, err := app.Bookmark.Get(ctx, service.GetBookmarkReq{IDOrName: "SavedFromREPL"}); err != nil || bm.Address != srv.Addr() {
		t.Fatalf("saved bookmark verification failed: %+v err=%v", bm, err)
	}
	if out := exec("/info server"); !strings.Contains(out, "Mock TS3") || !strings.Contains(out, "Traffic (1s)") {
		t.Fatalf("unexpected /info server:\n%s", out)
	}
	if out := exec("/info channel 饥"); !strings.Contains(out, "VoiceEncrypted : true") || !strings.Contains(out, "Mock Channel Description") {
		t.Fatalf("unexpected /info channel:\n%s", out)
	}
	if out := exec("/info client Alice"); !strings.Contains(out, "aliceUID123=") || !strings.Contains(out, "TotalConns: 42") {
		t.Fatalf("unexpected /info client:\n%s", out)
	}
	if out := exec("/info identity"); !strings.Contains(out, connResp.Identity.UID) {
		t.Fatalf("unexpected /info identity:\n%s", out)
	}

	// 4. NEW /stats and /net commands (self, server, client)
	statsSelf := exec("/stats")
	if !strings.Contains(statsSelf, "Ping (Local)") || !strings.Contains(statsSelf, "Bandwidth (1s)") || !strings.Contains(statsSelf, "Server View") || !strings.Contains(statsSelf, "C2S=") {
		t.Fatalf("unexpected /stats output:\n%s", statsSelf)
	}
	statsSrv := exec("/net server")
	if !strings.Contains(statsSrv, "Server Global") || !strings.Contains(statsSrv, "AvgPing=") {
		t.Fatalf("unexpected /net server output:\n%s", statsSrv)
	}
	statsPeer := exec("/stats client Alice")
	if !strings.Contains(statsPeer, "Alice") || !strings.Contains(statsPeer, "Server View") {
		t.Fatalf("unexpected /stats client Alice output:\n%s", statsPeer)
	}

	// 5. Audio devices & full voice control suite
	if out := exec("/devices"); !strings.Contains(out, "Mock Mic Default") || !strings.Contains(out, "Mock Headset") {
		t.Fatalf("unexpected /devices output:\n%s", out)
	}
	if out := exec("/input mic-usb"); !strings.Contains(out, "Mock USB Mic") {
		t.Fatalf("unexpected /input output: %q", out)
	}
	if out := exec("/output spk-headset"); !strings.Contains(out, "Mock Headset") {
		t.Fatalf("unexpected /output output: %q", out)
	}
	if out := exec("/mode ptt"); !strings.Contains(out, "CaptureMode=ptt") {
		t.Fatalf("unexpected /mode ptt: %q", out)
	}
	if out := exec("/vad -38.5 250"); !strings.Contains(out, "mode=manual") || !strings.Contains(out, "-38.5") {
		t.Fatalf("unexpected /vad manual: %q", out)
	}
	if out := exec("/vad auto 75 600"); !strings.Contains(out, "mode=auto") || !strings.Contains(out, "0.75") {
		t.Fatalf("unexpected /vad auto: %q", out)
	}
	if out := exec("/vad"); !strings.Contains(out, "mode=auto") {
		t.Fatalf("unexpected /vad status: %q", out)
	}
	if out := exec("/ptt on"); !strings.Contains(out, "PTT=on") {
		t.Fatalf("unexpected /ptt on: %q", out)
	}
	if out := exec("/ptt off"); !strings.Contains(out, "PTT=off") {
		t.Fatalf("unexpected /ptt off: %q", out)
	}
	if out := exec("/vol master 1.5"); !strings.Contains(out, "1.50") {
		t.Fatalf("unexpected /vol master: %q", out)
	}
	if out := exec("/vol user Alice 0.75"); !strings.Contains(out, "0.75") || !strings.Contains(out, "aliceUID123=") {
		t.Fatalf("unexpected /vol user: %q", out)
	}
	exec("/vol reset Alice")

	// Whisper direct client, direct channel, group, on, off, clear
	if out := exec("/whisper client Alice"); !strings.Contains(out, "NP=0") {
		t.Fatalf("unexpected /whisper client: %q", out)
	}
	if out := exec("/whisper on"); !strings.Contains(out, "Whisper=on") {
		t.Fatalf("unexpected /whisper on: %q", out)
	}
	if out := exec("/whisper off"); !strings.Contains(out, "Whisper=off") {
		t.Fatalf("unexpected /whisper off: %q", out)
	}
	if out := exec("/whisper channel 饥"); !strings.Contains(out, "#2") {
		t.Fatalf("unexpected /whisper channel: %q", out)
	}
	if out := exec("/whisper group servergroup all 6"); !strings.Contains(out, "NP=1") {
		t.Fatalf("unexpected /whisper group: %q", out)
	}
	exec("/whisper clear")

	// /voice status, ns, gain, dsp, log, meter, stop, start
	if out := exec("/voice status"); !strings.Contains(out, "Voice Status") || !strings.Contains(out, "NS=medium") || !strings.Contains(out, "Speech UDP") {
		t.Fatalf("unexpected /voice status:\n%s", out)
	}
	if out := exec("/voice ns high"); !strings.Contains(out, "RNNoise)=high") {
		t.Fatalf("unexpected /voice ns high: %q", out)
	}
	if out := exec("/voice ns off"); !strings.Contains(out, "RNNoise)=off") {
		t.Fatalf("unexpected /voice ns off: %q", out)
	}
	if out := exec("/voice ns on"); !strings.Contains(out, "RNNoise)=medium") {
		t.Fatalf("unexpected /voice ns on: %q", out)
	}
	if out := exec("/voice gain -4.5"); !strings.Contains(out, "-4.5 dB") {
		t.Fatalf("unexpected /voice gain: %q", out)
	}
	if out := exec("/voice gain reset"); !strings.Contains(out, "+0.0 dB") {
		t.Fatalf("unexpected /voice gain reset: %q", out)
	}
	if out := exec("/voice dsp on"); !strings.Contains(out, "DSP=on") {
		t.Fatalf("unexpected /voice dsp on: %q", out)
	}
	if out := exec("/voice dsp off"); !strings.Contains(out, "DSP=off") {
		t.Fatalf("unexpected /voice dsp off: %q", out)
	}
	if out := exec("/voice log on"); !strings.Contains(out, "true") || !state.isVoiceLogEnabled() {
		t.Fatalf("unexpected /voice log on: %q", out)
	}
	if out := exec("/voice meter once"); !strings.Contains(out, "rms=") || !strings.Contains(out, "prob=") {
		t.Fatalf("unexpected /voice meter once: %q", out)
	}
	if out := exec("/voice meter"); !strings.Contains(out, "rms=") || !state.isMeterActive() {
		t.Fatalf("unexpected /voice meter toggle on: %q", out)
	}
	if out := exec("/voice meter"); !strings.Contains(out, "meter=off") || state.isMeterActive() {
		t.Fatalf("unexpected /voice meter toggle off: %q", out)
	}
	if out := exec("/voice stop"); !strings.Contains(out, "stopped") {
		t.Fatalf("unexpected /voice stop: %q", out)
	}
	if out := exec("/voice start"); !strings.Contains(out, "started") {
		t.Fatalf("unexpected /voice start: %q", out)
	}

	// Verify persisted settings match all REPL mutations.
	cfgResp, err := app.Connection.GetSettings(ctx, service.GetSettingsReq{})
	if err != nil {
		t.Fatal(err)
	}
	if cfgResp.Settings.Audio.InputDevice != "mic-usb" ||
		cfgResp.Settings.Audio.OutputDevice != "spk-headset" ||
		cfgResp.Settings.Audio.CaptureMode != service.CaptureModePTT ||
		cfgResp.Settings.Audio.VADMode != service.VADModeAuto ||
		cfgResp.Settings.Audio.NoiseSuppression != service.NoiseSuppressionMedium ||
		cfgResp.Settings.Audio.MasterVolume != 1.5 {
		t.Fatalf("persisted audio settings mismatch: %+v", cfgResp.Settings.Audio)
	}

	// /quit returns shouldQuit=true.
	if quit, _, err := executeLineWithState(ctx, app, state, "/quit"); err != nil || !quit {
		t.Fatalf("/quit expected shouldQuit=true, got quit=%v err=%v", quit, err)
	}
}

func TestLiveVoiceMeterRenderingAndEventInterleaving(t *testing.T) {
	app, err := service.NewApp(service.AppOptions{ConfigDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()

	ctx := context.Background()
	thr := -45.0
	hang := 500
	if _, err := app.Voice.SetVAD(ctx, service.SetVADReq{
		Mode:        service.VADModeManual,
		ThresholdDB: &thr,
		HangoverMs:  &hang,
	}); err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	out := &cliOutput{w: &buf}
	state := &replState{}

	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

	// When meter is off, AudioLevelEvent must produce zero output.
	renderEvent(service.Event{
		Name:    service.EventAudioLevel,
		At:      t0,
		Payload: service.AudioLevelEvent{Level: service.AudioLevelDTO{RMSDB: -30.0, PeakDB: -22.0, Active: true}},
	}, app, state, out)
	if buf.Len() != 0 {
		t.Fatalf("expected no output while meter is off, got %q", buf.String())
	}

	// Turn live meter ON and verify throttled in-place '\r' rendering with VAD '|' marker.
	state.setMeterActive(true)
	renderEvent(service.Event{
		Name:    service.EventAudioLevel,
		At:      t0,
		Payload: service.AudioLevelEvent{Level: service.AudioLevelDTO{RMSDB: -32.0, PeakDB: -24.0, Active: true}},
	}, app, state, out)
	// Within 100ms throttle window -> skipped.
	renderEvent(service.Event{
		Name:    service.EventAudioLevel,
		At:      t0.Add(40 * time.Millisecond),
		Payload: service.AudioLevelEvent{Level: service.AudioLevelDTO{RMSDB: -20.0, PeakDB: -15.0, Active: true}},
	}, app, state, out)
	if strings.Contains(buf.String(), "-20.0") {
		t.Fatalf("expected second event within 100ms throttle window to be skipped, got %q", buf.String())
	}

	// Past 100ms -> refreshed in-place with '\r'.
	renderEvent(service.Event{
		Name:    service.EventAudioLevel,
		At:      t0.Add(120 * time.Millisecond),
		Payload: service.AudioLevelEvent{Level: service.AudioLevelDTO{RMSDB: -25.0, PeakDB: -18.0, Active: true, Whispering: true}},
	}, app, state, out)
	rendered := buf.String()
	if !strings.Contains(rendered, "\r[") || !strings.Contains(rendered, "|") || !strings.Contains(rendered, "thr=-45.0") || !strings.Contains(rendered, "(WHISP)") {
		t.Fatalf("unexpected live meter output: %q", rendered)
	}

	// Interleaved async text message must clear the meter line cleanly and end with newline.
	renderEvent(service.Event{
		Name: service.EventTextMessage,
		At:   t0.Add(150 * time.Millisecond),
		Payload: service.TextMessageEvent{
			TargetMode:  service.ChatTargetChannel,
			InvokerID:   3,
			InvokerName: "Bob",
			Message:     "hello",
		},
	}, app, state, out)
	if !strings.Contains(buf.String(), "[CHANNEL] Bob(3): hello\n") {
		t.Fatalf("interleaved message missing or garbled: %q", buf.String())
	}

	// Switch to Auto VAD mode and verify live meter prints noise floor (nf=) and neural probability (prob=).
	sens := 0.6
	if _, err := app.Voice.SetVAD(ctx, service.SetVADReq{Mode: service.VADModeAuto, Sensitivity: &sens}); err != nil {
		t.Fatal(err)
	}
	renderEvent(service.Event{
		Name: service.EventAudioLevel,
		At:   t0.Add(300 * time.Millisecond),
		Payload: service.AudioLevelEvent{Level: service.AudioLevelDTO{
			RMSDB:              -54.0,
			PeakDB:             -46.0,
			NoiseFloorDB:       -66.5,
			DynamicThresholdDB: -63.0,
			SpeechProb:         0.84,
			Active:             true,
		}},
	}, app, state, out)
	if !strings.Contains(buf.String(), "nf=-66.5") || !strings.Contains(buf.String(), "prob=0.84") {
		t.Fatalf("expected auto meter nf/prob output, got %q", buf.String())
	}

	// Timed meter stops cleanly and invokes callback.
	stoppedCh := make(chan string, 1)
	state.onMeterStopped = func(reason string) {
		out.FinishMeter(reason)
		stoppedCh <- reason
	}
	state.startTimedMeter(30 * time.Millisecond)
	select {
	case reason := <-stoppedCh:
		if !strings.Contains(reason, "stopped") || state.isMeterActive() {
			t.Fatalf("unexpected timed stop state: reason=%q active=%v", reason, state.isMeterActive())
		}
	case <-time.After(1 * time.Second):
		t.Fatal("timed meter did not stop as expected")
	}
}

func TestCLIBatch2AdminCommands(t *testing.T) {
	srv := ts3mock.Start(t)
	defer srv.Close()

	app, err := service.NewApp(service.AppOptions{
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
	if _, err := app.Connection.Connect(ctx, service.ConnectReq{
		Address:       srv.Addr(),
		Nickname:      "CLIAdmin",
		NoAudio:       true,
		AutoReconnect: &autoRec,
	}); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer app.Connection.Disconnect(ctx, service.DisconnectReq{Reason: "done"})

	// Groups
	out, err := mustExec(t, ctx, app, "/groups")
	if err != nil || !strings.Contains(out, "Server Admin") || !strings.Contains(out, "Channel Admin") {
		t.Fatalf("/groups unexpected: out=%q err=%v", out, err)
	}
	if _, err := mustExec(t, ctx, app, "/sgadd Alice 6"); err != nil {
		t.Fatalf("/sgadd: %v", err)
	}
	if _, err := mustExec(t, ctx, app, "/sgdel dbid:200 6"); err != nil {
		t.Fatalf("/sgdel: %v", err)
	}
	if _, err := mustExec(t, ctx, app, "/cgset Alice 5 1"); err != nil {
		t.Fatalf("/cgset: %v", err)
	}

	// Privilege keys
	out, err = mustExec(t, ctx, app, `/tokenadd server 6 "CLI Invite"`)
	if err != nil || !strings.Contains(out, "MOCK-KEY-") {
		t.Fatalf("/tokenadd unexpected: out=%q err=%v", out, err)
	}
	tok := strings.TrimSpace(strings.TrimPrefix(out, "Created privilege key:"))
	out, err = mustExec(t, ctx, app, "/tokenlist")
	if err != nil || !strings.Contains(out, tok) || !strings.Contains(out, "Server Admin") {
		t.Fatalf("/tokenlist unexpected: out=%q err=%v", out, err)
	}
	if _, err := mustExec(t, ctx, app, "/tokendel "+tok); err != nil {
		t.Fatalf("/tokendel: %v", err)
	}

	// Server edit
	out, err = mustExec(t, ctx, app, `/serveredit name "CLI HQ"`)
	if err != nil || !strings.Contains(out, "CLI HQ") {
		t.Fatalf("/serveredit name unexpected: out=%q err=%v", out, err)
	}
	if _, err := mustExec(t, ctx, app, "/serveredit seclevel 15"); err != nil {
		t.Fatalf("/serveredit seclevel: %v", err)
	}

	// Bans
	if _, err := mustExec(t, ctx, app, `/banadd ip 192.0.2.9 600 "cli ban"`); err != nil {
		t.Fatalf("/banadd: %v", err)
	}
	out, err = mustExec(t, ctx, app, "/bans")
	if err != nil || !strings.Contains(out, "192.0.2.9") || !strings.Contains(out, "cli ban") {
		t.Fatalf("/bans unexpected: out=%q err=%v", out, err)
	}
	if _, err := mustExec(t, ctx, app, "/bandel 1"); err != nil {
		t.Fatalf("/bandel: %v", err)
	}
}

func mustExec(t *testing.T, ctx context.Context, app *service.App, line string) (string, error) {
	t.Helper()
	_, out, err := executeLine(ctx, app, line)
	return out, err
}
