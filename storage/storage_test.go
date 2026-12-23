package storage

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"ts3client/internal/crypto"
)

func openTestStore(t *testing.T, opts ...func(*Options)) *Store {
	t.Helper()
	o := Options{Dir: t.TempDir()}
	for _, fn := range opts {
		fn(&o)
	}
	st, err := Open(o)
	if err != nil {
		t.Fatalf("Open(%q): %v", o.Dir, err)
	}
	return st
}

func TestResolveConfigDirAndTempIsolation(t *testing.T) {
	tmpEnv := filepath.Join(t.TempDir(), "env-cfg")
	tmpOverride := filepath.Join(t.TempDir(), "override-cfg")
	tmpExeDir := t.TempDir()
	tmpUserCfg := filepath.Join(t.TempDir(), "user-cfg")

	origExe := executablePathFn
	origUserCfg := userConfigDirFn
	origWritable := dirWritableFn
	t.Cleanup(func() {
		executablePathFn = origExe
		userConfigDirFn = origUserCfg
		dirWritableFn = origWritable
	})
	userConfigDirFn = func() (string, error) { return tmpUserCfg, nil }

	t.Setenv(EnvConfigDir, tmpEnv)

	// 1. Explicit override wins over env and executable dir.
	got, err := ResolveConfigDir(tmpOverride)
	if err != nil || got != filepath.Clean(tmpOverride) {
		t.Fatalf("explicit override failed: got=%q err=%v", got, err)
	}
	// 2. Env var wins over executable dir.
	got, err = ResolveConfigDir("")
	if err != nil || got != filepath.Clean(tmpEnv) {
		t.Fatalf("env override failed: got=%q err=%v", got, err)
	}

	t.Setenv(EnvConfigDir, "")

	// 3. Writable non-temp executable dir resolves to portable "<exeDir>/data".
	executablePathFn = func() (string, error) { return filepath.Join(tmpExeDir, "ts3cli.exe"), nil }
	dirWritableFn = isDirWritable
	got, err = ResolveConfigDir("")
	wantPortable := filepath.Join(tmpExeDir, PortableDataDirName)
	if err != nil || got != wantPortable {
		t.Fatalf("portable ResolveConfigDir failed: got=%q want=%q err=%v", got, wantPortable, err)
	}

	// 4. Temporary `go run` / `go test` go-build executable falls back to userConfigDir/gots3client.
	executablePathFn = func() (string, error) {
		return filepath.Join(tmpExeDir, "go-build123456", "b001", "exe", "ts3cli.exe"), nil
	}
	got, err = ResolveConfigDir("")
	wantFallback := filepath.Join(tmpUserCfg, FallbackAppDirName)
	if err != nil || got != wantFallback {
		t.Fatalf("go-build fallback failed: got=%q want=%q err=%v", got, wantFallback, err)
	}

	// 5. Read-only executable dir falls back to userConfigDir/gots3client.
	executablePathFn = func() (string, error) { return filepath.Join(tmpExeDir, "ts3cli.exe"), nil }
	dirWritableFn = func(string) bool { return false }
	got, err = ResolveConfigDir("")
	if err != nil || got != wantFallback {
		t.Fatalf("read-only fallback failed: got=%q want=%q err=%v", got, wantFallback, err)
	}

	// Opening a store pointing at an isolated directory must be lazy (no files created on read).
	isolated := filepath.Join(t.TempDir(), "nested", "portable")
	st, err := Open(Options{Dir: isolated})
	if err != nil {
		t.Fatalf("Open isolated: %v", err)
	}
	if _, err := os.Stat(isolated); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected lazy dir creation before write, got stat err=%v", err)
	}
	if _, err := st.Settings.Load(); err != nil {
		t.Fatalf("Settings.Load on missing dir: %v", err)
	}
	if _, err := os.Stat(isolated); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("read-only Settings.Load should not create dir, got err=%v", err)
	}
}

