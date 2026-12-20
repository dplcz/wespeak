package store

import (
	"os"
	"path/filepath"
	"testing"
)

func TestResolveGUIConfigDirAndLaunchConfigPersistence(t *testing.T) {
	tmpAppData := t.TempDir()
	origFn := userConfigDirFn
	t.Cleanup(func() { userConfigDirFn = origFn })
	userConfigDirFn = func() (string, error) { return tmpAppData, nil }

	t.Setenv(EnvConfigDir, "")

	// 1. First launch with no CLI flag defaults to <AppData>/TeamSpeak/WeSpeak.
	wantDefault := filepath.Join(tmpAppData, DefaultAppDataParentDirName, DefaultAppDataDirName)
	got, src, err := ResolveGUIConfigDir("")
	if err != nil || got != wantDefault || src != "default" {
		t.Fatalf("first launch default = (%q, %q, %v), want (%q, default, nil)", got, src, err, wantDefault)
	}

	// 2. Saving a custom folder persists launcher.json with -config-dir args, and subsequent launches use it.
	customDir := filepath.Join(t.TempDir(), "MyWeSpeakData")
	saved, err := SaveLaunchConfigDir(customDir)
	if err != nil {
		t.Fatalf("SaveLaunchConfigDir: %v", err)
	}
	if saved.ConfigDir != customDir || len(saved.Args) != 2 || saved.Args[0] != "-config-dir" || saved.Args[1] != customDir {
		t.Fatalf("unexpected saved LaunchConfig: %+v", saved)
	}

	got, src, err = ResolveGUIConfigDir("")
	if err != nil || got != customDir || src != "launcher" {
		t.Fatalf("subsequent launch = (%q, %q, %v), want (%q, launcher, nil)", got, src, err, customDir)
	}

	// 3. Explicit CLI flag still takes highest precedence over launcher.json.
	cliDir := filepath.Join(t.TempDir(), "CliOverride")
	got, src, err = ResolveGUIConfigDir(cliDir)
	if err != nil || got != cliDir || src != "flag" {
		t.Fatalf("CLI flag override = (%q, %q, %v), want (%q, flag, nil)", got, src, err, cliDir)
	}

	// 4. Resetting back to default clears launcher.json and restores <AppData>/TeamSpeak/WeSpeak.
	if _, err := SaveLaunchConfigDir(""); err != nil {
		t.Fatalf("reset SaveLaunchConfigDir: %v", err)
	}
	got, src, err = ResolveGUIConfigDir("")
	if err != nil || got != wantDefault || src != "default" {
		t.Fatalf("after reset = (%q, %q, %v), want (%q, default, nil)", got, src, err, wantDefault)
	}
}

func TestMigrateConfigFilesDoesNotOverwriteExisting(t *testing.T) {
	src := t.TempDir()
	dst := t.TempDir()

	if err := os.WriteFile(filepath.Join(src, "identities.json"), []byte(`{"id":"from-src"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "bookmarks.json"), []byte(`{"bm":"from-src"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dst, "bookmarks.json"), []byte(`{"bm":"keep-dst"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := MigrateConfigFiles(src, dst); err != nil {
		t.Fatalf("MigrateConfigFiles: %v", err)
	}

	idBytes, err := os.ReadFile(filepath.Join(dst, "identities.json"))
	if err != nil || string(idBytes) != `{"id":"from-src"}` {
		t.Fatalf("expected identities.json copied, got (%q, %v)", string(idBytes), err)
	}
	bmBytes, err := os.ReadFile(filepath.Join(dst, "bookmarks.json"))
	if err != nil || string(bmBytes) != `{"bm":"keep-dst"}` {
		t.Fatalf("expected existing bookmarks.json preserved, got (%q, %v)", string(bmBytes), err)
	}
}
