package service

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCompareSemver(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"v0.2.0", "v0.1.9", 1},
		{"v0.2.0", "v0.2.0-rc.1", 1},
		{"v0.2.0-rc.2", "v0.2.0-rc.1", 1},
		{"v0.2.0-rc.10", "v0.2.0-rc.2", 1},
		{"v1.0.0", "1.0.0", 0},
		{"v0.1.0", "v0.2.0", -1},
		{"dev", "v0.1.0", -1},
	}
	for _, tc := range cases {
		if got := compareSemver(tc.a, tc.b); got != tc.want {
			t.Errorf("compareSemver(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestWindowsProxyParsingAndBypass(t *testing.T) {
	u, err := parseWindowsProxyServer("127.0.0.1:7890", "https")
	if err != nil || u == nil || u.String() != "http://127.0.0.1:7890" {
		t.Fatalf("single proxy = (%v, %v), want http://127.0.0.1:7890", u, err)
	}

	u2, err := parseWindowsProxyServer("http=127.0.0.1:7890;https=127.0.0.1:7891;socks=127.0.0.1:7892", "https")
	if err != nil || u2 == nil || u2.String() != "http://127.0.0.1:7891" {
		t.Fatalf("scheme proxy https = (%v, %v), want http://127.0.0.1:7891", u2, err)
	}

	u3, err := parseWindowsProxyServer("socks=127.0.0.1:1080", "https")
	if err != nil || u3 == nil || u3.String() != "socks5://127.0.0.1:1080" {
		t.Fatalf("socks fallback = (%v, %v), want socks5://127.0.0.1:1080", u3, err)
	}

	if !shouldBypassWindowsProxy("localhost", "localhost;127.*;<local>") {
		t.Fatal("expected localhost to bypass proxy")
	}
	if !shouldBypassWindowsProxy("intranet", "<local>") {
		t.Fatal("expected single-label host to match <local>")
	}
	if !shouldBypassWindowsProxy("api.internal.corp", "*.internal.corp") {
		t.Fatal("expected wildcard suffix to bypass proxy")
	}
	if shouldBypassWindowsProxy("github.com", "localhost;127.*;*.internal.corp;<local>") {
		t.Fatal("expected github.com not to bypass proxy")
	}
}

func TestUpdateServiceCheckDownloadAndApplyWithEd25519(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pubB64 := base64.StdEncoding.EncodeToString(pub)

	payload := []byte("new-wespeak-binary-v0.2.0-payload")
	sumBytes := sha256.Sum256(payload)
	sumHex := hex.EncodeToString(sumBytes[:])

	manifest := releaseManifest{
		Version:     "v0.2.0",
		PublishedAt: "2026-12-18T12:00:00Z",
		Notes:       "Bug fixes and performance improvements",
		Assets: map[string]releaseManifestAsset{
			"windows-amd64": {
				Name:   "WeSpeak-v0.2.0-windows-amd64.exe",
				Size:   int64(len(payload)),
				SHA256: sumHex,
			},
		},
	}
	rawManifest, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	sigB64 := base64.StdEncoding.EncodeToString(ed25519.Sign(priv, rawManifest))

	directSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases/latest/download/latest.json":
			_, _ = w.Write(rawManifest)
		case "/releases/latest/download/latest.json.sig":
			_, _ = w.Write([]byte(sigB64))
		case "/releases/download/v0.2.0/WeSpeak-v0.2.0-windows-amd64.exe":
			_, _ = w.Write(payload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer directSrv.Close()

	exeDir := t.TempDir()
	fakeExe := filepath.Join(exeDir, "WeSpeak.exe")
	if err := os.WriteFile(fakeExe, []byte("old-wespeak-binary-v0.1.0"), 0o755); err != nil {
		t.Fatal(err)
	}

	app, err := NewApp(AppOptions{ConfigDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()

	app.Update.repoBase = directSrv.URL
	app.Update.pubKeyBase64 = pubB64
	app.Update.platformKey = "windows-amd64"
	app.Update.currentVerFn = func() string { return "v0.1.0" }
	app.Update.exePathFn = func() (string, error) { return fakeExe, nil }

	evCh, unsub := app.Subscribe(32)
	defer unsub()

	ctx := context.Background()
	info, err := app.Update.Check(ctx, CheckUpdateReq{})
	if err != nil {
		t.Fatalf("Check failed: %v", err)
	}
	if !info.HasUpdate || info.LatestVersion != "v0.2.0" || !info.CanSelfUpdate || info.UsedMirror {
		t.Fatalf("unexpected UpdateInfoDTO: %+v", info)
	}

	dl, err := app.Update.Download(ctx, DownloadUpdateReq{
		Version:      info.LatestVersion,
		AssetName:    info.AssetName,
		ExpectedHash: info.AssetSHA256,
		ExpectedSize: info.AssetSize,
	})
	if err != nil {
		t.Fatalf("Download failed: %v", err)
	}
	if dl.StagedPath != fakeExe+".new" {
		t.Fatalf("unexpected staged path: %q", dl.StagedPath)
	}

	// Verify at least one ready progress event was published.
	gotReady := false
	deadline := time.After(time.Second)
	for !gotReady {
		select {
		case ev := <-evCh:
			if ev.Name == EventUpdateProgress {
				if p, ok := ev.Payload.(UpdateProgressEvent); ok && p.Stage == "ready" {
					gotReady = true
				}
			}
		case <-deadline:
			t.Fatal("timed out waiting for EventUpdateProgress ready event")
		}
	}

	applied, err := app.Update.Apply(ctx, ApplyUpdateReq{StagedPath: dl.StagedPath})
	if err != nil {
		t.Fatalf("Apply failed: %v", err)
	}
	if applied.ExecutablePath != fakeExe {
		t.Fatalf("unexpected applied path: %q", applied.ExecutablePath)
	}

	newBytes, err := os.ReadFile(fakeExe)
	if err != nil || string(newBytes) != string(payload) {
		t.Fatalf("new exe mismatch: (%q, %v)", string(newBytes), err)
	}
	oldBytes, err := os.ReadFile(fakeExe + ".old")
	if err != nil || string(oldBytes) != "old-wespeak-binary-v0.1.0" {
		t.Fatalf("backup .old exe mismatch: (%q, %v)", string(oldBytes), err)
	}
}

func TestUpdateServiceMirrorTamperFallsBackToDirectAndRejectsBadSig(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pubB64 := base64.StdEncoding.EncodeToString(pub)

	payload := []byte("authentic-binary-bytes")
	sum := sha256.Sum256(payload)
	manifest := releaseManifest{
		Version: "v0.3.0",
		Assets: map[string]releaseManifestAsset{
			"windows-amd64": {
				Name:   "WeSpeak-v0.3.0-windows-amd64.exe",
				Size:   int64(len(payload)),
				SHA256: hex.EncodeToString(sum[:]),
			},
		},
	}
	rawManifest, _ := json.Marshal(manifest)
	sigB64 := base64.StdEncoding.EncodeToString(ed25519.Sign(priv, rawManifest))

	directSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases/latest/download/latest.json":
			_, _ = w.Write(rawManifest)
		case "/releases/latest/download/latest.json.sig":
			_, _ = w.Write([]byte(sigB64))
		case "/releases/download/v0.3.0/WeSpeak-v0.3.0-windows-amd64.exe":
			_, _ = w.Write(payload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer directSrv.Close()

	// Malicious mirror tampers with both manifest and binary bytes.
	tamperedMirror := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "latest.json"):
			_, _ = w.Write([]byte(`{"version":"v9.9.9","assets":{}}`))
		case strings.HasSuffix(r.URL.Path, "latest.json.sig"):
			_, _ = w.Write([]byte(sigB64))
		default:
			_, _ = w.Write([]byte("tampered-malware-bytes"))
		}
	}))
	defer tamperedMirror.Close()

	exeDir := t.TempDir()
	fakeExe := filepath.Join(exeDir, "WeSpeak.exe")
	if err := os.WriteFile(fakeExe, []byte("v0.2.0"), 0o755); err != nil {
		t.Fatal(err)
	}

	app, err := NewApp(AppOptions{ConfigDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()

	app.Update.repoBase = directSrv.URL
	app.Update.pubKeyBase64 = pubB64
	app.Update.platformKey = "windows-amd64"
	app.Update.currentVerFn = func() string { return "v0.2.0" }
	app.Update.exePathFn = func() (string, error) { return fakeExe, nil }

	ctx := context.Background()

	// 1. Tampered mirror is rejected by Ed25519 verify and automatically falls back to direct source.
	info, err := app.Update.Check(ctx, CheckUpdateReq{MirrorPrefix: tamperedMirror.URL})
	if err != nil {
		t.Fatalf("expected fallback to direct source on tampered mirror, got err: %v", err)
	}
	if info.UsedMirror || info.LatestVersion != "v0.3.0" {
		t.Fatalf("expected direct fallback v0.3.0, got: %+v", info)
	}

	// 2. Tampered mirror binary is rejected by SHA-256 and falls back to authentic direct binary.
	dl, err := app.Update.Download(ctx, DownloadUpdateReq{
		Version:      info.LatestVersion,
		AssetName:    info.AssetName,
		ExpectedHash: info.AssetSHA256,
		ExpectedSize: info.AssetSize,
		MirrorPrefix: tamperedMirror.URL,
	})
	if err != nil {
		t.Fatalf("expected download fallback to direct source, got err: %v", err)
	}
	gotBytes, err := os.ReadFile(dl.StagedPath)
	if err != nil || string(gotBytes) != string(payload) {
		t.Fatalf("downloaded bytes mismatch: (%q, %v)", string(gotBytes), err)
	}

	// 3. Anti-downgrade: current v0.5.0 must not offer update to v0.3.0.
	app.Update.currentVerFn = func() string { return "v0.5.0" }
	info2, err := app.Update.Check(ctx, CheckUpdateReq{})
	if err != nil {
		t.Fatalf("Check anti-downgrade failed: %v", err)
	}
	if info2.HasUpdate {
		t.Fatalf("expected HasUpdate=false when current v0.5.0 > remote v0.3.0")
	}

	// 4. Direct source with invalid signature returns ErrCodeUpdateVerifyFailed.
	badSigSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "latest.json") {
			_, _ = w.Write([]byte(`{"version":"v9.9.9","assets":{}}`))
			return
		}
		_, _ = w.Write([]byte(sigB64))
	}))
	defer badSigSrv.Close()
	app.Update.repoBase = badSigSrv.URL
	_, err = app.Update.Check(ctx, CheckUpdateReq{})
	if CodeOf(err) != ErrCodeUpdateVerifyFailed {
		t.Fatalf("expected ErrCodeUpdateVerifyFailed, got %q (%v)", CodeOf(err), err)
	}
}