func TestAtomicWriteNoTempResidueAndConcurrency(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "test.json")

	for i := 0; i < 10; i++ {
		payload := []byte(`{"step":` + string(rune('0'+i)) + "}\n")
		if err := writeFileAtomic(target, payload, secretFilePerm); err != nil {
			t.Fatalf("writeFileAtomic iter %d: %v", i, err)
		}
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	if len(entries) != 1 || entries[0].Name() != "test.json" {
		t.Fatalf("unexpected files left in dir (temp leak?): %+v", entries)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(target)
		if err != nil {
			t.Fatal(err)
		}
		if mode := info.Mode().Perm(); mode != secretFilePerm {
			t.Fatalf("expected perm %o, got %o", secretFilePerm, mode)
		}
	}

	// Concurrent store updates must never corrupt JSON on disk.
	st := openTestStore(t)
	var wg sync.WaitGroup
	for g := 0; g < 6; g++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			for j := 0; j < 5; j++ {
				if _, err := st.Settings.SetUserVolume("uid_"+string(rune('a'+idx)), 0.5+0.1*float64(j)); err != nil {
					t.Errorf("SetUserVolume: %v", err)
				}
				if _, err := st.Settings.Load(); err != nil {
					t.Errorf("Load: %v", err)
				}
			}
		}(g)
	}
	wg.Wait()

	cfg, err := st.Settings.Load()
	if err != nil {
		t.Fatalf("final Settings.Load: %v", err)
	}
	if len(cfg.Audio.UserVolumes) != 6 {
		t.Fatalf("expected 6 user volumes, got %d", len(cfg.Audio.UserVolumes))
	}
}

func TestIdentityCRUDAndDefaultManagement(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()

	if _, err := st.Identities.GetDefault(); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound on empty store, got %v", err)
	}

	def1, created, err := st.Identities.EnsureDefault(ctx, 8)
	if err != nil || !created || !def1.IsDefault || def1.SecurityLevel < 8 || len(def1.UID) != 28 {
		t.Fatalf("EnsureDefault #1 unexpected: prof=%+v created=%v err=%v", def1, created, err)
	}
	def2, created, err := st.Identities.EnsureDefault(ctx, 8)
	if err != nil || created || def2.ID != def1.ID || def2.UID != def1.UID {
		t.Fatalf("EnsureDefault #2 should reuse existing default: prof=%+v created=%v err=%v", def2, created, err)
	}

	// Create a second identity marked as default.
	second, err := st.Identities.Create(ctx, CreateIdentityOptions{
		Name:             "Gaming",
		DefaultNickname:  "PlayerOne",
		PhoneticNickname: "Player One",
		MinSecurityLevel: 8,
		SetDefault:       true,
	})
	if err != nil {
		t.Fatalf("Create second: %v", err)
	}
	if !second.IsDefault || second.UID == def1.UID {
		t.Fatalf("unexpected second identity: %+v", second)
	}

	// Duplicate name rejected.
	if _, err := st.Identities.Create(ctx, CreateIdentityOptions{Name: "gaming"}); !errors.Is(err, ErrAlreadyExists) {
		t.Fatalf("expected ErrAlreadyExists for duplicate name, got %v", err)
	}

	// Find by ID and case-insensitive name.
	found, err := st.Identities.Find("GAMING")
	if err != nil || found.ID != second.ID {
		t.Fatalf("Find by name failed: %+v err=%v", found, err)
	}
	if _, err := st.Identities.Find("nonexistent"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}

	// Update metadata.
	newName := "MainProfile"
	newNick := "Captain"
	updated, err := st.Identities.Update(second.ID, UpdateIdentityOptions{
		Name:            &newName,
		DefaultNickname: &newNick,
	})
	if err != nil || updated.Name != newName || updated.DefaultNickname != newNick {
		t.Fatalf("Update failed: %+v err=%v", updated, err)
	}
	empty := "   "
	if _, err := st.Identities.Update(second.ID, UpdateIdentityOptions{Name: &empty}); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("expected ErrInvalidArgument on empty name, got %v", err)
	}

	// Reopen store from disk and confirm persistence + crypto key proof.
	stReopen, err := Open(Options{Dir: st.Dir()})
	if err != nil {
		t.Fatalf("reopen store: %v", err)
	}
	curDef, err := stReopen.Identities.GetDefault()
	if err != nil || curDef.ID != second.ID || curDef.Name != newName {
		t.Fatalf("reopened default mismatch: %+v err=%v", curDef, err)
	}
	cid, err := stReopen.Identities.LoadCryptoIdentity(second.ID)
	if err != nil {
		t.Fatalf("LoadCryptoIdentity: %v", err)
	}
	uid, _ := cid.UID()
	if uid != second.UID {
		t.Fatalf("loaded crypto UID %q != stored %q", uid, second.UID)
	}
	sig, err := cid.SignProof([]byte("verify-proof"))
	if err != nil || !crypto.VerifyProof(&cid.PrivateKey.PublicKey, []byte("verify-proof"), sig) {
		t.Fatalf("loaded crypto key failed SignProof/VerifyProof: err=%v", err)
	}

	// Switch default and delete current default -> remaining becomes default.
	if err := stReopen.Identities.SetDefault(def1.ID); err != nil {
		t.Fatalf("SetDefault: %v", err)
	}
	if err := stReopen.Identities.Delete(def1.ID); err != nil {
		t.Fatalf("Delete default: %v", err)
	}
	afterDelDef, err := stReopen.Identities.GetDefault()
	if err != nil || afterDelDef.ID != second.ID {
		t.Fatalf("expected remaining identity %q to become default, got %+v err=%v", second.ID, afterDelDef, err)
	}
	if err := stReopen.Identities.Delete(second.ID); err != nil {
		t.Fatalf("Delete last: %v", err)
	}
	if _, err := stReopen.Identities.GetDefault(); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound after deleting all identities, got %v", err)
	}
}

