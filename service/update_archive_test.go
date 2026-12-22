package service

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func requireUpdateOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestUpdateArchiveInputs(t *testing.T) {
	for _, mac := range []bool{false, true} {
		for _, scenario := range []string{"valid", "traversal", "absolute", "link", "duplicate", "missing", "truncated"} {
			t.Run(fmt.Sprintf("mac=%v/%s", mac, scenario), func(t *testing.T) {
				dir := t.TempDir()
				root, err := os.OpenRoot(dir)
				requireUpdateOK(t, err)
				defer root.Close()
				var buf bytes.Buffer
				name := "bin/WeSpeak"
				if mac {
					name = "WeSpeak.app/" + macExecutable
				}
				bad := map[string]string{"traversal": "../outside", "absolute": "/absolute", "link": "link", "duplicate": name}
				if mac {
					z := zip.NewWriter(&buf)
					add := func(path string, mode os.FileMode) {
						h := &zip.FileHeader{Name: path}
						h.SetMode(mode)
						w, err := z.CreateHeader(h)
						requireUpdateOK(t, err)
						_, err = w.Write([]byte("app"))
						requireUpdateOK(t, err)
					}
					add("WeSpeak.app/Contents/Info.plist", 0644)
					add("__MACOSX/WeSpeak.app/._extra", 0644)
					if scenario != "missing" {
						add(name, 0755)
					}
					if path := bad[scenario]; path != "" {
						mode := os.FileMode(0644)
						if scenario == "link" {
							mode |= os.ModeSymlink
							path = "WeSpeak.app/Contents/link"
						}
						add(path, mode)
					}
					requireUpdateOK(t, z.Close())
				} else {
					gz := gzip.NewWriter(&buf)
					tw := tar.NewWriter(gz)
					add := func(path string) {
						requireUpdateOK(t, tw.WriteHeader(&tar.Header{Name: path, Mode: 0644, Size: 3, Typeflag: tar.TypeReg}))
						_, err := tw.Write([]byte("app"))
						requireUpdateOK(t, err)
					}
					if scenario != "missing" {
						add(name)
					}
					add("share/applications/WeSpeak.desktop")
					if scenario == "link" {
						requireUpdateOK(t, tw.WriteHeader(&tar.Header{Name: "link", Typeflag: tar.TypeSymlink, Linkname: "../outside"}))
					} else if path := bad[scenario]; path != "" {
						add(path)
					}
					requireUpdateOK(t, tw.Close())
					requireUpdateOK(t, gz.Close())
				}
				if scenario == "truncated" {
					buf.Truncate(buf.Len() - 5)
				}
				if mac {
					f, e := os.CreateTemp(t.TempDir(), "*.zip")
					requireUpdateOK(t, e)
					defer f.Close()
					_, e = f.Write(buf.Bytes())
					requireUpdateOK(t, e)
					err = unpackMac(f, root)
				} else {
					err = unpackLinux(&buf, root)
					name = "WeSpeak"
				}
				if scenario != "valid" {
					if err == nil {
						t.Fatal("accepted invalid update")
					}
					return
				}
				requireUpdateOK(t, err)
				got, err := root.ReadFile(name)
				if err != nil || string(got) != "app" {
					t.Fatalf("executable: %q, %v", got, err)
				}
				if _, err = root.Stat("share"); !os.IsNotExist(err) {
					t.Fatal("wrote launcher files")
				}
				if _, err = root.Stat("__MACOSX"); !os.IsNotExist(err) {
					t.Fatal("wrote ZIP metadata")
				}
			})
		}
	}
}

