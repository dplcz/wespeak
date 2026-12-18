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

	candidates := map[string]string{
		"windows-amd64": fmt.Sprintf("WeSpeak-%s-windows-amd64.exe", ver),
	}

	assets := make(map[string]ManifestAsset)
	for platform, name := range candidates {
		fullPath := filepath.Join(*dir, name)
		info, err := os.Stat(fullPath)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			log.Fatalf("stat %s: %v", fullPath, err)
		}
		sum, err := fileSHA256(fullPath)
		if err != nil {
			log.Fatalf("sha256 %s: %v", fullPath, err)
		}
		assets[platform] = ManifestAsset{
			Name:   name,
			Size:   info.Size(),
			SHA256: sum,
		}
	}
	if len(assets) == 0 {
		log.Fatalf("no release assets found in %s for version %s", *dir, ver)
	}

	m := Manifest{
		Version:     ver,
		PublishedAt: time.Now().UTC().Format(time.RFC3339),
		Notes:       notesText,
		Assets:      assets,
	}
	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		log.Fatalf("marshal manifest: %v", err)
	}
	raw = append(raw, '\n')

	sig := ed25519.Sign(ed25519.PrivateKey(privBytes), raw)
	sigB64 := base64.StdEncoding.EncodeToString(sig) + "\n"

	if err := os.WriteFile(filepath.Join(*dir, "latest.json"), raw, 0o644); err != nil {
		log.Fatalf("write latest.json: %v", err)
	}
	if err := os.WriteFile(filepath.Join(*dir, "latest.json.sig"), []byte(sigB64), 0o644); err != nil {
		log.Fatalf("write latest.json.sig: %v", err)
	}
	fmt.Printf("Generated signed latest.json & latest.json.sig for %s (%d assets)\n", ver, len(assets))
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