func TestIdentityTS3INIBidirectionalRoundTripAndUIDConsistency(t *testing.T) {
	st1 := openTestStore(t)
	st2 := openTestStore(t)
	ctx := context.Background()

	orig, err := st1.Identities.Create(ctx, CreateIdentityOptions{
		Name:             `Work = "Alpha"`,
		DefaultNickname:  `Alice = "Dev"`,
		PhoneticNickname: "Alice Dev",
		MinSecurityLevel: 9,
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	// Export to .ini file in temp dir.
	iniPath := filepath.Join(t.TempDir(), "exported_identity.ini")
	if err := st1.Identities.ExportTS3INIFile(orig.ID, iniPath); err != nil {
		t.Fatalf("ExportTS3INIFile: %v", err)
	}

	rawINI, err := os.ReadFile(iniPath)
	if err != nil {
		t.Fatalf("ReadFile exported ini: %v", err)
	}
	if !bytes.Contains(rawINI, []byte("[Identity]")) || !bytes.Contains(rawINI, []byte("identity=")) {
		t.Fatalf("exported ini missing expected TS3 sections/keys:\n%s", string(rawINI))
	}

	// Import into a completely isolated second store.
	imported, err := st2.Identities.ImportTS3INIFile(iniPath, ImportIdentityOptions{SetDefault: true})
	if err != nil {
		t.Fatalf("ImportTS3INIFile: %v", err)
	}
	if imported.UID != orig.UID {
		t.Fatalf("UID mismatch across INI round-trip: got %q want %q", imported.UID, orig.UID)
	}
	if imported.SecurityLevel != orig.SecurityLevel || imported.KeyOffset != orig.KeyOffset {
		t.Fatalf("Hashcash metadata mismatch: got (lvl=%d off=%d) want (lvl=%d off=%d)",
			imported.SecurityLevel, imported.KeyOffset, orig.SecurityLevel, orig.KeyOffset)
	}
	if imported.Name != orig.Name || imported.DefaultNickname != orig.DefaultNickname || imported.PhoneticNickname != orig.PhoneticNickname {
		t.Fatalf("INI metadata mismatch: got=%+v want=%+v", imported, orig)
	}

	// Exported raw TS3 strings must match byte-for-byte.
	s1, err := st1.Identities.ExportTS3String(orig.ID)
	if err != nil {
		t.Fatalf("ExportTS3String st1: %v", err)
	}
	s2, err := st2.Identities.ExportTS3String(imported.ID)
	if err != nil {
		t.Fatalf("ExportTS3String st2: %v", err)
	}
	if s1 != s2 {
		t.Fatalf("ExportTS3String mismatch:\n s1: %s\n s2: %s", s1, s2)
	}

	// Importing the same .ini again into st2 without explicit name auto-disambiguates cleanly.
	importedAgain, err := st2.Identities.ImportTS3INI(rawINI, ImportIdentityOptions{})
	if err != nil {
		t.Fatalf("second ImportTS3INI should auto-disambiguate name: %v", err)
	}
	if importedAgain.Name == imported.Name || importedAgain.UID != orig.UID {
		t.Fatalf("unexpected auto-disambiguated import: %+v", importedAgain)
	}

	// Test importing UTF-8 BOM + CRLF + comments + other section + unquoted identity value.
	bomINI := "\xEF\xBB\xBF; exported by official TS3\r\n" +
		"[Other]\r\n" +
		"identity=ignored\r\n" +
		"[Identity]\r\n" +
		"# comment\r\n" +
		"id=OfficialProfile\r\n" +
		"identity=" + s1 + "\r\n" +
		"nickname=OfficialNick\r\n"
	fromBOM, err := st2.Identities.ImportTS3INI([]byte(bomINI), ImportIdentityOptions{})
	if err != nil {
		t.Fatalf("ImportTS3INI BOM/CRLF/unquoted: %v", err)
	}
	if fromBOM.UID != orig.UID || fromBOM.Name != "OfficialProfile" || fromBOM.DefaultNickname != "OfficialNick" {
		t.Fatalf("unexpected BOM/CRLF import result: %+v", fromBOM)
	}

	// Tampered stored UID must be rejected on LoadCryptoIdentity.
	rawJSON, err := os.ReadFile(st1.IdentitiesPath())
	if err != nil {
		t.Fatal(err)
	}
	var doc identitiesFile
	if err := json.Unmarshal(rawJSON, &doc); err != nil {
		t.Fatal(err)
	}
	doc.Identities[0].UID = "tamperedUID0000000000000000="
	if err := writeJSONAtomic(st1.IdentitiesPath(), doc, secretFilePerm); err != nil {
		t.Fatal(err)
	}
	if _, err := st1.Identities.LoadCryptoIdentity(orig.ID); err == nil {
		t.Fatal("expected UID mismatch error on tampered identities.json")
	}
}

func TestIdentityAsyncHashcashMiningProgressAndCancel(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()

	prof, err := st.Identities.Create(ctx, CreateIdentityOptions{
		Name:             "Miner",
		MinSecurityLevel: 8,
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	// 1. Async mine to target level 12 with progress callback.
	var (
		progMu   sync.Mutex
		progress []crypto.MineProgress
	)
	type mineResult struct {
		prof IdentityProfile
		err  error
	}
	done := make(chan mineResult, 1)
	go func() {
		p, err := st.Identities.ImproveSecurityLevel(ctx, prof.ID, 12, func(mp crypto.MineProgress) {
			progMu.Lock()
			progress = append(progress, mp)
			progMu.Unlock()
		})
		done <- mineResult{prof: p, err: err}
	}()

	res := <-done
	if res.err != nil {
		t.Fatalf("ImproveSecurityLevel(12) failed: %v", res.err)
	}
	if res.prof.SecurityLevel < 12 || res.prof.UID != prof.UID {
		t.Fatalf("unexpected mined profile: %+v (orig UID %q)", res.prof, prof.UID)
	}
	progMu.Lock()
	progCount := len(progress)
	progMu.Unlock()
	if progCount == 0 {
		t.Fatal("expected progress callbacks during mining")
	}

	// Reopen store and verify new offset/level persisted cleanly.
	stReopen, err := Open(Options{Dir: st.Dir()})
	if err != nil {
		t.Fatal(err)
	}
	persisted, err := stReopen.Identities.Get(prof.ID)
	if err != nil || persisted.SecurityLevel != res.prof.SecurityLevel || persisted.KeyOffset != res.prof.KeyOffset {
		t.Fatalf("reopened mined identity mismatch: got=%+v want=%+v err=%v", persisted, res.prof, err)
	}
	cid, err := stReopen.Identities.LoadCryptoIdentity(prof.ID)
	if err != nil {
		t.Fatal(err)
	}
	actualLvl, _ := cid.SecurityLevel()
	if actualLvl != persisted.SecurityLevel {
		t.Fatalf("crypto key actual level %d != persisted %d", actualLvl, persisted.SecurityLevel)
	}

	// 2. Async mine to an unreachable high level and cancel while verifying store stays unlocked for concurrent reads.
	cancelCtx, cancel := context.WithCancel(context.Background())
	defer cancel()

	cancelDone := make(chan mineResult, 1)
	go func() {
		p, err := stReopen.Identities.ImproveSecurityLevel(cancelCtx, prof.ID, 52, nil)
		cancelDone <- mineResult{prof: p, err: err}
	}()

	// Concurrent read must NOT block on mining.
	time.Sleep(25 * time.Millisecond)
	if list, err := stReopen.Identities.List(); err != nil || len(list) != 1 {
		t.Fatalf("concurrent List while mining failed: len=%d err=%v", len(list), err)
	}

	cancelStart := time.Now()
	cancel()
	cres := <-cancelDone
	if !errors.Is(cres.err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", cres.err)
	}
	if time.Since(cancelStart) > 2*time.Second {
		t.Fatalf("mining cancellation took too long: %s", time.Since(cancelStart))
	}
	if cres.prof.SecurityLevel < persisted.SecurityLevel {
		t.Fatalf("security level regressed after cancel: %d -> %d", persisted.SecurityLevel, cres.prof.SecurityLevel)
	}
}

func TestBookmarkCRUDAndHostPortParsing(t *testing.T) {
	// ParseHostPort coverage.
	cases := []struct {
		raw      string
		wantHost string
		wantPort uint16
		wantErr  bool
	}{
		{raw: "ts.example.com", wantHost: "ts.example.com", wantPort: 9987},
		{raw: "ts.example.com:10011", wantHost: "ts.example.com", wantPort: 10011},
		{raw: "[2001:db8::1]", wantHost: "2001:db8::1", wantPort: 9987},
		{raw: "[2001:db8::1]:9990", wantHost: "2001:db8::1", wantPort: 9990},
		{raw: "", wantErr: true},
		{raw: "ts.example.com:0", wantErr: true},
		{raw: "ts.example.com:notaport", wantErr: true},
	}
	for _, tc := range cases {
		h, p, err := ParseHostPort(tc.raw, DefaultPort)
		if tc.wantErr {
			if err == nil {
				t.Fatalf("ParseHostPort(%q): expected error, got %q:%d", tc.raw, h, p)
			}
			continue
		}
		if err != nil || h != tc.wantHost || p != tc.wantPort {
			t.Fatalf("ParseHostPort(%q) = (%q, %d, %v), want (%q, %d, nil)", tc.raw, h, p, err, tc.wantHost, tc.wantPort)
		}
	}

	st := openTestStore(t)

	created, err := st.Bookmarks.Create(Bookmark{
		Name:             "Home Voice",
		Host:             "voice.example.invalid",
		Port:             9988,
		ServerPassword:   "srv-secret",
		DefaultChannel:   "/Lobby",
		ChannelPassword:  "ch-secret",
		IdentityID:       "id_dummy",
		Nickname:         "Tester",
		DefaultToken:     "tok-1234",
		AutoSubscribeAll: false,
		Notes:            "primary test server",
	})
	if err != nil {
		t.Fatalf("Bookmark.Create: %v", err)
	}
	if created.ID == "" || created.Address() != "voice.example.invalid:9988" || created.AutoSubscribeAll {
		t.Fatalf("unexpected created bookmark: %+v", created)
	}

	// Duplicate name rejected (case-insensitive).
	if _, err := st.Bookmarks.Create(Bookmark{Name: "home voice", Host: "other.invalid"}); !errors.Is(err, ErrAlreadyExists) {
		t.Fatalf("expected ErrAlreadyExists, got %v", err)
	}
	// Missing fields rejected.
	if _, err := st.Bookmarks.Create(Bookmark{Name: "NoHost"}); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("expected ErrInvalidArgument for missing host, got %v", err)
	}

	// Host with inline port & Port==0 parses automatically.
	b2, err := st.Bookmarks.Create(Bookmark{
		Name:             "InlinePort",
		Host:             "alt.example.invalid:12345",
		AutoSubscribeAll: true,
	})
	if err != nil || b2.Host != "alt.example.invalid" || b2.Port != 12345 || !b2.AutoSubscribeAll {
		t.Fatalf("inline host:port bookmark failed: %+v err=%v", b2, err)
	}

	// Update & MarkConnected.
	created.Nickname = "UpdatedNick"
	created.AutoSubscribeAll = true
	updated, err := st.Bookmarks.Update(created)
	if err != nil || updated.Nickname != "UpdatedNick" || !updated.AutoSubscribeAll {
		t.Fatalf("Update failed: %+v err=%v", updated, err)
	}
	ts := time.Now().UTC().Truncate(time.Second)
	if err := st.Bookmarks.MarkConnected(created.ID, ts); err != nil {
		t.Fatalf("MarkConnected: %v", err)
	}

	// Reopen store and confirm every field survived round-trip.
	stReopen, err := Open(Options{Dir: st.Dir()})
	if err != nil {
		t.Fatal(err)
	}
	found, err := stReopen.Bookmarks.Find("HOME VOICE")
	if err != nil {
		t.Fatalf("Find after reopen: %v", err)
	}
	if found.ServerPassword != "srv-secret" ||
		found.ChannelPassword != "ch-secret" ||
		found.DefaultToken != "tok-1234" ||
		found.DefaultChannel != "/Lobby" ||
		found.IdentityID != "id_dummy" ||
		found.Nickname != "UpdatedNick" ||
		found.Notes != "primary test server" ||
		!found.AutoSubscribeAll ||
		found.LastConnectedAt == nil ||
		!found.LastConnectedAt.Equal(ts) {
		t.Fatalf("reopened bookmark mismatch: %+v", found)
	}

	list, err := stReopen.Bookmarks.List()
	if err != nil || len(list) != 2 {
		t.Fatalf("List expected 2 bookmarks, got %d err=%v", len(list), err)
	}
	if err := stReopen.Bookmarks.Delete(created.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := stReopen.Bookmarks.Get(created.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound after Delete, got %v", err)
	}
}

func TestSettingsLoadSaveValidationAndUserVolumes(t *testing.T) {
	st := openTestStore(t)

	// Defaults when file missing.
	def, err := st.Settings.Load()
	if err != nil {
		t.Fatalf("Load defaults: %v", err)
	}
	if def.Audio.CaptureMode != CaptureModeVAD || def.Audio.VADMode != VADModeAuto || def.Audio.VADSensitivity != 0.5 || def.Audio.VADHangoverMs != 500 || def.Audio.NoiseSuppression != NoiseSuppressionMedium || def.Audio.InputGainDB != 0 || def.Audio.SpeechDSPEnabled || def.Audio.MasterVolume != 1.0 || def.Logging.Level != "info" {
		t.Fatalf("unexpected defaults: %+v", def)
	}

	if def.Audio.EchoCancellation {
		t.Fatal("software echo cancellation must be opt-in")
	}

	// Save full customized settings.
	def.Audio.InputDevice = "USB Mic"
	def.Audio.OutputDevice = "Studio Headphones"
	def.Audio.CaptureMode = CaptureModePTT
	def.Audio.VADMode = VADModeManual
	def.Audio.VADSensitivity = 0.75
	def.Audio.VADThresholdDB = -38.5
	def.Audio.VADHangoverMs = 250
	def.Audio.NoiseSuppression = NoiseSuppressionHigh
	def.Audio.InputGainDB = -4.5
	def.Audio.SpeechDSPEnabled = true
	def.Audio.EchoCancellation = true
	def.Audio.MasterVolume = 1.25
	def.Hotkeys.PushToTalk = "CapsLock"
	def.Hotkeys.ToggleInputMute = "Ctrl+M"
	def.Hotkeys.ToggleOutputMute = "Ctrl+D"
	def.Hotkeys.Whisper = "Mouse4"
	def.Hotkeys.Custom["away"] = "Ctrl+Shift+A"
	def.Logging.Level = "DEBUG" // should normalize to lowercase
	def.Logging.DebugPackets = true
	def.Logging.FilePath = "ts3client.log"
	def.DefaultMinSecurityLevel = 10

	if err := st.Settings.Save(def); err != nil {
		t.Fatalf("Save: %v", err)
	}

	// Per-user volume memory.
	if _, err := st.Settings.SetUserVolume("uid_friend_1", 1.5); err != nil {
		t.Fatalf("SetUserVolume: %v", err)
	}
	if _, err := st.Settings.SetUserVolume("uid_friend_2", 0.4); err != nil {
		t.Fatalf("SetUserVolume #2: %v", err)
	}
	if _, err := st.Settings.DeleteUserVolume("uid_friend_2"); err != nil {
		t.Fatalf("DeleteUserVolume: %v", err)
	}

	// Reopen and verify round-trip.
	stReopen, err := Open(Options{Dir: st.Dir()})
	if err != nil {
		t.Fatal(err)
	}
	got, err := stReopen.Settings.Load()
	if err != nil {
		t.Fatalf("reopen Load: %v", err)
	}
	if got.Audio.InputDevice != "USB Mic" ||
		got.Audio.OutputDevice != "Studio Headphones" ||
		got.Audio.CaptureMode != CaptureModePTT ||
		got.Audio.VADMode != VADModeManual ||
		got.Audio.VADSensitivity != 0.75 ||
		got.Audio.VADThresholdDB != -38.5 ||
		got.Audio.VADHangoverMs != 250 ||
		got.Audio.NoiseSuppression != NoiseSuppressionHigh ||
		got.Audio.InputGainDB != -4.5 ||
		!got.Audio.SpeechDSPEnabled ||
		!got.Audio.EchoCancellation ||
		got.Audio.MasterVolume != 1.25 ||
		got.Audio.UserVolumes["uid_friend_1"] != 1.5 ||
		len(got.Audio.UserVolumes) != 1 ||
		got.Hotkeys.PushToTalk != "CapsLock" ||
		got.Hotkeys.Custom["away"] != "Ctrl+Shift+A" ||
		got.Logging.Level != "debug" ||
		!got.Logging.DebugPackets ||
		got.DefaultMinSecurityLevel != 10 {
		t.Fatalf("reopened settings mismatch: %+v", got)
	}

	// Validation checks.
	bad := got.Clone()
	bad.Audio.CaptureMode = "invalid"
	if err := stReopen.Settings.Save(bad); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("expected invalid capture_mode error, got %v", err)
	}
	bad = got.Clone()
	bad.Audio.MasterVolume = -0.1
	if err := stReopen.Settings.Save(bad); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("expected invalid master_volume error, got %v", err)
	}
	bad = got.Clone()
	bad.Audio.NoiseSuppression = "ultra"
	if err := stReopen.Settings.Save(bad); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("expected invalid noise_suppression error, got %v", err)
	}
	bad = got.Clone()
	bad.Audio.InputGainDB = 30.0
	if err := stReopen.Settings.Save(bad); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("expected invalid input_gain_db error, got %v", err)
	}
	bad = got.Clone()
	bad.Logging.Level = "verbose"
	if err := stReopen.Settings.Save(bad); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("expected invalid logging.level error, got %v", err)
	}

	// Forward-compatible partial JSON fills defaults cleanly.
	if err := writeFileAtomic(stReopen.SettingsPath(), []byte(`{"schema_version":1,"audio":{"input_device":"Mic2"}}`), settingsFilePerm); err != nil {
		t.Fatal(err)
	}
	partial, err := stReopen.Settings.Load()
	if err != nil {
		t.Fatalf("Load partial settings: %v", err)
	}
	if partial.Audio.InputDevice != "Mic2" || partial.Audio.CaptureMode != CaptureModeVAD || partial.Audio.VADMode != VADModeAuto || partial.Audio.VADSensitivity != 0.5 || partial.Audio.VADHangoverMs != 500 {
		t.Fatalf("partial settings did not inherit defaults: %+v", partial)
	}

	// Reset restores defaults.
	resetCfg, err := stReopen.Settings.Reset()
	if err != nil || resetCfg.Audio.InputDevice != "" || resetCfg.Audio.CaptureMode != CaptureModeVAD {
		t.Fatalf("Reset failed: %+v err=%v", resetCfg, err)
	}
}

