//go:build ignore

package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type Manifest struct {
	Version     string                   `json:"version"`
	PublishedAt string                   `json:"publishedAt"`
	Notes       string                   `json:"notes,omitempty"`
	Assets      map[string]ManifestAsset `json:"assets"`
}

type ManifestAsset struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

func main() {
	keygen := flag.Bool("keygen", false, "generate a new Ed25519 signing keypair")
	version := flag.String("version", "", "release tag version, e.g. v0.1.0")
	dir := flag.String("dir", "release", "directory containing built release artifacts")
	notes := flag.String("notes", "", "optional release notes summary")
	notesFile := flag.String("notes-file", "", "optional file containing release notes summary")
	flag.Parse()

	if *keygen {
		pub, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			log.Fatalf("generate key: %v", err)
		}
		fmt.Println("PUBLIC_KEY  (embed into defaultUpdatePublicKeyBase64 in service/update_verify.go):")
		fmt.Println(base64.StdEncoding.EncodeToString(pub))
		fmt.Println("\nPRIVATE_KEY (save to GitHub Actions Secret RELEASE_SIGNING_KEY):")
		fmt.Println(base64.StdEncoding.EncodeToString(priv))
		return
	}

	ver := strings.TrimSpace(*version)
	if ver == "" {
		log.Fatal("-version is required")
	}
	privB64 := strings.TrimSpace(os.Getenv("RELEASE_SIGNING_KEY"))
	if privB64 == "" {
		log.Fatal("RELEASE_SIGNING_KEY env var is required")
	}
	privBytes, err := base64.StdEncoding.DecodeString(privB64)
	if err != nil || len(privBytes) != ed25519.PrivateKeySize {
		log.Fatalf("invalid RELEASE_SIGNING_KEY (expect base64 64-byte Ed25519 private key)")
	}

	notesText := strings.TrimSpace(*notes)
	if notesText == "" && strings.TrimSpace(*notesFile) != "" {
		rawNotes, err := os.ReadFile(*notesFile)
		if err != nil {
			log.Fatalf("read notes file: %v", err)
		}
		notesText = strings.TrimSpace(string(rawNotes))
	}

	if err := writeSignedManifest(*dir, ver, notesText, ed25519.PrivateKey(privBytes)); err != nil {
		log.Fatal(err)
	}
	fmt.Printf("Generated signed latest.json & latest.json.sig for %s\n", ver)
}

func writeSignedManifest(dir, ver, notes string, key ed25519.PrivateKey) error {
	if strings.ContainsAny(ver, `/\`) {
		return fmt.Errorf("invalid release tag %q", ver)
	}
	// These GUI artifacts are all required. Keep the platform keys in GOOS-GOARCH
	// form, even when release.yml uses a different name for the archive.
	required := map[string]string{
		"windows-amd64": fmt.Sprintf("WeSpeak-%s-windows-amd64.exe", ver),
		"darwin-arm64":  fmt.Sprintf("WeSpeak-%s-macos-arm64.zip", ver),
		"linux-amd64":   fmt.Sprintf("WeSpeak-%s-linux-amd64.tar.gz", ver),
		"android-arm64": fmt.Sprintf("WeSpeak-%s-android-arm64.apk", ver),
	}

	assets := make(map[string]ManifestAsset, len(required))
	for platform, name := range required {
		fullPath := filepath.Join(dir, name)
		info, err := os.Lstat(fullPath)
		if err != nil {
			return fmt.Errorf("required %s artifact: %w", platform, err)
		}
		if !info.Mode().IsRegular() || info.Size() == 0 {
			return fmt.Errorf("required %s artifact %s must be a non-empty regular file", platform, name)
		}
		sum, err := fileSHA256(fullPath)
		if err != nil {
			return fmt.Errorf("sha256 %s: %w", fullPath, err)
		}
		assets[platform] = ManifestAsset{
			Name:   name,
			Size:   info.Size(),
			SHA256: sum,
		}
	}

	m := Manifest{
		Version:     ver,
		PublishedAt: time.Now().UTC().Format(time.RFC3339),
		Notes:       notes,
		Assets:      assets,
	}
	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal manifest: %w", err)
	}
	raw = append(raw, '\n')

	sig := ed25519.Sign(key, raw)
	sigB64 := base64.StdEncoding.EncodeToString(sig) + "\n"

	if err := os.WriteFile(filepath.Join(dir, "latest.json"), raw, 0o644); err != nil {
		return fmt.Errorf("write latest.json: %w", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "latest.json.sig"), []byte(sigB64), 0o644); err != nil {
		return fmt.Errorf("write latest.json.sig: %w", err)
	}
	return nil
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