// Exercise the actual Check/Download contract through a local signed release.
// The private key and all installation paths are disposable test fixtures.
func serveUpdate(t *testing.T, platform, name string, payload []byte) (*UpdateService, string, DownloadUpdateReq) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	requireUpdateOK(t, err)
	manifest := releaseManifest{Version: "v1.2.0", Assets: map[string]releaseManifestAsset{
		platform: {Name: name, Size: int64(len(payload)), SHA256: fmt.Sprintf("%x", sha256.Sum256(payload))},
	}}
	raw, err := json.Marshal(manifest)
	requireUpdateOK(t, err)
	sig := base64.StdEncoding.EncodeToString(ed25519.Sign(priv, raw))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases/latest/download/latest.json":
			w.Write(raw)
		case "/releases/latest/download/latest.json.sig":
			w.Write([]byte(sig))
		case "/releases/download/v1.2.0/" + name:
			w.Write(payload)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	exe := filepath.Join(t.TempDir(), "WeSpeak")
	if platform == "darwin-arm64" {
		exe = filepath.Join(exe+".app", macExecutable)
	}
	requireUpdateOK(t, os.MkdirAll(filepath.Dir(exe), 0755))
	requireUpdateOK(t, os.WriteFile(exe, []byte("previous"), 0755))
	s := newUpdateService(nil)
	t.Cleanup(s.close)
	s.repoBase = srv.URL
	s.pubKeyBase64 = base64.StdEncoding.EncodeToString(pub)
	s.platformKey = platform
	s.exePathFn = func() (string, error) { return exe, nil }
	s.currentVerFn = func() string { return "v1.1.0" }
	info, err := s.Check(t.Context(), CheckUpdateReq{})
	requireUpdateOK(t, err)
	if !info.HasUpdate || info.AssetName != name || info.CanSelfUpdate != (platform != "android-arm64") {
		t.Fatalf("not offered: %+v", info)
	}
	return s, exe, DownloadUpdateReq{Version: info.LatestVersion, AssetName: info.AssetName, ExpectedHash: info.AssetSHA256, ExpectedSize: info.AssetSize}
}

func TestAndroidManifestAssetIsManualOnly(t *testing.T) {
	s, _, req := serveUpdate(t, "android-arm64", "WeSpeak-v1.2.0-android-arm64.apk", []byte("test apk"))
	if s.offer.CanSelfUpdate || s.offer.ReleaseURL != s.repoBase+"/releases/tag/v1.2.0" {
		t.Fatalf("Android should link to the release page: %+v", s.offer)
	}
	if _, err := s.Download(t.Context(), req); CodeOf(err) != ErrCodeInvalidArgument {
		t.Fatalf("unexpected Android download result: %v", err)
	}
}

func TestSignedUpdateOnly(t *testing.T) {
	for platform, name := range map[string]string{"windows-amd64": "WeSpeak-v1.2.0-windows-amd64.exe", "linux-amd64": "WeSpeak-v1.2.0-linux-amd64.tar.gz", "darwin-arm64": "WeSpeak-v1.2.0-macos-arm64.zip"} {
		t.Run(platform, func(t *testing.T) {
			s, exe, req := serveUpdate(t, platform, name, []byte("payload"))
			untrusted := req
			untrusted.ExpectedHash = fmt.Sprintf("%x", sha256.Sum256([]byte("changed")))
			if _, err := s.Download(t.Context(), untrusted); CodeOf(err) != ErrCodeInvalidArgument {
				t.Fatalf("accepted unsigned request: %v", err)
			}
			dl, err := s.Download(t.Context(), req)
			requireUpdateOK(t, err)
			if _, err = s.Apply(t.Context(), ApplyUpdateReq{StagedPath: exe + ".other.new"}); CodeOf(err) != ErrCodeInvalidArgument {
				t.Fatal("accepted other file")
			}
			requireUpdateOK(t, os.WriteFile(dl.StagedPath, []byte("changed"), 0600))
			if _, err = s.Apply(t.Context(), ApplyUpdateReq{StagedPath: dl.StagedPath}); CodeOf(err) != ErrCodeUpdateVerifyFailed {
				t.Fatalf("accepted tampering: %v", err)
			}
			old, err := os.ReadFile(exe)
			if err != nil || string(old) != "previous" {
				t.Fatal("replaced original on failure")
			}
			if _, err = os.Stat(dl.StagedPath); !os.IsNotExist(err) {
				t.Fatal("stale stage")
			}
			s.platformKey = "android-arm64"
			info, err := s.Check(t.Context(), CheckUpdateReq{})
			requireUpdateOK(t, err)
			if info.CanSelfUpdate || info.ReleaseURL == "" {
				t.Fatal("expected manual fallback")
			}
		})
	}
}

func TestUpdateWindowsStartFailureRestoresBackup(t *testing.T) {
	s, exe, req := serveUpdate(t, "windows-amd64", "WeSpeak-v1.2.0-windows-amd64.exe", []byte("replacement"))
	checkUpdateRollback(t, s, exe, req)
}