// mockXORProtector validates the SecretProtector extension point without adding a cipher dependency.
type mockXORProtector struct {
	mask byte
}

func (m mockXORProtector) Scheme() string { return "test-xor-v1" }

func (m mockXORProtector) Seal(plaintext []byte) (SecretEnvelope, error) {
	out := make([]byte, len(plaintext))
	for i, b := range plaintext {
		out[i] = b ^ m.mask
	}
	return SecretEnvelope{
		Scheme: m.Scheme(),
		Data:   base64.StdEncoding.EncodeToString(out),
	}, nil
}

func (m mockXORProtector) Open(env SecretEnvelope) ([]byte, error) {
	if env.Scheme != m.Scheme() {
		return nil, ErrUnsupportedSecretScheme
	}
	raw, err := base64.StdEncoding.DecodeString(env.Data)
	if err != nil {
		return nil, err
	}
	for i := range raw {
		raw[i] ^= m.mask
	}
	return raw, nil
}

func TestSecretProtectorExtensionPoint(t *testing.T) {
	dir := t.TempDir()
	prot := mockXORProtector{mask: 0x5A}

	st, err := Open(Options{Dir: dir, Protector: prot})
	if err != nil {
		t.Fatalf("Open with custom protector: %v", err)
	}

	idProf, err := st.Identities.Create(context.Background(), CreateIdentityOptions{
		Name:             "SealedID",
		MinSecurityLevel: 8,
	})
	if err != nil {
		t.Fatalf("Create sealed identity: %v", err)
	}
	exportedPlain, err := st.Identities.ExportTS3String(idProf.ID)
	if err != nil {
		t.Fatalf("ExportTS3String: %v", err)
	}

	bm, err := st.Bookmarks.Create(Bookmark{
		Name:            "SealedBM",
		Host:            "sealed.example.invalid",
		ServerPassword:  "top-secret-server-pw",
		ChannelPassword: "top-secret-channel-pw",
		DefaultToken:    "top-secret-token",
	})
	if err != nil {
		t.Fatalf("Create sealed bookmark: %v", err)
	}

	// Verify raw files on disk do NOT contain plaintext secrets and record the custom scheme.
	idDisk, err := os.ReadFile(st.IdentitiesPath())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(idDisk), exportedPlain) || !strings.Contains(string(idDisk), `"test-xor-v1"`) {
		t.Fatalf("identities.json was not sealed with custom protector")
	}
	bmDisk, err := os.ReadFile(st.BookmarksPath())
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"top-secret-server-pw", "top-secret-channel-pw", "top-secret-token"} {
		if strings.Contains(string(bmDisk), secret) {
			t.Fatalf("bookmarks.json leaked plaintext %q on disk", secret)
		}
	}

	// Reopening with the same protector opens secrets cleanly.
	stSame, err := Open(Options{Dir: dir, Protector: prot})
	if err != nil {
		t.Fatal(err)
	}
	cid, err := stSame.Identities.LoadCryptoIdentity(idProf.ID)
	if err != nil {
		t.Fatalf("LoadCryptoIdentity with matching protector: %v", err)
	}
	if uid, _ := cid.UID(); uid != idProf.UID {
		t.Fatalf("sealed UID mismatch: got %q want %q", uid, idProf.UID)
	}
	gotBM, err := stSame.Bookmarks.Get(bm.ID)
	if err != nil || gotBM.ServerPassword != "top-secret-server-pw" || gotBM.ChannelPassword != "top-secret-channel-pw" || gotBM.DefaultToken != "top-secret-token" {
		t.Fatalf("reopened sealed bookmark mismatch: %+v err=%v", gotBM, err)
	}

	// Reopening with PlaintextProtector must fail with ErrUnsupportedSecretScheme.
	stPlain, err := Open(Options{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := stPlain.Identities.LoadCryptoIdentity(idProf.ID); !errors.Is(err, ErrUnsupportedSecretScheme) {
		t.Fatalf("expected ErrUnsupportedSecretScheme on identity, got %v", err)
	}
	if _, err := stPlain.Bookmarks.Get(bm.ID); !errors.Is(err, ErrUnsupportedSecretScheme) {
		t.Fatalf("expected ErrUnsupportedSecretScheme on bookmark, got %v", err)
	}
}
