//go:build ignore

package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testTag = "v1.2.3-rc.1"

var releaseFiles = map[string]string{
	"windows-amd64": "WeSpeak-v1.2.3-rc.1-windows-amd64.exe",
	"darwin-arm64":  "WeSpeak-v1.2.3-rc.1-macos-arm64.zip",
	"linux-amd64":   "WeSpeak-v1.2.3-rc.1-linux-amd64.tar.gz",
	"android-arm64": "WeSpeak-v1.2.3-rc.1-android-arm64.apk",
}

func writeArtifact(t *testing.T, dir, name, contents string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestSignedReleaseManifest(t *testing.T) {
	dir := t.TempDir()
	for platform, name := range releaseFiles {
		writeArtifact(t, dir, name, platform)
	}
	writeArtifact(t, dir, "WeSpeak-v1.2.3-rc.1-android-arm64.apk.idsig", "sidecar")
	writeArtifact(t, dir, "ts3cli-v1.2.3-rc.1-linux-amd64.tar.gz", "cli")

	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeSignedManifest(dir, testTag, "notes", key); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "latest.json"))
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := os.ReadFile(filepath.Join(dir, "latest.json.sig"))
	if err != nil {
		t.Fatal(err)
	}
	sig, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(encoded)))
	if err != nil || !ed25519.Verify(pub, raw, sig) {
		t.Fatal("signature does not verify against latest.json")
	}
	var got Manifest
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got.Version != testTag || got.Notes != "notes" || len(got.Assets) != len(releaseFiles) {
		t.Fatalf("unexpected manifest: %+v", got)
	}
	for platform, name := range releaseFiles {
		want := ManifestAsset{Name: name, Size: int64(len(platform)), SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(platform)))}
		if asset := got.Assets[platform]; asset != want {
			t.Errorf("asset %s = %+v, want %+v", platform, asset, want)
		}
	}
}

func TestIncompleteReleaseIsNotSigned(t *testing.T) {
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	for platform, name := range releaseFiles {
		t.Run(platform, func(t *testing.T) {
			dir := t.TempDir()
			for other, file := range releaseFiles {
				if other != platform {
					writeArtifact(t, dir, file, other)
				}
			}
			for _, state := range []string{"missing", "empty"} {
				if state == "empty" {
					writeArtifact(t, dir, name, "")
				}
				if err := writeSignedManifest(dir, testTag, "", key); err == nil || !strings.Contains(err.Error(), name) {
					t.Fatalf("%s %s: expected error identifying artifact, got %v", state, name, err)
				}
				for _, output := range []string{"latest.json", "latest.json.sig"} {
					if _, err := os.Stat(filepath.Join(dir, output)); !os.IsNotExist(err) {
						t.Fatalf("%s %s: expected no %s, stat returned %v", state, name, output, err)
					}
				}
			}
		})
	}
}