func TestUpdateRefusesReplacedInstallation(t *testing.T) {
	for _, platform := range []string{"windows-amd64", "darwin-arm64", "linux-amd64"} {
		t.Run(platform, func(t *testing.T) {
			s, exe, req := serveUpdate(t, platform, "test-update", []byte("payload"))
			dl, err := s.Download(t.Context(), req)
			requireUpdateOK(t, err)
			requireUpdateOK(t, os.Rename(exe, exe+".previous"))
			requireUpdateOK(t, os.WriteFile(exe, []byte("new user installation"), 0755))
			_, err = s.Apply(t.Context(), ApplyUpdateReq{StagedPath: dl.StagedPath})
			if CodeOf(err) != ErrCodeInvalidArgument {
				t.Fatalf("unexpected result when installation changed: %v", err)
			}
			got, err := os.ReadFile(exe)
			requireUpdateOK(t, err)
			if string(got) != "new user installation" {
				t.Fatal("modified the new installation")
			}
		})
	}
}

func TestUpdateProtectsProfilesInAppBundle(t *testing.T) {
	dir := t.TempDir()
	app := filepath.Join(dir, "WeSpeak.app")
	inside := filepath.Join(app, "Contents")
	requireUpdateOK(t, os.MkdirAll(inside, 0755))
	for profile, outside := range map[string]bool{
		app:                                    false,
		filepath.Join(inside, "data"):          false,
		filepath.Join(dir, "WeSpeak.app.data"): true,
	} {
		if profileOutsideBundle(app, profile) != outside {
			t.Errorf("expected profileOutsideBundle(%q, %q) = %v", app, profile, outside)
		}
	}
	link := filepath.Join(dir, "profile")
	if err := os.Symlink(inside, link); err == nil && profileOutsideBundle(app, filepath.Join(link, "data")) {
		t.Fatal("missed profile inside bundle via symlink")
	}
}

func checkUpdateRollback(t *testing.T, s *UpdateService, exe string, req DownloadUpdateReq) {
	t.Helper()
	dl, err := s.Download(t.Context(), req)
	requireUpdateOK(t, err)
	called := false
	_, err = s.apply(t.Context(), ApplyUpdateReq{StagedPath: dl.StagedPath}, func(p string) error {
		called = true
		if p != exe {
			t.Fatalf("wrong launch path %s", p)
		}
		return errors.New("simulated start failure")
	})
	if !called || CodeOf(err) != ErrCodeUpdateApplyFailed {
		t.Fatalf("expected start failure: %v", err)
	}
	got, err := os.ReadFile(exe)
	if err != nil || string(got) != "previous" {
		t.Fatal("rollback failed")
	}
}

// CI supplies an archive produced by the actual release build scripts.
func TestPackagedDesktopUpdate(t *testing.T) {
	file := os.Getenv("WESPEAK_UPDATE_ARCHIVE")
	if file == "" {
		t.Skip("requires a native release archive")
	}
	data, err := os.ReadFile(file)
	requireUpdateOK(t, err)
	s, exe, req := serveUpdate(t, runtime.GOOS+"-"+runtime.GOARCH, filepath.Base(file), data)
	checkUpdateRollback(t, s, exe, req)
	dl, err := s.Download(t.Context(), req)
	requireUpdateOK(t, err)
	app := &App{Update: s}
	resp, err := app.ApplyUpdateAndRestart(t.Context(), ApplyUpdateReq{StagedPath: dl.StagedPath}, func(p string) error {
		// -h exits before opening a window, configuring devices or touching profiles.
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		output, err := exec.CommandContext(ctx, p, "-h").CombinedOutput()
		if err != nil || !bytes.Contains(output, []byte("-wait-pid")) {
			return fmt.Errorf("installed executable failed self-check: %s, %v", output, err)
		}
		return nil
	})
	requireUpdateOK(t, err)
	if resp.ExecutablePath != exe {
		t.Fatal("wrong installed path")
	}
	target, err := s.installTarget()
	requireUpdateOK(t, err)
	items, err := os.ReadDir(filepath.Dir(target))
	requireUpdateOK(t, err)
	if len(items) != 1 || items[0].Name() != filepath.Base(target) {
		t.Fatalf("unexpected leftovers: %v", items)
	}
}
